package history

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
)

const batchSize = 256

// CleanupSettings governs automatic record and managed-payload deletion.
// Zero retention/count mean unlimited. ExcludedTags use exact, case-sensitive matching.
type CleanupSettings = policy.HistoryCleanupSettings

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

// Changes are visible only after a successful transaction. Release retired
// blobs while still holding Writer, publish notifications after unlocking.
type Changes struct {
	Evictions []Eviction
	Retired   []string
}

func (r Retention) CommitLocked(ctx context.Context, item store.HistoryItem, dedup *store.Dedup, historyNeeded, sharedNeeded int64) (Changes, *fault.Error) {
	plan, err := r.plan(&item, historyNeeded, sharedNeeded)
	if errors.Is(err, errFull) {
		return Changes{}, fault.Retryable(fault.New(fault.ResourceExhausted, "not enough storage for this history item"))
	}
	if err != nil {
		return Changes{}, StoreError(err)
	}
	seqs := make([]int64, len(plan))
	for i, eviction := range plan {
		seqs[i] = eviction.Seq
	}
	_, _, blobs, err := r.Records.db.CommitHistory(ctx, item, dedup, seqs)
	if err != nil {
		return Changes{}, StoreError(err)
	}
	return Changes{Evictions: plan, Retired: r.Records.RefreshLocked(blobs)}, nil
}

// CleanupLocked returns the committed prefix even when a later deletion
// fails. An empty successful batch still triggers cached orphan reclamation.
func (r Retention) CleanupLocked(shortfall int64) *Changes {
	if !r.AutoCleanup {
		return nil
	}
	plan, err := r.plan(nil, 0, shortfall)
	if err != nil {
		return nil
	}
	changes, _ := r.Records.remove(plan, 0)
	return changes
}

func (h *Records) DeleteLocked(id string, expected uint64) (*Changes, *fault.Error) {
	if err := checkRevision(id, expected); err != nil {
		return nil, err
	}
	return h.remove([]Eviction{{ID: id}}, expected)
}

func (h *Records) remove(items []Eviction, expected uint64) (*Changes, *fault.Error) {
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
	return &Changes{Evictions: items, Retired: h.RefreshLocked(blobs)}, nil
}

// compareCandidateOrder defines History's eviction ordering: oldest creation
// time first, breaking equal-timestamp ties by commit sequence.
func compareCandidateOrder(a, b store.HistoryItem) int {
	if c := cmp.Compare(a.CreatedMs, b.CreatedMs); c != 0 {
		return c
	}
	return cmp.Compare(a.Seq, b.Seq)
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
	if incoming == nil && overBudget() {
		if id := r.oldest(now.UnixMilli()); id != "" {
			return []Eviction{{ID: id, Reason: audit.ReasonHistoryStorageLimit}}, nil
		}
		return nil, errFull
	}
	excess, err := r.excessCount(incoming)
	if err != nil {
		return nil, err
	}
	var cutoff int64
	if r.RetentionDays > 0 {
		cutoff = now.Add(-time.Duration(r.RetentionDays) * 24 * time.Hour).UnixMilli()
	}
	limit := batchSize
	if overBudget() {
		limit = -1
	} else if cutoff == 0 && excess <= 0 {
		return nil, nil
	}
	items, err := r.Records.db.HistoryCleanupCandidates(r.ExcludedTags, 0, limit, "")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(items, compareCandidateOrder)
	var plan []Eviction
	selected := make(map[string]int)
	for _, item := range items {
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
			owned, sharedOwned, cached, eligible, err := r.credit(item.Seq, reason, historyNeeded, sharedNeeded, selected)
			if err != nil {
				return nil, err
			}
			if !eligible {
				continue
			}
			historyNeeded -= owned
			sharedNeeded -= sharedOwned + cached
		}
		plan = append(plan, Eviction{Seq: item.Seq, ID: item.ID, Reason: reason})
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

func (r Retention) credit(seq int64, reason string, historyNeeded, sharedNeeded int64, selected map[string]int) (owned, sharedOwned, cached int64, eligible bool, err error) {
	owned, err = r.Records.db.HistoryOwnedBytes(seq)
	if err != nil {
		return 0, 0, 0, false, err
	}
	sharedOwned = owned
	if sharedOwned > 0 && r.Records.content != nil && r.Records.content.Blobs != nil && r.Records.content.Blobs.HasActive() {
		blobSizes, berr := r.Records.db.HistoryBlobSizes(seq)
		if berr != nil {
			return 0, 0, 0, false, berr
		}
		sharedOwned = max(0, sharedOwned-r.Records.content.Blobs.HeldBytes(blobSizes))
	}
	required := reason != audit.ReasonHistoryStorageLimit || (historyNeeded > 0 && owned > 0) || (sharedNeeded > 0 && sharedOwned > 0)
	if sharedNeeded <= 0 || (!required && historyNeeded > 0) {
		return owned, sharedOwned, 0, required, nil
	}
	cached, cacheEligible, err := r.cacheCredit(seq, selected)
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

// Prefer the oldest eligible record across owned and cached payloads.
// Records whose owned bytes are entirely pinned by active blob holders cannot
// reclaim shared budget and are skipped here.
func (r Retention) oldest(nowMs int64) string {
	owned, err := r.Records.db.HistoryCleanupCandidates(r.ExcludedTags, 0, batchSize, "owned")
	if err != nil {
		return ""
	}
	var first store.HistoryItem
	if len(owned) != 0 {
		slices.SortFunc(owned, compareCandidateOrder)
		for _, item := range owned {
			if _, sharedOwned, _, _, cerr := r.credit(item.Seq, audit.ReasonHistoryStorageLimit, 0, 1, nil); cerr == nil && sharedOwned > 0 {
				first = item
				break
			}
		}
	}
	if r.activeCache() == nil {
		return first.ID
	}
	items, err := r.Records.db.HistoryCleanupCandidates(r.ExcludedTags, 0, batchSize, "cache")
	if err != nil {
		return first.ID
	}
	slices.SortFunc(items, compareCandidateOrder)
	for _, item := range items {
		if first.ID != "" && compareCandidateOrder(item, first) >= 0 {
			break
		}
		if item.ExpiresMs > 0 && item.ExpiresMs <= nowMs {
			continue
		}
		if _, eligible, err := r.cacheCredit(item.Seq, nil); err == nil && eligible {
			return item.ID
		}
	}
	return first.ID
}
