package delivery

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
)

type CatchupSend struct {
	ID         string
	Connection string
}

// BackendView is what one backend is asked to send: the final content
// filtered by that backend's policy.
type BackendView struct {
	SystemShare      bool
	claimed          map[string]bool
	setup            map[string]lan.SetupResult
	WorkContext      context.Context
	TraceCtx         context.Context
	Set              SendSet
	ID               string
	TsMs             int64
	SendSeq          uint64
	ReconnectCatchup CatchupSend
	Devices          []api.DeviceID
	ExcludeDevice    api.DeviceID
	Manual           bool
	BackendPolicy    api.BackendSyncPolicy
	Filtered         *bool
}

func (v BackendView) AllowsDevice(peerID string) bool {
	if v.claimed[peerID] || v.setup[peerID].Denied {
		return false
	}
	id := api.DeviceID(peerID)
	if v.ExcludeDevice != "" && id == v.ExcludeDevice {
		return false
	}
	return len(v.Devices) == 0 || slices.Contains(v.Devices, id)
}

func (v BackendView) SendIntent() string {
	if v.SystemShare && v.Manual {
		return clip.SendIntentShare
	}
	if v.Manual {
		return clip.SendIntentExplicit
	}
	return clip.SendIntentAutomatic
}

// FilterBinding narrows the immutable submission for one automatic target.
func (v *BackendView) FilterBinding(p api.BindingSyncPolicy) bool {
	effective := policy.ForBinding(v.BackendPolicy, policy.Send, p)
	if effective == v.BackendPolicy {
		return true
	}
	// The backend already removed unsupported representations.
	v.Set = v.Set.Select(effective, true)
	if len(v.Set.Parts) > 0 {
		return true
	}
	if v.Filtered != nil {
		*v.Filtered = true
	}
	return false
}

// SendOp is Delivery's typed operation record for an outbound dispatch.
type SendOp struct {
	Send        *Task
	Unpublished bool
	Op          operations.Operation
}

func (s *SendOp) Retention() (api.RequestID, int64, bool) {
	return s.Op.RequestID, s.Op.UpdatedAtMs, !s.Unpublished && s.Op.Done()
}

func (s *SendOp) Published() bool { return !s.Unpublished }

func (s *SendOp) Snapshot() operations.Operation {
	out := s.Op.Clone()
	if s.Send != nil {
		out.Targets = s.Send.Targets()
	}
	return out
}

// The last published send owns each target and backend disposition until
// its summary is written. A backend-only key identifies the disposition.
// Releasing the owner never restores an older send's right to update it.
type historyTarget struct {
	history api.HistoryID
	target  key
}

// A submission can fail at publication without starting an operation.
// Its immutable result slice stays alive through the history projection.
type summaryOwner struct {
	operation api.OperationID
	failure   *operations.BackendSubmissionResult
}

func (s *Service) claimLocked(id api.HistoryID, k key, owner summaryOwner) {
	if s.syncOwners == nil {
		s.syncOwners = make(map[historyTarget]summaryOwner)
	}
	s.syncOwners[historyTarget{id, k}] = owner
}

func (d *Dispatch) claimTargetLocked(k key) {
	if d.req.HistoryID != "" && !d.req.ReconnectCatchup {
		d.svc.claimLocked(d.req.HistoryID, k, summaryOwner{operation: d.op.Op.ID})
	}
}

func (d *Dispatch) claimBackendsLocked() {
	for _, r := range d.op.Send.Results {
		d.claimTargetLocked(key{Backend: r.BackendID})
	}
}

func failedSummary(results []operations.BackendSubmissionResult) bool {
	return slices.ContainsFunc(results, func(r operations.BackendSubmissionResult) bool { return r.Disposition == api.BackendFailed })
}

// ClaimFailureLocked orders operation-free failures with normal sends at
// publication. A later writer can supersede any subset of these backends.
func (s *Service) ClaimFailureLocked(id api.HistoryID, results []operations.BackendSubmissionResult) {
	if id == "" || !failedSummary(results) {
		return
	}
	for _, r := range results {
		s.claimLocked(id, key{Backend: r.BackendID}, summaryOwner{failure: &results[0]})
	}
}

func (s *Service) releaseSummary(id api.HistoryID, owner summaryOwner, task *Task, results []operations.BackendSubmissionResult) {
	s.rt.Lock()
	defer s.rt.Unlock()
	release := func(k key) {
		target := historyTarget{id, k}
		if s.syncOwners[target] == owner {
			delete(s.syncOwners, target)
		}
	}
	if task != nil {
		for k := range task.index {
			release(k)
		}
	}
	for _, r := range results {
		release(key{Backend: r.BackendID})
	}
}

// A backend can fail before it registers any target. Its disposition has
// its own lifetime, independent of successful targets on other backends.
func (s *Service) currentBackendsLocked(id api.HistoryID, owner summaryOwner, results []operations.BackendSubmissionResult) []operations.BackendSubmissionResult {
	stale := func(r operations.BackendSubmissionResult) bool {
		return s.syncOwners[historyTarget{id, key{Backend: r.BackendID}}] != owner
	}
	if slices.ContainsFunc(results, stale) {
		// Keep the submission and the operation's own results immutable.
		return slices.DeleteFunc(slices.Clone(results), stale)
	}
	return results
}

// RecordSync projects either an active operation or its frozen terminal targets.
// Take the live snapshot inside History's writer. A terminal projection that
// wins the writer first must never be overwritten by a pending snapshot.
func (s *Service) RecordSync(id api.HistoryID, operation api.OperationID, results []operations.BackendSubmissionResult, targets []operations.TargetStatus) {
	owner := summaryOwner{operation: operation}
	if operation == "" {
		if !failedSummary(results) {
			return
		}
		owner.failure = &results[0]
		defer s.releaseSummary(id, owner, nil, results)
	}
	updated := s.hist.WriteSyncSummary(string(id), func(item store.HistoryItem, nowMs int64) (string, map[string]store.BackendSync, []store.TargetSync) {
		s.rt.Lock()
		if operation != "" && targets == nil {
			o := s.LookupSendLocked(operation)
			if o == nil || o.Send == nil {
				s.rt.Unlock()
				return "", nil, nil
			}
			targets = o.Send.targets
		}
		updates := SyncTargetUpdates(targets, nowMs)
		updates = slices.DeleteFunc(updates, func(t store.TargetSync) bool {
			k := key{api.PluginID(t.BackendID), api.SyncTargetKind(t.TargetKind), t.TargetID}
			return s.syncOwners[historyTarget{id, k}] != owner
		})
		results = s.currentBackendsLocked(id, owner, results)
		s.rt.Unlock()
		if len(results) == 0 && len(updates) == 0 {
			return "", nil, nil
		}
		state, backends := SummaryForHistory(item, results, updates)
		return string(state), backends, updates
	})
	if updated {
		s.historyChanged(string(id))
	}
}
