package observability

import (
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/audit"
)

// Register emits the attempt before any targets, then the aggregate start
// step. Project each key directly so a fan-out never needs a second slice.
func Register[T any](r *audit.Recorder, ref string, a audit.AttemptRecord, targets []T, target func(T) audit.TargetRecord) {
	a.StartedMs, a.InFlight = time.Now().UnixMilli(), true
	r.UpsertAttempt(ref, a)
	for _, key := range targets {
		t := target(key)
		t.Status, t.UpdatedMs = "queued", a.StartedMs
		r.UpsertTarget(ref, a.AttemptID, t)
	}
	count := len(targets)
	recordAttempt(r, ref, a, audit.StepRecord{
		Type: audit.StepSyncAttemptStart, Status: audit.StepInFlight, AtMs: a.StartedMs,
		Meta: &api.AuditStepMeta{Trigger: a.Trigger, TargetCount: &count},
	}, audit.TraceUpdate{StageSync: audit.StagePending, Impact: audit.ImpactPending})
}

func Skip(r *audit.Recorder, ref string, a audit.AttemptRecord, status audit.StepStatus) {
	a.StartedMs = time.Now().UnixMilli()
	a.FinishedMs = a.StartedMs
	r.UpsertAttempt(ref, a)
	update := audit.TraceUpdate{StageSync: audit.StageState(status)}
	if status == audit.StepFailed {
		update.Impact = audit.ImpactFailed
	}
	if status == audit.StepFailed || status == audit.StepBlocked {
		update.PrimaryReason = a.ReasonCode
	}
	recordAttempt(r, ref, a, audit.StepRecord{
		Type: audit.StepSyncSkipped, Status: status, AtMs: a.FinishedMs,
		Meta: &api.AuditStepMeta{Disposition: a.Disposition, Trigger: a.Trigger},
	}, update)
}

func recordAttempt(r *audit.Recorder, ref string, a audit.AttemptRecord, step audit.StepRecord, update audit.TraceUpdate) {
	step.Stage, step.AttemptID, step.OperationID = audit.StageSync, a.AttemptID, a.OperationID
	step.ReasonCode, update.UpdatedMs = a.ReasonCode, step.AtMs
	r.AppendStep(ref, step)
	r.UpdateTrace(ref, func(u *audit.TraceUpdate) { *u = update })
}

// Delivery counts only receipt evidence. A discarded receipt confirms
// delivery to a peer, while relay storage alone is still pending.
type Delivery struct {
	total, confirmed, stored, failed int
}

func (d *Delivery) Add(failed bool, receipt audit.ReceiptStage) {
	d.total++
	switch {
	case failed:
		d.failed++
	case receipt == audit.ReceiptRemoteReceived || receipt == audit.ReceiptRemoteDiscarded:
		d.confirmed++
	case receipt == audit.ReceiptRelayStored:
		d.stored++
	}
}

func (d Delivery) outcome() (audit.StepStatus, audit.StageState, audit.Impact) {
	switch {
	case d.failed > 0 && d.failed == d.total:
		return audit.StepFailed, audit.StageFailed, audit.ImpactFailed
	case d.failed > 0:
		return audit.StepFailed, audit.StagePartial, audit.ImpactPartial
	case d.stored > 0 && d.confirmed == 0:
		return audit.StepPending, audit.StagePending, audit.ImpactPending
	case d.stored > 0:
		return audit.StepPending, audit.StagePending, audit.ImpactPartial
	default:
		return audit.StepOK, audit.StageOK, audit.ImpactSynced
	}
}

func (d Delivery) Finish(r *audit.Recorder, ref string, a audit.AttemptRecord, createdMs int64) {
	status, stage, impact := d.outcome()
	r.UpsertAttempt(ref, a)
	recordAttempt(r, ref, a, audit.StepRecord{
		Type: audit.StepSyncAttemptFinish, Status: status, AtMs: a.FinishedMs,
		DurationMs: max(0, a.FinishedMs-createdMs),
		Meta:       &api.AuditStepMeta{ConfirmedCount: &d.confirmed, RelayStoredCount: &d.stored, FailedCount: &d.failed},
	}, audit.TraceUpdate{StageSync: stage, Impact: impact})
}
