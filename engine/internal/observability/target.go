package observability

import (
	"cmp"
	"time"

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

func (t *Target) Select(route string) bool {
	t.UpdatedMs, t.Status = time.Now().UnixMilli(), "sending"
	t.step, t.stepStatus, t.Route = audit.StepSyncTargetRoute, audit.StepInFlight, route
	switch route {
	case "relay":
		t.RelayOutcome = audit.RouteAttempted
	case "hybrid":
		t.RelayOutcome = audit.RouteAttempted
		fallthrough
	case "p2p":
		t.Route, t.P2POutcome = "p2p", audit.RouteAttempted
	case "lan_direct":
		// LAN has its own route and is not evidence of a P2P attempt.
	default:
		return false
	}
	return true
}

func (t *Target) Progress(route string, receipt audit.ReceiptStage) {
	t.Status, t.UpdatedMs = "sending", time.Now().UnixMilli()
	t.resolve(route, receipt, audit.RouteNone, false)
}

func (t *Target) Finish(route string, receipt audit.ReceiptStage, group bool, state, failure string) {
	t.UpdatedMs, t.Status = time.Now().UnixMilli(), "sent"
	t.step, t.stepStatus = audit.StepSyncTargetResult, audit.StepOK
	var fallback audit.RouteOutcome
	switch state {
	case "sent":
		if receipt == audit.ReceiptRelayStored {
			t.stepStatus, t.ReasonCode = audit.StepPending, audit.ReasonRelayUnconfirmed
		}
	case "discarded":
		receipt = audit.ReceiptRemoteDiscarded
		t.stepStatus, t.ReasonCode = audit.StepBlocked, audit.ReasonRemoteDiscarded
		if failure == audit.ReasonSizeLimit {
			t.ReasonCode = failure
		}
	case "superseded":
		fallback = audit.RouteCancelled
		t.Status, t.stepStatus, t.ReasonCode = "cancelled", audit.StepSkipped, audit.ReasonCancelled
	case "failed":
		fallback = audit.RouteFailed
		t.Status, t.stepStatus = "failed", audit.StepFailed
		t.ReasonCode = cmp.Or(failure, audit.ReasonTransportError)
	}
	t.resolve(route, receipt, fallback, group)
}

// A verified receipt takes precedence over terminal state. Relay storage
// identifies its route even when the transfer also tried a direct path.
func (t *Target) resolve(route string, receipt audit.ReceiptStage, outcome audit.RouteOutcome, group bool) {
	switch receipt {
	case audit.ReceiptRemoteReceived, audit.ReceiptRemoteDiscarded, audit.ReceiptLocalWritten:
		outcome = audit.RouteOutcome(receipt)
		if route == "relay" && receipt == audit.ReceiptLocalWritten {
			outcome = audit.RouteAttempted
		}
	case audit.ReceiptRelayStored:
		route, outcome = "relay", audit.RouteRelayStored
	default:
		receipt = audit.ReceiptNone
	}
	t.ReceiptStage = receipt
	switch route {
	case "relay":
		t.Route, t.RelayOutcome = route, outcome
	case "lan_direct":
		t.Route = route
	default:
		t.P2POutcome = outcome
		switch {
		case t.TargetID == "":
			t.Route = ""
		case group:
			t.Route = "channel"
		default:
			t.Route = "p2p"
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
