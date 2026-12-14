package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/history"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
)

type historyEviction = history.Eviction

// retentionLocked builds History's retention view from current settings.
func (e *Node) retentionLocked() history.Retention {
	r := history.Retention{Records: e.hist, CleanupSettings: e.settings.History}
	if e.opts.MigrationMode {
		r.AutoCleanup = false
	}
	return r
}

func (e *Node) auditHistoryEvictions(generation int64, evictions []historyEviction) []string {
	counts := make(map[string]int)
	ids := make([]string, len(evictions))
	for i, eviction := range evictions {
		ids[i] = eviction.ID
		counts[eviction.Reason]++
		e.auditHistoryRemoval(e.obs.Recorder().HistoryRef(generation, eviction.ID), eviction.Reason)
	}
	for _, reason := range []string{audit.ReasonHistoryRetention, audit.ReasonHistoryCountLimit, audit.ReasonHistoryStorageLimit} {
		e.auditHistoryCleanup(generation, counts[reason], reason)
	}
	return ids
}

// A normal commit has already published its insertion and deletions together.
func (e *Node) recordHistoryEvictions(generation int64, evictions []historyEviction) {
	if len(evictions) != 0 {
		e.notifyObservers(plugin.EventDeleted, e.auditHistoryEvictions(generation, evictions)...)
	}
}

func (e *Node) cleanupHistory() {
	if e.hist == nil {
		return
	}
	e.evictHistory(0)
}

// Live reservations reclaim one record at a time and recheck actual usage.
// Scheduled cleanup applies the full age/count batch under the same lock.
func (e *Node) evictHistory(shortfall int64) bool {
	generation := e.auditGeneration()
	e.hist.Writer.Lock()
	changes := e.retentionLocked().CleanupLocked(shortfall)
	if changes != nil {
		e.hist.ReleaseChangesLocked(changes)
	}
	e.hist.Writer.Unlock()
	if changes == nil || len(changes.Evictions) == 0 {
		return false
	}
	removed := changes.Evictions
	ids := e.auditHistoryEvictions(generation, removed)
	e.historyChanged(ids...)
	e.notifyObservers(plugin.EventDeleted, ids...)
	return true
}

// ReconcileClipboardFiles pins only default-cache paths currently on the clipboard.
func (e *Node) ReconcileClipboardFiles(ctx context.Context, paths []string) error {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return err
	}
	defer release()
	if e.cs.Cache.Reconcile(paths) {
		e.cleanupHistory()
		e.cs.ReserveWithReclaim(0, e.evictHistory)
	}
	e.cs.Cache.Reap()
	return nil
}
