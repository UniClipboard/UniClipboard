package engine

import (
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

func (e *Engine) auditGeneration() int64 {
	if e.audit == nil {
		return 0
	}
	return e.audit.Generation()
}

func (e *Engine) auditHistoryTrace(generation int64, historyID HistoryID, c *contentObj) string {
	if e.audit == nil || generation == 0 || historyID == "" {
		return ""
	}
	ct, sz, cnt := auditContentSummary(c)
	return e.audit.ResolveHistory(generation, audit.TraceSummary{
		Kind:        audit.KindCopy,
		Origin:      "legacy_history",
		EntryType:   "legacy",
		HistoryID:   string(historyID),
		ContentType: ct,
		SizeBytes:   sz,
		ItemCount:   cnt,
		Impact:      audit.ImpactLocalOnly,
		Stages: audit.StageSummary{
			Capture:    audit.StageUnavailable,
			Processing: audit.StageUnavailable,
			Commit:     audit.StageOK,
			Sync:       audit.StageUnavailable,
			Use:        audit.StageUnavailable,
			End:        audit.StageActive,
		},
	})
}

func (e *Engine) auditBeginApply(t *applyTicket, c *contentObj) {
	if e.audit == nil {
		return
	}
	generation := e.auditGeneration()
	historyID := t.history
	origin := "remote"
	if t.rc != nil {
		historyID = t.rc.HistoryID
		if historyID == "" && t.rc.auditGen == generation {
			t.auditTraceID = t.rc.auditTraceID
		}
		if t.rc.ChannelID != "" {
			origin = "external"
		}
	}
	if historyID != "" {
		t.auditTraceID = e.auditHistoryTrace(generation, historyID, c)
	} else if t.auditTraceID == "" {
		// A temporary received item can outlive its audit record after a clear.
		ct, sz, cnt := auditContentSummary(c)
		id := audit.NewID("trc_")
		t.auditTraceID = e.audit.TraceRef(generation, id)
		e.audit.UpsertTrace(audit.TraceSummary{
			Generation:  generation,
			TraceID:     id,
			Kind:        audit.KindCopy,
			Origin:      origin,
			EntryType:   "apply",
			ContentType: ct,
			SizeBytes:   sz,
			ItemCount:   cnt,
			Impact:      audit.ImpactReceived,
			Stages: audit.StageSummary{
				Capture:    audit.StageUnavailable,
				Processing: audit.StageUnavailable,
				Commit:     audit.StageUnavailable,
				Sync:       audit.StageUnavailable,
				Use:        audit.StagePending,
				End:        audit.StageActive,
			},
		})
	}
	t.auditAttemptID = audit.NewID("use_")
	e.audit.AppendStep(t.auditTraceID, audit.StepRecord{
		Stage:     audit.StageUse,
		Type:      audit.StepUseApplyRequested,
		Status:    audit.StepInFlight,
		AtMs:      t.started.UnixMilli(),
		AttemptID: t.auditAttemptID,
	})
	e.audit.UpdateTrace(t.auditTraceID, func(u *audit.TraceUpdate) {
		u.StageUse = audit.StagePending
	})
}

func (e *Engine) auditFinishApply(t *applyTicket, state ApplyState, code Code) {
	if t.auditTraceID == "" {
		return
	}
	tp, status, stage, reason := audit.StepUseApplied, audit.StepOK, audit.StageOK, ""
	switch {
	case t.dead:
		tp, status, stage, reason = audit.StepUseApplyInvalidated, audit.StepUnknown, audit.StageUnknown, audit.ReasonCancelled
	case state == ApplyFailed:
		tp, status, stage, reason = audit.StepUseApplyFailed, audit.StepFailed, audit.StageFailed, auditApplyReason(code)
	case state == ApplyDeferred:
		tp, status, stage = audit.StepUseApplyDeferred, audit.StepSkipped, audit.StageSkipped
		if code != "" {
			reason = auditApplyReason(code)
		}
	}
	e.audit.AppendStep(t.auditTraceID, audit.StepRecord{
		Stage:      audit.StageUse,
		Type:       tp,
		Status:     status,
		AtMs:       time.Now().UnixMilli(),
		DurationMs: time.Since(t.started).Milliseconds(),
		AttemptID:  t.auditAttemptID,
		ReasonCode: reason,
	})
	e.audit.UpdateTrace(t.auditTraceID, func(u *audit.TraceUpdate) {
		u.StageUse = stage
	})
}

func auditApplyReason(code Code) string {
	switch code {
	case CodeConflict:
		return audit.ReasonClipboardConflict
	case CodePermissionDenied:
		return audit.ReasonClipboardPermission
	default:
		return mapEngineCodeToReason(code)
	}
}

type actionAudit struct {
	generation  int64
	sourceTrace string
	attemptID   string
	started     time.Time
	invoked     bool
}

func (a *actionAudit) invoke(e *Engine, run *actionRun) {
	if a.sourceTrace == "" {
		return
	}
	a.invoked = true
	a.attemptID = audit.NewID("use_")
	e.audit.AppendStep(a.sourceTrace, audit.StepRecord{
		Stage:     audit.StageUse,
		Type:      audit.StepUseActionInvoked,
		Status:    audit.StepInFlight,
		ActorID:   string(run.act.plugin.id),
		AttemptID: a.attemptID,
		Meta:      &audit.StepMeta{ActionKey: run.act.key()},
	})
	e.audit.UpdateTrace(a.sourceTrace, func(u *audit.TraceUpdate) {
		u.StageUse = audit.StagePending
	})
}

func (a *actionAudit) finish(e *Engine, run *actionRun, childTrace string, failure *Error) {
	if a.generation == 0 {
		return
	}
	stage, status, reason := audit.StageOK, audit.StepOK, ""
	if failure != nil {
		stage, status, reason = audit.StageFailed, audit.StepFailed, mapEngineCodeToReason(failure.Code)
	}
	if a.sourceTrace == "" {
		id := audit.NewID("trc_")
		a.sourceTrace = e.audit.TraceRef(a.generation, id)
		e.audit.UpsertTrace(audit.TraceSummary{
			Generation: a.generation,
			TraceID:    id,
			Kind:       audit.KindCopy,
			Origin:     "action",
			EntryType:  "action",
			SizeBytes:  -1,
			Impact:     audit.ImpactFailed,
			Stages: audit.StageSummary{
				Capture:    audit.StageUnavailable,
				Processing: audit.StageUnavailable,
				Commit:     audit.StageUnavailable,
				Sync:       audit.StageUnavailable,
				Use:        stage,
				End:        audit.StageTerminated,
			},
		})
	}
	effect := "none"
	if a.invoked && !run.act.hostOwned {
		// The general Action result is text. Text alone cannot attest a provider effect.
		effect = "unknown"
	}
	e.audit.AppendStep(a.sourceTrace, audit.StepRecord{
		Stage:      audit.StageUse,
		Type:       audit.StepUseActionFinished,
		Status:     status,
		DurationMs: time.Since(a.started).Milliseconds(),
		ActorID:    string(run.act.plugin.id),
		AttemptID:  a.attemptID,
		ReasonCode: reason,
		Meta: &audit.StepMeta{
			ActionKey:      run.act.key(),
			ExternalEffect: effect,
			ChildTraceID:   childTrace,
		},
	})
	e.audit.UpdateTrace(a.sourceTrace, func(u *audit.TraceUpdate) {
		u.StageUse = stage
	})
}

func (e *Engine) auditRecordSystem(generation int64, tp audit.StepType, actor, reason string, meta *audit.StepMeta) {
	if generation == 0 {
		return
	}
	tid := audit.NewID("trc_")
	e.audit.UpsertTrace(audit.TraceSummary{
		Generation:    generation,
		TraceID:       tid,
		Kind:          audit.KindSystem,
		Origin:        "system",
		EntryType:     string(tp),
		SizeBytes:     -1,
		Impact:        audit.ImpactSystem,
		PrimaryReason: reason,
	})
	e.audit.AppendStep(e.audit.TraceRef(generation, tid), audit.StepRecord{
		Stage:      audit.StageSystem,
		Type:       tp,
		Status:     audit.StepOK,
		ActorID:    actor,
		ReasonCode: reason,
		Meta:       meta,
	})
}

func (e *Engine) auditDeviceChange(generation int64, step audit.StepType, deviceID, bindingID, backendID string) {
	e.auditRecordSystem(generation, step, deviceID, "", &audit.StepMeta{
		TargetID: deviceID, TargetKind: "device", BindingID: bindingID, BackendID: backendID,
	})
}

func (e *Engine) auditChannelChange(generation int64, step audit.StepType, channelID, backendID string) {
	e.auditRecordSystem(generation, step, channelID, "", &audit.StepMeta{
		TargetID: channelID, TargetKind: "channel", BackendID: backendID,
	})
}

func (e *Engine) auditHistoryRemoval(traceID, reason string) {
	if traceID == "" {
		return
	}
	tp, stage := audit.StepEndHistoryDeleted, audit.StageDeleted
	if reason == audit.ReasonHistoryRetention {
		tp, stage = audit.StepEndHistoryExpired, audit.StageExpired
	}
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageEnd,
		Type:       tp,
		Status:     audit.StepOK,
		ReasonCode: reason,
	})
	e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
		u.StageEnd = stage
	})
}

func (e *Engine) auditHistoryCleanup(generation int64, removed int, reason string) {
	if removed > 0 {
		e.auditRecordSystem(generation, audit.StepHistoryCleanup, "", reason, &audit.StepMeta{RemovedCount: &removed})
	}
}

func (e *Engine) auditExpiredHistory(generation int64, ids []string) {
	if generation == 0 {
		return
	}
	for _, id := range ids {
		e.auditHistoryRemoval(e.audit.HistoryRef(generation, id), audit.ReasonHistoryRetention)
	}
	e.auditHistoryCleanup(generation, len(ids), audit.ReasonHistoryRetention)
}
