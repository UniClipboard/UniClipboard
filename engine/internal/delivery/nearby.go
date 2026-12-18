package delivery

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/landirect"
)

func (s *Service) NearbyConnected(peer string) bool {
	return s.nearby.Connected(peer)
}

// ServeNearby owns the authenticated socket until all its streams have exited.
func (s *Service) ServeNearby(ctx context.Context, session *devices.LANSession, ready func()) error {
	raw, _ := session.Socket()
	defer func() { _ = raw.Close() }()
	s.rt.Lock()
	if !s.rt.Active() || !s.lanEnabledLocked() {
		s.rt.Unlock()
		return landirect.ErrUnreachable
	}

	if s.lanBackend == nil {
		s.lanBackend = &PeerBackend{
			s: s, id: api.LANInstance, Authority: s.authority(api.LANInstance),
			supportsSendSequence: true,
			scheduler:            NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers),
		}
	}
	link, err := s.nearby.Start(ctx, session, s.lanBackend, s.ident.DeviceID())
	s.rt.Unlock()
	if err != nil {
		return err
	}
	return s.nearby.Serve(ctx, link, ready)
}

// Freeze the route once per submission. A replacement connection cannot
// inherit queued work or cause the same body to be offered on another path.
type nearbyOffer struct {
	*PeerBackend
	links map[string]*lan.Approved
}

func (s *Service) nearbySnapshot() *nearbyOffer {
	links := s.nearby.Snapshot()
	if len(links) == 0 {
		return nil
	}
	return &nearbyOffer{s.lanBackend, links}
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
