package engine

import (
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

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
	cutoff := int64(0)
	if p.RetentionDays > 0 {
		cutoff = historyNow().Add(-time.Duration(p.RetentionDays) * 24 * time.Hour).UnixMilli()
	}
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
func (e *Engine) oldestReclaimableCacheHistory(before store.HistoryItem) string {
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
