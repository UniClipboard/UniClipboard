package observability

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/audit"
)

var ErrPerfDisabled = errors.New("persistent performance history is disabled")

type PerfStats struct {
	AvgCPU, PeakCPU       float64
	AvgMemory, PeakMemory uint64
	MemorySupported       bool
}

type PerfSeries struct {
	Current audit.PerfEntry
	PerfStats
	CPUShare, MemoryShare int
	CPU                   []float64
	Memory                []uint64
}

type PerfReport struct {
	Window                  string
	Generated, Resolution   int64
	Timestamps              []int64
	Gaps, MemoryGaps        []bool
	TotalCPU, PeakCPU       float64
	TotalMemory, PeakMemory uint64
	CPU                     []float64
	Memory                  []uint64
	Series                  []PerfSeries
	Background              *api.AuditBackgroundPerfWindow
}

func ValidPerfRange(since, until int64) bool {
	return since == 0 && until == 0 || since > 0 && until >= since
}

var perfWindowDurations = map[string]time.Duration{
	"15m": 15 * time.Minute,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
	"90d": 90 * 24 * time.Hour,
}

var perfAllowedRuntimes = map[perfFilter]bool{
	"core": true, "proc": true, "lua": true, "builtin": true,
}

func perfWindow(w string) (string, time.Duration) {
	key := strings.TrimSpace(w)
	if span, ok := perfWindowDurations[key]; ok {
		return key, span
	}
	return "1h", time.Hour
}

type perfFilter string

func (f perfFilter) matches(runtime string) bool {
	return f == "" || string(f) == runtime
}

func (p *PerfTracker) Report(ctx context.Context, window, runtime string, since, until int64) (PerfReport, error) {
	label, span := perfWindow(window)
	filter := perfFilter(strings.TrimSpace(runtime))
	if !perfAllowedRuntimes[filter] {
		filter = ""
	}
	out := PerfReport{Window: label, Generated: time.Now().UnixMilli() + perfWallOffsetMs()}
	if p == nil {
		out.initChart(0)
		out.MemoryGaps = nil
		return out, nil
	}
	if p.store == nil {
		if since > 0 {
			return PerfReport{}, ErrPerfDisabled
		}
		p.liveReport(&out, span, filter)
		return out, nil
	}
	if since == 0 {
		since, until = max(0, out.Generated-span.Milliseconds()), out.Generated
	} else {
		out.Window = "custom"
	}
	err := p.historyReport(ctx, &out, since, until, filter)
	return out, err
}

func perfRound(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return math.Round(v*100) / 100
}

// CPU and memory have independent denominators. Missing panel ticks
// contribute zero only to the selected metric's mean.
type perfMetric[T float64 | uint64] struct {
	sum, peak T
	count     int
}

func (m *perfMetric[T]) add(v T) {
	m.sum += v
	m.peak = max(m.peak, v)
	m.count++
}

func (m perfMetric[T]) average(absent int) T {
	if m.count == 0 {
		return 0
	}
	return m.sum / T(m.count+absent)
}

type perfUsage struct {
	cpu    perfMetric[float64]
	memory perfMetric[uint64]
}

func (u *perfUsage) record(e audit.PerfEntry) {
	if e.CPUValid {
		u.cpu.add(e.CPUPercent)
	}
	if e.MemorySupported {
		u.memory.add(e.MemoryBytes)
	}
}

func (u perfUsage) stats(absentCPU, absentMemory int) PerfStats {
	return PerfStats{
		AvgCPU: perfRound(u.cpu.average(absentCPU)), PeakCPU: perfRound(u.cpu.peak),
		AvgMemory: u.memory.average(absentMemory), PeakMemory: u.memory.peak, MemorySupported: u.memory.count > 0,
	}
}

func (out *PerfReport) initChart(n int) {
	out.Timestamps = make([]int64, n)
	out.MemoryGaps = make([]bool, n)
	out.CPU = make([]float64, n)
	out.Memory = make([]uint64, n)
}

type perfSeries struct {
	row     PerfSeries
	usage   perfUsage
	run     string
	calls   uint64
	carried bool
}

func (s *perfSeries) prepare(current bool, n int) {
	r := &s.row
	e := &r.Current
	stats := s.usage.stats(0, 0)
	stats.MemorySupported = stats.MemorySupported || r.MemorySupported
	r.PerfStats = stats
	r.CPU = make([]float64, n)
	if r.MemorySupported {
		r.Memory = make([]uint64, n)
	}
	if !current {
		e.Calls = s.calls
		e.Running = false
	}
	if !e.Running {
		e.PID = 0
	}
	if !e.Running || !e.CPUValid {
		e.CPUPercent = 0
	}
	if !e.Running || !e.MemorySupported {
		e.MemoryBytes = 0
	}
}

func (out *PerfReport) add(row PerfSeries) {
	out.TotalCPU += row.Current.CPUPercent
	out.TotalMemory += row.Current.MemoryBytes
	for i, cpu := range row.CPU {
		out.CPU[i] = perfRound(out.CPU[i] + cpu)
		if row.Memory != nil {
			out.Memory[i] += row.Memory[i]
		}
	}
	out.Series = append(out.Series, row)
}

func (out *PerfReport) shares(persisted bool) {
	out.TotalCPU = perfRound(out.TotalCPU)
	share := func(value, total float64) int {
		if total <= 0 {
			return 0
		}
		// Preserve the order of operations at rounding ties.
		if persisted {
			return int(math.Round(100 * value / total))
		}
		return int(math.Round(value / total * 100))
	}
	for i := range out.Series {
		r := &out.Series[i]
		r.CPUShare = share(r.Current.CPUPercent, out.TotalCPU)
		r.MemoryShare = share(float64(r.Current.MemoryBytes), float64(out.TotalMemory))
	}
}

func (p *PerfTracker) currentHost(id string, r *perfRecord) bool {
	pt := r.latest()
	return pt.running && (id == perfService || r.runtime == "core" && p.hosts[id] == pt.pid)
}

func perfMissingMemory(runtime string, supported bool) bool {
	return !supported && (runtime == "core" || runtime == "proc")
}

// The per-record FIFO can outlive a global position. Keep its full window
// for statistics and exactly one preceding point for alignment.
func (p *PerfTracker) liveReport(out *PerfReport, span time.Duration, filter perfFilter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.now()
	boot := !p.clock.fallback
	out.Generated = now.wall()
	out.Background = p.liveBackground(now, out.Generated, true)
	axis := p.axis
	for len(axis) > 0 && now.since(axis[0].perfTime, boot) > span {
		axis = axis[1:]
	}
	out.initChart(len(axis))
	for i, stamp := range axis {
		out.Timestamps[i] = out.Generated - now.since(stamp.perfTime, boot).Milliseconds()
	}
	for _, id := range slices.Sorted(maps.Keys(p.records)) {
		r := p.records[id]
		if !filter.matches(r.runtime) || len(r.points) == 0 {
			continue
		}
		start := 0
		for start < len(r.points) && now.since(r.points[start].stamp.perfTime, boot) > span {
			start++
		}
		if start == len(r.points) && !p.currentHost(id, r) {
			continue
		}
		latest := r.latest().entry(id, r.runtime)
		latest.Name = id
		if r.runtime == "core" {
			latest.Name = strings.TrimPrefix(id, "system.")
		}
		latest.Calls, _ = p.activity(id)
		out.add(r.liveSeries(latest, start, axis, out.MemoryGaps))
	}
	for i, cpu := range out.CPU {
		out.PeakCPU = max(out.PeakCPU, cpu)
		out.PeakMemory = max(out.PeakMemory, out.Memory[i])
	}
	out.shares(false)
	slices.SortFunc(out.Series, func(x, y PerfSeries) int {
		a, b := x.Current, y.Current
		return cmp.Or(cmp.Compare(b.CPUPercent, a.CPUPercent), cmp.Compare(b.MemoryBytes, a.MemoryBytes), strings.Compare(a.ID, b.ID))
	})
}

func (r *perfRecord) liveSeries(latest audit.PerfEntry, start int, axis []*perfStamp, gaps []bool) PerfSeries {
	chart := r.points[max(0, start-1):]
	var s perfSeries
	s.row.MemorySupported = chart[0].supported || latest.MemorySupported
	s.row.Current = latest
	for _, pt := range r.points[start:] {
		if pt.running {
			s.usage.record(pt.entry(latest.ID, r.runtime))
		}
	}
	s.prepare(true, len(axis))
	for i, stamp := range axis {
		if stamp.seq < chart[0].stamp.seq {
			continue
		}
		for len(chart) > 1 && chart[1].stamp.seq <= stamp.seq {
			chart = chart[1:]
		}
		pt := chart[0]
		s.row.CPU[i] = pt.cpu
		if s.row.Memory != nil {
			s.row.Memory[i] = pt.memory
		}
		if pt.running && perfMissingMemory(r.runtime, pt.supported) {
			gaps[i] = true
		}
	}
	return s.row
}
