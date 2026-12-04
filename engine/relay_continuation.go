package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const (
	p2pChunkStallTimeout      = 3 * time.Second
	p2pSlowSwitchMinRemaining = 256 << 10
	p2pSlowSwitchMinBPS       = 256 << 10
	p2pSlowSwitchMinETA       = 2 * time.Second
	p2pRecoverySessionWait    = 5 * time.Second
)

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

// sendP2P sends at most one unacknowledged chunk. Recovery uses the fresh
// offer's bitmap to resume an existing assembly, even after session replacement.
func (s *relayContinuation) sendP2P(ctx context.Context, initialAttempt bool) (relaySendResult, error) {
	if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
		return relaySendResult{state: TargetFailed}, err
	}
	if !s.peerReady() {
		return relaySendResult{}, newErr(CodeUnavailable, "no eligible peer session")
	}
	s.bindReceipt()
	acks, done, closeAcks, ok := s.bridge.RegisterRelayChunkAckWaiter(s.plan.peerID, s.env.TransferID)
	defer closeAcks()
	if !ok || s.sessionEnd != done {
		return relaySendResult{}, newErr(CodeUnavailable, "peer session changed before handoff")
	}
	offerCtx, stop := context.WithTimeout(ctx, p2pChunkStallTimeout)
	ack, err := s.bridge.SendRelayHandoffOffer(offerCtx, s.plan.peerID, s.offer)
	stop()
	if err != nil {
		return relaySendResult{}, err
	}
	select {
	case <-done:
		return relaySendResult{}, newErr(CodeUnavailable, "peer session changed during handoff")
	default:
	}
	if !ack.Accept {
		switch ack.Reason {
		case "discarded", "policy", "permission_denied", "limit_exceeded":
			return s.receiptResult(ctx, wire.ClipAckDiscarded, RouteP2P)
		default:
			return relaySendResult{}, &continuationOfferRefusal{ack.Reason}
		}
	}
	have, err := relaycrypto.DecodeBitmap(ack.HaveBitmap, s.env.TotalChunks)
	if err != nil {
		return relaySendResult{state: TargetFailed}, newErr(CodeUnavailable, "invalid peer handoff bitmap")
	}
	var verifiedBytes int64
	var verifiedTime time.Duration
	for i := 0; i < s.env.TotalChunks; i++ {
		if relaycrypto.HasBit(have, i) {
			continue
		}
		if err := s.backend.continuationPolicy(s.plan, s.initial); err != nil {
			return relaySendResult{state: TargetFailed}, err
		}
		select {
		case status := <-s.receipt:
			return s.receiptResult(ctx, status, RouteP2P)
		case <-done:
			return relaySendResult{}, newErr(CodeUnavailable, "peer session disconnected")
		default:
		}
		ct, err := s.readChunk(i)
		if err != nil {
			return relaySendResult{state: TargetFailed}, err
		}
		started := time.Now()
		status, acknowledged, terminal, err := s.sendChunk(ctx, acks, i, ct, initialAttempt)
		if terminal {
			return s.receiptResult(ctx, status, RouteP2P)
		}
		if err != nil {
			return relaySendResult{}, err
		}
		if status == wire.RelayChunkAckCompleted {
			break
		}
		relaycrypto.SetBit(have, i)
		if acknowledged {
			relaycrypto.SetBit(s.remoteHave, i)
			verifiedBytes += int64(len(ct) - relaycrypto.GCMTagSize)
			verifiedTime += time.Since(started)
		}
		s.reportProgress(have, "")
		if initialAttempt && s.slow(verifiedBytes, verifiedTime) {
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

func (s *relayContinuation) uploadMissing(ctx context.Context, prep *relayclient.CreatePreparation, progress chan<- []byte) relayContinuationUpload {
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
	marked := append([]byte(nil), s.remoteHave...)
	for i := 0; i < s.env.TotalChunks; i++ {
		if relaycrypto.HasBit(s.remoteHave, i) {
			continue
		}
		if err := s.relayPolicy(); err != nil {
			return relayContinuationUpload{cleanup: true, err: err}
		}
		ct, err := s.readChunk(i)
		if err != nil {
			return relayContinuationUpload{cleanup: true, err: err}
		}
		if err := s.client.UploadChunk(ctx, plan.route.MailboxID, plan.route.DeliveryToken, s.env.TransferID, i, ct, grants[i]); err != nil {
			return relayContinuationUpload{cleanup: true, err: err}
		}
		relaycrypto.SetBit(marked, i)
		select {
		case progress <- append([]byte(nil), marked...):
		default:
		}
	}
	return relayContinuationUpload{cleanup: true}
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
