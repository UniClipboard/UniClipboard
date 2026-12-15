package history

import (
	"context"
	"errors"
	"iter"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
)

const batchSize = 256

// CleanupSettings governs automatic record and managed-payload deletion.
// Zero retention/count mean unlimited. ExcludedTags use exact, case-sensitive matching.
type CleanupSettings = api.HistoryCleanupSettings

func DefaultCleanup() CleanupSettings { return policy.DefaultHistoryCleanup() }

var errFull = errors.New("insufficient reclaimable history storage")

// Retention uses the current settings under the history writer lock. A nil
// cache means no managed payload can contribute to the shared budget.
type Retention struct {
	Records *Records
	CleanupSettings
	Cache interface{ ReclaimableSize(string) int64 }
}

type Eviction struct {
	Seq    int64
	ID     string
	Reason string
}

func (r Retention) CommitLocked(ctx context.Context, item store.HistoryItem, dedup *store.Dedup, historyNeeded, sharedNeeded int64) ([]Eviction, *fault.Error) {
	plan, err := r.plan(&item, historyNeeded, sharedNeeded)
	if errors.Is(err, errFull) {
		return nil, fault.Retryable(fault.New(api.CodeResourceExhausted, "not enough storage for this history item"))
	}
	if err != nil {
		return nil, StoreError(err)
	}
	seqs := make([]int64, len(plan))
	for i, eviction := range plan {
		seqs[i] = eviction.Seq
	}
	_, _, blobs, err := r.Records.db.CommitHistory(ctx, item, dedup, seqs)
	if err != nil {
		return nil, StoreError(err)
	}
	r.Records.releaseRemovedLocked(plan, blobs)
	return plan, nil
}

// CleanupLocked returns the committed prefix even when a later deletion
// fails. An empty successful batch still triggers cached orphan reclamation.
func (r Retention) CleanupLocked(shortfall int64) []Eviction {
	if !r.AutoCleanup {
		return nil
	}
	plan, err := r.plan(nil, 0, shortfall)
	if err != nil {
		return nil
	}
	removed, _ := r.Records.remove(plan, 0)
	return removed
}

// Only committed deletions transfer their payloads to Content. An empty
// maintenance batch still reaps orphaned cache entries.
func (h *Records) releaseRemovedLocked(items []Eviction, blobs []string) {
	for _, item := range items {
		h.content.Blobs.Drop(content.PayloadRef{InlineID: item.ID})
	}
	h.refreshLocked(blobs)
	if h.content.Cache != nil {
		h.content.Cache.Reap()
	}
}

func (h *Records) remove(items []Eviction, expected uint64) ([]Eviction, *fault.Error) {
	var blobs []string
	for i, item := range items {
		dropped, _, err := h.db.DeleteHistory(item.ID, expected)
		if err != nil {
			if i == 0 {
				return nil, StoreError(err)
			}
			items = items[:i]
			break
		}
		blobs = append(blobs, dropped...)
	}
	h.releaseRemovedLocked(items, blobs)
	return items, nil
}

// Consume the chronological scan in creation and commit order. Page boundaries
// have no meaning for retention, including ties and runs of held records.
func (r Retention) candidates(payloadOnly bool) iter.Seq2[store.CleanupCandidate, error] {
	return func(yield func(store.CleanupCandidate, error) bool) {
		var after store.CleanupCandidate
		for {
			items, err := r.Records.db.HistoryCleanupCandidates(r.ExcludedTags, after, batchSize, payloadOnly)
			if err != nil {
				yield(store.CleanupCandidate{}, err)
				return
			}
			for _, item := range items {
				if !yield(item, nil) {
					return
				}
			}
			if len(items) < batchSize {
				return
			}
			after = items[len(items)-1]
		}
	}
}

func (r Retention) activeCache() interface{ ReclaimableSize(string) int64 } {
	if r.Cache != nil {
		return r.Cache
	}
	if r.Records != nil && r.Records.content != nil && r.Records.content.Cache != nil && r.Records.content.Cache.Bytes() > 0 {
		return r.Records.content.Cache
	}
	return nil
}

// plan selects a maintenance batch, a single live reservation victim, or
// all evictions needed by an atomic commit. A pending item counts toward
// the limit but cannot appear among the persisted candidates.
func (r Retention) plan(incoming *store.HistoryItem, historyNeeded, sharedNeeded int64) ([]Eviction, error) {
	overBudget := func() bool { return historyNeeded > 0 || sharedNeeded > 0 }
	if !r.AutoCleanup {
		if overBudget() {
			return nil, errFull
		}
		return nil, nil
	}
	now := Now()
	// A live reservation rechecks the actual shortfall after each removal.
	// A commit plans all victims before changing any records.
	single := incoming == nil && overBudget()
	var excess int
	var cutoff int64
	var selected map[string]int
	if !single {
		var err error
		excess, err = r.excessCount(incoming)
		if err != nil {
			return nil, err
		}
		if r.RetentionDays > 0 {
			cutoff = now.Add(-time.Duration(r.RetentionDays) * 24 * time.Hour).UnixMilli()
		}
		if !overBudget() && cutoff == 0 && excess <= 0 {
			return nil, nil
		}
		selected = make(map[string]int)
	}
	var plan []Eviction
	for item, err := range r.candidates(single) {
		if err != nil {
			return nil, err
		}
		reason := audit.ReasonHistoryStorageLimit
		switch {
		case cutoff > 0 && item.CreatedMs <= cutoff:
			reason = audit.ReasonHistoryRetention
		case excess > 0:
			reason = audit.ReasonHistoryCountLimit
		case !overBudget():
			return plan, nil
		}
		if overBudget() {
			owned, sharedOwned, cached, eligible, err := r.credit(item, reason, historyNeeded, sharedNeeded, selected)
			if err != nil {
				return nil, err
			}
			if !eligible || (single && sharedOwned == 0 && item.ExpiresMs > 0 && item.ExpiresMs <= now.UnixMilli()) {
				continue
			}
			historyNeeded -= owned
			sharedNeeded -= sharedOwned + cached
		}
		plan = append(plan, Eviction{Seq: item.Seq, ID: item.ID, Reason: reason})
		if single || (len(plan) >= batchSize && !overBudget()) {
			return plan, nil
		}
		excess--
	}
	if overBudget() {
		return nil, errFull
	}
	return plan, nil
}

func (r Retention) excessCount(incoming *store.HistoryItem) (int, error) {
	if r.MaxItems == 0 {
		return 0, nil
	}
	count, err := r.Records.db.CleanupHistoryCount(r.ExcludedTags)
	if incoming != nil && !slices.ContainsFunc(incoming.Tags, func(tag string) bool { return slices.Contains(r.ExcludedTags, tag) }) {
		count++
	}
	return count - r.MaxItems, err
}

func (r Retention) credit(item store.CleanupCandidate, reason string, historyNeeded, sharedNeeded int64, selected map[string]int) (owned, sharedOwned, cached int64, eligible bool, err error) {
	owned, err = r.Records.db.HistoryOwnedBytes(item.Seq)
	if err != nil {
		return 0, 0, 0, false, err
	}
	sharedOwned = owned
	if sharedOwned > 0 && r.Records.content != nil && r.Records.content.Blobs != nil && r.Records.content.Blobs.HasActive() {
		blobSizes, berr := r.Records.db.HistoryBlobSizes(item.Seq)
		if berr != nil {
			return 0, 0, 0, false, berr
		}
		sharedOwned = max(0, sharedOwned-r.Records.content.Blobs.HeldBytes(item.ID, blobSizes))
	}
	required := reason != audit.ReasonHistoryStorageLimit || (historyNeeded > 0 && owned > 0) || (sharedNeeded > 0 && sharedOwned > 0)
	if sharedNeeded <= 0 || (!required && historyNeeded > 0) || (selected == nil && required) {
		return owned, sharedOwned, 0, required, nil
	}
	cached, cacheEligible, err := r.cacheCredit(item.Seq, selected)
	return owned, sharedOwned, cached, required || cacheEligible, err
}

// A shared file contributes bytes only once, at its last selected record.
// A nil selection asks only whether a single deletion can make progress.
func (r Retention) cacheCredit(seq int64, selected map[string]int) (int64, bool, error) {
	cache := r.activeCache()
	if cache == nil {
		return 0, false, nil
	}
	refs, err := r.Records.db.CacheReferences(seq)
	if err != nil {
		return 0, false, err
	}
	var size int64
	var eligible bool
	for id, total := range refs {
		n := cache.ReclaimableSize(id)
		if n == 0 {
			continue
		}
		protected, err := r.Records.db.CachedFileProtected(id, r.ExcludedTags)
		if err != nil {
			return 0, false, err
		}
		if protected {
			continue
		}
		if selected == nil {
			return 0, true, nil
		}
		eligible = true
		selected[id]++
		if selected[id] == total {
			size += n
		}
	}
	return size, eligible, nil
}
