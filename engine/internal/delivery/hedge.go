package delivery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	HedgeSilence  = 450 * time.Millisecond
	HedgeDeadline = 12 * time.Second
	maxQueries    = 6
)

// Controls routes authenticated peer messages to active deliveries on
// this backend. The transfer ID alone does not establish the sender.
type Controls struct {
	mu     sync.Mutex
	active map[transfer]*exchange
}

type transfer struct{ peer, id string }
type frame struct {
	conn    string
	message wire.HedgeControl
}

type exchange struct {
	transfer
	view, original string
	inbox          chan frame
	size, consumed int64
	progress       time.Time
}

func (c *Controls) Report(peer, conn string, msg wire.HedgeControl) {
	c.mu.Lock()
	defer c.mu.Unlock()
	x := c.active[transfer{peer, msg.ID}]
	if x == nil {
		return
	}
	if msg.State == "progress" {
		if conn != x.original || msg.Consumed <= x.consumed || msg.Consumed > x.size {
			return
		}
		x.consumed, x.progress = msg.Consumed, time.Now()
	} else if msg.View != x.view {
		return
	}
	select {
	case x.inbox <- frame{conn, msg}:
	default:
	}
}

func (c *Controls) open(x *exchange) func() {
	c.mu.Lock()
	if c.active == nil {
		c.active = make(map[transfer]*exchange)
	}
	c.active[x.transfer] = x
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		if c.active[x.transfer] == x {
			delete(c.active, x.transfer)
		}
		c.mu.Unlock()
	}
}

type query struct {
	next  time.Time
	nonce string
	count int
}

// Ask only after the original writer finished, or on the authenticated
// successor. Unsolicited receipts are valid on the original session only.
func (q *query) poll(now time.Time, x *exchange, conn string, writing bool, send func(string, string, wire.HedgeControl) bool) {
	if q.count >= maxQueries || writing && conn == x.original || now.Before(q.next) {
		return
	}
	var random [16]byte
	_, _ = rand.Read(random[:])
	msg := wire.HedgeControl{ID: x.id, View: x.view, State: "query", Nonce: hex.EncodeToString(random[:])}
	if send(x.peer, conn, msg) {
		q.nonce = msg.Nonce
		q.next = now.Add(min(200*time.Millisecond<<q.count, 2*time.Second))
		q.count++
	}
}

func (q *query) receipt(f frame, original string) (stage, route string) {
	if f.message.Nonce == "" {
		if f.conn != original {
			return "", ""
		}
		route = "relay"
	} else if f.message.Nonce != q.nonce {
		return "", ""
	} else {
		q.nonce = ""
	}
	switch f.message.State {
	case "committed":
		return RemoteReceived, route
	case "discarded":
		return RemoteDiscarded, ""
	}
	return "", ""
}

// A Hedge has one destination and two possible routes. The normal peer
// stream remains eligible after Relay failure. A stored copy only decides
// the result when no peer acknowledgement was received before timeout.
type Hedge struct {
	Controls      *Controls
	Initial       devices.Session[operations.CatchupClipboard]
	ID, View      string
	ProgressBytes int64
	Stream        func(context.Context) (rpc.SendResult, error)
	Upload        func(context.Context, string, func(func())) (Fact, error)
	CheckBinding  func(devices.Session[operations.CatchupClipboard]) error
	Authorized    func(devices.Session[operations.CatchupClipboard]) bool
	Survivor      func(devices.Session[operations.CatchupClipboard]) (devices.Session[operations.CatchupClipboard], bool)
	SendControl   func(string, string, wire.HedgeControl) bool
	Progress      func(context.Context, api.TransportRoute, string)
}

type streamResult struct {
	receipt string
	err     error
}
type reservation struct {
	stored, possible bool
	cancel           func()
}

// Cleanup runs after publication and must never change its result. A
// superseded send must not erase a copy that could already be committed.
func (r reservation) cleanup(keep, superseded bool) func() {
	if keep || superseded && (r.stored || r.possible) {
		return nil
	}
	return r.cancel
}

// A round tracks only outstanding I/O. The upload result is needed when
// settling a timeout or releasing the reservation, never to stop P2P.
type round struct {
	*Hedge
	exchange
	active devices.Session[operations.CatchupClipboard]
	query
	peer  <-chan streamResult
	relay <-chan reservation
}

// Run joins both writers before returning. Cleanup belongs after publication.
func (h Hedge) Run(parent context.Context) (Fact, func(), error) {
	peer := make(chan streamResult, 1)
	key := transfer{h.Initial.Peer, h.ID}
	x := exchange{transfer: key, view: h.View, original: h.Initial.Connection, size: h.ProgressBytes, inbox: make(chan frame, 16)}
	r := round{Hedge: &h, active: h.Initial, peer: peer, exchange: x}
	remove := h.Controls.open(&r.exchange)
	defer remove()
	ctx, stop := context.WithTimeout(parent, HedgeDeadline)
	go func() {
		res, cause := h.Stream(ctx)
		peer <- streamResult{res.ReceiptStage, cause}
	}()
	fact, err := r.wait(ctx)
	expired := ctx.Err() != nil
	stop()
	superseded := errors.Is(context.Cause(parent), ErrSuperseded)
	if r.peer != nil {
		result := <-r.peer
		if expired && superseded && err != nil {
			if f, ok := h.peerReceipt(result); ok {
				fact, err = f, nil
			}
		}
	}
	if r.relay == nil {
		return fact, nil, err
	}
	upload := <-r.relay
	if expired && err != nil && upload.stored && (superseded || parent.Err() == nil) && h.CheckBinding(h.Initial) == nil {
		fact, err = Fact{Receipt: RelayStored, Route: "relay"}, nil
	}
	return fact, upload.cleanup(fact.Receipt == RelayStored, err != nil && superseded), err
}

func (r *round) wait(ctx context.Context) (Fact, error) {
	deadline, _ := ctx.Deadline()
	cutoff := deadline.Add(-time.Second)
	lead := time.NewTimer(HedgeSilence)
	defer lead.Stop()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		var reason string
		select {
		case <-ctx.Done():
			return Fact{}, ctx.Err()
		case <-lead.C:
			r.Controls.mu.Lock()
			delay := time.Until(r.progress.Add(HedgeSilence))
			r.Controls.mu.Unlock()
			if delay > 0 {
				lead.Reset(delay)
				continue
			}
			reason = "progress_stall"
		case result := <-r.peer:
			r.peer = nil
			if f, done, err := r.streamOutcome(ctx, result); done {
				return f, err
			}
			reason = "p2p_failed"
		case now := <-poll.C:
			if err := r.refresh(ctx, now); err != nil {
				return Fact{}, err
			}
			continue
		case msg := <-r.inbox:
			if f := r.accept(ctx, msg); f.Final() {
				return f, nil
			}
			continue
		}
		if r.relay == nil && ctx.Err() == nil && time.Now().Before(cutoff) {
			lead.Stop()
			r.relay = r.launch(ctx, cutoff, reason)
		}
	}
}

func (r *round) streamOutcome(ctx context.Context, result streamResult) (Fact, bool, error) {
	superseded := errors.Is(context.Cause(ctx), ErrSuperseded)
	if ctx.Err() == nil || superseded {
		if fact, ok := r.peerReceipt(result); ok {
			return fact, true, nil
		}
	}
	if !superseded && result.err != nil && !Recoverable(result.err) {
		return Fact{}, true, result.err
	}
	return Fact{}, false, nil
}

func (r *round) refresh(ctx context.Context, now time.Time) error {
	if err := r.CheckBinding(r.Initial); err != nil {
		return err
	}
	if !r.Authorized(r.active) {
		next, ok := r.Survivor(r.active)
		if !ok || !r.Authorized(next) {
			return nil
		}
		r.active = next
		r.nonce, r.next = "", time.Time{}
	}
	if ctx.Err() == nil {
		r.poll(now, &r.exchange, r.active.Connection, r.peer != nil, r.SendControl)
	}
	return nil
}

func (r *round) accept(ctx context.Context, f frame) Fact {
	if f.conn != r.active.Connection || ctx.Err() != nil || !r.Authorized(r.active) {
		return Fact{}
	}
	if f.message.State == "progress" {
		r.Progress(ctx, "p2p", "receiver_bytes")
		return Fact{}
	}
	stage, route := r.receipt(f, r.original)
	return Fact{Receipt: api.ReceiptStage(stage), Route: api.TransportRoute(route)}
}

func (h Hedge) peerReceipt(result streamResult) (Fact, bool) {
	if result.err == nil && (result.receipt == RemoteReceived || result.receipt == RemoteDiscarded) && h.Authorized(h.Initial) {
		return Fact{Receipt: api.ReceiptStage(result.receipt), Route: "p2p"}, true
	}
	return Fact{}, false
}

func (h Hedge) launch(ctx context.Context, deadline time.Time, reason string) chan reservation {
	done := make(chan reservation, 1)
	go func() {
		var r reservation
		upload, stop := context.WithDeadline(ctx, deadline)
		fact, err := h.Upload(upload, reason, func(fn func()) { r.cancel = fn })
		stop()
		r.stored = err == nil && fact.Receipt == RelayStored
		r.possible = fact.PossibleCommit
		done <- r
	}()
	return done
}
