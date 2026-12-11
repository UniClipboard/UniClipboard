package engine

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/directory"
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
	SourceApplication *SourceApplication `json:"source_application,omitempty"`
	OSMarker          string             `json:"os_marker,omitempty"`
	ReasonCode        string             `json:"reason_code,omitempty"`
	AtMs              int64              `json:"at_ms,omitempty"`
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

func (e *Engine) notifyAuditChanged() {
	now := time.Now().UnixMilli()
	prev := e.auditLastNotifyMs.Load()
	if now-prev < 150 {
		return
	}
	if !e.auditLastNotifyMs.CompareAndSwap(prev, now) {
		return
	}
	e.commit(EventAudit)
}

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (e *Engine) ListAuditTraces(ctx context.Context, q AuditListQuery) (AuditListResult, error) {
	release, gerr := e.enter(ctx)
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
		}, newErr(CodeUnavailable, "audit query failed")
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
func (e *Engine) GetAuditTrace(ctx context.Context, traceID string) (AuditTraceDetail, bool, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return AuditTraceDetail{}, false, gerr
	}
	defer release()
	if e.audit == nil {
		return AuditTraceDetail{}, false, nil
	}
	detail, ok, err := e.audit.GetTrace(ctx, traceID)
	if err != nil {
		return AuditTraceDetail{}, false, newErr(CodeUnavailable, "audit detail query failed")
	}
	if !ok {
		return AuditTraceDetail{}, false, nil
	}
	return toPublicTraceDetail(detail), true, nil
}

// RecordCaptureBlock records a content-free host pre-read capture block as a
// separate audit trace without reading clipboard content.
func (e *Engine) RecordCaptureBlock(ctx context.Context, rep CaptureBlockReport) (string, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if e.audit == nil {
		return "", nil
	}
	atMs := rep.AtMs
	if atMs <= 0 {
		atMs = time.Now().UnixMilli()
	}
	marker := audit.NormalizeOSMarker(rep.OSMarker)
	reason := rep.ReasonCode
	if reason == "" {
		switch marker {
		case "concealed":
			reason = audit.ReasonConcealedType
		case "transient":
			reason = audit.ReasonTransientType
		case "auto_generated":
			reason = audit.ReasonAutoGenerated
		case "password_manager":
			reason = audit.ReasonPasswordManager
		case "blocked_app":
			reason = audit.ReasonBlockedApp
		default:
			reason = audit.ReasonPolicyBlocked
		}
	}
	appID, appPlatform := auditSourceApp(rep.SourceApplication)

	generation := e.auditGeneration()
	tid := audit.NewID("trc_")
	e.audit.UpsertTrace(audit.TraceSummary{
		Generation:        generation,
		TraceID:           tid,
		Kind:              audit.KindCopy,
		Origin:            "host_block",
		EntryType:         "capture_block",
		SourceAppID:       appID,
		SourceAppPlatform: appPlatform,
		OSMarker:          marker,
		ContentType:       "",
		SizeBytes:         -1,
		Impact:            audit.ImpactBlocked,
		PrimaryReason:     reason,
		CreatedMs:         atMs,
		UpdatedMs:         atMs,
		Stages: audit.StageSummary{
			Capture:    audit.StageBlocked,
			Processing: audit.StageSkipped,
			Commit:     audit.StageSkipped,
			Sync:       audit.StageSkipped,
			Use:        audit.StageUnavailable,
			End:        audit.StageTerminated,
		},
	})
	ref := e.audit.TraceRef(generation, tid)
	e.audit.AppendStep(ref, audit.StepRecord{
		Stage:      audit.StageCapture,
		Type:       audit.StepCaptureBlocked,
		Status:     audit.StepBlocked,
		AtMs:       atMs,
		ReasonCode: reason,
		Meta: &audit.StepMeta{
			OSMarker:    marker,
			SourceAppID: appID,
		},
	})
	e.audit.AppendStep(ref, audit.StepRecord{
		Stage:      audit.StageEnd,
		Type:       audit.StepEndTerminated,
		Status:     audit.StepBlocked,
		AtMs:       atMs,
		ReasonCode: reason,
	})
	return tid, nil
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (e *Engine) FlushAudit(ctx context.Context) error {
	return e.audit.Flush(ctx)
}

// ---- internal recording helpers (non-blocking, safe with nil e.audit) ----

func auditSourceApp(src *SourceApplication) (id, platform string) {
	if src == nil {
		return "", ""
	}
	return src.Identifier, src.Platform
}

func auditContentSummary(c *contentObj) (contentType string, sizeBytes int64, itemCount int) {
	if c == nil {
		return "", -1, 0
	}
	contentType = string(diagnosticKind(c))
	if directoryReference(c) {
		contentType = "directory"
	} else {
		for _, p := range c.parts {
			if p.desc.MIME == directory.MIME {
				contentType = "directory"
				break
			}
		}
	}
	var total int64
	files := 0
	for _, p := range c.parts {
		total += p.desc.Size
		if p.desc.Kind == PartFile {
			files++
		}
	}
	if files > 0 {
		itemCount = files
	} else {
		itemCount = len(c.parts)
	}
	return contentType, total, itemCount
}

func (e *Engine) auditStartSubmission(generation int64, req submissionCommand, c *contentObj) (traceID, attemptID string) {
	if generation == 0 || generation != e.auditGeneration() {
		return "", ""
	}
	nowMs := time.Now().UnixMilli()
	attemptID = audit.NewID("att_")
	if req.history != "" {
		return e.auditHistoryTrace(generation, req.history, c), attemptID
	}

	id := audit.NewID("trc_")
	traceID = e.audit.TraceRef(generation, id)
	origin := "explicit"
	entryType := "commit"
	switch {
	case req.action != nil:
		origin = "action"
		entryType = "action"
	case req.origin == OriginClipboard:
		origin = "local_system"
		entryType = "observe"
	case req.origin == originAutomatic:
		origin = "local_system"
		entryType = "automatic_text"
	}

	ct, sz, cnt := auditContentSummary(c)
	var src *SourceApplication
	if c != nil {
		src = c.source
	}
	appID, appPlatform := auditSourceApp(src)
	e.audit.UpsertTrace(audit.TraceSummary{
		TraceID:           id,
		Kind:              audit.KindCopy,
		Origin:            origin,
		EntryType:         entryType,
		Generation:        generation,
		SourceAppID:       appID,
		SourceAppPlatform: appPlatform,
		ContentType:       ct,
		SizeBytes:         sz,
		ItemCount:         cnt,
		Impact:            audit.ImpactLocalOnly,
		CreatedMs:         nowMs,
		UpdatedMs:         nowMs,
		Stages: audit.StageSummary{
			Capture:    audit.StageOK,
			Processing: audit.StageUnavailable,
			Commit:     audit.StageUnavailable,
			Sync:       audit.StageUnavailable,
			Use:        audit.StageUnavailable,
			End:        audit.StageActive,
		},
	})
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:  audit.StageCapture,
		Type:   audit.StepCaptureAdmitted,
		Status: audit.StepOK,
		AtMs:   nowMs,
		Meta: &audit.StepMeta{
			SourceAppID: appID,
			ContentType: ct,
			SizeBytes:   &sz,
			ItemCount:   &cnt,
		},
	})
	return traceID, attemptID
}

func (e *Engine) auditRecordProcessing(traceID string, recs []auditProcessorRecord, finalPolicy pipelinePolicy) (primaryReason string) {
	if e.audit == nil || traceID == "" {
		return ""
	}
	nowMs := time.Now().UnixMilli()
	stageState := audit.StageOK
	for _, r := range recs {
		stepType := audit.StepProcessorAnnotate
		if r.stage == "guard" {
			stepType = audit.StepProcessorGuard
		}
		status := audit.StepOK
		reason := r.reasonCode
		onErr := "continue"
		if r.blockSync {
			onErr = "block_sync"
		}
		if r.timedOut {
			status = audit.StepFailed
			reason = audit.ReasonTimeout
			if stageState == audit.StageOK {
				stageState = audit.StageWarn
			}
		} else if r.err != nil {
			status = audit.StepFailed
			if reason == "" {
				reason = audit.ReasonPluginError
			}
			if stageState == audit.StageOK {
				stageState = audit.StageWarn
			}
		} else if !r.persistAfter || (!r.syncAfter && r.syncBefore) {
			status = audit.StepBlocked
			if reason == "" {
				reason = audit.ReasonPolicyBlocked
			}
			stageState = audit.StageBlocked
			if primaryReason == "" {
				primaryReason = reason
			}
		}
		meta := &audit.StepMeta{
			ProcessorStage: r.stage,
			Persist:        &r.persistAfter,
			Sync:           &r.syncAfter,
			OnErrorPolicy:  onErr,
		}
		if r.expireSeconds > 0 {
			meta.ExpireSeconds = &r.expireSeconds
		}
		e.audit.AppendStep(traceID, audit.StepRecord{
			Stage:      audit.StageProcessing,
			Type:       stepType,
			Status:     status,
			AtMs:       nowMs,
			DurationMs: r.durationMs,
			ActorID:    r.pluginID,
			ReasonCode: reason,
			Meta:       meta,
		})
	}
	if !finalPolicy.Persist || !finalPolicy.Sync {
		if stageState == audit.StageOK {
			stageState = audit.StageBlocked
		}
	}
	e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
		u.StageProcessing = stageState
		if primaryReason != "" {
			u.PrimaryReason = primaryReason
		}
		u.UpdatedMs = nowMs
	})
	return primaryReason
}

func (e *Engine) auditRecordCommit(traceID string, historyID HistoryID, persist bool, failure *Error, reason string) {
	if e.audit == nil || traceID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	switch {
	case failure != nil:
		rc := mapEngineCodeToReason(failure.Code)
		e.audit.AppendStep(traceID, audit.StepRecord{
			Stage:      audit.StageCommit,
			Type:       audit.StepCommitFailed,
			Status:     audit.StepFailed,
			AtMs:       nowMs,
			DurationMs: 0,
			ReasonCode: rc,
		})
		e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
			u.StageCommit = audit.StageFailed
			u.Impact = audit.ImpactFailed
			u.PrimaryReason = rc
			u.UpdatedMs = nowMs
		})
	case !persist:
		rc := reason
		if rc == "" {
			rc = audit.ReasonPolicyBlocked
		}
		e.audit.AppendStep(traceID, audit.StepRecord{
			Stage:      audit.StageCommit,
			Type:       audit.StepCommitSkipped,
			Status:     audit.StepBlocked,
			AtMs:       nowMs,
			DurationMs: 0,
			ReasonCode: rc,
		})
		e.audit.AppendStep(traceID, audit.StepRecord{
			Stage:      audit.StageEnd,
			Type:       audit.StepEndTerminated,
			Status:     audit.StepBlocked,
			AtMs:       nowMs,
			DurationMs: 0,
			ReasonCode: rc,
		})
		e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
			u.StageCommit = audit.StageBlocked
			u.StageSync = audit.StageBlocked
			u.StageEnd = audit.StageTerminated
			u.Impact = audit.ImpactBlocked
			u.PrimaryReason = rc
			u.UpdatedMs = nowMs
		})
	default:
		e.audit.AppendStep(traceID, audit.StepRecord{
			Stage:      audit.StageCommit,
			Type:       audit.StepCommitStored,
			Status:     audit.StepOK,
			AtMs:       nowMs,
			DurationMs: 0,
		})
		e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
			u.HistoryID = string(historyID)
			u.StageCommit = audit.StageOK
			u.StageEnd = audit.StageActive
			u.UpdatedMs = nowMs
		})
	}
}

func (e *Engine) auditRecordSyncSkipped(traceID, attemptID string, req submissionCommand, disp SyncDisposition, syncErr *Error, reason string) {
	if e.audit == nil || traceID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	trigger := auditTriggerForRequest(req)
	rc := reason
	if rc == "" {
		switch disp {
		case SyncDisabled:
			rc = audit.ReasonSyncDisabled
		case SyncNoTargets:
			rc = audit.ReasonNoTargets
		case SyncNoBackend:
			rc = audit.ReasonNoBackend
		case SyncFailed:
			if syncErr != nil {
				rc = mapEngineCodeToReason(syncErr.Code)
			} else {
				rc = audit.ReasonTransportError
			}
		default:
			rc = audit.ReasonPolicyBlocked
		}
	}
	stepStatus := audit.StepSkipped
	stageSync := audit.StageSkipped
	impact := audit.ImpactLocalOnly
	switch disp {
	case SyncFailed:
		stepStatus = audit.StepFailed
		stageSync = audit.StageFailed
		impact = audit.ImpactFailed
	case SyncDisabled:
		if reason != "" && reason != audit.ReasonAutoSyncDisabled {
			stepStatus = audit.StepBlocked
			stageSync = audit.StageBlocked
		}
	case SyncPolicyFilter:
		if reason == audit.ReasonLargeFileAutoSyncBlocked {
			stepStatus = audit.StepBlocked
			stageSync = audit.StageBlocked
		}
	}
	if attemptID != "" {
		e.audit.UpsertAttempt(traceID, audit.AttemptRecord{
			AttemptID:   attemptID,
			Trigger:     trigger,
			Disposition: string(disp),
			ReasonCode:  rc,
			StartedMs:   nowMs,
			FinishedMs:  nowMs,
			InFlight:    false,
		})
	}
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageSync,
		Type:       audit.StepSyncSkipped,
		Status:     stepStatus,
		AtMs:       nowMs,
		DurationMs: 0,
		AttemptID:  attemptID,
		ReasonCode: rc,
		Meta: &audit.StepMeta{
			Disposition: string(disp),
			Trigger:     trigger,
		},
	})
	e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
		u.StageSync = stageSync
		if impact == audit.ImpactFailed {
			u.Impact = impact
		}
		if stageSync == audit.StageBlocked || stageSync == audit.StageFailed {
			u.PrimaryReason = rc
		}
		u.UpdatedMs = nowMs
	})
}

func (e *Engine) auditRecordOpRegistered(traceID, attemptID string, req submissionCommand, opID OperationID, targets []targetKey) {
	if e.audit == nil || traceID == "" || attemptID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	trigger := auditTriggerForRequest(req)
	e.audit.UpsertAttempt(traceID, audit.AttemptRecord{
		AttemptID:   attemptID,
		OperationID: string(opID),
		Trigger:     trigger,
		Disposition: string(SyncQueued),
		StartedMs:   nowMs,
		InFlight:    true,
	})
	for _, k := range targets {
		id, kind := auditTargetIdentity(k)
		if id == "" {
			continue
		}
		e.audit.UpsertTarget(traceID, attemptID, audit.TargetRecord{
			TargetID:   id,
			TargetKind: kind,
			BackendID:  string(k.backend),
			Status:     "queued",
			UpdatedMs:  nowMs,
		})
	}
	cnt := len(targets)
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:       audit.StageSync,
		Type:        audit.StepSyncAttemptStart,
		Status:      audit.StepInFlight,
		AtMs:        nowMs,
		DurationMs:  0,
		AttemptID:   attemptID,
		OperationID: string(opID),
		Meta: &audit.StepMeta{
			Trigger:     trigger,
			TargetCount: &cnt,
		},
	})
	e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
		u.StageSync = audit.StagePending
		u.Impact = audit.ImpactPending
		u.UpdatedMs = nowMs
	})
}

func auditTargetIdentity(k targetKey) (id, kind string) {
	switch {
	case k.kind == TargetRepository:
		return "", "repository"
	case k.providerOwnedID:
		return "", "provider"
	case k.kind == TargetGroup:
		return k.id, "channel"
	default:
		return k.id, "device"
	}
}

func isKnownTransportPath(path string) bool {
	return path == "direct" || path == "derp" || path == "peer_relay"
}

func (e *Engine) peerTransportPath(backendID PluginID, peerID string) string {
	if peerID == "" || len(e.pluginRegistry.peerBackends) == 0 {
		return ""
	}
	var fallback string
	for _, pb := range e.pluginRegistry.peerBackends {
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

func (e *Engine) auditRecordTargetRoute(traceID, attemptID string, k targetKey, route TransportRoute, selectedPath ...string) string {
	if e.audit == nil || traceID == "" || attemptID == "" || route == "" {
		return ""
	}
	nowMs := time.Now().UnixMilli()
	id, tk := auditTargetIdentity(k)
	tg := audit.TargetRecord{
		TargetID:   id,
		TargetKind: tk,
		BackendID:  string(k.backend),
		Status:     "sending",
		UpdatedMs:  nowMs,
	}
	var routeName string
	switch route {
	case RouteRelay:
		routeName = "relay"
		tg.RelayOutcome = audit.RouteAttempted
	case RouteP2P:
		routeName = "p2p"
		tg.P2POutcome = audit.RouteAttempted
	case RouteLANDirect:
		routeName = string(RouteLANDirect)
	case RouteHybrid:
		routeName = "p2p"
		tg.P2POutcome = audit.RouteAttempted
		tg.RelayOutcome = audit.RouteAttempted
	default:
		return ""
	}
	var transportPath string
	if routeName == "p2p" && k.kind == TargetDevice {
		if len(selectedPath) != 0 {
			transportPath = selectedPath[0]
		}
		if transportPath == "" {
			transportPath = e.peerTransportPath(k.backend, k.id)
		}
	}
	e.audit.UpsertTarget(traceID, attemptID, tg)
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageSync,
		Type:       audit.StepSyncTargetRoute,
		Status:     audit.StepInFlight,
		AtMs:       nowMs,
		DurationMs: 0,
		ActorID:    id,
		AttemptID:  attemptID,
		Meta: &audit.StepMeta{
			TargetID:      id,
			TargetKind:    tk,
			BackendID:     string(k.backend),
			Route:         routeName,
			TransportPath: transportPath,
			RouteOutcome:  string(audit.RouteAttempted),
		},
	})
	return transportPath
}

func applyTargetRouteOutcome(tg *audit.TargetRecord, route TransportRoute, kind SyncTargetKind, state TargetState, rs audit.ReceiptStage) string {
	var outcome audit.RouteOutcome
	switch {
	case rs == audit.ReceiptRemoteReceived:
		outcome = audit.RouteRemoteReceived
	case rs == audit.ReceiptRemoteDiscarded:
		outcome = audit.RouteRemoteDiscarded
	case rs == audit.ReceiptRelayStored:
		tg.RelayOutcome = audit.RouteRelayStored
		return "relay"
	case rs == audit.ReceiptLocalWritten:
		if route == RouteRelay {
			outcome = audit.RouteAttempted
		} else {
			outcome = audit.RouteLocalWritten
		}
	case state == TargetFailed:
		outcome = audit.RouteFailed
	case state == TargetSuperseded:
		outcome = audit.RouteCancelled
	}
	if route == RouteRelay {
		tg.RelayOutcome = outcome
		return "relay"
	}
	if route == RouteLANDirect {
		return string(RouteLANDirect)
	}
	tg.P2POutcome = outcome
	if tg.TargetID == "" {
		return ""
	}
	if kind == TargetGroup {
		return "channel"
	}
	return "p2p"
}

func (e *Engine) auditRecordTargetProgress(traceID, attemptID string, k targetKey, route TransportRoute, stage ReceiptStage) {
	if e.audit == nil || traceID == "" || attemptID == "" || stage == "" {
		return
	}
	id, tk := auditTargetIdentity(k)
	if id == "" {
		return
	}
	rs := mapReceiptStage(stage)
	tg := audit.TargetRecord{
		TargetID:     id,
		TargetKind:   tk,
		BackendID:    string(k.backend),
		Status:       "sending",
		ReceiptStage: rs,
		UpdatedMs:    time.Now().UnixMilli(),
	}
	applyTargetRouteOutcome(&tg, route, k.kind, "", rs)
	e.audit.UpsertTarget(traceID, attemptID, tg)
}

func (e *Engine) auditRecordTargetFinal(traceID, attemptID string, opID OperationID, k targetKey, t TargetStatus, cachedPath string) {
	if e.audit == nil || traceID == "" || attemptID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	targetID, tk := auditTargetIdentity(k)
	rs := mapReceiptStage(t.ReceiptStage)
	status := "sent"
	stepStatus := audit.StepOK
	reason := ""
	switch t.State {
	case TargetSent:
		if rs == audit.ReceiptRelayStored {
			stepStatus = audit.StepPending
			reason = audit.ReasonRelayUnconfirmed
		}
	case TargetDiscarded:
		stepStatus = audit.StepBlocked
		rs = audit.ReceiptRemoteDiscarded
		reason = audit.ReasonRemoteDiscarded
		if t.Error != nil && t.Error.Code == CodeLimitExceeded {
			reason = audit.ReasonSizeLimit
		}
	case TargetSuperseded:
		status = "cancelled"
		stepStatus = audit.StepSkipped
		reason = audit.ReasonCancelled
	case TargetFailed:
		status = "failed"
		stepStatus = audit.StepFailed
		if t.Error != nil {
			reason = mapEngineCodeToReason(t.Error.Code)
		} else {
			reason = audit.ReasonTransportError
		}
	}

	tg := audit.TargetRecord{
		TargetID:     targetID,
		TargetKind:   tk,
		BackendID:    string(t.BackendID),
		Status:       status,
		ReceiptStage: rs,
		ReasonCode:   reason,
		UpdatedMs:    nowMs,
	}
	routeName := applyTargetRouteOutcome(&tg, t.TransportRoute, t.TargetKind, t.State, rs)
	var transportPath string
	if routeName == "p2p" && k.kind == TargetDevice {
		transportPath = cachedPath
		if transportPath == "" {
			transportPath = e.peerTransportPath(k.backend, k.id)
		}
	}
	e.audit.UpsertTarget(traceID, attemptID, tg)
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:       audit.StageSync,
		Type:        audit.StepSyncTargetResult,
		Status:      stepStatus,
		AtMs:        nowMs,
		ActorID:     targetID,
		AttemptID:   attemptID,
		OperationID: string(opID),
		ReasonCode:  reason,
		Meta: &audit.StepMeta{
			TargetID:      targetID,
			TargetKind:    tk,
			BackendID:     string(t.BackendID),
			Route:         routeName,
			TransportPath: transportPath,
			ReceiptStage:  string(rs),
		},
	})
}

func (e *Engine) auditRecordOpFinished(traceID, attemptID string, op Operation) {
	if e.audit == nil || traceID == "" || attemptID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	var confirmed, relayStored, failed int
	for _, t := range op.Targets {
		switch {
		case t.State == TargetFailed:
			failed++
		case t.ReceiptStage == ReceiptStageRemoteReceived || t.ReceiptStage == ReceiptStageRemoteDiscarded:
			confirmed++
		case t.ReceiptStage == ReceiptStageRelayStored:
			relayStored++
		}
	}
	stageSync := audit.StageOK
	impact := audit.ImpactSynced
	stepStatus := audit.StepOK
	switch {
	case failed == len(op.Targets) && len(op.Targets) > 0:
		stageSync = audit.StageFailed
		impact = audit.ImpactFailed
		stepStatus = audit.StepFailed
	case failed > 0:
		stageSync = audit.StagePartial
		impact = audit.ImpactPartial
		stepStatus = audit.StepFailed
	case relayStored > 0 && confirmed == 0:
		stageSync = audit.StagePending
		impact = audit.ImpactPending
		stepStatus = audit.StepPending
	case relayStored > 0:
		stageSync = audit.StagePending
		impact = audit.ImpactPartial
		stepStatus = audit.StepPending
	}

	e.audit.UpsertAttempt(traceID, audit.AttemptRecord{
		AttemptID:   attemptID,
		OperationID: string(op.ID),
		Disposition: string(op.Outcome),
		FinishedMs:  nowMs,
		InFlight:    false,
	})
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:       audit.StageSync,
		Type:        audit.StepSyncAttemptFinish,
		Status:      stepStatus,
		AtMs:        nowMs,
		DurationMs:  max(0, nowMs-op.CreatedAtMs),
		AttemptID:   attemptID,
		OperationID: string(op.ID),
		Meta: &audit.StepMeta{
			ConfirmedCount:   &confirmed,
			RelayStoredCount: &relayStored,
			FailedCount:      &failed,
		},
	})
	e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
		u.StageSync = stageSync
		u.Impact = impact
		u.UpdatedMs = nowMs
	})
}

// auditRecordReceiveRejected records a header-only rejection. No content was
// admitted, so there is no history ID or received body to attach to the trace.
func (e *Engine) auditRecordReceiveRejected(peer string, backend PluginID, route TransportRoute, kind DiagnosticContentKind, size int64, fileCount int, reason string) {
	gen := e.auditGeneration()
	if gen == 0 || e.audit == nil {
		return
	}
	nowMs := time.Now().UnixMilli()
	id := audit.NewID("trc_")
	traceID := e.audit.TraceRef(gen, id)
	ct := audit.NormalizeContentType(string(kind))
	e.audit.UpsertTrace(audit.TraceSummary{
		Generation: gen, TraceID: id, Kind: audit.KindCopy,
		Origin: "remote", EntryType: "receive", ContentType: ct,
		SizeBytes: size, ItemCount: fileCount, Impact: audit.ImpactBlocked,
		PrimaryReason: reason, CreatedMs: nowMs, UpdatedMs: nowMs,
		Stages: audit.StageSummary{
			Capture: audit.StageBlocked, Processing: audit.StageSkipped,
			Commit: audit.StageSkipped, Sync: audit.StageSkipped,
			Use: audit.StageUnavailable, End: audit.StageTerminated,
		},
	})
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage: audit.StageCapture, Type: audit.StepReceiveRejected,
		Status: audit.StepBlocked, AtMs: nowMs, ActorID: peer,
		ReasonCode: reason,
		Meta:       &audit.StepMeta{BackendID: string(backend), Route: string(route), ContentType: ct, SizeBytes: &size, ItemCount: &fileCount},
	})
}

func (e *Engine) auditRecordReceive(t receiveTicket, c *contentObj, procRecs []auditProcessorRecord, policy pipelinePolicy, historyID HistoryID, failure *Error) string {
	if t.auditGen == 0 || t.auditGen != e.auditGeneration() {
		return ""
	}
	now := time.Now()
	nowMs := now.UnixMilli()
	origin := "remote"
	entryType := "receive"
	if t.ephemeral {
		origin = "external"
		entryType = "transfer"
	} else if t.channel != "" {
		origin = "external"
		entryType = "receive"
	}
	ct, sz, cnt := auditContentSummary(c)
	appID, appPlatform := auditSourceApp(t.sourceApplication)
	var trigger, parentTraceID string
	if t.catchup {
		trigger, parentTraceID = audit.TriggerReconnectCatchup, t.catchupTraceID
	}
	id := audit.NewID("trc_")
	traceID := e.audit.TraceRef(t.auditGen, id)
	e.audit.UpsertTrace(audit.TraceSummary{
		Generation:        t.auditGen,
		TraceID:           id,
		Kind:              audit.KindCopy,
		Origin:            origin,
		EntryType:         entryType,
		HistoryID:         string(historyID),
		ParentTraceID:     parentTraceID,
		SourceAppID:       appID,
		SourceAppPlatform: appPlatform,
		ContentType:       ct,
		SizeBytes:         sz,
		ItemCount:         cnt,
		Impact:            audit.ImpactReceived,
		CreatedMs:         nowMs,
		UpdatedMs:         nowMs,
		Stages: audit.StageSummary{
			Capture:    audit.StageOK,
			Processing: audit.StageUnavailable,
			Commit:     audit.StageUnavailable,
			Sync:       audit.StageSkipped,
			Use:        audit.StageUnavailable,
			End:        audit.StageActive,
		},
	})
	actor := string(t.source)
	if actor == "" {
		actor = t.channel
	}
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageCapture,
		Type:       audit.StepReceiveAdmitted,
		Status:     audit.StepOK,
		AtMs:       nowMs,
		DurationMs: max(0, now.Sub(t.started).Milliseconds()),
		ActorID:    actor,
		Meta: &audit.StepMeta{
			BackendID:       string(t.backend),
			ContentType:     ct,
			SizeBytes:       &sz,
			ItemCount:       &cnt,
			ReceiveTransfer: t.auditTransfer,
			Trigger:         trigger,
		},
	})
	reason := e.auditRecordProcessing(traceID, procRecs, policy)
	if failure == nil && !policy.Persist {
		e.audit.AppendStep(traceID, audit.StepRecord{
			Stage:      audit.StageCommit,
			Type:       audit.StepCommitSkipped,
			Status:     audit.StepSkipped,
			ReasonCode: audit.ReasonNotPersisted,
		})
		e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
			u.StageCommit = audit.StageSkipped
		})
		return traceID
	}
	e.auditRecordCommit(traceID, historyID, policy.Persist, failure, reason)
	if failure == nil && policy.Persist {
		e.audit.UpdateTrace(traceID, func(u *audit.TraceUpdate) {
			u.Impact = audit.ImpactReceived
			u.UpdatedMs = nowMs
		})
	}
	return traceID
}

func (e *Engine) auditRecordEnrichment(generation int64, historyID HistoryID, pluginID PluginID, durationMs int64, err error) {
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

func auditTriggerForRequest(req submissionCommand) string {
	switch {
	case req.reconnectCatchup:
		return audit.TriggerReconnectCatchup
	case req.restored:
		return "restore"
	case req.history != "":
		return "history_send"
	case req.origin == OriginExplicit:
		return "explicit"
	default:
		return "auto"
	}
}

func mapReceiptStage(stage ReceiptStage) audit.ReceiptStage {
	switch stage {
	case ReceiptStageLocalWritten:
		return audit.ReceiptLocalWritten
	case ReceiptStageRelayStored:
		return audit.ReceiptRelayStored
	case ReceiptStageRemoteReceived:
		return audit.ReceiptRemoteReceived
	case ReceiptStageRemoteDiscarded:
		return audit.ReceiptRemoteDiscarded
	default:
		return audit.ReceiptNone
	}
}

func mapEngineCodeToReason(code Code) string {
	switch code {
	case CodeSyncDisabled:
		return audit.ReasonSyncDisabled
	case CodeNoTargets:
		return audit.ReasonNoTargets
	case CodeLimitExceeded:
		return audit.ReasonSizeLimit
	case CodeTimeout:
		return audit.ReasonTimeout
	case CodeCancelled:
		return audit.ReasonCancelled
	case CodeSourceChanged:
		return audit.ReasonSourceChanged
	case CodeUnavailable, CodeSuspended, CodeLANUnreachable:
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
		var meta *AuditStepMeta
		if s.Meta != nil {
			m := AuditStepMeta(*s.Meta)
			meta = &m
		}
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
			Meta:        meta,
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
