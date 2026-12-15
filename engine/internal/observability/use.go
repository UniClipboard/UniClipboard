package observability

import (
	"cmp"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

// BeginUse binds a single use of an existing copy to its terminal evidence.
func BeginUse(r *audit.Recorder, ref string, step audit.StepRecord) string {
	if ref == "" {
		return ""
	}
	step.AttemptID, step.Status = audit.NewID("use_"), audit.StepInFlight
	recordUse(r, ref, step)
	return step.AttemptID
}

// Use steps have the same terminal status as their stage. Only an in-flight
// step has a different stage name.
func recordUse(r *audit.Recorder, ref string, step audit.StepRecord) {
	step.Stage = audit.StageUse
	stage := audit.StageState(step.Status)
	if step.Status == audit.StepInFlight {
		stage = audit.StagePending
	}
	r.AppendStep(ref, step)
	r.UpdateTrace(ref, func(u *audit.TraceUpdate) { u.StageUse = stage })
}

func FinishApply(r *audit.Recorder, ref, attempt string, started time.Time, invalidated bool, state, reason string) {
	now := time.Now()
	step := audit.StepRecord{
		AttemptID: attempt, AtMs: now.UnixMilli(), DurationMs: now.Sub(started).Milliseconds(),
		Type: audit.StepUseApplied, Status: audit.StepOK,
	}
	switch {
	case invalidated:
		step.Type, step.Status, step.ReasonCode = audit.StepUseApplyInvalidated, audit.StepUnknown, audit.ReasonCancelled
	case state == "failed":
		step.Type, step.Status, step.ReasonCode = audit.StepUseApplyFailed, audit.StepFailed, cmp.Or(reason, audit.ReasonUnknown)
	case state == "deferred":
		step.Type, step.Status, step.ReasonCode = audit.StepUseApplyDeferred, audit.StepSkipped, reason
	}
	recordUse(r, ref, step)
}

func FinishAction(r *audit.Recorder, generation int64, ref string, step audit.StepRecord, hostOwned bool) string {
	step.Type, step.Status = audit.StepUseActionFinished, audit.StepOK
	if step.ReasonCode != "" {
		step.Status = audit.StepFailed
	}
	if ref == "" {
		header := NewCopy(generation)
		header.Origin, header.EntryType, header.Impact = "action", "action", audit.ImpactFailed
		header.Stages.Use, header.Stages.End = audit.StageState(step.Status), audit.StageTerminated
		ref = Start(r, &header)
	}
	step.Meta.ExternalEffect = "none"
	if step.AttemptID != "" && !hostOwned {
		// The returned text cannot attest a provider effect.
		step.Meta.ExternalEffect = "unknown"
	}
	recordUse(r, ref, step)
	return ref
}
