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
	updates             chan []*Presence
	choice              chan selection
	finished            chan struct{}
	mu                  sync.Mutex
	status, peer, label string
	instance            string
	generation          uint64
	links               []windowLink
}

// Every rescan has its own admission channel. A handshake that started on
// an earlier scan cannot take the new scan's only approval slot.
type scanGate struct {
	*Window
	accept chan incoming
	done   chan struct{}
}

type incoming struct {
	source *Presence
	conn   *landirect.PeerConn
}

type windowLink struct {
	p    *Presence
	mdns *MDNS
}
type selection struct {
	hint     Hint
	endpoint *landirect.PeerEndpoint
	handle   string
}

func NewWindow(network context.Context) *Window {
	until := time.Now().Add(2 * time.Minute)
	ctx, cancel := context.WithDeadline(network, until)
	return &Window{ID: randomName(), until: until, review: ctx, cancel: cancel, instance: randomName(), updates: make(chan []*Presence, 1), choice: make(chan selection, 1), finished: make(chan struct{}), status: "scanning"}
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
	if w.status == "scanning" {
		w.candidates(&s, "")
	}
	return s
}

// Each handle names the exact observation and its listener. Collapse the
// same ephemeral instance across links only. A label is never an identity.
func (w *Window) candidates(s *api.NearbyState, handle string) selection {
	var selected selection
	labels := map[string]bool{Label(w.instance): true}
	seen := make(map[string]int)
	for i, link := range w.links {
		if link.mdns.Instance() == "" || !link.p.Active() {
			continue
		}
		s.Label = Label(w.instance)
		w.label = s.Label
		local := make(map[string]bool)
		for _, h := range link.p.Hints() {
			label := Label(h.Instance)
			if label == "" || h.Instance == w.instance || h.Address == link.mdns.Endpoint {
				continue
			}
			if local[h.Instance] {
				s.Status = "duplicate"
			}
			local[h.Instance] = true
			if other, ok := seen[h.Instance]; ok && other != i {
				continue
			}
			seen[h.Instance] = i
			if labels[label] {
				s.Status = "duplicate"
			} else if s.Status == "scanning" {
				s.Status = "ready"
			}
			labels[label] = true
			id := strconv.FormatUint(w.generation, 10) + "-" + strconv.Itoa(i) + "-" + strconv.FormatUint(h.serial, 10)
			s.Peers = append(s.Peers, api.NearbyPeer{Handle: id, Instance: h.Instance, Label: label})
			if handle == id {
				selected = selection{hint: h, endpoint: link.p.Endpoint, handle: id}
			}
		}
	}
	if s.Status != "ready" {
		selected = selection{}
	}
	slices.SortFunc(s.Peers, func(a, b api.NearbyPeer) int { return cmp.Compare(a.Label, b.Label) })
	return selected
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
	if w.review.Err() != nil || w.status != "scanning" {
		return false
	}
	picked := w.candidates(&api.NearbyState{Status: "scanning"}, handle)
	if picked.endpoint == nil {
		return false
	}
	w.status = "connecting"
	w.choice <- picked
	return true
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

// Refresh replaces the scan snapshot, never an in-flight selection or review.
// The network coordinator is the sole producer.
func (w *Window) Refresh(links []*Presence) {
	select {
	case <-w.updates:
	default:
	}
	w.updates <- links
}

// Run withdraws first contact at readiness but keeps the accepted socket
// alive until the transport has finished serving it.
func (w *Window) Run(presences []*Presence, serve func(context.Context, *landirect.PeerConn, bool, func()) error) {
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
	for w.review.Err() == nil {
		next, again := w.scan(presences, serve, &terminal)
		if !again {
			return
		}
		presences = next
	}
}

func (w *Window) scan(presences []*Presence, serve func(context.Context, *landirect.PeerConn, bool, func()) error, terminal *string) ([]*Presence, bool) {
	gate := &scanGate{Window: w, accept: make(chan incoming), done: make(chan struct{})}
	links := make([]windowLink, 0, len(presences))
	for _, p := range presences {
		if !p.install(gate) {
			continue
		}
		m := &MDNS{Interface: p.mdns.Interface, Endpoint: p.mdns.Endpoint, PairUntil: w.until, pairingInstance: w.instance, logger: p.mdns.logger}
		links = append(links, windowLink{p, m})
	}
	w.mu.Lock()
	w.generation++
	w.links = links
	w.mu.Unlock()
	// Keep announcements live for the initiator's post-proof validation.
	ad, withdraw := context.WithCancel(w.review)
	advertised := w.runSources(ad, func(ctx context.Context, l windowLink) { _ = l.p.Advertise(ctx, l.mdns) })
	defer func() { withdraw(); <-advertised }()
	c, outgoing, next := w.contact(gate.accept, advertised)
	close(gate.done)
	for _, link := range links {
		link.p.window.CompareAndSwap(gate, nil)
	}
	if c == nil {
		return next, next != nil
	}
	if outgoing {
		withdraw()
	}
	defer func() { _ = c.Close() }()
	w.mu.Lock()
	if w.review.Err() != nil || (!outgoing && w.status != "scanning") {
		w.mu.Unlock()
		return nil, false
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
		*terminal = "expired"
	}
	return nil, false
}

// A failed source must not retire any other adapter.
func (w *Window) runSources(ctx context.Context, run func(context.Context, windowLink)) <-chan struct{} {
	done := make(chan struct{})
	var workers sync.WaitGroup
	for _, l := range w.links {
		workers.Go(func() { run(ctx, l) })
	}
	go func() { workers.Wait(); close(done) }()
	return done
}

func (w *Window) contact(accept <-chan incoming, advertised <-chan struct{}) (*landirect.PeerConn, bool, []*Presence) {
	ctx, cancel := context.WithCancel(w.review)
	done := w.runSources(ctx, func(ctx context.Context, l windowLink) { _ = l.p.Run(ctx, l.mdns.browser()) })
	defer func() { cancel(); <-done }()
	for {
		select {
		case links := <-w.updates:
			w.mu.Lock()
			scanning := w.status == "scanning"
			if scanning {
				w.links = nil
				w.label = ""
			}
			w.mu.Unlock()
			if scanning {
				return nil, false, links
			}
		case in := <-accept:
			if in.source.Active() {
				return in.conn, false, nil
			}
			_ = in.conn.Close()
		case picked := <-w.choice:
			c, err := picked.hint.Dial(ctx, picked.endpoint, landirect.PeerAccess{PairUntil: w.until})
			if err != nil {
				return nil, true, nil
			}
			w.mu.Lock()
			current := w.candidates(&api.NearbyState{Status: "scanning"}, picked.handle)
			w.mu.Unlock()
			if current.endpoint != picked.endpoint {
				_ = c.Close()
				return nil, true, nil
			}
			return c, true, nil
		case <-ctx.Done():
			return nil, false, nil
		case <-advertised:
			return nil, false, nil
		case <-done:
			return nil, false, nil
		}
	}
}
