package delivery

import (
	"context"
	"maps"
	"sync"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Device projections can run under the runtime lock. Never acquire that
// lock from inside the session registry or wait for a worker under either.
type nearbySessions struct {
	mu      sync.Mutex
	backend *PeerBackend
	active  map[string]*lan.Approved
}

func (s *Service) NearbyConnected(peer string) bool {
	n := &s.nearby
	n.mu.Lock()
	link := n.active[peer]
	n.mu.Unlock()
	return link != nil && link.Authorized()
}

func (n *nearbySessions) stop(peer string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, link := range n.active {
		if peer == "" || peer == id {
			delete(n.active, id)
			link.Cancel()
		}
	}
}

// ServeNearby owns the authenticated socket until all its streams have exited.
func (s *Service) ServeNearby(ctx context.Context, session *devices.LANSession, ready func()) error {
	n := &s.nearby
	raw, _ := session.Socket()
	defer func() { _ = raw.Close() }()
	s.rt.Lock()
	if !s.rt.Active() || !s.lanEnabledLocked() {
		s.rt.Unlock()
		return landirect.ErrUnreachable
	}
	n.mu.Lock()
	if n.backend == nil {
		n.backend = &PeerBackend{
			s: s, id: api.LANInstance, Authority: s.authority(api.LANInstance),
			supportsSendSequence: true,
			scheduler:            NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers),
		}
		n.active = make(map[string]*lan.Approved)
	}
	link, err := lan.StartApproved(ctx, session, n.backend)
	if err == nil {
		if old := n.active[link.Peer()]; old != nil {
			old.Cancel()
		}
		n.active[link.Peer()] = link
	}
	n.mu.Unlock()
	s.rt.Unlock()
	if err != nil {
		return err
	}
	defer link.Stop()
	peer := link.Peer()
	defer func() {
		n.mu.Lock()
		if n.active[peer] == link {
			delete(n.active, peer)
		}
		n.mu.Unlock()
	}()
	if !link.Authorized() {
		return landirect.ErrUnreachable
	}
	if ready != nil {
		ready()
	}
	<-link.Done()
	return ctx.Err()
}

// Freeze the route once per submission. A replacement connection cannot
// inherit queued work or cause the same body to be offered on another path.
type nearbyOffer struct {
	*PeerBackend
	links map[string]*lan.Approved
}

func (n *nearbySessions) snapshot() *nearbyOffer {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.active) == 0 {
		return nil
	}
	return &nearbyOffer{n.backend, maps.Clone(n.active)}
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
		if !v.AllowsDevice(peer) || !link.Authorized() || !v.Manual && !pv.FilterBinding(o.BindingPolicy(peer)) {
			delete(o.links, peer)
			continue
		}
		targets = append(targets, &peerTarget{b: o.PeerBackend, nearby: link, key: Target{Backend: o.id, Kind: api.TargetDevice, ID: peer}, view: pv, clip: o.clipOf(pv)})
	}
	if len(targets) == 0 {
		return false, nil
	}
	return o.queueTargets(v, h, nil, targets)
}
