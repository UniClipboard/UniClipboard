package receive

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/transport"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const (
	relayCleanupTimeout                  = relay.CleanupTimeout
	relaySkippedBacklogKey               = "relay.skipped_backlog"
	unknownReceiveDuration time.Duration = -1
)

// Compile-time check that *Service implements relay.Receiver.
var _ relay.Receiver = (*Service)(nil)

type relayAssembly struct {
	*relay.Assembly
	mailbox      *relay.Mailbox
	backendID    api.PluginID
	deliveryMode api.DeliveryMode
	opID         api.OperationID
	cancel       context.CancelFunc
	relayReceiveCommit
	p2pEvidence, relayEvidence RelayPathEvidence
}

// RelayPathEvidence accumulates chunk, byte, timing, and link path facts for one route.
type RelayPathEvidence struct {
	chunks        int
	bytes         int64
	duration      time.Duration
	transportPath string
}

func (p *RelayPathEvidence) Record(size int, duration time.Duration) {
	p.chunks++
	p.bytes += int64(size)
	if duration < 0 {
		p.duration = unknownReceiveDuration
	} else if p.duration >= 0 {
		p.duration += duration
	}
}

func (p *RelayPathEvidence) RecordTransportPath(path string) {
	if path == "" {
		return
	}
	if transport.IsKnownTransportPath(path) || p.transportPath == "" {
		p.transportPath = path
	}
}

func (p RelayPathEvidence) AuditPath() *api.AuditReceivePath {
	if p.chunks == 0 {
		return nil
	}
	path := &api.AuditReceivePath{Chunks: &p.chunks, Bytes: p.bytes, TransportPath: p.transportPath}
	if p.duration >= 0 {
		ms := p.duration.Milliseconds()
		path.DurationMs = &ms
	}
	return path
}

func (a *relayAssembly) auditTransfer() *api.AuditReceiveTransfer {
	p2p, relayPath := a.p2pEvidence.AuditPath(), a.relayEvidence.AuditPath()
	var route api.TransportRoute
	switch {
	case p2p != nil && relayPath != nil:
		route = api.RouteHybrid
	case p2p != nil:
		route = api.RouteP2P
	case relayPath != nil:
		route = api.RouteRelay
	default:
		return nil
	}
	return &api.AuditReceiveTransfer{
		Route: string(route), DeliveryMode: string(a.deliveryMode), P2P: p2p, Relay: relayPath,
	}
}

func (s *Service) activeAssemblyLocked(sender, id string) *relayAssembly {
	a := s.relayAssembly
	if a != nil && a.Envelope.SenderID == sender && a.Envelope.TransferID == id {
		return a
	}
	return nil
}

// WaitAssemblies waits for all in-flight Relay receive assemblies to finish.
func (s *Service) WaitAssemblies() { s.relayWG.Wait() }

// ResetReceiptsBackoff clears local retry backoff after auth or fleet changes.
func (s *Service) ResetReceiptsBackoff() {
	s.relayMu.Lock()
	s.relayReceipts.ResetBackoff()
	s.relayMu.Unlock()
}

// CancelAssemblyForPeer cancels an active Relay assembly from deviceID if any.
func (s *Service) CancelAssemblyForPeer(deviceID string) {
	s.relayMu.Lock()
	a := s.relayAssembly
	s.relayMu.Unlock()
	if a != nil && a.Envelope.SenderID == deviceID {
		a.cancel()
	}
}

// RelayAssembly implements relay.Receiver.
func (s *Service) RelayAssembly(mb *relay.Mailbox, id string) *relay.Assembly {
	s.relayMu.Lock()
	defer s.relayMu.Unlock()
	if a := s.relayAssembly; a != nil && a.mailbox == mb && a.Envelope.TransferID == id {
		return a.Assembly
	}
	return nil
}

func (s *Service) recordAssemblyOutcome(env relaycrypto.Envelope, result Outcome) {
	s.relayMu.Lock()
	s.relayReceipts.Record(env, result)
	s.relayMu.Unlock()
}

// OnRelayHandoffOffer implements delivery.PeerInbound.
func (s *Service) OnRelayHandoffOffer(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck {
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
	mailbox := s.relay.Load().ForEnvelope(env)
	if mailbox == nil {
		return reject("unavailable")
	}
	message := mailbox.Announcement(env, offer.RelayUploadedBitmap, relay.PeerOffer)
	asm, alreadyDone, rejReason := s.admitOrGetAssembly(message)
	if alreadyDone {
		allOnes, _ := relaycrypto.NewBitmap(env.TotalChunks)
		allZeros, _ := relaycrypto.NewBitmap(env.TotalChunks)
		for i := range env.TotalChunks {
			relaycrypto.SetBit(allOnes, i)
		}
		if bid, allowed := s.authorizedPeerBackend(peerID); allowed {
			s.links.SendClipAck(bid, peerID, env.TransferID, wire.ClipAckReceived)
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

// OnRelayHandoffChunk implements delivery.PeerInbound.
func (s *Service) OnRelayHandoffChunk(peerID, transferID string, index int, ciphertext []byte, readDuration time.Duration) plugin.RelayChunkAck {
	s.relayMu.Lock()
	a := s.activeAssemblyLocked(peerID, transferID)
	outcome := s.relayReceipts.Recent(peerID, transferID, time.Now())
	s.relayMu.Unlock()
	if a != nil {
		return a.PeerChunk(index, ciphertext, readDuration)
	}
	ack := plugin.RelayChunkAck{TransferID: transferID, Index: index, Status: wire.RelayChunkAckRejected}
	switch outcome {
	case History, Temporary:
		ack.Status = wire.RelayChunkAckCompleted
	case Discarded:
		ack.Status = wire.RelayChunkAckDiscarded
	}
	return ack
}

func (s *Service) authorizedPeerBackend(senderID string) (api.PluginID, bool) {
	for pp := range s.links {
		ok, err := devices.Allowed(s.st, string(pp.ID()), senderID)
		if err == nil && ok && pp.SyncEnabled(senderID) {
			return pp.ID(), true
		}
	}
	return "", false
}

func (s *Service) verifyReceiveEnvelope(client *relayclient.Client, env relaycrypto.Envelope, now time.Time) (relaycrypto.VerifiedEnvelope, api.PluginID, string) {
	d, err := s.st.Device(env.SenderID)
	if err != nil || d.Trust != store.TrustTrusted {
		return relaycrypto.VerifiedEnvelope{}, "", "permission_denied"
	}
	backendID, allowed := s.authorizedPeerBackend(env.SenderID)
	if !allowed {
		return relaycrypto.VerifiedEnvelope{}, "", "policy"
	}
	ve, err := client.VerifyEnvelope(env, s.ident.DeviceID(), d.PublicKey, now)
	if err != nil {
		return relaycrypto.VerifiedEnvelope{}, "", "invalid_argument"
	}
	stride := int64(env.ChunkSize + relaycrypto.GCMTagSize)
	lastCiphertextBytes := env.TotalCiphertextBytes - int64(env.TotalChunks-1)*stride
	if lastCiphertextBytes <= relaycrypto.GCMTagSize || lastCiphertextBytes > stride {
		return relaycrypto.VerifiedEnvelope{}, "", "invalid_argument"
	}
	s.rt.Lock()
	settings := s.pol.Settings.Sync
	s.rt.Unlock()
	if !settings.Enabled || !settings.Relay.Enabled {
		return relaycrypto.VerifiedEnvelope{}, "", "policy"
	}
	if env.TotalCiphertextBytes > relay.MaxBytes(settings.Relay) {
		return relaycrypto.VerifiedEnvelope{}, "", "limit_exceeded"
	}
	return ve, backendID, ""
}

// RelayMessage implements relay.Receiver.
func (s *Service) RelayMessage(message relay.Message) string {
	_, _, reason := s.admitOrGetAssembly(message)
	mb := message.Mailbox
	switch reason {
	case "duplicate":
		relayclient.LogReceiveStep(mb.Context, s.log, "assembly_admit", "duplicate", nil)
	case "":
		relayclient.LogReceiveStep(mb.Context, s.log, "assembly_admit", "accepted", nil)
	default:
		relayclient.LogReceiveStep(mb.Context, s.log, "assembly_admit", "rejected", nil, slog.String("relay_code", reason))
	}
	return reason
}

func (s *Service) admitOrGetAssembly(message relay.Message) (asm *relayAssembly, alreadyDone bool, rejectReason string) {
	mb, env := message.Mailbox, message.Envelope
	fromP2P := message.Trigger == relay.PeerOffer
	origin := mb.Client.Origin()
	ve, backendID, reason := s.verifyReceiveEnvelope(mb.Client, env, time.Now())
	if reason != "" {
		if reason == "limit_exceeded" && !fromP2P {
			mb.Delete(env.TransferID)
		}
		return nil, false, reason
	}
	relayAnnounced := !fromP2P || relaycrypto.CountBits(message.Bitmap, env.TotalChunks) != 0
	cc, err := relay.OpenCipher(s.ident, origin, ve, fromP2P)
	if err != nil {
		return nil, false, "invalid_argument"
	}

	s.relayMu.Lock()
	if !s.relay.Current(origin, mb) {
		s.relayMu.Unlock()
		return nil, false, "unavailable"
	}
	existing := s.activeAssemblyLocked(env.SenderID, env.TransferID)
	done, cleanup, reason := s.replayLocked(env, existing != nil, fromP2P)
	if reason != "" || done {
		s.relayMu.Unlock()
		if cleanup != Unconfirmed {
			cleanRelayAssembly(mb, env.TransferID, cleanup)
		}
		return nil, done, reason
	}
	if existing != nil {
		if existing.Envelope.Sig != env.Sig {
			s.relayMu.Unlock()
			return nil, false, "invalid_argument"
		}
		existing.Announce(message.Bitmap, message.Inline, fromP2P, relayAnnounced)
		s.relayMu.Unlock()
		return existing, false, ""
	}
	if s.relayAssembly != nil {
		if relayAnnounced {
			message.Defer()
			s.relayAssembly.Wake()
		}
		s.relayMu.Unlock()
		return nil, false, "resource_exhausted"
	}
	mb.Claimed(env.Sig)

	mode := api.DeliveryLive
	if !fromP2P && message.Trigger != relay.Live {
		mode = api.DeliveryCatchup
	}
	asm = &relayAssembly{mailbox: mb, backendID: backendID, deliveryMode: mode}
	asm.relayReceiveCommit = relayReceiveCommit{route: NewRoute(), signature: env.Sig, auditGen: s.obs.Generation()}
	var measure func(bool, int, time.Duration)
	if asm.auditGen != 0 {
		measure = func(peer bool, size int, elapsed time.Duration) {
			path := &asm.relayEvidence
			if peer {
				path = &asm.p2pEvidence
				path.RecordTransportPath(s.links.PeerTransportPath("", env.SenderID))
			}
			path.Record(size, elapsed)
		}
	}
	asm.Assembly, err = relay.NewAssembly(s.RecvDir(), ve, cc, asm.route.Discarded, measure)
	if err != nil {
		s.relayMu.Unlock()
		return nil, false, "unavailable"
	}
	asm.Announce(message.Bitmap, message.Inline, fromP2P, relayAnnounced)
	asmCtx, asmCancel := context.WithDeadline(mb.Context, time.UnixMilli(env.ExpiresMs))
	asm.cancel = asmCancel
	s.relayAssembly = asm
	s.relayWG.Add(1)
	s.relayMu.Unlock()

	s.startAssembly(asmCtx, asm)
	return asm, false, ""
}

func (s *Service) replayLocked(env relaycrypto.Envelope, active, peer bool) (done bool, cleanup Outcome, reason string) {
	now := time.Now()
	outcome, err := s.relayReceipts.Lookup(env, active, now)
	switch {
	case err != nil:
		return false, Unconfirmed, "unavailable"
	case outcome == Rejected:
		return false, Unconfirmed, "invalid_argument"
	case peer && outcome == Discarded:
		return false, Unconfirmed, "discarded"
	case peer:
		return outcome.Committed(), Unconfirmed, ""
	case active:
		return false, Unconfirmed, ""
	case s.relayReceipts.Delayed(env, now):
		return false, Unconfirmed, "duplicate"
	case outcome != Unconfirmed:
		s.relayReceipts.Delay(env, now.Add(relayCleanupTimeout+relay.RetryBackoff))
		return false, outcome, "duplicate"
	default:
		return false, Unconfirmed, ""
	}
}

func (s *Service) startAssembly(asmCtx context.Context, asm *relayAssembly) {
	env, backendID := asm.Envelope, asm.backendID
	estPlain := max(env.TotalCiphertextBytes-int64(env.TotalChunks)*relaycrypto.GCMTagSize, 0)
	opID := s.startReceiveRoute(api.ReceiveOperation{
		BackendID:   backendID,
		PeerID:      api.DeviceID(env.SenderID),
		State:       api.ReceiveReceiving,
		ContentKind: "unknown",
		Progress: api.ReceiveProgress{
			TotalBytes: estPlain,
			PartCount:  env.TotalChunks,
		},
	}, asm.route, func() {
		s.recordAssemblyOutcome(env, Discarded)
		s.discardHedge(hedgeIdentity{asm.Envelope.SenderID, asm.Envelope.TransferID}, asm.backendID)
		if asm.UsedPeer() {
			key := store.RelayDiscardKey(env.SenderID, env.TransferID, env.Sig)
			dedup := s.dedupRecord(key)
			dedup.RelaySignature = env.Sig
			if err := s.st.PutDedup(dedup); err != nil {
				s.obs.LogPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backendID), "unknown", api.CodeInternal)
			}
			s.links.SendClipAck(backendID, env.SenderID, env.TransferID, wire.ClipAckDiscarded)
		}
		asm.cancel()
	})
	asm.opID = opID

	go func() {
		defer s.relayWG.Done()
		span := asm.mailbox.Client.Quality().Start()
		asm.quality = span
		result := s.runAssembly(asmCtx, asm)
		if asm.Announced() && result != Yielded {
			phase := "receive"
			if asm.UsedPeer() {
				phase = "mixed"
			}
			outcome := "failed"
			switch {
			case result.Committed():
				outcome = "succeeded"
			case result == Discarded:
				outcome = "discarded"
			case asmCtx.Err() != nil:
				outcome = relayclient.Result(asmCtx.Err())
			}
			span.End(phase, outcome, env.TotalCiphertextBytes)
		}
		asm.cancel()
		if s.releaseAssembly(asm, result) {
			cleanRelayAssembly(asm.mailbox, env.TransferID, result)
		}
	}()
}

func (s *Service) releaseAssembly(asm *relayAssembly, result Outcome) (announced bool) {
	asm.Close()
	s.relayMu.Lock()
	announced = asm.Announced()
	now := time.Now()
	until := now.Add(relay.RetryBackoff)
	switch result {
	case Temporary:
		until = time.UnixMilli(asm.Envelope.ExpiresMs)
	case History, Discarded:
		until = now
		if announced {
			until = now.Add(relayCleanupTimeout + relay.RetryBackoff)
		}
	case Yielded:
		until = now
	}
	s.relayReceipts.Delay(asm.Envelope, until)
	s.relayAssembly = nil
	asm.mailbox.Resume()
	s.relayMu.Unlock()
	return announced
}

func (s *Service) runAssembly(ctx context.Context, asm *relayAssembly) Outcome {
	input, err := asm.Download(ctx, asm.mailbox, func(size int64, index int) { s.updateReceiveProgress(asm.opID, size, index) })
	switch {
	case errors.Is(err, relay.ErrYield):
		s.finishReceiveOp(asm.opID, api.ReceiveFailed, fault.New(api.CodeUnavailable, err.Error()))
		return Yielded
	case errors.Is(err, relay.ErrGone):
		err = fault.New(api.CodeNotFound, err.Error())
	case errors.Is(err, relay.ErrChunkSize), errors.Is(err, relay.ErrChunkIndex):
		err = fault.New(api.CodeInvalidArgument, err.Error())
	}
	if err != nil {
		return s.handleAssemblyAbort(asm, err)
	}

	s.rt.Lock()
	startDone := s.rt.Started()
	starting := s.rt.Phase() == api.LifecycleStarting
	s.rt.Unlock()
	if starting {
		select {
		case <-startDone:
		case <-ctx.Done():
		}
	}
	if err := ctx.Err(); err != nil {
		return s.handleAssemblyAbort(asm, err)
	}

	return s.installRelay(ctx, asm, input)
}

func (s *Service) installRelay(ctx context.Context, asm *relayAssembly, plainReader io.Reader) Outcome {
	env := asm.Envelope
	p2pUsed := asm.UsedPeer()
	if p2pUsed || !asm.Announced() {
		asm.quality = syncdiag.RelaySpan{}
	}
	var auditTransfer *api.AuditReceiveTransfer
	if asm.auditGen != 0 {
		auditTransfer = asm.auditTransfer()
	}
	clipMsg, herr := relaycrypto.ReadPlaintextHeader(plainReader)
	if herr != nil || clipMsg.ID != env.TransferID || clipMsg.Origin != env.SenderID {
		s.finishReceiveOp(asm.opID, api.ReceiveFailed, fault.New(api.CodeInvalidArgument, "malformed relay clip header"))
		if p2pUsed {
			s.links.SendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
		}
		return Rejected
	}

	recvParts := make([]ReceivePart, len(clipMsg.Parts))
	var declaredTotal int64
	for i, p := range clipMsg.Parts {
		declaredTotal += p.Size
		recvParts[i] = ReceivePart{File: p.Kind == "file", Size: p.Size}
		if !recvParts[i].File {
			recvParts[i].MIME = p.Name
		}
	}
	if err := s.checkClipLimits(recvParts, api.RouteRelay); err != nil {
		return s.discardRelayAssembly(asm)
	}
	if _, ok := s.authorizedPeerBackend(env.SenderID); !ok {
		return s.discardRelayAssembly(asm)
	}
	var hedgeView string
	if clipMsg.Hedged {
		if !clipMsg.HedgeEligible() || env.TotalChunks != 1 {
			s.finishReceiveOp(asm.opID, api.ReceiveFailed, fault.New(api.CodeInvalidArgument, "invalid hedged delivery"))
			return Rejected
		}
		hedgeView = clipMsg.HedgeView()
	}
	adm, admission := s.admitReceiveWithResult(ReceiveRequest{
		Ctx:               ctx,
		HedgeView:         hedgeView,
		HedgeRoute:        hedgeReceiveRelay,
		Relay:             &asm.relayReceiveCommit,
		DeliveryMode:      asm.deliveryMode,
		CatchupID:         clipMsg.ReconnectCandidate,
		AuditTransfer:     auditTransfer,
		SendSeq:           clipMsg.SendSeq,
		SendIntent:        clipMsg.SendIntent,
		SourceApplication: clipMsg.SourceApplication,
		TraceParent:       clipMsg.TraceParent,
		Backend:           asm.backendID,
		Source:            api.DeviceID(env.SenderID),
		Origin:            clipMsg.Origin,
		Transfer:          clipMsg.ID,
		View:              clipMsg.Hash,
		Total:             declaredTotal,
		Parts:             recvParts,
	})
	switch admission {
	case receiveAdmitted:
	case receiveExplicitlyDiscarded, receiveConflictingView, receiveSuperseded, receiveLogicalDuplicate:
		return s.discardRelayAssembly(asm)
	case receiveAlreadyCommittedHistory:
		return s.confirmRelayReceipt(asm, History, api.ReceiveCommitted, p2pUsed)
	case receiveAlreadyProcessed:
		return s.confirmRelayReceipt(asm, Temporary, api.ReceiveDiscarded, p2pUsed)
	default:
		return s.handleAssemblyAbort(asm, fault.New(api.CodeUnavailable, "relay receive admission did not complete"))
	}

	body := &receiveBodyReader{r: content.ContextReader{Context: ctx, Reader: plainReader}, route: asm.route}
	snap, dir, rerr := wire.ReadClipBody(body, &clipMsg, s.RecvDir())
	outcome, rerr := adm.finishBody(snap, dir, rerr)
	switch {
	case outcome == Discarded:
		return s.discardRelayAssembly(asm)
	case rerr != nil:
		s.finishReceiveOp(asm.opID, api.ReceiveFailed, rerr)
		if p2pUsed {
			s.links.SendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
		}
		if errors.Is(rerr, errReceiveHashMismatch) {
			return Rejected
		}
		return Unconfirmed
	case !outcome.Committed():
		return s.handleAssemblyAbort(asm, fault.New(api.CodeUnavailable, "relay receive did not commit"))
	}
	if hedgeView != "" {
		s.sendHedgeNotice(asm.backendID, hedgeIdentity{env.SenderID, env.TransferID}, hedgeView, "committed")
	}
	return s.confirmRelayReceipt(asm, outcome, api.ReceiveCommitted, p2pUsed)
}

func (s *Service) confirmRelayReceipt(asm *relayAssembly, outcome Outcome, state api.ReceiveState, p2pUsed bool) Outcome {
	s.recordAssemblyOutcome(asm.Envelope, outcome)
	s.finishReceiveOp(asm.opID, state, nil)
	if p2pUsed {
		s.links.SendClipAck(asm.backendID, asm.Envelope.SenderID, asm.Envelope.TransferID, wire.ClipAckReceived)
	}
	return outcome
}

func (s *Service) discardRelayAssembly(asm *relayAssembly) Outcome {
	s.rt.Lock()
	asm.route.Reject()
	s.rt.Unlock()
	s.recordAssemblyOutcome(asm.Envelope, Discarded)
	s.finishReceiveOp(asm.opID, api.ReceiveDiscarded, nil)
	if asm.UsedPeer() {
		s.links.SendClipAck(asm.backendID, asm.Envelope.SenderID, asm.Envelope.TransferID, wire.ClipAckDiscarded)
	}
	return Discarded
}

func (s *Service) handleAssemblyAbort(asm *relayAssembly, err error) Outcome {
	if asm.route.Discarded() {
		return s.discardRelayAssembly(asm)
	}
	s.finishReceiveOp(asm.opID, api.ReceiveFailed, err)
	if asm.UsedPeer() {
		s.links.SendClipAck(asm.backendID, asm.Envelope.SenderID, asm.Envelope.TransferID, wire.ClipAckFailed)
	}
	return Unconfirmed
}

func cleanRelayAssembly(mb *relay.Mailbox, transferID string, result Outcome) {
	switch result {
	case History:
		mb.Ack(transferID)
	case Rejected, Discarded:
		mb.Delete(transferID)
	}
}

// ---- Relay catch-up selection ----

// RelayPending implements relay.Receiver.
func (s *Service) RelayPending(ctx context.Context, entries []relay.Message, now time.Time) error {
	pending := entries[:0]
	for _, item := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.relayEligible(item, now) {
			pending = append(pending, item)
		}
	}
	slices.SortFunc(pending, comparePendingTransfers)
	if len(pending) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	if pending[0].Trigger == relay.Manual {
		for _, item := range pending {
			if item.Ready && s.RelayMessage(item) == "resource_exhausted" {
				break
			}
		}
		return nil
	}
	for _, item := range pending {
		if item.Ready && item.DeferredLive {
			s.RelayMessage(item)
		}
	}
	item, err := s.selectRelayCatchUp(ctx, pending, now)
	if item != nil && err == nil {
		s.RelayMessage(*item)
	}
	return err
}

func comparePendingTransfers(a, b relay.Message) int {
	return cmp.Or(cmp.Compare(b.Envelope.CreatedMs, a.Envelope.CreatedMs),
		cmp.Compare(b.Envelope.SenderID, a.Envelope.SenderID), cmp.Compare(b.Envelope.TransferID, a.Envelope.TransferID),
		cmp.Compare(b.Envelope.Sig, a.Envelope.Sig))
}

func (s *Service) relayEligible(item relay.Message, now time.Time) bool {
	mb, env, bitmap := item.Mailbox, item.Envelope, item.Bitmap
	s.relayMu.Lock()
	active := s.activeAssemblyLocked(env.SenderID, env.TransferID)
	if active != nil {
		if active.Envelope.Sig == env.Sig {
			active.Announce(bitmap, nil, false, true)
		}
		s.relayMu.Unlock()
		return false
	}
	outcome, _ := s.relayReceipts.Lookup(env, false, now)
	s.relayMu.Unlock()
	if outcome != Unconfirmed {
		if outcome != Rejected {
			s.RelayMessage(item)
		}
		return false
	}
	origin := mb.Client.Origin()
	verified, _, reason := s.verifyReceiveEnvelope(mb.Client, env, now)
	if reason != "" {
		if item.Ready && reason == "limit_exceeded" {
			mb.Delete(env.TransferID)
		}
		return false
	}
	if item.Ready {
		if _, err := relaycrypto.OpenCEK(s.ident, origin, verified); err != nil {
			return false
		}
	}
	return true
}

func (s *Service) selectRelayCatchUp(ctx context.Context, pending []relay.Message, now time.Time) (*relay.Message, error) {
	data, err := s.st.Meta(relaySkippedBacklogKey)
	if err != nil {
		return nil, err
	}
	skipped := make(map[string]int64)
	if len(data) > 0 {
		if err := json.Unmarshal(data, &skipped); err != nil {
			return nil, err
		}
	}
	nowMs := now.UnixMilli()
	for i, item := range pending {
		if !item.Ready || item.DeferredLive || skipped[item.Envelope.Sig] > nowMs {
			continue
		}
		if err := s.rememberOlderBacklog(ctx, pending[i+1:], skipped, nowMs); err != nil {
			return nil, err
		}
		return &pending[i], nil
	}
	return nil, nil
}

func (s *Service) rememberOlderBacklog(ctx context.Context, older []relay.Message, skipped map[string]int64, nowMs int64) error {
	changed := false
	for _, item := range older {
		if !item.DeferredLive && skipped[item.Envelope.Sig] <= nowMs {
			skipped[item.Envelope.Sig] = item.Envelope.ExpiresMs
			changed = true
		}
	}
	if !changed {
		return nil
	}
	for sig, expiry := range skipped {
		if expiry <= nowMs {
			delete(skipped, sig)
		}
	}
	data, err := json.Marshal(skipped)
	if err != nil {
		return err
	}
	return s.st.SetMetaDurable(ctx, relaySkippedBacklogKey, data)
}
