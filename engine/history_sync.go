package engine

import (
	"context"

	"github.com/uniclipboard/unic/internal/store"
)

// A record's sync summary (history-contract §2): not_requested until a send is
// attempted, pending while targets are in flight, then sent / partial /
// failed. A restart turns pending into interrupted; nothing resumes.

type backendSummary struct {
	state HistorySyncState
	disp  BackendDisposition
	code  Code
}

// summarize derives the per-backend and overall state from the commit
// decisions and the current target states.
func summarize(results []BackendSubmissionResult, targets []TargetStatus) (HistorySyncState, map[PluginID]backendSummary) {
	out := make(map[PluginID]backendSummary, len(results))
	anyPending, anySuccess, anyFailure, anySkipped := false, false, false, false
	for _, r := range results {
		sum := backendSummary{state: HistorySyncNotRequested, disp: r.Disposition}
		switch r.Disposition {
		case BackendFailed:
			sum.state = HistorySyncFailed
			if r.Error != nil {
				sum.code = r.Error.Code
			}
		case BackendPolicyFiltered, BackendAutoFileTooLarge:
			anySkipped = true
		case BackendQueued:
			sent, other, open := 0, 0, 0
			for _, t := range targets {
				if t.BackendID != r.BackendID {
					continue
				}
				switch {
				case !t.State.final():
					open++
				case t.State == TargetSent:
					sent++
				default:
					other++
					if sum.code == "" && t.Error != nil {
						sum.code = t.Error.Code
					}
				}
			}
			switch {
			case open > 0:
				sum.state = HistorySyncPending
			case other == 0 && sent > 0:
				sum.state = HistorySyncSent
			case sent > 0:
				sum.state = HistorySyncPartial
			default:
				sum.state = HistorySyncFailed
			}
		}
		switch sum.state {
		case HistorySyncPending:
			anyPending = true
		case HistorySyncSent:
			anySuccess = true
		case HistorySyncPartial:
			anySuccess, anyFailure = true, true
		case HistorySyncFailed:
			anyFailure = true
		}
		out[r.BackendID] = sum
	}
	switch {
	case anyPending:
		return HistorySyncPending, out
	case anySuccess && (anyFailure || anySkipped):
		return HistorySyncPartial, out
	case anySuccess:
		return HistorySyncSent, out
	case anyFailure:
		return HistorySyncFailed, out
	}
	return HistorySyncNotRequested, out
}

// recordSync writes the summary of a record. Nothing is written when no
// backend was asked to do anything (the default already says not_requested),
// so ordinary local copies do not churn revisions or events.
func (e *Engine) recordSync(id HistoryID, results []BackendSubmissionResult, targets []TargetStatus) {
	touched := false
	for _, r := range results {
		touched = touched || r.Disposition == BackendQueued || r.Disposition == BackendFailed
	}
	if !touched {
		return
	}
	nowMs := historyNow().UnixMilli()
	storeTargets := toStoreTargetSyncs(targets, nowMs)

	e.hist.syncMu.Lock() // the later writer must also hold the newer picture
	defer e.hist.syncMu.Unlock()
	e.hist.mu.Lock()
	mergedTargets := targets
	mergedResults := results
	if existing, err := e.st.GetHistory(string(id), 0, false); err == nil {
		mergedTargets = mergeTargetStatuses(existing.SyncTargets, targets)
		mergedResults = mergeBackendResults(existing.BackendStates, results)
	}
	state, per := summarize(mergedResults, mergedTargets)
	backends := make(map[string]store.BackendSync, len(per))
	for b, s := range per {
		backends[string(b)] = store.BackendSync{State: string(s.state), Disposition: string(s.disp), ErrorCode: string(s.code)}
	}
	_, err := e.st.SetSyncState(string(id), string(state), backends, storeTargets, nowMs)
	e.hist.mu.Unlock()
	if err == nil {
		e.historyChanged(string(id))
	}
}

type targetSyncKey struct {
	backend PluginID
	kind    SyncTargetKind
	id      string
}

func normalizeTargetSync(t TargetStatus) (targetSyncKey, TargetStatus, bool) {
	id := t.TargetID
	kind := t.TargetKind
	if id == "" && t.PeerID != "" {
		id = string(t.PeerID)
	}
	if kind == "" && t.PeerID != "" {
		kind = TargetDevice
	}
	if t.BackendID == "" || id == "" {
		return targetSyncKey{}, TargetStatus{}, false
	}
	t.TargetID = id
	t.TargetKind = kind
	if kind == TargetDevice && t.PeerID == "" {
		t.PeerID = DeviceID(id)
	}
	return targetSyncKey{backend: t.BackendID, kind: kind, id: id}, t, true
}

func toStoreTargetSyncs(targets []TargetStatus, nowMs int64) []store.TargetSync {
	out := make([]store.TargetSync, 0, len(targets))
	seen := make(map[targetSyncKey]int, len(targets))
	for _, raw := range targets {
		key, t, ok := normalizeTargetSync(raw)
		if !ok {
			continue
		}
		var code string
		if t.Error != nil {
			code = string(t.Error.Code)
		}
		rec := store.TargetSync{
			BackendID:      string(t.BackendID),
			TargetKind:     string(t.TargetKind),
			TargetID:       t.TargetID,
			State:          string(t.State),
			ReceiptStage:   string(t.ReceiptStage),
			TransportRoute: string(t.TransportRoute),
			ErrorCode:      code,
			UpdatedMs:      nowMs,
		}
		if idx, exists := seen[key]; exists {
			out[idx] = rec
		} else {
			seen[key] = len(out)
			out = append(out, rec)
		}
	}
	return out
}

func mergeTargetStatuses(existing []store.TargetSync, current []TargetStatus) []TargetStatus {
	if len(existing) == 0 {
		return current
	}
	out := make([]TargetStatus, 0, len(existing)+len(current))
	index := make(map[targetSyncKey]int, len(existing)+len(current))
	for _, prev := range existing {
		t := TargetStatus{
			BackendID:      PluginID(prev.BackendID),
			TargetKind:     SyncTargetKind(prev.TargetKind),
			TargetID:       prev.TargetID,
			State:          TargetState(prev.State),
			ReceiptStage:   ReceiptStage(prev.ReceiptStage),
			TransportRoute: TransportRoute(prev.TransportRoute),
		}
		if t.TargetKind == TargetDevice && t.TargetID != "" {
			t.PeerID = DeviceID(t.TargetID)
		}
		if prev.ErrorCode != "" {
			t.Error = &Error{Code: Code(prev.ErrorCode)}
		}
		key, norm, ok := normalizeTargetSync(t)
		if !ok {
			continue
		}
		index[key] = len(out)
		out = append(out, norm)
	}
	for _, raw := range current {
		key, t, ok := normalizeTargetSync(raw)
		if !ok {
			out = append(out, raw)
			continue
		}
		if idx, exists := index[key]; exists {
			out[idx] = t
		} else {
			index[key] = len(out)
			out = append(out, t)
		}
	}
	return out
}

func mergeBackendResults(existing map[string]store.BackendSync, current []BackendSubmissionResult) []BackendSubmissionResult {
	if len(existing) == 0 {
		return current
	}
	seen := make(map[PluginID]struct{}, len(current))
	out := make([]BackendSubmissionResult, 0, len(existing)+len(current))
	for _, r := range current {
		seen[r.BackendID] = struct{}{}
		out = append(out, r)
	}
	for b, st := range existing {
		pid := PluginID(b)
		if _, ok := seen[pid]; ok {
			continue
		}
		r := BackendSubmissionResult{
			BackendID:   pid,
			Disposition: BackendDisposition(st.Disposition),
		}
		if st.ErrorCode != "" {
			r.Error = &Error{Code: Code(st.ErrorCode)}
		}
		out = append(out, r)
	}
	return out
}

// linkHistory ties a just-dispatched operation to its record and writes the
// first summary (which is already final if every target ended meanwhile).
func (e *Engine) linkHistory(hid HistoryID, opID OperationID, results []BackendSubmissionResult) {
	var targets []TargetStatus
	e.mu.Lock()
	o := e.ops.byID[opID]
	if o != nil {
		changed := o.op.HistoryID != hid
		o.history, o.results = hid, results
		o.op.HistoryID = hid
		targets = append(targets, o.op.Targets...)
		o.recorded = o.op.Phase == PhaseCompleted
		if changed && hid != "" {
			e.commitObjsLocked([]ObjectRef{{Type: "operation", ID: string(o.op.ID)}}, EventOperations)
		}
	}
	e.mu.Unlock()
	e.recordSync(hid, results, targets)
}

// opFinished writes the final summary once, when an operation completed.
func (e *Engine) opFinished(id OperationID) {
	e.mu.Lock()
	o := e.ops.byID[id]
	if o == nil || o.op.Phase != PhaseCompleted {
		e.mu.Unlock()
		return
	}
	cancel := o.cancel
	o.cancel = nil
	if cancel != nil {
		defer cancel()
	}
	var event *ProductEvent
	if o.manual && !o.productRecorded {
		o.productRecorded = true
		result := "failed"
		switch o.op.Outcome {
		case OutcomeSuccess:
			result = "succeeded"
		case OutcomePartial:
			result = "partial"
		case OutcomeSuperseded:
			result = "superseded"
		}
		event = &ProductEvent{Name: "manual_send_completed", Result: result, ContentKind: o.kind}
		for _, t := range o.op.Targets {
			if t.Error != nil {
				event.Code = t.Error.Code
				break
			}
		}
	}
	record := o.history != "" && !o.recorded
	if record {
		o.recorded = true
	}
	auditFinish := o.traceID != "" && !o.auditRecorded
	if auditFinish {
		o.auditRecorded = true
	}
	traceID, attemptID, opSnap := o.traceID, o.attemptID, o.op.clone()
	hid, results, targets := o.history, o.results, append([]TargetStatus(nil), o.op.Targets...)
	e.mu.Unlock()
	if record {
		e.recordSync(hid, results, targets)
	}
	if auditFinish {
		e.auditRecordOpFinished(traceID, attemptID, opSnap)
	}
	if event != nil {
		e.productEvent(context.Background(), *event)
	}
}
