package observability

import "github.com/uniclipboard/unic/internal/audit"

func Catchup(r *audit.Recorder, peer, result string) string {
	generation := r.Generation()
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
	return System(r, generation, audit.StepRecord{
		Type: audit.StepReconnectCatchup, Status: status, ActorID: peer, ReasonCode: reason,
		Meta: &audit.StepMeta{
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
		Meta: &audit.StepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}
