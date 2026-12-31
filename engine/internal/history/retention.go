package history

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
)

const batchSize = 256

var errFull = errors.New("insufficient reclaimable history storage")

// Retention uses the current settings under the history writer lock. A nil
// cache means no managed payload can contribute to the shared budget.
type Retention struct {
	Records *Records
	api.HistoryCleanupSettings
	Cache interface{ ReclaimableSize(string) int64 }
}

type Eviction struct {
	Seq    int64
	ID     string
	Reason string
}

// Only the source metadata changes the storage charge on a repeat. If the
// target expires or changes during planning, reconsider both budgets.
func (r Retention) planCommit(p *Prepared, c *content.Object) ([]Eviction, error) {
	for {
		stored := p.Stored
		if p.match != nil {
			stored = int64(len(p.Item.SourceApplication) - len(p.match.SourceApplication))
			if p.match.ID == p.richID {
				stored = 0
			}
		}
		sharedNeeded := r.Records.content.ReplacementShortfall(c, stored)
		historyNeeded := r.Records.Bytes.Load() + stored - r.Records.MaxBytes
		plan, err := r.plan(p, historyNeeded, sharedNeeded)
		if p.match == nil {
			return plan, err
		}
		now := Now().UnixMilli()
		if (p.match.ExpiresMs == 0 || p.match.ExpiresMs > now) && r.Records.unchanged(p.match, p.checked[p.match.Seq]) {
			p.Item.ID, p.Item.Seq, p.Item.Tags = p.match.ID, p.match.Seq, p.match.Tags
			p.Item.ContentKey = p.match.ContentKey
			if p.match.ID == p.richID {
				p.Item.OriginKind, p.Item.DeviceID, p.Item.PluginID = p.match.OriginKind, p.match.DeviceID, p.match.PluginID
				p.Item.SourceApplication = p.match.SourceApplication
			}
			p.Item.LastSeenMs = now
			return plan, err
		}
		p.recordCheck(p.match.Seq, nil)
		if err := r.resolve(p, now); err != nil {
			return nil, err
		}
	}
}

func (r Retention) commitLocked(ctx context.Context, prepared *Prepared, dedup *store.Dedup, c *content.Object) ([]Eviction, *fault.Error) {
	plan, err := r.planCommit(prepared, c)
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
	_, _, blobs, err := r.Records.db.CommitHistory(ctx, prepared.Item, dedup, seqs)
	if err != nil {
		return nil, StoreError(err)
	}
	if prepared.imageDebug {
		r.Records.observeImage(prepared)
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
	if len(items) > 0 {
		_ = h.content.PrivateInbox.Reap()
	}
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

// Only persisted facts live for a page. Content holds are checked for each
// decision, and the count of selected references spans the entire plan.
type cleanupPage struct {
	items []store.CleanupCandidate
	blobs map[int64]map[string]int64
	refs  map[int64]map[string]int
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
func (r Retention) plan(incoming *Prepared, historyNeeded, sharedNeeded int64) ([]Eviction, error) {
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
	if incoming == nil && overBudget() {
		return r.scan(now, 0, 0, historyNeeded, sharedNeeded, nil, 0)
	}
	var excess int
	var keep int64
	if incoming != nil {
		if incoming.match != nil {
			keep = incoming.match.Seq
		}
		excess = incoming.excess
	} else {
		var err error
		excess, err = r.excessCount(nil)
		if err != nil {
			return nil, err
		}
	}
	var cutoff int64
	if r.RetentionDays > 0 {
		cutoff = now.Add(-time.Duration(r.RetentionDays) * 24 * time.Hour).UnixMilli()
	}
	if !overBudget() && cutoff == 0 && excess <= 0 {
		return nil, nil
	}
	return r.scan(now, cutoff, excess, historyNeeded, sharedNeeded, make(map[string]int), keep)
}

// A nil selection stops at the first victim. Atomic commits retain reference
// counts across pages until both storage budgets are satisfied.
func (r Retention) scan(now time.Time, cutoff int64, excess int, historyNeeded, sharedNeeded int64, selected map[string]int, keep int64) ([]Eviction, error) {
	single := selected == nil
	overBudget := func() bool { return historyNeeded > 0 || sharedNeeded > 0 }
	var plan []Eviction
	var after store.CleanupCandidate
	for {
		items, err := r.Records.db.HistoryCleanupCandidates(r.ExcludedTags, keep, after, batchSize, single, overBudget())
		if err != nil {
			return nil, err
		}
		page := cleanupPage{items: items}
		for _, item := range items {
			reason := evictionReason(item.LastSeenMs, cutoff, excess, overBudget())
			if reason == "" {
				return plan, nil
			}
			if overBudget() {
				owned, sharedOwned, cached, eligible, err := r.credit(&page, item, reason, historyNeeded, sharedNeeded, selected)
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
			if single || len(plan) >= batchSize && !overBudget() {
				return plan, nil
			}
			excess--
		}
		if len(items) < batchSize {
			break
		}
		after = items[len(items)-1]
	}
	if overBudget() {
		return nil, errFull
	}
	return plan, nil
}

// Age and count take precedence when a deletion also frees needed bytes.
func evictionReason(lastSeen, cutoff int64, excess int, overBudget bool) string {
	if cutoff > 0 && lastSeen <= cutoff {
		return audit.ReasonHistoryRetention
	}
	if excess > 0 {
		return audit.ReasonHistoryCountLimit
	}
	if overBudget {
		return audit.ReasonHistoryStorageLimit
	}
	return ""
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

func (r Retention) credit(page *cleanupPage, item store.CleanupCandidate, reason string, historyNeeded, sharedNeeded int64, selected map[string]int) (owned, sharedOwned, cached int64, eligible bool, err error) {
	owned = item.OwnedBytes
	sharedOwned = owned
	if sharedNeeded > 0 && owned > 0 && r.Records.content != nil && r.Records.content.Blobs != nil && r.Records.content.Blobs.HasActive() {
		if page.blobs == nil {
			page.blobs, err = r.Records.db.HistoryBlobSizes(page.items)
			if err != nil {
				return 0, 0, 0, false, err
			}
		}
		sharedOwned = max(0, owned-r.Records.content.Blobs.HeldBytes(item.ID, page.blobs[item.Seq]))
	}
	required := reason != audit.ReasonHistoryStorageLimit || (historyNeeded > 0 && owned > 0) || (sharedNeeded > 0 && sharedOwned > 0)
	if sharedNeeded <= 0 || (!required && historyNeeded > 0) || (selected == nil && required) {
		return owned, sharedOwned, 0, required, nil
	}
	cached, cacheEligible, err := r.cacheCredit(page, item.Seq, selected)
	return owned, sharedOwned, cached, required || cacheEligible, err
}

// A shared file contributes bytes only once, at its last selected record.
// A nil selection asks only whether a single deletion can make progress.
func (r Retention) cacheCredit(page *cleanupPage, seq int64, selected map[string]int) (int64, bool, error) {
	cache := r.activeCache()
	if cache == nil {
		return 0, false, nil
	}
	if page.refs == nil {
		var err error
		page.refs, err = r.Records.db.CacheReferences(page.items, r.ExcludedTags)
		if err != nil {
			return 0, false, err
		}
	}
	var size int64
	var eligible bool
	for id, total := range page.refs[seq] {
		n := cache.ReclaimableSize(id)
		if n == 0 {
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
