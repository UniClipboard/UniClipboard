package observability

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/audit"
)

type perfProcessStats struct {
	name                          string
	samples, lastPID, activations int
	usage                         perfUsage
}

type perfBackground struct {
	count                   int
	usage                   perfUsage
	absentCPU, absentMemory int
	resident, demand        map[string]*perfProcessStats
	first, last             int64
}

func (b *perfBackground) observe(at int64) {
	if b.first == 0 || at < b.first {
		b.first = at
	}
	b.last = max(b.last, at)
}

func (b *perfBackground) add(e audit.PerfEntry, name string, demand bool) {
	group := &b.resident
	if demand {
		group = &b.demand
	}
	if *group == nil {
		*group = make(map[string]*perfProcessStats)
	}
	r := (*group)[e.ID]
	if r == nil {
		r = &perfProcessStats{name: name}
		(*group)[e.ID] = r
	}
	r.samples++
	if demand && r.lastPID != e.PID {
		r.activations++
		r.lastPID = e.PID
	}
	r.usage.record(e)
}

var (
	perfDemandRoles   = map[string]bool{perfCue: true, perfStack: true}
	perfResidentRoles = map[string]bool{perfService: true, perfHelper: true, perfPanel: true}
)

func (b *perfBackground) recordEntry(e audit.PerfEntry, frameKind string, summary *perfBackground, live bool, tick *perfUsage, residents *int) {
	demand := perfDemandRoles[e.ID]
	if !e.Running || (demand || live) && !e.Sampled {
		return
	}
	if !demand {
		if frameKind != "tick" || !perfResidentRoles[e.ID] {
			return
		}
		*residents++
		tick.record(e)
	}
	if !e.CPUValid && !e.MemorySupported {
		return
	}
	name := e.ID
	if live {
		name = strings.TrimPrefix(name, "system.")
	}
	b.add(e, name, demand)
	if summary != nil {
		summary.add(e, name, demand)
	}
}

// Classify each reading once for the session and the optional range summary.
// Live ticks use the registered panel PID. History has only the recorded PID.
func (b *perfBackground) record(frame audit.PerfSample, summary *perfBackground, live, panel bool) bool {
	var tick perfUsage
	var residents int
	for _, e := range frame.Entries {
		if !live && e.ID == perfPanel && e.PID > 0 {
			panel = true
		}
		b.recordEntry(e, frame.Kind, summary, live, &tick, &residents)
	}
	// Keep a partial live reading in the sample count, but never report
	// incomplete resident memory as a valid total.
	complete := residents > 0 && tick.memory.count == residents
	if tick.cpu.count == 0 && (tick.memory.count == 0 || !live && !complete) {
		return false
	}
	total := audit.PerfEntry{CPUValid: tick.cpu.count > 0, CPUPercent: tick.cpu.sum, MemorySupported: complete, MemoryBytes: tick.memory.sum}
	b.total(total, panel)
	if summary != nil {
		summary.total(total, panel)
	}
	return true
}

func (b *perfBackground) total(e audit.PerfEntry, panel bool) {
	b.count++
	b.usage.record(e)
	if !panel && e.CPUValid {
		b.absentCPU++
	}
	if !panel && e.MemorySupported {
		b.absentMemory++
	}
}

func (b *perfBackground) rows(group map[string]*perfProcessStats) []api.AuditBackgroundPerfProcess {
	rows := make([]api.AuditBackgroundPerfProcess, 0, len(group))
	for _, id := range slices.Sorted(maps.Keys(group)) {
		r := group[id]
		var absentCPU, absentMemory int
		if id == perfPanel {
			absentCPU, absentMemory = b.absentCPU, b.absentMemory
		}
		stats := r.usage.stats(absentCPU, absentMemory)
		rows = append(rows, api.AuditBackgroundPerfProcess{ID: id, Name: r.name, Runtime: "core", SampleCount: r.samples, Activations: r.activations,
			AvgCPUPercent: stats.AvgCPU, PeakCPUPercent: stats.PeakCPU, MemorySupported: stats.MemorySupported,
			AvgMemoryBytes: stats.AvgMemory, PeakMemoryBytes: stats.PeakMemory})
	}
	return rows
}

func (b *perfBackground) window(status string, start, end, duration int64) *api.AuditBackgroundPerfWindow {
	if b.count == 0 {
		return nil
	}
	stats := b.usage.stats(0, 0)
	return &api.AuditBackgroundPerfWindow{Status: status, StartedAtMs: start, EndedAtMs: max(start, end), DurationMs: duration, SampleCount: b.count,
		TotalAvgCPUPercent: stats.AvgCPU, TotalPeakCPUPercent: stats.PeakCPU, MemorySupported: stats.MemorySupported,
		TotalAvgMemoryBytes: stats.AvgMemory, TotalPeakMemoryBytes: stats.PeakMemory,
		Processes: b.rows(b.resident), OnDemand: b.rows(b.demand)}
}

func (p *PerfTracker) liveBackground(now perfTime, generated int64, fallback bool) *api.AuditBackgroundPerfWindow {
	s, status, end := p.active, "active", now
	if s == nil || fallback && s.stats.count == 0 {
		s, status = p.completed, "completed"
		if s == nil {
			return nil
		}
		end = s.end
	}
	boot := !p.clock.fallback
	return s.stats.window(status, generated-now.since(s.start.perfTime, boot).Milliseconds(),
		generated-now.since(end, boot).Milliseconds(), end.since(s.start.perfTime, boot).Milliseconds())
}

const PerfSessionLimit = 100

// The standalone query needs all sessions for its summary. The plugin chart
// only needs the first non-empty session in the recorder's newest-first order.
type perfWindows struct {
	markers      []audit.PerfSession
	byID         map[string]*perfBackground
	all          *perfBackground
	since, until int64
}

func (w *perfWindows) accept(sample audit.PerfSample) {
	if !sample.GUIAbsent || sample.BackgroundSessionID == "" || sample.AtMs < w.since || sample.AtMs > w.until {
		return
	}
	id := sample.BackgroundSessionID
	b := w.byID[id]
	if b == nil {
		b = &perfBackground{}
		w.byID[id] = b
	}
	if w.all != nil {
		b.observe(sample.AtMs)
		w.all.observe(sample.AtMs)
	}
	b.record(sample, w.all, false, false)
}

func (w *perfWindows) clip(m audit.PerfSession) (start, end, duration int64) {
	start, end = max(w.since, m.StartedAtMs), min(w.until, m.EndedAtMs)
	if m.Status == "active" && end < start {
		end = w.until
	}
	end = max(start, end)
	duration = end - start
	if start == m.StartedAtMs && end == m.EndedAtMs && m.DurationMs > 0 {
		duration = m.DurationMs
	}
	return start, end, duration
}

func (w *perfWindows) result(limit int) api.AuditBackgroundPerfResult {
	var result api.AuditBackgroundPerfResult
	var duration int64
	for _, m := range w.markers {
		b := w.byID[m.SessionID]
		delete(w.byID, m.SessionID)
		if b == nil || b.count == 0 {
			continue
		}
		start, end, d := w.clip(m)
		duration += d
		if len(result.Sessions) < limit {
			result.Sessions = append(result.Sessions, *b.window(m.Status, start, end, d))
		}
		if w.all == nil {
			return result
		}
	}
	if w.all != nil {
		// A segment may have rotated away a marker but retained its readings.
		for _, b := range w.byID {
			if b.count > 0 {
				duration += b.last - b.first
			}
		}
		result.Summary = w.all.window("summary", w.all.first, w.all.last, duration)
	}
	return result
}

func (p *PerfTracker) Background(ctx context.Context, since, until int64, limit int) (api.AuditBackgroundPerfResult, error) {
	if p == nil || p.store == nil {
		if since > 0 {
			return api.AuditBackgroundPerfResult{}, ErrPerfDisabled
		}
		var result api.AuditBackgroundPerfResult
		if p != nil {
			p.mu.Lock()
			now := perfNow()
			result.Summary = p.liveBackground(now, now.at.UnixMilli(), false)
			p.mu.Unlock()
			if result.Summary != nil {
				result.Sessions = []api.AuditBackgroundPerfWindow{*result.Summary}
			}
		}
		return result, nil
	}
	if since == 0 {
		until = time.Now().UnixMilli()
		since = max(0, until-(90*24*time.Hour).Milliseconds())
	}
	if limit == 0 {
		limit = PerfSessionLimit
	}
	windows := perfWindows{all: &perfBackground{}, since: since, until: until}
	if err := p.readHistory(ctx, &windows, nil); err != nil {
		return api.AuditBackgroundPerfResult{}, err
	}
	return windows.result(limit), nil
}
