package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/audit"
)

type (
	AuditOptions          = observability.AuditOptions
	AuditReceivePath      = audit.ReceivePath
	AuditReceiveTransfer  = audit.ReceiveTransfer
	DiagnosticStage       = observability.DiagnosticStage
	DiagnosticResult      = observability.DiagnosticResult
	DiagnosticBackend     = observability.DiagnosticBackend
	DiagnosticContentKind = observability.DiagnosticContentKind
	DiagnosticRecord      = observability.DiagnosticRecord
	ProductEvent          = observability.ProductEvent
	TraceSpanKind         = observability.TraceSpanKind
	TraceSpanSpec         = observability.TraceSpanSpec
	TraceSpanFinish       = observability.TraceSpanFinish
	Tracer                = observability.Tracer
)

const (
	TraceSpanInternal = observability.TraceSpanInternal
	TraceSpanClient   = observability.TraceSpanClient
	TraceSpanServer   = observability.TraceSpanServer
	TraceSpanProducer = observability.TraceSpanProducer
	TraceSpanConsumer = observability.TraceSpanConsumer
)

func (e *Node) diagnostic(ctx context.Context, r DiagnosticRecord) { e.obs.Diagnostic(ctx, r) }

func diagnosticOutcome(err error) (DiagnosticResult, fault.Code) {
	return observability.DiagnosticOutcome(err)
}

func auditTarget(k delivery.Target) audit.TargetRecord {
	t := audit.TargetRecord{BackendID: string(k.Backend)}
	switch {
	case k.Kind == delivery.TargetRepository:
		t.TargetKind = "repository"
	case k.ProviderOwnedID:
		t.TargetKind = "provider"
	case k.Kind == delivery.TargetGroup:
		t.TargetID, t.TargetKind = k.ID, "channel"
	default:
		t.TargetID, t.TargetKind = k.ID, "device"
	}
	return t
}

func (e *Node) auditTransportPath(k delivery.Target, route, cached string) string {
	if route != string(delivery.RouteP2P) || k.Kind != delivery.TargetDevice {
		return ""
	}
	if cached != "" {
		return cached
	}
	return e.deliv.PeerTransportPath(k.Backend, k.ID)
}

func (e *Node) auditRecordTargetRoute(traceID, attemptID string, k delivery.Target, route delivery.TransportRoute, selectedPath ...string) string {
	var cached string
	if len(selectedPath) > 0 {
		cached = selectedPath[0]
	}
	return e.obs.RecordTargetRoute(traceID, attemptID, auditTarget(k), route, func(effectiveRoute string) string {
		return e.auditTransportPath(k, effectiveRoute, cached)
	})
}

func (e *Node) auditRecordTargetFinal(traceID, attemptID string, opID OperationID, k delivery.Target, t delivery.TargetStatus, cachedPath string) {
	e.obs.RecordTargetFinal(traceID, attemptID, opID, auditTarget(k), t, func(effectiveRoute string) string {
		return e.auditTransportPath(k, effectiveRoute, cachedPath)
	})
}

func (e *Node) auditRecordEnrichment(generation int64, historyID HistoryID, pluginID ids.Plugin, durationMs int64, err error) {
	e.obs.RecordEnrichment(generation, string(historyID), string(pluginID), durationMs, err)
}
