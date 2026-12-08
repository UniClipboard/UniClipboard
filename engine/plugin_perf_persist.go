package engine

import (
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

// flushPendingPerf copies tracker state while locked, then submits it to the
// existing audit writer without holding the tracker lock.
func (e *Engine) flushPendingPerf() {
	if e == nil || e.perf == nil {
		return
	}
	t := e.perf
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.mu.Lock()
	samples, sessions := t.pendingPerfWritesLocked()
	t.mu.Unlock()
	if e.audit == nil {
		return
	}
	for _, sample := range samples {
		e.audit.RecordPerfSample(sample)
	}
	for _, session := range sessions {
		e.audit.RecordPerfSession(session)
	}
}

func (t *pluginPerfTracker) pendingPerfWritesLocked() ([]audit.PerfSample, []audit.PerfSession) {
	var samples []audit.PerfSample
	for _, stamp := range t.timestamps {
		if stamp.seq <= t.lastStoredSeq {
			continue
		}
		row := audit.PerfSample{
			Generation:          stamp.generation,
			RunID:               t.runID,
			Seq:                 stamp.seq,
			AtMs:                stamp.wallMs,
			GoElapsedNs:         stamp.goElapsedNs,
			Kind:                stamp.kind,
			GUIAbsent:           stamp.guiAbsent,
			BackgroundSessionID: stamp.backgroundSessionID,
		}
		if t.useBoot && stamp.bootElapsed > 0 {
			row.ElapsedNs = stamp.bootElapsed.Nanoseconds()
		}
		for _, rec := range t.records {
			var pt *pluginPerfPoint
			for i := len(rec.points) - 1; i >= 0; i-- {
				if rec.points[i].stamp.seq <= stamp.seq {
					pt = &rec.points[i]
					break
				}
			}
			if pt == nil || (!pt.running && pt.stamp.seq != stamp.seq) {
				continue
			}
			memoryBasis := ""
			if pt.memorySupported {
				memoryBasis = procmetrics.PerformanceMemoryBasis()
			}
			row.Entries = append(row.Entries, audit.PerfEntry{
				ID: rec.id, Runtime: rec.runtime, PID: pt.pid,
				Running: pt.running, CPUValid: pt.cpuValid,
				Sampled:    pt.stamp.seq == stamp.seq,
				CPUPercent: pt.cpuPercent, MemorySupported: pt.memorySupported,
				MemoryBytes: pt.memoryBytes, MemoryBasis: memoryBasis, Calls: pt.calls,
			})
		}
		samples = append(samples, row)
		t.lastStoredSeq = stamp.seq
	}
	sessions := t.pendingSessions
	t.pendingSessions = nil
	return samples, sessions
}

func (t *pluginPerfTracker) resetAfterAuditClear(generation int64) {
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	hadBackground := t.activeBg != nil
	t.auditGen = generation
	t.timestamps = nil
	t.lastStoredSeq = t.nextSampleSeq
	t.pendingSessions = nil
	t.activeBg = nil
	t.lastCompletedBg = nil
	t.completedBgEnd = perfTimestamp{}
	t.lastSampleAt = time.Time{}
	for _, rec := range t.records {
		rec.points = nil
		rec.sampler.Reset()
	}
	if hadBackground {
		t.beginBackgroundLocked(t.appendTimestampLocked())
	}
}
