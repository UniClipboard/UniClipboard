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

type Discovery struct {
	port.DiscoveryState
	client     *api.Client
	active     *nearbySession
	generation uint64
	previous   <-chan struct{}
}

func (d *Discovery) Stop() {
	if s := d.active; s != nil {
		s.cancel()
		d.previous = s.done
	}
	d.active = nil
	d.generation++
	d.State = desktopmodel.Nearby{}
}

func (d *Discovery) Close() {
	d.Stop()
	if d.previous != nil {
		select {
		case <-d.previous:
		case <-time.After(4 * time.Second):
		}
	}
}

func (d *Discovery) Start(parent context.Context, post func(func()), refresh func()) {
	client := d.client
	if parent.Err() != nil {
		return
	}
	d.Stop()
	previous := d.previous
	ctx, cancel := context.WithCancel(parent)
	s := &nearbySession{cancel: cancel, done: make(chan struct{}), selectPeer: make(chan string, 1)}
	d.active = s
	d.generation++
	d.State = desktopmodel.Nearby{Status: "scanning"}
	go func() {
		defer close(s.done)
		if previous != nil {
			<-previous
		}
		if ctx.Err() != nil {
			return
		}
		s.run(ctx, client, func(state engineapi.NearbyState) {
			post(func() {
				if d.active == s && ctx.Err() == nil && d.apply(state) {
					refresh()
				}
			})
		})
	}()
}

func (d *Discovery) apply(state engineapi.NearbyState) bool {
	n := &d.State
	n.Status, n.PeerID, n.Label = state.Status, state.PeerID, state.Label
	n.Expires = time.UnixMilli(state.ExpiresAtMS)
	n.Peers, n.Outcome = nil, ""
	switch state.Status {
	case "ready", "scanning", "duplicate":
		n.Peers = state.Peers
	case "review":
		return true
	case "connecting":
		n.Outcome = "connecting"
	case "connected":
		n.Outcome = "ok"
		return true
	case "expired":
		n.Outcome = "expired"
	case "closed":
		n.Outcome = "deny"
	case "denied", "failed":
	default:
		n.Status = "failed"
	}
	return false
}

func (d *Discovery) Reviewing(id string) bool {
	return d.active != nil && d.State.Status == "review" && d.State.PeerID == id
}

func (d *Discovery) Duplicates() bool {
	if d.State.Status == "duplicate" {
		return true
	}
	seen := make(map[string]string, len(d.State.Peers))
	for _, p := range d.State.Peers {
		if prev, ok := seen[p.Label]; ok && prev != p.Instance {
			return true
		}
		seen[p.Label] = p.Instance
	}
	return false
}

func (d *Discovery) Select(p engineapi.NearbyPeer) {
	if d.active == nil || d.State.Status != "ready" || p.Handle == "" || d.Duplicates() || !slices.Contains(d.State.Peers, p) {
		return
	}
	select {
	case d.active.selectPeer <- p.Handle:
		d.State.Status, d.State.Outcome, d.State.SelectedLabel = "connecting", "connecting", p.Label
	default:
	}
}

// Each sheet owns one serial stream of requests. A replacement waits for
// cleanup even if the old open has not returned its window ID yet.
type nearbySession struct {
	cancel     context.CancelFunc
	done       chan struct{}
	selectPeer chan string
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

func (d *Discovery) Bind() port.Discovery {
	return port.Discovery{DiscoveryState: &d.DiscoveryState, DiscoveryActions: d}
}
