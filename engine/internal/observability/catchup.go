package observability

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/audit"
)

type catchupOutcome struct {
	status audit.StepStatus
	reason string
}

func outcomeFor(result string) catchupOutcome {
	switch result {
	case "requested", "accepted":
		return catchupOutcome{audit.StepOK, ""}
	case "already_received", "duplicate":
		return catchupOutcome{audit.StepSkipped, audit.ReasonDeduplicated}
	case "superseded":
		return catchupOutcome{audit.StepSkipped, audit.ReasonSuperseded}
	case "sync_disabled":
		return catchupOutcome{audit.StepBlocked, audit.ReasonSyncDisabled}
	case "permission_denied":
		return catchupOutcome{audit.StepBlocked, audit.ReasonPeerRejected}
	case "policy_blocked":
		return catchupOutcome{audit.StepBlocked, audit.ReasonPolicyBlocked}
	case "no_candidate", "candidate_unavailable":
		return catchupOutcome{audit.StepSkipped, audit.ReasonCandidateUnavailable}
	case "timeout":
		return catchupOutcome{audit.StepFailed, audit.ReasonTimeout}
	case "session_ended":
		return catchupOutcome{audit.StepSkipped, audit.ReasonPeerDisconnected}
	case "write_failed":
		return catchupOutcome{audit.StepFailed, audit.ReasonCatchupWriteFailed}
	case "failed":
		return catchupOutcome{audit.StepFailed, audit.ReasonTransportError}
	}
	return catchupOutcome{status: audit.StepSkipped}
}

func Catchup(r *audit.Recorder, peer, result string) string {
	generation := r.Generation()
	result = audit.ReconnectCatchupResult(result)
	if generation == 0 || result == "" {
		return ""
	}
	outcome := outcomeFor(result)
	return System(r, generation, audit.StepRecord{
		Type: audit.StepReconnectCatchup, Status: outcome.status, ActorID: peer, ReasonCode: outcome.reason,
		Meta: &api.AuditStepMeta{
			Trigger: audit.TriggerReconnectCatchup, Disposition: result,
			TargetID: peer, TargetKind: "device",
		},
	})
}

func DeferCatchup(r *audit.Recorder, ref, reason string) {
	if ref == "" {
		return
	}
	switch reason {
	case audit.ReasonClipboardBaseline, audit.ReasonLocalClipboardChanged, audit.ReasonSuperseded, audit.ReasonAutoSyncDisabled:
	default:
		return
	}
	recordUse(r, ref, audit.StepRecord{
		Type: audit.StepUseApplyDeferred, Status: audit.StepSkipped, ReasonCode: reason,
		Meta: &api.AuditStepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}
