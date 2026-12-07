package engine

import (
	"context"
	"maps"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/plugin"
)

const (
	pluginPerfSampleInterval = 5 * time.Second
	pluginPerfMaxSamples     = 1024
	pluginPerfChartPoints    = 24
)

// AuditPluginPerfQuery filters the local plugin performance telemetry snapshot.
type AuditPluginPerfQuery struct {
	Window  string // "15m", "1h", "24h", "7d" (default "1h")
	Runtime string // "", "all", "proc", "lua", "builtin"
}

// AuditPluginPerfSeries holds aggregated CPU/memory statistics and downsampled
// time-series points for a single plugin over the requested window.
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
	GeneratedMs       int64                      `json:"generated_ms"`
	TimestampsMs      []int64                    `json:"timestamps_ms"`
	TotalCPUPercent   float64                    `json:"total_cpu_percent"`
	PeakCPUPercent    float64                    `json:"peak_cpu_percent"`
	TotalMemoryBytes  uint64                     `json:"total_memory_bytes"`
	PeakMemoryBytes   uint64                     `json:"peak_memory_bytes"`
	TotalCPUSeries    []float64                  `json:"total_cpu_series"`
	TotalMemorySeries []uint64                   `json:"total_memory_series"`
	Plugins           []AuditPluginPerfSeries    `json:"plugins"`
	BackgroundWindow  *AuditBackgroundPerfWindow `json:"background_window,omitempty"`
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
	Processes            []AuditBackgroundPerfProcess `json:"processes"`
	OnDemand             []AuditBackgroundPerfProcess `json:"on_demand,omitempty"`
}

type pluginPIDProvider interface {
	ProcessPID() int
}

type luaPluginMarker interface {
	LuaPlugin() bool
}

type pluginExecCounter struct {
	calls  atomic.Uint64
	execNs atomic.Int64
}

type pluginPerfPoint struct {
	atMs            int64
	pid             int
	running         bool
	cpuPercent      float64
	cpuValid        bool
	memorySupported bool
	memoryBytes     uint64
}

type backgroundProcessStats struct {
	id, name    string
	lastPID     int
	count       int
	activations int
	cpuCount    int
	cpuSum      float64
	cpuPeak     float64
	memCount    int
	memSum      uint64
	memPeak     uint64
}

type backgroundPerfSession struct {
	startedAtMs int64
	lastAtMs    int64
	sampleCount int
	cpuCount    int
	cpuSum      float64
	cpuPeak     float64
	memCount    int
	memSum      uint64
	memPeak     uint64
	processes   map[string]*backgroundProcessStats
	onDemand    map[string]*backgroundProcessStats
}

type pluginPerfRecord struct {
	id      string
	name    string
	runtime string
	pid     int
	sampler *procmetrics.Sampler
	points  []pluginPerfPoint
}

type pluginPerfTracker struct {
	mu              sync.Mutex
	records         map[string]*pluginPerfRecord
	hostProcs       map[string]int // normalized Desktop role -> OS PID
	timestampsMs    []int64
	lastSampleAt    time.Time
	pendingGUIPID   int
	activeBg        *backgroundPerfSession
	lastCompletedBg *AuditBackgroundPerfWindow

	execMu sync.RWMutex
	execs  map[string]*pluginExecCounter

	probePID func(int) procmetrics.Snapshot

	stopOnce sync.Once
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func newPluginPerfTracker() *pluginPerfTracker {
	return &pluginPerfTracker{
		records:   make(map[string]*pluginPerfRecord),
		hostProcs: make(map[string]int),
		execs:     make(map[string]*pluginExecCounter),
		probePID:  procmetrics.ReadPIDSnapshot,
		stopCh:    make(chan struct{}),
	}
}

func (t *pluginPerfTracker) start(e *Engine) {
	if t == nil {
		return
	}
	t.sample(e, time.Now())
	t.wg.Go(func() {
		ticker := time.NewTicker(pluginPerfSampleInterval)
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

func (t *pluginPerfTracker) stop() {
	if t == nil {
		return
	}
	t.stopOnce.Do(func() {
		close(t.stopCh)
	})
	t.wg.Wait()
}

func (t *pluginPerfTracker) execCounter(id string) *pluginExecCounter {
	if t == nil || id == "" {
		return nil
	}
	t.execMu.RLock()
	c := t.execs[id]
	t.execMu.RUnlock()
	if c != nil {
		return c
	}
	t.execMu.Lock()
	defer t.execMu.Unlock()
	if c = t.execs[id]; c == nil {
		c = &pluginExecCounter{}
		t.execs[id] = c
	}
	return c
}

func (t *pluginPerfTracker) recordExec(id string, d time.Duration) {
	c := t.execCounter(id)
	if c == nil {
		return
	}
	c.calls.Add(1)
	if d > 0 {
		c.execNs.Add(d.Nanoseconds())
	}
}

type pluginSnapshotDesc struct {
	id      string
	name    string
	runtime string
	pid     int
	running bool
}

type pidReading struct {
	snap procmetrics.Snapshot
	ok   bool
}

func normalizeHostRole(role string) (id, name string, ok bool) {
	switch strings.TrimSpace(role) {
	case "unicd", "service":
		return "system.unicd", "unicd", true
	case "gui":
		return "system.gui", "gui", true
	case "helper", "tray":
		return "system.helper", "helper", true
	case "quick_panel", "quick-panel":
		return "system.quick_panel", "quick-panel", true
	case "cue":
		return "system.cue", "cue", true
	default:
		return "", "", false
	}
}

// RegisterHostProcess registers a Desktop role, or unconditionally removes it
// when pid is nonpositive. Cue registration captures an immediate baseline.
func (e *Engine) RegisterHostProcess(role string, pid int) bool {
	if e == nil || e.perf == nil {
		return false
	}
	id, _, ok := normalizeHostRole(role)
	if !ok || id == "system.unicd" {
		return false
	}
	if pid <= 0 {
		return e.UnregisterHostProcess(role, 0)
	}
	t := e.perf
	t.mu.Lock()
	if t.hostProcs[id] == pid {
		t.mu.Unlock()
		return true
	}
	if old := t.hostProcs[id]; old > 0 {
		t.stopHostLocked(id, old, time.Now().UnixMilli())
	}
	if id == "system.gui" {
		t.finishBackgroundLocked(time.Now().UnixMilli())
		t.pendingGUIPID = 0
	}
	t.hostProcs[id] = pid
	t.mu.Unlock()
	if id != "system.cue" {
		return true
	}

	snap := t.probePID(pid)
	now := time.Now()
	t.mu.Lock()
	if t.hostProcs[id] == pid {
		atMs := t.appendTimestampLocked(now.UnixMilli())
		t.recordPluginSampleLocked(pluginSnapshotDesc{id: id, name: strings.TrimPrefix(id, "system."), runtime: "core", pid: pid, running: true}, pidReading{snap: snap, ok: true}, now, atMs)
	}
	t.mu.Unlock()
	return true
}

// UnregisterHostProcess captures a final sample before removing the PID.
// expectedPID prevents a delayed exit from removing a newer role instance.
func (e *Engine) UnregisterHostProcess(role string, expectedPID int) bool {
	if e == nil || e.perf == nil {
		return false
	}
	id, _, ok := normalizeHostRole(role)
	if !ok || id == "system.unicd" || expectedPID < 0 {
		return false
	}
	t := e.perf
	t.mu.Lock()
	pid := t.hostProcs[id]
	if pid <= 0 || (expectedPID > 0 && expectedPID != pid) {
		t.mu.Unlock()
		return true
	}
	t.mu.Unlock()

	snap := t.probePID(pid)
	now := time.Now()
	t.mu.Lock()
	if t.hostProcs[id] == pid {
		atMs := t.appendTimestampLocked(now.UnixMilli())
		t.recordPluginSampleLocked(pluginSnapshotDesc{id: id, name: strings.TrimPrefix(id, "system."), runtime: "core", pid: pid, running: true}, pidReading{snap: snap, ok: true}, now, atMs)
		t.stopHostLocked(id, pid, atMs+1)
	}
	t.mu.Unlock()
	return true
}

func (e *Engine) snapshotPluginDescs() []pluginSnapshotDesc {
	e.mu.Lock()
	instances := make(map[PluginID]plugin.Plugin, len(e.pluginInstances))
	maps.Copy(instances, e.pluginInstances)
	e.mu.Unlock()

	var hostProcs map[string]int
	if e.perf != nil {
		e.perf.mu.Lock()
		hostProcs = maps.Clone(e.perf.hostProcs)
		e.perf.mu.Unlock()
	}

	out := make([]pluginSnapshotDesc, 0, len(instances)+len(hostProcs)+1)
	if selfPID := os.Getpid(); selfPID > 0 {
		out = append(out, pluginSnapshotDesc{
			id:      "system.unicd",
			name:    "unicd",
			runtime: "core",
			pid:     selfPID,
			running: true,
		})
	}
	for id, pid := range hostProcs {
		if pid <= 0 {
			continue
		}
		out = append(out, pluginSnapshotDesc{
			id:      id,
			name:    strings.TrimPrefix(id, "system."),
			runtime: "core",
			pid:     pid,
			running: true,
		})
	}

	for id, p := range instances {
		if p == nil {
			continue
		}
		sid := string(id)
		rt := "builtin"
		pid := 0
		running := true
		if pp, ok := p.(pluginPIDProvider); ok {
			rt = "proc"
			pid = pp.ProcessPID()
			running = pid > 0
		} else if lm, ok := p.(luaPluginMarker); ok && lm.LuaPlugin() {
			rt = "lua"
		}
		out = append(out, pluginSnapshotDesc{
			id:      sid,
			name:    sid,
			runtime: rt,
			pid:     pid,
			running: running,
		})
	}
	slices.SortFunc(out, func(a, b pluginSnapshotDesc) int {
		return strings.Compare(a.id, b.id)
	})
	return out
}

func (t *pluginPerfTracker) sample(e *Engine, now time.Time) {
	t.sampleAt(e, now, true)
}

func (t *pluginPerfTracker) sampleAt(e *Engine, now time.Time, backgroundTick bool) {
	if t == nil || e == nil {
		return
	}
	descs := e.snapshotPluginDescs()
	t.mu.Lock()
	pendingGUI := t.pendingGUIPID
	t.mu.Unlock()

	readings := make(map[string]pidReading, len(descs))
	for _, d := range descs {
		if (d.runtime == "proc" || d.runtime == "core") && d.pid > 0 && t.probePID != nil {
			readings[d.id] = pidReading{snap: t.probePID(d.pid), ok: true}
		}
	}
	var pendingReading procmetrics.Snapshot
	if pendingGUI > 0 && t.probePID != nil {
		pendingReading = t.probePID(pendingGUI)
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.lastSampleAt = now
	atMs := t.appendTimestampLocked(now.UnixMilli())

	for _, d := range descs {
		if strings.HasPrefix(d.id, "system.") && d.id != "system.unicd" && t.hostProcs[d.id] != d.pid {
			continue
		}
		t.recordPluginSampleLocked(d, readings[d.id], now, atMs)
	}
	if t.pendingGUIPID > 0 {
		var snap procmetrics.Snapshot
		if t.pendingGUIPID == pendingGUI {
			snap = pendingReading
		} else if gui := readings["system.gui"]; gui.ok {
			snap = gui.snap
		}
		if snap.CPUStatus == procmetrics.StatusError && snap.MemoryStatus == procmetrics.StatusError {
			t.pendingGUIPID = 0
			t.activeBg = newBackgroundPerfSession(max(atMs, time.Now().UnixMilli()))
		}
	}
	if backgroundTick {
		t.recordBackgroundSampleLocked(atMs)
	}
}

func (t *pluginPerfTracker) recordPluginSampleLocked(d pluginSnapshotDesc, rd pidReading, now time.Time, atMs int64) {
	rec := t.records[d.id]
	isOSProc := d.runtime == "proc" || d.runtime == "core"
	if rec == nil {
		rec = &pluginPerfRecord{
			id:      d.id,
			name:    d.name,
			runtime: d.runtime,
			pid:     d.pid,
			sampler: procmetrics.NewSampler(),
		}
		t.records[d.id] = rec
	} else {
		if rec.runtime != d.runtime || (isOSProc && rec.pid != d.pid) {
			rec.sampler.Reset()
		}
		rec.name = d.name
		rec.runtime = d.runtime
		rec.pid = d.pid
	}

	pt := pluginPerfPoint{
		atMs:    atMs,
		pid:     d.pid,
		running: d.running,
	}

	var snap procmetrics.Snapshot
	if isOSProc {
		if !rd.ok {
			rec.sampler.Reset()
			rec.points = appendPerfPoint(rec.points, pt)
			return
		}
		snap = rd.snap
		if snap.Monotonic.IsZero() {
			snap.Monotonic = now
		}
		if snap.CPUStatus != procmetrics.StatusOK && snap.MemoryStatus != procmetrics.StatusOK {
			pt.running = false
			if snap.CPUStatus == procmetrics.StatusError && snap.MemoryStatus == procmetrics.StatusError && strings.HasPrefix(d.id, "system.") && d.id != "system.unicd" {
				t.stopHostLocked(d.id, d.pid, atMs+1)
				return
			}
		}
	} else {
		var curExecNs int64
		if c := t.execCounter(d.id); c != nil {
			curExecNs = c.execNs.Load()
		}
		snap = procmetrics.Snapshot{
			Monotonic: now,
			CPUTime:   float64(curExecNs) / 1e9,
			CPUStatus: procmetrics.StatusOK,
		}
	}

	delta := rec.sampler.SampleSnapshot(snap, pluginPerfSampleInterval)
	if pct, ok := delta.CPUPercent(); ok {
		pt.cpuPercent = round2(pct)
		pt.cpuValid = true
	}
	if isOSProc && delta.MemoryStatus == procmetrics.StatusOK {
		pt.memorySupported = true
		pt.memoryBytes = delta.MemoryFootprintBytes
	}

	rec.points = appendPerfPoint(rec.points, pt)
	if d.id == "system.cue" {
		t.recordBackgroundCueLocked(pt)
	}
}

func appendPerfPoint(points []pluginPerfPoint, pt pluginPerfPoint) []pluginPerfPoint {
	points = append(points, pt)
	if len(points) > pluginPerfMaxSamples {
		points = points[len(points)-pluginPerfMaxSamples:]
	}
	return points
}

func (t *pluginPerfTracker) appendTimestampLocked(atMs int64) int64 {
	if n := len(t.timestampsMs); n > 0 && atMs <= t.timestampsMs[n-1] {
		atMs = t.timestampsMs[n-1] + 1
	}
	t.timestampsMs = append(t.timestampsMs, atMs)
	if len(t.timestampsMs) > pluginPerfMaxSamples {
		t.timestampsMs = t.timestampsMs[len(t.timestampsMs)-pluginPerfMaxSamples:]
	}
	return atMs
}

func (t *pluginPerfTracker) stopHostLocked(id string, pid int, atMs int64) {
	if t.hostProcs[id] != pid {
		return
	}
	delete(t.hostProcs, id)
	if rec := t.records[id]; rec != nil {
		if n := len(rec.points); n > 0 && atMs <= rec.points[n-1].atMs {
			atMs = rec.points[n-1].atMs + 1
		}
		atMs = t.appendTimestampLocked(atMs)
		rec.points = appendPerfPoint(rec.points, pluginPerfPoint{atMs: atMs})
		rec.pid = 0
		rec.sampler.Reset()
	}
	if id == "system.gui" {
		t.pendingGUIPID = pid
	}
}

func newBackgroundPerfSession(startedAtMs int64) *backgroundPerfSession {
	return &backgroundPerfSession{
		startedAtMs: startedAtMs,
		processes:   make(map[string]*backgroundProcessStats, 3),
		onDemand:    make(map[string]*backgroundProcessStats, 1),
	}
}

func (s *backgroundPerfSession) record(p pluginPerfRecord, pt pluginPerfPoint, onDemand bool) {
	if !pt.running || (!pt.cpuValid && !pt.memorySupported) {
		return
	}
	group := s.processes
	if onDemand {
		group = s.onDemand
	}
	stats := group[p.id]
	if stats == nil {
		stats = &backgroundProcessStats{id: p.id, name: p.name}
		group[p.id] = stats
	}
	stats.count++
	if onDemand && stats.lastPID != pt.pid {
		stats.activations++
		stats.lastPID = pt.pid
	}
	if pt.cpuValid {
		stats.cpuCount++
		stats.cpuSum += pt.cpuPercent
		stats.cpuPeak = max(stats.cpuPeak, pt.cpuPercent)
	}
	if pt.memorySupported {
		stats.memCount++
		stats.memSum += pt.memoryBytes
		stats.memPeak = max(stats.memPeak, pt.memoryBytes)
	}
}

func (t *pluginPerfTracker) recordBackgroundCueLocked(pt pluginPerfPoint) {
	if t.activeBg == nil || t.pendingGUIPID != 0 || t.hostProcs["system.gui"] != 0 || pt.atMs <= t.activeBg.startedAtMs {
		return
	}
	if rec := t.records["system.cue"]; rec != nil {
		t.activeBg.record(*rec, pt, true)
	}
}

func (t *pluginPerfTracker) recordBackgroundSampleLocked(atMs int64) {
	s := t.activeBg
	if s == nil || t.pendingGUIPID != 0 || t.hostProcs["system.gui"] != 0 || atMs <= s.startedAtMs {
		return
	}
	var cpuTotal float64
	var memTotal uint64
	var cpuValid, memValid bool
	for _, id := range []string{"system.unicd", "system.helper", "system.quick_panel"} {
		rec := t.records[id]
		if rec == nil || len(rec.points) == 0 {
			continue
		}
		pt := rec.points[len(rec.points)-1]
		if pt.atMs != atMs || !pt.running {
			continue
		}
		s.record(*rec, pt, false)
		if pt.cpuValid {
			cpuTotal += pt.cpuPercent
			cpuValid = true
		}
		if pt.memorySupported {
			memTotal += pt.memoryBytes
			memValid = true
		}
	}
	if !cpuValid && !memValid {
		return
	}
	s.sampleCount++
	s.lastAtMs = atMs
	if cpuValid {
		s.cpuCount++
		s.cpuSum += cpuTotal
		s.cpuPeak = max(s.cpuPeak, cpuTotal)
	}
	if memValid {
		s.memCount++
		s.memSum += memTotal
		s.memPeak = max(s.memPeak, memTotal)
	}
}

func (s *backgroundPerfSession) snapshot(status string, endedAtMs int64) *AuditBackgroundPerfWindow {
	if s == nil || s.sampleCount == 0 {
		return nil
	}
	out := &AuditBackgroundPerfWindow{
		Status:               status,
		StartedAtMs:          s.startedAtMs,
		EndedAtMs:            max(endedAtMs, s.lastAtMs),
		SampleCount:          s.sampleCount,
		TotalPeakCPUPercent:  round2(s.cpuPeak),
		TotalPeakMemoryBytes: s.memPeak,
		Processes:            make([]AuditBackgroundPerfProcess, 0, len(s.processes)),
	}
	out.DurationMs = max(int64(0), out.EndedAtMs-out.StartedAtMs)
	if s.cpuCount > 0 {
		out.TotalAvgCPUPercent = round2(s.cpuSum / float64(s.cpuCount))
	}
	if s.memCount > 0 {
		out.TotalAvgMemoryBytes = s.memSum / uint64(s.memCount)
	}
	project := func(in map[string]*backgroundProcessStats) []AuditBackgroundPerfProcess {
		out := make([]AuditBackgroundPerfProcess, 0, len(in))
		for _, id := range slices.Sorted(maps.Keys(in)) {
			p := in[id]
			row := AuditBackgroundPerfProcess{ID: p.id, Name: p.name, Runtime: "core", SampleCount: p.count, Activations: p.activations, PeakCPUPercent: round2(p.cpuPeak), MemorySupported: p.memCount > 0, PeakMemoryBytes: p.memPeak}
			if p.cpuCount > 0 {
				row.AvgCPUPercent = round2(p.cpuSum / float64(p.cpuCount))
			}
			if p.memCount > 0 {
				row.AvgMemoryBytes = p.memSum / uint64(p.memCount)
			}
			out = append(out, row)
		}
		return out
	}
	out.Processes = project(s.processes)
	out.OnDemand = project(s.onDemand)
	return out
}

func (t *pluginPerfTracker) finishBackgroundLocked(atMs int64) {
	if snapshot := t.activeBg.snapshot("completed", atMs); snapshot != nil {
		t.lastCompletedBg = snapshot
	}
	t.activeBg = nil
}

func normalizePerfWindow(w string) (string, time.Duration) {
	switch strings.TrimSpace(w) {
	case "15m":
		return "15m", 15 * time.Minute
	case "24h":
		return "24h", 24 * time.Hour
	case "7d":
		return "7d", 7 * 24 * time.Hour
	default:
		return "1h", time.Hour
	}
}

func normalizePerfRuntime(rt string) string {
	switch strings.TrimSpace(rt) {
	case "core", "proc", "lua", "builtin":
		return strings.TrimSpace(rt)
	default:
		return "all"
	}
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return math.Round(v*100) / 100
}

// GetAuditPluginPerf returns per-plugin CPU and memory statistics and
// downsampled time-series data for the Audit Log performance view.
func (e *Engine) GetAuditPluginPerf(ctx context.Context, q AuditPluginPerfQuery) (AuditPluginPerfResult, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return AuditPluginPerfResult{}, gerr
	}
	defer release()

	winLabel, winDur := normalizePerfWindow(q.Window)
	rtFilter := normalizePerfRuntime(q.Runtime)

	if e.perf != nil {
		e.perf.sampleIfStale(e)
	}

	now := time.Now()
	res := AuditPluginPerfResult{
		Window:            winLabel,
		SampleIntervalMs:  pluginPerfSampleInterval.Milliseconds(),
		GeneratedMs:       now.UnixMilli(),
		TimestampsMs:      []int64{},
		TotalCPUSeries:    []float64{},
		TotalMemorySeries: []uint64{},
		Plugins:           []AuditPluginPerfSeries{},
	}
	if e.perf == nil {
		return res, nil
	}

	e.perf.buildResult(now.Add(-winDur).UnixMilli(), rtFilter, &res)
	return res, nil
}

func (t *pluginPerfTracker) sampleIfStale(e *Engine) {
	t.mu.Lock()
	stale := t.lastSampleAt.IsZero() || time.Since(t.lastSampleAt) >= 2*time.Second
	t.mu.Unlock()
	if stale {
		t.sampleAt(e, time.Now(), false)
	}
}

func (t *pluginPerfTracker) buildResult(cutoffMs int64, rtFilter string, res *AuditPluginPerfResult) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hostProcs["system.gui"] == 0 && t.pendingGUIPID == 0 {
		res.BackgroundWindow = t.activeBg.snapshot("active", time.Now().UnixMilli())
	}
	if res.BackgroundWindow == nil {
		res.BackgroundWindow = t.lastCompletedBg
	}

	bucketTS := t.chartTimestampsLocked(cutoffMs, pluginPerfChartPoints)
	res.TimestampsMs = bucketTS
	nBuckets := len(bucketTS)
	totalCPUSeries := make([]float64, nBuckets)
	totalMemSeries := make([]uint64, nBuckets)

	keys := slices.Sorted(maps.Keys(t.records))
	for _, id := range keys {
		rec := t.records[id]
		if rtFilter != "all" && rec.runtime != rtFilter {
			continue
		}
		pts := filterPerfPoints(rec.points, cutoffMs)
		if len(pts) == 0 {
			continue
		}
		series := t.buildPluginSeries(rec, pts, bucketTS)
		for i := range nBuckets {
			totalCPUSeries[i] = round2(totalCPUSeries[i] + series.CPUSeries[i])
			if series.MemorySupported && i < len(series.MemorySeries) {
				totalMemSeries[i] += series.MemorySeries[i]
			}
		}
		res.TotalCPUPercent += series.CurrentCPUPercent
		if series.MemorySupported {
			res.TotalMemoryBytes += series.CurrentMemoryBytes
		}
		res.Plugins = append(res.Plugins, series)
	}

	finalizePerfTotals(res, totalCPUSeries, totalMemSeries)
}

func (t *pluginPerfTracker) buildPluginSeries(rec *pluginPerfRecord, pts []pluginPerfPoint, bucketTS []int64) AuditPluginPerfSeries {
	latest := pts[len(pts)-1]
	var cpuSum, cpuPeak float64
	var cpuCount int
	var memSum, memPeak, memCount uint64
	memSupported := false
	for _, pt := range pts {
		if pt.running && pt.cpuValid {
			cpuSum += pt.cpuPercent
			cpuCount++
			cpuPeak = max(cpuPeak, pt.cpuPercent)
		}
		if pt.running && pt.memorySupported {
			memSupported = true
			memSum += pt.memoryBytes
			memCount++
			if pt.memoryBytes > memPeak {
				memPeak = pt.memoryBytes
			}
		}
	}

	var calls uint64
	if c := t.execCounter(rec.id); c != nil {
		calls = c.calls.Load()
	}

	series := AuditPluginPerfSeries{
		ID:                rec.id,
		Name:              rec.name,
		Runtime:           rec.runtime,
		PID:               latest.pid,
		Running:           latest.running,
		CurrentCPUPercent: latest.cpuPercent,
		PeakCPUPercent:    round2(cpuPeak),
		MemorySupported:   memSupported,
		Calls:             calls,
		CPUSeries:         alignCPUSeries(pts, bucketTS),
	}
	if !latest.running {
		series.PID = 0
		series.CurrentCPUPercent = 0
	}
	if cpuCount > 0 {
		series.AvgCPUPercent = round2(cpuSum / float64(cpuCount))
	}
	if memSupported {
		series.MemorySeries = alignMemSeries(pts, bucketTS)
		if latest.running {
			series.CurrentMemoryBytes = latest.memoryBytes
		}
		if memCount > 0 {
			series.AvgMemoryBytes = memSum / memCount
		}
		series.PeakMemoryBytes = memPeak
	}
	return series
}

func finalizePerfTotals(res *AuditPluginPerfResult, totalCPUSeries []float64, totalMemSeries []uint64) {
	res.TotalCPUPercent = round2(res.TotalCPUPercent)
	res.TotalCPUSeries = totalCPUSeries
	res.TotalMemorySeries = totalMemSeries

	for _, v := range totalCPUSeries {
		if v > res.PeakCPUPercent {
			res.PeakCPUPercent = v
		}
	}
	for _, v := range totalMemSeries {
		if v > res.PeakMemoryBytes {
			res.PeakMemoryBytes = v
		}
	}

	for i := range res.Plugins {
		if res.TotalCPUPercent > 0 {
			res.Plugins[i].CPUSharePercent = int(math.Round((res.Plugins[i].CurrentCPUPercent / res.TotalCPUPercent) * 100))
		}
		if res.Plugins[i].MemorySupported && res.TotalMemoryBytes > 0 {
			res.Plugins[i].MemorySharePercent = int(math.Round((float64(res.Plugins[i].CurrentMemoryBytes) / float64(res.TotalMemoryBytes)) * 100))
		}
	}

	slices.SortFunc(res.Plugins, func(a, b AuditPluginPerfSeries) int {
		if a.CurrentCPUPercent != b.CurrentCPUPercent {
			if a.CurrentCPUPercent > b.CurrentCPUPercent {
				return -1
			}
			return 1
		}
		if a.CurrentMemoryBytes != b.CurrentMemoryBytes {
			if a.CurrentMemoryBytes > b.CurrentMemoryBytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func filterTimestamps(all []int64, cutoffMs int64) []int64 {
	var out []int64
	for _, ts := range all {
		if ts >= cutoffMs {
			out = append(out, ts)
		}
	}
	if len(out) == 0 && len(all) > 0 {
		out = append(out, all[len(all)-1])
	}
	return out
}

func filterPerfPoints(all []pluginPerfPoint, cutoffMs int64) []pluginPerfPoint {
	var out []pluginPerfPoint
	for _, pt := range all {
		if pt.atMs >= cutoffMs {
			out = append(out, pt)
		}
	}
	return out
}

type perfBoundary struct {
	index    int
	priority int
	atMs     int64
}

// chartTimestampsLocked keeps process lifetime edges before reducing ordinary
// samples. Every series and total uses the same selected timestamp coordinates.
func (t *pluginPerfTracker) chartTimestampsLocked(cutoffMs int64, maxPts int) []int64 {
	ts := filterTimestamps(t.timestampsMs, cutoffMs)
	if len(ts) <= maxPts || maxPts <= 1 {
		out := make([]int64, len(ts))
		copy(out, ts)
		return out
	}
	indexByTime := make(map[int64]int, len(ts))
	for i, atMs := range ts {
		indexByTime[atMs] = i
	}
	boundaries := t.perfBoundariesLocked(indexByTime)
	selected := map[int]bool{0: true, len(ts) - 1: true}
	for _, edge := range boundaries {
		if len(selected) >= maxPts {
			break
		}
		selected[edge.index] = true
	}
	indices := make([]int, 0, maxPts)
	for index := range selected {
		indices = append(indices, index)
	}
	indices = fillPerfTimestampGaps(ts, indices, maxPts)
	out := make([]int64, 0, len(indices))
	for _, index := range indices {
		out = append(out, ts[index])
	}
	return out
}

func (t *pluginPerfTracker) perfBoundariesLocked(indexByTime map[int64]int) []perfBoundary {
	boundaries := make([]perfBoundary, 0)
	for _, rec := range t.records {
		if rec.runtime != "core" && rec.runtime != "proc" {
			continue
		}
		priority := 2
		if rec.runtime == "core" {
			priority = 1
		}
		if rec.id == "system.cue" {
			priority = 0
		}
		for i, point := range rec.points {
			index, ok := indexByTime[point.atMs]
			if !ok {
				continue
			}
			if i > 0 && point.running == rec.points[i-1].running && point.pid == rec.points[i-1].pid {
				continue
			}
			boundaries = append(boundaries, perfBoundary{index: index, priority: priority, atMs: point.atMs})
		}
	}
	slices.SortFunc(boundaries, func(a, b perfBoundary) int {
		if a.priority != b.priority {
			return a.priority - b.priority
		}
		if a.atMs != b.atMs {
			if a.atMs > b.atMs {
				return -1
			}
			return 1
		}
		return a.index - b.index
	})
	return boundaries
}

func fillPerfTimestampGaps(ts []int64, indices []int, maxPts int) []int {
	for len(indices) < maxPts {
		slices.Sort(indices)
		bestGap := int64(-1)
		bestIndex := -1
		for i := 1; i < len(indices); i++ {
			left, right := indices[i-1], indices[i]
			if right-left < 2 || ts[right]-ts[left] <= bestGap {
				continue
			}
			target := ts[left] + (ts[right]-ts[left])/2
			mid := left + sort.Search(right-left, func(offset int) bool { return ts[left+offset] >= target })
			mid = max(left+1, min(mid, right-1))
			bestGap = ts[right] - ts[left]
			bestIndex = mid
		}
		if bestIndex < 0 {
			break
		}
		indices = append(indices, bestIndex)
	}
	slices.Sort(indices)
	return indices
}

func alignCPUSeries(pts []pluginPerfPoint, bucketTS []int64) []float64 {
	out := make([]float64, len(bucketTS))
	if len(pts) == 0 || len(bucketTS) == 0 {
		return out
	}
	j := 0
	for i, ts := range bucketTS {
		if ts < pts[0].atMs {
			continue
		}
		for j+1 < len(pts) && pts[j+1].atMs <= ts {
			j++
		}
		out[i] = pts[j].cpuPercent
	}
	return out
}

func alignMemSeries(pts []pluginPerfPoint, bucketTS []int64) []uint64 {
	out := make([]uint64, len(bucketTS))
	if len(pts) == 0 || len(bucketTS) == 0 {
		return out
	}
	j := 0
	for i, ts := range bucketTS {
		if ts < pts[0].atMs {
			continue
		}
		for j+1 < len(pts) && pts[j+1].atMs <= ts {
			j++
		}
		out[i] = pts[j].memoryBytes
	}
	return out
}
