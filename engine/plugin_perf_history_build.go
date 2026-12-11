package engine

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

type perfHistoryBaselines interface {
	QueryPerfSampleBefore(context.Context, int64) (audit.PerfSample, bool, error)
	QueryPerfRunSampleBeforeElapsed(context.Context, string, int64, bool) (audit.PerfSample, bool, error)
}

type perfHistoryClock struct {
	runID    string
	now      perfTimestamp
	useBoot  bool
	goNowNs  int64
	wallSkew int64
}

type perfHistoryBuild struct {
	sinceMs       int64
	untilMs       int64
	querySince    int64
	queryUntil    int64
	generatedMs   int64
	runtimeFilter string
	clock         perfHistoryClock
	stats         map[string]*perfHistoryStats
	callBaseline  map[string]uint64
	raw           []perfHistoryFrame
	buckets       []perfHistoryBucket
	previous      perfHistoryFrame
	hasPrevious   bool
	peakCPU       float64
	peakMem       uint64
	resolution    int64
	bucketCount   int
	keepRecentRaw bool
}

func (e *Engine) buildPersistedPerfResult(ctx context.Context, sinceMs, untilMs int64, runtimeFilter string, out *AuditPluginPerfResult) error {
	if untilMs < sinceMs {
		return newErr(CodeInvalidArgument, "invalid performance time range")
	}
	if err := e.audit.Flush(ctx); err != nil {
		return newErr(CodeUnavailable, "performance history is unavailable")
	}
	h := newPerfHistoryBuild(e.perf.historyClock(out.GeneratedMs), sinceMs, untilMs, runtimeFilter, out)
	if err := h.loadBaselines(ctx, e.audit); err != nil {
		return newErr(CodeUnavailable, "performance history is unavailable")
	}
	if err := e.scanPerfHistory(ctx, h.querySince, h.queryUntil, h.acceptSample); err != nil {
		return newErr(CodeUnavailable, "performance history is unavailable")
	}
	h.fillChart(out)
	live := out.Window != "custom" || untilMs >= out.GeneratedMs
	if live {
		e.perf.visitCurrentHistoryHosts(runtimeFilter, h.recordCurrentHost)
	}
	h.fillRows(out, live)
	e.attachPerfHistoryBackground(ctx, sinceMs, untilMs, out)
	return nil
}

func newPerfHistoryBuild(clock perfHistoryClock, sinceMs, untilMs int64, runtimeFilter string, out *AuditPluginPerfResult) *perfHistoryBuild {
	h := &perfHistoryBuild{
		clock: clock, sinceMs: sinceMs, untilMs: untilMs,
		generatedMs: out.GeneratedMs, runtimeFilter: runtimeFilter,
		stats: make(map[string]*perfHistoryStats), callBaseline: make(map[string]uint64),
		keepRecentRaw: out.Window == "15m" || out.Window == "1h",
	}
	h.resolution = (untilMs-sinceMs)/pluginPerfMaxSamples + 1
	h.bucketCount = min(pluginPerfMaxSamples, int((untilMs-sinceMs)/h.resolution)+1)
	padding := clock.wallSkew + pluginPerfSampleInterval.Milliseconds()
	h.querySince = max(int64(0), sinceMs-padding)
	h.queryUntil = untilMs
	if padding > math.MaxInt64-untilMs {
		h.queryUntil = math.MaxInt64
	} else {
		h.queryUntil += padding
	}
	return h
}

func absPerfMillis(a, b int64) int64 {
	if a < b {
		return b - a
	}
	return a - b
}

func (t *pluginPerfTracker) historyClock(generatedMs int64) perfHistoryClock {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := perfClockStamp()
	t.observeClockLocked(now)
	clock := perfHistoryClock{
		runID: t.runID, now: now, useBoot: t.useBoot,
		goNowNs: max(int64(0), now.at.Sub(t.runStartAt).Nanoseconds()),
	}
	switch {
	case clock.useBoot && t.bootWallSet:
		offset := generatedMs - now.bootElapsed.Milliseconds()
		clock.wallSkew = max(absPerfMillis(t.bootWallMinMs, offset), absPerfMillis(t.bootWallMaxMs, offset))
	case t.goWallSet:
		offset := generatedMs - clock.goNowNs/int64(time.Millisecond)
		clock.wallSkew = max(absPerfMillis(t.goWallMinMs, offset), absPerfMillis(t.goWallMaxMs, offset))
	}
	return clock
}

func perfCallKey(runID, id string) string { return runID + "\x00" + id }

func (h *perfHistoryBuild) loadBaselines(ctx context.Context, samples perfHistoryBaselines) error {
	baseline, ok, err := samples.QueryPerfSampleBefore(ctx, h.sinceMs)
	if err != nil {
		return err
	}
	if ok && baseline.RunID != h.clock.runID {
		for _, entry := range baseline.Entries {
			h.callBaseline[perfCallKey(baseline.RunID, entry.ID)] = entry.Calls
		}
	}
	elapsedNs := h.clock.goNowNs
	if h.clock.useBoot {
		elapsedNs = h.clock.now.bootElapsed.Nanoseconds()
	}
	ageMs := h.generatedMs - h.sinceMs
	if ageMs < 0 || ageMs >= elapsedNs/int64(time.Millisecond) {
		return nil
	}
	cutoffNs := elapsedNs - (ageMs+1)*int64(time.Millisecond)
	baseline, ok, err = samples.QueryPerfRunSampleBeforeElapsed(ctx, h.clock.runID, cutoffNs, h.clock.useBoot)
	if err != nil {
		return err
	}
	if ok {
		for _, entry := range baseline.Entries {
			h.callBaseline[perfCallKey(h.clock.runID, entry.ID)] = entry.Calls
		}
	}
	return nil
}

func (h *perfHistoryBuild) projectSample(sample audit.PerfSample) audit.PerfSample {
	if sample.RunID != h.clock.runID {
		return sample
	}
	if h.clock.useBoot && sample.ElapsedNs > 0 && h.clock.now.bootElapsed >= time.Duration(sample.ElapsedNs) {
		sample.AtMs = h.generatedMs - (h.clock.now.bootElapsed - time.Duration(sample.ElapsedNs)).Milliseconds()
	} else if sample.GoElapsedNs <= h.clock.goNowNs {
		sample.AtMs = h.generatedMs - (h.clock.goNowNs-sample.GoElapsedNs)/int64(time.Millisecond)
	}
	return sample
}

func (h *perfHistoryBuild) acceptSample(sample audit.PerfSample) error {
	sample = h.projectSample(sample)
	if sample.RunID == h.clock.runID && sample.AtMs < h.sinceMs {
		for _, entry := range sample.Entries {
			h.callBaseline[perfCallKey(h.clock.runID, entry.ID)] = entry.Calls
		}
	}
	if sample.AtMs < h.sinceMs || sample.AtMs > h.untilMs {
		return nil
	}
	frame := perfHistoryFrame{atMs: sample.AtMs, runID: sample.RunID, seq: sample.Seq, kind: sample.Kind, entries: sample.Entries}
	if h.hasPrevious && h.needsGap(frame) {
		h.addFrame(perfHistoryFrame{atMs: min(frame.atMs, h.previous.atMs+1), gap: true})
	}
	h.hasPrevious, h.previous = true, frame
	h.previous.entries = nil
	h.addFrame(frame)
	h.recordSample(sample)
	return nil
}

func (h *perfHistoryBuild) needsGap(frame perfHistoryFrame) bool {
	return frame.runID != h.previous.runID || frame.seq > h.previous.seq+1 ||
		frame.atMs >= h.previous.atMs+2*pluginPerfSampleInterval.Milliseconds()
}

func (h *perfHistoryBuild) addFrame(frame perfHistoryFrame) {
	if h.buckets != nil {
		h.addBucket(frame)
		return
	}
	frame.entries = slices.Clone(frame.entries)
	h.raw = append(h.raw, frame)
	if len(h.raw) <= pluginPerfMaxSamples {
		return
	}
	if h.keepRecentRaw {
		h.raw = h.raw[len(h.raw)-pluginPerfMaxSamples:]
		return
	}
	h.buckets = make([]perfHistoryBucket, h.bucketCount)
	for _, old := range h.raw {
		h.addBucket(old)
	}
	h.raw = nil
}

func (h *perfHistoryBuild) addBucket(frame perfHistoryFrame) {
	index := min(h.bucketCount-1, max(0, int((frame.atMs-h.sinceMs)/h.resolution)))
	b := &h.buckets[index]
	if frame.gap {
		b.gap = true
		return
	}
	b.count++
	if b.cpu == nil {
		b.cpu = make(map[string]float64)
		b.mem = make(map[string]uint64)
	}
	for _, entry := range frame.entries {
		if h.runtimeFilter != "all" && entry.Runtime != h.runtimeFilter {
			continue
		}
		if entry.Running && (entry.Runtime == "core" || entry.Runtime == "proc") && !entry.MemorySupported {
			b.memoryIncomplete = true
		}
		if entry.Running && entry.CPUValid {
			b.cpu[entry.ID] += entry.CPUPercent
		}
		if entry.Running && entry.MemorySupported {
			b.mem[entry.ID] += entry.MemoryBytes
		}
	}
}

func (h *perfHistoryBuild) recordSample(sample audit.PerfSample) {
	var totalCPU float64
	var totalMem uint64
	for _, entry := range sample.Entries {
		if h.runtimeFilter != "all" && entry.Runtime != h.runtimeFilter {
			continue
		}
		st := h.stats[entry.ID]
		if st == nil {
			st = &perfHistoryStats{id: entry.ID, runtime: entry.Runtime}
			h.stats[entry.ID] = st
		}
		st.record(entry, sample, h.callBaseline)
		if entry.Running && entry.CPUValid {
			totalCPU += entry.CPUPercent
		}
		if entry.Running && entry.MemorySupported {
			totalMem += entry.MemoryBytes
		}
	}
	h.peakCPU = max(h.peakCPU, totalCPU)
	h.peakMem = max(h.peakMem, totalMem)
}

func (st *perfHistoryStats) record(entry audit.PerfEntry, sample audit.PerfSample, baseline map[string]uint64) {
	st.last, st.lastRun = entry, sample.RunID
	st.memObserved = st.memObserved || entry.MemorySupported
	if entry.Sampled {
		key := perfCallKey(sample.RunID, entry.ID)
		if previous, seen := baseline[key]; seen {
			if entry.Calls >= previous {
				st.calls += entry.Calls - previous
			} else {
				st.calls += entry.Calls
			}
		} else if sample.Kind == "start" || sample.Seq == 1 {
			st.calls += entry.Calls
		}
		baseline[key] = entry.Calls
	}
	if entry.Sampled && entry.Running && entry.CPUValid {
		st.cpuSum += entry.CPUPercent
		st.cpuCount++
		st.cpuPeak = max(st.cpuPeak, entry.CPUPercent)
	}
	if entry.Sampled && entry.Running && entry.MemorySupported {
		st.memSum += entry.MemoryBytes
		st.memCount++
		st.memPeak = max(st.memPeak, entry.MemoryBytes)
	}
}

func (h *perfHistoryBuild) fillChart(out *AuditPluginPerfResult) {
	if h.buckets == nil {
		out.TimestampsMs = make([]int64, len(h.raw))
		out.ChartGaps = make([]bool, len(h.raw))
		out.MemoryChartGaps = make([]bool, len(h.raw))
		for i, frame := range h.raw {
			out.TimestampsMs[i] = frame.atMs
			out.ChartGaps[i] = frame.gap
			out.MemoryChartGaps[i] = frame.gap
			for _, entry := range frame.entries {
				if (h.runtimeFilter == "all" || entry.Runtime == h.runtimeFilter) && entry.Running &&
					(entry.Runtime == "core" || entry.Runtime == "proc") && !entry.MemorySupported {
					out.MemoryChartGaps[i] = true
					break
				}
			}
			if i > 0 {
				out.TimestampsMs[i] = max(out.TimestampsMs[i], out.TimestampsMs[i-1])
			}
		}
	} else {
		out.ChartResolutionMs = h.resolution
		out.TimestampsMs = make([]int64, len(h.buckets))
		out.ChartGaps = make([]bool, len(h.buckets))
		out.MemoryChartGaps = make([]bool, len(h.buckets))
		for i, bucket := range h.buckets {
			out.TimestampsMs[i] = h.sinceMs + int64(i)*h.resolution
			out.ChartGaps[i] = bucket.count == 0 || bucket.gap
			out.MemoryChartGaps[i] = out.ChartGaps[i] || bucket.memoryIncomplete
		}
	}
	out.TotalCPUSeries = make([]float64, len(out.TimestampsMs))
	out.TotalMemorySeries = make([]uint64, len(out.TimestampsMs))
	out.PeakCPUPercent = round2(h.peakCPU)
	out.PeakMemoryBytes = h.peakMem
}

func (t *pluginPerfTracker) visitCurrentHistoryHosts(runtimeFilter string, visit func(audit.PerfEntry)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, rec := range t.records {
		if runtimeFilter != "all" && rec.runtime != runtimeFilter || !t.isCurrentHostLocked(id, rec) {
			continue
		}
		pt := rec.points[len(rec.points)-1]
		visit(audit.PerfEntry{
			ID: id, Runtime: rec.runtime, PID: pt.pid, Running: pt.running,
			CPUValid: pt.cpuValid, CPUPercent: pt.cpuPercent,
			MemorySupported: pt.memorySupported, MemoryBytes: pt.memoryBytes, Calls: pt.calls,
		})
	}
}

func (h *perfHistoryBuild) recordCurrentHost(entry audit.PerfEntry) {
	st := h.stats[entry.ID]
	if st == nil {
		st = &perfHistoryStats{id: entry.ID, runtime: entry.Runtime, carriedHost: true}
		h.stats[entry.ID] = st
	}
	st.last = entry
	st.lastRun = h.clock.runID
}

func (h *perfHistoryBuild) fillRows(out *AuditPluginPerfResult, live bool) {
	ids := make([]string, 0, len(h.stats))
	for id := range h.stats {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		st := h.stats[id]
		row := h.makeRow(st, live, len(out.TimestampsMs))
		h.fillRowSeries(&row, st, out.ChartGaps, out.MemoryChartGaps)
		out.TotalCPUPercent += row.CurrentCPUPercent
		out.TotalMemoryBytes += row.CurrentMemoryBytes
		for i := range row.CPUSeries {
			out.TotalCPUSeries[i] = round2(out.TotalCPUSeries[i] + row.CPUSeries[i])
			if row.MemorySeries != nil {
				out.TotalMemorySeries[i] += row.MemorySeries[i]
			}
		}
		out.Plugins = append(out.Plugins, row)
	}
	out.TotalCPUPercent = round2(out.TotalCPUPercent)
	fillPerfShares(out)
}

func (h *perfHistoryBuild) makeRow(st *perfHistoryStats, live bool, length int) AuditPluginPerfSeries {
	calls := st.calls
	if live && st.lastRun == h.clock.runID {
		calls = st.last.Calls
	}
	row := AuditPluginPerfSeries{
		ID: st.id, Name: st.id, Runtime: st.runtime, Calls: calls,
		PeakCPUPercent: round2(st.cpuPeak), PeakMemoryBytes: st.memPeak,
		MemorySupported: st.memObserved || st.last.MemorySupported,
		CPUSeries:       make([]float64, length),
	}
	if st.cpuCount > 0 {
		row.AvgCPUPercent = round2(st.cpuSum / float64(st.cpuCount))
	}
	if row.MemorySupported {
		row.MemorySeries = make([]uint64, length)
	}
	if st.memCount > 0 {
		row.AvgMemoryBytes = st.memSum / uint64(st.memCount)
	}
	if live && st.lastRun == h.clock.runID && st.last.Running {
		row.Running, row.PID = true, st.last.PID
		if st.last.CPUValid {
			row.CurrentCPUPercent = st.last.CPUPercent
		}
		if st.last.MemorySupported {
			row.CurrentMemoryBytes = st.last.MemoryBytes
		}
	}
	return row
}

func (h *perfHistoryBuild) fillRowSeries(row *AuditPluginPerfSeries, st *perfHistoryStats, gaps, memoryGaps []bool) {
	if st.carriedHost {
		for i := range row.CPUSeries {
			if gaps[i] {
				continue
			}
			if st.last.CPUValid {
				row.CPUSeries[i] = st.last.CPUPercent
			}
			if row.MemorySeries != nil && !memoryGaps[i] {
				row.MemorySeries[i] = st.last.MemoryBytes
			}
		}
	}
	if h.buckets == nil {
		h.fillRawSeries(row, st.id)
		return
	}
	h.fillBucketSeries(row, st.id)
}

func (h *perfHistoryBuild) fillRawSeries(row *AuditPluginPerfSeries, id string) {
	for i, frame := range h.raw {
		if frame.gap {
			continue
		}
		for _, entry := range frame.entries {
			if entry.ID != id || !entry.Running {
				continue
			}
			if entry.CPUValid {
				row.CPUSeries[i] = entry.CPUPercent
			}
			if entry.MemorySupported && row.MemorySeries != nil {
				row.MemorySeries[i] = entry.MemoryBytes
			}
			break
		}
	}
}

func (h *perfHistoryBuild) fillBucketSeries(row *AuditPluginPerfSeries, id string) {
	for i, bucket := range h.buckets {
		if bucket.count == 0 {
			continue
		}
		row.CPUSeries[i] = round2(bucket.cpu[id] / float64(bucket.count))
		if row.MemorySeries != nil {
			row.MemorySeries[i] = uint64(math.Round(float64(bucket.mem[id]) / float64(bucket.count)))
		}
	}
}

func fillPerfShares(out *AuditPluginPerfResult) {
	for i := range out.Plugins {
		if out.TotalCPUPercent > 0 {
			out.Plugins[i].CPUSharePercent = int(math.Round(100 * out.Plugins[i].CurrentCPUPercent / out.TotalCPUPercent))
		}
		if out.TotalMemoryBytes > 0 {
			out.Plugins[i].MemorySharePercent = int(math.Round(100 * float64(out.Plugins[i].CurrentMemoryBytes) / float64(out.TotalMemoryBytes)))
		}
	}
}

func (e *Engine) attachPerfHistoryBackground(ctx context.Context, sinceMs, untilMs int64, out *AuditPluginPerfResult) {
	if bg, err := e.backgroundPerfHistory(ctx, sinceMs, untilMs, 1); err == nil && len(bg.Sessions) > 0 {
		out.BackgroundWindow = &bg.Sessions[0]
	}
	if out.Window != "custom" {
		if current := e.perf.backgroundWindowForHistory(out.GeneratedMs); current != nil {
			out.BackgroundWindow = current
		}
	}
}
