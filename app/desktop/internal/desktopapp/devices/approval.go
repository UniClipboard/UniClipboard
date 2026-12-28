package devices

import (
	"context"
	"reflect"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type request struct {
	source  api.PendingPeer
	version uint64
}

// Unchanged service snapshots keep their checked fingerprint groups. A
// changed or reappearing request must be confirmed against its new version.
func (s *Session) acceptRequests(pending []api.PendingPeer) {
	previous := s.requests
	s.requests = make(map[string]request, len(pending))
	s.reviews = nil
	for _, p := range pending {
		r, found := previous[p.ID]
		if !found || !reflect.DeepEqual(r.source, p) {
			// Own both revision lists for the lifetime of this review. A later
			// metadata read may reuse the input storage before the user acts.
			p.Paths = slices.Clone(p.Paths)
			p.Bindings = slices.Clone(p.Bindings)
			s.version++
			r = request{source: p, version: s.version}
		}
		s.requests[p.ID] = r
		both := p.HasTailcatPath(engineapi.BindingPending)
		lan := p.LANRequestID != ""
		v := desktopmodel.DeviceReview{
			ID: p.ID, Name: p.Name, Fingerprint: p.Fingerprint, Revision: p.Revision, Version: r.version,
			ByCode: p.ByCode, Via: p.Via, Trusted: p.Trusted, LAN: lan, Waiting: p.LANRequestSent,
			LANRequestRestore: p.LANRequestRestore, LANRequestAutomatic: p.LANRequestAutomatic, LANRequestExpiresMS: p.LANRequestExpiresMS,
			CrossNetwork: both, CrossNetworkAuthorized: p.HasTailcatPath(engineapi.BindingAuthorized),
			Scoped: lan || !p.Trusted && len(p.Bindings) == 1 && both,
		}
		for _, b := range p.Paths {
			if b.State == engineapi.BindingPending {
				v.Paths = append(v.Paths, b)
			}
		}
		s.reviews = append(s.reviews, v)
	}
}

func (s *Session) Review(id string) desktopmodel.DeviceReview {
	for _, v := range s.reviews {
		if v.ID == id {
			return v
		}
	}
	return desktopmodel.DeviceReview{}
}

func (s *Session) forget(id string) {
	delete(s.requests, id)
	s.reviews = slices.DeleteFunc(s.reviews, func(r desktopmodel.DeviceReview) bool { return r.ID == id })
}

// Decide admits only a deliberate action on the exact version shown. Build
// the wire payload from the private snapshot, never from view-supplied paths.
func (s *Session) Decide(shown desktopmodel.DeviceReview, choice desktopmodel.PairingChoice, nearby bool) port.Write {
	client := s.client
	r, ok := s.requests[shown.ID]
	if !ok || r.version != shown.Version || r.source.Revision != shown.Revision || r.source.Fingerprint != shown.Fingerprint {
		return nil
	}
	p := r.source
	review := s.Review(p.ID)
	if nearby && !s.Discovery.Reviewing(p.ID) {
		return nil
	}
	if review.LAN {
		if p.LANRequestExpiresMS > 0 && time.Now().UnixMilli() >= p.LANRequestExpiresMS {
			return nil
		}
		return s.lanDecision(client, r, review, choice, nearby)
	}
	if choice == desktopmodel.RejectPairing {
		return s.reject(client, r)
	}
	a := api.Approval{Fingerprint: p.Fingerprint, Revision: p.Revision, Bindings: p.Bindings}
	switch choice {
	case desktopmodel.AllowLAN, desktopmodel.AllowBoth:
		if !review.Scoped {
			return nil
		}
		a.PairingScope = "lan"
		if choice == desktopmodel.AllowBoth {
			a.PairingScope = "both"
		}
	case desktopmodel.AcceptPairing:
		// Unscoped approval retains exactly the reviewed binding set.
	default:
		return nil
	}
	if !a.Valid() {
		return nil
	}
	var peer api.PeerStatus
	return write{work: func(ctx context.Context) error {
		var err error
		peer, err = client.Approve(ctx, p.ID, a)
		return err
	}, resolve: func(err error) {
		if err != nil || peer.ID != p.ID || s.requests[p.ID].version != r.version {
			return
		}
		if existing := s.peer(p.ID); existing != nil {
			*existing = projectPeer(peer)
		} else {
			s.peers = append(s.peers, projectPeer(peer))
		}
		s.forget(p.ID)
	}}
}

func (s *Session) lanDecision(client *api.Client, r request, review desktopmodel.DeviceReview, choice desktopmodel.PairingChoice, nearby bool) port.Write {
	p := r.source
	var a api.Approval
	switch {
	case review.Waiting && choice == desktopmodel.CancelLAN:
		a = p.LANDecision("cancel", false, false)
	case review.Waiting:
		return nil
	case choice == desktopmodel.RejectPairing:
		a = p.LANDecision("reject", false, false)
	case p.LANRequestRestore && p.LANRequestExpiresMS == 0:
		return nil
	case choice == desktopmodel.AllowLAN || choice == desktopmodel.AllowBoth && review.CrossNetwork:
		a = p.LANDecision("allow", true, choice == desktopmodel.AllowBoth)
	default:
		return nil
	}
	if !a.Valid() {
		return nil
	}
	discovery := s.Discovery.active
	return write{work: func(ctx context.Context) error {
		_, err := client.Approve(ctx, p.ID, a)
		return err
	}, resolve: func(err error) {
		if err != nil || !nearby || discovery != s.Discovery.active || s.requests[p.ID].version != r.version {
			return
		}
		if a.LANAction != "allow" {
			s.Discovery.Stop()
			s.Discovery.State.Outcome = "deny"
		} else {
			// A local vote is only an acknowledgement. Keep waiting until
			// the service reports a mutually connected window.
			r.source.LANRequestSent = true
			s.requests[p.ID] = r
			for i := range s.reviews {
				if s.reviews[i].ID == p.ID {
					s.reviews[i].Waiting = true
				}
			}
		}
		s.Discovery.State.PeerName = p.Name
	}}
}

// Use only the reviewed pending bindings for a trusted peer. Preserve
// the connection when declining a request for an additional path.
func pendingPaths(p api.PendingPeer, peer *desktopmodel.Peer) []api.BindingApproval {
	var paths []api.BindingApproval
	for _, b := range p.Paths {
		if b.State == engineapi.BindingPending {
			paths = append(paths, api.BindingApproval{ID: b.ID, Revision: b.Revision})
		}
	}
	if len(paths) == 0 && peer != nil {
		for _, b := range peer.Bindings {
			if b.State == engineapi.BindingPending {
				paths = append(paths, api.BindingApproval{ID: b.ID, Revision: b.Revision})
			}
		}
	}
	return paths
}

func (s *Session) reject(client *api.Client, r request) port.Write {
	p := r.source
	var paths []api.BindingApproval
	peer := s.peer(p.ID)
	trusted := p.Trusted || peer != nil
	if trusted {
		paths = pendingPaths(p, peer)
		if len(paths) == 0 {
			return nil
		}
	}
	return write{work: func(ctx context.Context) error {
		if !trusted {
			return client.Reject(ctx, p.ID)
		}
		for _, path := range paths {
			if err := client.RemoveBinding(ctx, path.ID, path.Revision); err != nil {
				return err
			}
		}
		return nil
	}, resolve: func(err error) {
		if err != nil || s.requests[p.ID].version != r.version {
			return
		}
		s.forget(p.ID)
		if current := s.peer(p.ID); current != nil {
			current.Bindings = slices.DeleteFunc(current.Bindings, func(b engineapi.DeviceBinding) bool {
				return b.State == engineapi.BindingPending && slices.Contains(paths, api.BindingApproval{ID: b.ID, Revision: b.Revision})
			})
		}
	}}
}

// Reopening eligibility does not approve the next invitation. Only an
// authorized, enabled Tailcat path can carry an explicit rearm request.
func lanRestoreAction(peer desktopmodel.Peer) api.Approval {
	if peer.LANRearmID != "" {
		for _, b := range peer.Bindings {
			if b.InstanceID == string(engineapi.BackendTailcat) && b.State == engineapi.BindingAuthorized && b.SyncEnabled {
				return api.Approval{Revision: peer.Revision, LANAction: "rearm", LANRequestID: peer.LANRearmID}
			}
		}
	}
	return api.Approval{}
}

func (s *Session) RearmLAN(id string, revision int64) port.Write {
	peer, ok := s.Peer(id)
	if !ok || peer.Revision != revision || s.recovering || s.requests[id].version != 0 {
		return nil
	}
	approval := lanRestoreAction(peer)
	if approval.LANAction == "" || !approval.Valid() {
		return nil
	}
	client := s.client
	return write{work: func(ctx context.Context) error {
		_, err := client.Approve(ctx, id, approval)
		return err
	}, resolve: func(error) {}}
}
