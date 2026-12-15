package engine

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/observability"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
)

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

// AuditPluginPerfQuery filters the local plugin performance telemetry snapshot.
type AuditPluginPerfQuery struct {
	Window  string // "15m", "1h", "24h", "7d" (default "1h")
	Runtime string // "", "all", "proc", "lua", "builtin"
	SinceMs int64
	UntilMs int64
}

// AuditPluginPerfSeries holds aggregated CPU/memory statistics and retained
// time-series points for a single process or plugin over the requested window.
type AuditPluginPerfSeries struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Runtime            string    `json:"runtime"` // "proc", "lua", "builtin"
	PID                int       `json:"pid,omitempty"`
	Running            bool      `json:"running"`
	CurrentCPUPercent  float64   `json:"current_cpu_percent"`
	AvgCPUPercent      float64   `json:"avg_cpu_percent"`
	PeakCPUPercent     float64   `json:"peak_cpu_percent"`
	CPUSharePercent    int       `json:"cpu_share_percent"`
	MemorySupported    bool      `json:"memory_supported"`
	CurrentMemoryBytes uint64    `json:"current_memory_bytes,omitempty"`
	AvgMemoryBytes     uint64    `json:"avg_memory_bytes,omitempty"`
	PeakMemoryBytes    uint64    `json:"peak_memory_bytes,omitempty"`
	MemorySharePercent int       `json:"memory_share_percent,omitempty"`
	Calls              uint64    `json:"calls"`
	CPUSeries          []float64 `json:"cpu_series"`
	MemorySeries       []uint64  `json:"memory_series,omitempty"`
}

// AuditPluginPerfResult is the response payload for GetAuditPluginPerf.
type AuditPluginPerfResult struct {
	Window            string                         `json:"window"`
	SampleIntervalMs  int64                          `json:"sample_interval_ms"`
	ChartResolutionMs int64                          `json:"chart_resolution_ms,omitempty"`
	GeneratedMs       int64                          `json:"generated_ms"`
	TimestampsMs      []int64                        `json:"timestamps_ms"`
	ChartGaps         []bool                         `json:"chart_gaps,omitempty"`
	MemoryChartGaps   []bool                         `json:"memory_chart_gaps,omitempty"`
	TotalCPUPercent   float64                        `json:"total_cpu_percent"`
	PeakCPUPercent    float64                        `json:"peak_cpu_percent"`
	TotalMemoryBytes  uint64                         `json:"total_memory_bytes"`
	PeakMemoryBytes   uint64                         `json:"peak_memory_bytes"`
	TotalCPUSeries    []float64                      `json:"total_cpu_series"`
	TotalMemorySeries []uint64                       `json:"total_memory_series"`
	Plugins           []AuditPluginPerfSeries        `json:"plugins"`
	BackgroundWindow  *api.AuditBackgroundPerfWindow `json:"background_window,omitempty"`
	Availability      *AuditAvailability             `json:"availability,omitempty"`
}

// AuditBackgroundPerfQuery selects stored GUI-free performance intervals.
type AuditBackgroundPerfQuery struct {
	SinceMs int64
	UntilMs int64
	Limit   int
}

// Tracer is an optional host-owned tracing hook using standard-library and
// public Engine types only. Implementations must be non-blocking, panic-safe,
// and never call back into Engine or retain arbitrary caller contexts.
type Tracer interface {
	StartSpan(ctx context.Context, spec api.TraceSpanSpec) (context.Context, func(api.TraceSpanFinish))
	InheritTrace(dst, src context.Context) context.Context
	TraceParent(ctx context.Context) string
}

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (e *Engine) ListAuditTraces(ctx context.Context, q AuditListQuery) (AuditListResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (AuditListResult, error) {
		result, err := e.obs.ListAuditTraces(ctx, inAuditListQuery(q))
		return outAuditListResult(result), err
	})
}

// GetAuditTrace returns one allowlisted audit trace with its ordered steps and attempts.
func (e *Engine) GetAuditTrace(ctx context.Context, traceID string) (AuditTraceDetail, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditTraceDetail{}, false, publicError(gerr)
	}
	defer release()
	result, ok, err := e.obs.GetAuditTrace(ctx, traceID)
	if !ok || err != nil {
		return AuditTraceDetail{}, false, publicError(err)
	}
	return outAuditTraceDetail(result), true, nil
}

// RecordCaptureBlock records a content-free host pre-read capture block as a
// separate audit trace without reading clipboard content.
func (e *Engine) RecordCaptureBlock(ctx context.Context, rep CaptureBlockReport) (string, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (string, error) {
		return e.obs.RecordCaptureBlock(inCaptureBlockReport(rep)), nil
	})
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (e *Engine) FlushAudit(ctx context.Context) error {
	return publicError(e.obs.FlushAudit(ctx))
}

// ClearAudit atomically replaces local audit data with a durable clear receipt.
func (e *Engine) ClearAudit(ctx context.Context) (AuditTraceDetail, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (AuditTraceDetail, error) {
		result, err := e.obs.ClearAudit(ctx)
		if err != nil {
			return AuditTraceDetail{}, err
		}
		return outAuditTraceDetail(result), nil
	})
}

// SetAuditRetention persists the selected audit retention period and prunes old records.
func (e *Engine) SetAuditRetention(ctx context.Context, days int) error {
	return e.admitErr(ctx, lifecycle.AdmitMutation, func() error {
		return e.obs.SetAuditRetention(ctx, days)
	})
}

// ExportAudit sends one allowlisted trace detail per JSONL line or CSV row.
// Cursor and Limit are ignored. Each read batch completes before writing to dst.
func (e *Engine) ExportAudit(ctx context.Context, format string, q AuditListQuery, dst io.Writer) error {
	query := inAuditListQuery(q)
	if err := observability.ValidateExport(format, query, dst); err != nil {
		return publicError(err)
	}
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return publicError(gerr)
	}
	recorder := e.obs.Recorder()
	release()
	return publicError(observability.ExportAudit(ctx, recorder, format, query, dst))
}

// RegisterHostProcess registers a Desktop role, or unconditionally removes it
// when pid is nonpositive. Registration captures an immediate OS baseline when
// the process can be probed; CPU needs a second sample to form an interval.
func (e *Engine) RegisterHostProcess(role string, pid int) bool {
	return e != nil && e.obs.RegisterHostProcess(role, pid)
}

// UnregisterHostProcess captures a final sample before removing the PID.
// expectedPID prevents a delayed exit from removing a newer role instance.
func (e *Engine) UnregisterHostProcess(role string, expectedPID int) bool {
	return e != nil && e.obs.UnregisterHostProcess(role, expectedPID)
}

// GetAuditPluginPerf returns per-plugin CPU and memory statistics and
// retained time-series data for the Audit Log performance view.
func (e *Engine) GetAuditPluginPerf(ctx context.Context, q AuditPluginPerfQuery) (AuditPluginPerfResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (AuditPluginPerfResult, error) {
		report, avail, err := e.obs.GetAuditPluginPerf(ctx, q.Window, q.Runtime, q.SinceMs, q.UntilMs)
		if err != nil {
			return AuditPluginPerfResult{}, err
		}
		return outAuditPluginPerfResult(report, avail), nil
	})
}

// GetAuditBackgroundPerf returns stored GUI-free intervals and their exact
// summaries from the retained raw process readings.
func (e *Engine) GetAuditBackgroundPerf(ctx context.Context, q AuditBackgroundPerfQuery) (api.AuditBackgroundPerfResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.AuditBackgroundPerfResult, error) {
		return e.obs.GetAuditBackgroundPerf(ctx, q.SinceMs, q.UntilMs, q.Limit)
	})
}

func inAuditListQuery(q AuditListQuery) audit.ListQuery {
	return audit.ListQuery{
		SinceMs: q.SinceMs, UntilMs: q.UntilMs, Kind: audit.TraceKind(q.Kind),
		TraceID: q.TraceID, HistoryID: q.HistoryID, Origin: q.Origin,
		ContentType: q.ContentType, TargetID: q.TargetID, Impact: audit.Impact(q.Impact),
		ReasonCode: q.ReasonCode, Search: q.Search, Cursor: q.Cursor, Limit: q.Limit,
	}
}

func inCaptureBlockReport(v CaptureBlockReport) observability.CaptureBlockReport {
	rep := observability.CaptureBlockReport{OSMarker: v.OSMarker, ReasonCode: v.ReasonCode, AtMs: v.AtMs}
	if v.SourceApplication != nil {
		rep.SourceAppID = v.SourceApplication.Identifier
		rep.SourceAppPlatform = v.SourceApplication.Platform
	}
	return rep
}

func outAuditAttempt(v audit.AttemptRecord) AuditAttempt {
	return AuditAttempt{
		AttemptID: v.AttemptID, RequestID: v.RequestID, OperationID: v.OperationID,
		Trigger: v.Trigger, Disposition: v.Disposition, ReasonCode: v.ReasonCode,
		StartedMs: v.StartedMs, FinishedMs: v.FinishedMs, InFlight: v.InFlight,
		Targets: convertList(v.Targets, func(t audit.TargetRecord) AuditTarget {
			return AuditTarget{
				TargetID: t.TargetID, TargetKind: t.TargetKind, BackendID: t.BackendID, Status: t.Status,
				ReceiptStage: string(t.ReceiptStage), P2POutcome: string(t.P2POutcome), RelayOutcome: string(t.RelayOutcome),
				ReasonCode: t.ReasonCode, UpdatedMs: t.UpdatedMs,
			}
		}),
	}
}

func outAuditAvailability(v audit.Availability) AuditAvailability {
	return AuditAvailability{
		Status: v.Status, Degraded: v.Degraded, DroppedCount: v.DroppedCount,
		QueueDepth: v.QueueDepth, QueueCapacity: v.QueueCapacity, RetentionDays: v.RetentionDays,
		DiskBytes: v.DiskBytes, DiskLimitBytes: v.DiskLimitBytes, LastErrorReason: v.LastErrorReason,
		Gaps: convertList(v.Gaps, func(g audit.GapWindow) AuditGapWindow { return AuditGapWindow(g) }),
	}
}

func outAuditListResult(v audit.ListResult) AuditListResult {
	return AuditListResult{
		Traces:       convertList(v.Traces, outAuditTraceSummary),
		NextCursor:   v.NextCursor,
		Availability: outAuditAvailability(v.Availability),
	}
}

func outAuditPluginPerfResult(report observability.PerfReport, avail *audit.Availability) AuditPluginPerfResult {
	var availability *AuditAvailability
	if avail != nil {
		availability = new(outAuditAvailability(*avail))
	}
	return AuditPluginPerfResult{
		Window: report.Window, SampleIntervalMs: observability.PerfInterval.Milliseconds(),
		GeneratedMs: report.Generated, ChartResolutionMs: report.Resolution, TimestampsMs: report.Timestamps,
		ChartGaps: report.Gaps, MemoryChartGaps: report.MemoryGaps, TotalCPUPercent: report.TotalCPU, PeakCPUPercent: report.PeakCPU,
		TotalMemoryBytes: report.TotalMemory, PeakMemoryBytes: report.PeakMemory, TotalCPUSeries: report.CPU, TotalMemorySeries: report.Memory,
		Plugins: convertList(report.Series, func(row observability.PerfSeries) AuditPluginPerfSeries {
			c := row.Current
			return AuditPluginPerfSeries{
				ID: c.ID, Name: c.Name, Runtime: c.Runtime, PID: c.PID, Running: c.Running, Calls: c.Calls,
				CurrentCPUPercent: c.CPUPercent, AvgCPUPercent: row.AvgCPU, PeakCPUPercent: row.PeakCPU, CPUSharePercent: row.CPUShare,
				MemorySupported: row.MemorySupported, CurrentMemoryBytes: c.MemoryBytes, AvgMemoryBytes: row.AvgMemory,
				PeakMemoryBytes: row.PeakMemory, MemorySharePercent: row.MemoryShare, CPUSeries: row.CPU, MemorySeries: row.Memory,
			}
		}),
		BackgroundWindow: report.Background,
		Availability:     availability,
	}
}

func outAuditStep(s audit.StepRecord) AuditStep {
	return AuditStep{
		Seq: s.Seq, Stage: string(s.Stage), Type: string(s.Type), Status: string(s.Status),
		AtMs: s.AtMs, DurationMs: s.DurationMs, ActorID: s.ActorID, AttemptID: s.AttemptID,
		OperationID: s.OperationID, ReasonCode: s.ReasonCode, Meta: (*AuditStepMeta)(s.Meta),
	}
}

func outAuditTraceDetail(v audit.TraceDetail) AuditTraceDetail {
	return AuditTraceDetail{
		ParentTraceAvailable: v.ParentTraceAvailable,
		Trace:                outAuditTraceSummary(v.Trace),
		Steps:                convertList(v.Steps, outAuditStep),
		Attempts:             convertList(v.Attempts, outAuditAttempt),
		ChildTraceIDs:        v.ChildTraceIDs,
	}
}

func outAuditTraceSummary(t audit.TraceSummary) AuditTraceSummary {
	return AuditTraceSummary{
		TraceID: t.TraceID, Kind: string(t.Kind), Origin: t.Origin, EntryType: t.EntryType,
		HistoryID: t.HistoryID, ParentTraceID: t.ParentTraceID, RequestID: t.RequestID,
		SourceAppID: t.SourceAppID, SourceAppName: t.SourceAppName, SourceAppPlatform: t.SourceAppPlatform,
		OSMarker: t.OSMarker, ContentType: t.ContentType, SizeBytes: t.SizeBytes, ItemCount: t.ItemCount,
		Impact: string(t.Impact), PrimaryReason: t.PrimaryReason, Incomplete: t.Incomplete, IncompleteReason: t.IncompleteReason,
		CreatedMs: t.CreatedMs, UpdatedMs: t.UpdatedMs,
		Stages: AuditStageSummary{
			Capture: string(t.Stages.Capture), Processing: string(t.Stages.Processing),
			Commit: string(t.Stages.Commit), Sync: string(t.Stages.Sync),
			Use: string(t.Stages.Use), End: string(t.Stages.End),
		},
		TargetIDs: t.TargetIDs, AttemptCount: t.AttemptCount, StepCount: t.StepCount,
	}
}
