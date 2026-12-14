package usecase

import (
	"context"
	"errors"
	"sync"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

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

type pluginPerfTracker struct {
	*observability.PerfTracker
	activity plugins.Activity
	probePID func(int) procmetrics.Snapshot
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

func newPluginPerfTracker() *pluginPerfTracker {
	t := &pluginPerfTracker{probePID: procmetrics.ReadPIDPerformanceSnapshot, stopCh: make(chan struct{})}
	t.PerfTracker = observability.NewPerfTracker(t.activity.Snapshot)
	return t
}

func (t *pluginPerfTracker) start(e *Node) {
	t.Start(string(e.instance), e.audit)
	t.sample(e, time.Now())
	t.wg.Go(func() {
		ticker := time.NewTicker(observability.PerfInterval)
		defer ticker.Stop()
		for {
			select {
			case <-t.stopCh:
				return
			case now := <-ticker.C:
				t.sample(e, now)
			}
		}
	})
}

func (t *pluginPerfTracker) stop(_ *Node) {
	t.stopOnce.Do(func() {
		close(t.stopCh)
		t.wg.Wait()
		t.Stop()
	})
}

func (t *pluginPerfTracker) sample(e *Node, now time.Time) {
	instances, _ := e.pluginSnapshot()
	observability.SamplePerf(t.PerfTracker, instances, t.probePID, now, true)
}

func (t *pluginPerfTracker) recordExec(id string, elapsed time.Duration) {
	if t != nil {
		t.activity.Record(id, elapsed)
	}
}

func (t *pluginPerfTracker) resetAfterAuditClear(generation int64) {
	t.Clear(generation)
}

func (e *Node) performance() *observability.PerfTracker {
	if e.perf == nil {
		return nil
	}
	return e.perf.PerfTracker
}

// RegisterHostProcess registers a Desktop role, or unconditionally removes it
// when pid is nonpositive. Registration captures an immediate OS baseline when
// the process can be probed; CPU needs a second sample to form an interval.
func (e *Node) RegisterHostProcess(role string, pid int) bool {
	return e != nil && e.perf != nil && e.perf.SetHost(role, pid, 0, e.perf.probePID)
}

// UnregisterHostProcess captures a final sample before removing the PID.
// expectedPID prevents a delayed exit from removing a newer role instance.
func (e *Node) UnregisterHostProcess(role string, expectedPID int) bool {
	return e != nil && e.perf != nil && e.perf.SetHost(role, 0, expectedPID, e.perf.probePID)
}

func perfQueryError(err error, message string) error {
	if errors.Is(err, observability.ErrPerfDisabled) {
		message = observability.ErrPerfDisabled.Error()
	}
	return fault.New(fault.Unavailable, message)
}

// GetAuditPluginPerf returns per-plugin CPU and memory statistics and
// retained time-series data for the Audit Log performance view.
func (e *Node) GetAuditPluginPerf(ctx context.Context, q AuditPluginPerfQuery) (AuditPluginPerfResult, error) {
	if !observability.ValidPerfRange(q.SinceMs, q.UntilMs) {
		return AuditPluginPerfResult{}, fault.New(fault.InvalidArgument, "invalid performance time range")
	}
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return AuditPluginPerfResult{}, err
	}
	defer release()
	p := e.performance()
	if p != nil && p.Due() {
		instances, _ := e.pluginSnapshot()
		observability.SamplePerf(p, instances, e.perf.probePID, time.Now(), false)
	}
	report, readErr := p.Report(ctx, q.Window, q.Runtime, q.SinceMs, q.UntilMs)
	if readErr != nil {
		return AuditPluginPerfResult{}, perfQueryError(readErr, "performance history is unavailable")
	}
	out := AuditPluginPerfResult{
		Window: report.Window, SampleIntervalMs: observability.PerfInterval.Milliseconds(),
		GeneratedMs: report.Generated, ChartResolutionMs: report.Resolution, TimestampsMs: report.Timestamps,
		ChartGaps: report.Gaps, MemoryChartGaps: report.MemoryGaps, TotalCPUPercent: report.TotalCPU, PeakCPUPercent: report.PeakCPU,
		TotalMemoryBytes: report.TotalMemory, PeakMemoryBytes: report.PeakMemory, TotalCPUSeries: report.CPU, TotalMemorySeries: report.Memory,
		Plugins: make([]AuditPluginPerfSeries, len(report.Series)), BackgroundWindow: publicPerfWindow(report.Background),
	}
	for i, row := range report.Series {
		current := row.Current
		out.Plugins[i] = AuditPluginPerfSeries{
			ID: current.ID, Name: current.Name, Runtime: current.Runtime, PID: current.PID, Running: current.Running, Calls: current.Calls,
			CurrentCPUPercent: current.CPUPercent, AvgCPUPercent: row.AvgCPU, PeakCPUPercent: row.PeakCPU, CPUSharePercent: row.CPUShare,
			MemorySupported: row.MemorySupported, CurrentMemoryBytes: current.MemoryBytes, AvgMemoryBytes: row.AvgMemory,
			PeakMemoryBytes: row.PeakMemory, MemorySharePercent: row.MemoryShare, CPUSeries: row.CPU, MemorySeries: row.Memory,
		}
	}
	if e.audit != nil && p != nil {
		availability := toPublicAvailability(e.audit.Availability(ctx))
		out.Availability = &availability
	}
	return out, nil
}

// GetAuditBackgroundPerf returns stored GUI-free intervals and their exact
// summaries from the retained raw process readings.
func (e *Node) GetAuditBackgroundPerf(ctx context.Context, q AuditBackgroundPerfQuery) (AuditBackgroundPerfResult, error) {
	if q.Limit < 0 || q.Limit > observability.PerfSessionLimit {
		return AuditBackgroundPerfResult{}, fault.New(fault.InvalidArgument, "invalid background performance limit")
	}
	if !observability.ValidPerfRange(q.SinceMs, q.UntilMs) {
		return AuditBackgroundPerfResult{}, fault.New(fault.InvalidArgument, "invalid performance time range")
	}
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return AuditBackgroundPerfResult{}, err
	}
	defer release()
	bg, readErr := e.performance().Background(ctx, q.SinceMs, q.UntilMs, q.Limit)
	if readErr != nil {
		return AuditBackgroundPerfResult{}, perfQueryError(readErr, "background performance history is unavailable")
	}
	out := AuditBackgroundPerfResult{Summary: publicPerfWindow(bg.Summary), Sessions: make([]AuditBackgroundPerfWindow, len(bg.Sessions))}
	for i := range bg.Sessions {
		out.Sessions[i] = *publicPerfWindow(&bg.Sessions[i])
	}
	return out, nil
}

func publicPerfWindow(w *observability.PerfWindow) *AuditBackgroundPerfWindow {
	if w == nil {
		return nil
	}
	return &AuditBackgroundPerfWindow{
		Status: w.Status, StartedAtMs: w.Start, EndedAtMs: w.End, DurationMs: w.Duration, SampleCount: w.Samples,
		TotalAvgCPUPercent: w.AvgCPU, TotalPeakCPUPercent: w.PeakCPU, TotalAvgMemoryBytes: w.AvgMemory,
		TotalPeakMemoryBytes: w.PeakMemory, MemorySupported: w.MemorySupported,
		Processes: publicPerfProcesses(w.Processes), OnDemand: publicPerfProcesses(w.OnDemand),
	}
}

func publicPerfProcesses(rows []observability.PerfProcess) []AuditBackgroundPerfProcess {
	out := make([]AuditBackgroundPerfProcess, len(rows))
	for i, r := range rows {
		out[i] = AuditBackgroundPerfProcess{ID: r.ID, Name: r.Name, Runtime: r.Runtime, SampleCount: r.Samples, Activations: r.Activations,
			AvgCPUPercent: r.AvgCPU, PeakCPUPercent: r.PeakCPU, MemorySupported: r.MemorySupported,
			AvgMemoryBytes: r.AvgMemory, PeakMemoryBytes: r.PeakMemory,
		}
	}
	return out
}
