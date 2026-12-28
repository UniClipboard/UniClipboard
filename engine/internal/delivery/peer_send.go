package delivery

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Sending through an out-of-process peer_sessions backend (sync-backend
// contract §4). The Engine picks the connected peers, hands each one a
// backend.send of its own and answers authorize_send / open_send_part from the
// committed view. Per peer there is one send in flight and at most one waiting.
// Explicit sends take priority over automatic sends.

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
		if p.Desc.Kind == api.PartFile {
			cp.Kind, cp.Name = "file", p.Desc.Name
		} else {
			cp.Kind, cp.MIME = "representation", p.Desc.MIME
		}
		c.Parts = append(c.Parts, cp)
	}
	return c
}

const directPreference = 100 * time.Millisecond

// Keep the initial evidence separate from the outcome. The decision belongs
// to this send and cannot be transferred to a replacement connection.
type directCheck struct {
	backend                  *PeerBackend
	connection, path, detail string
	direct                   bool
}

// peerTarget owns one peer destination from planning through queue scheduling,
// route attempts, and final target settlement.
type peerTarget struct {
	files           *lan.Catalog
	fileHistory     *api.HistoryID // resolved before Register releases the queued transfer
	fileRetry       bool           // only an explicit send from retained history can recover a previous offer
	nearby          lan.Binding
	alternatives    []peerChoice
	expiredDirect   *PeerBackend
	checked         directCheck
	b               *PeerBackend
	h               DispatchReporter
	dispatcher      plugin.PeerDispatcher
	s               devices.Session[operations.CatchupClipboard]
	key             Target
	view            BackendView
	clip            rpc.Clip
	relay           relayPlan
	job             Job[relaySharedBatch]
	queued, attempt time.Time
	log             *observability.PeerSendLog
	afterReceipt    func()
}

// Resolve ordinary plugin targets after the independent LAN selection.
func (b *PeerBackend) destinations(v BackendView) ([]*peerTarget, *fault.Error) {
	syncSettings := b.syncSettings()
	allowCloud := syncpolicy.OutboundCloud(syncSettings)

	sessions := b.LiveTargets()
	live := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		live[s.Peer] = true
	}
	targets := make([]*peerTarget, 0, len(sessions))
	for _, s := range sessions {
		pv := v
		if !v.AllowsDevice(s.Peer) || !v.Manual && !pv.FilterBinding(b.BindingPolicy(s.Peer)) {
			continue
		}
		targets = append(targets, &peerTarget{b: b, s: s, key: Target{Backend: b.id, Kind: api.TargetDevice, ID: s.Peer}, view: pv, clip: b.clipOf(pv)})
	}
	if !allowCloud {
		return targets, nil
	}
	offline, err := b.planRelayFallbacks(v, live)
	for _, p := range offline {
		b.wakePeer(p.key.ID)
	}
	return append(targets, offline...), err
}

// Submit queues the view for every connected peer without waiting for the network.
func (b *PeerBackend) Submit(ctx context.Context, v BackendView, h DispatchReporter) (bool, *fault.Error) {
	e := b.s
	disp, ok := b.pb.(plugin.PeerDispatcher)
	if !ok {
		return false, fault.New(api.CodeUnsupported, "the backend cannot send")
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
		return false, fault.New(api.CodeSyncDisabled, "sync is paused")
	}
	targets, relayErr := b.destinations(v)
	if len(targets) == 0 {
		return false, relayErr
	}
	return b.queueTargets(v, h, disp, targets)
}

func (b *PeerBackend) queueTargets(v BackendView, h DispatchReporter, disp plugin.PeerDispatcher, targets []*peerTarget) (bool, *fault.Error) {
	e := b.s
	keys := make([]Target, 0, len(targets))
	ctxSubmission := v.WorkContext
	for _, t := range targets {
		// Device offers are ordered by registration, including staged sends.
		// Only a peer backend may claim a verified device. Channels and
		// provider-owned IDs are independent even when their strings match.
		if v.claimed != nil {
			v.claimed[t.key.ID] = true
		}
		t.view.claimed = nil
		t.relay.view.claimed = nil
		keys = append(keys, t.key)
	}
	if rerr := h.Register(keys); rerr != nil {
		return false, rerr
	}
	e.rt.Lock()
	rc := e.rt.Transfers()
	e.rt.Unlock()
	now := time.Now()
	backendDiag := observability.DiagnosticBackendFor(string(b.id), b.id == api.BackendTailcat)
	for _, t := range targets {
		t.h, t.dispatcher, t.queued = h, disp, now
		t.log = observability.NewPeerSendLog(e.log, backendDiag, observability.DiagnosticKind(t.view.Set.Content), time.Time{})
		t.job = Job[relaySharedBatch]{
			// Bound the extra lane to a quarter of the LAN stream buffer.
			// SendSeq still orders native application across both streams.
			shortText: t.files == nil && t.nearby.ID != "" && t.view.SendSeq != 0 && t.view.Set.Total <= 64<<10 && isTextOnlySendSet(t.view.Set),
			Peer:      t.key.ID, Submission: ctxSubmission, Manual: t.view.Manual, Catchup: t.view.ReconnectCatchup.ID != "", Sequence: t.view.SendSeq,
			Run: t.run, Drop: t.drop,
		}
	}
	b.enqueueSharedRelay(rc, h, targets)
	for _, t := range targets {
		if t.job.Shared == nil && !b.scheduler.Enqueue(rc, &t.job) {
			t.job.Drop(fault.EngineClosed)
		}
	}
	return true, nil
}

func (d *peerTarget) queueEvent(result api.DiagnosticResult, code api.Code) {
	wait := time.Since(d.queued)
	d.b.s.obs.Diagnostic(context.Background(), api.DiagnosticRecord{Stage: "send_queue", Result: result, Code: code, Backend: d.log.Backend(), ContentKind: d.log.Kind(), Duration: wait})
	d.log.Queue(context.Background(), result, wait)
}

func (d *peerTarget) drop(err error) {
	if errors.Is(err, ErrSuperseded) {
		d.h.Report(d.key, Update{State: api.TargetSuperseded})
		d.queueEvent("superseded", "")
		return
	}
	d.h.Report(d.key, Update{State: api.TargetFailed, Cause: err})
	d.queueEvent("cancelled", api.CodeCancelled)
}

func (d *peerTarget) run(parent context.Context) {
	ctx, stop := lifecycle.DeriveContext(parent, d.view.WorkContext)
	defer stop()
	if ctx.Err() != nil {
		if d.job.Shared != nil {
			d.job.Shared.arrive(ctx, d)
		}
		d.drop(context.Cause(ctx))
		return
	}
	e := d.b.s
	d.log.SetStarted(time.Now())
	d.queueEvent("started", "")
	d.h.Report(d.key, Update{State: api.TargetSending})
	parts := len(d.view.Set.Parts)
	if d.files != nil {
		parts = d.files.Files
	}
	d.h.Report(d.key, Update{Progress: &api.TransferProgress{TotalBytes: d.view.Set.Total, PartCount: parts}})
	span, end := e.obs.StartSpan(e.obs.InheritTrace(ctx, d.view.TraceCtx), api.TraceSpanSpec{Name: "unic.sync.send", Kind: api.TraceSpanClient, Backend: d.log.Backend(), ContentKind: d.log.Kind()})
	d.clip.TraceParent = e.obs.TraceParent(span)
	fact, err := d.send(ctx)
	outcome, code := d.finish(ctx, fact, err)
	if d.afterReceipt != nil {
		d.afterReceipt()
	}
	end(api.TraceSpanFinish{Result: outcome, Code: code, Backend: d.log.Backend(), ContentKind: d.log.Kind()})
}

func (d *peerTarget) finish(ctx context.Context, fact Fact, err error) (api.DiagnosticResult, api.Code) {
	state := api.TargetState(fact.Resolve(ctx, err))
	// A cancelled local probe and an interrupted stream share one outcome.
	// Do not reclassify a completed peer receipt after a policy change.
	if state == api.TargetFailed && errors.Is(context.Cause(ctx), lifecycle.ErrSyncDisabled) {
		err = lifecycle.ErrSyncDisabled
	}
	if fact.Route != "" {
		d.h.Report(d.key, Update{Route: fact.Route})
	}
	if fact.Receipt == api.ReceiptStageRemoteReceived {
		route := fact.Route
		if route == "" {
			route = api.RouteP2P
		}
		d.log.FirstProgress(ctx, string(route), "remote_receipt")
	}
	result, code := d.measure(ctx, state, err, false)
	switch state {
	case api.TargetDiscarded:
		if fact.Reason == rpc.CodeLimitExceeded {
			err = fault.New(api.CodeLimitExceeded, "receiver size limit exceeded")
		}
	case api.TargetSuperseded:
		err, fact.Receipt = nil, ""
	}
	// A worker can fail before selecting any route. Its attempt timer has not started yet.
	if state == api.TargetFailed || state == api.TargetDiscarded {
		failureCode := code
		if state == api.TargetDiscarded && fact.Reason == rpc.CodeLimitExceeded {
			failureCode = api.CodeLimitExceeded
		}
		d.log.Failure(ctx, result, failureCode, fact.Route)
	}
	d.h.Report(d.key, Update{State: state, Receipt: fact.Receipt, Cause: err})
	return result, code
}

func (d *peerTarget) measure(ctx context.Context, state api.TargetState, err error, resuming bool) (api.DiagnosticResult, api.Code) {
	e := d.b.s
	var result api.DiagnosticResult
	var code api.Code
	switch {
	case state == api.TargetSent:
		result = "succeeded"
	case state == api.TargetDiscarded:
		result = "discarded"
	case state == api.TargetSuperseded:
		result = "superseded"
	case ctx.Err() != nil:
		result, code = "cancelled", api.CodeCancelled
	default:
		e.rt.Lock()
		result, code = observability.DiagnosticOutcome(e.EnvironmentLocked().Failure(err))
		e.rt.Unlock()
	}
	if !d.attempt.IsZero() {
		e.obs.Diagnostic(ctx, api.DiagnosticRecord{Stage: "send", Result: result, Backend: d.log.Backend(), ContentKind: d.log.Kind(), Code: code, Duration: time.Since(d.attempt)})
		if result == "failed" && !resuming {
			e.obs.LogPipelineFailure(ctx, "send", result, d.log.Backend(), d.log.Kind(), code)
		}
	}
	return result, code
}

func (d *peerTarget) send(ctx context.Context) (Fact, error) {
	// Also bind host-side Relay work and LAN fallback to the selected
	// external instance. Queued targets can outlive the registry snapshot.
	if d.b.process != nil {
		var stop context.CancelFunc
		ctx, stop = lifecycle.DeriveContext(ctx, d.b.process)
		defer stop()
		if ctx.Err() != nil {
			return Fact{}, context.Cause(ctx)
		}
	}
	if d.files != nil {
		return d.sendFiles(ctx)
	}
	b := d.b
	if d.nearby.ID != "" {
		peer := d.key.ID
		link := b.s.Nearby.Current(peer, d.nearby)
		if link == nil && d.view.setup[peer].Deadline.IsZero() {
			// The queued socket may have ended before any offer. Join only an
			// already-running dial and never replace the originally pinned grant.
			result := b.s.Nearby.Join(ctx, []api.DeviceID{api.DeviceID(peer)}, "", landirect.DialTimeout)
			if result[peer].Denied {
				return Fact{}, fault.New(api.CodePermissionDenied, "LAN setup denied")
			}
			d.view.setup = result
			if ctx.Err() == nil {
				link = b.s.Nearby.Current(peer, d.nearby)
			}
		}
		if link == nil {
			d.log.LANResult = string(lan.ProbeConnectionLost)
			return d.fallback(ctx, lan.Reason("lan_unreachable"))
		}
		if len(d.alternatives) > 0 && !d.preferLAN(ctx, link) {
			return d.fallback(ctx, lan.Reason("lan_unreachable"))
		}
		return d.sendClip(ctx, link)
	}
	if shared := d.job.Shared; shared != nil {
		result := shared.arrive(ctx, d)
		if result.handled {
			d.attempt = d.log.Started()
			d.h.Report(d.key, Update{Route: api.RouteRelay})
			d.log.Route(ctx, string(api.RouteRelay), "no_session")
			if result.err == nil {
				d.h.Report(d.key, Update{Progress: &api.TransferProgress{BytesSent: d.view.Set.Total, TotalBytes: d.view.Set.Total, PartCount: len(d.view.Set.Parts)}})
			}
			return result.send, result.err
		}
		if ctx.Err() != nil {
			return Fact{}, context.Cause(ctx)
		}
	}
	if err := b.authorizeCatchupSend(ctx, d.key.ID, d.view); err != nil {
		return Fact{}, err
	}
	// Only a backend with path evidence can distinguish direct P2P from DERP.
	if d.expiredDirect == b || b.sessionEvidence != nil || d.s.Connection == "" || !syncpolicy.OutboundP2P(b.syncSettings()) {
		return d.selectPeerRoute(ctx)
	}
	return d.sendPeer(ctx, true)
}

// A compatibility stream must not start another Relay create or reservation.
func (d *peerTarget) sendPeer(ctx context.Context, allowRelay bool) (Fact, error) {
	b := d.b
	current, reason, err := b.preflightSendSession(ctx, d.s)
	if err != nil {
		return Fact{}, err
	}
	if reason != "" {
		b.wakePeer(d.key.ID)
		if allowRelay && syncpolicy.OutboundCloud(b.syncSettings()) {
			if plan, _, ok := b.relayPlanForPeer(d.view, d.key.ID); ok {
				return d.sendRelay(ctx, plan, reason)
			}
		}
		next, ok := b.awaitSurvivor(ctx, d.s)
		if !ok {
			return Fact{}, fault.New(api.CodeUnavailable, "peer Session did not reconnect")
		}
		current = next
	}
	if err := d.checkPeerFormats(); err != nil {
		return Fact{}, err
	}
	path := d.reportPeerRoute(current)
	if allowRelay && (b.sessionEvidence == nil || path == rpc.LinkPathDirect) && syncpolicy.OutboundCloud(b.syncSettings()) {
		d.attempt = time.Now()
		if fact, handled, err := d.hedge(ctx, current); handled {
			return fact, err
		}
		d.attempt = time.Now()
		if fact, handled, err := d.sendP2PFirst(ctx, current); handled {
			return fact, err
		}
	}
	return d.stream(ctx, current, allowRelay)
}

func (d *peerTarget) checkPeerFormats() *fault.Error {
	b, set := d.b, d.view.Set
	if b.id == api.BackendTailcat && set.HasLargeFile() && !b.peerSupportsLargeFiles(d.key.ID) {
		return fault.New(api.CodeLimitExceeded, "the receiving device needs an update for files over 2 GiB")
	}
	if set.ContainsOriginalImage() {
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

func (d *peerTarget) sendRelay(ctx context.Context, plan relayPlan, reason string) (Fact, error) {
	d.h.Report(d.key, Update{Route: api.RouteRelay})
	d.log.Route(ctx, string(api.RouteRelay), reason)
	d.attempt = time.Now()
	return d.b.sendViaRelay(ctx, plan, d.h, d.queued)
}

// Backends without passive route evidence keep their ordinary session order.
func (d *peerTarget) preferPeerSession() bool {
	if d.s.Connection == "" {
		return false
	}
	if d.b.sessionEvidence == nil {
		return true
	}
	if p := d.checked; p.backend == d.b && p.connection == d.s.Connection {
		d.log.P2PPath, d.log.P2PDetail = p.path, p.detail
		return p.direct
	}
	path, detail := d.b.sessionEvidence(d.key.ID, d.s.Connection)
	d.log.P2PPath, d.log.P2PDetail = path, detail
	return path == rpc.LinkPathDirect
}

// A blocked session writer must not hold up the Relay fallback. The worker
// owns no payload and cannot dispatch a late result after the deadline.
func (d *peerTarget) refreshStale(ctx context.Context) bool {
	b, peer, conn := d.b, d.key.ID, d.s.Connection
	if d.log.P2PDetail != "stale" || d.checked.backend != nil || b.probeSendPath == nil || !b.s.rt.AdmitWorkers(1) {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, directPreference)
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		defer b.s.rt.Workers.Done()
		done <- b.probeSendPath(probe, peer, conn)
	}()
	select {
	case direct := <-done:
		deadline, _ := probe.Deadline()
		if !direct || probe.Err() != nil || !time.Now().Before(deadline) || !b.peerDeliveryAuthorized(d.s) {
			return false
		}
		d.checked = directCheck{backend: b, connection: conn, path: d.log.P2PPath, detail: d.log.P2PDetail, direct: true}
		return true
	case <-probe.Done():
		return false
	}
}

func (d *peerTarget) selectPeerRoute(ctx context.Context) (Fact, error) {
	b, s, k := d.b, d.s, d.key
	binding, err := b.s.st.InstanceBinding(k.ID, string(b.id))
	if err != nil || binding.ID != s.Binding || binding.AuthRevision != s.BindingRevision || binding.State != store.BindingAuthorized {
		return Fact{}, fault.New(api.CodePermissionDenied, "peer binding no longer allows this transfer")
	}
	if !binding.SyncEnabled {
		return Fact{}, fault.New(api.CodeSyncDisabled, "local sync policy did not allow this transfer")
	}
	syncSettings := b.syncSettings()
	allowP2P := syncpolicy.OutboundP2P(syncSettings)
	allowCloud := syncpolicy.OutboundCloud(syncSettings)
	allowLAN := syncpolicy.OutboundLanDirect(syncSettings)

	// A fallback shares the original target log. Only classify an absent
	// candidate when there was no earlier LAN decision for this target.
	if d.log.LANResult == "" {
		d.log.LANResult = "no_candidate"
		if !allowLAN {
			d.log.LANResult = "disabled"
		}
	}
	if ctx.Err() != nil {
		return Fact{}, context.Cause(ctx)
	}
	d.s = b.currentSendSession(s)
	if allowP2P && d.expiredDirect != b && d.preferPeerSession() {
		return d.sendPeer(ctx, true)
	}
	var relayErr *fault.Error
	if allowCloud {
		plan, sizeErr, ok := b.relayPlanForPeer(d.view, k.ID)
		relayErr = sizeErr
		if ok && (!allowP2P || d.s.Connection == "" || plan.rejection == nil) {
			if allowP2P && d.s.Connection != "" && d.expiredDirect != b && d.refreshStale(ctx) {
				return d.sendPeer(ctx, true)
			}
			if ctx.Err() != nil {
				return Fact{}, context.Cause(ctx)
			}
			return d.sendRelayFirst(ctx, plan, allowP2P)
		}
	}
	if allowP2P && d.s.Connection != "" {
		return d.sendPeer(ctx, true)
	}
	if relayErr != nil {
		return Fact{}, relayErr
	}
	switch {
	case allowLAN && !allowCloud:
		return Fact{}, lan.Reason("lan_unreachable")
	case syncSettings.TransportPolicy.Enabled && syncSettings.TransportPolicy.Cloud && !syncSettings.Relay.Enabled:
		return Fact{}, fault.New(api.CodeUnavailable, "cloud relay is not enabled")
	case allowCloud && !allowP2P:
		return Fact{}, fault.New(api.CodeUnavailable, "cloud relay route is unavailable")
	case !allowP2P && !allowCloud && !allowLAN:
		return Fact{}, fault.New(api.CodeSyncDisabled, "outbound transport policy disables all routes")
	default:
		return Fact{}, lan.Reason("lan_unreachable")
	}
}

func (d *peerTarget) sendRelayFirst(ctx context.Context, plan relayPlan, allowP2P bool) (Fact, error) {
	b := d.b
	reason := "no_session"
	switch {
	case !allowP2P:
		reason = "policy_forced"
	case d.expiredDirect == b && d.s.Connection != "":
		reason = "idle_probe_timeout"
	case d.s.Connection != "":
		reason = "no_direct_session"
	default:
		plan.waitAuth = d.waitRelayAuth
	}
	fact, err := d.sendRelay(ctx, plan, reason)
	if err == nil || !fact.CanUseCompatibility {
		return fact, err
	}
	if ctx.Err() != nil {
		return fact, context.Cause(ctx)
	}
	if !allowP2P || !syncpolicy.OutboundP2P(b.syncSettings()) {
		return fact, err
	}
	// The target may have connected while Relay was preparing credentials
	// or rejecting the request. Keep the same send sequence and binding grant.
	d.s = b.currentSendSession(d.s)
	if d.s.Connection == "" {
		if !relayAdmissionUnavailable(err) {
			return fact, err
		}
		// A local refusal can precede the first dial. Do not start another
		// full reconnect grace period after a slow authentication attempt.
		wait, cancel := context.WithDeadline(ctx, d.attempt.Add(reconnectGrace))
		defer cancel()
		next, connected := b.awaitSurvivor(wait, d.s)
		if ctx.Err() != nil {
			return Fact{}, context.Cause(ctx)
		}
		if !connected {
			return fact, err
		}
		d.s = next
	}
	d.attempt = time.Time{}
	return d.sendPeer(ctx, false)
}

func relayAdmissionUnavailable(err error) bool {
	if rejected, ok := errors.AsType[*relayclient.Error](err); ok {
		return rejected.CredentialUnavailable()
	}
	preparation, ok := errors.AsType[*fault.Error](err)
	return ok && preparation.Code == api.CodeUnavailable
}

func (d *peerTarget) stream(ctx context.Context, current devices.Session[operations.CatchupClipboard], allowRelay bool) (Fact, error) {
	b, v := d.b, d.view
	d.log.Route(ctx, string(api.RouteP2P), "stream")
	for attempt := 0; ; attempt++ {
		d.attempt = time.Now()
		ev, err := d.sendOver(ctx, current)
		if err == nil {
			return Fact{Receipt: api.ReceiptStage(PeerReceipt(ev.result, false)), Reason: ev.result.Reason}, nil
		}
		if v.Set.ContainsOriginalImage() && isRPCCode(err, string(api.CodeUnsupported)) {
			err = UnsupportedOriginalImage()
		}
		next, ok := b.Survivor(current)
		switch NextAction(ctx, err, attempt, ev.authorized, ev.uncertain, ok, v.Manual) {
		case ActionResumeSurvivor:
			// resume on next survivor Session
		case ActionFallbackRelayOrReconnect:
			if allowRelay && syncpolicy.OutboundCloud(b.syncSettings()) {
				if plan, _, found := b.relayPlanForPeer(v, current.Peer); found {
					d.measure(ctx, api.TargetFailed, err, false)
					b.wakePeer(current.Peer)
					return d.sendRelay(ctx, plan, "session_lost")
				}
			}
			var resumed bool
			next, resumed = b.awaitSurvivor(ctx, current)
			if !resumed {
				return Fact{}, err
			}
		case ActionFallbackRelay:
			if allowRelay && syncpolicy.OutboundCloud(b.syncSettings()) {
				if plan, _, found := b.relayPlanForPeer(v, current.Peer); found {
					d.measure(ctx, api.TargetFailed, err, false)
					b.wakePeer(current.Peer)
					return d.sendRelay(ctx, plan, "session_lost")
				}
			}
			return Fact{}, err
		case ActionAwaitReconnect:
			var resumed bool
			next, resumed = b.awaitSurvivor(ctx, current)
			if !resumed {
				return Fact{}, err
			}
		default:
			return Fact{}, err
		}
		d.measure(ctx, api.TargetFailed, err, ev.authorized)
		current = next
		d.reportPeerRoute(current)
	}
}

func (d *peerTarget) reportPeerRoute(s devices.Session[operations.CatchupClipboard]) string {
	var path string
	if d.b.sessionEvidence != nil {
		var detail string
		path, detail = d.b.sessionEvidence(s.Peer, s.Connection)
		// A fresh direct reply can precede the passive status update.
		if p := d.checked; detail == "stale" && p.direct && p.detail == "stale" && p.backend == d.b && p.connection == s.Connection {
			path = rpc.LinkPathDirect
		}
	}
	d.h.Report(d.key, Update{Route: api.RouteP2P, Path: path})
	return path
}

func (b *PeerBackend) currentSendSession(selected devices.Session[operations.CatchupClipboard]) devices.Session[operations.CatchupClipboard] {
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

func (b *PeerBackend) relayPlanForPeer(v BackendView, peerID string) (relayPlan, *fault.Error, bool) {
	v.Devices = []api.DeviceID{api.DeviceID(peerID)}
	v.Filtered = nil
	plans, sizeErr := b.planRelayFallbacks(v, nil)
	if len(plans) != 1 || plans[0].view.Set.Hash != v.Set.Hash {
		return relayPlan{}, sizeErr, false
	}
	return plans[0].relay, nil, true
}

func (b *PeerBackend) preflightSendSession(ctx context.Context, s devices.Session[operations.CatchupClipboard]) (devices.Session[operations.CatchupClipboard], string, error) {
	if b.checkSendSession == nil {
		return s, "", nil
	}
	err := b.checkSendSession(ctx, s.Peer, s.Connection, false)
	switch {
	case ctx.Err() != nil:
		return s, "", context.Cause(ctx)
	case err == nil:
		return s, "", nil
	case !b.peerDeliveryAuthorized(s):
		return s, "", fault.New(api.CodePermissionDenied, "peer binding no longer allows this transfer")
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
func (d *peerTarget) sendOver(ctx context.Context, s devices.Session[operations.CatchupClipboard]) (sendAttempt, error) {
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

func peerSendMessage(v BackendView, peer, conn, token string, payload rpc.Clip, backend api.PluginID) rpc.Send {
	mode := "automatic"
	if v.Manual {
		mode = "explicit"
	}
	return rpc.Send{DispatchID: ids.Hex(16), OperationID: v.ID, PeerID: peer, ConnectionID: conn, SessionToken: token,
		ContentHandle: ids.Hex(32), Clip: payload, BackendID: string(backend), Mode: mode}
}

const reconnectGrace = 5 * time.Second

func (b *PeerBackend) awaitSurvivor(ctx context.Context, old devices.Session[operations.CatchupClipboard]) (devices.Session[operations.CatchupClipboard], bool) {
	if _, canReconnect := b.pb.(plugin.PeerRelayBridge); !canReconnect {
		return devices.Session[operations.CatchupClipboard]{}, false
	}
	wake, unwatch := b.s.Relay.WatchPeerUp(old.Peer)
	defer unwatch()
	b.wakePeer(old.Peer)
	timer := time.NewTimer(reconnectGrace)
	defer timer.Stop()
	for {
		binding, err := b.s.st.InstanceBinding(old.Peer, string(b.id))
		if err != nil || binding.ID != old.Binding || binding.AuthRevision != old.BindingRevision ||
			binding.State != store.BindingAuthorized || !binding.SyncEnabled {
			return devices.Session[operations.CatchupClipboard]{}, false
		}
		if next, ok := b.Survivor(old); ok {
			return next, true
		}
		select {
		case <-ctx.Done():
			return devices.Session[operations.CatchupClipboard]{}, false
		case <-timer.C:
			return b.Survivor(old)
		case <-wake:
		}
	}
}

// peerSendSource answers the backend's authorize/open/progress requests for one send.
type peerSendSource struct {
	b          *PeerBackend
	local      *lan.Approved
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
	if !syncSettings.Enabled {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	if s.local != nil {
		if !syncpolicy.OutboundLanDirect(syncSettings) {
			return rpc.SendGrant{}, rpc.NewError("sync_disabled")
		}
	} else if !syncpolicy.OutboundP2P(syncSettings) {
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
	var stage api.ReceiptStage
	if p.Stage == rpc.SendStageAwaitingReceipt {
		stage = api.ReceiptStageLocalWritten
	}
	partIdx := 0
	if p.PartIndex != nil {
		partIdx = *p.PartIndex
	}
	s.h.Report(s.key, Update{Receipt: stage, Progress: &api.TransferProgress{
		BytesSent:  int64(p.BytesSent),
		TotalBytes: s.totalBytes,
		PartIndex:  partIdx,
		PartCount:  s.partCount,
	}})
	return nil
}

// Validate every planned part again before granting a read, including when
// switching transport in the middle of a send. Never silently trim a plan.
func (b *PeerBackend) validateSend(peer string, v BackendView, lim api.Limits, fileLimit int64, denied string) error {
	effective := syncpolicy.Rules(b.s.policyOf(b.id))
	if !v.Manual {
		effective = effective.Restrict(syncpolicy.Send, b.BindingPolicy(peer))
	}
	if err := syncpolicy.ValidatePlanned(syncpolicy.Send, effective, v.Set.facts, v.Set.Total, PolicyLimits(lim, fileLimit), true, denied); err != nil {
		return err
	}
	return nil
}
