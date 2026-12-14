package usecase

import (
	"context"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

// RestoreSyncResult separates a successful local restore from network work.
type RestoreSyncResult struct {
	LocalApplied    bool            `json:"local_applied"`
	SyncDisposition SyncDisposition `json:"sync_disposition"`
	OperationID     OperationID     `json:"operation_id,omitempty"`
	SyncError       *fault.Error    `json:"sync_error,omitempty"`
}

// SyncRestoredHistory sends the content of the last successful history apply.
// The apply token authorizes one dispatch, without a new commit or processors.
func (e *Node) SyncRestoredHistory(ctx context.Context, token ApplyToken, lease content.LeaseID) (RestoreSyncResult, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return RestoreSyncResult{}, err
	}
	defer release()
	out := RestoreSyncResult{LocalApplied: true, SyncDisposition: SyncNotRequested}
	e.lifetime.Commits.RLock()
	defer e.lifetime.Commits.RUnlock()
	e.lifetime.Lock()
	history, conflict := e.clipboardLifecycle.TakeRestore(token)
	if conflict != nil {
		e.lifetime.Unlock()
		return out, conflict
	}
	on := e.settings.Sync.OnRestore
	auditGen := e.auditGeneration()
	e.lifetime.Unlock()
	if !on {
		return out, nil
	}
	it, serr := e.hist.Get(history, false)
	if serr != nil {
		out.SyncDisposition, out.SyncError = SyncFailed, serr
		return out, nil
	}
	c, cerr := e.cs.Lookup(lease, true)
	if cerr != nil {
		out.SyncDisposition, out.SyncError = SyncFailed, cerr
		return out, nil
	}
	defer e.cs.Drop(c)
	req := SubmitRequest{RequestID: RequestID("restore-" + string(token)), Origin: OriginExplicit, restored: true, history: HistoryID(history)}
	if it.OriginKind == string(OriginKindRemoteDevice) {
		req.excludeOriginDevice = ids.Device(it.DeviceID)
	}
	traceID, attemptID := e.auditStartSubmission(auditGen, req, c)
	pc := &processedContent{c: c, policy: pipelinePolicy{Sync: !it.SyncBlocked}}
	id, disp, results, syncErr, fail := e.prepareDispatch(ctx, req, pc, traceID, attemptID, nil)
	out.OperationID, out.SyncDisposition, out.SyncError = id, disp, syncErr
	if fail != nil {
		out.SyncDisposition, out.SyncError = SyncFailed, fail
		return out, nil
	}
	if id == "" {
		e.auditRecordSyncSkipped(traceID, attemptID, req, disp, syncErr, "")
	}
	e.linkHistory(req.history, id, results)
	return out, nil
}
