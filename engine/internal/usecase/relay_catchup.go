package usecase

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const relaySkippedBacklogKey = "relay.skipped_backlog"

// A listing is a hint. Recheck identity, authorization and receipts before
// it can participate in the existing catch-up choice.
func (r *relayCoordinator) RelayPending(ctx context.Context, entries []relay.Message, now time.Time) error {
	pending := entries[:0]
	for _, item := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.eligible(item, now) {
			pending = append(pending, item)
		}
	}
	slices.SortFunc(pending, comparePendingTransfers)
	if len(pending) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	if pending[0].Trigger == relay.Manual {
		for _, item := range pending {
			if item.Ready && r.RelayMessage(item) == "resource_exhausted" {
				break
			}
		}
		return nil
	}
	for _, item := range pending {
		if item.Ready && item.DeferredLive {
			r.RelayMessage(item)
		}
	}
	item, err := r.selectCatchUp(ctx, pending, now)
	if item != nil && err == nil {
		r.RelayMessage(*item)
	}
	return err
}

func comparePendingTransfers(a, b relay.Message) int {
	return cmp.Or(cmp.Compare(b.Envelope.CreatedMs, a.Envelope.CreatedMs),
		cmp.Compare(b.Envelope.SenderID, a.Envelope.SenderID), cmp.Compare(b.Envelope.TransferID, a.Envelope.TransferID),
		cmp.Compare(b.Envelope.Sig, a.Envelope.Sig))
}

func (r *relayCoordinator) eligible(item relay.Message, now time.Time) bool {
	mb, env, bitmap := item.Mailbox, item.Envelope, item.Bitmap
	r.mu.Lock()
	active := r.activeAssembly(env.SenderID, env.TransferID)
	if active != nil {
		if active.Envelope.Sig == env.Sig {
			active.Announce(bitmap, nil, false, true)
		}
		r.mu.Unlock()
		return false
	}
	outcome, _ := r.receipts.Lookup(env, false, now)
	r.mu.Unlock()
	if outcome != receive.Unconfirmed {
		if outcome != receive.Rejected {
			r.RelayMessage(item)
		}
		return false
	}
	origin := mb.Client.Origin()
	ready := item.Ready
	verified, _, reason := r.verifyReceiveEnvelope(origin, env, now)
	if reason != "" {
		if ready && reason == "limit_exceeded" {
			mb.Delete(env.TransferID)
		}
		return false
	}
	if ready {
		if _, err := relaycrypto.OpenCEK(r.e.ident, origin, verified); err != nil {
			return false
		}
	}
	return true
}

// Keep the choice after the selected item disappears from the listing. Exact
// envelope signatures prevent old choices from affecting a different send.
func (r *relayCoordinator) selectCatchUp(ctx context.Context, pending []relay.Message, now time.Time) (*relay.Message, error) {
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
		if !item.Ready || item.DeferredLive || skipped[item.Envelope.Sig] > nowMs {
			continue
		}
		if err := r.rememberOlderBacklog(ctx, pending[i+1:], skipped, nowMs); err != nil {
			return nil, err
		}
		return &pending[i], nil
	}
	return nil, nil
}

func (r *relayCoordinator) rememberOlderBacklog(ctx context.Context, older []relay.Message, skipped map[string]int64, nowMs int64) error {
	changed := false
	for _, item := range older {
		if !item.DeferredLive && skipped[item.Envelope.Sig] <= nowMs {
			skipped[item.Envelope.Sig] = item.Envelope.ExpiresMs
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
