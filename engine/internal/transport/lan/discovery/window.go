package discovery

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Window owns one foreground first-contact attempt. Its deadline bounds
// discovery and consent. An admitted session follows the network lifetime.
type Window struct {
	ID                  string
	until               time.Time
	review              context.Context
	cancel              context.CancelFunc
	choice              chan Hint
	mu                  sync.Mutex
	status, peer, label string
	link                *Link
	mdns                *MDNS
}

func NewWindow(network context.Context) *Window {
	until := time.Now().Add(2 * time.Minute)
	ctx, cancel := context.WithDeadline(network, until)
	return &Window{ID: randomName(), until: until, review: ctx, cancel: cancel, choice: make(chan Hint, 1), status: "scanning"}
}

func (w *Window) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status != "connected" {
		w.status = "closed"
	}
	w.cancel()
}

func (w *Window) stateLocked() api.NearbyState {
	s := api.NearbyState{Window: w.ID, Status: w.status, PeerID: w.peer, Label: w.label, ExpiresAtMS: w.until.UnixMilli(), Peers: []api.NearbyPeer{}}
	if s.Status != "connected" && s.Status != "closed" && !time.Now().Before(w.until) {
		s.Status = "expired"
		return s
	}
	if w.status != "scanning" || w.mdns == nil {
		return s
	}
	own := w.mdns.Instance()
	if own == "" {
		return s
	}
	w.label = Label(own)
	s.Label = w.label
	seen := map[string]bool{s.Label: true}
	for _, h := range w.link.Hints() {
		label := Label(h.Instance)
		if label == "" || h.Instance == own || h.Address == w.mdns.Endpoint {
			continue
		}
		if seen[label] {
			s.Status = "duplicate"
		} else if s.Status == "scanning" {
			s.Status = "ready"
		}
		seen[label] = true
		s.Peers = append(s.Peers, api.NearbyPeer{Handle: strconv.FormatUint(h.serial, 10), Instance: h.Instance, Label: label})
	}
	slices.SortFunc(s.Peers, func(a, b api.NearbyPeer) int {
		return cmp.Compare(a.Label, b.Label)
	})
	return s
}

func (w *Window) State() api.NearbyState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stateLocked()
}

// Select rechecks the exact observation and rejects an ambiguous display.
// Hint.Dial checks the selection again before and after the identity proof.
func (w *Window) Select(handle string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.stateLocked()
	if w.review.Err() != nil || s.Status != "ready" {
		return false
	}
	for _, p := range s.Peers {
		if p.Handle != handle {
			continue
		}
		for _, h := range w.link.Hints() {
			if strconv.FormatUint(h.serial, 10) == handle && h.Instance == p.Instance {
				w.status = "connecting"
				w.choice <- h
				return true
			}
		}
	}
	return false
}

// Run keeps the accept callback alive until the authenticated session
// returns. Closing the window after readiness leaves that session intact.
func (w *Window) Run(network context.Context, local *identity.Identity, serve func(context.Context, *landirect.PeerConn, bool, func())) {
	ctx, stop := context.WithCancel(network)
	defer stop()
	defer w.cancel()
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.status == "closed" {
			return
		}
		if w.status == "scanning" {
			w.status = "denied"
		} else {
			w.status = "failed"
		}
	}()
	iface, prefix, err := landirect.PairingLink()
	if err != nil || w.review.Err() != nil {
		return
	}
	ep, err := landirect.NewPeerEndpointOn(ctx, local, prefix.Addr())
	if err != nil {
		return
	}
	defer func() { _ = ep.Close() }()
	addr, err := netip.ParseAddrPort(ep.Addrs()[0])
	if err != nil {
		return
	}
	m := &MDNS{Interface: iface, Endpoint: addr, PairUntil: w.until}
	link := New(ctx, prefix)
	w.mu.Lock()
	w.link, w.mdns = link, m
	w.mu.Unlock()
	accept := make(chan *landirect.PeerConn)
	access := func() landirect.PeerAccess {
		if w.review.Err() != nil {
			return landirect.PeerAccess{}
		}
		return landirect.PeerAccess{PairUntil: w.until}
	}
	ep.Serve(access, func(c *landirect.PeerConn) {
		if !link.Attach(c) {
			return
		}
		select {
		case accept <- c:
			<-ctx.Done()
		case <-w.review.Done():
		case <-ctx.Done():
		}
	})
	// The responder has sent its signature, but the initiator may still
	// be verifying it. Keep the selected observation live through review.
	// A goodbye here invalidates the initiator's mandatory post-proof check.
	ad, withdraw := context.WithCancel(w.review)
	advertised := make(chan struct{})
	go func() { defer close(advertised); _ = link.Advertise(ad, m) }()
	defer func() { withdraw(); <-advertised }()
	c, outgoing := w.contact(link, m, ep, accept, advertised)
	if c == nil {
		return
	}
	if outgoing {
		withdraw()
	}
	defer func() { _ = c.Close() }()
	ep.StopAccepting()
	w.mu.Lock()
	if w.review.Err() != nil || (!outgoing && w.status != "scanning") {
		w.mu.Unlock()
		return
	}
	w.peer = identity.DeviceID(c.Key)
	w.status = "review"
	w.mu.Unlock()
	serve(w.review, c, outgoing, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.review.Err() != nil {
			stop()
			return
		}
		w.status = "connected"
		w.cancel()
	})
}

func (w *Window) contact(link *Link, m *MDNS, ep *landirect.PeerEndpoint, accept <-chan *landirect.PeerConn, advertised <-chan struct{}) (*landirect.PeerConn, bool) {
	ctx, cancel := context.WithCancel(w.review)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	var browser Source = m
	if landirect.HasNativeBrowser() {
		browser = Native{Interface: m.Interface.Name}
	}
	go func() { defer close(done); _ = link.Run(ctx, browser) }()
	select {
	case c := <-accept:
		return c, false
	case h := <-w.choice:
		c, _ := h.Dial(ctx, ep, landirect.PeerAccess{PairUntil: w.until})
		return c, true
	case <-ctx.Done():
	case <-advertised:
	case <-done:
	}
	return nil, false
}
