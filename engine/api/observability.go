package api

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/sourceapp"
)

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
	TraceSpanInternal TraceSpanKind = "internal"
	TraceSpanClient   TraceSpanKind = "client"
	TraceSpanServer   TraceSpanKind = "server"
	TraceSpanProducer TraceSpanKind = "producer"
	TraceSpanConsumer TraceSpanKind = "consumer"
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

// AuditOptions configures the local audit recorder owned by Engine.
// Collection is opt-in. Enabled profiles default to 30 days and a 512 MiB disk target.
type AuditOptions struct {
	// Enabled starts local audit storage and performance sampling.
	Enabled bool
	// Disabled overrides Enabled for callers that prohibit collection.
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

// AuditBackgroundPerfResult contains one range summary and its sessions.
type AuditBackgroundPerfResult struct {
	Summary  *AuditBackgroundPerfWindow  `json:"summary,omitempty"`
	Sessions []AuditBackgroundPerfWindow `json:"sessions"`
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
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	OSMarker          string                 `json:"os_marker,omitempty"`
	ReasonCode        string                 `json:"reason_code,omitempty"`
	AtMs              int64                  `json:"at_ms,omitempty"`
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
	StartSpan(ctx context.Context, spec TraceSpanSpec) (context.Context, func(TraceSpanFinish))
	InheritTrace(dst, src context.Context) context.Context
	TraceParent(ctx context.Context) string
}

// AuditReceivePath records the payload credited to one contributing route.
type AuditReceivePath struct {
	Chunks        *int   `json:"chunks,omitempty"`
	Bytes         int64  `json:"bytes"`
	DurationMs    *int64 `json:"duration_ms,omitempty"`
	TransportPath string `json:"transport_path,omitempty"` // direct | derp | peer_relay | unknown (P2P only)
}

// AuditReceiveTransfer records the payload paths observed by the local receiver.
type AuditReceiveTransfer struct {
	Route        string            `json:"route"`
	DeliveryMode string            `json:"delivery_mode,omitempty"`
	P2P          *AuditReceivePath `json:"p2p,omitempty"`
	Relay        *AuditReceivePath `json:"relay,omitempty"`
}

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

// AuditTraceDetail is the full response of GetAuditTrace.
type AuditTraceDetail struct {
	ParentTraceAvailable bool              `json:"parent_trace_available"`
	Trace                AuditTraceSummary `json:"trace"`
	Steps                []AuditStep       `json:"steps"`
	Attempts             []AuditAttempt    `json:"attempts,omitempty"`
	ChildTraceIDs        []string          `json:"child_trace_ids,omitempty"`
}
