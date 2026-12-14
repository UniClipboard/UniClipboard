package clipboard

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
)

// SyncRestoredHistory sends the content of the last successful history apply.
// The apply token authorizes one dispatch, without a new commit or processors.
func (s *Service) SyncRestoredHistory(ctx context.Context, token ApplyToken, lease content.LeaseID) (RestoreSyncResult, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return RestoreSyncResult{}, err
	}
	defer release()
	out := RestoreSyncResult{LocalApplied: true, SyncDisposition: operations.SyncNotRequested}
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	s.rt.Lock()
	historyID, conflict := s.state.TakeRestore(token)
	if conflict != nil {
		s.rt.Unlock()
		return out, conflict
	}
	on := s.pol.Settings.Sync.OnRestore
	auditGen := s.obs.Generation()
	s.rt.Unlock()
	if !on {
		return out, nil
	}
	it, serr := s.hist.Get(historyID, false)
	if serr != nil {
		out.SyncDisposition, out.SyncError = operations.SyncFailed, serr
		return out, nil
	}
	c, cerr := s.cs.Lookup(lease, true)
	if cerr != nil {
		out.SyncDisposition, out.SyncError = operations.SyncFailed, cerr
		return out, nil
	}
	defer s.cs.Drop(c)
	req := submission.SubmitRequest{
		RequestID: ids.Request("restore-" + string(token)),
		Origin:    operations.OriginExplicit,
		Restored:  true,
		History:   ids.History(historyID),
	}
	if it.OriginKind == string(history.RemoteDevice) {
		req.ExcludeOriginDevice = ids.Device(it.DeviceID)
	}
	out.OperationID, out.SyncDisposition, out.SyncError = s.sub.DispatchRestored(ctx, auditGen, req, c, !it.SyncBlocked)
	return out, nil
}
