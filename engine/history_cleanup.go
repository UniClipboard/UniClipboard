package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

type historyEviction struct {
	seq    int64
	id     string
	reason string
}

// planHistoryEvictionsLocked selects records without deleting them. The new
// item and all planned deletions use the same store transaction.
func (e *Engine) planHistoryEvictionsLocked(item store.HistoryItem, historyNeeded, sharedNeeded int64) ([]historyEviction, *Error) {
	policy := e.hist.cleanup
	budgetExceeded := func() bool { return historyNeeded > 0 || sharedNeeded > 0 }
	if !policy.AutoCleanup || e.opts.MigrationMode {
		if budgetExceeded() {
			return nil, retryable(newErr(CodeResourceExhausted, "not enough storage for this history item"))
		}
		return nil, nil
	}
	count, err := e.countAfterHistoryCommit(item.Tags, policy)
	if err != nil {
		return nil, historyStoreErr(err)
	}
	cutoff := cleanupCutoff(policy.RetentionDays)
	if !budgetExceeded() && cutoff == 0 && count <= policy.MaxItems {
		return nil, nil
	}
	limit := 256
	if budgetExceeded() {
		limit = -1
	}
	candidates, err := e.st.HistoryCleanupCandidates(policy.ExcludedTags, 0, limit, "")
	if err != nil {
		return nil, historyStoreErr(err)
	}
	var evictions []historyEviction
	selectedCacheRefs := make(map[string]int)
	for _, candidate := range candidates {
		reason := audit.ReasonHistoryStorageLimit
		switch {
		case cutoff > 0 && candidate.CreatedMs <= cutoff:
			reason = audit.ReasonHistoryRetention
		case count > policy.MaxItems:
			reason = audit.ReasonHistoryCountLimit
		case !budgetExceeded():
			return evictions, nil
		}
		var owned, cacheBytes int64
		cacheRefs := false
		if budgetExceeded() {
			owned, err = e.st.HistoryOwnedBytes(candidate.Seq)
			if err != nil {
				return nil, historyStoreErr(err)
			}
		}
		if sharedNeeded > 0 && e.cachedBytes() > 0 && (historyNeeded <= 0 || owned > 0 || reason != audit.ReasonHistoryStorageLimit) {
			cacheBytes, cacheRefs, err = e.planCacheReclamation(candidate.Seq, policy.ExcludedTags, selectedCacheRefs)
			if err != nil {
				return nil, historyStoreErr(err)
			}
		}
		if reason == audit.ReasonHistoryStorageLimit && owned == 0 && !cacheRefs {
			continue
		}
		historyNeeded -= owned
		sharedNeeded -= owned + cacheBytes
		evictions = append(evictions, historyEviction{seq: candidate.Seq, id: candidate.ID, reason: reason})
		count--
	}
	if budgetExceeded() {
		return nil, retryable(newErr(CodeResourceExhausted, "not enough storage for this history item"))
	}
	return evictions, nil
}

func (e *Engine) countAfterHistoryCommit(tags []string, policy HistoryCleanupSettings) (int, error) {
	if policy.MaxItems == 0 {
		return 0, nil
	}
	count, err := e.st.CleanupHistoryCount(policy.ExcludedTags)
	if !slices.ContainsFunc(tags, func(tag string) bool { return slices.Contains(policy.ExcludedTags, tag) }) {
		count++
	}
	return count, err
}

func cleanupCutoff(days int) int64 {
	if days <= 0 {
		return 0
	}
	return historyNow().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
}

// planCacheReclamation counts shared cache bytes only when this candidate
// removes the last history reference and the cache file has no runtime pin.
func (e *Engine) planCacheReclamation(seq int64, excluded []string, selected map[string]int) (size int64, eligible bool, err error) {
	refs, err := e.st.CacheReferences(seq)
	if err != nil {
		return 0, false, err
	}
	for id, total := range refs {
		bytes := e.cache.reclaimableSize(id)
		if bytes == 0 {
			continue
		}
		protected, err := e.st.CachedFileProtected(id, excluded)
		if err != nil {
			return 0, false, err
		}
		if protected {
			continue
		}
		eligible = true
		selected[id]++
		if selected[id] == total {
			size += bytes
		}
	}
	return size, eligible, nil
}

func (e *Engine) recordHistoryEvictions(generation int64, evictions []historyEviction) {
	counts := make(map[string]int)
	var ids []string
	for _, eviction := range evictions {
		ids = append(ids, eviction.id)
		counts[eviction.reason]++
		e.auditHistoryRemoval(e.audit.HistoryRef(generation, eviction.id), eviction.reason)
	}
	for reason, count := range counts {
		e.auditHistoryCleanup(generation, count, reason)
	}
	e.notifyObservers(plugin.EventDeleted, ids...)
}

// cleanupHistoryLocked applies only the unified age/count policy. The same
// mutex protects tag changes, policy changes, and all record deletions.
func (e *Engine) cleanupHistoryLocked(keep int64, auditGen int64) (ids []string) {
	h := e.hist
	p := h.cleanup
	if !p.AutoCleanup || e.opts.MigrationMode {
		return nil
	}
	n, err := e.st.CleanupHistoryCount(p.ExcludedTags)
	if err != nil {
		return nil
	}
	candidates, err := e.st.HistoryCleanupCandidates(p.ExcludedTags, keep, 256, "")
	if err != nil {
		return nil
	}
	cutoff := cleanupCutoff(p.RetentionDays)
	var expired, overLimit int
	for _, it := range candidates {
		pastCutoff := cutoff > 0 && it.CreatedMs <= cutoff
		if !pastCutoff && (p.MaxItems <= 0 || n <= p.MaxItems) {
			break
		}
		blobs, _, err := e.st.DeleteHistory(it.ID, 0)
		if err != nil {
			break
		}
		h.dropUnreferenced(e.st, blobs)
		ids = append(ids, it.ID)
		reason := audit.ReasonHistoryCountLimit
		if pastCutoff {
			reason = audit.ReasonHistoryRetention
			expired++
		} else {
			overLimit++
		}
		e.auditHistoryRemoval(e.audit.HistoryRef(auditGen, it.ID), reason)
		n--
	}
	e.auditHistoryCleanup(auditGen, expired, audit.ReasonHistoryRetention)
	e.auditHistoryCleanup(auditGen, overLimit, audit.ReasonHistoryCountLimit)
	h.refresh(e.st)
	e.reapCachedFiles()
	return ids
}

func (e *Engine) cleanupHistory() {
	if e.hist == nil || e.opts.MigrationMode {
		return
	}
	e.hist.mu.Lock()
	ids := e.cleanupHistoryLocked(0, e.auditGeneration())
	e.hist.mu.Unlock()
	if len(ids) > 0 {
		e.historyChanged(ids...)
		e.notifyObservers(plugin.EventDeleted, ids...)
	}
}

// reserveCachedFiles prepares the cache ledger for a pending receive. The
// shared storage reservation counts these bytes with the other received parts.
func (e *Engine) reserveCachedFiles(n int64) bool {
	e.reapCachedFiles()
	return e.cache.reserve(n)
}

// oldestReclaimableCacheHistory finds an older eligible item that can free
// private cache bytes. The caller holds hist.mu while selecting and deleting.
func (e *Engine) oldestReclaimableCacheHistory(before store.HistoryCleanupCandidate) string {
	if e.cache == nil || e.cachedBytes() == 0 {
		return before.ID
	}
	excluded := e.hist.cleanup.ExcludedTags
	candidates, err := e.st.HistoryCleanupCandidates(excluded, 0, 256, "cache")
	if err != nil {
		return before.ID
	}
	for _, candidate := range candidates {
		if before.ID != "" && (candidate.CreatedMs > before.CreatedMs ||
			candidate.CreatedMs == before.CreatedMs && candidate.Seq >= before.Seq) {
			break
		}
		item, err := e.st.GetHistory(candidate.ID, historyNow().UnixMilli(), false)
		if err != nil {
			continue
		}
		for _, p := range item.Parts {
			if id, ok := strings.CutPrefix(p.Ref, "cache:"); ok && e.cache.reclaimable(id, excluded) {
				return candidate.ID
			}
		}
	}
	return before.ID
}

func (e *Engine) reapCachedFiles() {
	if e.cache != nil {
		e.cache.reap()
	}
}
