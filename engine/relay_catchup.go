package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const relaySkippedBacklogKey = "relay.skipped_backlog"

type relayPendingTransfer struct {
	mailbox *relayMailbox
	env     relaycrypto.Envelope
	bitmap  []byte
	ready   bool
	live    bool
}

func (r *relayCoordinator) requestMailboxScan(trigger string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requestMailboxScanLocked(trigger)
}

func (r *relayCoordinator) requestMailboxScanLocked(trigger string) {
	if !r.active {
		return
	}
	if r.scanTrigger == "" || trigger == "manual" {
		r.scanTrigger = trigger
	}
	select {
	case r.scanWake <- struct{}{}:
	default:
	}
}

// Query retries run independently of the event connections. A manual refresh
// stays pending through query failures and takes precedence over automatic wakes.
func (r *relayCoordinator) runMailboxScan(ctx context.Context) {
	backoff := relayReconnectMinBackoff
	var retryTrigger string
	for ctx.Err() == nil {
		var retry <-chan time.Time
		var timer *time.Timer
		if retryTrigger != "" {
			timer = time.NewTimer(backoff)
			retry = timer.C
			backoff = min(backoff*2, relayReconnectMaxBackoff)
		}
		select {
		case <-ctx.Done():
		case <-r.scanWake:
		case <-retry:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		trigger := r.scanTrigger
		r.scanTrigger = ""
		r.mu.Unlock()
		if retryTrigger == "manual" {
			trigger = "manual"
		}
		if trigger == "" {
			trigger = "reconnect"
		}
		if err := r.pollPending(ctx, trigger); err != nil {
			retryTrigger = trigger
			continue
		}
		retryTrigger = ""
		backoff = relayReconnectMinBackoff
	}
}

func (r *relayCoordinator) listMailbox(mb *relayMailbox, trigger string) ([]relayclient.TransferSummary, error) {
	ctx, cancel := context.WithTimeout(mb.ctx, 10*time.Second)
	defer cancel()
	triggerAttr := slog.String("relay_trigger", trigger)
	relayclient.LogReceiveStep(ctx, r.e.log, "mailbox_poll", "started", nil, triggerAttr)
	summaries, err := mb.client.ListTransfers(ctx, r.e.ident, mb.id)
	if err != nil {
		relayclient.LogReceiveStep(ctx, r.e.log, "mailbox_poll", "", err, triggerAttr)
		return nil, err
	}
	relayclient.LogReceiveStep(ctx, r.e.log, "mailbox_poll", "succeeded", nil,
		triggerAttr, slog.String("transfer_count", strconv.Itoa(len(summaries))))
	return summaries, nil
}

func (r *relayCoordinator) pollPending(ctx context.Context, trigger string) error {
	type listing struct {
		mailbox   *relayMailbox
		summaries []relayclient.TransferSummary
		err       error
	}
	r.mu.Lock()
	listings := make([]listing, 0, len(r.mailboxes))
	nowMs := time.Now().UnixMilli()
	for _, mb := range r.mailboxes {
		for sig, expiry := range mb.deferredLive {
			if expiry <= nowMs {
				delete(mb.deferredLive, sig)
			}
		}
		listings = append(listings, listing{mailbox: mb})
	}
	r.mu.Unlock()

	var queries sync.WaitGroup
	for i := range listings {
		queries.Go(func() {
			list := &listings[i]
			list.summaries, list.err = r.listMailbox(list.mailbox, trigger)
		})
	}
	queries.Wait()
	defer func() {
		for _, list := range listings {
			select {
			case <-list.mailbox.initialScan:
			default:
				close(list.mailbox.initialScan)
			}
		}
	}()

	now := time.Now()
	var pending []relayPendingTransfer
	var listErr error
	for _, list := range listings {
		if list.mailbox.ctx.Err() != nil {
			continue
		}
		listErr = errors.Join(listErr, list.err)
		for _, sum := range list.summaries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if item, ok := r.pendingTransfer(list.mailbox, sum, now); ok {
				pending = append(pending, item)
			}
		}
	}
	slices.SortFunc(pending, comparePendingTransfers)
	return errors.Join(listErr, r.receivePending(ctx, pending, now, trigger == "manual"))
}

func comparePendingTransfers(a, b relayPendingTransfer) int {
	return cmp.Or(cmp.Compare(b.env.CreatedMs, a.env.CreatedMs),
		cmp.Compare(b.env.SenderID, a.env.SenderID), cmp.Compare(b.env.TransferID, a.env.TransferID),
		cmp.Compare(b.env.Sig, a.env.Sig))
}

func (r *relayCoordinator) pendingTransfer(mb *relayMailbox, sum relayclient.TransferSummary, now time.Time) (relayPendingTransfer, bool) {
	env := sum.Envelope
	bitmap, err := relaycrypto.DecodeBitmap(sum.AvailableBitmap, env.TotalChunks)
	if err != nil || env.ExpiresMs <= now.UnixMilli() || sum.ExpiresAtMs > 0 && sum.ExpiresAtMs <= now.UnixMilli() {
		return relayPendingTransfer{}, false
	}
	key := asmKey(env.SenderID, env.TransferID)
	r.mu.Lock()
	active := r.assemblies[key]
	outcome := r.completed[key]
	live := mb.deferredLive[env.Sig] > now.UnixMilli()
	if active != nil && active.ve.Envelope.Sig == env.Sig {
		active.mu.Lock()
		active.mergeRelayAvailability(bitmap)
		active.mu.Unlock()
		active.wake()
	}
	r.mu.Unlock()
	if active != nil {
		return relayPendingTransfer{}, false
	}
	if outcome.expiresMs <= now.UnixMilli() {
		outcome, _ = r.loadAssemblyOutcome(env, now)
	}
	if outcome.expiresMs > now.UnixMilli() {
		if outcome.signature == env.Sig {
			r.admitAssembly(mb.ctx, mb.client, mb.id, mb.client.Origin(), env, bitmap, nil, DeliveryCatchup)
		}
		return relayPendingTransfer{}, false
	}
	origin := mb.client.Origin()
	ready := relaycrypto.CountBits(bitmap, env.TotalChunks) == env.TotalChunks
	verified, _, reason := r.verifyReceiveEnvelope(origin, env, now)
	if reason != "" {
		if ready && reason == "limit_exceeded" {
			r.bestEffortDeleteOwner(mb.client, mb.id, env.TransferID)
		}
		return relayPendingTransfer{}, false
	}
	if ready {
		if _, err := relaycrypto.OpenCEK(r.e.ident, origin, verified); err != nil {
			return relayPendingTransfer{}, false
		}
	}
	return relayPendingTransfer{mailbox: mb, env: env, bitmap: bitmap, ready: ready, live: live}, true
}

func (r *relayCoordinator) receivePending(ctx context.Context, pending []relayPendingTransfer, now time.Time, manual bool) error {
	if len(pending) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	admit := func(item relayPendingTransfer) string {
		mb := item.mailbox
		return r.admitAssembly(mb.ctx, mb.client, mb.id, mb.client.Origin(), item.env, item.bitmap, nil, DeliveryCatchup)
	}
	if manual {
		for _, item := range pending {
			if item.ready && admit(item) == "resource_exhausted" {
				r.continueManualScan()
				return nil
			}
		}
		return nil
	}
	for _, item := range pending {
		if item.ready && item.live {
			admit(item)
		}
	}
	item, err := r.selectCatchUp(ctx, pending, now)
	if item != nil && err == nil {
		admit(*item)
	}
	return err
}

func (r *relayCoordinator) continueManualScan() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.assemblies) == 0 {
		r.requestMailboxScanLocked("manual")
		return
	}
	r.scanAfterAssembly = "manual"
}

// Keep the choice after the selected item disappears from the listing. Exact
// envelope signatures prevent old choices from affecting a different send.
func (r *relayCoordinator) selectCatchUp(ctx context.Context, pending []relayPendingTransfer, now time.Time) (*relayPendingTransfer, error) {
	data, err := r.e.st.Meta(relaySkippedBacklogKey)
	if err != nil {
		return nil, err
	}
	skipped := make(map[string]int64)
	if len(data) > 0 {
		if err := json.Unmarshal(data, &skipped); err != nil {
			return nil, err
		}
	}
	nowMs := now.UnixMilli()
	for i, item := range pending {
		if !item.ready || item.live || skipped[item.env.Sig] > nowMs {
			continue
		}
		if err := r.rememberOlderBacklog(ctx, pending[i+1:], skipped, nowMs); err != nil {
			return nil, err
		}
		return &pending[i], nil
	}
	return nil, nil
}

func (r *relayCoordinator) rememberOlderBacklog(ctx context.Context, older []relayPendingTransfer, skipped map[string]int64, nowMs int64) error {
	changed := false
	for _, item := range older {
		if !item.live && skipped[item.env.Sig] <= nowMs {
			skipped[item.env.Sig] = item.env.ExpiresMs
			changed = true
		}
	}
	if !changed {
		return nil
	}
	for sig, expiry := range skipped {
		if expiry <= nowMs {
			delete(skipped, sig)
		}
	}
	data, err := json.Marshal(skipped)
	if err != nil {
		return err
	}
	return r.e.st.SetMetaDurable(ctx, relaySkippedBacklogKey, data)
}
