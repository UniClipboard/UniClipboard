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

type auditProcessorRecord struct {
	pluginID      string
	stage         string
	durationMs    int64
	err           error
	timedOut      bool
	blockSync     bool
	persistAfter  bool
	syncBefore    bool
	syncAfter     bool
	expireSeconds int64
	reasonCode    string
}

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

func (e *Node) auditStartSubmission(generation int64, req SubmitRequest, c *content.Object) (traceID, attemptID string) {
	if generation == 0 || generation != e.auditGeneration() {
		return "", ""
	}
	nowMs := time.Now().UnixMilli()
	attemptID = audit.NewID("att_")
	if req.history != "" {
		return e.auditHistoryTrace(generation, req.history, c), attemptID
	}
	header := auditCopy(generation, c)
	header.CreatedMs = nowMs
	switch {
	case req.action != nil:
		header.Origin, header.EntryType = "action", "action"
	case req.Origin == OriginClipboard:
		header.Origin, header.EntryType = "local_system", "observe"
	case req.Origin == originAutomatic:
		header.Origin, header.EntryType = "local_system", "automatic_text"
	default:
		header.Origin, header.EntryType = "explicit", "commit"
	}
	if c != nil {
		header.SourceAppID, header.SourceAppPlatform = auditSourceApp(c.Source)
	}
	return observability.Admit(e.obs.Recorder(), &header, audit.StepRecord{Type: audit.StepCaptureAdmitted}), attemptID
}

func (e *Node) auditRecordProcessing(traceID string, recs []auditProcessorRecord, policy pipelinePolicy) string {
	rec := e.obs.Recorder()
	if traceID == "" || rec == nil {
		return ""
	}
	var processing observability.Processing
	for _, r := range recs {
		processing.Record(rec, traceID, audit.StepRecord{
			DurationMs: r.durationMs, ActorID: r.pluginID, ReasonCode: r.reasonCode,
			Meta: &audit.StepMeta{ProcessorStage: r.stage},
		}, observability.Processor{
			Failed: r.err != nil, TimedOut: r.timedOut, BlockSync: r.blockSync,
			Persist: r.persistAfter, SyncBefore: r.syncBefore, Sync: r.syncAfter, ExpireSeconds: r.expireSeconds,
		})
	}
	return processing.Finish(rec, traceID, policy.Persist, policy.Sync)
}

func (e *Node) auditRecordCommit(traceID string, historyID HistoryID, persist bool, failure *fault.Error, reason string) {
	if rec := e.obs.Recorder(); traceID != "" && rec != nil {
		observability.Commit(rec, traceID, string(historyID), persist, observability.FailureReason(failure), reason, nil)
	}
}

func (e *Node) auditRecordSyncSkipped(traceID, attemptID string, req SubmitRequest, disp SyncDisposition, syncErr *fault.Error, reason string) {
	rec := e.obs.Recorder()
	if rec == nil || traceID == "" {
		return
	}
	status := audit.StepSkipped
	switch disp {
	case SyncFailed:
		status = audit.StepFailed
		reason = cmp.Or(reason, observability.FailureReason(syncErr), audit.ReasonTransportError)
	case SyncDisabled:
		if reason != "" && reason != audit.ReasonAutoSyncDisabled {
			status = audit.StepBlocked
		}
		reason = cmp.Or(reason, audit.ReasonSyncDisabled)
	case SyncNoTargets:
		reason = cmp.Or(reason, audit.ReasonNoTargets)
	case SyncNoBackend:
		reason = cmp.Or(reason, audit.ReasonNoBackend)
	case SyncPolicyFilter:
		if reason == audit.ReasonLargeFileAutoSyncBlocked {
			status = audit.StepBlocked
		}
	}
	observability.Skip(rec, traceID, audit.AttemptRecord{
		AttemptID: attemptID, Trigger: auditTriggerForRequest(req),
		Disposition: string(disp), ReasonCode: cmp.Or(reason, audit.ReasonPolicyBlocked),
	}, status)
}

func (e *Node) hasAuditAttempt(traceID, attemptID string) bool {
	return e.obs.Recorder() != nil && traceID != "" && attemptID != ""
}

func (e *Node) auditRecordOpRegistered(traceID, attemptID string, req SubmitRequest, opID OperationID, targets []delivery.Target) {
	if !e.hasAuditAttempt(traceID, attemptID) {
		return
	}
	observability.Register(e.obs.Recorder(), traceID, audit.AttemptRecord{
		AttemptID: attemptID, OperationID: string(opID),
		Trigger: auditTriggerForRequest(req), Disposition: string(SyncQueued),
	}, targets, auditTarget)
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

func isKnownTransportPath(path string) bool {
	return path == "direct" || path == "derp" || path == "peer_relay"
}

func (e *Node) peerTransportPath(backendID ids.Plugin, peerID string) string {
	if peerID == "" || len(e.peerProcs) == 0 {
		return ""
	}
	var fallback string
	for _, pb := range e.peerProcs {
		if backendID != "" && pb.id != backendID {
			continue
		}
		tp := pb.peerTransportPath(peerID)
		if isKnownTransportPath(tp) {
			return tp
		}
		if tp != "" && fallback == "" {
			fallback = tp
		}
	}
	return fallback
}

func (e *Node) auditTransportPath(k delivery.Target, route, cached string) string {
	if route != string(delivery.RouteP2P) || k.Kind != delivery.TargetDevice {
		return ""
	}
	if cached != "" {
		return cached
	}
	return e.peerTransportPath(k.Backend, k.ID)
}

func (e *Node) auditRecordTargetRoute(traceID, attemptID string, k delivery.Target, route delivery.TransportRoute, selectedPath ...string) string {
	if !e.hasAuditAttempt(traceID, attemptID) || route == "" {
		return ""
	}
	target := observability.Target{TargetRecord: auditTarget(k)}
	if !target.Select(string(route)) {
		return ""
	}
	var cached string
	if len(selectedPath) > 0 {
		cached = selectedPath[0]
	}
	path := e.auditTransportPath(k, target.Route, cached)
	target.Record(e.obs.Recorder(), traceID, attemptID, "", path)
	return path
}

func (e *Node) auditRecordTargetProgress(traceID, attemptID string, k delivery.Target, route delivery.TransportRoute, stage delivery.ReceiptStage) {
	if !e.hasAuditAttempt(traceID, attemptID) || stage == "" {
		return
	}
	target := observability.Target{TargetRecord: auditTarget(k)}
	if target.TargetID != "" {
		target.Progress(string(route), audit.ReceiptStage(stage))
		e.obs.Recorder().UpsertTarget(traceID, attemptID, target.TargetRecord)
	}
}

func (e *Node) auditRecordTargetFinal(traceID, attemptID string, opID OperationID, k delivery.Target, t delivery.TargetStatus, cachedPath string) {
	if !e.hasAuditAttempt(traceID, attemptID) {
		return
	}
	target := observability.Target{TargetRecord: auditTarget(k)}
	target.BackendID = string(t.BackendID)
	target.Finish(string(t.TransportRoute), audit.ReceiptStage(t.ReceiptStage),
		t.TargetKind == delivery.TargetGroup, string(t.State), observability.FailureReason(t.Error))
	path := e.auditTransportPath(k, target.Route, cachedPath)
	target.Record(e.obs.Recorder(), traceID, attemptID, string(opID), path)
}

func (e *Node) auditRecordOpFinished(traceID, attemptID string, op Operation) {
	if !e.hasAuditAttempt(traceID, attemptID) {
		return
	}
	nowMs := time.Now().UnixMilli()
	var aggregate observability.Delivery
	for i := range op.Targets {
		t := &op.Targets[i]
		aggregate.Add(t.State == delivery.TargetFailed, audit.ReceiptStage(t.ReceiptStage))
	}
	aggregate.Finish(e.obs.Recorder(), traceID, audit.AttemptRecord{
		AttemptID: attemptID, OperationID: string(op.ID), Disposition: string(op.Outcome), FinishedMs: nowMs,
	}, op.CreatedAtMs)
}

func (e *Node) auditRecordReceiveRejected(peer string, backend ids.Plugin, route delivery.TransportRoute, kind DiagnosticContentKind, size int64, fileCount int, reason string) {
	e.obs.RecordReceiveRejected(peer, string(backend), string(route), kind, size, fileCount, reason)
}

func (e *Node) auditRecordReceive(t receiveTicket, c *content.Object, procRecs []auditProcessorRecord, policy pipelinePolicy, historyID HistoryID, failure *fault.Error) string {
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
	reason := e.auditRecordProcessing(traceID, procRecs, policy)
	observability.Commit(rec, traceID, string(historyID), policy.Persist, observability.FailureReason(failure), reason, &header)
	return traceID
}

func (e *Node) auditRecordEnrichment(generation int64, historyID HistoryID, pluginID ids.Plugin, durationMs int64, err error) {
	e.obs.RecordEnrichment(generation, string(historyID), string(pluginID), durationMs, err)
}

func auditTriggerForRequest(req SubmitRequest) string {
	switch {
	case req.reconnectCatchup:
		return audit.TriggerReconnectCatchup
	case req.restored:
		return "restore"
	case req.history != "":
		return "history_send"
	case req.Origin == OriginExplicit:
		return "explicit"
	default:
		return "auto"
	}
}
