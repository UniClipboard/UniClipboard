package usecase

import (
	"cmp"
	"context"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/audit"
)

// AuditOptions configures the local audit recorder owned by Engine.
// Zero values use decision 0047 defaults (enabled, 30-day retention, 512 MiB disk target).
type AuditOptions struct {
	// Disabled bypasses audit collection (used by control runs in benchmarks).
	Disabled bool
	// MaxQueueLen overrides the default 1024-event queue bound when > 0.
	MaxQueueLen int
	// MaxEventMetaBytes overrides the default 2048-byte metadata bound when > 0.
	MaxEventMetaBytes int
	// MaxStepsPerTrace overrides the default 128-step bound when > 0.
	MaxStepsPerTrace int
	// MaxDiskBytes overrides the default disk target when positive.
	MaxDiskBytes int64
	// Retention overrides the default 30-day retention when > 0.
	Retention time.Duration
	// BeforeWrite is an optional test hook invoked before each audit batch commit.
	BeforeWrite func(ctx context.Context) error
}

// AuditStageSummary is the 6-stage summary of a clipboard lifecycle trace.
type AuditStageSummary struct {
	Capture    string `json:"capture"`
	Processing string `json:"processing"`
	Commit     string `json:"commit"`
	Sync       string `json:"sync"`
	Use        string `json:"use"`
	End        string `json:"end"`
}

// AuditTraceSummary is an allowlisted list item returned by ListAuditTraces.
type AuditTraceSummary struct {
	TraceID           string            `json:"trace_id"`
	Kind              string            `json:"kind"`
	Origin            string            `json:"origin"`
	EntryType         string            `json:"entry_type,omitempty"`
	HistoryID         string            `json:"history_id,omitempty"`
	ParentTraceID     string            `json:"parent_trace_id,omitempty"`
	RequestID         string            `json:"request_id,omitempty"`
	SourceAppID       string            `json:"source_app_id,omitempty"`
	SourceAppName     string            `json:"source_app_name,omitempty"`
	SourceAppPlatform string            `json:"source_app_platform,omitempty"`
	OSMarker          string            `json:"os_marker,omitempty"`
	ContentType       string            `json:"content_type,omitempty"`
	SizeBytes         int64             `json:"size_bytes"`
	ItemCount         int               `json:"item_count,omitempty"`
	Impact            string            `json:"impact"`
	PrimaryReason     string            `json:"primary_reason,omitempty"`
	Incomplete        bool              `json:"incomplete,omitempty"`
	IncompleteReason  string            `json:"incomplete_reason,omitempty"`
	CreatedMs         int64             `json:"created_ms"`
	UpdatedMs         int64             `json:"updated_ms"`
	Stages            AuditStageSummary `json:"stages"`
	TargetIDs         []string          `json:"target_ids,omitempty"`
	AttemptCount      int               `json:"attempt_count,omitempty"`
	StepCount         int               `json:"step_count,omitempty"`
}

// AuditReceivePath holds accepted transport body bytes, optional chunk count,
// and measured cumulative body reception time. Missing timing means unknown.
type AuditReceivePath = audit.ReceivePath

// AuditReceiveTransfer describes local evidence of the payload path that
// delivered a received clip. Only contributing paths are present.
type AuditReceiveTransfer = audit.ReceiveTransfer

// AuditStepMeta is the strictly allowlisted metadata for one audit step.
type AuditStepMeta struct {
	ProcessorStage   string                `json:"processor_stage,omitempty"`
	Persist          *bool                 `json:"persist,omitempty"`
	Sync             *bool                 `json:"sync,omitempty"`
	ExpireSeconds    *int64                `json:"expire_seconds,omitempty"`
	AddedTags        []string              `json:"added_tags,omitempty"`
	OnErrorPolicy    string                `json:"on_error_policy,omitempty"`
	Deduplicated     *bool                 `json:"deduplicated,omitempty"`
	TargetID         string                `json:"target_id,omitempty"`
	TargetKind       string                `json:"target_kind,omitempty"`
	BackendID        string                `json:"backend_id,omitempty"`
	BindingID        string                `json:"binding_id,omitempty"`
	Route            string                `json:"route,omitempty"`
	TransportPath    string                `json:"transport_path,omitempty"`
	RouteOutcome     string                `json:"route_outcome,omitempty"`
	ReceiptStage     string                `json:"receipt_stage,omitempty"`
	Disposition      string                `json:"disposition,omitempty"`
	Trigger          string                `json:"trigger,omitempty"`
	Replayed         *bool                 `json:"replayed,omitempty"`
	ActionKey        string                `json:"action_key,omitempty"`
	ExternalEffect   string                `json:"external_effect,omitempty"`
	ChildTraceID     string                `json:"child_trace_id,omitempty"`
	ParentTraceID    string                `json:"parent_trace_id,omitempty"`
	OSMarker         string                `json:"os_marker,omitempty"`
	SourceAppID      string                `json:"source_app_id,omitempty"`
	SourceAppName    string                `json:"source_app_name,omitempty"`
	ContentType      string                `json:"content_type,omitempty"`
	SizeBytes        *int64                `json:"size_bytes,omitempty"`
	ItemCount        *int                  `json:"item_count,omitempty"`
	TargetCount      *int                  `json:"target_count,omitempty"`
	ConfirmedCount   *int                  `json:"confirmed_count,omitempty"`
	RelayStoredCount *int                  `json:"relay_stored_count,omitempty"`
	FailedCount      *int                  `json:"failed_count,omitempty"`
	RemovedCount     *int                  `json:"removed_count,omitempty"`
	ReceiveTransfer  *AuditReceiveTransfer `json:"receive_transfer,omitempty"`
}

// AuditStep is one ordered step inside an AuditTraceDetail.
type AuditStep struct {
	Seq         int            `json:"seq"`
	Stage       string         `json:"stage"`
	Type        string         `json:"type"`
	Status      string         `json:"status"`
	AtMs        int64          `json:"at_ms"`
	DurationMs  int64          `json:"duration_ms"`
	ActorID     string         `json:"actor_id,omitempty"`
	AttemptID   string         `json:"attempt_id,omitempty"`
	OperationID string         `json:"operation_id,omitempty"`
	ReasonCode  string         `json:"reason_code,omitempty"`
	Meta        *AuditStepMeta `json:"meta,omitempty"`
}

// AuditTarget records observed P2P and Relay route outcomes and verified receipt stage.
type AuditTarget struct {
	TargetID     string `json:"target_id"`
	TargetKind   string `json:"target_kind"`
	BackendID    string `json:"backend_id"`
	Status       string `json:"status"`
	ReceiptStage string `json:"receipt_stage,omitempty"`
	P2POutcome   string `json:"p2p_outcome,omitempty"`
	RelayOutcome string `json:"relay_outcome,omitempty"`
	ReasonCode   string `json:"reason_code,omitempty"`
	UpdatedMs    int64  `json:"updated_ms"`
}

// AuditAttempt is one accepted send attempt for a trace.
type AuditAttempt struct {
	AttemptID   string        `json:"attempt_id"`
	RequestID   string        `json:"request_id,omitempty"`
	OperationID string        `json:"operation_id,omitempty"`
	Trigger     string        `json:"trigger"`
	Disposition string        `json:"disposition"`
	ReasonCode  string        `json:"reason_code,omitempty"`
	StartedMs   int64         `json:"started_ms"`
	FinishedMs  int64         `json:"finished_ms,omitempty"`
	InFlight    bool          `json:"in_flight,omitempty"`
	Targets     []AuditTarget `json:"targets,omitempty"`
}

// AuditTraceDetail is the full response of GetAuditTrace.
type AuditTraceDetail struct {
	ParentTraceAvailable bool              `json:"parent_trace_available"`
	Trace                AuditTraceSummary `json:"trace"`
	Steps                []AuditStep       `json:"steps"`
	Attempts             []AuditAttempt    `json:"attempts,omitempty"`
	ChildTraceIDs        []string          `json:"child_trace_ids,omitempty"`
}

// AuditGapWindow describes a known collection gap window.
type AuditGapWindow struct {
	StartedMs    int64  `json:"started_ms"`
	EndedMs      int64  `json:"ended_ms"`
	Reason       string `json:"reason"`
	DroppedCount int64  `json:"dropped_count,omitempty"`
}

// AuditAvailability describes local audit collection status.
type AuditAvailability struct {
	Status          string           `json:"status"`
	Degraded        bool             `json:"degraded,omitempty"`
	DroppedCount    int64            `json:"dropped_count,omitempty"`
	QueueDepth      int              `json:"queue_depth,omitempty"`
	QueueCapacity   int              `json:"queue_capacity,omitempty"`
	RetentionDays   int              `json:"retention_days,omitempty"`
	DiskBytes       int64            `json:"disk_bytes,omitempty"`
	DiskLimitBytes  int64            `json:"disk_limit_bytes,omitempty"`
	LastErrorReason string           `json:"last_error_reason,omitempty"`
	Gaps            []AuditGapWindow `json:"gaps,omitempty"`
}

// AuditListQuery filters and paginates ListAuditTraces.
type AuditListQuery struct {
	SinceMs     int64
	UntilMs     int64
	Kind        string
	TraceID     string
	HistoryID   string
	Origin      string
	ContentType string
	TargetID    string
	Impact      string
	ReasonCode  string
	Search      string
	Cursor      string
	Limit       int
}

// AuditListResult is the paginated response of ListAuditTraces.
type AuditListResult struct {
	Traces       []AuditTraceSummary `json:"traces"`
	NextCursor   string              `json:"next_cursor,omitempty"`
	Availability AuditAvailability   `json:"availability"`
}

// CaptureBlockReport records a content-free host pre-read capture block.
type CaptureBlockReport struct {
	SourceApplication *content.SourceApplication `json:"source_application,omitempty"`
	OSMarker          string                     `json:"os_marker,omitempty"`
	ReasonCode        string                     `json:"reason_code,omitempty"`
	AtMs              int64                      `json:"at_ms,omitempty"`
}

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

func openEngineAudit(dataDir string, opts *AuditOptions, onChange func()) (*audit.Recorder, error) {
	if opts != nil && opts.Disabled {
		return nil, nil
	}
	cfg := audit.Config{
		DataDir:  dataDir,
		OnChange: onChange,
	}
	if opts != nil {
		cfg.MaxQueueLen = opts.MaxQueueLen
		cfg.MaxEventMetaBytes = opts.MaxEventMetaBytes
		cfg.MaxStepsPerTrace = opts.MaxStepsPerTrace
		cfg.MaxDiskBytes = opts.MaxDiskBytes
		cfg.Retention = opts.Retention
		cfg.BeforeWrite = opts.BeforeWrite
	}
	return audit.Open(cfg)
}

func (e *Node) notifyAuditChanged() {
	if e.auditChangeWindow.Due(time.Now()) {
		e.commit(EventAudit)
	}
}

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (e *Node) ListAuditTraces(ctx context.Context, q AuditListQuery) (AuditListResult, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditListResult{}, gerr
	}
	defer release()
	if e.audit == nil {
		return AuditListResult{
			Traces:       []AuditTraceSummary{},
			Availability: AuditAvailability{Status: "unavailable"},
		}, nil
	}
	res, err := e.audit.ListTraces(ctx, toAuditListQuery(q))
	if err != nil {
		return AuditListResult{
			Traces:       []AuditTraceSummary{},
			Availability: toPublicAvailability(res.Availability),
		}, fault.New(fault.Unavailable, "audit query failed")
	}
	out := AuditListResult{
		Traces:       make([]AuditTraceSummary, len(res.Traces)),
		NextCursor:   res.NextCursor,
		Availability: toPublicAvailability(res.Availability),
	}
	for i, tr := range res.Traces {
		out.Traces[i] = toPublicTraceSummary(tr)
	}
	return out, nil
}

// GetAuditTrace returns one allowlisted audit trace with its ordered steps and attempts.
func (e *Node) GetAuditTrace(ctx context.Context, traceID string) (AuditTraceDetail, bool, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditTraceDetail{}, false, gerr
	}
	defer release()
	detail, ok, err := e.audit.GetTrace(ctx, traceID)
	if err != nil {
		return AuditTraceDetail{}, false, fault.New(fault.Unavailable, "audit detail query failed")
	}
	if !ok {
		return AuditTraceDetail{}, false, nil
	}
	return toPublicTraceDetail(detail), true, nil
}

// RecordCaptureBlock records a content-free host pre-read capture block as a
// separate audit trace without reading clipboard content.
func (e *Node) RecordCaptureBlock(ctx context.Context, rep CaptureBlockReport) (string, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if e.audit == nil {
		return "", nil
	}
	header := audit.TraceSummary{
		Generation: e.auditGeneration(), Origin: "host_block", EntryType: "capture_block",
		SizeBytes: -1, OSMarker: rep.OSMarker, PrimaryReason: rep.ReasonCode, CreatedMs: rep.AtMs,
	}
	header.SourceAppID, header.SourceAppPlatform = auditSourceApp(rep.SourceApplication)
	return observability.Block(e.audit, &header, audit.StepRecord{Type: audit.StepCaptureBlocked}), nil
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (e *Node) FlushAudit(ctx context.Context) error {
	return e.audit.Flush(ctx)
}

// ---- internal recording helpers (non-blocking, safe with nil e.audit) ----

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
	return observability.Admit(e.audit, &header, audit.StepRecord{Type: audit.StepCaptureAdmitted}), attemptID
}

func (e *Node) auditRecordProcessing(traceID string, recs []auditProcessorRecord, policy pipelinePolicy) string {
	if traceID == "" || e.audit == nil {
		return ""
	}
	var processing observability.Processing
	for _, r := range recs {
		processing.Record(e.audit, traceID, audit.StepRecord{
			DurationMs: r.durationMs, ActorID: r.pluginID, ReasonCode: r.reasonCode,
			Meta: &audit.StepMeta{ProcessorStage: r.stage},
		}, observability.Processor{
			Failed: r.err != nil, TimedOut: r.timedOut, BlockSync: r.blockSync,
			Persist: r.persistAfter, SyncBefore: r.syncBefore, Sync: r.syncAfter, ExpireSeconds: r.expireSeconds,
		})
	}
	return processing.Finish(e.audit, traceID, policy.Persist, policy.Sync)
}

func auditFailureReason(failure *fault.Error) string {
	if failure == nil {
		return ""
	}
	return mapEngineCodeToReason(failure.Code)
}

func (e *Node) auditRecordCommit(traceID string, historyID HistoryID, persist bool, failure *fault.Error, reason string) {
	if traceID != "" && e.audit != nil {
		observability.Commit(e.audit, traceID, string(historyID), persist, auditFailureReason(failure), reason, nil)
	}
}

func (e *Node) auditRecordSyncSkipped(traceID, attemptID string, req SubmitRequest, disp SyncDisposition, syncErr *fault.Error, reason string) {
	if e.audit == nil || traceID == "" {
		return
	}
	status := audit.StepSkipped
	switch disp {
	case SyncFailed:
		status = audit.StepFailed
		reason = cmp.Or(reason, auditFailureReason(syncErr), audit.ReasonTransportError)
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
	observability.Skip(e.audit, traceID, audit.AttemptRecord{
		AttemptID: attemptID, Trigger: auditTriggerForRequest(req),
		Disposition: string(disp), ReasonCode: cmp.Or(reason, audit.ReasonPolicyBlocked),
	}, status)
}

// A skipped submission can lack an attempt ID. Registered operations and
// all subsequent target observations require both references.
func (e *Node) hasAuditAttempt(traceID, attemptID string) bool {
	return e.audit != nil && traceID != "" && attemptID != ""
}

func (e *Node) auditRecordOpRegistered(traceID, attemptID string, req SubmitRequest, opID OperationID, targets []delivery.Target) {
	if !e.hasAuditAttempt(traceID, attemptID) {
		return
	}
	observability.Register(e.audit, traceID, audit.AttemptRecord{
		AttemptID: attemptID, OperationID: string(opID),
		Trigger: auditTriggerForRequest(req), Disposition: string(SyncQueued),
	}, targets, auditTarget)
}

// Never pass a provider-owned or repository target ID into audit evidence.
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
	target.Record(e.audit, traceID, attemptID, "", path)
	return path
}

func (e *Node) auditRecordTargetProgress(traceID, attemptID string, k delivery.Target, route delivery.TransportRoute, stage delivery.ReceiptStage) {
	if !e.hasAuditAttempt(traceID, attemptID) || stage == "" {
		return
	}
	target := observability.Target{TargetRecord: auditTarget(k)}
	if target.TargetID != "" {
		target.Progress(string(route), audit.ReceiptStage(stage))
		e.audit.UpsertTarget(traceID, attemptID, target.TargetRecord)
	}
}

func (e *Node) auditRecordTargetFinal(traceID, attemptID string, opID OperationID, k delivery.Target, t delivery.TargetStatus, cachedPath string) {
	if !e.hasAuditAttempt(traceID, attemptID) {
		return
	}
	target := observability.Target{TargetRecord: auditTarget(k)}
	target.BackendID = string(t.BackendID)
	target.Finish(string(t.TransportRoute), audit.ReceiptStage(t.ReceiptStage),
		t.TargetKind == delivery.TargetGroup, string(t.State), auditFailureReason(t.Error))
	path := e.auditTransportPath(k, target.Route, cachedPath)
	target.Record(e.audit, traceID, attemptID, string(opID), path)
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
	aggregate.Finish(e.audit, traceID, audit.AttemptRecord{
		AttemptID: attemptID, OperationID: string(op.ID), Disposition: string(op.Outcome), FinishedMs: nowMs,
	}, op.CreatedAtMs)
}

// auditRecordReceiveRejected records a header-only rejection. No content was
// admitted, so there is no history ID or received body to attach to the trace.
func (e *Node) auditRecordReceiveRejected(peer string, backend ids.Plugin, route delivery.TransportRoute, kind DiagnosticContentKind, size int64, fileCount int, reason string) {
	gen := e.auditGeneration()
	if gen == 0 {
		return
	}
	observability.Block(e.audit, &audit.TraceSummary{
		Generation: gen, Origin: "remote", EntryType: "receive", ContentType: string(kind),
		SizeBytes: size, ItemCount: fileCount, PrimaryReason: reason,
	}, audit.StepRecord{
		Type: audit.StepReceiveRejected, ActorID: peer,
		Meta: &audit.StepMeta{BackendID: string(backend), Route: string(route)},
	})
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
	traceID := observability.Admit(e.audit, &header, audit.StepRecord{
		Type: audit.StepReceiveAdmitted, ActorID: cmp.Or(string(t.source), t.channel),
		DurationMs: max(0, now.Sub(t.started).Milliseconds()), Meta: meta,
	})
	reason := e.auditRecordProcessing(traceID, procRecs, policy)
	observability.Commit(e.audit, traceID, string(historyID), policy.Persist, auditFailureReason(failure), reason, &header)
	return traceID
}

func (e *Node) auditRecordEnrichment(generation int64, historyID HistoryID, pluginID ids.Plugin, durationMs int64, err error) {
	traceID := e.audit.HistoryRef(generation, string(historyID))
	if traceID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	st := audit.StepRecord{
		Stage:      audit.StageProcessing,
		Type:       audit.StepEnrichCompleted,
		Status:     audit.StepOK,
		AtMs:       nowMs,
		DurationMs: durationMs,
		ActorID:    string(pluginID),
		Meta:       &audit.StepMeta{ProcessorStage: "enricher"},
	}
	if err != nil {
		st.Type = audit.StepEnrichFailed
		st.Status = audit.StepFailed
		st.ReasonCode = audit.ReasonPluginError
	}
	e.audit.AppendStep(traceID, st)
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

func mapEngineCodeToReason(code fault.Code) string {
	switch code {
	case fault.SyncDisabled:
		return audit.ReasonSyncDisabled
	case fault.NoTargets:
		return audit.ReasonNoTargets
	case fault.LimitExceeded:
		return audit.ReasonSizeLimit
	case fault.Timeout:
		return audit.ReasonTimeout
	case fault.Cancelled:
		return audit.ReasonCancelled
	case fault.SourceChanged:
		return audit.ReasonSourceChanged
	case fault.Unavailable, fault.Suspended, fault.LANUnreachable:
		return audit.ReasonTransportError
	default:
		return audit.ReasonUnknown
	}
}

// ---- DTO conversions ----

func toPublicTraceSummary(t audit.TraceSummary) AuditTraceSummary {
	return AuditTraceSummary{
		TraceID:           t.TraceID,
		Kind:              string(t.Kind),
		Origin:            t.Origin,
		EntryType:         t.EntryType,
		HistoryID:         t.HistoryID,
		ParentTraceID:     t.ParentTraceID,
		RequestID:         t.RequestID,
		SourceAppID:       t.SourceAppID,
		SourceAppName:     t.SourceAppName,
		SourceAppPlatform: t.SourceAppPlatform,
		OSMarker:          t.OSMarker,
		ContentType:       t.ContentType,
		SizeBytes:         t.SizeBytes,
		ItemCount:         t.ItemCount,
		Impact:            string(t.Impact),
		PrimaryReason:     t.PrimaryReason,
		Incomplete:        t.Incomplete,
		IncompleteReason:  t.IncompleteReason,
		CreatedMs:         t.CreatedMs,
		UpdatedMs:         t.UpdatedMs,
		Stages: AuditStageSummary{
			Capture:    string(t.Stages.Capture),
			Processing: string(t.Stages.Processing),
			Commit:     string(t.Stages.Commit),
			Sync:       string(t.Stages.Sync),
			Use:        string(t.Stages.Use),
			End:        string(t.Stages.End),
		},
		TargetIDs:    t.TargetIDs,
		AttemptCount: t.AttemptCount,
		StepCount:    t.StepCount,
	}
}

func toPublicTraceDetail(d audit.TraceDetail) AuditTraceDetail {
	steps := make([]AuditStep, len(d.Steps))
	for i, s := range d.Steps {
		// Each query decodes fresh metadata per row. The pointer conversion
		// keeps the public named type and requires matching layouts at compile time.
		steps[i] = AuditStep{
			Seq:         s.Seq,
			Stage:       string(s.Stage),
			Type:        string(s.Type),
			Status:      string(s.Status),
			AtMs:        s.AtMs,
			DurationMs:  s.DurationMs,
			ActorID:     s.ActorID,
			AttemptID:   s.AttemptID,
			OperationID: s.OperationID,
			ReasonCode:  s.ReasonCode,
			Meta:        (*AuditStepMeta)(s.Meta),
		}
	}
	attempts := make([]AuditAttempt, len(d.Attempts))
	for i, a := range d.Attempts {
		targets := make([]AuditTarget, len(a.Targets))
		for j, tg := range a.Targets {
			targets[j] = AuditTarget{
				TargetID:     tg.TargetID,
				TargetKind:   tg.TargetKind,
				BackendID:    tg.BackendID,
				Status:       tg.Status,
				ReceiptStage: string(tg.ReceiptStage),
				P2POutcome:   string(tg.P2POutcome),
				RelayOutcome: string(tg.RelayOutcome),
				ReasonCode:   tg.ReasonCode,
				UpdatedMs:    tg.UpdatedMs,
			}
		}
		attempts[i] = AuditAttempt{
			AttemptID:   a.AttemptID,
			RequestID:   a.RequestID,
			OperationID: a.OperationID,
			Trigger:     a.Trigger,
			Disposition: a.Disposition,
			ReasonCode:  a.ReasonCode,
			StartedMs:   a.StartedMs,
			FinishedMs:  a.FinishedMs,
			InFlight:    a.InFlight,
			Targets:     targets,
		}
	}
	return AuditTraceDetail{
		ParentTraceAvailable: d.ParentTraceAvailable,
		Trace:                toPublicTraceSummary(d.Trace),
		Steps:                steps,
		Attempts:             attempts,
		ChildTraceIDs:        d.ChildTraceIDs,
	}
}

func toPublicAvailability(a audit.Availability) AuditAvailability {
	gaps := make([]AuditGapWindow, len(a.Gaps))
	for i, g := range a.Gaps {
		gaps[i] = AuditGapWindow(g)
	}
	return AuditAvailability{
		Status:          a.Status,
		Degraded:        a.Degraded,
		DroppedCount:    a.DroppedCount,
		QueueDepth:      a.QueueDepth,
		QueueCapacity:   a.QueueCapacity,
		RetentionDays:   a.RetentionDays,
		DiskBytes:       a.DiskBytes,
		DiskLimitBytes:  a.DiskLimitBytes,
		LastErrorReason: a.LastErrorReason,
		Gaps:            gaps,
	}
}
