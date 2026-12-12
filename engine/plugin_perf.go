package engine

import (
	"context"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/plugin"
)

const (
	pluginPerfSampleInterval = 5 * time.Second
	pluginPerfMaxSamples     = 1024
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
	stamp           perfTimestamp
	pid             int
	running         bool
	cpuPercent      float64
	cpuValid        bool
	memorySupported bool
	memoryBytes     uint64
	calls           uint64
}

type perfTimestamp struct {
	at                  time.Time
	wallMs              int64
	bootElapsed         time.Duration
	goElapsedNs         int64
	seq                 uint64
	generation          int64
	kind                string
	guiAbsent           bool
	backgroundSessionID string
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
	id                     string
	generation             int64
	startedAt              perfTimestamp
	lastMarker             perfTimestamp
	sampleCount            int
	cpuCount               int
	cpuSum                 float64
	cpuPeak                float64
	memCount               int
	memSum                 uint64
	memPeak                uint64
	panelAbsentCPUTicks    int
	panelAbsentMemoryTicks int
	processes              map[string]*backgroundProcessStats
	onDemand               map[string]*backgroundProcessStats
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
	persistMu       sync.Mutex
	mu              sync.Mutex
	runID           string
	runStartAt      time.Time
	auditGen        int64
	lastStoredSeq   uint64
	pendingSessions []audit.PerfSession
	records         map[string]*pluginPerfRecord
	hostProcs       map[string]int // normalized Desktop role -> OS PID
	timestamps      []perfTimestamp
	nextSampleSeq   uint64
	useBoot         bool
	lastBootElapsed time.Duration
	bootWallMinMs   int64
	bootWallMaxMs   int64
	goWallMinMs     int64
	goWallMaxMs     int64
	bootWallSet     bool
	goWallSet       bool
	lastSampleAt    time.Time
	pendingGUIPID   int
	activeBg        *backgroundPerfSession
	lastCompletedBg *backgroundPerfSession
	completedBgEnd  perfTimestamp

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
		probePID:  procmetrics.ReadPIDPerformanceSnapshot,
		useBoot:   true,
		stopCh:    make(chan struct{}),
	}
}

func (t *pluginPerfTracker) start(e *Engine) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.runID = string(e.instance)
	t.runStartAt = time.Now()
	t.auditGen = e.auditGeneration()
	t.mu.Unlock()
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

func (t *pluginPerfTracker) stop(e *Engine) {
	if t == nil {
		return
	}
	t.stopOnce.Do(func() {
		close(t.stopCh)
	})
	t.wg.Wait()
	t.mu.Lock()
	stamp := t.appendTimestampLocked()
	t.timestamps[len(t.timestamps)-1].kind = "stop"
	for _, rec := range t.records {
		if len(rec.points) > 0 && rec.points[len(rec.points)-1].running {
			rec.points = appendPerfPoint(rec.points, pluginPerfPoint{stamp: stamp})
		}
	}
	if t.activeBg != nil {
		t.finishBackgroundWithStatusLocked(perfClockStamp(), "interrupted")
	}
	t.mu.Unlock()
	e.flushPendingPerf()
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
	case "stack":
		return "system.stack", "stack", true
	default:
		return "", "", false
	}
}

func isOnDemandHostID(id string) bool {
	return id == "system.cue" || id == "system.stack"
}

// RegisterHostProcess registers a Desktop role, or unconditionally removes it
// when pid is nonpositive. Registration captures an immediate OS baseline when
// the process can be probed; CPU needs a second sample to form an interval.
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
	defer e.flushPendingPerf()
	t.mu.Lock()
	if t.hostProcs[id] == pid {
		t.mu.Unlock()
		return true
	}
	if old := t.hostProcs[id]; old > 0 {
		t.stopHostLocked(id, old)
	}
	if id == "system.gui" {
		t.finishBackgroundLocked(perfClockStamp())
		t.pendingGUIPID = 0
	}
	t.hostProcs[id] = pid
	t.mu.Unlock()

	snap := t.probePID(pid)
	if snap.CPUStatus == procmetrics.StatusError && snap.MemoryStatus == procmetrics.StatusError {
		return true
	}
	now := time.Now()
	t.mu.Lock()
	if t.hostProcs[id] == pid {
		stamp := t.appendTimestampLocked()
		stamp.kind = "start"
		t.timestamps[len(t.timestamps)-1].kind = stamp.kind
		t.recordPluginSampleLocked(pluginSnapshotDesc{id: id, name: strings.TrimPrefix(id, "system."), runtime: "core", pid: pid, running: true}, pidReading{snap: snap, ok: true}, now, stamp)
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
	defer e.flushPendingPerf()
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
		stamp := t.appendTimestampLocked()
		stamp.kind = "boundary"
		t.recordPluginSampleLocked(pluginSnapshotDesc{id: id, name: strings.TrimPrefix(id, "system."), runtime: "core", pid: pid, running: true}, pidReading{snap: snap, ok: true}, now, stamp)
		t.stopHostLocked(id, pid)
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

	t.lastSampleAt = now
	stamp := t.appendTimestampLocked()
	if backgroundTick {
		stamp.kind = "tick"
	} else {
		stamp.kind = "boundary"
	}
	t.timestamps[len(t.timestamps)-1].kind = stamp.kind

	for _, d := range descs {
		if strings.HasPrefix(d.id, "system.") && d.id != "system.unicd" && t.hostProcs[d.id] != d.pid {
			continue
		}
		t.recordPluginSampleLocked(d, readings[d.id], now, stamp)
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
			t.beginBackgroundLocked(t.appendTimestampLocked())
		}
	}
	if backgroundTick {
		t.recordBackgroundSampleLocked(stamp)
	}
	t.mu.Unlock()
	e.flushPendingPerf()
}

func (t *pluginPerfTracker) recordPluginSampleLocked(d pluginSnapshotDesc, rd pidReading, now time.Time, stamp perfTimestamp) {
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
		stamp:   stamp,
		pid:     d.pid,
		running: d.running,
	}
	if c := t.execCounter(d.id); c != nil {
		pt.calls = c.calls.Load()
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
				t.stopHostLocked(d.id, d.pid)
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
	if isOnDemandHostID(d.id) {
		t.recordBackgroundOnDemandLocked(d.id, pt)
	}
}

func appendPerfPoint(points []pluginPerfPoint, pt pluginPerfPoint) []pluginPerfPoint {
	points = append(points, pt)
	if len(points) > pluginPerfMaxSamples {
		points = points[len(points)-pluginPerfMaxSamples:]
	}
	return points
}

func (t *pluginPerfTracker) appendTimestampLocked() perfTimestamp {
	t.nextSampleSeq++
	stamp := perfClockStamp()
	if t.runStartAt.IsZero() {
		t.runStartAt = stamp.at
	}
	t.observeClockLocked(stamp)
	stamp.seq = t.nextSampleSeq
	stamp.generation = t.auditGen
	stamp.kind = "boundary"
	stamp.wallMs = stamp.at.UnixMilli() + perfWallOffsetMs()
	stamp.goElapsedNs = max(int64(0), stamp.at.Sub(t.runStartAt).Nanoseconds())
	goOffset := stamp.wallMs - stamp.goElapsedNs/int64(time.Millisecond)
	if !t.goWallSet {
		t.goWallMinMs, t.goWallMaxMs, t.goWallSet = goOffset, goOffset, true
	} else {
		t.goWallMinMs = min(t.goWallMinMs, goOffset)
		t.goWallMaxMs = max(t.goWallMaxMs, goOffset)
	}
	if stamp.bootElapsed > 0 {
		bootOffset := stamp.wallMs - stamp.bootElapsed.Milliseconds()
		if !t.bootWallSet {
			t.bootWallMinMs, t.bootWallMaxMs, t.bootWallSet = bootOffset, bootOffset, true
		} else {
			t.bootWallMinMs = min(t.bootWallMinMs, bootOffset)
			t.bootWallMaxMs = max(t.bootWallMaxMs, bootOffset)
		}
	}
	if t.activeBg != nil && t.pendingGUIPID == 0 && t.hostProcs["system.gui"] == 0 && stamp.seq > t.activeBg.startedAt.seq {
		stamp.guiAbsent = true
		stamp.backgroundSessionID = t.activeBg.id
	}
	t.timestamps = append(t.timestamps, stamp)
	if len(t.timestamps) > pluginPerfMaxSamples {
		t.timestamps = t.timestamps[len(t.timestamps)-pluginPerfMaxSamples:]
	}
	return stamp
}

func perfClockStamp() perfTimestamp {
	return perfTimestamp{at: time.Now(), bootElapsed: perfBootElapsed()}
}

func (t *pluginPerfTracker) observeClockLocked(stamp perfTimestamp) {
	if stamp.bootElapsed <= 0 || (t.lastBootElapsed > 0 && stamp.bootElapsed < t.lastBootElapsed) {
		t.useBoot = false
	}
	t.lastBootElapsed = stamp.bootElapsed
}

func perfElapsed(later, earlier perfTimestamp, useBoot bool) time.Duration {
	if useBoot {
		return max(time.Duration(0), later.bootElapsed-earlier.bootElapsed)
	}
	return max(time.Duration(0), later.at.Sub(earlier.at))
}

func projectPerfMillis(now, earlier perfTimestamp, generatedMs int64, useBoot bool) int64 {
	return generatedMs - perfElapsed(now, earlier, useBoot).Milliseconds()
}

func (t *pluginPerfTracker) stopHostLocked(id string, pid int) {
	if t.hostProcs[id] != pid {
		return
	}
	delete(t.hostProcs, id)
	if rec := t.records[id]; rec != nil {
		stamp := t.appendTimestampLocked()
		stamp.kind = "stop"
		t.timestamps[len(t.timestamps)-1].kind = stamp.kind
		rec.points = appendPerfPoint(rec.points, pluginPerfPoint{stamp: stamp})
		rec.pid = 0
		rec.sampler.Reset()
	}
	if id == "system.gui" {
		t.pendingGUIPID = pid
	}
}

func newBackgroundPerfSession(stamp perfTimestamp) *backgroundPerfSession {
	return &backgroundPerfSession{
		startedAt: stamp,
		processes: make(map[string]*backgroundProcessStats, 3),
		onDemand:  make(map[string]*backgroundProcessStats, 2),
	}
}

func (t *pluginPerfTracker) beginBackgroundLocked(stamp perfTimestamp) {
	s := newBackgroundPerfSession(stamp)
	s.id = fmt.Sprintf("%s-%d", t.runID, stamp.seq)
	s.generation = stamp.generation
	t.activeBg = s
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

func (t *pluginPerfTracker) recordBackgroundOnDemandLocked(id string, pt pluginPerfPoint) {
	if t.activeBg == nil || t.pendingGUIPID != 0 || t.hostProcs["system.gui"] != 0 || pt.stamp.seq <= t.activeBg.startedAt.seq {
		return
	}
	if rec := t.records[id]; rec != nil {
		t.activeBg.record(*rec, pt, true)
	}
}

func (t *pluginPerfTracker) recordBackgroundSampleLocked(stamp perfTimestamp) {
	s := t.activeBg
	if s == nil || t.pendingGUIPID != 0 || t.hostProcs["system.gui"] != 0 || stamp.seq <= s.startedAt.seq {
		return
	}
	var cpuTotal float64
	var memTotal uint64
	var cpuValid, memValid, memIncomplete bool
	for _, id := range []string{"system.unicd", "system.helper", "system.quick_panel"} {
		rec := t.records[id]
		if rec == nil || len(rec.points) == 0 {
			continue
		}
		pt := rec.points[len(rec.points)-1]
		if pt.stamp.seq != stamp.seq || !pt.running {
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
		} else {
			memIncomplete = true
		}
	}
	if !cpuValid && !memValid {
		return
	}
	s.sampleCount++
	if s.sampleCount == 1 || perfElapsed(stamp, s.lastMarker, t.useBoot) >= time.Hour {
		s.lastMarker = stamp
		t.pendingSessions = append(t.pendingSessions, audit.PerfSession{
			Generation: s.generation,
			SessionID:  s.id, RunID: t.runID, Status: "active",
			StartedAtMs:      s.startedAt.wallMs,
			StartedElapsedNs: s.startedAt.bootElapsed.Nanoseconds(),
			RecordedAtMs:     stamp.wallMs,
		})
	}
	s.recordTotals(cpuTotal, memTotal, cpuValid, memValid && !memIncomplete, t.hostProcs["system.quick_panel"] == 0)
}

// Track absent panel ticks apart from actual readings to preserve its sample count and peak.
func (s *backgroundPerfSession) recordTotals(cpuTotal float64, memTotal uint64, cpuValid, memValid, panelAbsent bool) {
	if cpuValid {
		s.cpuCount++
		s.cpuSum += cpuTotal
		s.cpuPeak = max(s.cpuPeak, cpuTotal)
		if panelAbsent {
			s.panelAbsentCPUTicks++
		}
	}
	if memValid {
		s.memCount++
		s.memSum += memTotal
		s.memPeak = max(s.memPeak, memTotal)
		if panelAbsent {
			s.panelAbsentMemoryTicks++
		}
	}
}

func (s *backgroundPerfSession) snapshot(status string, endedAt, now perfTimestamp, generatedMs int64, useBoot bool) *AuditBackgroundPerfWindow {
	if s == nil || s.sampleCount == 0 {
		return nil
	}
	startedAtMs := projectPerfMillis(now, s.startedAt, generatedMs, useBoot)
	endedAtMs := projectPerfMillis(now, endedAt, generatedMs, useBoot)
	out := &AuditBackgroundPerfWindow{
		Status:               status,
		StartedAtMs:          startedAtMs,
		EndedAtMs:            max(endedAtMs, startedAtMs),
		SampleCount:          s.sampleCount,
		TotalPeakCPUPercent:  round2(s.cpuPeak),
		TotalPeakMemoryBytes: s.memPeak,
		MemorySupported:      s.memCount > 0,
		Processes:            make([]AuditBackgroundPerfProcess, 0, len(s.processes)),
	}
	out.DurationMs = perfElapsed(endedAt, s.startedAt, useBoot).Milliseconds()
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
			cpuCount, memCount := p.cpuCount, p.memCount
			if id == "system.quick_panel" {
				cpuCount += s.panelAbsentCPUTicks
				memCount += s.panelAbsentMemoryTicks
			}
			if p.cpuCount > 0 {
				row.AvgCPUPercent = round2(p.cpuSum / float64(cpuCount))
			}
			if p.memCount > 0 {
				row.AvgMemoryBytes = p.memSum / uint64(memCount)
			}
			out = append(out, row)
		}
		return out
	}
	out.Processes = project(s.processes)
	out.OnDemand = project(s.onDemand)
	return out
}

func (t *pluginPerfTracker) finishBackgroundLocked(endedAt perfTimestamp) {
	t.finishBackgroundWithStatusLocked(endedAt, "completed")
}

func (t *pluginPerfTracker) finishBackgroundWithStatusLocked(endedAt perfTimestamp, status string) {
	t.observeClockLocked(endedAt)
	if t.activeBg != nil && t.activeBg.sampleCount > 0 {
		t.lastCompletedBg = t.activeBg
		t.completedBgEnd = endedAt
		startMs := t.activeBg.startedAt.wallMs
		endMs := endedAt.at.UnixMilli() + perfWallOffsetMs()
		t.pendingSessions = append(t.pendingSessions, audit.PerfSession{
			Generation: t.activeBg.generation,
			SessionID:  t.activeBg.id, RunID: t.runID, Status: status,
			StartedAtMs: startMs, EndedAtMs: max(startMs, endMs),
			StartedElapsedNs: t.activeBg.startedAt.bootElapsed.Nanoseconds(),
			EndedElapsedNs:   endedAt.bootElapsed.Nanoseconds(),
			DurationMs:       perfElapsed(endedAt, t.activeBg.startedAt, t.useBoot).Milliseconds(),
		})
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
	case "30d":
		return "30d", 30 * 24 * time.Hour
	case "90d":
		return "90d", 90 * 24 * time.Hour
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
// retained time-series data for the Audit Log performance view.
func (e *Engine) GetAuditPluginPerf(ctx context.Context, q AuditPluginPerfQuery) (AuditPluginPerfResult, error) {
	if q.SinceMs < 0 || q.UntilMs < 0 || (q.SinceMs == 0) != (q.UntilMs == 0) || (q.SinceMs > 0 && q.SinceMs > q.UntilMs) {
		return AuditPluginPerfResult{}, newErr(CodeInvalidArgument, "invalid performance time range")
	}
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

	res := AuditPluginPerfResult{
		Window:            winLabel,
		SampleIntervalMs:  pluginPerfSampleInterval.Milliseconds(),
		GeneratedMs:       time.Now().UnixMilli() + perfWallOffsetMs(),
		TimestampsMs:      []int64{},
		TotalCPUSeries:    []float64{},
		TotalMemorySeries: []uint64{},
		Plugins:           []AuditPluginPerfSeries{},
	}
	if e.perf == nil {
		return res, nil
	}
	if e.audit == nil && q.SinceMs > 0 {
		return AuditPluginPerfResult{}, newErr(CodeUnavailable, "persistent performance history is disabled")
	}
	if e.audit != nil {
		sinceMs, untilMs := res.GeneratedMs-winDur.Milliseconds(), res.GeneratedMs
		if q.SinceMs > 0 {
			sinceMs, untilMs = q.SinceMs, q.UntilMs
			res.Window = "custom"
		}
		if err := e.buildPersistedPerfResult(ctx, max(0, sinceMs), untilMs, rtFilter, &res); err != nil {
			return AuditPluginPerfResult{}, err
		}
		availability := toPublicAvailability(e.audit.Availability(ctx))
		res.Availability = &availability
		return res, nil
	}

	e.perf.buildResult(winDur, rtFilter, &res)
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

func (t *pluginPerfTracker) buildResult(window time.Duration, rtFilter string, res *AuditPluginPerfResult) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := perfClockStamp()
	t.observeClockLocked(now)
	res.GeneratedMs = now.at.UnixMilli() + perfWallOffsetMs()
	if t.hostProcs["system.gui"] == 0 && t.pendingGUIPID == 0 {
		res.BackgroundWindow = t.activeBg.snapshot("active", now, now, res.GeneratedMs, t.useBoot)
	}
	if res.BackgroundWindow == nil {
		res.BackgroundWindow = t.lastCompletedBg.snapshot("completed", t.completedBgEnd, now, res.GeneratedMs, t.useBoot)
	}

	bucketTS := filterTimestamps(t.timestamps, now, window, t.useBoot)
	res.TimestampsMs = make([]int64, len(bucketTS))
	for i, stamp := range bucketTS {
		res.TimestampsMs[i] = projectPerfMillis(now, stamp, res.GeneratedMs, t.useBoot)
	}
	nBuckets := len(bucketTS)
	totalCPUSeries := make([]float64, nBuckets)
	totalMemSeries := make([]uint64, nBuckets)
	res.MemoryChartGaps = make([]bool, nBuckets)

	keys := slices.Sorted(maps.Keys(t.records))
	for _, id := range keys {
		rec := t.records[id]
		if rtFilter != "all" && rec.runtime != rtFilter {
			continue
		}
		pts, chartPts := windowPerfPoints(rec.points, now, window, t.useBoot)
		if len(pts) == 0 && (len(chartPts) == 0 || !t.isCurrentHostLocked(id, rec)) {
			continue
		}
		series := t.buildPluginSeries(rec, pts, chartPts, bucketTS)
		if rec.runtime == "core" || rec.runtime == "proc" {
			pointIndex := 0
			for i, ts := range bucketTS {
				if ts.seq < chartPts[0].stamp.seq {
					continue
				}
				for pointIndex+1 < len(chartPts) && chartPts[pointIndex+1].stamp.seq <= ts.seq {
					pointIndex++
				}
				pt := chartPts[pointIndex]
				if pt.running && !pt.memorySupported {
					res.MemoryChartGaps[i] = true
				}
			}
		}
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

func (t *pluginPerfTracker) isCurrentHostLocked(id string, rec *pluginPerfRecord) bool {
	if rec == nil || len(rec.points) == 0 || !rec.points[len(rec.points)-1].running {
		return false
	}
	if id == "system.unicd" {
		return true
	}
	return rec.runtime == "core" && t.hostProcs[id] == rec.pid
}

func (t *pluginPerfTracker) buildPluginSeries(rec *pluginPerfRecord, pts, chartPts []pluginPerfPoint, bucketTS []perfTimestamp) AuditPluginPerfSeries {
	latest := chartPts[len(chartPts)-1]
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
	if !memSupported {
		for _, pt := range chartPts {
			if pt.memorySupported {
				memSupported = true
				break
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
		CPUSeries:         alignCPUSeries(chartPts, bucketTS),
	}
	if !latest.running {
		series.PID = 0
		series.CurrentCPUPercent = 0
	}
	if cpuCount > 0 {
		series.AvgCPUPercent = round2(cpuSum / float64(cpuCount))
	}
	if memSupported {
		series.MemorySeries = alignMemSeries(chartPts, bucketTS)
		if latest.running && latest.memorySupported {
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

func filterTimestamps(all []perfTimestamp, now perfTimestamp, window time.Duration, useBoot bool) []perfTimestamp {
	var out []perfTimestamp
	for _, ts := range all {
		if perfElapsed(now, ts, useBoot) <= window {
			out = append(out, ts)
		}
	}
	return out
}

// windowPerfPoints returns the in-window samples and a chart view with the
// immediately preceding point, if one exists. The preceding point is only a
// left-edge baseline; it does not contribute to window averages or peaks.
func windowPerfPoints(all []pluginPerfPoint, now perfTimestamp, span time.Duration, useBoot bool) (window, chart []pluginPerfPoint) {
	index := 0
	for index < len(all) && perfElapsed(now, all[index].stamp, useBoot) > span {
		index++
	}
	window = all[index:]
	chart = window
	if index > 0 {
		chart = all[index-1:]
	}
	return window, chart
}

func alignCPUSeries(pts []pluginPerfPoint, bucketTS []perfTimestamp) []float64 {
	out := make([]float64, len(bucketTS))
	if len(pts) == 0 || len(bucketTS) == 0 {
		return out
	}
	j := 0
	for i, ts := range bucketTS {
		if ts.seq < pts[0].stamp.seq {
			continue
		}
		for j+1 < len(pts) && pts[j+1].stamp.seq <= ts.seq {
			j++
		}
		out[i] = pts[j].cpuPercent
	}
	return out
}

func alignMemSeries(pts []pluginPerfPoint, bucketTS []perfTimestamp) []uint64 {
	out := make([]uint64, len(bucketTS))
	if len(pts) == 0 || len(bucketTS) == 0 {
		return out
	}
	j := 0
	for i, ts := range bucketTS {
		if ts.seq < pts[0].stamp.seq {
			continue
		}
		for j+1 < len(pts) && pts[j+1].stamp.seq <= ts.seq {
			j++
		}
		out[i] = pts[j].memoryBytes
	}
	return out
}
