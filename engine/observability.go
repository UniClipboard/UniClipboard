package engine

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/observability"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
)

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (e *Engine) ListAuditTraces(ctx context.Context, q api.AuditListQuery) (api.AuditListResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.AuditListResult, error) {
		result, err := e.obs.ListAuditTraces(ctx, inAuditListQuery(q))
		return outAuditListResult(result), err
	})
}

// GetAuditTrace returns one allowlisted audit trace with its ordered steps and attempts.
func (e *Engine) GetAuditTrace(ctx context.Context, traceID string) (api.AuditTraceDetail, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return api.AuditTraceDetail{}, false, publicError(gerr)
	}
	defer release()
	result, ok, err := e.obs.GetAuditTrace(ctx, traceID)
	if !ok || err != nil {
		return api.AuditTraceDetail{}, false, publicError(err)
	}
	return outAuditTraceDetail(result), true, nil
}

// RecordCaptureBlock records a content-free host pre-read capture block as a
// separate audit trace without reading clipboard content.
func (e *Engine) RecordCaptureBlock(ctx context.Context, rep api.CaptureBlockReport) (string, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (string, error) {
		return e.obs.RecordCaptureBlock(rep), nil
	})
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (e *Engine) FlushAudit(ctx context.Context) error {
	return publicError(e.obs.FlushAudit(ctx))
}

// ClearAudit atomically replaces local audit data with a durable clear receipt.
func (e *Engine) ClearAudit(ctx context.Context) (api.AuditTraceDetail, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (api.AuditTraceDetail, error) {
		result, err := e.obs.ClearAudit(ctx)
		if err != nil {
			return api.AuditTraceDetail{}, err
		}
		return outAuditTraceDetail(result), nil
	})
}

// SetAuditEnabled changes local collection for this Engine without deleting stored records.
// An explicit AuditOptions.Disabled prohibition cannot be overridden.
func (e *Engine) SetAuditEnabled(ctx context.Context, enabled bool) error {
	return e.admitErr(ctx, lifecycle.AdmitMutation, func() error {
		return e.obs.SetAuditEnabled(enabled, e.plugs.SnapshotStrings)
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
func (e *Engine) ExportAudit(ctx context.Context, format string, q api.AuditListQuery, dst io.Writer) error {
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
func (e *Engine) GetAuditPluginPerf(ctx context.Context, q api.AuditPluginPerfQuery) (api.AuditPluginPerfResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.AuditPluginPerfResult, error) {
		report, avail, err := e.obs.GetAuditPluginPerf(ctx, q.Window, q.Runtime, q.SinceMs, q.UntilMs)
		if err != nil {
			return api.AuditPluginPerfResult{}, err
		}
		return outAuditPluginPerfResult(report, avail), nil
	})
}

// GetAuditBackgroundPerf returns stored GUI-free intervals and their exact
// summaries from the retained raw process readings.
func (e *Engine) GetAuditBackgroundPerf(ctx context.Context, q api.AuditBackgroundPerfQuery) (api.AuditBackgroundPerfResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.AuditBackgroundPerfResult, error) {
		return e.obs.GetAuditBackgroundPerf(ctx, q.SinceMs, q.UntilMs, q.Limit)
	})
}

func inAuditListQuery(q api.AuditListQuery) audit.ListQuery {
	return audit.ListQuery{
		SinceMs: q.SinceMs, UntilMs: q.UntilMs, Kind: audit.TraceKind(q.Kind),
		TraceID: q.TraceID, HistoryID: q.HistoryID, Origin: q.Origin,
		ContentType: q.ContentType, TargetID: q.TargetID, Impact: audit.Impact(q.Impact),
		ReasonCode: q.ReasonCode, Search: q.Search, Cursor: q.Cursor, Limit: q.Limit,
	}
}

func outAuditAttempt(v audit.AttemptRecord) api.AuditAttempt {
	return api.AuditAttempt{
		AttemptID: v.AttemptID, RequestID: v.RequestID, OperationID: v.OperationID,
		Trigger: v.Trigger, Disposition: v.Disposition, ReasonCode: v.ReasonCode,
		StartedMs: v.StartedMs, FinishedMs: v.FinishedMs, InFlight: v.InFlight,
		Targets: convertList(v.Targets, func(t audit.TargetRecord) api.AuditTarget {
			return api.AuditTarget{
				TargetID: t.TargetID, TargetKind: t.TargetKind, BackendID: t.BackendID, Status: t.Status,
				ReceiptStage: string(t.ReceiptStage), P2POutcome: string(t.P2POutcome), RelayOutcome: string(t.RelayOutcome),
				ReasonCode: t.ReasonCode, UpdatedMs: t.UpdatedMs,
			}
		}),
	}
}

func outAuditListResult(v audit.ListResult) api.AuditListResult {
	return api.AuditListResult{
		Traces:       convertList(v.Traces, outAuditTraceSummary),
		NextCursor:   v.NextCursor,
		Availability: v.Availability,
	}
}

func outAuditPluginPerfResult(report observability.PerfReport, avail *api.AuditAvailability) api.AuditPluginPerfResult {
	return api.AuditPluginPerfResult{
		Window: report.Window, SampleIntervalMs: observability.PerfInterval.Milliseconds(),
		GeneratedMs: report.Generated, ChartResolutionMs: report.Resolution, TimestampsMs: report.Timestamps,
		ChartGaps: report.Gaps, MemoryChartGaps: report.MemoryGaps, TotalCPUPercent: report.TotalCPU, PeakCPUPercent: report.PeakCPU,
		TotalMemoryBytes: report.TotalMemory, PeakMemoryBytes: report.PeakMemory, TotalCPUSeries: report.CPU, TotalMemorySeries: report.Memory,
		Plugins: convertList(report.Series, func(row observability.PerfSeries) api.AuditPluginPerfSeries {
			c := row.Current
			return api.AuditPluginPerfSeries{
				ID: c.ID, Name: c.Name, Runtime: c.Runtime, PID: c.PID, Running: c.Running, Calls: c.Calls,
				CurrentCPUPercent: c.CPUPercent, AvgCPUPercent: row.AvgCPU, PeakCPUPercent: row.PeakCPU, CPUSharePercent: row.CPUShare,
				MemorySupported: row.MemorySupported, CurrentMemoryBytes: c.MemoryBytes, AvgMemoryBytes: row.AvgMemory,
				PeakMemoryBytes: row.PeakMemory, MemorySharePercent: row.MemoryShare, CPUSeries: row.CPU, MemorySeries: row.Memory,
			}
		}),
		BackgroundWindow: report.Background,
		Availability:     avail,
	}
}

func outAuditTraceDetail(v audit.TraceDetail) api.AuditTraceDetail {
	return api.AuditTraceDetail{
		ParentTraceAvailable: v.ParentTraceAvailable,
		Trace:                outAuditTraceSummary(v.Trace),
		Steps: convertList(v.Steps, func(s audit.StepRecord) api.AuditStep {
			return api.AuditStep{
				Seq: s.Seq, Stage: string(s.Stage), Type: string(s.Type), Status: string(s.Status),
				AtMs: s.AtMs, DurationMs: s.DurationMs, ActorID: s.ActorID, AttemptID: s.AttemptID,
				OperationID: s.OperationID, ReasonCode: s.ReasonCode, Meta: s.Meta,
			}
		}),
		Attempts:      convertList(v.Attempts, outAuditAttempt),
		ChildTraceIDs: v.ChildTraceIDs,
	}
}

func outAuditTraceSummary(t audit.TraceSummary) api.AuditTraceSummary {
	return api.AuditTraceSummary{
		TraceID: t.TraceID, Kind: string(t.Kind), Origin: t.Origin, EntryType: t.EntryType,
		HistoryID: t.HistoryID, ParentTraceID: t.ParentTraceID, RequestID: t.RequestID,
		SourceAppID: t.SourceAppID, SourceAppName: t.SourceAppName, SourceAppPlatform: t.SourceAppPlatform,
		OSMarker: t.OSMarker, ContentType: t.ContentType, SizeBytes: t.SizeBytes, ItemCount: t.ItemCount,
		Impact: string(t.Impact), PrimaryReason: t.PrimaryReason, Incomplete: t.Incomplete, IncompleteReason: t.IncompleteReason,
		CreatedMs: t.CreatedMs, UpdatedMs: t.UpdatedMs,
		Stages: api.AuditStageSummary{
			Capture: string(t.Stages.Capture), Processing: string(t.Stages.Processing),
			Commit: string(t.Stages.Commit), Sync: string(t.Stages.Sync),
			Use: string(t.Stages.Use), End: string(t.Stages.End),
		},
		TargetIDs: t.TargetIDs, AttemptCount: t.AttemptCount, StepCount: t.StepCount,
	}
}
