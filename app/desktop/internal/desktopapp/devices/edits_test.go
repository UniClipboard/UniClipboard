package devices

import (
	"context"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestConnectionRecoveryPreservesGrants(t *testing.T) {
	var session Session
	accept := func() {
		peer := api.PeerStatus{ID: "remote", Connected: true, Bindings: []engineapi.DeviceBinding{{
			ID: "path", State: engineapi.BindingAuthorized, SyncEnabled: true, Connection: "connected",
		}}}
		session.Accept(api.Status{ID: "local", Peers: []api.PeerStatus{
			peer, peer, {ID: "local"}, {ID: "channel", Kind: "external"},
		}}, false)
		if len(session.Peers()) != 1 || len(session.Channels()) != 1 || port.PeerConnection(session.Peers()[0], nil).Connected != 1 {
			t.Fatal("expected one connected remote peer")
		}
	}
	accept()
	for _, invalidate := range []func(){session.ClearConnections, session.Recover} {
		invalidate()
		peer := session.Peers()[0]
		if peer.Connected || port.PeerConnection(peer, nil).Label() != "状态未知" || peer.Bindings[0].ID != "path" {
			t.Fatal("connection invalidation retained stale status or lost authorization")
		}
		accept()
	}
}

func TestPeerEditPublishesConnectionUnlessSuperseded(t *testing.T) {
	for _, newer := range []bool{false, true} {
		s := Session{peers: []desktopmodel.Peer{{ID: "peer", Revision: 1, Connected: true}}}
		w := s.editPeer("peer", 1, func(context.Context) (api.PeerStatus, error) {
			return api.PeerStatus{ID: "peer", Revision: 2, Connected: false}, nil
		})
		finish := s.Begin(w)(t.Context())
		if newer {
			s.peers[0].Revision = 3
		}
		if err := finish(); err != nil {
			t.Fatal(err)
		}
		if p := s.peers[0]; p.Connected != newer || (!newer && p.Revision != 2) || (newer && p.Revision != 3) {
			t.Fatal("stale connection state after device edit")
		}
	}
}

func TestPolicyBatchValidatesAllPathsBeforePreview(t *testing.T) {
	before := engineapi.BindingSyncPolicy{}.Normalized()
	after := before
	after.Images = engineapi.SyncDirectionReceiveOnly
	first := engineapi.DeviceBinding{ID: "a", State: engineapi.BindingAuthorized, SyncEnabled: true, Revision: 3, Policy: before}
	second := first
	second.ID = "b"
	changes := []port.PolicyEdit{
		{PeerID: "left", ID: "a", Revision: 3, Policy: after},
		{PeerID: "right", ID: "b", Revision: 3, Policy: after},
	}
	for _, tc := range []struct {
		name   string
		change func(*engineapi.DeviceBinding)
	}{
		{"missing", func(b *engineapi.DeviceBinding) { b.ID = "replacement" }},
		{"pending", func(b *engineapi.DeviceBinding) { b.State = engineapi.BindingPending }},
		{"paused", func(b *engineapi.DeviceBinding) { b.SyncEnabled = false }},
		{"stale", func(b *engineapi.DeviceBinding) { b.Revision++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := second
			tc.change(&other)
			s := Session{peers: []desktopmodel.Peer{
				{ID: "left", Bindings: []engineapi.DeviceBinding{first}},
				{ID: "right", Bindings: []engineapi.DeviceBinding{other}},
			}}
			if s.EditPolicies(changes) != nil || s.binding("a").Policy != before || s.peers[1].Bindings[0].Policy != before {
				t.Fatal("an invalid second path must prevent the whole preview and write")
			}
		})
	}
	s := Session{peers: []desktopmodel.Peer{
		{ID: "left", Bindings: []engineapi.DeviceBinding{first, second}},
		{ID: "right"},
	}}
	if s.EditPolicies(changes) != nil || s.binding("a").Policy != before || s.binding("b").Policy != before {
		t.Fatal("a path that now belongs to a different peer must invalidate the selection")
	}
	s.peers[0].Bindings = s.peers[0].Bindings[:1]
	s.peers[1].Bindings = []engineapi.DeviceBinding{second}
	write := s.EditPolicies(changes)
	if write == nil || s.binding("a").Policy != after || s.binding("b").Policy != after {
		t.Fatal("expected both previews before admission")
	}
	s.binding("b").Revision++
	s.binding("b").Policy.Text = engineapi.SyncDirectionSendOnly
	write.Cancel()
	if s.binding("a").Policy != before || s.binding("b").Policy.Text != engineapi.SyncDirectionSendOnly {
		t.Fatal("queue refusal must roll back only paths still at the edited revision")
	}
}
