package observability

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/audit"
)

type catchupOutcome struct {
	status audit.StepStatus
	reason string
}

var catchupOutcomes = map[string]catchupOutcome{
	"requested":             {audit.StepOK, ""},
	"accepted":              {audit.StepOK, ""},
	"already_received":      {audit.StepSkipped, audit.ReasonDeduplicated},
	"duplicate":             {audit.StepSkipped, audit.ReasonDeduplicated},
	"superseded":            {audit.StepSkipped, audit.ReasonSuperseded},
	"sync_disabled":         {audit.StepBlocked, audit.ReasonSyncDisabled},
	"permission_denied":     {audit.StepBlocked, audit.ReasonPeerRejected},
	"policy_blocked":        {audit.StepBlocked, audit.ReasonPolicyBlocked},
	"no_candidate":          {audit.StepSkipped, audit.ReasonCandidateUnavailable},
	"candidate_unavailable": {audit.StepSkipped, audit.ReasonCandidateUnavailable},
	"timeout":               {audit.StepFailed, audit.ReasonTimeout},
	"session_ended":         {audit.StepSkipped, audit.ReasonPeerDisconnected},
	"write_failed":          {audit.StepFailed, audit.ReasonCatchupWriteFailed},
	"failed":                {audit.StepFailed, audit.ReasonTransportError},
}

var deferCatchupReasons = map[string]bool{
	audit.ReasonClipboardBaseline:     true,
	audit.ReasonLocalClipboardChanged: true,
	audit.ReasonSuperseded:            true,
	audit.ReasonAutoSyncDisabled:      true,
}

func Catchup(r *audit.Recorder, peer, result string) string {
	generation := r.Generation()
	result = audit.ReconnectCatchupResult(result)
	if generation == 0 || result == "" {
		return ""
	}
	outcome, ok := catchupOutcomes[result]
	if !ok {
		outcome.status = audit.StepSkipped
	}
	return System(r, generation, audit.StepRecord{
		Type: audit.StepReconnectCatchup, Status: outcome.status, ActorID: peer, ReasonCode: outcome.reason,
		Meta: &api.AuditStepMeta{
			Trigger: audit.TriggerReconnectCatchup, Disposition: result,
			TargetID: peer, TargetKind: "device",
		},
	})
}

func DeferCatchup(r *audit.Recorder, ref, reason string) {
	if ref == "" || !deferCatchupReasons[reason] {
		return
	}
	recordUse(r, ref, audit.StepRecord{
		Type: audit.StepUseApplyDeferred, Status: audit.StepSkipped, ReasonCode: reason,
		Meta: &api.AuditStepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}
