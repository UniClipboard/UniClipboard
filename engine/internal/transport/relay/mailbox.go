package relay

import (
	"context"
	"log/slog"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

// Receiver owns the single receive slot, eligibility and delivery decisions.
// Mailbox events never authorize consumption.
type Receiver interface {
	RelayMessage(Message) string
	RelayAssembly(*Mailbox, string) *Assembly
	RelayPending(context.Context, []Message, time.Time) error
}

// Mailbox binds every download and receipt to the original connection.
// The client can exist for sending before the owner starts listening.
type Mailbox struct {
	Client      *relayclient.Client
	Context     context.Context
	ID          string
	fleet       *Fleet
	cancel      context.CancelFunc
	initialScan chan struct{}
	authWake    chan struct{}

	// Protected by fleet.mu.
	reconnectWake  chan struct{}
	unhealthyUntil time.Time
	deferredLive   map[string]int64
	registered     map[string]bool
}

func (mb *Mailbox) listen(ctx context.Context, id string) {
	mb.Context, mb.cancel = context.WithCancel(ctx)
	mb.ID = id
	mb.initialScan = make(chan struct{})
	mb.authWake = make(chan struct{}, 1)
	mb.deferredLive = make(map[string]int64)
	mb.registered = make(map[string]bool)
	mb.fleet.scans.request(startup)
}

func (f *Fleet) listening() []*Mailbox {
	f.mu.Lock()
	defer f.mu.Unlock()
	active := make([]*Mailbox, 0, len(f.origins))
	for _, mb := range f.origins {
		if mb.Context != nil {
			active = append(active, mb)
		}
	}
	return active
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Auth wakes survive an in-flight dial. Manual refresh only interrupts a
// current backoff and never closes an established stream.
func (f *Fleet) Wake(authChanged bool) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !authChanged {
		f.scans.request(Manual)
	}
	for _, mb := range f.origins {
		if authChanged {
			signal(mb.authWake)
		} else {
			signal(mb.reconnectWake)
		}
	}
	signal(f.wake)
}

const stableSubscription = 10 * time.Second

func (mb *Mailbox) subscribe() {
	mb.restoreSenders()
	ctx, f := mb.Context, mb.fleet
	select {
	case <-ctx.Done():
		return
	case <-mb.initialScan:
	}
	backoff := RetryBackoff
	failures := 0
	for ctx.Err() == nil {
		var connected time.Time
		var recovery *time.Timer
		// A listing bridges the subscription gap. Replaying frames as live
		// messages would bypass catch-up selection.
		span := mb.Client.Quality().Start()
		err := mb.Client.SubscribeEventsWithReady(ctx, f.cfg.Owner, mb.ID, "", func() {
			connected = time.Now()
			span.End("connect", "succeeded", 0)
			span = mb.Client.Quality().Start()
			recovery = mb.subscriptionReady(connected)
		}, mb.event)
		if recovery != nil {
			recovery.Stop()
		}
		if connected.IsZero() {
			span.End("connect", relayclient.Result(err), 0)
		} else if ctx.Err() == nil {
			span.End("disconnect", relayclient.Result(err), 0)
		}
		if ctx.Err() != nil {
			return
		}
		failures++
		if !connected.IsZero() && time.Since(connected) >= stableSubscription {
			failures, backoff = 0, RetryBackoff
		}
		backoff = mb.retry(failures, backoff)
		if ctx.Err() == nil {
			mb.Client.Quality().Start().End("reconnect", "succeeded", 0)
			f.reconnect()
		}
	}
}

// Only a stable subscription can end the cooldown early. A timer already
// running when the stream closes must not clear a newer failure window.
func (mb *Mailbox) subscriptionReady(connected time.Time) *time.Timer {
	f := mb.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scans.request(reconnect)
	deadline := mb.unhealthyUntil
	if !connected.Before(deadline) {
		return nil
	}
	return time.AfterFunc(stableSubscription, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if mb.Context.Err() == nil && mb.unhealthyUntil.Equal(deadline) {
			mb.unhealthyUntil = time.Time{}
			signal(f.wake)
		}
	})
}

const maxBackoff = 30 * time.Second

func (mb *Mailbox) retry(failures int, delay time.Duration) time.Duration {
	f := mb.fleet
	reconnect := make(chan struct{}, 1)
	f.mu.Lock()
	mb.reconnectWake = reconnect
	if failures >= 3 && !time.Now().Before(mb.unhealthyUntil) && mb.Context.Err() == nil {
		mb.unhealthyUntil = time.Now().Add(time.Minute)
		signal(f.wake)
	}
	f.mu.Unlock()
	next := RetryBackoff
	select {
	case <-mb.Context.Done():
	case <-mb.authWake:
	case <-reconnect:
	case <-time.After(delay):
		next = min(delay*2, maxBackoff)
	}
	f.mu.Lock()
	mb.reconnectWake = nil
	f.mu.Unlock()
	return next
}

func (mb *Mailbox) event(ev relayclient.SSEEvent) error {
	f := mb.fleet
	ctx, log := mb.Context, f.cfg.Log
	switch ev.Event {
	case "transfer_single_ready", "transfer_announced":
		if ev.Envelope != nil {
			relayclient.LogReceiveStep(ctx, log, ev.Event, "succeeded", nil)
			m := mb.Announcement(*ev.Envelope, ev.AvailableBitmap, Live)
			m.Inline = ev.InlineChunk
			f.cfg.Receiver.RelayMessage(m)
			return nil
		}
	case "chunk_ready":
		if ev.TransferID == "" {
			break
		}
		asm := f.cfg.Receiver.RelayAssembly(mb, ev.TransferID)
		if asm == nil {
			relayclient.LogReceiveStep(ctx, log, ev.Event, "catch_up", nil)
			f.reconnect()
			return nil
		}
		if ev.ChunkIndex == nil {
			break
		}
		if *ev.ChunkIndex == 0 {
			relayclient.LogReceiveStep(ctx, log, ev.Event, "succeeded", nil)
		}
		asm.Ready(*ev.ChunkIndex, ev.DownloadGrant)
		return nil
	default:
		return nil
	}
	relayclient.LogReceiveStep(ctx, log, ev.Event, "ignored", nil, slog.String("relay_code", "invalid_response"))
	return nil
}

func (mb *Mailbox) Announcement(env relaycrypto.Envelope, encoded string, trigger Trigger) Message {
	chunks := env.TotalChunks
	bm, err := relaycrypto.DecodeBitmap(encoded, chunks)
	if err != nil {
		bm, _ = relaycrypto.NewBitmap(chunks)
	}
	return Message{Mailbox: mb, Envelope: env, Bitmap: bm, Trigger: trigger}
}

func (mb *Mailbox) Ack(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), CleanupTimeout)
	defer cancel()
	_ = mb.Client.AckTransfer(ctx, mb.fleet.cfg.Owner, mb.ID, id)
}

func (mb *Mailbox) Delete(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), CleanupTimeout)
	defer cancel()
	_ = mb.Client.DeleteTransferAsOwner(ctx, mb.fleet.cfg.Owner, mb.ID, id)
}
