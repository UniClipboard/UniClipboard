package usecase

import (
	"cmp"
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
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
func (e *Node) productEvent(ctx context.Context, ev ProductEvent)  { e.obs.ProductEvent(ctx, ev) }
func (e *Node) startSpan(ctx context.Context, spec TraceSpanSpec) (context.Context, func(TraceSpanFinish)) {
	return e.obs.StartSpan(ctx, spec)
}
func (e *Node) inheritTrace(dst, src context.Context) context.Context {
	return e.obs.InheritTrace(dst, src)
}
func (e *Node) traceParent(ctx context.Context) string { return e.obs.TraceParent(ctx) }
func (e *Node) logPipelineFailure(ctx context.Context, stage DiagnosticStage, result DiagnosticResult, backend DiagnosticBackend, kind DiagnosticContentKind, code fault.Code) {
	e.obs.LogPipelineFailure(ctx, stage, result, backend, kind, code)
}
func (e *Node) logReconnectCatchup(result string, elapsed time.Duration) {
	e.obs.LogReconnectCatchup(result, elapsed)
}
func (e *Node) auditCatchupDecision(peer ids.Device, result string) string {
	return e.obs.RecordCatchupDecision(string(peer), result)
}
func (e *Node) auditCatchupReceiveDedup(traceID string) { e.obs.RecordCatchupReceiveDedup(traceID) }
func (e *Node) auditCatchupApplyDeferred(traceID, reason string) {
	e.obs.RecordCatchupApplyDeferred(traceID, reason)
}

func productSource(origin string) string { return observability.ProductSource(origin) }

func diagnosticBackend(id ids.Plugin) DiagnosticBackend {
	return observability.DiagnosticBackendFor(string(id), id == BackendTailcat)
}

func diagnosticOutcome(err error) (DiagnosticResult, fault.Code) {
	return observability.DiagnosticOutcome(err)
}

func receiveFailureOutcome(err error) (DiagnosticResult, fault.Code) {
	return observability.ReceiveFailureOutcome(err)
}

func auditSourceApp(src *content.SourceApplication) (id, platform string) {
	if src == nil {
		return "", ""
	}
	return src.Identifier, src.Platform
}

func auditCopy(generation int64, c *content.Object) audit.TraceSummary {
	header := observability.NewCopy(generation)
	if c != nil {
		describeContent(c, false).Describe(&header)
	}
	return header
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

func (e *Node) auditRecordTargetProgress(traceID, attemptID string, k delivery.Target, route delivery.TransportRoute, stage delivery.ReceiptStage) {
	e.obs.RecordTargetProgress(traceID, attemptID, auditTarget(k), route, stage)
}

func (e *Node) auditRecordTargetFinal(traceID, attemptID string, opID OperationID, k delivery.Target, t delivery.TargetStatus, cachedPath string) {
	e.obs.RecordTargetFinal(traceID, attemptID, opID, auditTarget(k), t, func(effectiveRoute string) string {
		return e.auditTransportPath(k, effectiveRoute, cachedPath)
	})
}

func (e *Node) auditRecordOpFinished(traceID, attemptID string, op Operation) {
	e.obs.RecordOpFinished(traceID, attemptID, op)
}

func (e *Node) auditRecordReceiveRejected(peer string, backend ids.Plugin, route delivery.TransportRoute, kind DiagnosticContentKind, size int64, fileCount int, reason string) {
	e.obs.RecordReceiveRejected(peer, string(backend), string(route), kind, size, fileCount, reason)
}

func (e *Node) auditRecordReceive(t receiveTicket, c *content.Object, procRecs []auditProcessorRecord, policy plugin.Policy, historyID HistoryID, failure *fault.Error) string {
	if t.auditGen == 0 || t.auditGen != e.auditGeneration() {
		return ""
	}
	now := time.Now()
	header := auditCopy(t.auditGen, c)
	header.CreatedMs, header.HistoryID = now.UnixMilli(), string(historyID)
	header.SourceAppID, header.SourceAppPlatform = auditSourceApp(t.sourceApplication)
	header.Origin, header.EntryType = "remote", "receive"
	if t.ephemeral {
		header.Origin, header.EntryType = "external", "transfer"
	} else if t.channel != "" {
		header.Origin = "external"
	}
	meta := &audit.StepMeta{BackendID: string(t.backend), ReceiveTransfer: t.auditTransfer}
	if t.catchup {
		meta.Trigger, header.ParentTraceID = audit.TriggerReconnectCatchup, t.catchupTraceID
	}
	rec := e.obs.Recorder()
	traceID := observability.Admit(rec, &header, audit.StepRecord{
		Type: audit.StepReceiveAdmitted, ActorID: cmp.Or(string(t.source), t.channel),
		DurationMs: max(0, now.Sub(t.started).Milliseconds()), Meta: meta,
	})
	reason := e.sub.AuditRecordProcessing(traceID, procRecs, policy)
	observability.Commit(rec, traceID, string(historyID), policy.Persist, observability.FailureReason(failure), reason, &header)
	return traceID
}

func (e *Node) auditRecordEnrichment(generation int64, historyID HistoryID, pluginID ids.Plugin, durationMs int64, err error) {
	e.obs.RecordEnrichment(generation, string(historyID), string(pluginID), durationMs, err)
}
