package discovery

import (
	"cmp"
	"context"
	"errors"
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
	accept              chan *landirect.PeerConn
	finished            chan struct{}
	mu                  sync.Mutex
	status, peer, label string
	link                *Link
	mdns                *MDNS
}

func NewWindow(network context.Context) *Window {
	until := time.Now().Add(2 * time.Minute)
	ctx, cancel := context.WithDeadline(network, until)
	return &Window{ID: randomName(), until: until, review: ctx, cancel: cancel, choice: make(chan Hint, 1), accept: make(chan *landirect.PeerConn), finished: make(chan struct{}), status: "scanning"}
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

func (w *Window) Open() bool { return w.review.Err() == nil }

func (w *Window) Done() <-chan struct{} { return w.review.Done() }

func (w *Window) Deny() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == "scanning" {
		w.status = "denied"
	}
	w.cancel()
}

// Run withdraws first contact at readiness but keeps the accepted socket
// alive until the transport has finished serving it.
func (w *Window) Run(p *Presence, serve func(context.Context, *landirect.PeerConn, bool, func()) error) {
	terminal := "failed"
	defer close(w.finished)
	defer w.cancel()
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.status == "scanning" {
			w.status = "denied"
		} else if w.status != "closed" && w.status != "connected" {
			w.status = terminal
		}
	}()
	if w.review.Err() != nil {
		return
	}
	link, ep := p.Link, p.Endpoint
	m := &MDNS{Interface: p.mdns.Interface, Endpoint: p.mdns.Endpoint, PairUntil: w.until, logger: p.mdns.logger}
	w.mu.Lock()
	w.link, w.mdns = link, m
	w.mu.Unlock()
	p.window.Store(w)
	defer p.window.CompareAndSwap(w, nil)
	// The responder has sent its signature, but the initiator may still
	// be verifying it. Keep the selected observation live through review.
	// A goodbye here invalidates the initiator's mandatory post-proof check.
	ad, withdraw := context.WithCancel(w.review)
	advertised := make(chan struct{})
	go func() { defer close(advertised); _ = link.Advertise(ad, m) }()
	defer func() { withdraw(); <-advertised }()
	c, outgoing := w.contact(link, m, ep, w.accept, advertised)
	if c == nil {
		return
	}
	if outgoing {
		withdraw()
	}
	defer func() { _ = c.Close() }()
	p.window.CompareAndSwap(w, nil)
	w.mu.Lock()
	if w.review.Err() != nil || (!outgoing && w.status != "scanning") {
		w.mu.Unlock()
		return
	}
	w.peer = identity.DeviceID(c.Key)
	w.status = "review"
	w.mu.Unlock()
	err := serve(w.review, c, outgoing, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.review.Err() != nil {
			_ = c.Close()
			return
		}
		w.status = "connected"
		w.cancel()
	})
	if errors.Is(err, context.DeadlineExceeded) {
		terminal = "expired"
	}
}

func (w *Window) contact(link *Link, m *MDNS, ep *landirect.PeerEndpoint, accept <-chan *landirect.PeerConn, advertised <-chan struct{}) (*landirect.PeerConn, bool) {
	ctx, cancel := context.WithCancel(w.review)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	browser := m.browser()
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
