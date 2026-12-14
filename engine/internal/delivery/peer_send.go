package delivery

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Sending through an out-of-process peer_sessions backend (sync-backend
// contract §4). The Engine picks the connected peers, hands each one a
// backend.send of its own and answers authorize_send / open_send_part from the
// committed view. Per peer there is one send in flight and at most one waiting.
// Explicit sends take priority over automatic sends.

func containsOriginalImage(set SendSet) bool { return set.ContainsOriginalImage() }

func isRPCCode(err error, code string) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == code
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

func (b *PeerBackend) clipOf(v BackendView) rpc.Clip {
	c := rpc.Clip{SourceApplication: v.Set.Content.Source.Clone(), WireID: v.ID, Origin: b.s.ident.DeviceID(), AtMs: rpc.U64(max(v.TsMs, 0)), Hash: v.Set.Hash}
	if b.supportsSendSequence && v.SendSeq != 0 {
		c.SendSeq, c.SendIntent = rpc.U64(v.SendSeq), v.SendIntent()
		c.ReconnectCandidate = v.ReconnectCatchup.ID
	}
	for i, p := range v.Set.Parts {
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
	s     Session
	key   Target
	view  BackendView
	clip  rpc.Clip
	relay relayPlan
}

// Resolve each destination once. An active authenticated Session wins over
// a LAN introduction. Only peers without either are eligible for offline Relay.
func (b *PeerBackend) destinations(v BackendView) ([]plannedPeerSend, *fault.Error) {
	sessions := b.LiveTargets()
	live := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		live[s.Peer] = true
	}
	if b.lan != nil && b.lan.Bridge.CanSendClip() {
		for _, peer := range b.lan.Bridge.Candidates() {
			if live[peer] || !v.AllowsDevice(peer) || !b.lan.Bridge.Available(peer) {
				continue
			}
			binding, err := b.s.st.InstanceBinding(peer, string(b.id))
			if err != nil {
				continue
			}
			sessions = append(sessions, Session{Peer: peer, Binding: binding.ID, BindingRevision: binding.AuthRevision})
			live[peer] = true
		}
	}
	files := hasFiles(v.Set.Content)
	planned := make([]plannedPeerSend, 0, len(sessions))
	for _, s := range sessions {
		pv := v
		if !v.AllowsDevice(s.Peer) || !v.Manual && !pv.FilterBinding(b.id, b.BindingPolicy(s.Peer), files) {
			continue
		}
		planned = append(planned, plannedPeerSend{s: s, key: Target{Backend: b.id, Kind: TargetDevice, ID: s.Peer}, view: pv, clip: b.clipOf(pv)})
	}
	offline, err := b.planRelayFallbacks(v, live)
	for _, p := range offline {
		b.wakePeer(p.key.ID)
	}
	return append(planned, offline...), err
}

// Submit queues the view for every connected peer without waiting for the network.
func (b *PeerBackend) Submit(ctx context.Context, v BackendView, h DispatchReporter) (bool, *fault.Error) {
	e := b.s
	disp, ok := b.pb.(plugin.PeerDispatcher)
	if !ok {
		return false, fault.New(fault.Unsupported, "the backend cannot send")
	}
	e.rt.Lock()
	rerr := e.rt.NeedRunningLocked()
	paused := !e.pol.Settings.Sync.Enabled
	e.rt.Unlock()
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
	keys := make([]Target, 0, len(planned))
	ctxSubmission := v.WorkContext
	for _, pt := range planned {
		keys = append(keys, pt.key)
	}
	if rerr := h.Register(keys); rerr != nil {
		return false, rerr
	}
	e.rt.Lock()
	rc := e.rt.Transfers()
	e.rt.Unlock()
	sends := make([]scheduledPeerSend, 0, len(planned))
	for _, pt := range planned {
		d := &peerDelivery{b: b, h: h, dispatcher: disp, plannedPeerSend: pt, queued: time.Now(),
			log: observability.NewPeerSendLog(e.log, observability.DiagnosticBackendFor(string(b.id), b.id == BackendTailcat), observability.DiagnosticKind(pt.view.Set.Content), time.Time{})}
		d.job = Job[relaySharedBatch]{
			Peer: pt.key.ID, Submission: ctxSubmission, Manual: pt.view.Manual, Catchup: pt.view.ReconnectCatchup.ID != "", Sequence: pt.view.SendSeq,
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

type transferFact = Fact[ReceiptStage, TransportRoute]

// peerDelivery carries a single immutable view across all route attempts.
// A transport can report progress. Only run settles the accepted target.
type peerDelivery struct {
	plannedPeerSend
	b               *PeerBackend
	h               DispatchReporter
	dispatcher      plugin.PeerDispatcher
	job             Job[relaySharedBatch]
	queued, attempt time.Time
	log             *observability.PeerSendLog
	afterReceipt    func()
}

func (d *peerDelivery) queueEvent(result observability.DiagnosticResult, code fault.Code) {
	wait := time.Since(d.queued)
	d.b.s.obs.Diagnostic(context.Background(), observability.DiagnosticRecord{Stage: "send_queue", Result: result, Code: code, Backend: d.log.Backend(), ContentKind: d.log.Kind(), Duration: wait})
	d.log.Queue(context.Background(), result, wait)
}

func (d *peerDelivery) drop(err error) {
	if errors.Is(err, ErrSuperseded) {
		d.h.Report(d.key, Update{State: TargetSuperseded})
		d.queueEvent("superseded", "")
		return
	}
	d.h.Report(d.key, Update{State: TargetFailed, Cause: err})
	d.queueEvent("cancelled", fault.Cancelled)
}

func (d *peerDelivery) run(parent context.Context) {
	ctx, stop := lifecycle.DeriveContext(parent, d.view.WorkContext)
	defer stop()
	if ctx.Err() != nil {
		if d.job.Shared != nil {
			d.job.Shared.arrive(ctx, d.plannedPeerSend)
		}
		d.drop(context.Cause(ctx))
		return
	}
	e := d.b.s
	d.log.SetStarted(time.Now())
	d.queueEvent("started", "")
	d.h.Report(d.key, Update{State: TargetSending})
	d.h.Report(d.key, Update{Progress: &TransferProgress{TotalBytes: d.view.Set.Total, PartCount: len(d.view.Set.Parts)}})
	span, end := e.obs.StartSpan(e.obs.InheritTrace(ctx, d.view.TraceCtx), observability.TraceSpanSpec{Name: "unic.sync.send", Kind: observability.TraceSpanClient, Backend: d.log.Backend(), ContentKind: d.log.Kind()})
	d.clip.TraceParent = e.obs.TraceParent(span)
	fact, err := d.send(ctx)
	outcome, code := d.finish(ctx, fact, err)
	if d.afterReceipt != nil {
		d.afterReceipt()
	}
	end(observability.TraceSpanFinish{Result: outcome, Code: code, Backend: d.log.Backend(), ContentKind: d.log.Kind()})
}

func (d *peerDelivery) finish(ctx context.Context, fact transferFact, err error) (observability.DiagnosticResult, fault.Code) {
	state := TargetState(fact.Resolve(ctx, err))
	// A cancelled local probe and an interrupted stream share one outcome.
	// Do not reclassify a completed peer receipt after a policy change.
	if state == TargetFailed && errors.Is(context.Cause(ctx), lifecycle.ErrSyncDisabled) {
		err = lifecycle.ErrSyncDisabled
	}
	if fact.Route != "" {
		d.h.Report(d.key, Update{Route: fact.Route})
	}
	if fact.Receipt == ReceiptStageRemoteReceived {
		route := fact.Route
		if route == "" {
			route = RouteP2P
		}
		d.log.FirstProgress(ctx, string(route), "remote_receipt")
	}
	result, code := d.measure(ctx, state, err, false)
	switch state {
	case TargetDiscarded:
		if fact.Reason == rpc.CodeLimitExceeded {
			err = fault.New(fault.LimitExceeded, "receiver size limit exceeded")
		}
	case TargetSuperseded:
		err, fact.Receipt = nil, ""
	}
	d.h.Report(d.key, Update{State: state, Receipt: fact.Receipt, Cause: err})
	return result, code
}

func (d *peerDelivery) measure(ctx context.Context, state TargetState, err error, resuming bool) (observability.DiagnosticResult, fault.Code) {
	e := d.b.s
	var result observability.DiagnosticResult
	var code fault.Code
	switch {
	case state == TargetSent:
		result = "succeeded"
	case state == TargetDiscarded:
		result = "discarded"
	case state == TargetSuperseded:
		result = "superseded"
	case ctx.Err() != nil:
		result, code = "cancelled", fault.Cancelled
	default:
		e.rt.Lock()
		result, code = observability.DiagnosticOutcome(e.EnvironmentLocked().Failure(err))
		e.rt.Unlock()
	}
	if !d.attempt.IsZero() {
		e.obs.Diagnostic(ctx, observability.DiagnosticRecord{Stage: "send", Result: result, Backend: d.log.Backend(), ContentKind: d.log.Kind(), Code: code, Duration: time.Since(d.attempt)})
		if result == "failed" && !resuming {
			e.obs.LogPipelineFailure(ctx, "send", result, d.log.Backend(), d.log.Kind(), code)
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
			d.h.Report(d.key, Update{Route: RouteRelay})
			d.log.Route(ctx, string(RouteRelay), "no_session")
			if result.err == nil {
				d.h.Report(d.key, Update{Progress: &TransferProgress{BytesSent: d.view.Set.Total, TotalBytes: d.view.Set.Total, PartCount: len(d.view.Set.Parts)}})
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
			return transferFact{}, fault.New(fault.Unavailable, "peer Session did not reconnect")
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
	b, set := d.b, d.view.Set
	if b.id == BackendTailcat && set.HasLargeFile() && !b.peerSupportsLargeFiles(d.key.ID) {
		return fault.New(fault.LimitExceeded, "the receiving device needs an update for files over 2 GiB")
	}
	if containsOriginalImage(set) {
		caps, ok := b.pb.(interface{ SupportsOriginalImages(string) bool })
		if !ok || !caps.SupportsOriginalImages(d.key.ID) {
			return UnsupportedOriginalImage()
		}
	}
	if set.ContainsV2OriginalImage() {
		caps, ok := b.pb.(interface{ SupportsOriginalImagesV2(string) bool })
		if !ok || !caps.SupportsOriginalImagesV2(d.key.ID) {
			return UnsupportedOriginalImage()
		}
	}
	return nil
}

func (d *peerDelivery) sendRelay(ctx context.Context, plan relayPlan, reason string) (transferFact, error) {
	d.h.Report(d.key, Update{Route: RouteRelay})
	d.log.Route(ctx, string(RouteRelay), reason)
	d.attempt = time.Now()
	return d.b.sendViaRelay(ctx, plan, d.h, d.queued)
}

func (d *peerDelivery) preferLocal(ctx context.Context) (transferFact, bool, error) {
	b, s, k := d.b, d.s, d.key
	binding, err := b.s.st.InstanceBinding(k.ID, string(b.id))
	if err != nil || binding.ID != s.Binding || binding.AuthRevision != s.BindingRevision || binding.State != store.BindingAuthorized {
		return transferFact{}, true, fault.New(fault.PermissionDenied, "peer binding no longer allows this transfer")
	}
	if !binding.SyncEnabled {
		return transferFact{}, true, fault.New(fault.SyncDisabled, "local sync policy did not allow this transfer")
	}
	if b.lan != nil && b.lan.Bridge.CanSendClip() {
		if c := b.lan.Bridge.Dial(ctx, k.ID); c != nil {
			d.h.Report(k, Update{Route: RouteLANDirect})
			d.log.Route(ctx, string(RouteLANDirect), "local")
			d.attempt = time.Now()
			fact, err := b.lan.sendClip(ctx, c, d.view, k, d.clip, d.h)
			return fact, true, err
		}
	}
	if ctx.Err() != nil {
		return transferFact{}, true, context.Cause(ctx)
	}
	d.s = b.currentSendSession(s)
	if d.s.Connection != "" && (b.lan == nil || b.SendSessionPath(k.ID, d.s.Connection) == rpc.LinkPathDirect) {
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
	return transferFact{}, true, LANReason("lan_unreachable")
}

func (d *peerDelivery) stream(ctx context.Context, current Session) (transferFact, error) {
	b, v := d.b, d.view
	d.log.Route(ctx, string(RouteP2P), "stream")
	for attempt := 0; ; attempt++ {
		d.attempt = time.Now()
		ev, err := d.sendOver(ctx, current)
		if err == nil {
			return transferFact{Receipt: ReceiptStage(PeerReceipt(ev.result, false)), Reason: ev.result.Reason}, nil
		}
		if containsOriginalImage(v.Set) && isRPCCode(err, string(fault.Unsupported)) {
			err = UnsupportedOriginalImage()
		}
		next, ok := b.Survivor(current)
		switch NextAction(ctx, err, attempt, ev.authorized, ev.uncertain, ok, v.Manual) {
		case ActionResumeSurvivor:
			// resume on next survivor Session
		case ActionFallbackRelayOrReconnect:
			if plan, found := b.relayPlanForPeer(v, current.Peer); found {
				d.measure(ctx, TargetFailed, err, false)
				b.wakePeer(current.Peer)
				return d.sendRelay(ctx, plan, "session_lost")
			}
			var resumed bool
			next, resumed = b.awaitSurvivor(ctx, current)
			if !resumed {
				return transferFact{}, err
			}
		case ActionFallbackRelay:
			if plan, found := b.relayPlanForPeer(v, current.Peer); found {
				d.measure(ctx, TargetFailed, err, false)
				b.wakePeer(current.Peer)
				return d.sendRelay(ctx, plan, "session_lost")
			}
			return transferFact{}, err
		case ActionAwaitReconnect:
			var resumed bool
			next, resumed = b.awaitSurvivor(ctx, current)
			if !resumed {
				return transferFact{}, err
			}
		default:
			return transferFact{}, err
		}
		d.measure(ctx, TargetFailed, err, ev.authorized)
		current = next
		b.reportPeerRoute(d.h, d.key, current)
	}
}

func (b *PeerBackend) reportPeerRoute(h DispatchReporter, k Target, s Session) string {
	var path string
	if b.lan != nil {
		path = b.SendSessionPath(s.Peer, s.Connection)
	}
	h.Report(k, Update{Route: RouteP2P, Path: path})
	return path
}

func (b *PeerBackend) currentSendSession(selected Session) Session {
	for _, s := range b.LiveTargets() {
		if s.Peer == selected.Peer && s.Binding == selected.Binding && s.BindingRevision == selected.BindingRevision {
			return s
		}
	}
	return selected
}

func (b *PeerBackend) peerSupportsLargeFiles(peerID string) bool {
	caps, ok := b.pb.(interface{ SupportsLargeFiles(string) bool })
	return ok && caps.SupportsLargeFiles(peerID)
}

func (b *PeerBackend) relayPlanForPeer(v BackendView, peerID string) (relayPlan, bool) {
	v.Devices = []ids.Device{ids.Device(peerID)}
	v.Filtered = nil
	plans, _ := b.planRelayFallbacks(v, nil)
	if len(plans) != 1 || plans[0].view.Set.Hash != v.Set.Hash {
		return relayPlan{}, false
	}
	return plans[0].relay, true
}

func (b *PeerBackend) preflightSendSession(ctx context.Context, s Session) (Session, string, error) {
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

type sendAttempt struct {
	result     rpc.SendResult
	authorized bool
	uncertain  bool
}

// The regular stream and the peer half of a hedge share one grant and source lifetime.
func (d *peerDelivery) sendOver(ctx context.Context, s Session) (sendAttempt, error) {
	v := d.view
	msg := peerSendMessage(v, s.Peer, s.Connection, s.Token, d.clip, d.b.id)
	if err := msg.Validate(); err != nil {
		return sendAttempt{}, err
	}
	src := &peerSendSource{b: d.b, v: v, conn: s.Connection, token: s.Token, h: d.h, key: d.key, totalBytes: v.Set.Total, partCount: len(v.Set.Parts)}
	defer src.close()
	result, err := d.dispatcher.Send(ctx, msg, src)
	authorized, uncertain := src.evidence()
	return sendAttempt{result: result, authorized: authorized, uncertain: uncertain}, err
}

func peerSendMessage(v BackendView, peer, conn, token string, payload rpc.Clip, backend ids.Plugin) rpc.Send {
	mode := "automatic"
	if v.Manual {
		mode = "explicit"
	}
	return rpc.Send{DispatchID: ids.Hex(16), OperationID: v.ID, PeerID: peer, ConnectionID: conn, SessionToken: token,
		ContentHandle: ids.Hex(32), Clip: payload, BackendID: string(backend), Mode: mode}
}

func (b *PeerBackend) awaitSurvivor(ctx context.Context, old Session) (Session, bool) {
	if _, canReconnect := b.pb.(plugin.PeerRelayBridge); !canReconnect {
		return Session{}, false
	}
	wake, unwatch := b.s.Relay.WatchPeerUp(old.Peer)
	defer unwatch()
	b.wakePeer(old.Peer)
	const reconnectGrace = 5 * time.Second
	timer := time.NewTimer(reconnectGrace)
	defer timer.Stop()
	for {
		binding, err := b.s.st.InstanceBinding(old.Peer, string(b.id))
		if err != nil || binding.ID != old.Binding || binding.AuthRevision != old.BindingRevision ||
			binding.State != store.BindingAuthorized || !binding.SyncEnabled {
			return Session{}, false
		}
		if next, ok := b.Survivor(old); ok {
			return next, true
		}
		select {
		case <-ctx.Done():
			return Session{}, false
		case <-timer.C:
			return b.Survivor(old)
		case <-wake:
		}
	}
}

// peerSendSource answers the backend's authorize/open/progress requests for one send.
type peerSendSource struct {
	b          *PeerBackend
	local      *lan.Conn
	v          BackendView
	conn       string
	token      string
	h          DispatchReporter
	key        Target
	totalBytes int64
	partCount  int

	mu        sync.Mutex
	grant     string
	handles   []io.ReadCloser // opened at authorization, one per part
	lastBytes uint64
	awaiting  bool
}

// authorized reports whether the backend was granted permission to send.
func (s *peerSendSource) authorized() bool {
	auth, _ := s.evidence()
	return auth
}

// evidence reports whether the backend was granted permission to send and
// whether the local write reached awaiting_receipt before the attempt ended.
func (s *peerSendSource) evidence() (authorized, uncertain bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant != "", s.awaiting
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
	b, e := s.b, s.b.s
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
	e.rt.Lock()
	rerr := e.rt.NeedRunningLocked()
	syncSettings, lim := e.pol.Settings.Sync, e.pol.Settings.Limits
	e.rt.Unlock()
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
	hs := make([]io.ReadCloser, len(s.v.Set.Parts))
	for i, p := range s.v.Set.Parts {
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
	var stage ReceiptStage
	if p.Stage == rpc.SendStageAwaitingReceipt {
		stage = ReceiptStageLocalWritten
	}
	partIdx := 0
	if p.PartIndex != nil {
		partIdx = *p.PartIndex
	}
	s.h.Report(s.key, Update{Receipt: stage, Progress: &TransferProgress{
		BytesSent:  int64(p.BytesSent),
		TotalBytes: s.totalBytes,
		PartIndex:  partIdx,
		PartCount:  s.partCount,
	}})
	return nil
}

// Validate every planned part again before granting a read, including when
// switching transport in the middle of a send. Never silently trim a plan.
func (b *PeerBackend) validateSend(peer string, v BackendView, lim syncpolicy.TransferLimits, fileLimit int64, denied string) error {
	effective := syncpolicy.Rules(b.s.policyOf(b.id))
	if !v.Manual {
		effective = effective.Restrict(syncpolicy.Send, b.BindingPolicy(peer))
	}
	if err := syncpolicy.ValidatePlanned(syncpolicy.Send, effective, PolicyParts(v.Set.Parts), v.Set.Total, PolicyLimits(lim, fileLimit), true, denied); err != nil {
		return err
	}
	return nil
}
