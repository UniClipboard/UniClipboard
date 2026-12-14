package observability

import (
	"cmp"
	"time"

	"github.com/uniclipboard/unic/engine/internal/operations"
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

func (t *Target) Select(route operations.TransportRoute) bool {
	t.UpdatedMs, t.Status = time.Now().UnixMilli(), "sending"
	t.step, t.stepStatus, t.Route = audit.StepSyncTargetRoute, audit.StepInFlight, string(route)
	switch route {
	case operations.RouteRelay:
		t.RelayOutcome = audit.RouteAttempted
	case operations.RouteHybrid:
		t.RelayOutcome = audit.RouteAttempted
		fallthrough
	case operations.RouteP2P:
		t.Route, t.P2POutcome = string(operations.RouteP2P), audit.RouteAttempted
	case operations.RouteLANDirect:
		// LAN has its own route and is not evidence of a P2P attempt.
	default:
		return false
	}
	return true
}

func (t *Target) Progress(route operations.TransportRoute, receipt operations.ReceiptStage) {
	t.Status, t.UpdatedMs = "sending", time.Now().UnixMilli()
	t.resolve(route, audit.ReceiptStage(receipt), audit.RouteNone, false)
}

func (t *Target) Finish(route operations.TransportRoute, receipt operations.ReceiptStage, group bool, state operations.TargetState, failure string) {
	t.UpdatedMs, t.Status = time.Now().UnixMilli(), "sent"
	t.step, t.stepStatus = audit.StepSyncTargetResult, audit.StepOK
	stage := audit.ReceiptStage(receipt)
	var fallback audit.RouteOutcome
	switch state {
	case operations.TargetSent:
		if receipt == operations.ReceiptStageRelayStored {
			t.stepStatus, t.ReasonCode = audit.StepPending, audit.ReasonRelayUnconfirmed
		}
	case operations.TargetDiscarded:
		stage = audit.ReceiptRemoteDiscarded
		t.stepStatus, t.ReasonCode = audit.StepBlocked, audit.ReasonRemoteDiscarded
		if failure == audit.ReasonSizeLimit {
			t.ReasonCode = failure
		}
	case operations.TargetSuperseded:
		fallback = audit.RouteCancelled
		t.Status, t.stepStatus, t.ReasonCode = "cancelled", audit.StepSkipped, audit.ReasonCancelled
	case operations.TargetFailed:
		fallback = audit.RouteFailed
		t.Status, t.stepStatus = "failed", audit.StepFailed
		t.ReasonCode = cmp.Or(failure, audit.ReasonTransportError)
	}
	t.resolve(route, stage, fallback, group)
}

// A verified receipt takes precedence over terminal state. Relay storage
// identifies its route even when the transfer also tried a direct path.
func (t *Target) resolve(route operations.TransportRoute, receipt audit.ReceiptStage, outcome audit.RouteOutcome, group bool) {
	switch receipt {
	case audit.ReceiptRemoteReceived, audit.ReceiptRemoteDiscarded, audit.ReceiptLocalWritten:
		outcome = audit.RouteOutcome(receipt)
		if route == operations.RouteRelay && receipt == audit.ReceiptLocalWritten {
			outcome = audit.RouteAttempted
		}
	case audit.ReceiptRelayStored:
		route, outcome = operations.RouteRelay, audit.RouteRelayStored
	default:
		receipt = audit.ReceiptNone
	}
	t.ReceiptStage = receipt
	switch route {
	case operations.RouteRelay:
		t.Route, t.RelayOutcome = string(route), outcome
	case operations.RouteLANDirect:
		t.Route = string(route)
	default:
		t.P2POutcome = outcome
		switch {
		case t.TargetID == "":
			t.Route = ""
		case group:
			t.Route = "channel"
		default:
			t.Route = string(operations.RouteP2P)
		}
	}
}

func (t *Target) Record(r *audit.Recorder, ref, attempt, operation, path string) {
	r.UpsertTarget(ref, attempt, t.TargetRecord)
	meta := &audit.StepMeta{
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
