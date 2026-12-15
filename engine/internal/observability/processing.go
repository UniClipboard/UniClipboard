package observability

import (
	"cmp"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

// Processing folds the ordered processor results for one copy. Only the
// bounded failure flags enter the audit layer, never a plugin error.
type Processing struct {
	at     int64
	state  audit.StageState
	reason string
}

type Processor struct {
	Failed, TimedOut, BlockSync bool
	Persist, SyncBefore, Sync   bool
	ExpireSeconds               int64
}

func (p *Processing) Record(r *audit.Recorder, ref string, step audit.StepRecord, result Processor) {
	if p.at == 0 {
		p.at = time.Now().UnixMilli()
	}
	step.Stage, step.AtMs = audit.StageProcessing, p.at
	step.Type, step.Status = audit.StepProcessorAnnotate, audit.StepOK
	if step.Meta.ProcessorStage == "guard" {
		step.Type = audit.StepProcessorGuard
	}
	step.Meta.Persist, step.Meta.Sync = &result.Persist, &result.Sync
	step.Meta.OnErrorPolicy = "continue"
	if result.BlockSync {
		step.Meta.OnErrorPolicy = "block_sync"
	}
	if result.ExpireSeconds > 0 {
		step.Meta.ExpireSeconds = &result.ExpireSeconds
	}

	switch {
	case result.TimedOut || result.Failed:
		step.Status = audit.StepFailed
		step.ReasonCode = cmp.Or(step.ReasonCode, audit.ReasonPluginError)
		if result.TimedOut {
			step.ReasonCode = audit.ReasonTimeout
		}
		p.state = cmp.Or(p.state, audit.StageWarn)
	case !result.Persist || result.SyncBefore && !result.Sync:
		step.Status = audit.StepBlocked
		step.ReasonCode = cmp.Or(step.ReasonCode, audit.ReasonPolicyBlocked)
		p.state = audit.StageBlocked
		p.reason = cmp.Or(p.reason, step.ReasonCode)
	}
	r.AppendStep(ref, step)
}

func (p Processing) Finish(r *audit.Recorder, ref string, persist, sync bool) string {
	// Policy alone must not replace a processor warning or its first block.
	if p.state == "" && (!persist || !sync) {
		p.state = audit.StageBlocked
	}
	r.UpdateTrace(ref, func(u *audit.TraceUpdate) {
		u.StageProcessing = cmp.Or(p.state, audit.StageOK)
		u.PrimaryReason, u.UpdatedMs = p.reason, p.at
	})
	return p.reason
}

// Commit distinguishes a temporary receive from a blocked local copy.
// An admitted receive already carries ImpactReceived and a skipped sync.
func Commit(r *audit.Recorder, ref, historyID string, persist bool, failure, reason string, received *audit.TraceSummary) {
	step := audit.StepRecord{Stage: audit.StageCommit, AtMs: time.Now().UnixMilli()}
	update := audit.TraceUpdate{UpdatedMs: step.AtMs}
	switch {
	case failure != "":
		step.Type, step.Status, step.ReasonCode = audit.StepCommitFailed, audit.StepFailed, failure
		update.Impact, update.PrimaryReason = audit.ImpactFailed, failure
	case persist:
		step.Type, step.Status = audit.StepCommitStored, audit.StepOK
		update.HistoryID, update.StageEnd = historyID, audit.StageActive
	case received != nil:
		// Temporary receive updates have their own enqueue timestamp.
		update.UpdatedMs = 0
		step.Type, step.Status, step.ReasonCode = audit.StepCommitSkipped, audit.StepSkipped, audit.ReasonNotPersisted
	default:
		step.Type, step.Status = audit.StepCommitSkipped, audit.StepBlocked
		step.ReasonCode = cmp.Or(reason, audit.ReasonPolicyBlocked)
		update.Impact, update.PrimaryReason = audit.ImpactBlocked, step.ReasonCode
		update.StageSync, update.StageEnd = audit.StageBlocked, audit.StageTerminated
	}
	r.AppendStep(ref, step)
	if update.StageEnd == audit.StageTerminated {
		terminate(r, ref, step)
	}
	update.StageCommit = audit.StageState(step.Status)
	r.UpdateTrace(ref, func(u *audit.TraceUpdate) { *u = update })
	if received != nil && step.Type == audit.StepCommitStored {
		// Preserve the separate receipt update and its queue accounting.
		r.UpdateTrace(ref, func(u *audit.TraceUpdate) {
			u.Impact, u.UpdatedMs = received.Impact, received.CreatedMs
		})
	}
}
