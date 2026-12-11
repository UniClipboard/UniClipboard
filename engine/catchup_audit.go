package engine

import (
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

func (e *Engine) logReconnectCatchup(result string, elapsed time.Duration) {
	result = audit.ReconnectCatchupResult(result)
	if e.log == nil || result == "" {
		return
	}
	e.log.Debug("sync.reconnect_catchup", "result", result, "duration_ms", max(0, elapsed.Milliseconds()))
}

func (e *Engine) auditCatchupDecision(peer DeviceID, result string) string {
	generation := e.auditGeneration()
	result = audit.ReconnectCatchupResult(result)
	if generation == 0 || result == "" {
		return ""
	}
	status, reason := audit.StepSkipped, ""
	switch result {
	case "requested", "accepted":
		status = audit.StepOK
	case "already_received", "duplicate":
		reason = audit.ReasonDeduplicated
	case "superseded":
		reason = audit.ReasonSuperseded
	case "sync_disabled":
		status, reason = audit.StepBlocked, audit.ReasonSyncDisabled
	case "permission_denied":
		status, reason = audit.StepBlocked, audit.ReasonPeerRejected
	case "policy_blocked":
		status, reason = audit.StepBlocked, audit.ReasonPolicyBlocked
	case "no_candidate", "candidate_unavailable":
		reason = audit.ReasonCandidateUnavailable
	case "timeout":
		status, reason = audit.StepFailed, audit.ReasonTimeout
	case "session_ended":
		reason = audit.ReasonPeerDisconnected
	case "write_failed":
		status, reason = audit.StepFailed, audit.ReasonCatchupWriteFailed
	case "failed":
		status, reason = audit.StepFailed, audit.ReasonTransportError
	}
	id := audit.NewID("trc_")
	traceID := e.audit.TraceRef(generation, id)
	e.audit.UpsertTrace(audit.TraceSummary{
		Generation:    generation,
		TraceID:       id,
		Kind:          audit.KindSystem,
		Origin:        "system",
		EntryType:     string(audit.StepReconnectCatchup),
		SizeBytes:     -1,
		Impact:        audit.ImpactSystem,
		PrimaryReason: reason,
	})
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageSystem,
		Type:       audit.StepReconnectCatchup,
		Status:     status,
		ActorID:    string(peer),
		ReasonCode: reason,
		Meta: &audit.StepMeta{
			Trigger:     audit.TriggerReconnectCatchup,
			Disposition: result,
			TargetID:    string(peer),
			TargetKind:  "device",
		},
	})
	return traceID
}

func (e *Engine) auditCatchupReceiveDedup(traceID string) {
	if traceID == "" {
		return
	}
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageCapture,
		Type:       audit.StepReceiveDedup,
		Status:     audit.StepSkipped,
		ReasonCode: audit.ReasonDeduplicated,
		Meta:       &audit.StepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}

func (e *Engine) auditCatchupApplyDeferred(traceID, reason string) {
	if traceID == "" {
		return
	}
	switch reason {
	case audit.ReasonClipboardBaseline, audit.ReasonLocalClipboardChanged, audit.ReasonSuperseded, audit.ReasonAutoSyncDisabled:
	default:
		return
	}
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageUse,
		Type:       audit.StepUseApplyDeferred,
		Status:     audit.StepSkipped,
		ReasonCode: reason,
		Meta:       &audit.StepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
	e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
		u.StageUse = audit.StageSkipped
	})
}
