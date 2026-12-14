package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	relayUploadConcurrency = relay.MaxWorkers
	relayCleanupTimeout    = relay.CleanupTimeout
)

// relayCoordinator connects the active transport to the receive slot and
// authenticated peer sessions. A nil fleet closes admission.
type relayCoordinator struct {
	e      *Node
	runMu  sync.Mutex
	fleet  atomic.Pointer[relay.Fleet]
	routes relay.Routes

	mu         sync.Mutex
	wg         sync.WaitGroup
	assembly   *relayAssembly
	receipts   receive.RelayReceipts
	peerUpWake map[string]map[chan struct{}]struct{}
}

type relayAssembly struct {
	*relay.Assembly
	mailbox      *relay.Mailbox
	backendID    ids.Plugin
	deliveryMode DeliveryMode
	opID         OperationID
	cancel       context.CancelFunc
	relayReceiveCommit
	p2pEvidence, relayEvidence relayPathEvidence
}

func (r *relayCoordinator) activeAssembly(sender, id string) *relayAssembly {
	a := r.assembly
	if a != nil && a.Envelope.SenderID == sender && a.Envelope.TransferID == id {
		return a
	}
	return nil
}

const unknownReceiveDuration time.Duration = -1

type relayPathEvidence struct {
	chunks        int
	bytes         int64
	duration      time.Duration
	transportPath string
}

func (p *relayPathEvidence) record(size int, duration time.Duration) {
	p.chunks++
	p.bytes += int64(size)
	if duration < 0 {
		p.duration = unknownReceiveDuration
	} else if p.duration >= 0 {
		p.duration += duration
	}
}

func (p *relayPathEvidence) recordTransportPath(path string) {
	if path == "" {
		return
	}
	if isKnownTransportPath(path) || p.transportPath == "" {
		p.transportPath = path
	}
}

func (p relayPathEvidence) auditPath() *AuditReceivePath {
	if p.chunks == 0 {
		return nil
	}
	path := &AuditReceivePath{Chunks: &p.chunks, Bytes: p.bytes, TransportPath: p.transportPath}
	if p.duration >= 0 {
		ms := p.duration.Milliseconds()
		path.DurationMs = &ms
	}
	return path
}

// auditTransfer reads immutable transfer evidence after Download sealed the assembly.
func (a *relayAssembly) auditTransfer() *AuditReceiveTransfer {
	p2p, relayPath := a.p2pEvidence.auditPath(), a.relayEvidence.auditPath()
	var route delivery.TransportRoute
	switch {
	case p2p != nil && relayPath != nil:
		route = delivery.RouteHybrid
	case p2p != nil:
		route = delivery.RouteP2P
	case relayPath != nil:
		route = delivery.RouteRelay
	default:
		return nil
	}
	return &AuditReceiveTransfer{
		Route: string(route), DeliveryMode: string(a.deliveryMode), P2P: p2p, Relay: relayPath,
	}
}

func newRelayCoordinator(e *Node) *relayCoordinator {
	return &relayCoordinator{
		e:          e,
		routes:     relay.Routes{Store: e.st},
		receipts:   receive.NewRelayReceipts(e.st, e.res.SyncDedupTTL),
		peerUpWake: map[string]map[chan struct{}]struct{}{},
	}
}

// NotifyRelayAuthChanged wakes the relay SSE/catch-up backoff loop immediately
// after host-managed relay credentials appear or change outside config.toml.
func (e *Node) NotifyRelayAuthChanged() {
	if e == nil || e.relay == nil {
		return
	}
	r := e.relay
	r.fleet.Load().Wake(true)
	r.pushDisabledProfile()
}

// RefreshRelay requests a mailbox scan and skips any active SSE reconnect
// delay. The request returns before network I/O and leaves open streams in use.
func (e *Node) RefreshRelay(ctx context.Context) error {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return err
	}
	defer release()

	r := e.relay
	if r == nil {
		return nil
	}
	e.lifetime.Lock()
	ready := e.lifetime.Active() && e.lifetime.NetworkUp() &&
		e.settings.Sync.Enabled && e.settings.Sync.Relay.Enabled
	e.lifetime.Unlock()
	if ready {
		r.fleet.Load().Wake(false)
	}
	return nil
}

func (r *relayCoordinator) profileDisabled() bool {
	// A host can hold effective Relay off during temporary credential loss
	// while keeping it configured for offline delivery.
	if auth, ok := r.e.opts.RelayAuth.(interface{ RelayConfiguredEnabled() bool }); ok {
		return !auth.RelayConfiguredEnabled()
	}
	r.e.lifetime.Lock()
	defer r.e.lifetime.Unlock()
	return !r.e.settings.Sync.Relay.Enabled
}

func (r *relayCoordinator) pushDisabledProfile() {
	if r.profileDisabled() {
		r.pushProfiles()
	}
}

func relayMaxBytes(s RelaySyncSettings) int64 {
	if s.MaxBytes == 0 {
		return wire.DefaultRelayMaxBytes
	}
	return min(s.MaxBytes, int64(wire.HardRelayMaxBytes))
}

func (r *relayCoordinator) pushProfiles() {
	r.e.lifetime.Lock()
	procs := append([]*peerProcBackend(nil), r.e.peerProcs...)
	r.e.lifetime.Unlock()
	for _, pp := range procs {
		if bridge, ok := pp.pb.(plugin.PeerRelayBridge); ok {
			bridge.PushRelayProfiles()
		}
	}
}

// RelayRoute returns the current verified profile, including an inactive
// mailbox. The directory decides whether it can be used for a new send.
func (e *Node) RelayRoute(peerID string) (store.RelayRoute, error) {
	return e.st.RelayRoute(peerID)
}

func (r *relayCoordinator) currentPeerRoute(planned store.RelayRoute) (store.RelayRoute, bool) {
	current, err := r.e.RelayRoute(planned.DeviceID)
	return current, err == nil && current.RelayOrigin == planned.RelayOrigin && current.MailboxID == planned.MailboxID &&
		current.DeliveryToken == planned.DeliveryToken && current.Epoch == planned.Epoch
}

// revokePeer cancels active inbound downloads from peerID, removes stored route
// and token, and best-effort revokes the sender token hash on the relay server.
func (r *relayCoordinator) revokePeer(deviceID string, dropToken bool) {
	r.mu.Lock()
	a := r.assembly
	r.mu.Unlock()
	if a != nil && a.Envelope.SenderID == deviceID {
		a.cancel()
	}
	if dropToken {
		r.routes.Revoke(r.fleet.Load(), deviceID)
	}
}

func (r *relayCoordinator) RelayAssembly(mb *relay.Mailbox, id string) *relay.Assembly {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.assembly; a != nil && a.mailbox == mb && a.Envelope.TransferID == id {
		return a.Assembly
	}
	return nil
}

func (r *relayCoordinator) handoffBridge(backendID ids.Plugin) plugin.PeerRelayHandoffBridge {
	r.e.lifetime.Lock()
	procs := append([]*peerProcBackend(nil), r.e.peerProcs...)
	r.e.lifetime.Unlock()
	for _, pp := range procs {
		if backendID != "" && pp.id != backendID {
			continue
		}
		if hb, ok := pp.pb.(plugin.PeerRelayHandoffBridge); ok {
			return hb
		}
	}
	return nil
}

func (r *relayCoordinator) sendClipAck(backendID ids.Plugin, peerID, transferID, status string) {
	if hb := r.handoffBridge(backendID); hb != nil {
		hb.SendRelayClipAck(peerID, transferID, status)
	}
}

func (r *relayCoordinator) watchPeerUp(peerID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	set := r.peerUpWake[peerID]
	if set == nil {
		set = map[chan struct{}]struct{}{}
		r.peerUpWake[peerID] = set
	}
	set[ch] = struct{}{}
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		if s := r.peerUpWake[peerID]; s != nil {
			delete(s, ch)
			if len(s) == 0 {
				delete(r.peerUpWake, peerID)
			}
		}
		r.mu.Unlock()
	}
}

func (r *relayCoordinator) onPeerConnected(peerID string, handoffCap, _ bool) {
	if !handoffCap || peerID == "" {
		return
	}
	r.mu.Lock()
	for ch := range r.peerUpWake[peerID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
}

func (r *relayCoordinator) recordAssemblyOutcome(env relaycrypto.Envelope, result receive.Outcome) {
	r.mu.Lock()
	r.receipts.Record(env, result)
	r.mu.Unlock()
}

// onHandoffOffer handles a Level 3 relay_handoff_offer received over an
// authenticated P2P session (contract §5.2).
func (r *relayCoordinator) onHandoffOffer(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck {
	reject := func(reason string) plugin.RelayHandoffAck {
		return plugin.RelayHandoffAck{TransferID: offer.TransferID, Accept: false, Reason: reason}
	}
	var env relaycrypto.Envelope
	if err := json.Unmarshal(offer.EnvelopeJSON, &env); err != nil {
		return reject("invalid_argument")
	}
	if env.TransferID != offer.TransferID || env.SenderID != peerID {
		return reject("invalid_argument")
	}
	mailbox := r.fleet.Load().ForEnvelope(env)
	if mailbox == nil {
		return reject("unavailable")
	}
	message := mailbox.Announcement(env, offer.RelayUploadedBitmap, relay.PeerOffer)
	asm, alreadyDone, rejReason := r.admitOrGetAssembly(message)
	if alreadyDone {
		allOnes, _ := relaycrypto.NewBitmap(env.TotalChunks)
		allZeros, _ := relaycrypto.NewBitmap(env.TotalChunks)
		for i := 0; i < env.TotalChunks; i++ {
			relaycrypto.SetBit(allOnes, i)
		}
		if bid, allowed := r.e.authorizedPeerBackend(peerID); allowed {
			r.sendClipAck(bid, peerID, env.TransferID, wire.ClipAckReceived)
		}
		return plugin.RelayHandoffAck{
			TransferID:    env.TransferID,
			Accept:        true,
			HaveBitmap:    relaycrypto.EncodeBitmap(allOnes),
			WantP2PBitmap: relaycrypto.EncodeBitmap(allZeros),
		}
	}
	if asm == nil {
		if rejReason == "" {
			rejReason = "policy"
		}
		return reject(rejReason)
	}

	return asm.Offer(message.Bitmap)
}

// Report the disposition of a verified peer chunk. A delivery completed
// before this callback may still have a retained receipt.
func (r *relayCoordinator) onHandoffChunk(peerID, transferID string, index int, ciphertext []byte, readDuration time.Duration) plugin.RelayChunkAck {
	r.mu.Lock()
	a := r.activeAssembly(peerID, transferID)
	outcome := r.receipts.Recent(peerID, transferID, time.Now())
	r.mu.Unlock()
	if a != nil {
		return a.PeerChunk(index, ciphertext, readDuration)
	}
	ack := plugin.RelayChunkAck{TransferID: transferID, Index: index, Status: wire.RelayChunkAckRejected}
	switch outcome {
	case receive.History, receive.Temporary:
		ack.Status = wire.RelayChunkAckCompleted
	case receive.Discarded:
		ack.Status = wire.RelayChunkAckDiscarded
	}
	return ack
}

func (r *relayCoordinator) verifyReceiveEnvelope(origin string, env relaycrypto.Envelope, now time.Time) (relaycrypto.VerifiedEnvelope, ids.Plugin, string) {
	d, err := r.e.st.Device(env.SenderID)
	if err != nil || d.Trust != store.TrustTrusted {
		return relaycrypto.VerifiedEnvelope{}, "", "permission_denied"
	}
	backendID, allowed := r.e.authorizedPeerBackend(env.SenderID)
	if !allowed {
		return relaycrypto.VerifiedEnvelope{}, "", "policy"
	}
	ve, err := relaycrypto.VerifyEnvelope(origin, env, r.e.ident.DeviceID(), d.PublicKey, now)
	if err != nil {
		return relaycrypto.VerifiedEnvelope{}, "", "invalid_argument"
	}
	stride := int64(env.ChunkSize + relaycrypto.GCMTagSize)
	lastCiphertextBytes := env.TotalCiphertextBytes - int64(env.TotalChunks-1)*stride
	if lastCiphertextBytes <= relaycrypto.GCMTagSize || lastCiphertextBytes > stride {
		return relaycrypto.VerifiedEnvelope{}, "", "invalid_argument"
	}
	r.e.lifetime.Lock()
	settings := r.e.settings.Sync
	r.e.lifetime.Unlock()
	if !settings.Enabled || !settings.Relay.Enabled {
		return relaycrypto.VerifiedEnvelope{}, "", "policy"
	}
	// Ciphertext includes GCM tag per chunk; reject oversized envelopes up front.
	if env.TotalCiphertextBytes > relayMaxBytes(settings.Relay) {
		return relaycrypto.VerifiedEnvelope{}, "", "limit_exceeded"
	}
	return ve, backendID, ""
}

func (r *relayCoordinator) RelayMessage(message relay.Message) string {
	_, _, reason := r.admitOrGetAssembly(message)
	mb := message.Mailbox
	switch reason {
	case "duplicate":
		relayclient.LogReceiveStep(mb.Context, r.e.log, "assembly_admit", "duplicate", nil)
	case "":
		relayclient.LogReceiveStep(mb.Context, r.e.log, "assembly_admit", "accepted", nil)
	default:
		relayclient.LogReceiveStep(mb.Context, r.e.log, "assembly_admit", "rejected", nil, slog.String("relay_code", reason))
	}
	return reason
}

func (r *relayCoordinator) admitOrGetAssembly(message relay.Message) (asm *relayAssembly, alreadyDone bool, rejectReason string) {
	mb, env := message.Mailbox, message.Envelope
	fromP2P := message.Trigger == relay.PeerOffer
	origin := mb.Client.Origin()
	ve, backendID, reason := r.verifyReceiveEnvelope(origin, env, time.Now())
	if reason != "" {
		if reason == "limit_exceeded" && !fromP2P {
			mb.Delete(env.TransferID)
		}
		return nil, false, reason
	}
	relayAnnounced := !fromP2P || relaycrypto.CountBits(message.Bitmap, env.TotalChunks) != 0
	cc, err := relay.OpenCipher(r.e.ident, origin, ve, fromP2P)
	if err != nil {
		return nil, false, "invalid_argument"
	}

	r.mu.Lock()
	if r.fleet.Load().Mailbox(origin) != mb || mb.Context.Err() != nil {
		r.mu.Unlock()
		return nil, false, "unavailable"
	}
	existing := r.activeAssembly(env.SenderID, env.TransferID)
	done, cleanup, reason := r.replayLocked(env, existing != nil, fromP2P)
	if reason != "" || done {
		r.mu.Unlock()
		if cleanup != receive.Unconfirmed {
			cleanRelayAssembly(mb, env.TransferID, cleanup)
		}
		return nil, done, reason
	}
	if existing != nil {
		if existing.Envelope.Sig != env.Sig {
			r.mu.Unlock()
			return nil, false, "invalid_argument"
		}
		existing.Announce(message.Bitmap, message.Inline, fromP2P, relayAnnounced)
		r.mu.Unlock()
		return existing, false, ""
	}
	if r.assembly != nil {
		if relayAnnounced {
			message.Defer()
			r.assembly.Wake()
		}
		r.mu.Unlock()
		return nil, false, "resource_exhausted"
	}
	mb.Claimed(env.Sig)

	mode := DeliveryLive
	if !fromP2P && message.Trigger != relay.Live {
		mode = DeliveryCatchup
	}
	asm = &relayAssembly{mailbox: mb, backendID: backendID, deliveryMode: mode}
	asm.relayReceiveCommit = relayReceiveCommit{route: receive.NewRoute(), signature: env.Sig, auditGen: r.e.auditGeneration()}
	var measure func(bool, int, time.Duration)
	if asm.auditGen != 0 {
		measure = func(peer bool, size int, elapsed time.Duration) {
			path := &asm.relayEvidence
			if peer {
				path = &asm.p2pEvidence
				path.recordTransportPath(r.e.peerTransportPath("", env.SenderID))
			}
			path.record(size, elapsed)
		}
	}
	asm.Assembly, err = relay.NewAssembly(r.e.recvDir(), ve, cc, asm.route.Discarded, measure)
	if err != nil {
		r.mu.Unlock()
		return nil, false, "unavailable"
	}
	asm.Announce(message.Bitmap, message.Inline, fromP2P, relayAnnounced)
	asmCtx, asmCancel := context.WithDeadline(mb.Context, time.UnixMilli(env.ExpiresMs))
	asm.cancel = asmCancel
	r.assembly = asm
	r.wg.Add(1)
	r.mu.Unlock()

	r.startAssembly(asmCtx, asm)
	return asm, false, ""
}

// Replay never starts another reader. A discarded peer transfer gets a
// negative receipt. HTTP cleanup is performed only after releasing the lock.
func (r *relayCoordinator) replayLocked(env relaycrypto.Envelope, active, peer bool) (done bool, cleanup receive.Outcome, reason string) {
	now := time.Now()
	outcome, err := r.receipts.Lookup(env, active, now)
	switch {
	case err != nil:
		return false, receive.Unconfirmed, "unavailable"
	case outcome == receive.Rejected:
		return false, receive.Unconfirmed, "invalid_argument"
	case peer && outcome == receive.Discarded:
		return false, receive.Unconfirmed, "discarded"
	case peer:
		return outcome.Committed(), receive.Unconfirmed, ""
	case active:
		return false, receive.Unconfirmed, ""
	case r.receipts.Delayed(env, now):
		return false, receive.Unconfirmed, "duplicate"
	case outcome != receive.Unconfirmed:
		r.receipts.Delay(env, now.Add(relayCleanupTimeout+relay.RetryBackoff))
		return false, outcome, "duplicate"
	default:
		return false, receive.Unconfirmed, ""
	}
}

func (r *relayCoordinator) startAssembly(asmCtx context.Context, asm *relayAssembly) {
	env, backendID := asm.Envelope, asm.backendID
	estPlain := max(env.TotalCiphertextBytes-int64(env.TotalChunks)*relaycrypto.GCMTagSize, 0)
	opID := r.e.startReceiveRoute(ReceiveOperation{
		BackendID:   backendID,
		PeerID:      ids.Device(env.SenderID),
		State:       ReceiveReceiving,
		ContentKind: "unknown",
		Progress: ReceiveProgress{
			TotalBytes: estPlain,
			PartCount:  env.TotalChunks,
		},
	}, asm.route, func() {
		r.recordAssemblyOutcome(env, receive.Discarded)
		r.e.discardHedge(hedgeIdentity{asm.Envelope.SenderID, asm.Envelope.TransferID}, asm.backendID)
		if asm.UsedPeer() {
			key := store.RelayDiscardKey(env.SenderID, env.TransferID, env.Sig)
			dedup := r.e.dedupRecord(key)
			dedup.RelaySignature = env.Sig
			if err := r.e.st.PutDedup(dedup); err != nil {
				r.e.logPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backendID), "unknown", fault.Internal)
			}
			r.sendClipAck(backendID, env.SenderID, env.TransferID, wire.ClipAckDiscarded)
		}
		asm.cancel()
	})
	asm.opID = opID

	go func() {
		defer r.wg.Done()
		result := r.runAssembly(asmCtx, asm)
		asm.cancel()
		if r.releaseAssembly(asm, result) {
			cleanRelayAssembly(asm.mailbox, env.TransferID, result)
		}
	}()
}

func (r *relayCoordinator) releaseAssembly(asm *relayAssembly, result receive.Outcome) (announced bool) {
	asm.Close()
	r.mu.Lock()
	announced = asm.Announced()
	now := time.Now()
	until := now.Add(relay.RetryBackoff)
	switch result {
	case receive.Temporary:
		until = time.UnixMilli(asm.Envelope.ExpiresMs)
	case receive.History, receive.Discarded:
		// A scan can run while the first acknowledgment is in flight.
		until = now
		if announced {
			until = now.Add(relayCleanupTimeout + relay.RetryBackoff)
		}
	case receive.Yielded:
		until = now
	}
	r.receipts.Delay(asm.Envelope, until)
	r.assembly = nil
	asm.mailbox.Resume()
	r.mu.Unlock()
	return announced
}

func (r *relayCoordinator) runAssembly(ctx context.Context, asm *relayAssembly) receive.Outcome {
	input, err := asm.Download(ctx, asm.mailbox, func(size int64, index int) { r.e.updateReceiveProgress(asm.opID, size, index) })
	switch {
	case errors.Is(err, relay.ErrYield):
		r.e.finishReceiveOp(asm.opID, ReceiveFailed, fault.New(fault.Unavailable, err.Error()))
		return receive.Yielded
	case errors.Is(err, relay.ErrGone):
		err = fault.New(fault.NotFound, err.Error())
	case errors.Is(err, relay.ErrChunkSize), errors.Is(err, relay.ErrChunkIndex):
		err = fault.New(fault.InvalidArgument, err.Error())
	}
	if err != nil {
		return r.handleAssemblyAbort(asm, err)
	}

	r.e.lifetime.Lock()
	startDone := r.e.lifetime.Started()
	starting := r.e.lifetime.Phase() == LifecycleStarting
	r.e.lifetime.Unlock()
	if starting {
		select {
		case <-startDone:
		case <-ctx.Done():
		}
	}
	if err := ctx.Err(); err != nil {
		return r.handleAssemblyAbort(asm, err)
	}

	return r.installRelay(ctx, asm, input)
}

func (r *relayCoordinator) installRelay(ctx context.Context, asm *relayAssembly, plainReader io.Reader) receive.Outcome {
	env := asm.Envelope
	p2pUsed := asm.UsedPeer()
	auditTransfer := asm.auditTransfer()
	clipMsg, herr := relaycrypto.ReadPlaintextHeader(plainReader)
	if herr != nil || clipMsg.ID != env.TransferID || clipMsg.Origin != env.SenderID {
		r.e.finishReceiveOp(asm.opID, ReceiveFailed, fault.New(fault.InvalidArgument, "malformed relay clip header"))
		if p2pUsed {
			r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
		}
		return receive.Rejected
	}

	recvParts := make([]receivePart, len(clipMsg.Parts))
	var declaredTotal int64
	for i, p := range clipMsg.Parts {
		declaredTotal += p.Size
		recvParts[i] = receivePart{file: p.Kind == "file", size: p.Size}
		if !recvParts[i].file {
			recvParts[i].mime = p.Name
		}
	}
	if err := r.e.checkClipLimits(recvParts); err != nil {
		return r.discardRelayAssembly(asm)
	}
	// Re-check peer authorization immediately before admission.
	if _, ok := r.e.authorizedPeerBackend(env.SenderID); !ok {
		return r.discardRelayAssembly(asm)
	}
	var hedgeView string
	if clipMsg.Hedged {
		if !clipMsg.HedgeEligible() || env.TotalChunks != 1 {
			r.e.finishReceiveOp(asm.opID, ReceiveFailed, fault.New(fault.InvalidArgument, "invalid hedged delivery"))
			return receive.Rejected
		}
		hedgeView = clipMsg.HedgeView()
	}
	adm, admission := r.e.admitReceiveWithResult(receiveRequest{
		ctx:               ctx,
		hedgeView:         hedgeView,
		hedgeRoute:        hedgeReceiveRelay,
		relay:             &asm.relayReceiveCommit,
		deliveryMode:      asm.deliveryMode,
		catchupID:         clipMsg.ReconnectCandidate,
		auditTransfer:     auditTransfer,
		sendSeq:           clipMsg.SendSeq,
		sendIntent:        clipMsg.SendIntent,
		sourceApplication: clipMsg.SourceApplication,
		traceParent:       clipMsg.TraceParent,
		backend:           asm.backendID,
		source:            ids.Device(env.SenderID),
		origin:            clipMsg.Origin,
		transfer:          clipMsg.ID,
		view:              clipMsg.Hash,
		total:             declaredTotal,
		parts:             recvParts,
	})
	switch admission {
	case receiveAdmitted:
	case receiveExplicitlyDiscarded, receiveConflictingView, receiveSuperseded, receiveLogicalDuplicate:
		return r.discardRelayAssembly(asm)
	case receiveAlreadyCommittedHistory:
		return r.confirmRelayReceipt(asm, receive.History, ReceiveCommitted, p2pUsed)
	case receiveAlreadyProcessed:
		// A duplicate temporary receipt stops this download without consuming it.
		return r.confirmRelayReceipt(asm, receive.Temporary, ReceiveDiscarded, p2pUsed)
	default:
		return r.handleAssemblyAbort(asm, fault.New(fault.Unavailable, "relay receive admission did not complete"))
	}

	body := &receiveBodyReader{r: content.ContextReader{Context: ctx, Reader: plainReader}, route: asm.route}
	snap, dir, rerr := wire.ReadClipBody(body, &clipMsg, r.e.recvDir())
	outcome, rerr := adm.finishBody(snap, dir, rerr)
	switch {
	case outcome == receive.Discarded:
		return r.discardRelayAssembly(asm)
	case rerr != nil:
		r.e.finishReceiveOp(asm.opID, ReceiveFailed, rerr)
		if p2pUsed {
			r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
		}
		if errors.Is(rerr, errReceiveHashMismatch) {
			return receive.Rejected
		}
		return receive.Unconfirmed
	case !outcome.Committed():
		return r.handleAssemblyAbort(asm, fault.New(fault.Unavailable, "relay receive did not commit"))
	}
	if hedgeView != "" {
		r.e.sendHedgeNotice(asm.backendID, hedgeIdentity{env.SenderID, env.TransferID}, hedgeView, "committed")
	}
	return r.confirmRelayReceipt(asm, outcome, ReceiveCommitted, p2pUsed)
}

func (r *relayCoordinator) confirmRelayReceipt(asm *relayAssembly, outcome receive.Outcome, state ReceiveState, p2pUsed bool) receive.Outcome {
	r.recordAssemblyOutcome(asm.Envelope, outcome)
	r.e.finishReceiveOp(asm.opID, state, nil)
	if p2pUsed {
		r.sendClipAck(asm.backendID, asm.Envelope.SenderID, asm.Envelope.TransferID, wire.ClipAckReceived)
	}
	return outcome
}

func (r *relayCoordinator) discardRelayAssembly(asm *relayAssembly) receive.Outcome {
	r.e.lifetime.Lock()
	asm.route.Reject()
	r.e.lifetime.Unlock()
	r.recordAssemblyOutcome(asm.Envelope, receive.Discarded)
	r.e.finishReceiveOp(asm.opID, ReceiveDiscarded, nil)
	usedP2P := asm.UsedPeer()
	if usedP2P {
		r.sendClipAck(asm.backendID, asm.Envelope.SenderID, asm.Envelope.TransferID, wire.ClipAckDiscarded)
	}
	return receive.Discarded
}

func (r *relayCoordinator) handleAssemblyAbort(asm *relayAssembly, err error) receive.Outcome {
	if asm.route.Discarded() {
		return r.discardRelayAssembly(asm)
	}
	usedP2P := asm.UsedPeer()
	r.e.finishReceiveOp(asm.opID, ReceiveFailed, err)
	if usedP2P {
		r.sendClipAck(asm.backendID, asm.Envelope.SenderID, asm.Envelope.TransferID, wire.ClipAckFailed)
	}
	return receive.Unconfirmed
}

func cleanRelayAssembly(mb *relay.Mailbox, transferID string, result receive.Outcome) {
	switch result {
	case receive.History:
		mb.Ack(transferID)
	case receive.Rejected, receive.Discarded:
		mb.Delete(transferID)
	}
}

// authorizedPeerBackend returns the authorized peer backend ID for trusted senderID.
func (e *Node) authorizedPeerBackend(senderID string) (ids.Plugin, bool) {
	e.lifetime.Lock()
	procs := append([]*peerProcBackend(nil), e.peerProcs...)
	e.lifetime.Unlock()
	for _, pp := range procs {
		ok, err := devices.Allowed(e.st, string(pp.id), senderID)
		if err == nil && ok && pp.SyncEnabled(senderID) {
			return pp.id, true
		}
	}
	return "", false
}

// ---- outbound zero-wait relay fallback ----

type relayPlan struct {
	reservationCleanup func(func())
	peerPK             []byte
	route              store.RelayRoute
	effectiveMax       int64
	key                delivery.Target
	view               backendView
	clip               wire.Clip
	packedImages       map[int]io.ReadCloser
	rejection          *fault.Error
}

// Both fresh plans and shared revalidation must negotiate the same image formats.
func (set sendSet) supportedBy(route store.RelayRoute) bool {
	return (route.OriginalImages || !containsOriginalImage(set)) &&
		(route.OriginalImagesV2 || !containsV2OriginalImage(set))
}

// A retry or a directed send usually names exactly one device.
func (e *Node) relayTargets(v backendView) []store.Device {
	if len(v.devices) == 1 {
		d, err := e.st.Device(string(v.devices[0]))
		if err != nil {
			return nil
		}
		return []store.Device{d}
	}
	ds, err := e.st.Devices()
	if err != nil {
		return nil
	}
	return ds
}

// Resolve trust, revision, route and policy from one binding. Revalidate
// them at authorization rather than replacing the revision during planning.
func (b *peerProcBackend) planRelayFallbacks(v backendView, live map[string]bool) ([]plannedPeerSend, *fault.Error) {
	e := b.e
	if e.relay == nil {
		return nil, nil
	}
	cli, _, limit, ok := e.relay.snapshotClient()
	if !ok {
		return nil, nil
	}
	_, trusted, official := e.relay.directory(context.Background(), false)
	files := hasFiles(v.set.c)
	var plans []plannedPeerSend
	var sizeErr *fault.Error
	for _, d := range e.relayTargets(v) {
		if live[d.ID] || !v.allowsDevice(d.ID) {
			continue
		}
		binding, err := e.st.InstanceBinding(d.ID, string(b.id))
		if err != nil || !devices.Authorized(d, binding) || !binding.SyncEnabled {
			continue
		}
		route, err := e.RelayRoute(d.ID)
		if err != nil || !relayRouteCanRefresh(cli, route, trusted, official) {
			continue
		}
		pv := v
		if !v.manual && !pv.filterBinding(b.id, binding.Policy, files) {
			continue
		}
		next, tooLarge := b.offlineSend(pv, d, binding, route, limit)
		if tooLarge {
			if v.manual {
				sizeErr = fault.New(fault.LimitExceeded, "content exceeds relay size limit while peer is offline")
			}
			continue
		}
		plans = append(plans, next)
	}
	return plans, sizeErr
}

func (b *peerProcBackend) offlineSend(v backendView, d store.Device, binding store.Binding, route store.RelayRoute, limit int64) (plannedPeerSend, bool) {
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	var rejection *fault.Error
	if !v.set.supportedBy(route) {
		rejection = unsupportedOriginalImage()
	} else if v.set.total > limit && !hasTIFF(v.set) {
		return plannedPeerSend{}, true
	}
	key := delivery.Target{Backend: b.id, Kind: delivery.TargetDevice, ID: d.ID}
	return plannedPeerSend{
		s:    session{Peer: d.ID, Binding: binding.ID, BindingRevision: binding.AuthRevision},
		view: v, key: key, clip: b.clipOf(v),
		relay: relayPlan{peerPK: d.PublicKey, route: route, effectiveMax: limit, key: key, view: v, clip: b.wireClipOf(v), rejection: rejection},
	}, false
}

func (b *peerProcBackend) wireClipOf(v backendView) wire.Clip {
	c := wire.Clip{
		SourceApplication:  v.set.c.Source.Clone(),
		T:                  "clip",
		ID:                 v.id,
		Origin:             b.e.ident.DeviceID(),
		TS:                 max(v.tsMs, 0),
		Hash:               v.set.hash,
		ReconnectCandidate: v.reconnectCatchup.id,
	}
	if v.sendSeq != 0 {
		c.SendSeq, c.SendIntent = v.sendSeq, v.sendIntent()
	}
	for _, p := range v.set.parts {
		pm := wire.PartMeta{Size: p.Desc.Size}
		if p.Desc.Kind == content.PartFile {
			pm.Kind, pm.Name = "file", p.Desc.Name
		} else if clip.IsOriginalImage(p.Desc.MIME) {
			pm.Kind, pm.Name = "image", p.Desc.MIME
		} else {
			pm.Kind, pm.Name = "fmt", p.Desc.MIME
		}
		c.Parts = append(c.Parts, pm)
	}
	return c
}

func (b *peerProcBackend) wakePeer(peerID string) {
	if bridge, ok := b.pb.(plugin.PeerRelayBridge); ok {
		bridge.WakePeer(peerID)
	}
}

func isTextOnlySendSet(set sendSet) bool {
	if len(set.parts) == 0 {
		return false
	}
	for _, p := range set.parts {
		if p == nil || p.Desc.Kind != content.PartRepresentation {
			return false
		}
		mimeType := strings.ToLower(strings.TrimSpace(p.Desc.MIME))
		if semi := strings.IndexByte(mimeType, ';'); semi >= 0 {
			mimeType = strings.TrimSpace(mimeType[:semi])
		}
		if !strings.HasPrefix(mimeType, "text/") {
			return false
		}
	}
	return true
}

func deleteRelayTransfer(parent context.Context, cli *relayclient.Client, route store.RelayRoute, transferID string) {
	ctx, cancel := context.WithTimeout(parent, relayCleanupTimeout)
	defer cancel()
	_ = cli.DeleteTransferAsSender(ctx, route.MailboxID, route.DeliveryToken, transferID)
}

func (b *peerProcBackend) sendViaRelay(ctx context.Context, plan relayPlan, h *dispatchHost, queued time.Time) (transferFact, error) {
	started := time.Now()
	e := b.e
	limit, canUseCompatibility, err := b.checkRelaySend(ctx, plan)
	if err != nil {
		return transferFact{CanUseCompatibility: canUseCompatibility}, err
	}
	plan.effectiveMax = limit
	cli, _, ok := e.relay.outboundClient(ctx, plan.route, true)
	if !ok {
		return transferFact{CanUseCompatibility: true}, fault.Retryable(fault.New(fault.Unavailable, "relay route or credential is unavailable"))
	}
	checked := time.Now()

	var cleanupPacked func()
	plan, cleanupPacked, err = e.packRelayImages(ctx, plan)
	if err != nil {
		return transferFact{}, err
	}
	defer cleanupPacked()
	hdrBytes, err := relaycrypto.EncodePlaintextHeader(plan.clip)
	if err != nil {
		return transferFact{}, err
	}
	bodyBytes := relayBodySize(plan.clip)
	if bodyBytes > plan.effectiveMax {
		return transferFact{CanUseCompatibility: true}, fault.New(fault.LimitExceeded, "content exceeds relay size limit")
	}
	plainTotal := int64(len(hdrBytes)) + bodyBytes
	chunkSize, totalChunks, err := relaycrypto.ChunkParams(plainTotal)
	if err != nil {
		return transferFact{}, fault.New(fault.LimitExceeded, "content too large for relay chunking")
	}
	if plainTotal+int64(totalChunks)*relaycrypto.GCMTagSize > plan.effectiveMax {
		return transferFact{CanUseCompatibility: true}, fault.New(fault.LimitExceeded, "encrypted payload exceeds relay limit")
	}
	bodies, err := e.relayChunkBodies(plan, chunkSize, totalChunks, plainTotal)
	if err != nil {
		return transferFact{}, err
	}
	defer bodies.close()
	env, prep, err := e.sealRelayPayload(ctx, cli.Origin(), plan, hdrBytes, chunkSize, totalChunks, bodies.write)
	if err != nil {
		return transferFact{}, err
	}
	prep.Queue, prep.Checks = started.Sub(queued), checked.Sub(started)
	if err := b.authorizeCatchupSend(ctx, plan.key.ID, plan.view); err != nil {
		return transferFact{}, err
	}
	// Routes can be withdrawn while the encrypted payload is being prepared.
	if _, ok := e.relay.currentPeerRoute(plan.route); !ok {
		return transferFact{CanUseCompatibility: true}, fault.Retryable(fault.New(fault.Unavailable, "relay route is unavailable"))
	}
	return b.uploadRelay(ctx, plan, h, cli, env, bodies, prep)
}

func (b *peerProcBackend) uploadRelay(ctx context.Context, plan relayPlan, h *dispatchHost, cli *relayclient.Client, env relaycrypto.Envelope, bodies relayBodies, prep *relayclient.CreatePreparation) (transferFact, error) {
	totalChunks, totalCT := env.TotalChunks, env.TotalCiphertextBytes
	createResp, err := relay.Create(ctx, cli, plan.delivery(env), bodies, prep, plan.reservationCleanup, plan.clip.Hedged, isTextOnlySendSet(plan.view.set))
	if errors.Is(err, relay.ErrReservation) {
		return transferFact{}, fault.New(fault.InvalidState, err.Error())
	}
	if err != nil {
		var rejected *relayclient.Error
		denied := errors.As(err, &rejected) && (rejected.Status == 413 || rejected.Status == 429)
		return transferFact{CanUseCompatibility: denied}, err
	}
	if totalChunks == 1 && (createResp.UploadMode == "inline" || createResp.UploadMode == "direct") {
		return plan.stored(h), nil
	}
	upload := relay.NewUpload(cli, plan.delivery(env), createResp.UploadURLs)
	chunks := relay.NewChunks(totalChunks)
	if totalChunks == 1 {
		err = upload.Batch(chunks, nil).Run(ctx, bodies, nil)
		if err == nil {
			return plan.stored(h), nil
		}
		if plan.clip.Hedged {
			return transferFact{PossibleCommit: chunks.MayBeStored()}, err
		}
		plan.abort(ctx, cli, env.TransferID, chunks)
		return transferFact{}, err
	}
	bridge, _ := b.pb.(plugin.PeerRelayHandoffBridge)
	wake, unwatch := b.e.relay.watchPeerUp(plan.key.ID)
	defer unwatch()
	result, err := upload.Send(ctx, chunks, relay.Handoff{Peer: plan.key.ID, Bridge: bridge, Wake: wake, LargeFile: plan.view.set.hasLargeFile(), Source: bodies, Report: func(p relay.Progress) {
		if p.Switching {
			h.Report(plan.key, delivery.Update{Route: delivery.RouteHybrid})
			return
		}
		total := plan.view.set.total
		sent := min(p.CiphertextBytes*total/max(totalCT, 1), total)
		var stage delivery.ReceiptStage
		if p.LocalWritten {
			sent, stage = total, delivery.ReceiptStageLocalWritten
		}
		h.Report(plan.key, delivery.Update{Receipt: stage, Progress: &delivery.TransferProgress{BytesSent: sent, TotalBytes: total, PartCount: len(plan.view.set.parts)}})
	}})
	route := delivery.RouteRelay
	if result.Hybrid {
		route = delivery.RouteHybrid
	}
	if err != nil && errors.Is(context.Cause(ctx), delivery.ErrSuperseded) && relaycrypto.CountBits(chunks.Snapshot().Committed, totalChunks) == totalChunks {
		return transferFact{Receipt: delivery.ReceiptStageRelayStored, Route: route}, nil
	}
	if err != nil {
		if !result.AwaitExpiry {
			plan.abort(ctx, cli, env.TransferID, chunks)
		}
		return transferFact{}, handoffFailure(err)
	}
	if result.Receipt == rpc.ReceiptRemoteDiscarded {
		deleteRelayTransfer(context.Background(), cli, plan.route, env.TransferID)
	}
	if result.Receipt == "" {
		result.Receipt = delivery.RelayStored
	}
	return transferFact{Receipt: delivery.ReceiptStage(result.Receipt), Route: route}, nil
}

func (p relayPlan) stored(h *dispatchHost) transferFact {
	total := p.view.set.total
	h.Report(p.key, delivery.Update{Progress: &delivery.TransferProgress{BytesSent: total, TotalBytes: total, PartCount: len(p.view.set.parts)}})
	return transferFact{Receipt: delivery.ReceiptStageRelayStored, Route: delivery.RouteRelay}
}

func (p relayPlan) abort(ctx context.Context, cli *relayclient.Client, id string, chunks *relay.Chunks) {
	// DELETE can erase an already committed transfer. Leave an ambiguous
	// supersession to mailbox expiry once all commits may have reached Relay.
	if !errors.Is(context.Cause(ctx), delivery.ErrSuperseded) || !chunks.MayBeStored() {
		deleteRelayTransfer(context.Background(), cli, p.route, id)
	}
}

func handoffFailure(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fault.Context(err)
	case errors.Is(err, relay.ErrAckTimeout):
		return fault.New(fault.Timeout, relay.ErrAckTimeout.Error())
	case errors.Is(err, relay.ErrRecoveryUnavailable), errors.Is(err, relay.ErrRefused), errors.Is(err, relay.ErrDisconnected), errors.Is(err, relay.ErrEarlyAck), errors.Is(err, relay.ErrAck):
		return fault.New(fault.Unavailable, err.Error())
	default:
		return err
	}
}
