package engine

import (
	"context"
	"errors"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

// nearbyRuntime is guarded by the runtime lock. Windows rotate independently
// of the network generation shared by established, authorized sessions.
type nearbyRuntime struct {
	network     context.Context
	retire      context.CancelFunc
	window      *discovery.Window
	presence    []*discovery.Presence
	refresh     bool
	changed     chan struct{}
	pairingLink func() bool
}

func (n *nearbyRuntime) reset() bool {
	if n.retire == nil {
		return false
	}
	n.retire()
	*n = nearbyRuntime{pairingLink: n.pairingLink}
	return true
}

func (n *nearbyRuntime) hasPairingLink() bool {
	if n.pairingLink != nil {
		return n.pairingLink()
	}
	_, _, err := landirect.PairingLink()
	return err == nil
}

func (e *Engine) openNearbyLocked(window, handle string) (api.NearbyState, error) {
	if window != "" || handle != "" {
		return api.NearbyState{}, fault.New(api.CodeInvalidArgument, "unexpected selection")
	}
	s := e.pol.Settings.Sync
	if !e.rt.Active() || !e.rt.NetworkUp() || !s.Enabled || !syncpolicy.LanListenerEnabled(s) {
		return api.NearbyState{}, fault.New(api.CodeInvalidState, "LAN pairing is inactive")
	}
	n := &e.nearby
	if n.window != nil {
		n.window.Close()
	}
	if n.presence == nil && !n.hasPairingLink() {
		w := discovery.NewWindow(e.rt.Run())
		w.Deny()
		n.window = w
		return w.State(), nil
	}
	e.startNearbyLocked()
	w := discovery.NewWindow(n.network)
	n.window = w
	n.wake()
	return w.State(), nil
}

// Nearby opens, reads, selects from or closes the current pairing window.
// Selection starts identity proof only. Both users must still call DecideLAN.
func (e *Engine) Nearby(ctx context.Context, req api.NearbyRequest) (api.NearbyState, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (api.NearbyState, error) {
		e.rt.Lock()
		defer e.rt.Unlock()
		if req.Action == "open" {
			return e.openNearbyLocked(req.Window, req.Handle)
		}
		n := &e.nearby
		if req.Action != "select" && req.Handle != "" {
			return api.NearbyState{}, fault.New(api.CodeInvalidArgument, "unexpected selection")
		}
		if n.window == nil || req.Window != n.window.ID {
			return api.NearbyState{}, fault.New(api.CodeConflict, "pairing window changed")
		}
		switch req.Action {
		case "select":
			if !syncpolicy.OutboundLanDirect(e.pol.Settings.Sync) || !n.window.Select(req.Handle) {
				return api.NearbyState{}, fault.New(api.CodeConflict, "nearby selection unavailable")
			}
		case "close":
			n.window.Close()
		case "status":
		default:
			return api.NearbyState{}, fault.New(api.CodeInvalidArgument, "unknown nearby action")
		}
		return n.window.State(), nil
	})
}

func (e *Engine) runNearby(network context.Context, p []*discovery.Presence, w *discovery.Window) {
	w.Run(p, func(review context.Context, c *landirect.PeerConn, outgoing bool, ready func()) error {
		session, err := e.dev.NegotiateLAN(review, c, outgoing)
		if err != nil || review.Err() != nil {
			return err
		}
		e.serveNearby(network, session, ready)
		return nil
	})
}

func (n *nearbyRuntime) wake() {
	select {
	case n.changed <- struct{}{}:
	default:
	}
}

func (e *Engine) reconcileNearby() {
	e.rt.Lock()
	defer e.rt.Unlock()
	e.startNearbyLocked()
}

func (e *Engine) startNearbyLocked() {
	defer e.dev.SignalInvitesLocked()
	n := &e.nearby
	settings := e.pol.Settings.Sync
	if !e.rt.Active() || !e.rt.NetworkUp() || !settings.Enabled || !syncpolicy.LanListenerEnabled(settings) {
		n.reset()
		return
	}
	if n.network == nil {
		n.network, n.retire = context.WithCancel(e.rt.Run())
		n.changed = make(chan struct{}, 1)
		network, changed := n.network, n.changed
		e.rt.Workers.Go(func() { e.maintainNearby(network, changed) })
		return
	}
	n.wake()
}

// Keep the network lifetime separate from temporary changes in discovery
// demand. A WAN-only notification must not invalidate a healthy LAN session.
func (e *Engine) networkChangedLocked() bool {
	n := &e.nearby
	if len(n.presence) > 0 {
		links := landirect.PairingLinks()
		remaining := 0
		for _, p := range n.presence {
			if p.Active() && slices.Contains(links, p.Interface) {
				p.RetryDiscovery()
				remaining++
			}
		}
		if remaining == len(n.presence) && remaining == len(links) {
			return true
		}
		if remaining > 0 {
			// Reconcile changes without canceling sessions on unchanged links.
			for _, p := range n.presence {
				if !slices.Contains(links, p.Interface) {
					p.Close()
				}
			}
			n.refresh = true
			n.wake()
			return true
		}
	}
	e.dev.ResetInvitesLocked()
	active := len(n.presence) > 0 || n.window != nil
	n.reset()
	e.startNearbyLocked()
	return active
}

// One worker owns the set of links. Publish immutable snapshots for each
// window, and keep each authorized listener alive across browser restarts.
func (e *Engine) maintainNearby(ctx context.Context, changed <-chan struct{}) {
	var links []*discovery.Presence
	var stopAd func()
	var listenRetry discovery.Backoff
	defer func() {
		if stopAd != nil {
			stopAd()
		}
		for _, p := range links {
			p.Close()
		}
	}()
	for ctx.Err() == nil {
		access := e.dev.RecognitionAccess()
		window, outbound, active := e.nearbyDemand(ctx, changed, len(access.Recognize) > 0)
		if !active {
			return
		}
		if window == nil && len(access.Recognize) == 0 {
			continue
		}
		e.rt.Lock()
		refresh := e.nearby.refresh
		if ctx.Err() == nil {
			e.nearby.refresh = false
		}
		e.rt.Unlock()
		if window != nil || refresh || len(links) == 0 {
			if stopAd != nil {
				stopAd()
				stopAd = nil
			}
			var err error
			links, err = e.listenNearby(ctx, links)
			if len(links) == 0 {
				if window != nil {
					window.Deny()
				}
				listenRetry.Wait(ctx, changed, err)
				continue
			}
		}
		for _, p := range links {
			p.SetAccess(access)
		}
		if window != nil {
			nodes := links
			e.rt.Workers.Go(func() { e.runNearby(ctx, nodes, window) })
			for window.Open() {
				select {
				case <-ctx.Done():
					return
				case <-window.Done():
				case <-changed:
					e.rt.Lock()
					rebuild := e.nearby.refresh && ctx.Err() == nil
					if rebuild {
						e.nearby.refresh = false
					}
					e.rt.Unlock()
					if rebuild {
						links, _ = e.listenNearby(ctx, links)
						for _, p := range links {
							p.SetAccess(access)
						}
						window.Refresh(links)
					}
				}
			}
			continue
		}
		if stopAd == nil {
			stopAd = runOnLinks(ctx, links, (*discovery.Presence).AdvertiseAuthorized)
		}
		e.awaitDemand(ctx, changed, links, access, outbound)
	}
}

func runOnLinks(ctx context.Context, links []*discovery.Presence, run func(*discovery.Presence, context.Context)) func() {
	stops := make([]func(), 0, len(links))
	for _, p := range links {
		stops = append(stops, runSource(ctx, func(active context.Context) { run(p, active) }))
	}
	return func() {
		for _, stop := range stops {
			stop()
		}
	}
}

func (e *Engine) nearbyDemand(ctx context.Context, changed <-chan struct{}, authorized bool) (*discovery.Window, bool, bool) {
	e.rt.Lock()
	defer e.rt.Unlock()
	if ctx.Err() != nil {
		return nil, false, false
	}
	w := e.nearby.window
	if w != nil && !w.Open() {
		w = nil
	}
	if w == nil && !authorized {
		// An approval may have been published since reading the database.
		select {
		case <-changed:
			return nil, false, true
		default:
		}
		closed := e.nearby.window
		e.nearby.reset()
		e.nearby.window = closed
		return nil, false, false
	}
	return w, syncpolicy.OutboundLanDirect(e.pol.Settings.Sync), true
}

func (e *Engine) listenNearby(ctx context.Context, previous []*discovery.Presence) ([]*discovery.Presence, error) {
	// Network notifications can arrive while binding outside the runtime
	// lock. Never publish a listener from a superseded interface snapshot.
	for ctx.Err() == nil {
		e.rt.Lock()
		generation := e.rt.NetworkGeneration()
		e.rt.Unlock()
		links, err := e.bindNearby(ctx, previous)
		e.rt.Lock()
		current := ctx.Err() == nil && generation == e.rt.NetworkGeneration()
		if current {
			e.nearby.presence = links
		}
		e.rt.Unlock()
		if current {
			return links, err
		}
		for _, p := range links {
			if !slices.Contains(previous, p) {
				p.Close()
			}
		}
	}
	return nil, ctx.Err()
}

func (e *Engine) bindNearby(ctx context.Context, previous []*discovery.Presence) ([]*discovery.Presence, error) {
	available := landirect.PairingLinks()
	keep := make(map[landirect.PairingInterface]*discovery.Presence)
	for _, p := range previous {
		if slices.Contains(available, p.Interface) && p.Active() {
			keep[p.Interface] = p
		} else {
			p.Close()
		}
	}
	var links []*discovery.Presence
	failure := landirect.ErrEndpointUnavailable
	for _, nic := range available {
		if p := keep[nic]; p != nil {
			links = append(links, p)
			continue
		}
		p, err := discovery.Listen(ctx, e.ident, e.obs.Logger(), nic)
		if err != nil {
			failure = err
			continue
		}
		p.Serve(func(c *landirect.PeerConn) {
			if !e.rt.AdmitWorkers(1) {
				return
			}
			defer e.rt.Workers.Done()
			e.resumeNearby(ctx, c, false)
		})
		links = append(links, p)
	}
	if len(links) > 0 {
		return links, nil
	}
	return nil, failure
}

func (e *Engine) awaitDemand(ctx context.Context, changed <-chan struct{}, links []*discovery.Presence, access landirect.PeerAccess, outbound bool) {
	pending := landirect.PeerAccess{}
	if outbound {
		for _, rel := range access.Recognize {
			if !e.deliv.Nearby.Connected(identity.DeviceID(rel.Public)) {
				pending.Recognize = append(pending.Recognize, rel)
			}
		}
	}
	if len(pending.Recognize) > 0 {
		stop := runOnLinks(ctx, links, func(p *discovery.Presence, run context.Context) {
			e.reconnectNearby(ctx, run, p, pending)
		})
		defer stop()
	}
	select {
	case <-ctx.Done():
	case <-changed:
	}
}

func runSource(ctx context.Context, run func(context.Context)) func() {
	active, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); run(active) }()
	return func() { cancel(); <-done }
}

func (e *Engine) reconnectNearby(network, ctx context.Context, p *discovery.Presence, access landirect.PeerAccess) {
	for _, rel := range access.Recognize {
		peer := identity.DeviceID(rel.Public)
		if _, ok := p.Recent(peer); !ok {
			continue
		}
		finish := e.deliv.Nearby.BeginSetup(peer)
		if finish == nil {
			continue
		}
		setup, cancel := context.WithTimeout(ctx, landirect.DialTimeout)
		session, err := e.dev.ReconnectRecent(setup, p.Link, p.Endpoint, peer)
		cancel()
		if err == nil {
			e.rt.Workers.Go(func() {
				defer finish(true)
				e.serveNearby(network, session, func() { finish(false) })
			})
			return
		}
		_, valid := p.Recent(peer)
		finish(!valid || errors.Is(err, landirect.ErrPeerProof) || network.Err() != nil)
	}
	stop := runSource(ctx, p.Browse)
	defer stop()
	c, err := p.Reconnect(ctx, p.Endpoint, access)
	if err != nil {
		return
	}
	e.rt.Workers.Go(func() {
		defer func() { _ = c.Close() }()
		e.resumeNearby(network, c, true)
	})
}

func (e *Engine) resumeNearby(ctx context.Context, c *landirect.PeerConn, outgoing bool) {
	if ctx.Err() != nil {
		return
	}
	session, err := e.dev.LANReady(c, outgoing)
	if err == nil {
		e.serveNearby(ctx, session, nil)
	} else if outgoing {
		e.nearbyChanged(ctx)
	}
}

func (e *Engine) nearbyChanged(ctx context.Context) {
	e.rt.Lock()
	if ctx.Err() == nil {
		e.nearby.wake()
	}
	e.ev.Publish(nil, api.EventDevices)
	e.rt.Unlock()
}

func (e *Engine) serveNearby(ctx context.Context, session *devices.LANSession, ready func()) {
	_ = e.deliv.ServeNearby(ctx, session, func() {
		if ready != nil {
			ready()
		}
		e.nearbyChanged(ctx)
	})
	e.nearbyChanged(ctx)
}

// A committed LAN session outlives the adapter lease that presented the review.
func (e *Engine) serveInvite(session *devices.LANSession) {
	e.rt.Lock()
	network := e.nearby.network
	e.rt.Unlock()
	if network != nil && network.Err() == nil && session.Current() {
		e.serveNearby(network, session, nil)
	}
}
