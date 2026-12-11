package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	p2pChunkStallTimeout   = 3 * time.Second
	p2pChunkVerifyTimeout  = 30 * time.Second
	p2pChunkWindow         = 2
	p2pRecoverySessionWait = 5 * time.Second
	p2pSlowCooldown        = 5 * time.Second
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

func (b *peerProcBackend) p2pCoolingDown(s session) bool {
	now := time.Now()
	b.p2pSlowMu.Lock()
	defer b.p2pSlowMu.Unlock()
	entry, ok := b.p2pSlow[s.peerID]
	if ok && (entry.conn != s.conn || !now.Before(entry.until)) {
		delete(b.p2pSlow, s.peerID)
		return false
	}
	return ok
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
	sendLog   *peerSendLog

	remoteHave     []byte
	localBytes     int64
	allP2PIssued   bool
	relayCommit    atomic.Bool
	backup         *continuationRelay
	switchReason   string
	chunkWrite     <-chan relayChunkWriteResult
	receiptPending bool
	receipt        <-chan string
	sessionEnd     <-chan struct{}
	unregister     func()
	wake           <-chan struct{}
}

type relayChunkWriteResult struct{ err error }

func (b *peerProcBackend) sendP2PFirst(parent context.Context, initial session, view backendView, traceParent string, k targetKey, h backendHost, queued time.Time, sendLog *peerSendLog) (relaySendResult, bool, error) {
	if containsOriginalImage(view.set) || (view.set.hasLargeFile() && !b.peerSupportsLargeFiles(initial.peerID)) {
		return relaySendResult{}, false, nil
	}
	started := time.Now()
	e := b.e
	bridge := e.relay.handoffBridge(b.id)
	if bridge == nil {
		return relaySendResult{}, false, nil
	}
	connected, handoff, clipAck, chunkAck := bridge.PeerHandoffCaps(initial.peerID)
	if !connected || !handoff || !clipAck || !chunkAck || !b.peerDeliveryAuthorized(initial) {
		return relaySendResult{}, false, nil
	}
	clip := b.wireClipOf(view)
	if clip.HedgeEligible() {
		return relaySendResult{}, false, nil
	}
	device, err := e.st.Device(initial.peerID)
	if err != nil {
		return relaySendResult{}, false, nil
	}
	route, err := e.st.RelayRoute(initial.peerID)
	if err != nil {
		return relaySendResult{}, false, nil
	}
	client, limit, ok := e.relay.outboundClient(parent, route, false)
	if !ok || view.set.total >= limit {
		return relaySendResult{}, false, nil
	}
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	clip.TraceParent = traceParent
	header, err := relaycrypto.EncodePlaintextHeader(clip)
	if err != nil {
		return relaySendResult{}, false, nil
	}
	plainTotal := int64(len(header)) + view.set.total
	chunkSize, chunks, err := relaycrypto.ChunkParams(plainTotal)
	if plainTotal > relaycrypto.MinChunkSize && plainTotal <= relaycrypto.SingleChunkThreshold {
		chunkSize = relaycrypto.MinChunkSize
		chunks = int((plainTotal + int64(chunkSize) - 1) / int64(chunkSize))
	}
	ciphertextBytes := plainTotal + int64(chunks)*relaycrypto.GCMTagSize
	if err != nil || ciphertextBytes > limit || !e.startOnlineRelaySend(view.set.c) {
		return relaySendResult{}, false, nil
	}
	defer e.finishOnlineRelaySend(view.set.c)
	if !e.tryReserveStored(ciphertextBytes) {
		return relaySendResult{}, false, nil
	}
	defer func() {
		e.cs.mu.Lock()
		e.cs.stored -= ciphertextBytes
		e.cs.mu.Unlock()
	}()

	ctx, stop := context.WithTimeout(parent, relaycrypto.DefaultTTL)
	defer stop()
	plan := relayPlan{peerID: initial.peerID, peerPK: device.PublicKey, route: route, effectiveMax: limit, key: k, view: view, clip: clip}
	if err := b.authorizeCatchupSend(ctx, initial.peerID, view); err != nil {
		return relaySendResult{}, true, err
	}
	if err := b.continuationPolicy(plan, initial); err != nil {
		return relaySendResult{}, true, err
	}
	if b.p2pCoolingDown(initial) {
		sendLog.route(ctx, RouteRelay, "recent_stall")
		res, relayErr := b.sendViaRelay(ctx, plan, h, queued)
		if relayErr == nil || res.state != "" || ctx.Err() != nil {
			return res, true, relayErr
		}
		return relaySendResult{}, false, nil
	}
	checked := time.Now()
	// The manifest needs every ciphertext hash up front. Keep memory bounded
	// by spooling the sealed chunks in the Engine-owned staging directory.
	if err := os.MkdirAll(e.recvDir(), 0o700); err != nil {
		return relaySendResult{}, false, nil
	}
	spool, err := os.CreateTemp(e.recvDir(), "outgoing-relay-*")
	if err != nil {
		return relaySendResult{}, false, nil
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
		return relaySendResult{}, false, nil
	}
	if err != nil {
		return relaySendResult{}, true, err
	}
	prep.Queue, prep.Checks = started.Sub(queued), checked.Sub(started)
	envelope, err := json.Marshal(env)
	if err != nil {
		return relaySendResult{}, true, err
	}
	empty, _ := relaycrypto.NewBitmap(chunks)
	wake, unwake := e.relay.watchPeerUp(initial.peerID)
	defer unwake()
	s := relayContinuation{
		backend: b, bridge: bridge, initial: initial, plan: plan, client: client, host: h,
		sendLog: sendLog,
		env:     env, spool: spool, headerLen: int64(len(header)), remoteHave: empty, unregister: func() {}, wake: wake,
		offer: plugin.RelayHandoffOffer{TransferID: env.TransferID, EnvelopeJSON: envelope, RelayUploadedBitmap: relaycrypto.EncodeBitmap(empty)},
	}
	return s.run(ctx, prep)
}

func (s *relayContinuation) run(ctx context.Context, prep *relayclient.CreatePreparation) (result relaySendResult, _ bool, _ error) {
	ctx, stop := context.WithCancel(ctx)
	defer func() {
		defer s.stopRelay(result.receiptStage == ReceiptStageRemoteReceived)
		// Receipt handling can run before the last successful socket write
		// returns. Let that write finish before cancelling its context.
		if result.route == RouteP2P && result.receiptStage == ReceiptStageRemoteReceived && s.chunkWrite != nil {
			select {
			case <-s.chunkWrite:
				s.chunkWrite = nil
			case <-ctx.Done():
			}
		}
		stop()
		if s.chunkWrite != nil {
			<-s.chunkWrite
		}
		s.unregister()
	}()
	s.sendLog.route(ctx, RouteP2P, "chunk_window")
	res, err := s.sendP2P(ctx, prep, true)
	var refused *continuationOfferRefusal
	if errors.As(err, &refused) {
		switch refused.reason {
		case "unsupported", "unavailable", "resource_exhausted":
			// A cached profile can outlive receiver readiness. The
			// receiver refused the offer before opening a delivery.
			return relaySendResult{}, false, nil
		default:
			return res, true, err
		}
	} else if err == nil || res.state != "" {
		return res, true, err
	}
	if s.receiptPending && s.backup == nil {
		res, err := s.recoverP2P(ctx, true)
		return res, true, err
	}
	res, relayErr := s.sendMissingOverRelay(ctx, prep)
	return res, true, relayErr
}

func (b *peerProcBackend) continuationPolicy(p relayPlan, initial session) error {
	rev, trusted := b.trustRevision(p.peerID)
	if !trusted || rev != initial.trustRev || !b.syncEnabled(p.peerID) {
		return newErr(CodePermissionDenied, "peer binding no longer allows this transfer")
	}
	e := b.e
	e.mu.Lock()
	running := e.needRunningLocked()
	syncSettings, limits := e.settings.Value.Sync, e.settings.Value.Limits
	e.mu.Unlock()
	if running != nil {
		return running
	}
	if !syncSettings.Enabled || p.view.reconnectCatchup.id != "" && !syncSettings.Automatic {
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
	if crossNetworkFilesTooLarge(p.view.set.parts, syncSettings.CrossNetworkFileMaxBytes) {
		return crossNetworkFileLimitError()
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
		s.sendLog.firstProgress(ctx, route, "remote_receipt")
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

// Recovery uses the fresh offer's bitmap to resume an existing assembly,
// including after a session replacement.
func (s *relayContinuation) sendP2P(ctx context.Context, prep *relayclient.CreatePreparation, initialAttempt bool) (_ relaySendResult, retErr error) {
	p2pStarted := time.Now()
	var offerDur time.Duration
	stats := continuationP2PStats{switchReason: "none"}
	defer func() {
		s.switchReason = stats.switchReason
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
	if err := s.backend.authorizeCatchupSend(ctx, s.plan.peerID, s.plan.view); err != nil {
		stats.switchReason = "policy"
		return relaySendResult{state: TargetFailed}, err
	}
	offerStarted := time.Now()
	offerCtx, stop := context.WithTimeout(ctx, p2pChunkStallTimeout)
	ack, err := s.bridge.SendRelayHandoffOffer(peerbackend.WithRelaySession(offerCtx, done), s.plan.peerID, s.offer)
	stop()
	offerDur = time.Since(offerStarted)
	if err != nil {
		stats.switchReason = "offer_failed"
		if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || isRPCCode(err, rpc.CodeTimeout)) {
			stats.switchReason = "offer_timeout"
			if initialAttempt {
				s.backend.markP2PSlow(s.plan.peerID, s.initial.conn)
			}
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
	have, err := relaycrypto.DecodeBitmap(ack.HaveBitmap, s.env.TotalChunks)
	if err != nil {
		stats.switchReason = "offer_failed"
		return relaySendResult{state: TargetFailed}, newErr(CodeUnavailable, "invalid peer handoff bitmap")
	}
	return s.sendP2PChunks(ctx, prep, initialAttempt, acks, done, have, &stats)
}

type continuationWindow struct {
	pending   map[int]int64
	next      int
	remaining int
	started   time.Time
	stallAt   time.Time
	verifyAt  time.Time
	storedAt  time.Time
}

func (s *relayContinuation) sendP2PChunks(ctx context.Context, prep *relayclient.CreatePreparation, initialAttempt bool, acks <-chan plugin.RelayChunkAck, done <-chan struct{}, have []byte, stats *continuationP2PStats) (relaySendResult, error) {
	s.remoteHave = have
	ctx = peerbackend.WithRelaySession(ctx, done)
	started := time.Now()
	w := continuationWindow{
		pending: make(map[int]int64, p2pChunkWindow), remaining: s.env.TotalChunks - relaycrypto.CountBits(have, s.env.TotalChunks),
		started: started, stallAt: started.Add(p2pChunkStallTimeout), verifyAt: started.Add(p2pChunkVerifyTimeout),
	}
	timer := time.NewTimer(p2pChunkStallTimeout)
	defer timer.Stop()
	for w.remaining > 0 {
		if err := ctx.Err(); err != nil {
			return relaySendResult{}, err
		}
		now := time.Now()
		// A receiver must eventually verify a complete chunk even when it
		// keeps announcing new, unverified offsets.
		if !now.Before(w.verifyAt) {
			stats.switchReason = "verification_timeout"
			return relaySendResult{}, context.DeadlineExceeded
		}
		// Prefer already buffered receiver evidence before testing for a
		// stall or giving a chunk to another route.
		select {
		case status := <-s.receipt:
			return s.continuationReceipt(ctx, status)
		case ack := <-acks:
			if status := s.applyChunkAck(ctx, &w, ack, stats); status != "" {
				return s.continuationReceipt(ctx, status)
			}
			continue
		default:
		}
		deadline, err := s.windowDeadline(ctx, &w, prep, initialAttempt, now, stats)
		if err != nil {
			return relaySendResult{}, err
		}
		if !w.storedAt.IsZero() && !now.Before(w.storedAt) {
			return s.storedRelay(ctx)
		}
		if err := s.queueP2PChunk(ctx, &w, stats); err != nil {
			return relaySendResult{state: TargetFailed}, err
		}
		timer.Reset(time.Until(deadline))
		status, err := s.awaitChunkEvent(ctx, &w, initialAttempt, acks, done, timer.C, stats)
		if status != "" {
			return s.continuationReceipt(ctx, status)
		}
		if err != nil {
			return relaySendResult{}, err
		}
	}
	s.reportProgress(have, ReceiptStageLocalWritten)
	s.receiptPending = true
	return s.waitReceipt(ctx)
}

func (s *relayContinuation) windowDeadline(ctx context.Context, w *continuationWindow, prep *relayclient.CreatePreparation, initialAttempt bool, now time.Time, stats *continuationP2PStats) (time.Time, error) {
	deadline := w.verifyAt
	if !w.storedAt.IsZero() && w.storedAt.Before(deadline) {
		deadline = w.storedAt
	}
	r := s.backup
	if s.chunkWrite != nil && (!initialAttempt || r.failed()) {
		// Relay failure does not shorten the active P2P writer's budget.
		return deadline, nil
	}
	if !now.Before(w.stallAt) {
		switch {
		case r == nil && initialAttempt:
			stats.switchReason = "progress_stall"
			s.backend.markP2PSlow(s.plan.peerID, s.initial.conn)
			s.startRelay(ctx, prep, maps.Clone(w.pending), stats.switchReason)
		case r != nil && !r.failed():
			r.releaseHeld()
		default:
			return time.Time{}, context.DeadlineExceeded
		}
		w.stallAt = now.Add(p2pChunkStallTimeout)
	}
	if w.stallAt.Before(deadline) {
		deadline = w.stallAt
	}
	return deadline, nil
}

func (s *relayContinuation) queueP2PChunk(ctx context.Context, w *continuationWindow, stats *continuationP2PStats) error {
	if s.chunkWrite != nil || len(w.pending) >= p2pChunkWindow {
		return nil
	}
	for w.next < s.env.TotalChunks && relaycrypto.HasBit(s.remoteHave, w.next) {
		w.next++
	}
	if w.next >= s.env.TotalChunks {
		return nil
	}
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		stats.switchReason = "policy"
		return err
	}
	index := w.next
	ct, err := s.readChunk(index)
	if err != nil {
		stats.switchReason = "chunk_failed"
		return err
	}
	w.pending[index] = 0
	w.next++
	s.allP2PIssued = w.next == s.env.TotalChunks
	written := make(chan relayChunkWriteResult, 1)
	s.chunkWrite = written
	go func() {
		err := s.bridge.SendRelayChunk(ctx, s.plan.peerID, s.env.TransferID, index, ct)
		written <- relayChunkWriteResult{err: err}
	}()
	return nil
}

func (s *relayContinuation) awaitChunkEvent(ctx context.Context, w *continuationWindow, initialAttempt bool, acks <-chan plugin.RelayChunkAck, done <-chan struct{}, tick <-chan time.Time, stats *continuationP2PStats) (string, error) {
	r := s.backup
	var uploaded <-chan relayContinuationUpload
	var progress <-chan []byte
	if r != nil {
		uploaded, progress = r.uploaded, r.progress
	}
	select {
	case status := <-s.receipt:
		return status, nil
	case ack := <-acks:
		return s.applyChunkAck(ctx, w, ack, stats), nil
	case written := <-s.chunkWrite:
		s.chunkWrite = nil
		if written.err != nil {
			stats.switchReason = "chunk_failed"
			return "", written.err
		}
		if !initialAttempt || r.failed() {
			w.stallAt = time.Now().Add(p2pChunkStallTimeout)
		}
	case result := <-uploaded:
		r.finish(result)
		if result.err == nil {
			s.host.ReportRoute(s.plan.key, r.route)
			w.storedAt = time.Now().Add(p2pChunkStallTimeout)
		} else {
			stats.switchReason = "relay_failed"
			s.sendLog.route(ctx, RouteP2P, stats.switchReason)
		}
	case marked := <-progress:
		s.reportRelayProgress(marked)
	case <-done:
		stats.switchReason = "disconnected"
		return "", newErr(CodeUnavailable, "peer session disconnected")
	case <-tick:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return "", nil
}

func (s *relayContinuation) applyChunkAck(ctx context.Context, w *continuationWindow, ack plugin.RelayChunkAck, stats *continuationP2PStats) string {
	offset, inFlight := w.pending[ack.Index]
	if !inFlight || ack.TransferID != s.env.TransferID {
		return ""
	}
	switch ack.Status {
	case wire.RelayChunkAckProgress:
		if ack.BytesReceived > offset && ack.BytesReceived < s.chunkSize(ack.Index) {
			w.pending[ack.Index] = ack.BytesReceived
			s.markWindowProgress(ctx, w, time.Now())
		}
	case wire.RelayChunkAckCompleted:
		w.remaining = 0
	case wire.RelayChunkAckDiscarded:
		return wire.ClipAckDiscarded
	case wire.RelayChunkAckRejected:
		stats.switchReason = "chunk_failed"
		return wire.ClipAckFailed
	case wire.RelayChunkAckRecorded, wire.RelayChunkAckDuplicate:
		verified, err := relaycrypto.DecodeBitmap(ack.HaveBitmap, s.env.TotalChunks)
		if err == nil && relaycrypto.HasBit(verified, ack.Index) {
			s.recordChunkACK(ctx, w, verified, stats)
		}
	}
	return ""
}

func (s *relayContinuation) recordChunkACK(ctx context.Context, w *continuationWindow, verified []byte, stats *continuationP2PStats) {
	var advanced int64
	for index := range s.env.TotalChunks {
		if !relaycrypto.HasBit(verified, index) || relaycrypto.HasBit(s.remoteHave, index) {
			continue
		}
		delete(w.pending, index)
		relaycrypto.SetBit(s.remoteHave, index)
		advanced += s.chunkSize(index) - relaycrypto.GCMTagSize
		w.remaining--
	}
	if advanced == 0 {
		return
	}
	now := time.Now()
	s.markWindowProgress(ctx, w, now)
	w.verifyAt = now.Add(p2pChunkVerifyTimeout)
	stats.verifiedBytes += advanced
	stats.verifiedTime = now.Sub(w.started)
	if s.backup != nil {
		s.backup.recordVerified(s.remoteHave)
	}
	s.reportProgress(s.remoteHave, "")
}

func (s *relayContinuation) markWindowProgress(ctx context.Context, w *continuationWindow, now time.Time) {
	w.stallAt = now.Add(p2pChunkStallTimeout)
	s.sendLog.firstProgress(ctx, RouteP2P, "receiver_bytes")
	s.backend.clearP2PSlow(s.plan.peerID, s.initial.conn)
}

func (s *relayContinuation) peerReady() bool {
	connected, handoff, clipAck, chunkAck := s.bridge.PeerHandoffCaps(s.plan.peerID)
	return connected && handoff && clipAck && chunkAck &&
		(!s.plan.view.set.hasLargeFile() || s.backend.peerSupportsLargeFiles(s.plan.peerID))
}

func (s *relayContinuation) waitReceipt(ctx context.Context) (relaySendResult, error) {
	waitCtx, stop := context.WithTimeout(ctx, p2pChunkStallTimeout)
	defer stop()
	select {
	case status := <-s.receipt:
		return s.continuationReceipt(ctx, status)
	case <-waitCtx.Done():
	case <-s.sessionEnd:
	}
	select {
	case status := <-s.receipt:
		return s.continuationReceipt(ctx, status)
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
		if s.chunkWrite != nil {
			select {
			case <-s.chunkWrite:
				s.chunkWrite = nil
			case status := <-s.receipt:
				return s.receiptResult(ctx, status, RouteP2P)
			case <-ctx.Done():
				return relaySendResult{}, ctx.Err()
			}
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
			res, err := s.sendP2P(ctx, nil, false)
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
		ack, err := s.bridge.SendRelayHandoffOffer(peerbackend.WithRelaySession(queryCtx, s.sessionEnd), s.plan.peerID, s.offer)
		stop()
		if err == nil && !ack.Accept && ack.Reason == "discarded" {
			return s.receiptResult(ctx, wire.ClipAckDiscarded, RouteP2P)
		}
		if err == nil {
			res, err := s.waitReceipt(ctx)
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

type continuationRelay struct {
	cancel   context.CancelFunc
	uploaded <-chan relayContinuationUpload
	progress <-chan []byte
	held     map[int]int64
	release  chan struct{}
	verified atomic.Pointer[[]byte]

	result     relayContinuationUpload
	route      TransportRoute
	keepStored bool
}

func (r *continuationRelay) failed() bool {
	return r != nil && r.uploaded == nil && r.result.err != nil
}

func (r *continuationRelay) finish(result relayContinuationUpload) {
	r.uploaded = nil
	r.result = result
}

func (r *continuationRelay) releaseHeld() {
	select {
	case <-r.release:
	default:
		close(r.release)
	}
}

func (r *continuationRelay) recordVerified(have []byte) {
	snapshot := append([]byte(nil), have...)
	r.verified.Store(&snapshot)
}

func (s *relayContinuation) startRelay(ctx context.Context, prep *relayclient.CreatePreparation, held map[int]int64, reason string) {
	route := RouteRelay
	if relaycrypto.CountBits(s.remoteHave, s.env.TotalChunks) > 0 {
		route = RouteHybrid
	}
	s.sendLog.route(ctx, route, reason)
	uploadCtx, cancel := context.WithCancel(ctx)
	uploaded := make(chan relayContinuationUpload, 1)
	progress := make(chan []byte, 1)
	s.backup = &continuationRelay{
		cancel: cancel, uploaded: uploaded, progress: progress,
		held: held, release: make(chan struct{}), route: route,
	}
	s.backup.recordVerified(s.remoteHave)
	go func() { uploaded <- s.uploadMissing(uploadCtx, prep, progress) }()
}

func (s *relayContinuation) stopRelay(afterReceipt bool) {
	r := s.backup
	if r == nil {
		return
	}
	r.cancel()
	if r.uploaded != nil {
		r.finish(<-r.uploaded)
	}
	if !r.result.cleanup || r.keepStored {
		return
	}
	client, route, transferID := s.client, s.plan.route, s.env.TransferID
	cleanup := func(parent context.Context) {
		ctx, stop := context.WithTimeout(parent, relayCleanupTimeout)
		defer stop()
		_ = client.DeleteTransferAsSender(ctx, route.MailboxID, route.DeliveryToken, transferID)
	}
	e := s.backend.e
	e.mu.Lock()
	runCtx := e.runCtx
	e.mu.Unlock()
	if afterReceipt && runCtx != nil && e.startPeerWork() {
		go func() {
			defer e.opWG.Done()
			cleanup(runCtx)
		}()
		return
	}
	cleanup(context.Background())
}

func (s *relayContinuation) continuationReceipt(ctx context.Context, status string) (relaySendResult, error) {
	route := RouteP2P
	r := s.backup
	if r != nil && (s.relayCommit.Load() || !s.allP2PIssued) {
		route = r.route
	}
	res, err := s.receiptResult(ctx, status, route)
	if r != nil {
		r.cancel()
		r.keepStored = res.state == TargetSent && route != RouteP2P
	}
	return res, err
}

func (s *relayContinuation) reportRelayProgress(have []byte) {
	for i := range have {
		have[i] |= s.remoteHave[i]
	}
	s.reportProgress(have, "")
	s.host.ReportRoute(s.plan.key, s.backup.route)
}

func (s *relayContinuation) storedRelay(ctx context.Context) (relaySendResult, error) {
	if err := ctx.Err(); err != nil {
		return relaySendResult{}, err
	}
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		return relaySendResult{}, err
	}
	if !s.relayCommit.Load() {
		// A completed Relay job may have skipped every chunk after P2P
		// caught up. Query the receipt since nothing was stored by Relay.
		return s.recoverP2P(ctx, true)
	}
	s.backup.keepStored = true
	return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRelayStored, route: s.backup.route}, nil
}

func (s *relayContinuation) sendMissingOverRelay(ctx context.Context, prep *relayclient.CreatePreparation) (relaySendResult, error) {
	if err := ctx.Err(); err != nil {
		return relaySendResult{}, err
	}
	select {
	case status := <-s.receipt:
		return s.continuationReceipt(ctx, status)
	default:
	}
	if s.backup == nil {
		s.startRelay(ctx, prep, nil, s.switchReason)
	}
	r := s.backup
	// The P2P window is no longer running. Relay can take any missing block.
	r.releaseHeld()
	if s.sessionEnd == nil {
		s.bindReceipt()
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for r.uploaded != nil {
		select {
		case status := <-s.receipt:
			return s.continuationReceipt(ctx, status)
		case <-s.sessionEnd:
			select {
			case status := <-s.receipt:
				return s.continuationReceipt(ctx, status)
			default:
			}
			s.bindReceipt()
		case <-s.wake:
			if s.sessionEnd == nil {
				s.bindReceipt()
			}
		case have := <-r.progress:
			s.reportRelayProgress(have)
		case result := <-r.uploaded:
			r.finish(result)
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
		return s.continuationReceipt(ctx, status)
	default:
	}
	if r.result.err == nil {
		s.host.ReportRoute(s.plan.key, r.route)
		if s.sessionEnd != nil {
			res, err := s.waitReceipt(ctx)
			if res.state != "" {
				return res, err
			}
		}
		return s.storedRelay(ctx)
	}
	if s.switchReason != "relay_failed" {
		s.sendLog.route(ctx, RouteP2P, "relay_failed")
	}
	res, err := s.recoverP2P(ctx, s.receiptPending)
	if err == nil || res.state != "" {
		return res, err
	}
	if ctx.Err() != nil {
		return relaySendResult{}, ctx.Err()
	}
	return relaySendResult{route: r.route}, relayContinuationError(r.result.err)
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
	relay := s.backend.e.relay
	if _, _, official := relay.directory(ctx, false); official {
		client, _, ok := relay.outboundClient(ctx, plan.route, true)
		if !ok || client != s.client {
			return relayContinuationUpload{err: retryable(newErr(CodeUnavailable, "relay route or credential is unavailable"))}
		}
	}
	if err := s.backend.authorizeCatchupSend(ctx, plan.peerID, plan.view); err != nil {
		return relayContinuationUpload{err: err}
	}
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
	// The P2P loop may update its bitmap while HTTP is running. Use
	// immutable snapshots and leave the existing window the first chance
	// to finish its in-flight chunks.
	var have []byte
	var held map[int]int64
	if r := s.backup; r != nil {
		have = *r.verified.Load()
		held = r.held
	} else {
		have = s.remoteHave
	}
	var missing, deferred []int
	for i := 0; i < s.env.TotalChunks; i++ {
		if relaycrypto.HasBit(have, i) {
			continue
		}
		if _, pending := held[i]; pending {
			deferred = append(deferred, i)
			continue
		}
		missing = append(missing, i)
	}
	missing = append(missing, deferred...)
	relayChunks = len(missing)
	if relayChunks == 0 {
		return relayContinuationUpload{cleanup: true}
	}

	chunksStarted = time.Now()
	workers = min(relayUploadConcurrency, relayChunks)
	return relayContinuationUpload{cleanup: true, err: s.uploadMissingChunks(ctx, grants, missing, have, progress, workers)}
}

func (r *continuationRelay) eligibleChunk(ctx context.Context, index int) bool {
	if r == nil {
		return true
	}
	if relaycrypto.HasBit(*r.verified.Load(), index) {
		return false
	}
	if _, held := r.held[index]; held {
		select {
		case <-r.release:
		case <-ctx.Done():
			return false
		}
	}
	return !relaycrypto.HasBit(*r.verified.Load(), index)
}

func (s *relayContinuation) uploadMissingChunks(ctx context.Context, grants map[int]*relayclient.ChunkUploadGrant, missing []int, have []byte, progress chan []byte, workers int) error {
	firstMissing := missing[0]
	marked := append([]byte(nil), have...)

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
				if s.backup.eligibleChunk(uploadCtx, idx) {
					if err := s.uploadMissingChunk(uploadCtx, idx, idx == firstMissing, grants[idx]); err != nil {
						recordErr(err)
						return
					}
				} else if uploadCtx.Err() != nil {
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
	if err := s.client.PutChunk(ctx, route.MailboxID, route.DeliveryToken, s.env.TransferID, index, ciphertext, grant); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.client.CommitChunk(ctx, route.MailboxID, route.DeliveryToken, s.env.TransferID, index); err != nil {
		return err
	}
	s.relayCommit.Store(true)
	return nil
}

func (s *relayContinuation) relayPolicy() error {
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		return err
	}
	relay := s.backend.e.relay
	relay.mu.Lock()
	active := relay.active && (relay.client == s.client || relay.clients[s.client.Origin()] == s.client)
	maxBytes := relay.maxBytes
	relay.mu.Unlock()
	if !active {
		return newErr(CodeUnavailable, "relay route is unavailable")
	}
	if _, _, official := relay.directory(context.Background(), false); !official {
		route, err := s.backend.e.st.RelayRoute(s.plan.peerID)
		if err != nil || route.RelayOrigin != s.plan.route.RelayOrigin || route.MailboxID != s.plan.route.MailboxID ||
			route.DeliveryToken != s.plan.route.DeliveryToken || route.Epoch != s.plan.route.Epoch {
			return newErr(CodeUnavailable, "relay route changed during transfer")
		}
	}
	if (s.plan.route.MaxBytes > 0 && s.env.TotalCiphertextBytes > s.plan.route.MaxBytes) || s.env.TotalCiphertextBytes > maxBytes {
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
