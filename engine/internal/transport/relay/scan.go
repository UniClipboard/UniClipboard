package relay

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

// Trigger is both the source of a notification and the diagnostic value
// for a listing. Peer offers and live announcements are never scan requests.
type Trigger string

const (
	Live      Trigger = "live"
	PeerOffer Trigger = "peer"
	Manual    Trigger = "manual"
	startup   Trigger = "startup"
	reconnect Trigger = "reconnect"
)

// Message binds one notification to its mailbox. Only listings carry
// completeness and deferred-live facts. Neither authorizes consumption.
type Message struct {
	Mailbox             *Mailbox
	Envelope            relaycrypto.Envelope
	Bitmap, Inline      []byte
	Trigger             Trigger
	Ready, DeferredLive bool
}

// All origins share a single queued listing. Producers hold Fleet.mu.
// Manual refresh replaces an automatic wake that has not been consumed.
type scans struct {
	wake  chan Trigger
	after Trigger
}

func (s *scans) request(trigger Trigger) {
	if trigger == Manual {
		select {
		case <-s.wake:
		default:
		}
	}
	select {
	case s.wake <- trigger:
	default:
	}
}

func (f *Fleet) reconnect() {
	f.mu.Lock()
	f.scans.request(reconnect)
	f.mu.Unlock()
}

// The receiver records a blocked request before releasing its slot lock.
// This avoids a second check racing release and scheduling two listings.
func (m Message) Defer() {
	mb := m.Mailbox
	f := mb.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	if m.Trigger == Live {
		mb.deferredLive[m.Envelope.Sig] = m.Envelope.ExpiresMs
	}
	if m.Trigger == Manual {
		f.scans.after = Manual
	} else if f.scans.after == "" {
		f.scans.after = reconnect
	}
}

func (mb *Mailbox) waiting() bool {
	mb.fleet.mu.Lock()
	defer mb.fleet.mu.Unlock()
	return mb.fleet.scans.after != ""
}

func (mb *Mailbox) Resume() {
	f := mb.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scans.after != "" {
		f.scans.request(f.scans.after)
		f.scans.after = ""
	}
}

func (mb *Mailbox) Claimed(signature string) {
	mb.fleet.mu.Lock()
	delete(mb.deferredLive, signature)
	mb.fleet.mu.Unlock()
}

// Poll retries are independent of the WebSocket and keep a failed manual
// request pending even when an automatic wake interrupts the delay.
func (f *Fleet) scan() {
	ctx := f.Primary.Context
	var backoff retrySchedule
	var retry <-chan time.Time
	var failed []*Mailbox
	var manual bool
	for {
		var trigger Trigger
		var mailboxes []*Mailbox
		select {
		case <-ctx.Done():
			return
		case trigger = <-f.scans.wake:
		case <-retry:
			// Coalesce with any wake that raced the retry timer.
			select {
			case trigger = <-f.scans.wake:
			default:
				trigger, mailboxes = reconnect, failed
			}
		}
		if ctx.Err() != nil {
			return
		}
		if manual {
			trigger = Manual
		}
		var floor time.Duration
		failed, floor = f.poll(ctx, trigger, mailboxes)
		if floor > 0 {
			manual = trigger == Manual
			retry = time.After(backoff.next(floor, maxMailboxBackoff))
		} else {
			manual, retry, backoff = false, nil, retrySchedule{}
		}
	}
}

func (mb *Mailbox) list(trigger Trigger) ([]relayclient.TransferSummary, error) {
	ctx, cancel := context.WithTimeout(mb.Context, 10*time.Second)
	defer cancel()
	cfg := &mb.fleet.cfg
	attr := slog.String("relay_trigger", string(trigger))
	relayclient.LogReceiveStep(ctx, cfg.Log, "mailbox_poll", "started", nil, attr)
	summaries, err := mb.Client.ListTransfers(ctx, cfg.Owner, mb.ID)
	mb.fleet.mu.Lock()
	if mb.listFailed && err == nil {
		signal(mb.reconnectWake)
	}
	mb.listFailed = err != nil
	mb.fleet.mu.Unlock()
	if err != nil {
		relayclient.LogReceiveStep(ctx, cfg.Log, "mailbox_poll", "", err, attr)
		return nil, err
	}
	relayclient.LogReceiveStep(ctx, cfg.Log, "mailbox_poll", "succeeded", nil,
		attr, slog.String("transfer_count", strconv.Itoa(len(summaries))))
	return summaries, nil
}

func (f *Fleet) poll(ctx context.Context, trigger Trigger, mailboxes []*Mailbox) ([]*Mailbox, time.Duration) {
	type listing struct {
		summaries []relayclient.TransferSummary
		err       error
	}
	if mailboxes == nil {
		mailboxes = f.listening()
	}
	lists := make([]listing, len(mailboxes))
	var queries sync.WaitGroup
	for i, mb := range mailboxes {
		queries.Go(func() { lists[i].summaries, lists[i].err = mb.list(trigger) })
	}
	queries.Wait()
	defer func() {
		for _, mb := range mailboxes {
			select {
			case <-mb.initialScan:
			default:
				close(mb.initialScan)
			}
		}
	}()

	now := time.Now()
	var pending []Message
	var failed []*Mailbox
	var floor time.Duration
	for i, mb := range mailboxes {
		if mb.Context.Err() == nil {
			if lists[i].err != nil {
				failed = append(failed, mb)
				floor = max(floor, retryFloor(lists[i].err))
				continue
			}
			pending = mb.appendPending(pending, lists[i].summaries, now.UnixMilli(), trigger)
		}
	}
	if err := f.cfg.Receiver.RelayPending(ctx, pending, now); err != nil {
		return nil, max(floor, retryFloor(err))
	}
	return failed, floor
}

func (mb *Mailbox) appendPending(pending []Message, entries []relayclient.TransferSummary, now int64, trigger Trigger) []Message {
	mb.fleet.mu.Lock()
	for sig, expiry := range mb.deferredLive {
		if expiry <= now {
			delete(mb.deferredLive, sig)
		}
	}
	mb.fleet.mu.Unlock()
	for _, sum := range entries {
		env := sum.Envelope
		bitmap, err := relaycrypto.DecodeBitmap(sum.AvailableBitmap, env.TotalChunks)
		if err != nil || env.ExpiresMs <= now || sum.ExpiresAtMs > 0 && sum.ExpiresAtMs <= now {
			continue
		}
		mb.fleet.mu.Lock()
		live := mb.deferredLive[env.Sig] > now
		mb.fleet.mu.Unlock()
		ready := relaycrypto.CountBits(bitmap, env.TotalChunks) == env.TotalChunks
		pending = append(pending, Message{Mailbox: mb, Envelope: env, Bitmap: bitmap, Trigger: trigger, Ready: ready, DeferredLive: live})
	}
	return pending
}
