package engine

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

type backgroundHistoryState struct {
	byID    map[string]*backgroundPerfSession
	bounds  map[string][2]int64
	all     *backgroundPerfSession
	firstAt int64
	lastAt  int64
}

func newBackgroundHistoryState(sinceMs int64) *backgroundHistoryState {
	return &backgroundHistoryState{
		byID:   make(map[string]*backgroundPerfSession),
		bounds: make(map[string][2]int64),
		all:    newBackgroundPerfSession(perfTimestamp{at: time.UnixMilli(sinceMs)}),
	}
}

// backgroundPerfHistory reads retained GUI-free intervals and combines their
// process samples without limiting the summary to the returned session list.
func (e *Engine) backgroundPerfHistory(ctx context.Context, sinceMs, untilMs int64, limit int) (AuditBackgroundPerfResult, error) {
	if e.audit == nil {
		return e.backgroundPerfInMemory(), nil
	}
	if err := e.audit.Flush(ctx); err != nil {
		return AuditBackgroundPerfResult{}, newErr(CodeUnavailable, "background performance history is unavailable")
	}
	if limit <= 0 {
		limit = 100
	}
	metas, err := e.audit.QueryPerfSessions(ctx, sinceMs, untilMs, 0)
	if err != nil {
		return AuditBackgroundPerfResult{}, newErr(CodeUnavailable, "background performance history is unavailable")
	}
	state := newBackgroundHistoryState(sinceMs)
	if err := e.scanPerfHistory(ctx, sinceMs, untilMs, state.addSample); err != nil {
		return AuditBackgroundPerfResult{}, newErr(CodeUnavailable, "background performance history is unavailable")
	}
	return state.result(metas, sinceMs, untilMs, limit), nil
}

func (e *Engine) backgroundPerfInMemory() AuditBackgroundPerfResult {
	result := AuditBackgroundPerfResult{Sessions: []AuditBackgroundPerfWindow{}}
	if e.perf == nil {
		return result
	}
	result.Summary = e.perf.currentBackgroundWindow()
	if result.Summary != nil {
		result.Sessions = append(result.Sessions, *result.Summary)
	}
	return result
}

func (t *pluginPerfTracker) currentBackgroundWindow() *AuditBackgroundPerfWindow {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := perfClockStamp()
	return t.backgroundWindowLocked(now, now.at.UnixMilli())
}

func (t *pluginPerfTracker) backgroundWindowForHistory(generatedMs int64) *AuditBackgroundPerfWindow {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.backgroundWindowLocked(perfClockStamp(), generatedMs)
}

func (t *pluginPerfTracker) backgroundWindowLocked(now perfTimestamp, generatedMs int64) *AuditBackgroundPerfWindow {
	if t.activeBg != nil {
		return t.activeBg.snapshot("active", now, now, generatedMs, t.useBoot)
	}
	return t.lastCompletedBg.snapshot("completed", t.completedBgEnd, now, generatedMs, t.useBoot)
}

func (s *backgroundHistoryState) addSample(sample audit.PerfSample) error {
	if !sample.GUIAbsent || sample.BackgroundSessionID == "" {
		return nil
	}
	if s.firstAt == 0 || sample.AtMs < s.firstAt {
		s.firstAt = sample.AtMs
	}
	s.lastAt = max(s.lastAt, sample.AtMs)
	session := s.byID[sample.BackgroundSessionID]
	if session == nil {
		session = newBackgroundPerfSession(perfTimestamp{at: time.UnixMilli(sample.AtMs)})
		s.byID[sample.BackgroundSessionID] = session
		s.bounds[sample.BackgroundSessionID] = [2]int64{sample.AtMs, sample.AtMs}
	}
	span := s.bounds[sample.BackgroundSessionID]
	span[0] = min(span[0], sample.AtMs)
	span[1] = max(span[1], sample.AtMs)
	s.bounds[sample.BackgroundSessionID] = span
	recordBackgroundHistorySample(session, sample)
	recordBackgroundHistorySample(s.all, sample)
	return nil
}

func recordBackgroundHistorySample(target *backgroundPerfSession, sample audit.PerfSample) {
	var cpuTotal float64
	var memTotal uint64
	var cpuValid, memValid, memIncomplete bool
	for _, entry := range sample.Entries {
		resident := entry.ID == "system.unicd" || entry.ID == "system.helper" || entry.ID == "system.quick_panel"
		onDemand := isOnDemandHostID(entry.ID)
		if !entry.Running || (!resident && !onDemand) || (onDemand && !entry.Sampled) || (resident && sample.Kind != "tick") {
			continue
		}
		rec := pluginPerfRecord{id: entry.ID, name: entry.ID, runtime: entry.Runtime}
		pt := pluginPerfPoint{
			pid: entry.PID, running: true, cpuValid: entry.CPUValid,
			cpuPercent: entry.CPUPercent, memorySupported: entry.MemorySupported,
			memoryBytes: entry.MemoryBytes,
		}
		target.record(rec, pt, onDemand)
		if resident {
			if entry.CPUValid {
				cpuTotal += entry.CPUPercent
				cpuValid = true
			}
			if entry.MemorySupported {
				memTotal += entry.MemoryBytes
				memValid = true
			} else {
				memIncomplete = true
			}
		}
	}
	if sample.Kind == "tick" {
		recordBackgroundHistoryTotals(target, cpuTotal, memTotal, cpuValid, memValid && !memIncomplete)
	}
}

func recordBackgroundHistoryTotals(target *backgroundPerfSession, cpuTotal float64, memTotal uint64, cpuValid, memValid bool) {
	if !cpuValid && !memValid {
		return
	}
	target.sampleCount++
	if cpuValid {
		target.cpuCount++
		target.cpuSum += cpuTotal
		target.cpuPeak = max(target.cpuPeak, cpuTotal)
	}
	if memValid {
		target.memCount++
		target.memSum += memTotal
		target.memPeak = max(target.memPeak, memTotal)
	}
}

func backgroundHistoryWindow(session *backgroundPerfSession, meta audit.PerfSession, sinceMs, untilMs int64) *AuditBackgroundPerfWindow {
	if session == nil || session.sampleCount == 0 {
		return nil
	}
	start := max(sinceMs, meta.StartedAtMs)
	end := min(untilMs, meta.EndedAtMs)
	if meta.Status == "active" && end < start {
		end = untilMs
	}
	if end < start {
		end = start
	}
	session.startedAt = perfTimestamp{at: time.UnixMilli(start)}
	out := session.snapshot(meta.Status, perfTimestamp{at: time.UnixMilli(end)}, perfTimestamp{at: time.UnixMilli(end)}, end, false)
	out.StartedAtMs = start
	out.EndedAtMs = end
	if start == meta.StartedAtMs && end == meta.EndedAtMs && meta.DurationMs > 0 {
		out.DurationMs = meta.DurationMs
	} else {
		out.DurationMs = max(0, end-start)
	}
	return out
}

func (s *backgroundHistoryState) result(metas []audit.PerfSession, sinceMs, untilMs int64, limit int) AuditBackgroundPerfResult {
	result := AuditBackgroundPerfResult{Sessions: []AuditBackgroundPerfWindow{}}
	var summaryDuration int64
	seen := make(map[string]bool, len(metas))
	for _, meta := range metas {
		seen[meta.SessionID] = true
		window := backgroundHistoryWindow(s.byID[meta.SessionID], meta, sinceMs, untilMs)
		if window == nil {
			continue
		}
		summaryDuration += window.DurationMs
		if len(result.Sessions) < limit {
			result.Sessions = append(result.Sessions, *window)
		}
	}
	for id, span := range s.bounds {
		if !seen[id] && s.byID[id].sampleCount > 0 {
			summaryDuration += max(0, span[1]-span[0])
		}
	}
	if s.all.sampleCount > 0 {
		result.Summary = s.summary(sinceMs, untilMs, summaryDuration)
	}
	return result
}

func (s *backgroundHistoryState) summary(sinceMs, untilMs, durationMs int64) *AuditBackgroundPerfWindow {
	start := max(sinceMs, s.firstAt)
	end := min(untilMs, s.lastAt)
	s.all.startedAt = perfTimestamp{at: time.UnixMilli(start)}
	out := s.all.snapshot("summary", perfTimestamp{at: time.UnixMilli(end)}, perfTimestamp{at: time.UnixMilli(end)}, end, false)
	out.StartedAtMs = start
	out.EndedAtMs = end
	out.DurationMs = durationMs
	return out
}
