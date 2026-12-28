// Package discovery tracks untrusted LAN endpoint hints. Each Link belongs to
// exactly one interface generation. Replacing the link retires all callbacks.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

const (
	maxObservations = 64
	maxLifetime     = 2 * time.Minute
)

// Source stops publishing when its context ends. Handles are local to one run.
type Source interface {
	Run(context.Context, func(Event)) error
}

// Event replaces the previous observation for Handle. A withdrawal needs only Handle.
type Event struct {
	Handle     string
	Address    netip.AddrPort
	Expires    time.Time
	ExpectedID string
	Instance   string
	Withdraw   bool
}

type key struct {
	source uint64
	handle string
}

type observation struct {
	Event
	serial   uint64
	binding  string
	revision uint64
	ctx      context.Context
}

// Link uses a bounded observation table. Expiry is checked on every read and
// write, without a goroutine or timer per observation.
type Link struct {
	logger   *slog.Logger
	attempts *rate.Limiter
	scanning bool
	ctx      context.Context
	prefix   netip.Prefix
	mu       sync.Mutex
	next     uint64
	hints    map[key]observation
	busy     map[netip.AddrPort]bool
	changed  chan struct{}
}

func New(ctx context.Context, prefix netip.Prefix) *Link {
	return &Link{attempts: rate.NewLimiter(2, 2), ctx: ctx, prefix: prefix, hints: make(map[key]observation), busy: make(map[netip.AddrPort]bool), changed: make(chan struct{}, 1)}
}

func (l *Link) Changed() <-chan struct{} { return l.changed }

func (l *Link) notify() {
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// Run ties callbacks to both the source and the network lifetime.
func (l *Link) Run(parent context.Context, source Source) error {
	ctx, cancel := context.WithCancel(l.ctx)
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	l.mu.Lock()
	l.next++
	id := l.next
	l.mu.Unlock()
	defer func() {
		cancel()
		l.mu.Lock()
		l.prune(time.Now())
		l.mu.Unlock()
		l.notify()
	}()
	if parent.Err() != nil {
		return parent.Err()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return source.Run(ctx, func(e Event) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if ctx.Err() != nil || parent.Err() != nil || e.Handle == "" || len(e.Handle) > 255 {
			return
		}
		l.update(ctx, key{id, e.Handle}, e)
	})
}

func (l *Link) prune(now time.Time) {
	for k, o := range l.hints {
		if o.ctx.Err() != nil || k.source != 0 && !o.Expires.After(now) {
			delete(l.hints, k)
		}
	}
}

func (l *Link) update(ctx context.Context, k key, e Event) {
	now := time.Now()
	l.prune(now)
	old, exists := l.hints[k]
	if exists {
		delete(l.hints, k)
		defer l.notify()
	}
	if e.Withdraw || len(l.hints) >= maxObservations || !e.Expires.After(now) ||
		!landirect.DirectLANPeer(l.prefix, e.Address) || len(e.Instance) > 63 || len(e.ExpectedID) > 26 {
		return
	}
	if e.Expires.Sub(now) > maxLifetime {
		e.Expires = now.Add(maxLifetime)
	}
	if !exists || old.Address != e.Address || old.ExpectedID != e.ExpectedID || old.Instance != e.Instance {
		l.next++
		old.serial = l.next
	}
	l.hints[k] = observation{Event: e, serial: old.serial, ctx: ctx}
	if !exists {
		l.notify()
	}
}

// Hint is a revocable selection, not a credential. Its serial cannot survive
// withdrawal and reuse of the same source handle.
type Hint struct {
	Event
	link   *Link
	key    key
	serial uint64
}

// Hints exposes one selectable observation per endpoint. Prefer a visible
// pairing instance. Keep all other source constraints for proof validation.
func (l *Link) Hints() []Hint {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(time.Now())
	out := make([]Hint, 0, len(l.hints))
	index := make(map[netip.AddrPort]int, len(l.hints))
	for k, o := range l.hints {
		if k.source == 0 {
			continue
		}
		next := Hint{o.Event, l, k, o.serial}
		if i, ok := index[o.Address]; ok {
			if next.priority() > out[i].priority() || (next.priority() == out[i].priority() && next.serial < out[i].serial) {
				out[i] = next
			}
			continue
		}
		index[o.Address] = len(out)
		out = append(out, next)
	}
	return out
}

func (h Hint) priority() int {
	if h.Instance != "" {
		return 2
	}
	if h.ExpectedID != "" {
		return 1
	}
	return 0
}

// Label is display-only. Selection always uses the original revocable Hint.
func Label(instance string) string {
	if len(instance) != 32 {
		return ""
	}
	n, err := strconv.ParseUint(instance[:8], 16, 32)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%04d", n%10000)
}

func (h Hint) unambiguous() bool {
	label := Label(h.Instance)
	if label == "" {
		return false
	}
	for _, o := range h.link.hints {
		if Label(o.Instance) == label && (o.Instance != h.Instance || o.Address != h.Address) {
			return false
		}
	}
	return true
}

func (h Hint) valid(first bool) bool {
	l := h.link
	l.prune(time.Now())
	o, ok := l.hints[h.key]
	return ok && (!first || h.unambiguous()) && o.serial == h.serial && o.Address == h.Address && o.ExpectedID == h.ExpectedID && o.Instance == h.Instance
}

// Keep first contact tied to the exact selection. A paired peer can also
// finish through another observation already present when proof began.
func (h Hint) covered(first bool, started uint64) bool {
	if h.valid(first) {
		return true
	}
	if first || h.key.source == 0 {
		return false
	}
	for k, o := range h.link.hints {
		if k.source != 0 && o.Address == h.Address && o.serial <= started {
			return true
		}
	}
	return false
}

// Dial serializes attempts for an endpoint. Check the original pin even
// if its source disappears while another source covers the same endpoint.
func (h Hint) Dial(ctx context.Context, ep *landirect.PeerEndpoint, access landirect.PeerAccess) (*landirect.PeerConn, error) {
	l := h.link
	if l == nil {
		return nil, landirect.ErrUnreachable
	}
	l.mu.Lock()
	first := len(access.Trusted) == 0 && access.Recognize == nil
	if !h.valid(first) || !h.accepts("") || l.busy[h.Address] || len(l.busy) >= 2 {
		l.mu.Unlock()
		return nil, landirect.ErrUnreachable
	}
	started := l.next
	l.busy[h.Address] = true
	l.mu.Unlock()
	dial, cancel := context.WithTimeout(ctx, landirect.DialTimeout)
	defer cancel()
	stop := context.AfterFunc(l.ctx, cancel)
	defer stop()
	access.Local = l.prefix.Addr()
	c, err := ep.Dial(dial, []string{h.Address.String()}, access)
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.busy, h.Address)
	if err == nil {
		id := identity.DeviceID(c.Key)
		if !h.covered(first, started) || (h.ExpectedID != "" && id != h.ExpectedID) || !h.accepts(id) {
			_ = c.Close()
			err = landirect.ErrPeerProof
		}
	}
	if err != nil {
		reason := "dial_failed"
		if errors.Is(err, landirect.ErrPeerProof) {
			reason = "proof_failed"
		}
		l.trace(ctx, "reconnect", reason)
		if h.key.source == 0 && ctx.Err() == nil && errors.Is(err, landirect.ErrPeerProof) && l.hints[h.key].serial == h.serial {
			delete(l.hints, h.key)
		}
		return nil, err
	}
	if !l.Attach(c) {
		_ = c.Close()
		return nil, landirect.ErrUnreachable
	}
	return c, nil
}

// CommitOnLink serializes the final approval check and local transaction
// with interface retirement. Explicit pairing sockets have no discovery link.
func CommitOnLink(c *landirect.PeerConn, commit func() error) error {
	if scoped, ok := c.Conn.(*scopedConn); ok {
		l := scoped.link
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.ctx.Err() != nil {
			return landirect.ErrUnreachable
		}
	}
	return commit()
}

// Attach scopes a proven socket to the link that accepted or dialed it.
// The acceptor must supply its generation before bilateral readiness.
func (l *Link) Attach(c *landirect.PeerConn) bool {
	local, ok := c.LocalAddr().(*net.TCPAddr)
	if !ok || local.AddrPort().Addr() != l.prefix.Addr() || l.ctx.Err() != nil {
		return false
	}
	raw := c.Conn
	c.Conn = &scopedConn{raw, l, context.AfterFunc(l.ctx, func() { _ = raw.Close() })}
	return true
}

// Check conflicting constraints before dialing and recheck all live sources
// against the proven identity before releasing the socket.
func (h Hint) accepts(id string) bool {
	for k, o := range h.link.hints {
		// A private listener cannot constrain a different peer after DHCP reuse.
		if k.source == 0 && k != h.key {
			continue
		}
		if o.Address != h.Address || o.ExpectedID == "" {
			continue
		}
		if id != "" && o.ExpectedID != id {
			return false
		}
		id = o.ExpectedID
	}
	return true
}

// Source cancellation only retracts addresses. Canceling the link itself
// (permission revoked, suspend or interface replacement) also closes sockets.
type scopedConn struct {
	net.Conn
	link   *Link
	detach func() bool
}

func (c *scopedConn) Close() error {
	c.detach()
	return c.Conn.Close()
}

// Reconnect scans only the current authorized generation. One worker consumes
// coalesced source updates. A failed anonymous observation is not retried on
// every refresh. A new handle, address or generation can trigger a fresh proof.
func (l *Link) Reconnect(ctx context.Context, ep *landirect.PeerEndpoint, access landirect.PeerAccess) (*landirect.PeerConn, error) {
	if len(access.Recognize) == 0 || len(access.Trusted) != 0 || !access.PairUntil.IsZero() {
		return nil, landirect.ErrUnreachable
	}
	l.mu.Lock()
	if l.scanning {
		l.mu.Unlock()
		return nil, landirect.ErrUnreachable
	}
	l.scanning = true
	l.mu.Unlock()
	defer func() { l.mu.Lock(); l.scanning = false; l.mu.Unlock() }()
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.ctx, cancel)
	defer stop()
	type failure struct {
		next  time.Time
		delay time.Duration
	}
	failed := make(map[uint64]failure)
	waiting := false
	for run.Err() == nil {
		hints := l.Hints()
		if len(hints) == 0 && !waiting {
			l.trace(run, "reconnect", "no_candidate")
		}
		waiting = len(hints) == 0
		current := make(map[uint64]failure, len(hints))
		var wake time.Time
		for _, h := range hints {
			f, seen := failed[h.serial]
			if !seen || f.delay > 0 && !time.Now().Before(f.next) {
				if l.attempts.Wait(run) != nil {
					return nil, landirect.ErrUnreachable
				}
				c, err := h.Dial(run, ep, access)
				if err == nil {
					return c, nil
				}
				if errors.Is(err, landirect.ErrPeerProof) {
					// A refresh cannot turn a negative proof into a new observation.
					f = failure{}
				} else {
					f.delay = min(30*time.Second, max(time.Second, 2*f.delay))
					f.next = time.Now().Add(f.delay/2 + time.Duration(rand.Int64N(int64(f.delay/2))))
				}
			}
			current[h.serial] = f
			if f.delay > 0 && f.next.Before(h.Expires) && (wake.IsZero() || f.next.Before(wake)) {
				wake = f.next
			}
		}
		failed = current
		var retry <-chan time.Time
		if !wake.IsZero() {
			retry = time.After(time.Until(wake))
		}
		select {
		case <-run.Done():
			return nil, run.Err()
		case <-retry:
		case <-l.changed:
		}
	}
	return nil, run.Err()
}
