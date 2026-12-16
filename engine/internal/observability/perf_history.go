package observability

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

func normalizeSampleMemory(sample *audit.PerfSample, basis string) {
	for i := range sample.Entries {
		e := &sample.Entries[i]
		if e.MemorySupported && (basis == "" || e.MemoryBasis != basis) {
			e.MemorySupported, e.MemoryBytes = false, 0
		}
	}
}

// Stored windows use recorded wall time. The chart uses a padded scan and
// projects the current run onto its monotonic axis. Both consume one page
// stream, before the recorder reuses the entries for the next sample.
func (p *PerfTracker) readHistory(ctx context.Context, w *perfWindows, h *perfHistory) error {
	if err := p.store.Flush(ctx); err != nil {
		return err
	}
	since, until := w.since, w.until
	if h != nil {
		p.mu.Lock()
		h.projection = p.clock.project(p.run, h.out.Generated)
		p.mu.Unlock()
		if err := h.loadBaselines(ctx, p.store); err != nil {
			return err
		}
		since, until = h.projection.bounds(since, until)
	}
	markers, err := p.store.QueryPerfSessions(ctx, w.since, w.until, 0)
	if err != nil && h == nil {
		return err
	}
	// Session metadata is optional for a plugin chart.
	if err == nil && (h == nil || len(markers) > 0) {
		w.markers = markers
		w.byID = make(map[string]*perfBackground)
	}
	basis := procmetrics.PerformanceMemoryBasis()
	visit := func(sample audit.PerfSample) error {
		normalizeSampleMemory(&sample, basis)
		if w.byID != nil {
			w.accept(sample)
		}
		if h != nil {
			h.accept(sample)
		}
		return nil
	}
	cursor := ""
	for {
		next, readErr := p.store.VisitPerfSamplePage(ctx, since, until, cursor, audit.PerfPageSize(), visit)
		if readErr != nil || next == "" {
			return readErr
		}
		if next == cursor {
			return errors.New("performance cursor did not advance")
		}
		cursor = next
	}
}

type perfCounter struct{ run, id string }

type perfHistory struct {
	out          *PerfReport
	since, until int64
	filter       perfFilter
	projection   perfProjection
	series       map[string]*perfSeries
	counts       map[perfCounter]uint64
	previousRun  string
	previousSeq  uint64
	previousAt   int64
	chart        perfChart
}

func (p *PerfTracker) historyReport(ctx context.Context, out *PerfReport, since, until int64, filter perfFilter) error {
	h := perfHistory{
		out: out, since: since, until: until, filter: filter,
		series: make(map[string]*perfSeries), counts: make(map[perfCounter]uint64),
	}
	w := perfWindows{since: since, until: until}
	if err := p.readHistory(ctx, &w, &h); err != nil {
		return err
	}
	live := out.Window != "custom" || until >= out.Generated
	p.mu.Lock()
	if live {
		h.currentHosts(p)
	}
	if out.Window != "custom" {
		out.Background = p.liveBackground(perfNow(), out.Generated, false)
	}
	p.mu.Unlock()
	if out.Background == nil {
		if bg := w.result(1); len(bg.Sessions) > 0 {
			out.Background = &bg.Sessions[0]
		}
	}
	h.render(live)
	return nil
}

func (h *perfHistory) currentHosts(p *PerfTracker) {
	for id, r := range p.records {
		if !h.filter.matches(r.runtime) || !p.currentHost(id, r) {
			continue
		}
		s := h.series[id]
		if s == nil {
			s = &perfSeries{carried: true}
			h.series[id] = s
		}
		s.setCurrent(r.latest().entry(id, r.runtime), h.projection.run)
	}
}

func (h *perfHistory) baseline(sample audit.PerfSample) {
	for _, e := range sample.Entries {
		h.counts[perfCounter{sample.RunID, e.ID}] = e.Calls
	}
}

func (h *perfHistory) loadBaselines(ctx context.Context, store *audit.Recorder) error {
	before, ok, err := store.QueryPerfSampleBefore(ctx, h.since)
	if err != nil {
		return err
	}
	p := h.projection
	if ok && before.RunID != p.run {
		h.baseline(before)
	}
	elapsed := p.goElapsed
	if p.boot {
		elapsed = p.now.boot
	}
	age := p.generated - h.since
	if age < 0 || age >= elapsed.Milliseconds() {
		return nil
	}
	cutoff := elapsed - time.Duration(age+1)*time.Millisecond
	before, ok, err = store.QueryPerfRunSampleBeforeElapsed(ctx, p.run, cutoff.Nanoseconds(), p.boot)
	if err == nil && ok {
		h.baseline(before)
	}
	return err
}

func (h *perfHistory) accept(sample audit.PerfSample) {
	at := h.projection.at(sample)
	if at < h.since || at > h.until {
		if sample.RunID == h.projection.run && at < h.since {
			h.baseline(sample)
		}
		return
	}
	if h.previousSeq != 0 && (sample.RunID != h.previousRun ||
		sample.Seq > h.previousSeq+1 || at >= h.previousAt+2*PerfInterval.Milliseconds()) {
		h.column(min(at, h.previousAt+1), true)
	}
	h.previousRun, h.previousSeq, h.previousAt = sample.RunID, sample.Seq, at
	column := h.column(at, false)
	var total perfValue
	for _, e := range sample.Entries {
		if !h.filter.matches(e.Runtime) {
			continue
		}
		s := h.record(e, sample)
		if !e.Running {
			continue
		}
		if perfMissingMemory(e.Runtime, e.MemorySupported) {
			column.missing = true
		}
		var v perfValue
		if e.CPUValid {
			v.cpu = e.CPUPercent
		}
		if e.MemorySupported {
			v.memory = e.MemoryBytes
		}
		total.add(v)
		column.add(s, v)
	}
	h.out.PeakCPU = max(h.out.PeakCPU, total.cpu)
	h.out.PeakMemory = max(h.out.PeakMemory, total.memory)
}

func (s *perfSeries) setCurrent(e audit.PerfEntry, run string) {
	if s.row.Current.Runtime != "" {
		e.Runtime = s.row.Current.Runtime
	}
	s.row.MemorySupported = s.row.MemorySupported || e.MemorySupported
	e.Name = e.ID
	s.row.Current, s.run = e, run
}

func (h *perfHistory) record(e audit.PerfEntry, sample audit.PerfSample) *perfSeries {
	s := h.series[e.ID]
	if s == nil {
		s = &perfSeries{}
		h.series[e.ID] = s
	}
	s.setCurrent(e, sample.RunID)
	if !e.Sampled {
		return s
	}
	if e.Running {
		s.usage.record(e)
	}
	key := perfCounter{sample.RunID, e.ID}
	previous, seen := h.counts[key]
	switch {
	case seen && e.Calls >= previous:
		s.calls += e.Calls - previous
	case seen || sample.Kind == "start" || sample.Seq == 1:
		s.calls += e.Calls
	}
	h.counts[key] = e.Calls
	return s
}

func (h *perfHistory) render(live bool) {
	out := h.out
	n := len(h.chart.columns)
	out.initChart(n)
	out.Gaps = make([]bool, n)
	out.PeakCPU = perfRound(out.PeakCPU)
	for _, s := range h.series {
		s.prepare(live && s.run == h.projection.run, n)
	}
	h.chart.render(out)
	for _, id := range slices.Sorted(maps.Keys(h.series)) {
		s := h.series[id]
		if s.carried && out.Resolution == 0 {
			s.row.carry(out)
		}
		out.add(s.row)
	}
	out.shares(true)
}
