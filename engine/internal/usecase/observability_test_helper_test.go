package usecase

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
)

// Test-only adapters for legacy white-box tests in package usecase.
// Production SDK entry points call engine.Engine -> observability.Service directly.

type (
	AuditStep        = audit.StepRecord
	AuditTarget      = audit.TargetRecord
	AuditTraceDetail = audit.TraceDetail
)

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

type CaptureBlockReport struct {
	SourceApplication *content.SourceApplication
	OSMarker          string
	ReasonCode        string
	AtMs              int64
}

type AuditPluginPerfQuery struct {
	Window  string
	Runtime string
	SinceMs int64
	UntilMs int64
}

type AuditPluginPerfSeries struct {
	ID                 string
	Name               string
	Runtime            string
	PID                int
	Running            bool
	CurrentCPUPercent  float64
	AvgCPUPercent      float64
	PeakCPUPercent     float64
	CPUSharePercent    int
	MemorySupported    bool
	CurrentMemoryBytes uint64
	AvgMemoryBytes     uint64
	PeakMemoryBytes    uint64
	MemorySharePercent int
	Calls              uint64
	CPUSeries          []float64
	MemorySeries       []uint64
}

type AuditPluginPerfResult struct {
	Window            string
	SampleIntervalMs  int64
	ChartResolutionMs int64
	GeneratedMs       int64
	TimestampsMs      []int64
	ChartGaps         []bool
	MemoryChartGaps   []bool
	TotalCPUPercent   float64
	PeakCPUPercent    float64
	TotalMemoryBytes  uint64
	PeakMemoryBytes   uint64
	TotalCPUSeries    []float64
	TotalMemorySeries []uint64
	Plugins           []AuditPluginPerfSeries
	Availability      *audit.Availability
}

func testAuditQuery(q AuditListQuery) audit.ListQuery {
	return audit.ListQuery{
		SinceMs: q.SinceMs, UntilMs: q.UntilMs, Kind: audit.TraceKind(q.Kind),
		TraceID: q.TraceID, HistoryID: q.HistoryID, Origin: q.Origin,
		ContentType: q.ContentType, TargetID: q.TargetID, Impact: audit.Impact(q.Impact),
		ReasonCode: q.ReasonCode, Search: q.Search, Cursor: q.Cursor, Limit: q.Limit,
	}
}

func (e *Node) ListAuditTraces(ctx context.Context, q AuditListQuery) (audit.ListResult, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return audit.ListResult{}, gerr
	}
	defer release()
	return e.obs.ListAuditTraces(ctx, testAuditQuery(q))
}

func (e *Node) GetAuditTrace(ctx context.Context, traceID string) (audit.TraceDetail, bool, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return audit.TraceDetail{}, false, gerr
	}
	defer release()
	return e.obs.GetAuditTrace(ctx, traceID)
}

func (e *Node) RecordCaptureBlock(ctx context.Context, rep CaptureBlockReport) (string, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	in := observability.CaptureBlockReport{OSMarker: rep.OSMarker, ReasonCode: rep.ReasonCode, AtMs: rep.AtMs}
	if rep.SourceApplication != nil {
		in.SourceAppID = rep.SourceApplication.Identifier
		in.SourceAppPlatform = rep.SourceApplication.Platform
	}
	return e.obs.RecordCaptureBlock(in), nil
}

func (e *Node) FlushAudit(ctx context.Context) error { return e.obs.FlushAudit(ctx) }

func (e *Node) ExportAudit(ctx context.Context, format string, q AuditListQuery, dst io.Writer) error {
	query := testAuditQuery(q)
	if err := observability.ValidateExport(format, query, dst); err != nil {
		return err
	}
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	rec := e.obs.Recorder()
	release()
	return observability.ExportAudit(ctx, rec, format, query, dst)
}

func (e *Node) RegisterHostProcess(role string, pid int) bool {
	return e != nil && e.obs.RegisterHostProcess(role, pid)
}

func (e *Node) GetAuditPluginPerf(ctx context.Context, q AuditPluginPerfQuery) (AuditPluginPerfResult, error) {
	if !observability.ValidPerfRange(q.SinceMs, q.UntilMs) {
		return AuditPluginPerfResult{}, fault.New(fault.InvalidArgument, "invalid performance time range")
	}
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return AuditPluginPerfResult{}, gerr
	}
	defer release()
	report, avail, err := e.obs.GetAuditPluginPerf(ctx, q.Window, q.Runtime, q.SinceMs, q.UntilMs)
	if err != nil {
		return AuditPluginPerfResult{}, err
	}
	out := AuditPluginPerfResult{
		Window: report.Window, SampleIntervalMs: observability.PerfInterval.Milliseconds(),
		GeneratedMs: report.Generated, ChartResolutionMs: report.Resolution, TimestampsMs: report.Timestamps,
		ChartGaps: report.Gaps, MemoryChartGaps: report.MemoryGaps, TotalCPUPercent: report.TotalCPU, PeakCPUPercent: report.PeakCPU,
		TotalMemoryBytes: report.TotalMemory, PeakMemoryBytes: report.PeakMemory, TotalCPUSeries: report.CPU, TotalMemorySeries: report.Memory,
		Plugins: make([]AuditPluginPerfSeries, len(report.Series)), Availability: avail,
	}
	for i, row := range report.Series {
		c := row.Current
		out.Plugins[i] = AuditPluginPerfSeries{
			ID: c.ID, Name: c.Name, Runtime: c.Runtime, PID: c.PID, Running: c.Running, Calls: c.Calls,
			CurrentCPUPercent: c.CPUPercent, AvgCPUPercent: row.AvgCPU, PeakCPUPercent: row.PeakCPU, CPUSharePercent: row.CPUShare,
			MemorySupported: row.MemorySupported, CurrentMemoryBytes: c.MemoryBytes, AvgMemoryBytes: row.AvgMemory,
			PeakMemoryBytes: row.PeakMemory, MemorySharePercent: row.MemoryShare, CPUSeries: row.CPU, MemorySeries: row.Memory,
		}
	}
	return out, nil
}
