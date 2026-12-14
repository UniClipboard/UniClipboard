package clipboard

import (
	"context"
	"slices"
	"time"
)

const (
	echoHold     = 500 * time.Millisecond
	echoWindow   = 3 * time.Second
	receiptLimit = 32
)

// PeerHistory exposes snapshots, never a lock across trust checks, payload
// reads or the wait for an overlapping receipt.
type PeerHistory interface {
	RecentReceipts() []Receipt
	TrustedRevision(peer string) (int64, bool)
	HasTrustedPeer() bool
}

// Receipt holds no content, file names, or open readers.
type Receipt struct {
	committedAt time.Time
	peer        string
	revision    int64
	kind        string
	files       digest
	keys        []fingerprint
}

func (r Receipt) expired(at time.Time) bool {
	return at.Sub(r.committedAt) > echoWindow
}

// FromPeer prepares a receipt. Only a successful commit may publish it.
func FromPeer(ctx context.Context, peers PeerHistory, peer string, ephemeral bool, source Source) Receipt {
	if ephemeral || peer == "" {
		return Receipt{}
	}
	revision, ok := peers.TrustedRevision(peer)
	if !ok {
		return Receipt{}
	}
	c := describe(source)
	return Receipt{peer: peer, revision: revision, kind: c.kind, files: c.files, keys: c.fingerprints(ctx)}
}

// Only committed receipts enter the comparison window. Take a snapshot
// under the same lock, then release it before reading any local payload.
type echoes struct{ recent []Receipt }

func (e *echoes) ResetEchoes()              { e.recent = nil }
func (e *echoes) RecentReceipts() []Receipt { return slices.Clone(e.recent) }

func (e *echoes) Remember(receipt Receipt, now time.Time) {
	if len(receipt.keys) == 0 {
		return
	}
	e.recent = slices.DeleteFunc(e.recent, func(previous Receipt) bool {
		return previous.expired(now)
	})
	if len(e.recent) == receiptLimit {
		e.recent = slices.Delete(e.recent, 0, 1)
	}
	receipt.committedAt = now
	e.recent = append(e.recent, receipt)
}

// Suppress compares a capture against the same admission window on both
// passes. The local payload is read at most once, only for a plausible match.
func Suppress(ctx context.Context, peers PeerHistory, source Source, observedAt time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	c := describe(source)
	if c.kind == "" {
		return false
	}
	deadline := observedAt.Add(echoHold)
	if c.matchesRecent(ctx, peers, observedAt) {
		return true
	}
	if !time.Now().Before(deadline) || !peers.HasTrustedPeer() {
		return false
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return c.matchesRecent(ctx, peers, observedAt)
	}
}

func (c *comparison) matchesRecent(ctx context.Context, peers PeerHistory, observedAt time.Time) bool {
	for _, r := range peers.RecentReceipts() {
		if r.expired(observedAt) || r.committedAt.After(observedAt.Add(echoHold)) ||
			!c.matches(ctx, r) {
			continue
		}
		if revision, ok := peers.TrustedRevision(r.peer); ok && revision == r.revision {
			return ctx.Err() == nil
		}
	}
	return false
}
