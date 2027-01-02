// Package devices owns the device facts and pairing workflows for one
// Desktop session. All projections and write outcomes run on its serial owner.
package devices

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type Session struct {
	port.SessionState
	client     *api.Client
	peers      []desktopmodel.Peer
	channels   []desktopmodel.ExternalChannel
	requests   map[string]request
	reviews    []desktopmodel.DeviceReview
	version    uint64
	generation uint64
	recovering bool

	Pairing   Pairing
	Discovery Discovery
}

// These read-only slices belong to the serial owner. A worker must capture
// the specific IDs and revisions it needs before leaving the owner.
func (s *Session) Peers() []desktopmodel.Peer               { return s.peers }
func (s *Session) Channels() []desktopmodel.ExternalChannel { return s.channels }
func (s *Session) Reviews() []desktopmodel.DeviceReview     { return s.reviews }

func (s *Session) Peer(id string) (desktopmodel.Peer, bool) {
	if p := s.peer(id); p != nil {
		return *p, true
	}
	return desktopmodel.Peer{}, false
}

func (s *Session) peer(id string) *desktopmodel.Peer {
	for i := range s.peers {
		if s.peers[i].ID == id {
			return &s.peers[i]
		}
	}
	return nil
}

func (s *Session) channel(id string) *desktopmodel.ExternalChannel {
	for i := range s.channels {
		if s.channels[i].ID == id {
			return &s.channels[i]
		}
	}
	return nil
}

func (s *Session) BindingOwner(id string) string {
	for _, peer := range s.peers {
		if slices.ContainsFunc(peer.Bindings, func(b engineapi.DeviceBinding) bool { return b.ID == id }) {
			return peer.ID
		}
	}
	return ""
}

func (s *Session) binding(id string) *engineapi.DeviceBinding {
	for _, p := range s.peers {
		for i := range p.Bindings {
			if p.Bindings[i].ID == id {
				return &p.Bindings[i]
			}
		}
	}
	return nil
}

func projectPeer(p api.PeerStatus) desktopmodel.Peer {
	peer := desktopmodel.Peer{
		ID: p.ID, Name: p.Name, UserName: p.UserName, ReportedName: p.ReportedName,
		Fingerprint: p.Fingerprint, Revision: p.Revision, SyncCompatibility: p.SyncCompatibility,
		LANRearmID: p.LANRearmID, Connected: p.Connected, LastSeen: p.LastSeen, Bindings: p.Bindings,
	}
	if p.DeviceInfo != nil {
		normalized := engine.NormalizeDeviceInfo(*p.DeviceInfo)
		peer.DeviceInfo = &normalized
	}
	return peer
}

func projectChannel(p api.PeerStatus) desktopmodel.ExternalChannel {
	return desktopmodel.ExternalChannel{
		ID: p.ID, Name: p.Name, BackendID: p.BackendID, Enabled: p.Enabled,
		AutoApply: p.AutoApply, RemoteRevocation: p.RemoteRevocation,
		Revision: p.Revision, LastSeen: p.LastSeen, LastError: p.LastError,
	}
}

// Recover fences cached reviews and outstanding writes until the metadata
// reader has accepted facts from the replacement service.
func (s *Session) Recover() {
	s.generation++
	s.recovering = true
	s.ClearConnections()
	s.requests = nil
	s.Pairing.ResetInvitation()
	s.Discovery.Stop()
}

func (s *Session) ClearConnections() {
	for index := range s.peers {
		peer := &s.peers[index]
		peer.Connected = false
		for path := range peer.Bindings {
			binding := &peer.Bindings[path]
			binding.Connection = ""
			binding.ConnectionPath = ""
			binding.LatencyMs = 0
			binding.LastCheckedMs = 0
		}
	}
}

// Accept takes ownership of the service reply and returns the ID of a
// completed join. A pending peer or a missing path cannot finish the task.
func (s *Session) Accept(status api.Status, addingPath bool) string {
	s.recovering = false
	s.LocalID, s.LocalName = status.ID, status.Name
	clear(s.peers)
	clear(s.channels)
	s.peers, s.channels = s.peers[:0], s.channels[:0]
	seen := make(map[string]bool, len(status.Peers))
	for _, p := range status.Peers {
		if p.Kind == "external" {
			s.channels = append(s.channels, projectChannel(p))
		} else if p.ID != "" && p.ID != status.ID && !seen[p.ID] {
			seen[p.ID] = true
			s.peers = append(s.peers, projectPeer(p))
		}
	}
	s.acceptRequests(status.Pending)
	join := s.Pairing.Join
	if join == nil || s.requests[join.ID].version != 0 {
		return ""
	}
	p := s.peer(join.ID)
	if p == nil {
		return ""
	}
	if addingPath && s.Pairing.Backend != "" && !slices.ContainsFunc(p.Bindings, func(b engineapi.DeviceBinding) bool {
		return b.InstanceID == s.Pairing.Backend && b.State == engineapi.BindingAuthorized
	}) {
		return ""
	}
	s.Pairing.Close()
	return join.ID
}

// ReadCandidates stays in the shared reader's ordered metadata pass. Only
// visible suggestions cross the boundary, without request or expiry details.
func ReadCandidates(ctx context.Context, client *api.Client) ([]desktopmodel.DeviceCandidate, error) {
	candidates, err := client.Candidates(ctx)
	if err != nil {
		return nil, err
	}
	var visible []desktopmodel.DeviceCandidate
	for _, c := range candidates {
		if !c.Ignored {
			visible = append(visible, desktopmodel.DeviceCandidate{ID: c.ID, Name: c.Name, BackendID: c.BackendID, IntroducedBy: c.IntroducedBy})
		}
	}
	return visible, nil
}

func (s *Session) Refresh(ctx context.Context, id string, post func(func()), done func(error)) {
	client := s.client
	if s.Refreshing || ctx.Err() != nil {
		return
	}
	s.Refreshing, s.RefreshingID = true, id
	go func() {
		work, cancel := context.WithTimeout(ctx, 12*time.Second)
		_, err := client.RefreshDevices(work, id)
		cancel()
		post(func() {
			s.Refreshing, s.RefreshingID = false, ""
			if ctx.Err() == nil {
				done(err)
			}
		})
	}()
}

// Bind installs the service for the three lifetimes on the serial owner.
// Pairing visits and discovery streams can close independently.
func (s *Session) Bind(client *api.Client) port.Session {
	s.client, s.Pairing.client, s.Discovery.client = client, client, client
	return port.Session{SessionState: &s.SessionState, SessionActions: s, Pairing: s.Pairing.Bind(), Discovery: s.Discovery.Bind()}
}
