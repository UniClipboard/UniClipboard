package clipboard

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
)

// SyncRestoredHistory sends the content of the last successful history apply.
// The apply token authorizes one dispatch, without a new commit or processors.
func (s *Service) SyncRestoredHistory(ctx context.Context, token api.ApplyToken, lease api.LeaseID) (RestoreSyncResult, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return RestoreSyncResult{}, err
	}
	defer release()
	out := RestoreSyncResult{LocalApplied: true, SyncDisposition: api.SyncNotRequested}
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
		out.SyncDisposition, out.SyncError = api.SyncFailed, serr
		return out, nil
	}
	c, cerr := s.cs.Lookup(lease, true)
	if cerr != nil {
		out.SyncDisposition, out.SyncError = api.SyncFailed, cerr
		return out, nil
	}
	defer s.cs.Drop(c)
	req := submission.SubmitRequest{
		RequestID: api.RequestID("restore-" + string(token)),
		Origin:    api.OriginExplicit,
		Restored:  true,
		History:   api.HistoryID(historyID),
	}
	if it.OriginKind == string(api.OriginKindRemoteDevice) {
		req.ExcludeOriginDevice = api.DeviceID(it.DeviceID)
	}
	out.OperationID, out.SyncDisposition, out.SyncError = s.sub.DispatchRestored(ctx, auditGen, req, c, !it.SyncBlocked)
	return out, nil
}
