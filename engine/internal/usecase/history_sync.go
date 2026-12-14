package usecase

import (
	"slices"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/history"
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
	if o == nil || o.Send == nil {
		e.lifetime.Unlock()
		return
	}
	nowMs := history.Now().UnixMilli()
	updates := delivery.SyncTargetUpdates(o.Send.Targets(), nowMs)
	e.lifetime.Unlock()
	delivery.WriteSyncSummary(e.hist, id, results, updates, nowMs, func(hid string) { e.historyChanged(hid) })
}

func (e *Node) recordSync(id HistoryID, results []delivery.BackendSubmissionResult, targets []delivery.TargetStatus) {
	delivery.RecordSync(e.hist, id, results, targets, func(hid string) { e.historyChanged(hid) })
}
