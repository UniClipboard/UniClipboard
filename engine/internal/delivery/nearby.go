package delivery

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ServeNearby owns the authenticated socket until all its streams have exited.
func (s *Service) ServeNearby(ctx context.Context, session *devices.LANSession, ready func()) error {
	raw, _ := session.Socket()
	defer func() { _ = raw.Close() }()
	s.rt.Lock()
	if !s.rt.Active() || !s.lanEnabledLocked() {
		s.rt.Unlock()
		return landirect.ErrUnreachable
	}

	backend := s.nearbyBackendLocked()
	link, err := s.Nearby.Start(ctx, session, backend.Transport, s.ident.DeviceID())
	s.rt.Unlock()
	if err != nil {
		return err
	}
	return s.Nearby.Serve(ctx, link, ready)
}

// An authorized but disconnected file target still has a queue and a result.
func (s *Service) nearbyBackendLocked() *LANCoordinator {
	if s.lanBackend == nil {
		peer := &PeerBackend{
			s: s, id: api.LANInstance, Authority: s.authority(api.LANInstance),
			supportsSendSequence: true,
			originalImages:       true,
			scheduler:            NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers),
		}
		l := &LANCoordinator{PeerBackend: peer}
		l.Transport = lan.New(&s.Nearby, s.ident, l, l.admitWork, &s.rt.Workers)
		s.lanBackend = l
	}
	return s.lanBackend
}

// Queue the approved binding, never a socket or a body grant.
type nearbyOffer struct {
	*PeerBackend
	links        map[string]lan.Binding
	alternatives []Backend
}

// Joining an in-flight setup and waiting for reauthentication share one deadline.
func (s *Service) joinNearby(ctx context.Context, req DispatchRequest) (map[string]lan.SetupResult, time.Time) {
	var until time.Time
	budget := landirect.DialTimeout
	if req.Origin == api.OriginClipboard && !req.UserInitiated {
		until = s.Nearby.ClaimResumeDeadline()
		if !until.IsZero() {
			budget = min(budget, time.Until(until))
		}
	}
	return s.Nearby.Join(ctx, req.DeviceIDs, req.ExcludeOriginDevice, budget), until
}

// Never delay an available provider for discovery. A registered peer
// backend alone says nothing about live sessions or Relay availability.
func (s *Service) otherPathReady(backends []Backend, settings api.SyncSettings) bool {
	for _, b := range backends {
		peer, ok := b.(*PeerBackend)
		if !ok || policy.OutboundP2P(settings) && len(peer.LiveTargets()) > 0 {
			return true
		}
		if policy.OutboundCloud(settings) && s.Relay != nil {
			if _, _, _, ready := s.Relay.SnapshotClient(); ready {
				return true
			}
		}
	}
	return false
}

func (s *Service) nearbySnapshot(links map[string]lan.Binding, backends []Backend, req DispatchRequest, settings api.SyncSettings) *nearbyOffer {
	// A named request without offline Relay must report an unreachable device
	// even when both transports are disconnected. Never infer a LAN grant.
	if req.Origin == api.OriginExplicit && !policy.OutboundCloud(settings) {
		for _, id := range req.DeviceIDs {
			peer := string(id)
			if _, ok := links[peer]; ok || policy.OutboundP2P(settings) && s.PeerConnected("", peer) {
				continue
			}
			if b, rev, ok := devices.TrustedBinding(s.st, peer, api.LANInstance); ok && b.SyncEnabled {
				if links == nil {
					links = make(map[string]lan.Binding)
				}
				links[peer] = lan.Binding{ID: b.ID, Revision: rev}
			}
		}
	}
	if len(links) == 0 {
		return nil
	}
	s.rt.Lock()
	b := s.nearbyBackendLocked()
	s.rt.Unlock()
	return &nearbyOffer{b.PeerBackend, links, backends}
}

func (o *nearbyOffer) Submit(ctx context.Context, v BackendView, h DispatchReporter) (bool, *fault.Error) {
	if ctx.Err() != nil {
		return false, fault.Context(ctx.Err())
	}
	if !policy.OutboundLanDirect(o.syncSettings()) {
		return false, nil
	}
	var targets []*peerTarget
	for peer, link := range o.links {
		pv := v
		if !v.AllowsDevice(peer) || !v.Manual && !pv.FilterBinding(o.BindingPolicy(peer)) {
			continue
		}
		targets = append(targets, &peerTarget{b: o.PeerBackend, nearby: link, alternatives: o.choices(ctx, peer, pv), key: Target{Backend: o.id, Kind: api.TargetDevice, ID: peer}, view: pv, clip: o.clipOf(pv)})
	}
	if len(targets) == 0 {
		return false, nil
	}
	return o.queueTargets(v, h, nil, targets)
}

// A queued alternative retains only a grant, never a session or an open body.
type peerChoice struct {
	backend      *PeerBackend
	grant        lan.Binding
	authRevision int64
}

func (o *nearbyOffer) choices(ctx context.Context, peer string, v BackendView) []peerChoice {
	var choices []peerChoice
	for _, candidate := range o.alternatives {
		b, ok := candidate.(*PeerBackend)
		if !ok {
			continue
		}
		if _, ok := b.pb.(plugin.PeerDispatcher); !ok {
			continue
		}
		if _, choice, ok := b.alternative(ctx, peer, v); ok {
			choices = append(choices, choice)
		}
	}
	return choices
}

// Both policies must permit the exact same view at admission and execution.
func (b *PeerBackend) alternative(ctx context.Context, peer string, v BackendView) (BackendView, peerChoice, bool) {
	if b.process != nil && b.process.Err() != nil {
		return BackendView{}, peerChoice{}, false
	}
	binding, revision, ok := b.TrustedBinding(peer)
	if !ok || !binding.SyncEnabled {
		return BackendView{}, peerChoice{}, false
	}
	b.s.rt.Lock()
	settings := b.s.pol.Settings
	v.BackendPolicy = b.s.pol.BackendPolicyLocked(b.id)
	b.s.rt.Unlock()
	hash := v.Set.Hash
	v.Filtered = nil
	set, skip, err := planBackend(ctx, b, v, settings)
	if err != nil || skip != "" {
		return BackendView{}, peerChoice{}, false
	}
	v.Set = set
	if !v.Manual && !v.FilterBinding(binding.Policy) {
		return BackendView{}, peerChoice{}, false
	}
	return v, peerChoice{b, lan.Binding{ID: binding.ID, Revision: revision}, binding.AuthRevision}, v.Set.Hash == hash
}

// The independently authorized backend reports to the existing device target.
type deviceReporter struct {
	DispatchReporter
	target    Target
	source    *PeerBackend
	lanResult string
}

func (r deviceReporter) Report(_ Target, update Update) {
	update.source = r.source
	if update.Route != "" {
		switch lan.ProbeResult(r.lanResult) {
		case lan.ProbeTimeout:
			update.routeReason = audit.ReasonTimeout
		case lan.ProbeConnectionLost:
			update.routeReason = audit.ReasonLANUnreachable
		}
	}
	r.DispatchReporter.Report(r.target, update)
}

// Local admission only. The winning route must recheck authorization before
// offering any content, including a Relay transfer after a missed deadline.
func (d *peerTarget) readyRelay() *PeerBackend {
	for _, choice := range d.alternatives {
		b := choice.backend
		// Use the same local admission as dispatch, including refreshable
		// directories. Only the selected send can fetch the directory.
		if plan, _, ok := b.relayPlanForPeer(d.view, d.key.ID); ok && plan.rejection == nil {
			return b
		}
	}
	return nil
}

// A pong over DERP is not evidence of a direct path. Keep compatibility
// sessions available when there is no eligible Relay alternative.
func (p *directCheck) checkPeer(ctx context.Context, peer string, choice peerChoice) bool {
	b := choice.backend
	if ctx.Err() != nil || b.checkSendSession == nil || !policy.OutboundP2P(b.syncSettings()) {
		return false
	}
	s, ok := b.ActiveSession(peer)
	if !ok || s.Binding != choice.grant.ID || s.BindingRevision != choice.authRevision || s.Trust != choice.grant.Revision || !b.peerDeliveryAuthorized(s) {
		return false
	}
	if b != p.backend || b.sessionEvidence == nil {
		return b.checkSendSession(ctx, peer, s.Connection, true) == nil
	}
	p.connection = s.Connection
	p.path, p.detail = b.sessionEvidence(peer, s.Connection)
	switch {
	case p.detail == "stale" && b.probeSendPath != nil:
		p.direct = b.probeSendPath(ctx, peer, s.Connection)
	case p.path == rpc.LinkPathDirect:
		p.direct = b.checkSendSession(ctx, peer, s.Connection, true) == nil
	}
	return p.direct
}

// Race readiness only. Both checks share one deadline, including the case
// where the LAN socket fails before the selected peer has answered.
func (d *peerTarget) preferLAN(ctx context.Context, link *lan.Approved) bool {
	peer, choices := d.key.ID, d.alternatives
	setup := d.view.setup[peer].Deadline
	relay := d.readyRelay()
	var cancel context.CancelFunc
	if relay != nil {
		until := time.Now().Add(directPreference)
		if !setup.IsZero() && setup.Before(until) {
			until = setup
		}
		ctx, cancel = context.WithDeadline(ctx, until)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()
	rt := d.b.s.rt
	if !rt.AdmitWorkers(1) {
		d.log.LANResult = string(lan.ProbeCancelled)
		return false
	}
	ready, done := make(chan struct{}), make(chan struct{})
	check := directCheck{backend: relay}
	go func() {
		defer rt.Workers.Done()
		defer close(done)
		for _, choice := range choices {
			if check.checkPeer(ctx, peer, choice) {
				close(ready)
				return
			}
		}
	}()
	started := time.Now()
	var timing lan.ProbeTiming
	result := link.Reachable(ctx, setup, ready, &timing)
	d.log.LANNetwork, d.log.LANDBWait, d.log.LANAuth = timing.Network, timing.DBWait, timing.Authorization
	d.log.LANTime = time.Since(started)
	d.log.LANResult = string(result)
	if result == lan.ProbeConnected {
		return true
	}
	if relay != nil {
		select {
		case <-done:
			d.checked = check
		case <-ctx.Done():
		}
		deadline, _ := ctx.Deadline()
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			d.expiredDirect = relay
		}
	}
	return false
}

func (d *peerTarget) fallback(ctx context.Context, unavailable error) (Fact, error) {
	d.log.FallbackStarted = time.Now()
	peer := d.key.ID
	binding, rev, ok := d.b.TrustedBinding(peer)
	if ctx.Err() != nil {
		return Fact{}, context.Cause(ctx)
	}
	if !ok || !binding.SyncEnabled || binding.ID != d.nearby.ID || rev != d.nearby.Revision || !policy.OutboundLanDirect(d.b.syncSettings()) {
		return Fact{}, fault.New(api.CodePermissionDenied, "LAN grant changed before dispatch")
	}
	// Try the eligible Relay backend first when neither direct path replied.
	// The probe worker may still be unwinding, so leave its slice untouched.
	choices := d.alternatives
	if d.expiredDirect != nil && choices[0].backend != d.expiredDirect {
		choices = slices.Clone(choices)
		for i, choice := range choices {
			if choice.backend == d.expiredDirect {
				choices[0], choices[i] = choices[i], choices[0]
				break
			}
		}
	}
	for _, choice := range choices {
		b := choice.backend
		view, current, allowed := b.alternative(ctx, peer, d.view)
		if !allowed || choice != current {
			continue
		}
		view.Devices = []api.DeviceID{api.DeviceID(peer)}
		candidates, err := b.destinations(view)
		if err != nil {
			return Fact{}, err
		}
		if len(candidates) == 0 {
			continue
		}
		next := candidates[0]
		if len(candidates) != 1 || next.key.ID != peer || next.s.Binding != choice.grant.ID || next.s.BindingRevision != choice.authRevision || next.clip.Hash != d.clip.Hash {
			return Fact{}, fault.New(api.CodePermissionDenied, "alternative grant changed before dispatch")
		}
		next.dispatcher, _ = b.pb.(plugin.PeerDispatcher)
		next.expiredDirect, next.checked = d.expiredDirect, d.checked
		// Keep the selected instance on the original target's final report.
		d.h = deviceReporter{d.h, d.key, b, d.log.LANResult}
		next.h = d.h
		next.queued, next.log = d.queued, d.log
		next.clip.TraceParent = d.clip.TraceParent
		fact, sendErr := next.send(ctx)
		d.attempt, d.afterReceipt = next.attempt, next.afterReceipt
		return fact, sendErr
	}
	return Fact{}, unavailable
}
