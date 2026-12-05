package engine

import (
	"context"
	"maps"
	"math"
	"os"
	"slices"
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
	Window            string                  `json:"window"`
	SampleIntervalMs  int64                   `json:"sample_interval_ms"`
	GeneratedMs       int64                   `json:"generated_ms"`
	TimestampsMs      []int64                 `json:"timestamps_ms"`
	TotalCPUPercent   float64                 `json:"total_cpu_percent"`
	PeakCPUPercent    float64                 `json:"peak_cpu_percent"`
	TotalMemoryBytes  uint64                  `json:"total_memory_bytes"`
	PeakMemoryBytes   uint64                  `json:"peak_memory_bytes"`
	TotalCPUSeries    []float64               `json:"total_cpu_series"`
	TotalMemorySeries []uint64                `json:"total_memory_series"`
	Plugins           []AuditPluginPerfSeries `json:"plugins"`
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
	memorySupported bool
	memoryBytes     uint64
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
	mu           sync.Mutex
	records      map[string]*pluginPerfRecord
	hostProcs    map[string]int // role ("gui", "helper", "quick_panel") -> OS PID
	timestampsMs []int64
	lastSampleAt time.Time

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
	default:
		return "", "", false
	}
}

// RegisterHostProcess registers or unregisters (pid <= 0) a local unic process
// role (gui, helper/tray, quick_panel) so the local Audit Performance panel
// includes its live CPU and memory usage alongside unicd and plugins.
func (e *Engine) RegisterHostProcess(role string, pid int) bool {
	if e == nil || e.perf == nil {
		return false
	}
	id, _, ok := normalizeHostRole(role)
	if !ok || id == "system.unicd" {
		return false
	}
	e.perf.mu.Lock()
	if pid <= 0 {
		delete(e.perf.hostProcs, id)
	} else {
		e.perf.hostProcs[id] = pid
	}
	e.perf.mu.Unlock()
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
	if t == nil || e == nil {
		return
	}
	descs := e.snapshotPluginDescs()
	atMs := now.UnixMilli()

	readings := make(map[string]pidReading, len(descs))
	for _, d := range descs {
		if (d.runtime == "proc" || d.runtime == "core") && d.pid > 0 && t.probePID != nil {
			readings[d.id] = pidReading{snap: t.probePID(d.pid), ok: true}
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.lastSampleAt = now
	t.timestampsMs = append(t.timestampsMs, atMs)
	if len(t.timestampsMs) > pluginPerfMaxSamples {
		t.timestampsMs = t.timestampsMs[len(t.timestampsMs)-pluginPerfMaxSamples:]
	}

	for _, d := range descs {
		t.recordPluginSampleLocked(d, readings[d.id], now, atMs)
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
	}
	if isOSProc && delta.MemoryStatus == procmetrics.StatusOK {
		pt.memorySupported = true
		pt.memoryBytes = delta.MemoryFootprintBytes
	}

	rec.points = appendPerfPoint(rec.points, pt)
}

func appendPerfPoint(points []pluginPerfPoint, pt pluginPerfPoint) []pluginPerfPoint {
	points = append(points, pt)
	if len(points) > pluginPerfMaxSamples {
		points = points[len(points)-pluginPerfMaxSamples:]
	}
	return points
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
		t.sample(e, time.Now())
	}
}

func (t *pluginPerfTracker) buildResult(cutoffMs int64, rtFilter string, res *AuditPluginPerfResult) {
	t.mu.Lock()
	defer t.mu.Unlock()

	bucketTS := downsampleTimestamps(filterTimestamps(t.timestampsMs, cutoffMs), pluginPerfChartPoints)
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
	var memSum, memPeak, memCount uint64
	memSupported := false
	for _, pt := range pts {
		cpuSum += pt.cpuPercent
		if pt.cpuPercent > cpuPeak {
			cpuPeak = pt.cpuPercent
		}
		if pt.memorySupported {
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
		AvgCPUPercent:     round2(cpuSum / float64(len(pts))),
		PeakCPUPercent:    round2(cpuPeak),
		MemorySupported:   memSupported,
		Calls:             calls,
		CPUSeries:         alignCPUSeries(pts, bucketTS),
	}
	if memSupported {
		series.MemorySeries = alignMemSeries(pts, bucketTS)
		series.CurrentMemoryBytes = latest.memoryBytes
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
	if len(out) == 0 && len(all) > 0 {
		out = append(out, all[len(all)-1])
	}
	return out
}

func downsampleTimestamps(ts []int64, maxPts int) []int64 {
	if len(ts) <= maxPts || maxPts <= 1 {
		out := make([]int64, len(ts))
		copy(out, ts)
		return out
	}
	out := make([]int64, maxPts)
	for i := range maxPts {
		idx := int(math.Round(float64(i) * float64(len(ts)-1) / float64(maxPts-1)))
		out[i] = ts[idx]
	}
	return out
}

func alignCPUSeries(pts []pluginPerfPoint, bucketTS []int64) []float64 {
	out := make([]float64, len(bucketTS))
	if len(pts) == 0 || len(bucketTS) == 0 {
		return out
	}
	j := 0
	for i, ts := range bucketTS {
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
		for j+1 < len(pts) && pts[j+1].atMs <= ts {
			j++
		}
		out[i] = pts[j].memoryBytes
	}
	return out
}
