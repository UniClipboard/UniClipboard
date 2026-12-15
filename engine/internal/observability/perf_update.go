package observability

import (
	"strconv"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

// One update publishes its own ordered positions. The writer lock spans
// enqueue, but the live state lock never spans a recorder call.
type perfUpdate struct {
	tracker *PerfTracker
	samples []audit.PerfSample
	marker  *audit.PerfSession
}

func (p *PerfTracker) update() perfUpdate {
	p.writeMu.Lock()
	p.mu.Lock()
	return perfUpdate{tracker: p}
}

func (p *PerfTracker) stamp() *perfStamp {
	now := p.clock.now()
	if p.clock.start.IsZero() {
		p.clock.start = now.at
	}
	p.seq++
	s := &perfStamp{perfTime: now, seq: p.seq, wallMs: now.wall()}
	p.clock.goWall.observe(s.wallMs, p.clock.elapsed(now))
	if now.boot > 0 {
		p.clock.bootWall.observe(s.wallMs, now.boot)
	}
	return s
}

// Emit while the readings still represent this position. A later stop can
// then replace the latest reading without searching a process's history.
func (u *perfUpdate) emit(s *perfStamp, kind string) {
	p := u.tracker
	p.axis = perfAppend(p.axis, s)
	if p.store == nil && p.active == nil {
		return
	}
	frame := audit.PerfSample{
		Generation: p.generation, RunID: p.run, Seq: s.seq, AtMs: s.wallMs, Kind: kind,
		GoElapsedNs: p.clock.elapsed(s.perfTime).Nanoseconds(),
	}
	if !p.clock.fallback {
		frame.ElapsedNs = s.boot.Nanoseconds()
	}
	if p.store != nil {
		frame.Entries = make([]audit.PerfEntry, 0, len(p.records))
	}
	for id, r := range p.records {
		pt := r.latest()
		if pt.stamp != s && (!pt.running || p.store == nil) {
			continue
		}
		entry := pt.entry(id, r.runtime)
		entry.Sampled = pt.stamp == s
		if entry.MemorySupported {
			entry.MemoryBasis = procmetrics.PerformanceMemoryBasis()
		}
		frame.Entries = append(frame.Entries, entry)
	}
	if p.active != nil {
		frame.GUIAbsent, frame.BackgroundSessionID = true, p.active.id
		u.recordBackground(s, frame)
	}
	if p.store != nil {
		u.samples = append(u.samples, frame)
	}
}

func (u *perfUpdate) commit() {
	p := u.tracker
	defer p.writeMu.Unlock()
	store := p.store
	p.mu.Unlock()
	if store == nil {
		return
	}
	for _, sample := range u.samples {
		store.RecordPerfSample(sample)
	}
	if u.marker != nil {
		store.RecordPerfSession(*u.marker)
	}
}

type perfSession struct {
	id              string
	start           *perfStamp
	lastMarker, end perfTime
	stats           perfBackground
}

func (u *perfUpdate) beginBackground() {
	p := u.tracker
	s := p.stamp()
	u.emit(s, "boundary")
	p.active = &perfSession{id: p.run + "-" + strconv.FormatUint(s.seq, 10), start: s}
}

func (s *perfSession) marker(p *PerfTracker, status string) *audit.PerfSession {
	return &audit.PerfSession{Generation: p.generation, RunID: p.run, SessionID: s.id, Status: status,
		StartedAtMs: s.start.wallMs, StartedElapsedNs: s.start.boot.Nanoseconds()}
}

func (u *perfUpdate) recordBackground(stamp *perfStamp, frame audit.PerfSample) {
	p := u.tracker
	s := p.active
	if !s.stats.record(frame, nil, true, p.hosts[perfPanel] > 0) {
		return
	}
	if s.stats.count == 1 || stamp.since(s.lastMarker, !p.clock.fallback) >= time.Hour {
		s.lastMarker = stamp.perfTime
		u.marker = s.marker(p, "active")
		u.marker.RecordedAtMs = stamp.wallMs
	}
}

func (u *perfUpdate) finishBackground(status string) {
	p := u.tracker
	end := p.clock.now()
	s := p.active
	p.active = nil
	if s == nil || s.stats.count == 0 {
		return
	}
	s.end = end
	p.completed = s
	u.marker = s.marker(p, status)
	u.marker.EndedAtMs = max(s.start.wallMs, end.wall())
	u.marker.EndedElapsedNs = end.boot.Nanoseconds()
	u.marker.DurationMs = end.since(s.start.perfTime, !p.clock.fallback).Milliseconds()
}
