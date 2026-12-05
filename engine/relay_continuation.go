package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	p2pChunkStallTimeout      = 3 * time.Second
	p2pSlowSwitchMinRemaining = 256 << 10
	p2pSlowSwitchMinBPS       = 256 << 10
	p2pSlowSwitchMinETA       = 2 * time.Second
	p2pRecoverySessionWait    = 5 * time.Second
	p2pSlowCooldown           = 60 * time.Second
	p2pBypassRTTMs            = 200
	p2pBypassRTTMaxAge        = 2 * time.Minute
)

func (b *peerProcBackend) markP2PSlow(peerID, conn string) {
	if peerID == "" || conn == "" {
		return
	}
	b.p2pSlowMu.Lock()
	if b.p2pSlow == nil {
		b.p2pSlow = make(map[string]p2pSlowEntry)
	}
	b.p2pSlow[peerID] = p2pSlowEntry{conn: conn, until: time.Now().Add(p2pSlowCooldown)}
	b.p2pSlowMu.Unlock()
}

func (b *peerProcBackend) clearP2PSlow(peerID, conn string) {
	b.p2pSlowMu.Lock()
	if entry, ok := b.p2pSlow[peerID]; ok && (conn == "" || entry.conn == conn) {
		delete(b.p2pSlow, peerID)
	}
	b.p2pSlowMu.Unlock()
}

func (b *peerProcBackend) p2pBypassReason(ctx context.Context, s session, directAvailable bool) string {
	now := time.Now()
	b.p2pSlowMu.Lock()
	entry, ok := b.p2pSlow[s.peerID]
	if ok {
		if entry.conn != s.conn || !now.Before(entry.until) {
			delete(b.p2pSlow, s.peerID)
			ok = false
		}
	}
	b.p2pSlowMu.Unlock()
	if ok {
		return "slow_cooldown"
	}
	snaps := b.linkSnapshots()
	st, found := snaps[s.peerID]
	if !found || st.State != rpc.LinkStateConnected || st.Path == rpc.LinkPathDirect {
		return ""
	}
	fresh := st.LastCheckedMs > 0 && now.Sub(time.UnixMilli(st.LastCheckedMs)) <= p2pBypassRTTMaxAge
	if fresh {
		if st.LatencyMs >= p2pBypassRTTMs {
			return "high_rtt"
		}
		return ""
	}
	if !directAvailable {
		return ""
	}
	// Fresh session with no recent RTT measurement yet: run a bounded non-destructive
	// probe so a high-RTT DERP link bypasses P2P immediately instead of stalling 3s.
	probeCtx, cancel := context.WithCancel(ctx)
	var timedOut bool
	var mu sync.Mutex
	timer := time.AfterFunc(p2pBypassRTTMs*time.Millisecond, func() {
		mu.Lock()
		timedOut = true
		mu.Unlock()
		cancel()
	})
	res, supported, _ := b.probePeers(probeCtx, []string{s.peerID})
	timer.Stop()
	cancel()
	if !supported || ctx.Err() != nil {
		return ""
	}
	mu.Lock()
	exceeded := timedOut
	mu.Unlock()
	if exceeded {
		b.markP2PSlow(s.peerID, s.conn)
		return "high_rtt"
	}
	for _, r := range res {
		if r.PeerID == s.peerID && r.State == rpc.LinkStateConnected && r.Path != rpc.LinkPathDirect && r.LatencyMs >= p2pBypassRTTMs {
			b.markP2PSlow(s.peerID, s.conn)
			return "high_rtt"
		}
	}
	return ""
}

type relayContinuation struct {
	backend   *peerProcBackend
	bridge    plugin.PeerRelayHandoffBridge
	initial   session
	plan      relayPlan
	client    *relayclient.Client
	host      backendHost
	env       relaycrypto.Envelope
	offer     plugin.RelayHandoffOffer
	spool     *os.File
	headerLen int64

	remoteHave     []byte
	localBytes     int64
	offerAccepted  bool
	receiptPending bool
	receipt        <-chan string
	sessionEnd     <-chan struct{}
	unregister     func()
	wake           <-chan struct{}
}

func (b *peerProcBackend) sendP2PFirst(parent context.Context, initial session, view backendView, traceParent string, k targetKey, h backendHost, queued time.Time) (relaySendResult, error, bool) {
	started := time.Now()
	e := b.e
	bridge := e.relay.handoffBridge(b.id)
	if bridge == nil {
		return relaySendResult{}, nil, false
	}
	connected, handoff, clipAck, chunkAck := bridge.PeerHandoffCaps(initial.peerID)
	if !connected || !handoff || !clipAck || !chunkAck || !b.peerDeliveryAuthorized(initial) {
		return relaySendResult{}, nil, false
	}
	clip := b.wireClipOf(view)
	if clip.HedgeEligible() {
		return relaySendResult{}, nil, false
	}
	client, _, limit, ok := e.relay.snapshotClient()
	if !ok || view.set.total >= limit {
		return relaySendResult{}, nil, false
	}
	device, err := e.st.Device(initial.peerID)
	if err != nil {
		return relaySendResult{}, nil, false
	}
	route, err := e.st.RelayRoute(initial.peerID)
	if err != nil || route.MailboxID == "" || route.DeliveryToken == "" || client.ValidatePeerOrigin(route.RelayOrigin) != nil {
		return relaySendResult{}, nil, false
	}
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	clip.TraceParent = traceParent
	header, err := relaycrypto.EncodePlaintextHeader(clip)
	if err != nil {
		return relaySendResult{}, nil, false
	}
	plainTotal := int64(len(header)) + view.set.total
	chunkSize, chunks, err := relaycrypto.ChunkParams(plainTotal)
	if plainTotal > relaycrypto.MinChunkSize && plainTotal <= relaycrypto.SingleChunkThreshold {
		chunkSize = relaycrypto.MinChunkSize
		chunks = int((plainTotal + int64(chunkSize) - 1) / int64(chunkSize))
	}
	ciphertextBytes := plainTotal + int64(chunks)*relaycrypto.GCMTagSize
	if err != nil || ciphertextBytes > limit || !e.startOnlineRelaySend(view.set.c) {
		return relaySendResult{}, nil, false
	}
	defer e.finishOnlineRelaySend(view.set.c)
	if !e.tryReserveStored(ciphertextBytes) {
		return relaySendResult{}, nil, false
	}
	defer func() {
		e.cs.mu.Lock()
		e.cs.stored -= ciphertextBytes
		e.cs.mu.Unlock()
	}()

	ctx, stop := context.WithTimeout(parent, relaycrypto.DefaultTTL)
	defer stop()
	plan := relayPlan{peerID: initial.peerID, peerPK: device.PublicKey, route: route, effectiveMax: limit, key: k, view: view, clip: clip}
	if err := b.continuationPolicy(plan, initial); err != nil {
		return relaySendResult{}, err, true
	}
	directMax, directKnown := client.DirectMaxBytes()
	directAvailable := directKnown && directMax > 0 && plainTotal <= relaycrypto.SingleChunkThreshold && plainTotal+relaycrypto.GCMTagSize <= directMax
	if reason := b.p2pBypassReason(ctx, initial, directAvailable); reason != "" {
		if e.log != nil && e.log.Enabled(ctx, slog.LevelDebug) {
			relayclient.LogSendStep(ctx, e.log, "p2p_attempt", "succeeded", nil,
				slog.String("duration_us", "0"),
				slog.String("offer_us", "0"),
				slog.String("total_chunks", "0"),
				slog.String("p2p_chunks", "0"),
				slog.String("verified_bps", "0"),
				slog.String("switch_reason", reason),
			)
		}
		res, relayErr := b.sendViaRelay(ctx, plan, h, queued)
		if relayErr == nil || res.state != "" || ctx.Err() != nil {
			return res, relayErr, true
		}
		b.clearP2PSlow(initial.peerID, initial.conn)
		return relaySendResult{}, nil, false
	}
	checked := time.Now()
	// The manifest needs every ciphertext hash up front. Keep memory bounded
	// by spooling the sealed chunks in the Engine-owned staging directory.
	if err := os.MkdirAll(e.recvDir(), 0o700); err != nil {
		return relaySendResult{}, nil, false
	}
	spool, err := os.CreateTemp(e.recvDir(), "outgoing-relay-*")
	if err != nil {
		return relaySendResult{}, nil, false
	}
	defer func() {
		_ = spool.Close()
		_ = os.Remove(spool.Name())
	}()
	var spoolErr error
	env, prep, err := e.sealRelayPayload(ctx, client.Origin(), plan, header, chunkSize, chunks, func(_ int, ciphertext []byte) error {
		_, spoolErr = spool.Write(ciphertext)
		return spoolErr
	})
	if spoolErr != nil {
		return relaySendResult{}, nil, false
	}
	if err != nil {
		return relaySendResult{}, err, true
	}
	prep.Queue, prep.Checks = started.Sub(queued), checked.Sub(started)
	envelope, err := json.Marshal(env)
	if err != nil {
		return relaySendResult{}, err, true
	}
	empty, _ := relaycrypto.NewBitmap(chunks)
	wake, unwake := e.relay.watchPeerUp(initial.peerID)
	defer unwake()
	s := relayContinuation{
		backend: b, bridge: bridge, initial: initial, plan: plan, client: client, host: h,
		env: env, spool: spool, headerLen: int64(len(header)), remoteHave: empty, unregister: func() {}, wake: wake,
		offer: plugin.RelayHandoffOffer{TransferID: env.TransferID, EnvelopeJSON: envelope, RelayUploadedBitmap: relaycrypto.EncodeBitmap(empty)},
	}
	defer func() { s.unregister() }()
	res, err := s.sendP2P(ctx, true)
	var refused *continuationOfferRefusal
	if errors.As(err, &refused) {
		switch refused.reason {
		case "unsupported", "unavailable", "resource_exhausted":
			// A cached profile can outlive receiver readiness. The
			// receiver refused the offer before opening a delivery.
			return relaySendResult{}, nil, false
		default:
			return res, err, true
		}
	} else if err == nil || res.state != "" {
		return res, err, true
	}
	if s.receiptPending {
		res, err := s.recoverP2P(ctx, true)
		return res, err, true
	}
	if !s.offerAccepted && directAvailable {
		res, relayErr := b.sendViaRelay(ctx, plan, h, queued)
		if relayErr == nil || res.state != "" || ctx.Err() != nil {
			return res, relayErr, true
		}
	}
	res, relayErr := s.sendMissingOverRelay(ctx, prep)
	return res, relayErr, true
}

func (b *peerProcBackend) continuationPolicy(p relayPlan, initial session) error {
	rev, trusted := b.trustRevision(p.peerID)
	if !trusted || rev != initial.trustRev || !b.syncEnabled(p.peerID) {
		return newErr(CodePermissionDenied, "peer binding no longer allows this transfer")
	}
	e := b.e
	e.mu.Lock()
	running := e.needRunningLocked()
	enabled, limits := e.settings.Value.Sync.Enabled, e.settings.Value.Limits
	e.mu.Unlock()
	if running != nil {
		return running
	}
	if !enabled {
		return newErr(CodeSyncDisabled, "sync was turned off during transfer")
	}
	policy := e.policyOf(b.id)
	if !p.view.manual {
		policy = applyBindingSendPolicy(policy, b.bindingPolicy(p.peerID))
	}
	for _, part := range p.view.set.parts {
		if !syncAllowsPart(part, policy) {
			return newErr(CodeSyncDisabled, "local sync policy no longer allows this transfer")
		}
	}
	if err := checkLimits(p.view.set, limits); err != nil {
		return err
	}
	return nil
}

type continuationOfferRefusal struct{ reason string }

func (e *continuationOfferRefusal) Error() string { return "peer refused the transfer assembly" }

func (s *relayContinuation) bindReceipt() {
	s.unregister()
	s.receipt, s.sessionEnd, s.unregister, _ = s.bridge.RegisterRelayClipAckWaiter(s.plan.peerID, s.env.TransferID)
}

func (s *relayContinuation) receiptResult(ctx context.Context, status string, route TransportRoute) (relaySendResult, error) {
	if err := ctx.Err(); err != nil {
		return relaySendResult{state: TargetFailed, route: route}, err
	}
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		return relaySendResult{state: TargetFailed, route: route}, err
	}
	switch status {
	case wire.ClipAckReceived:
		return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRemoteReceived, route: route}, nil
	case wire.ClipAckDiscarded:
		return relaySendResult{state: TargetDiscarded, receiptStage: ReceiptStageRemoteDiscarded, route: route}, nil
	default:
		return relaySendResult{state: TargetFailed, route: route}, newErr(CodeUnavailable, "receiver could not commit the transfer")
	}
}

func (s *relayContinuation) chunkSize(index int) int64 {
	stride := int64(s.env.ChunkSize + relaycrypto.GCMTagSize)
	return min(stride, s.env.TotalCiphertextBytes-int64(index)*stride)
}

func (s *relayContinuation) readChunk(index int) ([]byte, error) {
	ct := make([]byte, s.chunkSize(index))
	_, err := s.spool.ReadAt(ct, int64(index)*int64(s.env.ChunkSize+relaycrypto.GCMTagSize))
	return ct, err
}

func (s *relayContinuation) reportProgress(marked []byte, stage ReceiptStage) {
	var sent int64
	for i := 0; i < s.env.TotalChunks; i++ {
		if relaycrypto.HasBit(marked, i) {
			header := max(s.headerLen-int64(i)*int64(s.env.ChunkSize), 0)
			sent += max(s.chunkSize(i)-relaycrypto.GCMTagSize-header, 0)
		}
	}
	s.localBytes = max(s.localBytes, sent)
	s.host.ReportProgress(s.plan.key, stage, TransferProgress{
		BytesSent: s.localBytes, TotalBytes: s.plan.view.set.total, PartCount: len(s.plan.view.set.parts),
	})
}

type continuationP2PStats struct {
	verifiedBytes int64
	verifiedTime  time.Duration
	switchReason  string
}

// sendP2P sends at most one unacknowledged chunk. Recovery uses the fresh
// offer's bitmap to resume an existing assembly, even after session replacement.
func (s *relayContinuation) sendP2P(ctx context.Context, initialAttempt bool) (_ relaySendResult, retErr error) {
	p2pStarted := time.Now()
	var offerDur time.Duration
	stats := continuationP2PStats{switchReason: "none"}
	defer func() {
		logger := s.backend.e.log
		if logger == nil || !logger.Enabled(ctx, slog.LevelDebug) {
			return
		}
		var bps int64
		if stats.verifiedBytes > 0 && stats.verifiedTime > 0 {
			bps = int64(float64(stats.verifiedBytes) / stats.verifiedTime.Seconds())
		}
		result := "succeeded"
		var logErr error
		if retErr != nil {
			switch {
			case stats.switchReason == "slow":
				result = "succeeded"
			case errors.Is(retErr, context.Canceled):
				result = "cancelled"
			default:
				result = "failed"
				logErr = retErr
			}
		}
		attrs := []slog.Attr{
			slog.String("duration_us", strconv.FormatInt(time.Since(p2pStarted).Microseconds(), 10)),
			slog.String("offer_us", strconv.FormatInt(offerDur.Microseconds(), 10)),
			slog.String("total_chunks", strconv.Itoa(s.env.TotalChunks)),
			slog.String("p2p_chunks", strconv.Itoa(relaycrypto.CountBits(s.remoteHave, s.env.TotalChunks))),
			slog.String("verified_bps", strconv.FormatInt(bps, 10)),
			slog.String("switch_reason", stats.switchReason),
		}
		relayclient.LogSendStep(ctx, logger, "p2p_attempt", result, logErr, attrs...)
	}()
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		stats.switchReason = "policy"
		return relaySendResult{state: TargetFailed}, err
	}
	if !s.peerReady() {
		stats.switchReason = "disconnected"
		return relaySendResult{}, newErr(CodeUnavailable, "no eligible peer session")
	}
	s.bindReceipt()
	acks, done, closeAcks, ok := s.bridge.RegisterRelayChunkAckWaiter(s.plan.peerID, s.env.TransferID)
	defer closeAcks()
	if !ok || s.sessionEnd != done {
		stats.switchReason = "disconnected"
		return relaySendResult{}, newErr(CodeUnavailable, "peer session changed before handoff")
	}
	offerStarted := time.Now()
	offerCtx, stop := context.WithTimeout(ctx, p2pChunkStallTimeout)
	ack, err := s.bridge.SendRelayHandoffOffer(offerCtx, s.plan.peerID, s.offer)
	stop()
	offerDur = time.Since(offerStarted)
	if err != nil {
		stats.switchReason = "offer_failed"
		if errors.Is(err, context.DeadlineExceeded) {
			stats.switchReason = "timeout"
		}
		if initialAttempt {
			s.backend.markP2PSlow(s.plan.peerID, s.initial.conn)
		}
		return relaySendResult{}, err
	}
	select {
	case <-done:
		stats.switchReason = "disconnected"
		return relaySendResult{}, newErr(CodeUnavailable, "peer session changed during handoff")
	default:
	}
	if !ack.Accept {
		switch ack.Reason {
		case "discarded", "policy", "permission_denied", "limit_exceeded":
			return s.receiptResult(ctx, wire.ClipAckDiscarded, RouteP2P)
		default:
			stats.switchReason = "offer_refused"
			return relaySendResult{}, &continuationOfferRefusal{ack.Reason}
		}
	}
	s.offerAccepted = true
	have, err := relaycrypto.DecodeBitmap(ack.HaveBitmap, s.env.TotalChunks)
	if err != nil {
		stats.switchReason = "offer_failed"
		return relaySendResult{state: TargetFailed}, newErr(CodeUnavailable, "invalid peer handoff bitmap")
	}
	return s.sendP2PChunks(ctx, initialAttempt, acks, done, have, &stats)
}

func (s *relayContinuation) sendP2PChunks(ctx context.Context, initialAttempt bool, acks <-chan plugin.RelayChunkAck, done <-chan struct{}, have []byte, stats *continuationP2PStats) (relaySendResult, error) {
	for i := range s.env.TotalChunks {
		if relaycrypto.HasBit(have, i) {
			continue
		}
		if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
			stats.switchReason = "policy"
			return relaySendResult{state: TargetFailed}, err
		}
		select {
		case status := <-s.receipt:
			return s.receiptResult(ctx, status, RouteP2P)
		case <-done:
			stats.switchReason = "disconnected"
			return relaySendResult{}, newErr(CodeUnavailable, "peer session disconnected")
		default:
		}
		ct, err := s.readChunk(i)
		if err != nil {
			stats.switchReason = "chunk_failed"
			return relaySendResult{state: TargetFailed}, err
		}
		started := time.Now()
		status, acknowledged, terminal, err := s.sendChunk(ctx, acks, i, ct, initialAttempt)
		if terminal {
			return s.receiptResult(ctx, status, RouteP2P)
		}
		if err != nil {
			stats.switchReason = "chunk_failed"
			if errors.Is(err, context.DeadlineExceeded) {
				stats.switchReason = "timeout"
				if initialAttempt {
					s.backend.markP2PSlow(s.plan.peerID, s.initial.conn)
				}
			}
			return relaySendResult{}, err
		}
		if status == wire.RelayChunkAckCompleted {
			break
		}
		relaycrypto.SetBit(have, i)
		if acknowledged {
			relaycrypto.SetBit(s.remoteHave, i)
			stats.verifiedBytes += int64(len(ct) - relaycrypto.GCMTagSize)
			stats.verifiedTime += time.Since(started)
		}
		s.reportProgress(have, "")
		if initialAttempt && s.slow(stats.verifiedBytes, stats.verifiedTime) {
			stats.switchReason = "slow"
			s.backend.markP2PSlow(s.plan.peerID, s.initial.conn)
			return relaySendResult{}, newErr(CodeUnavailable, "verified peer progress is below the continuation threshold")
		}
	}
	s.reportProgress(have, ReceiptStageLocalWritten)
	s.receiptPending = true
	return s.waitReceipt(ctx, RouteP2P)
}

func (s *relayContinuation) peerReady() bool {
	connected, handoff, clipAck, chunkAck := s.bridge.PeerHandoffCaps(s.plan.peerID)
	return connected && handoff && clipAck && chunkAck
}

func (s *relayContinuation) sendChunk(ctx context.Context, acks <-chan plugin.RelayChunkAck, index int, ciphertext []byte, initialAttempt bool) (status string, recorded, terminal bool, err error) {
	chunkCtx := ctx
	var stop context.CancelFunc
	if initialAttempt {
		chunkCtx, stop = context.WithTimeout(ctx, p2pChunkStallTimeout)
		defer stop()
	}
	writeErr := s.bridge.SendRelayChunk(chunkCtx, s.plan.peerID, s.env.TransferID, index, ciphertext)
	if !initialAttempt {
		// Keep the normal body inactivity deadline when Relay is
		// unavailable. Bound only the subsequent wait for verification.
		chunkCtx, stop = context.WithTimeout(ctx, p2pChunkStallTimeout)
		defer stop()
	}
	for {
		// Prefer an already queued chunk acknowledgement over disconnect.
		select {
		case ack := <-acks:
			if status, recorded, terminal, err, valid := s.checkChunkAck(ack, index); valid {
				return status, recorded, terminal, err
			}
			continue
		default:
		}
		select {
		case status := <-s.receipt:
			return status, false, true, nil
		default:
		}
		if writeErr != nil {
			return "", false, false, writeErr
		}
		select {
		case ack := <-acks:
			if status, recorded, terminal, err, valid := s.checkChunkAck(ack, index); valid {
				return status, recorded, terminal, err
			}
		case status := <-s.receipt:
			return status, false, true, nil
		case <-s.sessionEnd:
			writeErr = newErr(CodeUnavailable, "peer session disconnected")
		case <-chunkCtx.Done():
			writeErr = chunkCtx.Err()
		}
	}
}

func (s *relayContinuation) checkChunkAck(ack plugin.RelayChunkAck, index int) (status string, recorded, terminal bool, err error, valid bool) {
	if ack.Index != index || ack.TransferID != s.env.TransferID {
		return "", false, false, nil, false
	}
	switch ack.Status {
	case wire.RelayChunkAckRecorded, wire.RelayChunkAckDuplicate:
		have, err := relaycrypto.DecodeBitmap(ack.HaveBitmap, s.env.TotalChunks)
		if err == nil && relaycrypto.HasBit(have, index) {
			return ack.Status, ack.Status == wire.RelayChunkAckRecorded, false, nil, true
		}
	case wire.RelayChunkAckCompleted:
		return ack.Status, false, false, nil, true
	case wire.RelayChunkAckDiscarded:
		return wire.ClipAckDiscarded, false, true, nil, true
	case wire.RelayChunkAckRejected:
		return "", false, false, newErr(CodeUnavailable, "peer rejected the encrypted chunk"), true
	}
	return "", false, false, nil, false
}

func (s *relayContinuation) slow(verifiedBytes int64, elapsed time.Duration) bool {
	if verifiedBytes == 0 || elapsed <= 0 {
		return false
	}
	var remaining int64
	for i := 0; i < s.env.TotalChunks; i++ {
		if !relaycrypto.HasBit(s.remoteHave, i) {
			remaining += s.chunkSize(i) - relaycrypto.GCMTagSize
		}
	}
	bps := float64(verifiedBytes) / elapsed.Seconds()
	return remaining >= p2pSlowSwitchMinRemaining && bps < p2pSlowSwitchMinBPS &&
		float64(remaining)/bps > p2pSlowSwitchMinETA.Seconds()
}

func (s *relayContinuation) waitReceipt(ctx context.Context, route TransportRoute) (relaySendResult, error) {
	waitCtx, stop := context.WithTimeout(ctx, p2pChunkStallTimeout)
	defer stop()
	select {
	case status := <-s.receipt:
		return s.receiptResult(ctx, status, route)
	case <-waitCtx.Done():
	case <-s.sessionEnd:
	}
	select {
	case status := <-s.receipt:
		return s.receiptResult(ctx, status, route)
	default:
		return relaySendResult{}, newErr(CodeTimeout, "peer delivery receipt is unconfirmed")
	}
}

func (s *relayContinuation) recoverP2P(ctx context.Context, queryOnly bool) (relaySendResult, error) {
	var lastErr error
	for attempt := 0; attempt <= maxHandoffOfferRetries; attempt++ {
		if ctx.Err() != nil {
			return relaySendResult{}, ctx.Err()
		}
		select {
		case status := <-s.receipt:
			return s.receiptResult(ctx, status, RouteP2P)
		default:
		}
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt) * relayReconnectMinBackoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return relaySendResult{}, ctx.Err()
			case <-s.wake:
			case <-timer.C:
			}
			timer.Stop()
		}
		if !s.peerReady() {
			s.backend.wakePeer(s.plan.peerID)
			wait := time.NewTimer(p2pRecoverySessionWait)
			for !s.peerReady() {
				select {
				case status := <-s.receipt:
					wait.Stop()
					return s.receiptResult(ctx, status, RouteP2P)
				case <-ctx.Done():
					wait.Stop()
					return relaySendResult{}, ctx.Err()
				case <-s.wake:
					continue
				case <-wait.C:
				}
				break
			}
			wait.Stop()
			if !s.peerReady() {
				return relaySendResult{}, newErr(CodeUnavailable, "peer session did not reconnect")
			}
		}
		if !queryOnly {
			res, err := s.sendP2P(ctx, false)
			if err == nil || res.state != "" {
				return res, err
			}
			lastErr = err
			continue
		}
		if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
			return relaySendResult{}, err
		}
		s.bindReceipt()
		queryCtx, stop := context.WithTimeout(ctx, p2pChunkStallTimeout)
		ack, err := s.bridge.SendRelayHandoffOffer(queryCtx, s.plan.peerID, s.offer)
		stop()
		if err == nil && !ack.Accept && ack.Reason == "discarded" {
			return s.receiptResult(ctx, wire.ClipAckDiscarded, RouteP2P)
		}
		if err == nil {
			res, err := s.waitReceipt(ctx, RouteP2P)
			if err == nil || res.state != "" {
				return res, err
			}
			lastErr = err
		} else {
			lastErr = err
		}
	}
	return relaySendResult{}, lastErr
}

type relayContinuationUpload struct {
	cleanup bool
	err     error
}

func (s *relayContinuation) sendMissingOverRelay(ctx context.Context, prep *relayclient.CreatePreparation) (relaySendResult, error) {
	if err := ctx.Err(); err != nil {
		return relaySendResult{}, err
	}
	recorded := relaycrypto.CountBits(s.remoteHave, s.env.TotalChunks)
	route := RouteRelay
	if recorded > 0 {
		route = RouteHybrid
	}
	select {
	case status := <-s.receipt:
		return s.receiptResult(ctx, status, RouteP2P)
	default:
	}
	uploadCtx, cancel := context.WithCancel(ctx)
	uploaded := make(chan relayContinuationUpload, 1)
	progress := make(chan []byte, 1)
	go func() { uploaded <- s.uploadMissing(uploadCtx, prep, progress) }()
	var result relayContinuationUpload
	var finished, keepStored bool
	defer func() {
		cancel()
		if !finished {
			result = <-uploaded
		}
		if result.cleanup && !keepStored {
			cleanCtx, stop := context.WithTimeout(context.Background(), relayCleanupTimeout)
			defer stop()
			_ = s.client.DeleteTransferAsSender(cleanCtx, s.plan.route.MailboxID, s.plan.route.DeliveryToken, s.env.TransferID)
		}
	}()
	finishReceipt := func(status string) (relaySendResult, error) {
		res, err := s.receiptResult(ctx, status, route)
		// If the receiver needed more than the one outstanding P2P
		// chunk, it consumed Relay data and owns the mailbox ACK. Also
		// leave cleanup to the receiver once all uploads succeeded.
		if res.state == TargetSent && (s.env.TotalChunks-recorded > 1 || finished && result.err == nil) {
			keepStored = true
		}
		return res, err
	}
	// Preserve the active receipt waiter while Relay makes progress. Rebind on
	// reconnect so the receiver can report its commit over the new session.
	if s.sessionEnd == nil {
		s.bindReceipt()
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for !finished {
		select {
		case status := <-s.receipt:
			return finishReceipt(status)
		case <-s.sessionEnd:
			select {
			case status := <-s.receipt:
				return finishReceipt(status)
			default:
			}
			s.bindReceipt()
		case <-s.wake:
			if s.sessionEnd == nil {
				s.bindReceipt()
			}
		case have := <-progress:
			s.reportProgress(have, "")
			s.host.ReportRoute(s.plan.key, route)
		case result = <-uploaded:
			finished = true
		case <-ticker.C:
			if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
				return relaySendResult{}, err
			}
		case <-ctx.Done():
			return relaySendResult{}, ctx.Err()
		}
	}

	select {
	case status := <-s.receipt:
		return finishReceipt(status)
	default:
	}
	if result.err == nil {
		s.host.ReportRoute(s.plan.key, route)
		if s.sessionEnd != nil {
			res, err := s.waitReceipt(ctx, route)
			if res.state != "" {
				keepStored = res.state == TargetSent
				return res, err
			}
		}
		if err := ctx.Err(); err != nil {
			return relaySendResult{}, err
		}
		if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
			return relaySendResult{}, err
		}
		keepStored = true
		return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRelayStored, route: route}, nil
	}
	res, err := s.recoverP2P(ctx, false)
	if err == nil || res.state != "" {
		return res, err
	}
	if ctx.Err() != nil {
		return relaySendResult{}, ctx.Err()
	}
	return relaySendResult{route: route}, relayContinuationError(result.err)
}

func (s *relayContinuation) uploadMissing(ctx context.Context, prep *relayclient.CreatePreparation, progress chan []byte) (res relayContinuationUpload) {
	started := time.Now()
	var (
		chunksStarted time.Time
		relayChunks   int
		workers       int
	)
	defer func() {
		attrs := []slog.Attr{
			slog.String("duration_us", strconv.FormatInt(time.Since(started).Microseconds(), 10)),
			slog.String("total_chunks", strconv.Itoa(s.env.TotalChunks)),
			slog.String("relay_chunks", strconv.Itoa(relayChunks)),
			slog.String("workers", strconv.Itoa(workers)),
		}
		if !chunksStarted.IsZero() {
			attrs = append(attrs, slog.String("chunks_duration_us", strconv.FormatInt(time.Since(chunksStarted).Microseconds(), 10)))
		}
		relayclient.LogSendStep(ctx, s.backend.e.log, "relay_upload", "", res.err, attrs...)
	}()
	if err := s.relayPolicy(); err != nil {
		return relayContinuationUpload{err: err}
	}
	plan := s.plan
	out, err := s.client.CreateTransfer(ctx, plan.route.MailboxID, plan.route.DeliveryToken, s.env, prep)
	if err != nil {
		var failure *relayclient.Error
		rejected := errors.As(err, &failure) && failure.Status >= 400 && failure.Status < 500 && failure.Status != http.StatusConflict
		return relayContinuationUpload{cleanup: !rejected, err: err}
	}
	grants := make(map[int]*relayclient.ChunkUploadGrant, len(out.UploadURLs))
	for i := range out.UploadURLs {
		grant := &out.UploadURLs[i]
		grants[grant.Index] = grant
	}
	var missing []int
	for i := 0; i < s.env.TotalChunks; i++ {
		if !relaycrypto.HasBit(s.remoteHave, i) {
			missing = append(missing, i)
		}
	}
	relayChunks = len(missing)
	if relayChunks == 0 {
		return relayContinuationUpload{cleanup: true}
	}

	chunksStarted = time.Now()
	workers = min(relayUploadConcurrency, relayChunks)
	return relayContinuationUpload{cleanup: true, err: s.uploadMissingChunks(ctx, grants, missing, progress, workers)}
}

func (s *relayContinuation) uploadMissingChunks(ctx context.Context, grants map[int]*relayclient.ChunkUploadGrant, missing []int, progress chan []byte, workers int) error {
	firstMissing := missing[0]
	marked := append([]byte(nil), s.remoteHave...)

	uploadCtx, cancelUpload := context.WithCancel(ctx)
	defer cancelUpload()

	jobs := make(chan int, len(missing))
	for _, idx := range missing {
		jobs <- idx
	}
	close(jobs)

	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	recordErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		cancelUpload()
	}

	for range workers {
		wg.Go(func() {
			for idx := range jobs {
				if uploadCtx.Err() != nil {
					return
				}
				if err := s.uploadMissingChunk(uploadCtx, idx, idx == firstMissing, grants[idx]); err != nil {
					recordErr(err)
					return
				}
				mu.Lock()
				relaycrypto.SetBit(marked, idx)
				snap := append([]byte(nil), marked...)
				select {
				case <-progress:
				default:
				}
				progress <- snap
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

func (s *relayContinuation) uploadMissingChunk(ctx context.Context, index int, logSuccess bool, grant *relayclient.ChunkUploadGrant) error {
	if err := s.relayPolicy(); err != nil {
		return err
	}
	ciphertext, err := s.readChunk(index)
	if err != nil {
		return err
	}
	if logSuccess {
		ctx = relayclient.WithLogChunkSuccess(ctx)
	}
	route := s.plan.route
	return s.client.UploadChunk(ctx, route.MailboxID, route.DeliveryToken, s.env.TransferID, index, ciphertext, grant)
}

func (s *relayContinuation) relayPolicy() error {
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		return err
	}
	cli, _, maxBytes, active := s.backend.e.relay.snapshotClient()
	route, err := s.backend.e.st.RelayRoute(s.plan.peerID)
	// Check the active client and the current route identity before each upload.
	if !active || cli != s.client || err != nil || route.RelayOrigin != s.plan.route.RelayOrigin ||
		route.MailboxID != s.plan.route.MailboxID || route.DeliveryToken != s.plan.route.DeliveryToken || route.Epoch != s.plan.route.Epoch {
		return newErr(CodeUnavailable, "relay route changed during transfer")
	}
	if (route.MaxBytes > 0 && s.env.TotalCiphertextBytes > route.MaxBytes) || s.env.TotalCiphertextBytes > maxBytes {
		return newErr(CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}
	return nil
}

func relayContinuationError(err error) error {
	var failure *relayclient.Error
	if errors.As(err, &failure) {
		switch failure.Status {
		case http.StatusTooManyRequests:
			return retryable(newErr(CodeResourceExhausted, "relay quota or rate limit reached"))
		case http.StatusRequestEntityTooLarge:
			return newErr(CodeLimitExceeded, "relay refused the encrypted payload size")
		}
	}
	return err
}
