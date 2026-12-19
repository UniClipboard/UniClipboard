package delivery

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const p2pSlowCooldown = 5 * time.Second

// An old Session's pong or expiry must not erase a newer stall.
func (b *PeerBackend) clearP2PSlow(peerID, conn string) {
	if entry, ok := b.p2pSlow.Load(peerID); ok && (conn == "" || entry.(p2pSlowEntry).conn == conn) {
		b.p2pSlow.CompareAndDelete(peerID, entry)
	}
}

func (b *PeerBackend) p2pCoolingDown(s devices.Session[operations.CatchupClipboard]) bool {
	value, ok := b.p2pSlow.Load(s.Peer)
	if !ok {
		return false
	}
	entry := value.(p2pSlowEntry)
	if entry.conn != s.Connection || !time.Now().Before(entry.until) {
		b.p2pSlow.CompareAndDelete(s.Peer, value)
		return false
	}
	return true
}

type relayContinuation struct {
	backend   *PeerBackend
	initial   devices.Session[operations.CatchupClipboard]
	plan      relayPlan
	client    *relayclient.Client
	host      DispatchReporter
	env       relaycrypto.Envelope
	offer     plugin.RelayHandoffOffer
	spool     *os.File
	headerLen int64
	sendLog   *observability.PeerSendLog

	relay.Session
	remoteHave   []byte
	chunks       *relay.Chunks
	window       relay.Window
	localBytes   int64
	backup       continuationRelay
	switchReason string
	prep         *relayclient.CreatePreparation
}

func (d *peerTarget) continuation(ctx context.Context, initial devices.Session[operations.CatchupClipboard]) *relayContinuation {
	b, e := d.b, d.b.s
	if d.view.Set.ContainsOriginalImage() || !syncpolicy.OutboundCloud(b.syncSettings()) {
		return nil
	}
	bridge, _ := b.pb.(plugin.PeerRelayHandoffBridge)
	s := &relayContinuation{
		backend: b, initial: initial, host: d.h, sendLog: d.log,
		Bridge: bridge, Peer: initial.Peer, LargeFile: d.view.Set.HasLargeFile(),
		plan: relayPlan{key: d.key, view: d.view},
	}
	if !s.Ready(relay.WindowReceipts) || !b.peerDeliveryAuthorized(initial) {
		return nil
	}
	clip := b.wireClipOf(d.view)
	if clip.HedgeEligible() {
		return nil
	}
	device, err := e.st.Device(initial.Peer)
	if err != nil {
		return nil
	}
	route, err := e.Relay.RelayRoute(initial.Peer)
	if err != nil {
		return nil
	}
	client, limit, ok := e.Relay.OutboundClient(ctx, route, false)
	if !ok || d.view.Set.Total >= limit {
		return nil
	}
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	clip.TraceParent = d.clip.TraceParent
	s.client = client
	s.plan.peerPK, s.plan.route, s.plan.effectiveMax, s.plan.clip = device.PublicKey, route, limit, clip
	return s
}

func (d *peerTarget) sendP2PFirst(parent context.Context, initial devices.Session[operations.CatchupClipboard]) (Fact, bool, error) {
	started := time.Now()
	s := d.continuation(parent, initial)
	if s == nil {
		return Fact{}, false, nil
	}
	b, e, view := d.b, d.b.s, d.view
	header, err := relaycrypto.EncodePlaintextHeader(s.plan.clip)
	if err != nil {
		return Fact{}, false, nil
	}
	plainTotal := int64(len(header)) + view.Set.Total
	chunkSize, chunks, err := relaycrypto.ChunkParams(plainTotal)
	if plainTotal > relaycrypto.MinChunkSize && plainTotal <= relaycrypto.SingleChunkThreshold {
		chunkSize = relaycrypto.MinChunkSize
		chunks = int((plainTotal + int64(chunkSize) - 1) / int64(chunkSize))
	}
	ciphertextBytes := plainTotal + int64(chunks)*relaycrypto.GCMTagSize
	if err != nil || ciphertextBytes > s.plan.effectiveMax || !e.StartOnlineRelaySend(view.Set.Content) {
		return Fact{}, false, nil
	}
	defer e.FinishOnlineRelaySend(view.Set.Content)
	bodies, ok := ReserveRelayFile(e.cs, chunkSize, ciphertextBytes)
	if !ok {
		return Fact{}, false, nil
	}
	defer bodies.Close()

	ctx, stop := context.WithTimeout(parent, relaycrypto.DefaultTTL)
	defer stop()
	if err := b.authorizeCatchupSend(ctx, initial.Peer, view); err != nil {
		return Fact{}, true, err
	}
	if err := s.policy(); err != nil {
		return Fact{}, true, err
	}
	if b.p2pCoolingDown(initial) {
		d.log.Route(ctx, string(api.RouteRelay), "recent_stall")
		res, relayErr := b.sendViaRelay(ctx, s.plan, d.h, d.queued)
		if relayErr == nil || res.Final() || ctx.Err() != nil {
			return res, true, relayErr
		}
		return Fact{}, false, nil
	}
	checked := time.Now()
	// The manifest needs every ciphertext hash up front. Keep memory bounded
	// by spooling the sealed chunks in the Engine-owned staging directory.
	if err := bodies.Open(e.recvDir(), "outgoing-relay-*"); err != nil {
		return Fact{}, false, nil
	}
	var spoolErr error
	s.env, s.prep, err = e.sealRelayPayload(ctx, s.client.Origin(), s.plan, header, chunkSize, chunks, func(index int, ciphertext []byte) error {
		spoolErr = bodies.Write(index, ciphertext)
		return spoolErr
	})
	if spoolErr != nil {
		return Fact{}, false, nil
	}
	if err != nil {
		return Fact{}, true, err
	}
	s.prep.Queue, s.prep.Checks = started.Sub(d.queued), checked.Sub(started)
	envelope, err := json.Marshal(s.env)
	if err != nil {
		return Fact{}, true, err
	}
	s.spool, s.headerLen = bodies.File, int64(len(header))
	s.remoteHave, _ = relaycrypto.NewBitmap(chunks)
	s.offer = plugin.RelayHandoffOffer{TransferID: s.env.TransferID, EnvelopeJSON: envelope, RelayUploadedBitmap: relaycrypto.EncodeBitmap(s.remoteHave)}
	s.TransferID = s.env.TransferID
	wake, unwake := e.Relay.WatchPeerUp(initial.Peer)
	defer unwake()
	s.Wake = wake
	return s.run(ctx)
}

// The first offer supplies the seed. From then on only Chunks owns the bitmap.
func (s *relayContinuation) transferChunks() *relay.Chunks {
	if s.chunks == nil {
		s.chunks = relay.Continue(s.env.TotalChunks, s.remoteHave)
		s.remoteHave = nil
	}
	return s.chunks
}

func (s *relayContinuation) run(ctx context.Context) (result Fact, _ bool, _ error) {
	ctx, stop := context.WithCancel(ctx)
	defer func() {
		defer s.stopRelay(result)
		// Receipt handling can run before the last successful socket write
		// returns. Let that write finish before cancelling its context.
		if result.Route == api.RouteP2P && result.Receipt == api.ReceiptStageRemoteReceived && s.window.Written != nil {
			select {
			case <-s.window.Written:
				s.window.Written = nil
			case <-ctx.Done():
			}
		}
		stop()
		if s.window.Written != nil {
			<-s.window.Written
		}
		s.Close()
	}()
	s.sendLog.Route(ctx, string(api.RouteP2P), "chunk_window")
	res, err := s.sendP2P(ctx)
	if res.CanUseCompatibility {
		// The peer declined before opening a  Its cached profile
		// can outlive readiness, so ordinary streaming is still allowed.
		return Fact{}, false, nil
	}
	if err != nil && !res.Final() {
		if s.window.Complete() && s.backup.cancel == nil {
			res, err = s.recoverP2P(ctx)
		} else {
			res, err = s.sendMissingOverRelay(ctx)
		}
	}
	return res, true, err
}

func (s *relayContinuation) policy() error {
	b, p := s.backend, s.plan
	rev, trusted := b.TrustRevision(p.key.ID)
	if !trusted || rev != s.initial.Trust || !b.SyncEnabled(p.key.ID) {
		return fault.New(api.CodePermissionDenied, "peer binding no longer allows this transfer")
	}
	e := b.s
	e.rt.Lock()
	running := e.rt.NeedRunningLocked()
	syncSettings, limits := e.pol.Settings.Sync, e.pol.Settings.Limits
	e.rt.Unlock()
	if running != nil {
		return running
	}
	if !syncSettings.Enabled || p.view.ReconnectCatchup.ID != "" && !syncSettings.Automatic {
		return fault.New(api.CodeSyncDisabled, "sync was turned off during transfer")
	}
	return b.validateSend(p.key.ID, p.view, limits, syncSettings.CrossNetworkFileMaxBytes, "local sync policy no longer allows this transfer")
}

func (s *relayContinuation) receiptResult(ctx context.Context, status string, route api.TransportRoute) (Fact, error) {
	if err := ctx.Err(); err != nil {
		return Fact{NoFallback: true, Route: route}, err
	}
	if err := s.policy(); err != nil {
		return Fact{NoFallback: true, Route: route}, err
	}
	stage := api.ReceiptStage(relay.Receipt(status))
	if stage == "" {
		return Fact{NoFallback: true, Route: route}, fault.New(api.CodeUnavailable, "receiver could not commit the transfer")
	}
	if stage == api.ReceiptStageRemoteReceived {
		s.sendLog.FirstProgress(ctx, string(route), "remote_receipt")
	}
	return Fact{Receipt: stage, Route: route}, nil
}

// The enclosing send owns the file and its reservation until both routes stop.
func (s *relayContinuation) ciphertext() RelayBodies {
	return RelayBodies{File: s.spool, Stride: int64(s.env.ChunkSize) + relaycrypto.GCMTagSize, Total: s.env.TotalCiphertextBytes}
}

func (s *relayContinuation) reportProgress(marked []byte, stage api.ReceiptStage) {
	var sent int64
	for i := 0; i < s.env.TotalChunks; i++ {
		if relaycrypto.HasBit(marked, i) {
			header := max(s.headerLen-int64(i)*int64(s.env.ChunkSize), 0)
			sent += max(s.ciphertext().Size(i)-relaycrypto.GCMTagSize-header, 0)
		}
	}
	s.localBytes = max(s.localBytes, sent)
	s.host.Report(s.plan.key, Update{Receipt: stage, Progress: &api.TransferProgress{
		BytesSent: s.localBytes, TotalBytes: s.plan.view.Set.Total, PartCount: len(s.plan.view.Set.Parts),
	}})
}

func (s *relayContinuation) logAttempt(ctx context.Context, started time.Time, offer time.Duration, err error) {
	logger := s.backend.s.log
	if logger == nil || !logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	result := "succeeded"
	if errors.Is(err, context.Canceled) {
		result, err = "cancelled", nil
	} else if err != nil {
		result = "failed"
	}
	relayclient.LogSendStep(ctx, logger, "p2p_attempt", result, err,
		slog.String("duration_us", strconv.FormatInt(time.Since(started).Microseconds(), 10)),
		slog.String("offer_us", strconv.FormatInt(offer.Microseconds(), 10)),
		slog.String("total_chunks", strconv.Itoa(s.env.TotalChunks)),
		slog.String("p2p_chunks", strconv.Itoa(relaycrypto.CountBits(s.transferChunks().Verified(), s.env.TotalChunks))),
		slog.String("verified_bps", strconv.FormatInt(s.window.VerifiedRate(), 10)),
		slog.String("switch_reason", s.switchReason),
	)
}

func (s *relayContinuation) offerPeer(ctx context.Context) (plugin.RelayHandoffAck, error) {
	ctx, cancel := context.WithTimeout(ctx, relay.StallTimeout)
	defer cancel()
	return s.Bridge.SendRelayHandoffOffer(peerbackend.WithRelaySession(ctx, s.Done), s.Peer, s.offer)
}

// Only an accepted offer can open a window. Recovery uses the peer's fresh
// bitmap and keeps the original envelope and Relay reservation.
func (s *relayContinuation) sendP2P(ctx context.Context) (_ Fact, retErr error) {
	started := time.Now()
	var offerDur time.Duration
	s.switchReason = "none"
	s.window = relay.Window{}
	defer func() { s.logAttempt(ctx, started, offerDur, retErr) }()
	if err := s.policy(); err != nil {
		s.switchReason = "policy"
		return Fact{NoFallback: true}, err
	}
	if !s.Ready(relay.WindowReceipts) {
		s.switchReason = "disconnected"
		return Fact{}, fault.New(api.CodeUnavailable, "no eligible peer Session")
	}
	defer s.CloseRecords()
	if !s.BindWindow() {
		s.switchReason = "disconnected"
		return Fact{}, fault.New(api.CodeUnavailable, "peer Session changed before handoff")
	}
	if err := s.backend.authorizeCatchupSend(ctx, s.plan.key.ID, s.plan.view); err != nil {
		s.switchReason = "policy"
		return Fact{NoFallback: true}, err
	}
	offerStarted := time.Now()
	ack, err := s.offerPeer(ctx)
	offerDur = time.Since(offerStarted)
	if err != nil {
		s.switchReason = "offer_failed"
		if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || isRPCCode(err, rpc.CodeTimeout)) {
			s.markSlow("offer_timeout")
		}
		return Fact{}, err
	}
	select {
	case <-s.Done:
		s.switchReason = "disconnected"
		return Fact{}, fault.New(api.CodeUnavailable, "peer Session changed during handoff")
	default:
	}
	if !ack.Accept {
		if relay.Discarded(ack.Reason) {
			return s.receiptResult(ctx, wire.ClipAckDiscarded, api.RouteP2P)
		}
		s.switchReason = "offer_refused"
		var refused Fact
		if s.backup.cancel == nil {
			switch ack.Reason {
			case "unsupported", "unavailable", "resource_exhausted":
				refused.CanUseCompatibility = true
			default:
				refused.NoFallback = true
			}
		}
		return refused, errors.New("peer refused the transfer assembly")
	}
	have, err := relaycrypto.DecodeBitmap(ack.HaveBitmap, s.env.TotalChunks)
	if err != nil {
		s.switchReason = "offer_failed"
		return Fact{NoFallback: true}, fault.New(api.CodeUnavailable, "invalid peer handoff bitmap")
	}
	s.window = s.transferChunks().Window(have, time.Now())
	return s.sendP2PChunks(peerbackend.WithRelaySession(ctx, s.Done))
}

func (s *relayContinuation) sendP2PChunks(ctx context.Context) (Fact, error) {
	timer := time.NewTimer(relay.StallTimeout)
	defer timer.Stop()
	for !s.window.Complete() {
		if err := ctx.Err(); err != nil {
			return Fact{}, err
		}
		now := time.Now()
		// Partial offsets can extend the stall deadline, never verification.
		if !now.Before(s.window.VerifyAt) {
			s.switchReason = "verification_timeout"
			return Fact{}, context.DeadlineExceeded
		}
		// Drain receiver evidence before giving another route a chunk.
		select {
		case status := <-s.Ack:
			return s.continuationReceipt(ctx, status)
		case ack := <-s.Records:
			if status := s.applyChunkAck(ctx, ack); status != "" {
				return s.continuationReceipt(ctx, status)
			}
			continue
		default:
		}
		r := &s.backup
		deadline, start, err := s.window.Deadline(now, r.storedAt, r.cancel != nil, r.result.err != nil)
		if err != nil {
			return Fact{}, err
		}
		if start {
			s.markSlow("progress_stall")
			s.startRelay(ctx)
		}
		if !r.storedAt.IsZero() && !now.Before(r.storedAt) {
			return s.storedRelay(ctx)
		}
		if err := s.queueP2PChunk(ctx); err != nil {
			return Fact{NoFallback: true}, err
		}
		timer.Reset(time.Until(deadline))
		status, err := s.awaitChunkEvent(ctx, timer.C)
		if status != "" {
			return s.continuationReceipt(ctx, status)
		}
		if err != nil {
			return Fact{}, err
		}
	}
	s.reportProgress(s.chunks.Verified(), api.ReceiptStageLocalWritten)
	return s.waitReceipt(ctx)
}

func (s *relayContinuation) queueP2PChunk(ctx context.Context) error {
	index, ok := s.window.Next()
	if !ok {
		return nil
	}
	if err := s.policy(); err != nil {
		s.switchReason = "policy"
		return err
	}
	ct, err := s.ciphertext().ReadChunk(index)
	if err != nil {
		s.switchReason = "chunk_failed"
		return err
	}
	s.window.Write(ctx, &s.Session, index, ct)
	return nil
}

func (s *relayContinuation) awaitChunkEvent(ctx context.Context, tick <-chan time.Time) (string, error) {
	r := &s.backup
	select {
	case status := <-s.Ack:
		return status, nil
	case ack := <-s.Records:
		return s.applyChunkAck(ctx, ack), nil
	case <-s.window.Written:
		if err := s.window.WriteResult(r.result.err != nil); err != nil {
			s.switchReason = "chunk_failed"
			return "", err
		}
	case result := <-r.uploaded:
		r.finish(result)
		if result.err == nil {
			s.host.Report(s.plan.key, Update{Route: r.route})
			r.storedAt = time.Now().Add(relay.StallTimeout)
		} else {
			s.switchReason = "relay_failed"
			s.sendLog.Route(ctx, string(api.RouteP2P), s.switchReason)
		}
	case <-r.progress:
		s.reportRelayProgress()
	case <-s.Done:
		s.switchReason = "disconnected"
		return "", fault.New(api.CodeUnavailable, "peer Session disconnected")
	case <-tick:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return "", nil
}

func (s *relayContinuation) applyChunkAck(ctx context.Context, ack plugin.RelayChunkAck) string {
	if ack.TransferID != s.TransferID {
		return ""
	}
	now := time.Now()
	advanced, status := s.window.Record(ack, s.ciphertext().Size, now)
	if status == wire.ClipAckFailed {
		s.switchReason = "chunk_failed"
	}
	if advanced {
		s.sendLog.FirstProgress(ctx, string(api.RouteP2P), "receiver_bytes")
		s.backend.clearP2PSlow(s.plan.key.ID, s.initial.Connection)
		if s.backup.cancel == nil && s.window.AssistSlow(now, s.client.RecentUploadRate(now), s.ciphertext().Size) {
			s.switchReason = "slow_progress"
			s.startRelay(ctx)
		}
		if ack.Status != wire.RelayChunkAckProgress {
			s.reportProgress(s.chunks.Verified(), "")
		}
	}
	return status
}

func (s *relayContinuation) waitReceipt(ctx context.Context) (Fact, error) {
	waitCtx, stop := context.WithTimeout(ctx, relay.StallTimeout)
	defer stop()
	select {
	case status := <-s.Ack:
		return s.continuationReceipt(ctx, status)
	case <-waitCtx.Done():
	case <-s.Done:
	}
	if status := s.Poll(); status != "" {
		return s.continuationReceipt(ctx, status)
	}
	return Fact{}, fault.New(api.CodeTimeout, "peer delivery receipt is unconfirmed")
}

// A receipt can win while the writer drains or the peer reconnects.
func (s *relayContinuation) waitRecovery(ctx context.Context, attempt int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.window.Written != nil {
		select {
		case <-s.window.Written:
			s.window.Written = nil
		case status := <-s.Ack:
			return status, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if status := s.Poll(); status != "" {
		return status, nil
	}
	if attempt > 0 {
		timer := time.NewTimer(time.Duration(attempt) * relay.RetryBackoff)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case status := <-s.Ack:
			return status, nil
		case <-s.Wake:
		case <-timer.C:
		}
	}
	if s.Ready(relay.WindowReceipts) {
		return "", nil
	}
	s.backend.wakePeer(s.plan.key.ID)
	status, ok := s.Wait(ctx, relay.WindowReceipts, 5*time.Second)
	if !ok && status == "" && ctx.Err() == nil {
		return "", fault.New(api.CodeUnavailable, "peer Session did not reconnect")
	}
	return status, ctx.Err()
}

func (s *relayContinuation) recoverP2P(ctx context.Context) (res Fact, err error) {
	for attempt := 0; attempt <= HandoffMaxOfferRetries; attempt++ {
		status, waitErr := s.waitRecovery(ctx, attempt)
		if waitErr != nil {
			return Fact{}, waitErr
		}
		if status != "" {
			return s.receiptResult(ctx, status, api.RouteP2P)
		}
		// Only a failed HTTP attempt with outstanding chunks can reopen
		// the writer. Re-evaluate after each attempt in case only its
		// final receipt was lost.
		if s.window.Complete() || s.backup.result.err == nil {
			if err := s.policy(); err != nil {
				return Fact{}, err
			}
			s.Bind()
			var ack plugin.RelayHandoffAck
			ack, err = s.offerPeer(ctx)
			if err != nil {
				continue
			}
			if !ack.Accept && ack.Reason == "discarded" {
				return s.receiptResult(ctx, wire.ClipAckDiscarded, api.RouteP2P)
			}
			res, err = s.waitReceipt(ctx)
		} else {
			res, err = s.sendP2P(ctx)
		}
		if err == nil || res.Final() {
			return res, err
		}
	}
	return Fact{}, err
}

type relayContinuationUpload struct {
	cleanup bool
	err     error
}

type continuationRelay struct {
	cancel   context.CancelFunc
	uploaded <-chan relayContinuationUpload
	progress <-chan []byte
	result   relayContinuationUpload
	route    api.TransportRoute
	storedAt time.Time
}

func (r *continuationRelay) finish(result relayContinuationUpload) {
	r.uploaded = nil
	r.result = result
}

func (s *relayContinuation) startRelay(ctx context.Context) {
	route := api.RouteRelay
	if relaycrypto.CountBits(s.transferChunks().Verified(), s.env.TotalChunks) > 0 {
		route = api.RouteHybrid
	}
	s.sendLog.Route(ctx, string(route), s.switchReason)
	uploadCtx, cancel := context.WithCancel(ctx)
	uploaded := make(chan relayContinuationUpload, 1)
	progress := make(chan []byte, 1)
	s.backup = continuationRelay{cancel: cancel, uploaded: uploaded, progress: progress, route: route}
	go func() { uploaded <- s.uploadMissing(uploadCtx, s.prep, progress) }()
}

func (s *relayContinuation) stopRelay(result Fact) {
	r := &s.backup
	if r.cancel == nil {
		return
	}
	r.cancel()
	if r.uploaded != nil {
		r.finish(<-r.uploaded)
	}
	afterReceipt := result.Receipt == api.ReceiptStageRemoteReceived
	if !r.result.cleanup || result.Receipt == api.ReceiptStageRelayStored || afterReceipt && result.Route != api.RouteP2P {
		return
	}
	client, route, transferID := s.client, s.plan.route, s.env.TransferID
	e := s.backend.s
	e.rt.Lock()
	runCtx := e.rt.Run()
	e.rt.Unlock()
	if afterReceipt && runCtx != nil && e.rt.AdmitWorkers(1) {
		go func() {
			defer e.rt.Workers.Done()
			deleteRelayTransfer(runCtx, client, route, transferID)
		}()
		return
	}
	deleteRelayTransfer(context.Background(), client, route, transferID)
}

func (s *relayContinuation) continuationReceipt(ctx context.Context, status string) (Fact, error) {
	route := api.RouteP2P
	r := &s.backup
	if r.cancel != nil {
		if s.chunks.HasCommit() || !s.window.IssuedAll() {
			route = r.route
		}
		defer r.cancel()
	}
	return s.receiptResult(ctx, status, route)
}

func (s *relayContinuation) reportRelayProgress() {
	s.reportProgress(s.chunks.Covered(), "")
	s.host.Report(s.plan.key, Update{Route: s.backup.route})
}

func (s *relayContinuation) storedRelay(ctx context.Context) (Fact, error) {
	if err := ctx.Err(); err != nil {
		return Fact{}, err
	}
	if err := s.policy(); err != nil {
		return Fact{}, err
	}
	if !s.chunks.HasCommit() {
		// A completed Relay job may have skipped every chunk after P2P
		// caught up. Query the receipt since nothing was stored by Relay.
		return s.recoverP2P(ctx)
	}
	return Fact{Receipt: api.ReceiptStageRelayStored, Route: s.backup.route}, nil
}

func (s *relayContinuation) sendMissingOverRelay(ctx context.Context) (Fact, error) {
	if err := ctx.Err(); err != nil {
		return Fact{}, err
	}
	if status := s.Poll(); status != "" {
		return s.continuationReceipt(ctx, status)
	}
	r := &s.backup
	if r.cancel == nil {
		s.startRelay(ctx)
	}
	// The P2P window is no longer running. Relay can take any missing block.
	s.chunks.ReleaseHeld()
	if s.Done == nil {
		s.Bind()
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for r.uploaded != nil {
		select {
		case status := <-s.Ack:
			return s.continuationReceipt(ctx, status)
		case <-s.Done:
			if status := s.Poll(); status != "" {
				return s.continuationReceipt(ctx, status)
			}
			s.Bind()
		case <-s.Wake:
			if s.Done == nil {
				s.Bind()
			}
		case <-r.progress:
			s.reportRelayProgress()
		case result := <-r.uploaded:
			r.finish(result)
		case <-ticker.C:
			if err := s.policy(); err != nil {
				return Fact{}, err
			}
		case <-ctx.Done():
			return Fact{}, ctx.Err()
		}
	}

	if status := s.Poll(); status != "" {
		return s.continuationReceipt(ctx, status)
	}
	if r.result.err == nil {
		s.host.Report(s.plan.key, Update{Route: r.route})
		if s.Done != nil {
			res, err := s.waitReceipt(ctx)
			if res.Final() {
				return res, err
			}
		}
		return s.storedRelay(ctx)
	}
	if s.switchReason != "relay_failed" {
		s.sendLog.Route(ctx, string(api.RouteP2P), "relay_failed")
	}
	res, err := s.recoverP2P(ctx)
	if err == nil || res.Final() {
		return res, err
	}
	if ctx.Err() != nil {
		return Fact{}, ctx.Err()
	}
	return Fact{Route: r.route}, relayContinuationError(r.result.err)
}

func (s *relayContinuation) uploadMissing(ctx context.Context, prep *relayclient.CreatePreparation, progress chan []byte) (res relayContinuationUpload) {
	span := s.client.Quality().Start()
	defer func() { span.End("mixed", relayclient.Result(res.err), s.env.TotalCiphertextBytes) }()
	started := time.Now()
	var batch relay.Batch
	var chunksStarted time.Time
	defer func() {
		attrs := []slog.Attr{
			slog.String("duration_us", strconv.FormatInt(time.Since(started).Microseconds(), 10)),
			slog.String("total_chunks", strconv.Itoa(s.env.TotalChunks)),
			slog.String("relay_chunks", strconv.Itoa(batch.Len())),
			slog.String("workers", strconv.Itoa(batch.Workers)),
		}
		if !chunksStarted.IsZero() {
			attrs = append(attrs, slog.String("chunks_duration_us", strconv.FormatInt(time.Since(chunksStarted).Microseconds(), 10)))
		}
		relayclient.LogSendStep(ctx, s.backend.s.log, "relay_upload", "", res.err, attrs...)
	}()
	if err := s.relayPolicy(); err != nil {
		return relayContinuationUpload{err: err}
	}
	plan := s.plan
	coordinator := s.backend.s.Relay
	if _, _, official := coordinator.Directory(ctx, false); official {
		client, _, ok := coordinator.OutboundClient(ctx, plan.route, true)
		if !ok || client != s.client {
			return relayContinuationUpload{err: fault.Retryable(fault.New(api.CodeUnavailable, "relay route or credential is unavailable"))}
		}
	}
	if err := s.backend.authorizeCatchupSend(ctx, plan.key.ID, plan.view); err != nil {
		return relayContinuationUpload{err: err}
	}
	if _, ok := coordinator.CurrentPeerRoute(plan.route); !ok {
		return relayContinuationUpload{err: fault.Retryable(fault.New(api.CodeUnavailable, "relay route is unavailable"))}
	}
	out, err := s.client.CreateTransfer(ctx, plan.route.MailboxID, plan.route.DeliveryToken, s.env, prep)
	if err != nil {
		return relayContinuationUpload{cleanup: !relay.CreateRejected(err), err: err}
	}
	batch = relay.NewUpload(s.client, plan.delivery(s.env), out.UploadURLs).Batch(s.transferChunks(), nil)
	if batch.Len() == 0 {
		return relayContinuationUpload{cleanup: true}
	}
	chunksStarted = time.Now()
	err = batch.Run(ctx, s, func(_ int) {
		// One wakeup suffices. The owner reads the latest union of both routes.
		select {
		case progress <- nil:
		default:
		}
	})
	return relayContinuationUpload{cleanup: true, err: cmp.Or(err, ctx.Err())}
}

// ReadChunk rechecks the live send policy before each Relay read. The P2P
// writer uses the same sealed file under its own Session policy.
func (s *relayContinuation) markSlow(reason string) {
	s.switchReason = reason
	if s.backup.cancel != nil || s.Peer == "" || s.initial.Connection == "" {
		return
	}
	s.backend.p2pSlow.Store(s.Peer, p2pSlowEntry{conn: s.initial.Connection, until: time.Now().Add(p2pSlowCooldown)})
}

func (s *relayContinuation) ReadChunk(index int) ([]byte, error) {
	if err := s.relayPolicy(); err != nil {
		return nil, err
	}
	return s.ciphertext().ReadChunk(index)
}

func (s *relayContinuation) relayPolicy() error {
	if err := s.policy(); err != nil {
		return err
	}
	rc := s.backend.s.Relay
	maxBytes, active := rc.Load().LimitFor(s.client)
	if !active {
		return fault.New(api.CodeUnavailable, "relay route is unavailable")
	}
	if _, _, official := rc.Directory(context.Background(), false); !official {
		if _, ok := rc.CurrentPeerRoute(s.plan.route); !ok {
			return fault.New(api.CodeUnavailable, "relay route changed during transfer")
		}
	}
	if (s.plan.route.MaxBytes > 0 && s.env.TotalCiphertextBytes > s.plan.route.MaxBytes) || s.env.TotalCiphertextBytes > maxBytes {
		return fault.New(api.CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}
	return nil
}

func relayContinuationError(err error) error {
	if failure, ok := errors.AsType[*relayclient.Error](err); ok {
		switch failure.Status {
		case http.StatusTooManyRequests:
			return fault.Retryable(fault.New(api.CodeResourceExhausted, "relay quota or rate limit reached"))
		case http.StatusRequestEntityTooLarge:
			return fault.New(api.CodeLimitExceeded, "relay refused the encrypted payload size")
		}
	}
	return err
}
