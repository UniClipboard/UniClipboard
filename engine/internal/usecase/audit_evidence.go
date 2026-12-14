package usecase

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/audit"
)

func (e *Node) auditGeneration() int64 {
	return e.audit.Generation()
}

func (e *Node) auditHistoryTrace(generation int64, historyID HistoryID, c *content.Object) string {
	if e.audit == nil || generation == 0 || historyID == "" {
		return ""
	}
	header := auditCopy(generation, c)
	header.Origin, header.EntryType = "legacy_history", "legacy"
	header.HistoryID, header.Stages.Commit = string(historyID), audit.StageOK
	return e.audit.ResolveHistory(generation, header)
}

func (e *Node) auditBeginApply(write *applyTicket, c *content.Object) {
	if e.audit == nil {
		return
	}
	generation := e.auditGeneration()
	t := &write.Host
	historyID := HistoryID(write.HistoryID)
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
		header := auditCopy(generation, c)
		header.Origin, header.EntryType, header.Impact = origin, "apply", audit.ImpactReceived
		header.Stages.Use = audit.StagePending
		t.auditTraceID = observability.Start(e.audit, &header)
	}
	t.auditAttemptID = observability.BeginUse(e.audit, t.auditTraceID, audit.StepRecord{
		Type: audit.StepUseApplyRequested, AtMs: t.started.UnixMilli(),
	})
}

func (e *Node) auditFinishApply(write *applyTicket, state ApplyState, code fault.Code) {
	t := &write.Host
	if t.auditTraceID == "" {
		return
	}
	observability.FinishApply(e.audit, t.auditTraceID, t.auditAttemptID, t.started, write.Invalidated(), string(state), auditApplyReason(code))
}

func auditApplyReason(code fault.Code) string {
	switch code {
	case "":
		return ""
	case fault.Conflict:
		return audit.ReasonClipboardConflict
	case fault.PermissionDenied:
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
}

func (a *actionAudit) invoke(e *Node, run *actionRun) {
	if a.sourceTrace == "" {
		return
	}
	a.attemptID = observability.BeginUse(e.audit, a.sourceTrace, audit.StepRecord{
		Type: audit.StepUseActionInvoked, ActorID: string(run.act.plugin.id),
		Meta: &audit.StepMeta{ActionKey: run.act.key()},
	})
}

func (a *actionAudit) finish(e *Node, run *actionRun, childTrace string, failure *fault.Error) {
	if a.generation == 0 {
		return
	}
	a.sourceTrace = observability.FinishAction(e.audit, a.generation, a.sourceTrace, audit.StepRecord{
		ActorID: string(run.act.plugin.id), AttemptID: a.attemptID, ReasonCode: auditFailureReason(failure),
		DurationMs: time.Since(a.started).Milliseconds(),
		Meta:       &audit.StepMeta{ActionKey: run.act.key(), ChildTraceID: childTrace},
	}, run.act.hostOwned)
}

func (e *Node) auditRecordSystem(generation int64, tp audit.StepType, actor, reason string, meta *audit.StepMeta) {
	observability.System(e.audit, generation, audit.StepRecord{
		Type: tp, Status: audit.StepOK, ActorID: actor, ReasonCode: reason, Meta: meta,
	})
}

func (e *Node) auditDeviceChange(generation int64, step audit.StepType, deviceID, bindingID, backendID string) {
	e.auditRecordSystem(generation, step, deviceID, "", &audit.StepMeta{
		TargetID: deviceID, TargetKind: "device", BindingID: bindingID, BackendID: backendID,
	})
}

func (e *Node) auditChannelChange(generation int64, step audit.StepType, channelID, backendID string) {
	e.auditRecordSystem(generation, step, channelID, "", &audit.StepMeta{
		TargetID: channelID, TargetKind: "channel", BackendID: backendID,
	})
}

func (e *Node) auditHistoryRemoval(traceID, reason string) {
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

func (e *Node) auditHistoryCleanup(generation int64, removed int, reason string) {
	if removed > 0 {
		e.auditRecordSystem(generation, audit.StepHistoryCleanup, "", reason, &audit.StepMeta{RemovedCount: &removed})
	}
}

func (e *Node) auditExpiredHistory(generation int64, ids []string) {
	if generation == 0 {
		return
	}
	for _, id := range ids {
		e.auditHistoryRemoval(e.audit.HistoryRef(generation, id), audit.ReasonHistoryRetention)
	}
	e.auditHistoryCleanup(generation, len(ids), audit.ReasonHistoryRetention)
}
