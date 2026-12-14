package engine

import (
	"context"
	"io"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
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
	SourceApplication *SourceApplication `json:"source_application,omitempty"`
	OSMarker          string             `json:"os_marker,omitempty"`
	ReasonCode        string             `json:"reason_code,omitempty"`
	AtMs              int64              `json:"at_ms,omitempty"`
}

type DiagnosticStage string

type DiagnosticResult string

type DiagnosticBackend string

type DiagnosticContentKind string

// DiagnosticRecord contains only bounded categories, never content or IDs.
type DiagnosticRecord struct {
	Stage       DiagnosticStage
	Result      DiagnosticResult
	Backend     DiagnosticBackend
	ContentKind DiagnosticContentKind
	Code        Code
	Duration    time.Duration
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
	Window            string                     `json:"window"`
	SampleIntervalMs  int64                      `json:"sample_interval_ms"`
	ChartResolutionMs int64                      `json:"chart_resolution_ms,omitempty"`
	GeneratedMs       int64                      `json:"generated_ms"`
	TimestampsMs      []int64                    `json:"timestamps_ms"`
	ChartGaps         []bool                     `json:"chart_gaps,omitempty"`
	MemoryChartGaps   []bool                     `json:"memory_chart_gaps,omitempty"`
	TotalCPUPercent   float64                    `json:"total_cpu_percent"`
	PeakCPUPercent    float64                    `json:"peak_cpu_percent"`
	TotalMemoryBytes  uint64                     `json:"total_memory_bytes"`
	PeakMemoryBytes   uint64                     `json:"peak_memory_bytes"`
	TotalCPUSeries    []float64                  `json:"total_cpu_series"`
	TotalMemorySeries []uint64                   `json:"total_memory_series"`
	Plugins           []AuditPluginPerfSeries    `json:"plugins"`
	BackgroundWindow  *AuditBackgroundPerfWindow `json:"background_window,omitempty"`
	Availability      *AuditAvailability         `json:"availability,omitempty"`
}

// AuditBackgroundPerfProcess summarizes one process during a GUI-free interval.
type AuditBackgroundPerfProcess struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Runtime         string  `json:"runtime"`
	SampleCount     int     `json:"sample_count"`
	Activations     int     `json:"activations,omitempty"`
	AvgCPUPercent   float64 `json:"avg_cpu_percent"`
	PeakCPUPercent  float64 `json:"peak_cpu_percent"`
	MemorySupported bool    `json:"memory_supported"`
	AvgMemoryBytes  uint64  `json:"avg_memory_bytes,omitempty"`
	PeakMemoryBytes uint64  `json:"peak_memory_bytes,omitempty"`
}

// AuditBackgroundPerfWindow records a period sampled while the GUI was absent.
type AuditBackgroundPerfWindow struct {
	Status               string                       `json:"status"`
	StartedAtMs          int64                        `json:"started_at_ms"`
	EndedAtMs            int64                        `json:"ended_at_ms"`
	DurationMs           int64                        `json:"duration_ms"`
	SampleCount          int                          `json:"sample_count"`
	TotalAvgCPUPercent   float64                      `json:"total_avg_cpu_percent"`
	TotalPeakCPUPercent  float64                      `json:"total_peak_cpu_percent"`
	TotalAvgMemoryBytes  uint64                       `json:"total_avg_memory_bytes"`
	TotalPeakMemoryBytes uint64                       `json:"total_peak_memory_bytes"`
	MemorySupported      bool                         `json:"memory_supported"`
	Processes            []AuditBackgroundPerfProcess `json:"processes"`
	OnDemand             []AuditBackgroundPerfProcess `json:"on_demand,omitempty"`
}

// AuditBackgroundPerfQuery selects stored GUI-free performance intervals.
type AuditBackgroundPerfQuery struct {
	SinceMs int64
	UntilMs int64
	Limit   int
}

// AuditBackgroundPerfResult contains one range summary and its sessions.
type AuditBackgroundPerfResult struct {
	Summary  *AuditBackgroundPerfWindow  `json:"summary,omitempty"`
	Sessions []AuditBackgroundPerfWindow `json:"sessions"`
}

// ProductEvent describes a completed product action using finite categories.
// It contains no identity, request ID, content, path or arbitrary property map.
// The host owns consent/configuration, installation identity and delivery.
type ProductEvent struct {
	Name           string
	Product        string
	Result         string
	Code           Code
	ContentKind    DiagnosticContentKind
	ActionCategory string
	SourceKind     string
}

// TraceSpanKind classifies a traced span using standard-library strings only.
type TraceSpanKind string

const (
	TraceSpanInternal = TraceSpanKind(observability.TraceSpanInternal)
	TraceSpanClient   = TraceSpanKind(observability.TraceSpanClient)
	TraceSpanServer   = TraceSpanKind(observability.TraceSpanServer)
	TraceSpanProducer = TraceSpanKind(observability.TraceSpanProducer)
	TraceSpanConsumer = TraceSpanKind(observability.TraceSpanConsumer)
)

// TraceSpanSpec describes a bounded, allowlisted span started by Engine or its host.
type TraceSpanSpec struct {
	Name         string
	Kind         TraceSpanKind
	RemoteParent string // optional W3C traceparent for inbound cross-device receives
	Backend      DiagnosticBackend
	ContentKind  DiagnosticContentKind
}

// TraceSpanFinish supplies the terminal finite attributes of a span.
type TraceSpanFinish struct {
	Result         DiagnosticResult
	Code           Code
	Backend        DiagnosticBackend
	ContentKind    DiagnosticContentKind
	ActionCategory string
}

// Tracer is an optional host-owned tracing hook using standard-library and
// public Engine types only. Implementations must be non-blocking, panic-safe,
// and never call back into Engine or retain arbitrary caller contexts.
type Tracer interface {
	StartSpan(ctx context.Context, spec TraceSpanSpec) (context.Context, func(TraceSpanFinish))
	InheritTrace(dst, src context.Context) context.Context
	TraceParent(ctx context.Context) string
}

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (e *Engine) ListAuditTraces(ctx context.Context, q AuditListQuery) (AuditListResult, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditListResult{}, publicError(gerr)
	}
	defer release()
	result, err := e.obs.ListAuditTraces(ctx, inAuditListQuery(q))
	return outAuditListResult(result), publicError(err)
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
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", publicError(gerr)
	}
	defer release()
	return e.obs.RecordCaptureBlock(inCaptureBlockReport(rep)), nil
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (e *Engine) FlushAudit(ctx context.Context) error {
	return publicError(e.obs.FlushAudit(ctx))
}

// ClearAudit atomically replaces local audit data with a durable clear receipt.
func (e *Engine) ClearAudit(ctx context.Context) (AuditTraceDetail, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return AuditTraceDetail{}, publicError(gerr)
	}
	defer release()
	result, err := e.obs.ClearAudit(ctx)
	if err != nil {
		return AuditTraceDetail{}, publicError(err)
	}
	return outAuditTraceDetail(result), nil
}

// SetAuditRetention persists the selected audit retention period and prunes old records.
func (e *Engine) SetAuditRetention(ctx context.Context, days int) error {
	if days != 7 && days != 30 && days != 90 {
		return publicError(fault.New(fault.InvalidArgument, "audit retention must be 7, 30, or 90 days"))
	}
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return publicError(gerr)
	}
	defer release()
	return publicError(e.obs.SetAuditRetention(ctx, days))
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
	if !observability.ValidPerfRange(q.SinceMs, q.UntilMs) {
		return AuditPluginPerfResult{}, publicError(fault.New(fault.InvalidArgument, "invalid performance time range"))
	}
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditPluginPerfResult{}, publicError(gerr)
	}
	defer release()
	report, avail, err := e.obs.GetAuditPluginPerf(ctx, q.Window, q.Runtime, q.SinceMs, q.UntilMs)
	if err != nil {
		return AuditPluginPerfResult{}, publicError(err)
	}
	return outAuditPluginPerfResult(report, avail), nil
}

// GetAuditBackgroundPerf returns stored GUI-free intervals and their exact
// summaries from the retained raw process readings.
func (e *Engine) GetAuditBackgroundPerf(ctx context.Context, q AuditBackgroundPerfQuery) (AuditBackgroundPerfResult, error) {
	if q.Limit < 0 || q.Limit > observability.PerfSessionLimit {
		return AuditBackgroundPerfResult{}, publicError(fault.New(fault.InvalidArgument, "invalid background performance limit"))
	}
	if !observability.ValidPerfRange(q.SinceMs, q.UntilMs) {
		return AuditBackgroundPerfResult{}, publicError(fault.New(fault.InvalidArgument, "invalid performance time range"))
	}
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditBackgroundPerfResult{}, publicError(gerr)
	}
	defer release()
	bg, err := e.obs.GetAuditBackgroundPerf(ctx, q.SinceMs, q.UntilMs, q.Limit)
	if err != nil {
		return AuditBackgroundPerfResult{}, publicError(err)
	}
	return outAuditBackgroundPerfResult(bg), nil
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

func outAuditBackgroundPerfResult(v observability.PerfBackgroundResult) AuditBackgroundPerfResult {
	return AuditBackgroundPerfResult{
		Summary:  convertPtr(v.Summary, outAuditBackgroundPerfWindow),
		Sessions: convertList(v.Sessions, outAuditBackgroundPerfWindow),
	}
}

func outAuditBackgroundPerfWindow(w observability.PerfWindow) AuditBackgroundPerfWindow {
	return AuditBackgroundPerfWindow{
		Status: w.Status, StartedAtMs: w.Start, EndedAtMs: w.End, DurationMs: w.Duration, SampleCount: w.Samples,
		TotalAvgCPUPercent: w.AvgCPU, TotalPeakCPUPercent: w.PeakCPU, TotalAvgMemoryBytes: w.AvgMemory,
		TotalPeakMemoryBytes: w.PeakMemory, MemorySupported: w.MemorySupported,
		Processes: convertList(w.Processes, outAuditBackgroundPerfProcess),
		OnDemand:  convertList(w.OnDemand, outAuditBackgroundPerfProcess),
	}
}

func outAuditBackgroundPerfProcess(r observability.PerfProcess) AuditBackgroundPerfProcess {
	return AuditBackgroundPerfProcess{
		ID: r.ID, Name: r.Name, Runtime: r.Runtime, SampleCount: r.Samples, Activations: r.Activations,
		AvgCPUPercent: r.AvgCPU, PeakCPUPercent: r.PeakCPU, MemorySupported: r.MemorySupported,
		AvgMemoryBytes: r.AvgMemory, PeakMemoryBytes: r.PeakMemory,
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
		BackgroundWindow: convertPtr(report.Background, outAuditBackgroundPerfWindow),
		Availability:     convertPtr(avail, outAuditAvailability),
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

func outDiagnosticRecord(v observability.DiagnosticRecord) DiagnosticRecord {
	return DiagnosticRecord{
		Stage: DiagnosticStage(v.Stage), Result: DiagnosticResult(v.Result),
		Backend: DiagnosticBackend(v.Backend), ContentKind: DiagnosticContentKind(v.ContentKind),
		Code: Code(v.Code), Duration: v.Duration,
	}
}

func outProductEvent(v observability.ProductEvent) ProductEvent {
	return ProductEvent{
		Name: v.Name, Product: v.Product, Result: v.Result, Code: Code(v.Code),
		ContentKind: DiagnosticContentKind(v.ContentKind), ActionCategory: v.ActionCategory, SourceKind: v.SourceKind,
	}
}

func outTraceSpanFinish(v observability.TraceSpanFinish) TraceSpanFinish {
	return TraceSpanFinish{
		Result: DiagnosticResult(v.Result), Code: Code(v.Code),
		Backend: DiagnosticBackend(v.Backend), ContentKind: DiagnosticContentKind(v.ContentKind), ActionCategory: v.ActionCategory,
	}
}

func outTraceSpanSpec(v observability.TraceSpanSpec) TraceSpanSpec {
	return TraceSpanSpec{
		Name: v.Name, Kind: TraceSpanKind(v.Kind), RemoteParent: v.RemoteParent,
		Backend: DiagnosticBackend(v.Backend), ContentKind: DiagnosticContentKind(v.ContentKind),
	}
}

type hostTracer struct{ Tracer }

func (t hostTracer) StartSpan(ctx context.Context, spec observability.TraceSpanSpec) (context.Context, func(observability.TraceSpanFinish)) {
	next, finish := t.Tracer.StartSpan(ctx, outTraceSpanSpec(spec))
	if finish == nil {
		return next, nil
	}
	return next, func(result observability.TraceSpanFinish) { finish(outTraceSpanFinish(result)) }
}
