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
	authVersion    uint64
	listFailed     bool
	unhealthyUntil time.Time
	deferredLive   map[string]int64
	registrations  map[string]*senderRegistration
}

func (mb *Mailbox) listen(ctx context.Context, id string) {
	mb.Context, mb.cancel = context.WithCancel(ctx)
	mb.ID = id
	mb.initialScan = make(chan struct{})
	mb.authWake = make(chan struct{}, 1)
	mb.deferredLive = make(map[string]int64)
	mb.registrations = make(map[string]*senderRegistration)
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

func (f *Fleet) wakeOrigin(origin string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if mb := f.origins[origin]; mb != nil && mb.Context != nil {
		mb.authChangedLocked()
	}
}

func (mb *Mailbox) authChangedLocked() {
	mb.authVersion++
	for hash, registration := range mb.registrations {
		if registration.err != nil {
			delete(mb.registrations, hash)
		}
	}
	if mb.listFailed || mb.reconnectWake != nil {
		mb.listFailed = false
		mb.fleet.scans.request(reconnect)
	}
	signal(mb.authWake)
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
			mb.authChangedLocked()
		} else {
			signal(mb.reconnectWake)
		}
	}
	signal(f.wake)
}

func (mb *Mailbox) subscribe() {
	mb.restoreSenders()
	ctx, f := mb.Context, mb.fleet
	select {
	case <-ctx.Done():
		return
	case <-mb.initialScan:
	}
	select {
	case <-mb.authWake:
	default:
	}
	var backoff retrySchedule
	failures := 0
	afterScan := false
	for ctx.Err() == nil {
		// A listing bridges the subscription gap. Replaying frames as live
		// messages would bypass catch-up selection.
		span := mb.Client.Quality().Start()
		var connectedAt time.Time
		err := mb.Client.SubscribeEventsWithReady(ctx, f.cfg.Owner, mb.ID, "", func() {
			connectedAt = time.Now()
			span.End("connect", "succeeded", 0)
			span = mb.Client.Quality().Start()
			f.mu.Lock()
			if !mb.unhealthyUntil.IsZero() {
				mb.unhealthyUntil = time.Time{}
				signal(f.wake)
			}
			f.scans.request(reconnect)
			f.mu.Unlock()
		}, mb.event)
		if connectedAt.IsZero() {
			span.End("connect", relayclient.Result(err), 0)
		} else if ctx.Err() == nil {
			span.End("disconnect", relayclient.Result(err), 0)
		}
		if ctx.Err() != nil {
			return
		}
		failures++
		if !connectedAt.IsZero() && time.Since(connectedAt) > 10*time.Second {
			failures, backoff = 0, retrySchedule{}
		}
		afterScan = mb.retry(failures, &backoff, err, connectedAt.IsZero() && !afterScan)
		if ctx.Err() == nil {
			mb.Client.Quality().Start().End("reconnect", "succeeded", 0)
		}
	}
}

func (mb *Mailbox) retry(failures int, backoff *retrySchedule, err error, needsScan bool) bool {
	f := mb.fleet
	wake := make(chan struct{}, 1)
	f.mu.Lock()
	mb.reconnectWake = wake
	ceiling := maxMailboxBackoff
	if mb.listFailed {
		ceiling = 30 * time.Minute
	} else if needsScan && failures > 1 {
		f.scans.request(reconnect)
	}
	delay := backoff.next(retryFloor(err), ceiling)
	if failures >= 3 && mb.Context.Err() == nil {
		if !time.Now().Before(mb.unhealthyUntil) {
			signal(f.wake)
		}
		mb.unhealthyUntil = time.Now().Add(max(time.Minute, delay))
	}
	f.mu.Unlock()
	var afterScan bool
	select {
	case <-mb.Context.Done():
	case <-mb.authWake:
		afterScan = true
	case <-wake:
		afterScan = true
	case <-time.After(delay):
	}
	f.mu.Lock()
	mb.reconnectWake = nil
	f.mu.Unlock()
	return afterScan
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
