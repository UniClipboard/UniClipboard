package usecase

import (
	"slices"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/internal/store"
)

// linkHistory writes the initial summary under History's single Writer lock.
// A completed operation may already have been evicted.
func (e *Node) linkHistory(id HistoryID, opID OperationID, results []delivery.BackendSubmissionResult) {
	if opID == "" {
		if slices.ContainsFunc(results, func(r delivery.BackendSubmissionResult) bool { return r.Disposition == delivery.BackendFailed }) {
			e.recordSync(id, results, nil)
		}
		return
	}
	e.lifetime.Lock()
	o := e.lookupSendLocked(opID)
	if o == nil || o.send == nil {
		e.lifetime.Unlock()
		return
	}
	nowMs := history.Now().UnixMilli()
	updates := delivery.SyncTargetUpdates(o.send.Targets(), nowMs)
	e.lifetime.Unlock()
	e.writeSyncSummary(id, results, updates, nowMs)
}

func (e *Node) recordSync(id HistoryID, results []delivery.BackendSubmissionResult, targets []delivery.TargetStatus) {
	nowMs := history.Now().UnixMilli()
	e.writeSyncSummary(id, results, delivery.SyncTargetUpdates(targets, nowMs), nowMs)
}

// writeSyncSummary delegates to History's single Writer lock so no second
// writer can touch a history row.
func (e *Node) writeSyncSummary(id HistoryID, results []delivery.BackendSubmissionResult, updates []store.TargetSync, nowMs int64) {
	updated := e.hist.WriteSyncSummary(string(id), func(item store.HistoryItem) (string, map[string]store.BackendSync, []store.TargetSync) {
		state, backends := delivery.SummaryForHistory(item, results, updates)
		return string(state), backends, updates
	}, nowMs)
	if updated {
		e.historyChanged(string(id))
	}
}
