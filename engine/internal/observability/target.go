package observability

import (
	"cmp"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/audit"
)

// Target describes one route or receipt observation. The caller supplies
// only an audit-safe identity, even for targets with no persistent row.
type Target struct {
	audit.TargetRecord
	Route      string
	step       audit.StepType
	stepStatus audit.StepStatus
}

func (t *Target) Select(route api.TransportRoute) bool {
	t.UpdatedMs, t.Status = time.Now().UnixMilli(), "sending"
	t.step, t.stepStatus, t.Route = audit.StepSyncTargetRoute, audit.StepInFlight, string(route)
	switch route {
	case api.RouteRelay:
		t.RelayOutcome = audit.RouteAttempted
	case api.RouteHybrid:
		t.RelayOutcome = audit.RouteAttempted
		fallthrough
	case api.RouteP2P:
		t.Route, t.P2POutcome = string(api.RouteP2P), audit.RouteAttempted
	case api.RouteLANDirect:
		// LAN has its own route and is not evidence of a P2P attempt.
	default:
		return false
	}
	return true
}

func (t *Target) Progress(route api.TransportRoute, receipt api.ReceiptStage) {
	t.Status, t.UpdatedMs = "sending", time.Now().UnixMilli()
	t.resolve(route, audit.ReceiptStage(receipt), audit.RouteNone, false)
}

func (t *Target) Finish(route api.TransportRoute, receipt api.ReceiptStage, group bool, state api.TargetState, failure string) {
	t.UpdatedMs, t.Status = time.Now().UnixMilli(), "sent"
	t.step, t.stepStatus = audit.StepSyncTargetResult, audit.StepOK
	stage := audit.ReceiptStage(receipt)
	var fallback audit.RouteOutcome
	switch state {
	case api.TargetSent:
		if receipt == api.ReceiptStageRelayStored {
			t.stepStatus, t.ReasonCode = audit.StepPending, audit.ReasonRelayUnconfirmed
		}
	case api.TargetDiscarded:
		stage = audit.ReceiptRemoteDiscarded
		t.stepStatus, t.ReasonCode = audit.StepBlocked, audit.ReasonRemoteDiscarded
		if failure == audit.ReasonSizeLimit {
			t.ReasonCode = failure
		}
	case api.TargetSuperseded:
		fallback = audit.RouteCancelled
		t.Status, t.stepStatus, t.ReasonCode = "cancelled", audit.StepSkipped, audit.ReasonCancelled
	case api.TargetFailed:
		fallback = audit.RouteFailed
		t.Status, t.stepStatus = "failed", audit.StepFailed
		t.ReasonCode = cmp.Or(failure, audit.ReasonTransportError)
	}
	t.resolve(route, stage, fallback, group)
}

// A verified receipt takes precedence over terminal state. Relay storage
// identifies its route even when the transfer also tried a direct path.
func (t *Target) resolve(route api.TransportRoute, receipt audit.ReceiptStage, outcome audit.RouteOutcome, group bool) {
	switch receipt {
	case audit.ReceiptRemoteReceived, audit.ReceiptRemoteDiscarded, audit.ReceiptLocalWritten:
		outcome = audit.RouteOutcome(receipt)
		if route == api.RouteRelay && receipt == audit.ReceiptLocalWritten {
			outcome = audit.RouteAttempted
		}
	case audit.ReceiptRelayStored:
		route, outcome = api.RouteRelay, audit.RouteRelayStored
	default:
		receipt = audit.ReceiptNone
	}
	t.ReceiptStage = receipt
	// A failure before route selection provides no evidence of a P2P attempt.
	if route == "" && receipt == audit.ReceiptNone && !group {
		return
	}
	switch route {
	case api.RouteRelay:
		t.Route, t.RelayOutcome = string(route), outcome
	case api.RouteLANDirect:
		t.Route = string(route)
	default:
		t.P2POutcome = outcome
		switch {
		case t.TargetID == "":
			t.Route = ""
		case group:
			t.Route = "channel"
		default:
			t.Route = string(api.RouteP2P)
		}
	}
}

func (t *Target) Record(r *audit.Recorder, ref, attempt, operation, path string) {
	// A fallback explains selection only. It must not overwrite the receipt reason.
	record := t.TargetRecord
	if t.step == audit.StepSyncTargetRoute {
		record.ReasonCode = ""
	}
	r.UpsertTarget(ref, attempt, record)
	meta := &api.AuditStepMeta{
		TargetID: t.TargetID, TargetKind: t.TargetKind, BackendID: t.BackendID,
		Route: t.Route, TransportPath: path, ReceiptStage: string(t.ReceiptStage),
	}
	if t.step == audit.StepSyncTargetRoute {
		meta.RouteOutcome = string(audit.RouteAttempted)
	}
	r.AppendStep(ref, audit.StepRecord{
		Stage: audit.StageSync, Type: t.step, Status: t.stepStatus, AtMs: t.UpdatedMs,
		ActorID: t.TargetID, AttemptID: attempt, OperationID: operation,
		ReasonCode: t.ReasonCode, Meta: meta,
	})
}
