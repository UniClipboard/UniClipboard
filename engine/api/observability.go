package api

import (
	"context"
	"time"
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
