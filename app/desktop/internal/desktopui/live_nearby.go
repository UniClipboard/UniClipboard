package desktopui

import (
	"context"
	"reflect"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Each sheet owns one serial stream of requests. A replacement waits for
// cleanup even if the old open has not returned its window ID yet.
type nearbySession struct {
	cancel     context.CancelFunc
	done       chan struct{}
	selectPeer chan string
}

func (d *viewState) stopNearby() {
	if s := d.nearby.session; s != nil {
		s.cancel()
		d.nearby = nearbyPairingState{previous: s.done}
	}
}

func (d *viewState) startNearby() {
	d.stopNearby()
	l := d.live
	if l.ctx.Err() != nil {
		return
	}
	previous := d.nearby.previous
	ctx, cancel := context.WithCancel(l.ctx)
	s := &nearbySession{cancel: cancel, done: make(chan struct{}), selectPeer: make(chan string, 1)}
	d.nearby = nearbyPairingState{session: s, status: "scanning"}
	go func() {
		defer close(s.done)
		if previous != nil {
			<-previous
		}
		if ctx.Err() != nil {
			return
		}
		s.run(ctx, l.client, func(state engineapi.NearbyState) {
			select {
			case <-ctx.Done():
			case l.results <- func() {
				if d.nearby.session == s && ctx.Err() == nil && d.deviceTask == "nearby" {
					d.applyNearby(state)
				}
			}:
				l.wake()
			}
		})
	}()
}

func nearbyCall(ctx context.Context, c *api.Client, req engineapi.NearbyRequest) (engineapi.NearbyState, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return c.Nearby(ctx, req)
}

func (s *nearbySession) run(ctx context.Context, c *api.Client, publish func(engineapi.NearbyState)) {
	cleanup := context.WithoutCancel(ctx)
	state, err := nearbyCall(cleanup, c, engineapi.NearbyRequest{Action: "open"})
	if err != nil || state.Window == "" {
		publish(engineapi.NearbyState{Status: "failed"})
		return
	}
	window := state.Window
	defer func() { _, _ = nearbyCall(cleanup, c, engineapi.NearbyRequest{Action: "close", Window: window}) }()
	var last engineapi.NearbyState
	for ctx.Err() == nil {
		if err != nil || state.Window != window {
			publish(engineapi.NearbyState{Status: "failed"})
			return
		}
		if !reflect.DeepEqual(state, last) {
			publish(state)
			last = state
		}
		switch state.Status {
		case "scanning", "ready", "duplicate", "connecting", "review":
		default:
			return
		}
		req := engineapi.NearbyRequest{Window: window, Action: "status"}
		select {
		case <-ctx.Done():
			return
		case handle := <-s.selectPeer:
			if state.Status == "ready" {
				req.Action, req.Handle = "select", handle
			}
		case <-time.After(750 * time.Millisecond):
		}
		state, err = nearbyCall(ctx, c, req)
	}
}

func (d *viewState) applyNearby(state engineapi.NearbyState) {
	n := &d.nearby
	n.status, n.peerID, n.localLabel = state.Status, state.PeerID, state.Label
	n.expiresAt = time.UnixMilli(state.ExpiresAtMS)
	n.peers = nil
	n.outcome = ""
	switch state.Status {
	case "ready", "scanning", "duplicate":
		for _, p := range state.Peers {
			n.peers = append(n.peers, nearbyPeer{handle: p.Handle, instance: p.Instance, label: p.Label})
		}
	case "review":
		d.live.metadata.Request(refresh.Devices | refresh.Candidates)
	case "connecting":
		n.outcome = "connecting"
	case "connected":
		n.outcome = "ok"
		d.live.metadata.Request(refresh.Devices | refresh.Candidates)
	case "expired":
		n.outcome = "expired"
	case "closed":
		n.outcome = "deny"
	case "denied", "failed":
	default:
		n.status = "failed"
	}
}

// DismissNearby closes a foreground-only pairing window when the host hides.
func (s *Desktop) DismissNearby() {
	if s.d.deviceTask == "nearby" {
		s.d.setDeviceTask("")
	}
}

func (d *viewState) applyNearbyDecision(p pendingDevice, a api.Approval) {
	if a.LANAction != "allow" {
		d.stopNearby()
		d.nearby.outcome = "deny"
	} else {
		if current := d.live.pending[p.id]; current.LANRequestID == a.LANRequestID {
			current.LANRequestSent = true
			d.live.pending[p.id] = current
		}
	}
	d.nearby.outcomePeer = p.name
}
