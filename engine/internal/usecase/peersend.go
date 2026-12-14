package usecase

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Sending through an out-of-process peer_sessions backend (sync-backend
// contract §4). The Engine picks the connected peers, hands each one a
// backend.send of its own and answers authorize_send / open_send_part from the
// committed view. Per peer there is one send in flight and at most one waiting.
// Explicit sends take priority over automatic sends.

// OriginalImageUpgradeMessage identifies the upgrade hint on an unsupported
// original-image target for clients that localize the Engine error.
const OriginalImageUpgradeMessage = "the receiving device needs a newer version to receive original images"

func containsOriginalImage(set sendSet) bool {
	return slices.ContainsFunc(set.parts, func(p *content.Part) bool {
		return p.Desc.Kind == content.PartRepresentation && clip.IsOriginalImage(p.Desc.MIME)
	})
}

func containsV2OriginalImage(set sendSet) bool {
	return slices.ContainsFunc(set.parts, func(p *content.Part) bool {
		return p.Desc.Kind == content.PartRepresentation && clip.IsV2OriginalImage(p.Desc.MIME)
	})
}

func unsupportedOriginalImage() *fault.Error {
	return fault.New(fault.Unsupported, OriginalImageUpgradeMessage)
}

func rpcFromErr(err error) error {
	if err == nil {
		return nil
	}
	if re, ok := errors.AsType[*rpc.Error](err); ok {
		return re
	}
	return rpc.NewError(string(fault.As(err).Code))
}

func (b *peerProcBackend) clipOf(v backendView) rpc.Clip {
	c := rpc.Clip{SourceApplication: v.set.c.Source.Clone(), WireID: v.id, Origin: b.e.ident.DeviceID(), AtMs: rpc.U64(max(v.tsMs, 0)), Hash: v.set.hash}
	if b.supportsSendSequence && v.sendSeq != 0 {
		c.SendSeq, c.SendIntent = rpc.U64(v.sendSeq), v.sendIntent()
		c.ReconnectCandidate = v.reconnectCatchup.id
	}
	for i, p := range v.set.parts {
		cp := rpc.ClipPart{Index: i, Size: rpc.U64(p.Desc.Size)}
		if p.Desc.Kind == content.PartFile {
			cp.Kind, cp.Name = "file", p.Desc.Name
		} else {
			cp.Kind, cp.MIME = "representation", p.Desc.MIME
		}
		c.Parts = append(c.Parts, cp)
	}
	return c
}

type plannedPeerSend struct {
	s     session
	key   delivery.Target
	view  backendView
	clip  rpc.Clip
	relay relayPlan
}

// Resolve each destination once. An active authenticated session wins over
// a LAN introduction. Only peers without either are eligible for offline Relay.
func (b *peerProcBackend) destinations(v backendView) ([]plannedPeerSend, *fault.Error) {
	sessions := b.LiveTargets()
	live := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		live[s.Peer] = true
	}
	if b.lan != nil && b.lan.bridge.CanSendClip() {
		for _, peer := range b.lan.bridge.Candidates() {
			if live[peer] || !v.allowsDevice(peer) || !b.lan.bridge.Available(peer) {
				continue
			}
			binding, err := b.e.st.InstanceBinding(peer, string(b.id))
			if err != nil {
				continue
			}
			sessions = append(sessions, session{Peer: peer, Binding: binding.ID, BindingRevision: binding.AuthRevision})
			live[peer] = true
		}
	}
	files := hasFiles(v.set.c)
	planned := make([]plannedPeerSend, 0, len(sessions))
	for _, s := range sessions {
		pv := v
		if !v.allowsDevice(s.Peer) || !v.manual && !pv.filterBinding(b.id, b.BindingPolicy(s.Peer), files) {
			continue
		}
		planned = append(planned, plannedPeerSend{s: s, key: delivery.Target{Backend: b.id, Kind: delivery.TargetDevice, ID: s.Peer}, view: pv, clip: b.clipOf(pv)})
	}
	offline, err := b.planRelayFallbacks(v, live)
	for _, p := range offline {
		b.wakePeer(p.key.ID)
	}
	return append(planned, offline...), err
}

// Submit queues the view for every connected peer without waiting for the network.
func (b *peerProcBackend) Submit(ctx context.Context, v backendView, h *dispatchHost) (bool, *fault.Error) {
	e := b.e
	disp, ok := b.pb.(plugin.PeerDispatcher)
	if !ok {
		return false, fault.New(fault.Unsupported, "the backend cannot send")
	}
	e.lifetime.Lock()
	rerr := e.needRunningLocked()
	paused := !e.settings.Sync.Enabled
	e.lifetime.Unlock()
	switch {
	case ctx.Err() != nil:
		return false, fault.Context(ctx.Err())
	case rerr != nil:
		return false, rerr
	case paused:
		return false, fault.New(fault.SyncDisabled, "sync is paused")
	}
	planned, relayErr := b.destinations(v)
	if len(planned) == 0 {
		return false, relayErr
	}
	keys := make([]delivery.Target, 0, len(planned))
	ctxSubmission := v.workContext
	for _, pt := range planned {
		keys = append(keys, pt.key)
	}
	if rerr := h.Register(keys); rerr != nil {
		return false, rerr
	}
	e.lifetime.Lock()
	rc := e.lifetime.Transfers()
	e.lifetime.Unlock()
	sends := make([]scheduledPeerSend, 0, len(planned))
	for _, pt := range planned {
		d := &peerDelivery{b: b, h: h, dispatcher: disp, plannedPeerSend: pt, queued: time.Now(),
			log: observability.NewPeerSendLog(e.log, diagnosticBackend(b.id), diagnosticKind(pt.view.set.c), time.Time{})}
		d.job = delivery.Job[relaySharedBatch]{
			Peer: pt.key.ID, Submission: ctxSubmission, Manual: pt.view.manual, Catchup: pt.view.reconnectCatchup.id != "", Sequence: pt.view.sendSeq,
			Run: d.run, Drop: d.drop,
		}
		sends = append(sends, scheduledPeerSend{target: pt, job: &d.job})
	}
	b.enqueueSharedRelay(rc, h, sends)
	for _, send := range sends {
		if send.job.Shared == nil && !b.scheduler.Enqueue(rc, send.job) {
			send.job.Drop(fault.EngineClosed)
		}
	}
	return true, nil
}

type transferFact = delivery.Fact[delivery.ReceiptStage, delivery.TransportRoute]

// peerDelivery carries a single immutable view across all route attempts.
// A transport can report progress. Only run settles the accepted target.
type peerDelivery struct {
	plannedPeerSend
	b               *peerProcBackend
	h               *dispatchHost
	dispatcher      plugin.PeerDispatcher
	job             delivery.Job[relaySharedBatch]
	queued, attempt time.Time
	log             *observability.PeerSendLog
	afterReceipt    func()
}

func (d *peerDelivery) queueEvent(result DiagnosticResult, code fault.Code) {
	wait := time.Since(d.queued)
	d.b.e.diagnostic(context.Background(), DiagnosticRecord{Stage: "send_queue", Result: result, Code: code, Backend: d.log.Backend(), ContentKind: d.log.Kind(), Duration: wait})
	d.log.Queue(context.Background(), result, wait)
}

func (d *peerDelivery) drop(err error) {
	if errors.Is(err, delivery.ErrSuperseded) {
		d.h.Report(d.key, delivery.Update{State: delivery.TargetSuperseded})
		d.queueEvent("superseded", "")
		return
	}
	d.h.Report(d.key, delivery.Update{State: delivery.TargetFailed, Cause: err})
	d.queueEvent("cancelled", fault.Cancelled)
}

func (d *peerDelivery) run(parent context.Context) {
	ctx, stop := submissionContext(parent, d.view.workContext)
	defer stop()
	if ctx.Err() != nil {
		if d.job.Shared != nil {
			d.job.Shared.arrive(ctx, d.plannedPeerSend)
		}
		d.drop(context.Cause(ctx))
		return
	}
	e := d.b.e
	d.log.SetStarted(time.Now())
	d.queueEvent("started", "")
	d.h.Report(d.key, delivery.Update{State: delivery.TargetSending})
	d.h.Report(d.key, delivery.Update{Progress: &delivery.TransferProgress{TotalBytes: d.view.set.total, PartCount: len(d.view.set.parts)}})
	span, end := e.startSpan(e.inheritTrace(ctx, d.view.traceCtx), TraceSpanSpec{Name: "unic.sync.send", Kind: TraceSpanClient, Backend: d.log.Backend(), ContentKind: d.log.Kind()})
	d.clip.TraceParent = e.traceParent(span)
	fact, err := d.send(ctx)
	outcome, code := d.finish(ctx, fact, err)
	if d.afterReceipt != nil {
		d.afterReceipt()
	}
	end(TraceSpanFinish{Result: outcome, Code: code, Backend: d.log.Backend(), ContentKind: d.log.Kind()})
}

func (d *peerDelivery) finish(ctx context.Context, fact transferFact, err error) (DiagnosticResult, fault.Code) {
	state := delivery.TargetState(fact.Resolve(ctx, err))
	// A cancelled local probe and an interrupted stream share one outcome.
	// Do not reclassify a completed peer receipt after a policy change.
	if state == delivery.TargetFailed && errors.Is(context.Cause(ctx), lifecycle.ErrSyncDisabled) {
		err = lifecycle.ErrSyncDisabled
	}
	if fact.Route != "" {
		d.h.Report(d.key, delivery.Update{Route: fact.Route})
	}
	if fact.Receipt == delivery.ReceiptStageRemoteReceived {
		route := fact.Route
		if route == "" {
			route = delivery.RouteP2P
		}
		d.log.FirstProgress(ctx, string(route), "remote_receipt")
	}
	result, code := d.measure(ctx, state, err, false)
	switch state {
	case delivery.TargetDiscarded:
		if fact.Reason == rpc.CodeLimitExceeded {
			err = fault.New(fault.LimitExceeded, "receiver size limit exceeded")
		}
	case delivery.TargetSuperseded:
		err, fact.Receipt = nil, ""
	}
	d.h.Report(d.key, delivery.Update{State: state, Receipt: fact.Receipt, Cause: err})
	return result, code
}

func (d *peerDelivery) measure(ctx context.Context, state delivery.TargetState, err error, resuming bool) (DiagnosticResult, fault.Code) {
	e := d.b.e
	var result DiagnosticResult
	var code fault.Code
	switch {
	case state == delivery.TargetSent:
		result = "succeeded"
	case state == delivery.TargetDiscarded:
		result = "discarded"
	case state == delivery.TargetSuperseded:
		result = "superseded"
	case ctx.Err() != nil:
		result, code = "cancelled", fault.Cancelled
	default:
		e.lifetime.Lock()
		result, code = diagnosticOutcome(e.sendEnvironmentLocked().Failure(err))
		e.lifetime.Unlock()
	}
	if !d.attempt.IsZero() {
		e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: result, Backend: d.log.Backend(), ContentKind: d.log.Kind(), Code: code, Duration: time.Since(d.attempt)})
		if result == "failed" && !resuming {
			e.logPipelineFailure(ctx, "send", result, d.log.Backend(), d.log.Kind(), code)
		}
	}
	return result, code
}

func (d *peerDelivery) send(ctx context.Context) (transferFact, error) {
	b := d.b
	if shared := d.job.Shared; shared != nil {
		result := shared.arrive(ctx, d.plannedPeerSend)
		if result.handled {
			d.attempt = d.log.Started()
			d.h.Report(d.key, delivery.Update{Route: delivery.RouteRelay})
			d.log.Route(ctx, string(delivery.RouteRelay), "no_session")
			if result.err == nil {
				d.h.Report(d.key, delivery.Update{Progress: &delivery.TransferProgress{BytesSent: d.view.set.total, TotalBytes: d.view.set.total, PartCount: len(d.view.set.parts)}})
			}
			return result.send, result.err
		}
		if ctx.Err() != nil {
			return transferFact{}, context.Cause(ctx)
		}
	}
	if err := b.authorizeCatchupSend(ctx, d.key.ID, d.view); err != nil {
		return transferFact{}, err
	}
	if b.lan != nil || d.s.Connection == "" {
		if fact, handled, err := d.preferLocal(ctx); handled {
			return fact, err
		}
	}
	current, reason, err := b.preflightSendSession(ctx, d.s)
	if err != nil {
		return transferFact{}, err
	}
	if reason != "" {
		b.wakePeer(d.key.ID)
		if plan, ok := b.relayPlanForPeer(d.view, d.key.ID); ok {
			return d.sendRelay(ctx, plan, reason)
		}
		next, ok := b.awaitSurvivor(ctx, d.s)
		if !ok {
			return transferFact{}, fault.New(fault.Unavailable, "peer session did not reconnect")
		}
		current = next
	}
	if err := d.checkPeerFormats(); err != nil {
		return transferFact{}, err
	}
	path := b.reportPeerRoute(d.h, d.key, current)
	if b.lan == nil || path == rpc.LinkPathDirect {
		d.attempt = time.Now()
		if fact, handled, err := d.hedge(ctx, current); handled {
			return fact, err
		}
		d.attempt = time.Now()
		if fact, handled, err := d.sendP2PFirst(ctx, current); handled {
			return fact, err
		}
	}
	return d.stream(ctx, current)
}

func (d *peerDelivery) checkPeerFormats() *fault.Error {
	b, set := d.b, d.view.set
	if b.id == BackendTailcat && set.hasLargeFile() && !b.peerSupportsLargeFiles(d.key.ID) {
		return fault.New(fault.LimitExceeded, "the receiving device needs an update for files over 2 GiB")
	}
	if containsOriginalImage(set) {
		caps, ok := b.pb.(interface{ SupportsOriginalImages(string) bool })
		if !ok || !caps.SupportsOriginalImages(d.key.ID) {
			return unsupportedOriginalImage()
		}
	}
	if containsV2OriginalImage(set) {
		caps, ok := b.pb.(interface{ SupportsOriginalImagesV2(string) bool })
		if !ok || !caps.SupportsOriginalImagesV2(d.key.ID) {
			return unsupportedOriginalImage()
		}
	}
	return nil
}

func (d *peerDelivery) sendRelay(ctx context.Context, plan relayPlan, reason string) (transferFact, error) {
	d.h.Report(d.key, delivery.Update{Route: delivery.RouteRelay})
	d.log.Route(ctx, string(delivery.RouteRelay), reason)
	d.attempt = time.Now()
	return d.b.sendViaRelay(ctx, plan, d.h, d.queued)
}

func (d *peerDelivery) preferLocal(ctx context.Context) (transferFact, bool, error) {
	b, s, k := d.b, d.s, d.key
	binding, err := b.e.st.InstanceBinding(k.ID, string(b.id))
	if err != nil || binding.ID != s.Binding || binding.AuthRevision != s.BindingRevision || binding.State != store.BindingAuthorized {
		return transferFact{}, true, fault.New(fault.PermissionDenied, "peer binding no longer allows this transfer")
	}
	if !binding.SyncEnabled {
		return transferFact{}, true, fault.New(fault.SyncDisabled, "local sync policy did not allow this transfer")
	}
	if b.lan != nil && b.lan.bridge.CanSendClip() {
		if c := b.lan.bridge.Dial(ctx, k.ID); c != nil {
			d.h.Report(k, delivery.Update{Route: delivery.RouteLANDirect})
			d.log.Route(ctx, string(delivery.RouteLANDirect), "local")
			d.attempt = time.Now()
			fact, err := b.lan.sendClip(ctx, c, d.view, k, d.clip, d.h)
			return fact, true, err
		}
	}
	if ctx.Err() != nil {
		return transferFact{}, true, context.Cause(ctx)
	}
	d.s = b.currentSendSession(s)
	if d.s.Connection != "" && (b.lan == nil || b.sendSessionPath(k.ID, d.s.Connection) == rpc.LinkPathDirect) {
		return transferFact{}, false, nil
	}
	plan, ok := b.relayPlanForPeer(d.view, k.ID)
	if ok && (d.s.Connection == "" || plan.rejection == nil) {
		reason := "no_session"
		if d.s.Connection != "" {
			reason = "no_direct_session"
		}
		fact, err := d.sendRelay(ctx, plan, reason)
		if err == nil || d.s.Connection == "" || !fact.CanUseCompatibility || ctx.Err() != nil {
			return fact, true, err
		}
		d.attempt = time.Time{}
	}
	if d.s.Connection != "" {
		return transferFact{}, false, nil
	}
	return transferFact{}, true, lanReason("lan_unreachable")
}

func (d *peerDelivery) stream(ctx context.Context, current session) (transferFact, error) {
	b, v := d.b, d.view
	d.log.Route(ctx, string(delivery.RouteP2P), "stream")
	for attempt := 0; ; attempt++ {
		d.attempt = time.Now()
		res, authorized, err := d.sendOver(ctx, current)
		if err == nil {
			return transferFact{Receipt: delivery.ReceiptStage(delivery.PeerReceipt(res, false)), Reason: res.Reason}, nil
		}
		if containsOriginalImage(v.set) && isRPCCode(err, string(fault.Unsupported)) {
			err = unsupportedOriginalImage()
		}
		next, ok := b.Survivor(current)
		switch delivery.NextAction(ctx, err, attempt, authorized, false, ok, v.manual) {
		case delivery.ActionResumeSurvivor:
			// resume on next survivor session
		case delivery.ActionFallbackRelayOrReconnect:
			if plan, found := b.relayPlanForPeer(v, current.Peer); found {
				d.measure(ctx, delivery.TargetFailed, err, false)
				b.wakePeer(current.Peer)
				return d.sendRelay(ctx, plan, "session_lost")
			}
			var resumed bool
			next, resumed = b.awaitSurvivor(ctx, current)
			if !resumed {
				return transferFact{}, err
			}
		case delivery.ActionFallbackRelay:
			if plan, found := b.relayPlanForPeer(v, current.Peer); found {
				d.measure(ctx, delivery.TargetFailed, err, false)
				b.wakePeer(current.Peer)
				return d.sendRelay(ctx, plan, "session_lost")
			}
			return transferFact{}, err
		case delivery.ActionAwaitReconnect:
			var resumed bool
			next, resumed = b.awaitSurvivor(ctx, current)
			if !resumed {
				return transferFact{}, err
			}
		default:
			return transferFact{}, err
		}
		d.measure(ctx, delivery.TargetFailed, err, authorized)
		current = next
		b.reportPeerRoute(d.h, d.key, current)
	}
}

func (b *peerProcBackend) reportPeerRoute(h *dispatchHost, k delivery.Target, s session) string {
	var path string
	if b.lan != nil {
		path = b.sendSessionPath(s.Peer, s.Connection)
	}
	h.Report(k, delivery.Update{Route: delivery.RouteP2P, Path: path})
	return path
}

func (b *peerProcBackend) currentSendSession(selected session) session {
	for _, s := range b.LiveTargets() {
		if s.Peer == selected.Peer && s.Binding == selected.Binding && s.BindingRevision == selected.BindingRevision {
			return s
		}
	}
	return selected
}

func (b *peerProcBackend) peerSupportsLargeFiles(peerID string) bool {
	caps, ok := b.pb.(interface{ SupportsLargeFiles(string) bool })
	return ok && caps.SupportsLargeFiles(peerID)
}

func (b *peerProcBackend) relayPlanForPeer(v backendView, peerID string) (relayPlan, bool) {
	v.devices = []ids.Device{ids.Device(peerID)}
	v.filtered = nil
	plans, _ := b.planRelayFallbacks(v, nil)
	if len(plans) != 1 || plans[0].view.set.hash != v.set.hash {
		return relayPlan{}, false
	}
	return plans[0].relay, true
}

func (b *peerProcBackend) preflightSendSession(ctx context.Context, s session) (session, string, error) {
	if b.checkSendSession == nil {
		return s, "", nil
	}
	err := b.checkSendSession(ctx, s.Peer, s.Connection)
	switch {
	case ctx.Err() != nil:
		return s, "", context.Cause(ctx)
	case err == nil:
		return s, "", nil
	case !b.peerDeliveryAuthorized(s):
		return s, "", fault.New(fault.PermissionDenied, "peer binding no longer allows this transfer")
	case errors.Is(err, context.DeadlineExceeded):
		return s, "idle_probe_timeout", nil
	}
	if next, ok := b.Survivor(s); ok {
		return next, "", nil
	}
	return s, "session_lost", nil
}

// The regular stream and the peer half of a hedge share one grant and source lifetime.
func (d *peerDelivery) sendOver(ctx context.Context, s session) (rpc.SendResult, bool, error) {
	v := d.view
	msg := peerSendMessage(v, s.Peer, s.Connection, s.Token, d.clip, d.b.id)
	if err := msg.Validate(); err != nil {
		return rpc.SendResult{}, false, err
	}
	src := &peerSendSource{b: d.b, v: v, conn: s.Connection, token: s.Token, h: d.h, key: d.key, totalBytes: v.set.total, partCount: len(v.set.parts)}
	defer src.close()
	result, err := d.dispatcher.Send(ctx, msg, src)
	return result, src.authorized(), err
}

func peerSendMessage(v backendView, peer, conn, token string, payload rpc.Clip, backend ids.Plugin) rpc.Send {
	mode := "automatic"
	if v.manual {
		mode = "explicit"
	}
	return rpc.Send{DispatchID: ids.Hex(16), OperationID: v.id, PeerID: peer, ConnectionID: conn, SessionToken: token,
		ContentHandle: ids.Hex(32), Clip: payload, BackendID: string(backend), Mode: mode}
}

func (b *peerProcBackend) awaitSurvivor(ctx context.Context, old session) (session, bool) {
	if _, canReconnect := b.pb.(plugin.PeerRelayBridge); !canReconnect {
		return session{}, false
	}
	wake, unwatch := b.e.relay.watchPeerUp(old.Peer)
	defer unwatch()
	b.wakePeer(old.Peer)
	const reconnectGrace = 5 * time.Second
	timer := time.NewTimer(reconnectGrace)
	defer timer.Stop()
	for {
		binding, err := b.e.st.InstanceBinding(old.Peer, string(b.id))
		if err != nil || binding.ID != old.Binding || binding.AuthRevision != old.BindingRevision ||
			binding.State != store.BindingAuthorized || !binding.SyncEnabled {
			return session{}, false
		}
		if next, ok := b.Survivor(old); ok {
			return next, true
		}
		select {
		case <-ctx.Done():
			return session{}, false
		case <-timer.C:
			return b.Survivor(old)
		case <-wake:
		}
	}
}

// peerSendSource answers the backend's authorize/open/progress requests for one send.
type peerSendSource struct {
	b          *peerProcBackend
	local      *lan.Conn
	v          backendView
	conn       string
	token      string
	h          *dispatchHost
	key        delivery.Target
	totalBytes int64
	partCount  int

	mu        sync.Mutex
	grant     string
	handles   []io.ReadCloser // opened at authorization, one per part
	lastBytes uint64
	awaiting  bool
}

// authorized reports whether the backend was ever granted the right to send.
func (s *peerSendSource) authorized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant != ""
}

func (s *peerSendSource) close() {
	s.mu.Lock()
	hs := s.handles
	s.handles = nil
	s.mu.Unlock()
	for _, h := range hs {
		if h != nil {
			_ = h.Close()
		}
	}
}

// Authorize is the last check before the first wire byte: the connection must
// still be the one the send was addressed to and the peer still approved, and
// the global switches, policy and limits must still allow every part.
func (s *peerSendSource) Authorize(ctx context.Context, a rpc.Authorize) (rpc.SendGrant, error) {
	b, e := s.b, s.b.e
	if subtle.ConstantTimeCompare([]byte(a.ConnectionID), []byte(s.conn)) != 1 || subtle.ConstantTimeCompare([]byte(a.SessionToken), []byte(s.token)) != 1 {
		return rpc.SendGrant{}, rpc.NewError(rpc.CodePermission)
	}
	cur, stateRev := b.Snapshot(s.conn)
	peer, rev, live := cur.Peer, cur.Trust, cur.Active()
	if s.local != nil {
		peer, rev, live = s.local.Peer(), s.local.Binding().Revision, s.local.Authorized()
	}
	if tr, ok := b.TrustRevision(peer); !live || !ok || tr != rev {
		return rpc.SendGrant{}, rpc.NewError(rpc.CodePermission)
	}
	if !b.SyncEnabled(peer) {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	e.lifetime.Lock()
	rerr := e.needRunningLocked()
	syncSettings, lim := e.settings.Sync, e.settings.Limits
	e.lifetime.Unlock()
	if rerr != nil {
		return rpc.SendGrant{}, rpcFromErr(rerr)
	}
	if !syncSettings.Enabled || s.local != nil && !syncSettings.LanDirect.Enabled {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	if err := b.authorizeCatchupSend(ctx, peer, s.v); err != nil {
		return rpc.SendGrant{}, rpcFromErr(err)
	}
	if err := b.validateSend(peer, s.v, lim, syncSettings.CrossNetworkFileMaxBytes, "local sync policy did not allow this transfer"); err != nil {
		return rpc.SendGrant{}, rpcFromErr(err)
	}
	// Every referenced file is opened now, so a change cannot be found out
	// after the header went out.
	hs := make([]io.ReadCloser, len(s.v.set.parts))
	for i, p := range s.v.set.parts {
		if p.Data != nil {
			hs[i] = io.NopCloser(bytes.NewReader(p.Data))
			continue
		}
		octx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rc, oerr := content.OpenPart(octx, p)
		cancel()
		if oerr != nil {
			for _, h := range hs {
				if h != nil {
					_ = h.Close()
				}
			}
			return rpc.SendGrant{}, rpcFromErr(oerr)
		}
		hs[i] = rc
	}
	s.mu.Lock()
	if s.grant != "" {
		s.mu.Unlock()
		for _, h := range hs {
			_ = h.Close()
		}
		return rpc.SendGrant{}, rpc.NewError(rpc.CodeConflict)
	}
	s.grant, s.handles = ids.Hex(32), hs
	g := s.grant
	s.mu.Unlock()
	return rpc.SendGrant{GrantID: g, StateRevision: rpc.U64(stateRev)}, nil
}

// OpenPart hands out one part's reader, once.
func (s *peerSendSource) OpenPart(_ context.Context, grantID string, index int) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grant == "" || subtle.ConstantTimeCompare([]byte(grantID), []byte(s.grant)) != 1 || index < 0 || index >= len(s.handles) || s.handles[index] == nil {
		return nil, rpc.NewError(rpc.CodePermission)
	}
	h := s.handles[index]
	s.handles[index] = nil
	return h, nil
}

// ReportProgress validates and forwards monotonic send progress to the Engine operation.
func (s *peerSendSource) ReportProgress(_ context.Context, p rpc.SendProgress) error {
	if err := p.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	switch {
	case s.grant == "" || subtle.ConstantTimeCompare([]byte(p.GrantID), []byte(s.grant)) != 1:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodePermission)
	case uint64(p.TotalBytes) != uint64(s.totalBytes):
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeInvalidArgument)
	case p.PartIndex != nil && *p.PartIndex >= s.partCount:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeInvalidArgument)
	case uint64(p.BytesSent) < s.lastBytes:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeConflict)
	case s.awaiting && p.Stage == rpc.SendStageSending:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeConflict)
	}
	s.lastBytes = uint64(p.BytesSent)
	if p.Stage == rpc.SendStageAwaitingReceipt {
		s.awaiting = true
	}
	s.mu.Unlock()
	if s.h == nil {
		return nil
	}
	var stage delivery.ReceiptStage
	if p.Stage == rpc.SendStageAwaitingReceipt {
		stage = delivery.ReceiptStageLocalWritten
	}
	partIdx := 0
	if p.PartIndex != nil {
		partIdx = *p.PartIndex
	}
	s.h.Report(s.key, delivery.Update{Receipt: stage, Progress: &delivery.TransferProgress{
		BytesSent:  int64(p.BytesSent),
		TotalBytes: s.totalBytes,
		PartIndex:  partIdx,
		PartCount:  s.partCount,
	}})
	return nil
}

// filterBinding narrows the immutable submission for one automatic target.
// Reuse the exact parts and hash when the binding did not change the set.
func (v *backendView) filterBinding(id ids.Plugin, p store.BindingPolicy, files bool) bool {
	effective := v.backendPolicy.forBinding(syncpolicy.Send, p)
	if effective == v.backendPolicy {
		return true
	}
	if !files || effective.Files {
		v.set = buildBackendSendSet(v.set.c, effective, id == BackendTailcat)
		if len(v.set.parts) > 0 {
			return true
		}
	}
	if v.filtered != nil {
		*v.filtered = true
	}
	return false
}

// Validate every planned part again before granting a read, including when
// switching transport in the middle of a send. Never silently trim a plan.
func (b *peerProcBackend) validateSend(peer string, v backendView, lim Limits, fileLimit int64, denied string) error {
	effective := syncpolicy.Rules(b.e.policyOf(b.id))
	if !v.manual {
		effective = effective.Restrict(syncpolicy.Send, b.BindingPolicy(peer))
	}
	if err := syncpolicy.ValidatePlanned(syncpolicy.Send, effective, policyParts(v.set.parts), v.set.total, policyLimits(lim, fileLimit), true, denied); err != nil {
		return err
	}
	return nil
}
