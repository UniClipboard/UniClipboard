package usecase

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/audit"
)

func (e *Node) auditGeneration() int64 { return e.obs.Generation() }

func (e *Node) auditHistoryTrace(generation int64, historyID HistoryID, c *content.Object) string {
	rec := e.obs.Recorder()
	if rec == nil || generation == 0 || historyID == "" {
		return ""
	}
	header := auditCopy(generation, c)
	header.Origin, header.EntryType = "legacy_history", "legacy"
	header.HistoryID, header.Stages.Commit = string(historyID), audit.StageOK
	return rec.ResolveHistory(generation, header)
}

func (e *Node) auditBeginApply(write *applyTicket, c *content.Object) {
	rec := e.obs.Recorder()
	if rec == nil {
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
		header := auditCopy(generation, c)
		header.Origin, header.EntryType, header.Impact = origin, "apply", audit.ImpactReceived
		header.Stages.Use = audit.StagePending
		t.auditTraceID = observability.Start(rec, &header)
	}
	t.auditAttemptID = observability.BeginUse(rec, t.auditTraceID, audit.StepRecord{
		Type: audit.StepUseApplyRequested, AtMs: t.started.UnixMilli(),
	})
}

func (e *Node) auditFinishApply(write *applyTicket, state ApplyState, code fault.Code) {
	t := &write.Host
	if t.auditTraceID == "" {
		return
	}
	observability.FinishApply(e.obs.Recorder(), t.auditTraceID, t.auditAttemptID, t.started, write.Invalidated(), string(state), observability.ApplyReason(code))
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
	a.attemptID = observability.BeginUse(e.obs.Recorder(), a.sourceTrace, audit.StepRecord{
		Type: audit.StepUseActionInvoked, ActorID: string(run.act.plugin.id),
		Meta: &audit.StepMeta{ActionKey: run.act.key()},
	})
}

func (a *actionAudit) finish(e *Node, run *actionRun, childTrace string, failure *fault.Error) {
	if a.generation == 0 {
		return
	}
	a.sourceTrace = observability.FinishAction(e.obs.Recorder(), a.generation, a.sourceTrace, audit.StepRecord{
		ActorID: string(run.act.plugin.id), AttemptID: a.attemptID, ReasonCode: observability.FailureReason(failure),
		DurationMs: time.Since(a.started).Milliseconds(),
		Meta:       &audit.StepMeta{ActionKey: run.act.key(), ChildTraceID: childTrace},
	}, run.act.hostOwned)
}

func (e *Node) auditDeviceChange(generation int64, step audit.StepType, deviceID, bindingID, backendID string) {
	e.obs.RecordDeviceChange(generation, step, deviceID, bindingID, backendID)
}

func (e *Node) auditChannelChange(generation int64, step audit.StepType, channelID, backendID string) {
	e.obs.RecordChannelChange(generation, step, channelID, backendID)
}

func (e *Node) auditHistoryRemoval(traceID, reason string) {
	e.obs.RecordHistoryRemoval(traceID, reason)
}

func (e *Node) auditHistoryCleanup(generation int64, removed int, reason string) {
	e.obs.RecordHistoryCleanup(generation, removed, reason)
}

func (e *Node) auditExpiredHistory(generation int64, historyIDs []string) {
	e.obs.RecordExpiredHistory(generation, historyIDs)
}
