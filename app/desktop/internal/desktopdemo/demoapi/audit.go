package demoapi

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (s *Server) registerAudit() {
	s.mux.HandleFunc("GET /v1/audit/traces", s.listTraces)
	s.mux.HandleFunc("GET /v1/audit/traces/{id}", s.getTrace)
	s.mux.HandleFunc("GET /v1/audit/availability", readOnly(func() engine.AuditAvailability { return s.availability }))
	s.mux.HandleFunc("GET /v1/audit/perf", s.auditPerf)
	s.mux.HandleFunc("GET /v1/audit/perf/background", s.backgroundPerf)
	s.mux.HandleFunc("PUT /v1/audit/retention", s.auditRetention)
	s.mux.HandleFunc("POST /v1/audit/clear", s.clearAudit)
	s.mux.HandleFunc("POST /v1/audit/export", s.exportAudit)
}

func (s *Server) filteredTraces(r *http.Request) []engine.AuditTraceDetail {
	p := r.URL.Query()
	from, before := queryInt(r, "since_ms"), queryInt(r, "until_ms")
	search := strings.ToLower(p.Get("q"))
	matches := func(key, value string) bool { return p.Get(key) == "" || p.Get(key) == value }
	out := []engine.AuditTraceDetail{}
	for _, detail := range s.traces {
		t := detail.Trace
		if !inTimeRange(t.CreatedMs, from, before) || !matches("kind", t.Kind) ||
			!matches("impact", t.Impact) || !matches("reason", t.PrimaryReason) ||
			!matches("trace_id", t.TraceID) || !matches("history_id", t.HistoryID) ||
			!matches("origin", t.Origin) || !matches("content_type", t.ContentType) {
			continue
		}
		if target := p.Get("target"); target != "" && !slices.Contains(t.TargetIDs, target) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(t.TraceID+" "+t.SourceAppName+" "+t.PrimaryReason), search) {
			continue
		}
		out = append(out, detail)
	}
	return out
}

func (s *Server) listTraces(w http.ResponseWriter, r *http.Request) {
	traces, cursor := page(s.filteredTraces(r), r.URL.Query().Get("cursor"), int(queryInt(r, "limit")))
	out := engine.AuditListResult{Traces: make([]engine.AuditTraceSummary, 0, len(traces)), NextCursor: cursor, Availability: s.availability}
	for _, trace := range traces {
		out.Traces = append(out.Traces, trace.Trace)
	}
	reply(w, out)
}

func (s *Server) getTrace(w http.ResponseWriter, r *http.Request) {
	for _, trace := range s.traces {
		if trace.Trace.TraceID == r.PathValue("id") {
			reply(w, trace)
			return
		}
	}
	fail(w, http.StatusNotFound, "demo audit trace not found")
}

func (s *Server) auditRetention(w http.ResponseWriter, r *http.Request) {
	var input struct{ Days int }
	if !decode(w, r, &input) {
		return
	}
	s.availability.RetentionDays = input.Days
	s.changed("audit", "")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) clearAudit(w http.ResponseWriter, _ *http.Request) {
	now := time.Now().UnixMilli()
	s.nextID++
	trace := engine.AuditTraceDetail{Trace: engine.AuditTraceSummary{
		TraceID: fmt.Sprintf("demo-audit-clear-%d", s.nextID), Kind: "system", Origin: "local",
		CreatedMs: now, UpdatedMs: now, Impact: "system", PrimaryReason: "audit_cleared",
	}}
	s.traces = []engine.AuditTraceDetail{trace}
	s.availability.DiskBytes = 0
	s.changed("audit", "")
	reply(w, trace)
}

func (s *Server) exportAudit(w http.ResponseWriter, r *http.Request) {
	var input struct{ Format string }
	if !decode(w, r, &input) {
		return
	}
	traces := s.filteredTraces(r)
	w.Header().Set("Trailer", api.AuditExportStatusTrailer)
	switch input.Format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv")
		csvWriter := csv.NewWriter(w)
		_ = csvWriter.Write([]string{"trace_id", "kind", "origin", "impact"})
		for _, t := range traces {
			_ = csvWriter.Write([]string{t.Trace.TraceID, t.Trace.Kind, t.Trace.Origin, t.Trace.Impact})
		}
		csvWriter.Flush()
	case "jsonl":
		w.Header().Set("Content-Type", "application/x-ndjson")
		for _, t := range traces {
			_ = json.NewEncoder(w).Encode(t)
		}
	default:
		fail(w, http.StatusBadRequest, "invalid demo audit format")
		return
	}
	w.Header().Set(api.AuditExportStatusTrailer, "complete")
}

const points = 72
const mib = 1 << 20

type perfProcess struct {
	id, name, runtime string
	cpu               float64
	memory            uint64
	onDemand          bool
}

var perfProcesses = []perfProcess{
	{"system.unicd", "unicd", "core", 2.8, 48 * mib, false},
	{"system.gui", "GUI", "core", 3.2, 74 * mib, false},
	{"system.helper", "Helper", "core", .7, 22 * mib, false},
	{"demo.lan-sync", "Demo LAN Sync", "proc", 1.6, 32 * mib, false},
	{"builtin.preview", "Smart Preview", "builtin", .8, 0, false},
	{"system.quick_panel", "Quick Panel", "core", 2.5, 34 * mib, true},
	{"system.cue", "Cue", "core", 1.3, 19 * mib, true},
	{"system.stack", "Floating Stack", "core", 1.6, 25 * mib, true},
}

func (s *Server) auditPerf(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	window := cmp.Or(params.Get("window"), "1h")
	duration := map[string]time.Duration{
		"15m": 15 * time.Minute, "1h": time.Hour, "24h": 24 * time.Hour,
		"7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour,
	}[window]
	now := time.Now().UnixMilli()
	until := cmp.Or(queryInt(r, "until_ms"), now)
	from := cmp.Or(queryInt(r, "since_ms"), until-cmp.Or(duration, time.Hour).Milliseconds())
	if from >= until {
		fail(w, http.StatusBadRequest, "invalid demo performance range")
		return
	}
	step := max(1, (until-from)/(points-1))
	out := engine.AuditPluginPerfResult{
		Window: window, GeneratedMs: now, SampleIntervalMs: step, ChartResolutionMs: step,
		TimestampsMs: make([]int64, points), TotalCPUSeries: make([]float64, points),
		TotalMemorySeries: make([]uint64, points), Availability: &s.availability,
	}
	for i := range out.TimestampsMs {
		out.TimestampsMs[i] = min(until, from+int64(i)*step)
	}
	for i, p := range perfProcesses {
		runtime := params.Get("runtime")
		if runtime != "" && runtime != "all" && runtime != p.runtime {
			continue
		}
		series := p.series(i)
		for j, value := range series.CPUSeries {
			out.TotalCPUSeries[j] += value
			out.TotalMemorySeries[j] += series.MemorySeries[j]
		}
		out.Plugins = append(out.Plugins, series)
	}
	out.TotalCPUPercent = out.TotalCPUSeries[points-1]
	out.TotalMemoryBytes = out.TotalMemorySeries[points-1]
	out.PeakCPUPercent = slices.Max(out.TotalCPUSeries)
	out.PeakMemoryBytes = slices.Max(out.TotalMemorySeries)
	for i := range out.Plugins {
		p := &out.Plugins[i]
		if out.TotalCPUPercent > 0 {
			p.CPUSharePercent = int(100 * p.CurrentCPUPercent / out.TotalCPUPercent)
		}
		if out.TotalMemoryBytes > 0 {
			p.MemorySharePercent = int(100 * p.CurrentMemoryBytes / out.TotalMemoryBytes)
		}
	}
	reply(w, out)
}

func (p perfProcess) series(index int) engine.AuditPluginPerfSeries {
	out := engine.AuditPluginPerfSeries{
		ID: p.id, Name: p.name, Runtime: p.runtime, Running: !p.onDemand, MemorySupported: p.memory > 0,
		CPUSeries: make([]float64, points), MemorySeries: make([]uint64, points), Calls: uint64(48 + index*11),
	}
	for i := range points {
		if p.onDemand && (i+index*3)%16 >= 4 {
			continue
		}
		wave := .55 + .25*math.Sin(float64(i)/4+float64(index)) + .25*math.Cos(float64(i)/2)
		out.CPUSeries[i] = p.cpu * wave
		out.MemorySeries[i] = uint64(float64(p.memory) * (.8 + .2*wave))
		out.AvgCPUPercent += out.CPUSeries[i] / points
		out.AvgMemoryBytes += out.MemorySeries[i] / points
	}
	out.PeakCPUPercent = slices.Max(out.CPUSeries)
	out.PeakMemoryBytes = slices.Max(out.MemorySeries)
	if out.Running {
		out.CurrentCPUPercent = out.CPUSeries[points-1]
		out.CurrentMemoryBytes = out.MemorySeries[points-1]
	}
	return out
}

func (s *Server) backgroundPerf(w http.ResponseWriter, r *http.Request) {
	out := engineapi.AuditBackgroundPerfResult{Sessions: []engineapi.AuditBackgroundPerfWindow{}}
	from, until := queryInt(r, "since_ms"), queryInt(r, "until_ms")
	for _, age := range []time.Duration{time.Minute, 25 * time.Minute, 3 * time.Hour, 9 * time.Hour, 3 * 24 * time.Hour} {
		window := backgroundWindow(s.started.Add(-age))
		if window.EndedAtMs < from || (until > 0 && window.StartedAtMs > until) {
			continue
		}
		out.Sessions = append(out.Sessions, window)
	}
	limit := int(queryInt(r, "limit"))
	if limit > 0 && limit < len(out.Sessions) {
		out.Sessions = out.Sessions[:limit]
	}
	if len(out.Sessions) > 0 {
		out.Summary = &out.Sessions[0]
	}
	reply(w, out)
}

func backgroundWindow(end time.Time) engineapi.AuditBackgroundPerfWindow {
	duration := 8 * time.Minute
	window := engineapi.AuditBackgroundPerfWindow{
		Status: "completed", StartedAtMs: end.Add(-duration).UnixMilli(), EndedAtMs: end.UnixMilli(),
		DurationMs: duration.Milliseconds(), SampleCount: 96, MemorySupported: true,
	}
	for _, p := range perfProcesses {
		if p.id == "system.gui" || p.memory == 0 {
			continue
		}
		proc := engineapi.AuditBackgroundPerfProcess{
			ID: p.id, Name: p.name, Runtime: p.runtime, SampleCount: window.SampleCount,
			AvgCPUPercent: p.cpu * .55, PeakCPUPercent: p.cpu, MemorySupported: true,
			AvgMemoryBytes: p.memory * 9 / 10, PeakMemoryBytes: p.memory,
		}
		if p.onDemand {
			proc.SampleCount, proc.Activations = 12, 3
			window.OnDemand = append(window.OnDemand, proc)
			continue
		}
		window.Processes = append(window.Processes, proc)
		window.TotalAvgCPUPercent += proc.AvgCPUPercent
		window.TotalPeakCPUPercent += proc.PeakCPUPercent
		window.TotalAvgMemoryBytes += proc.AvgMemoryBytes
		window.TotalPeakMemoryBytes += proc.PeakMemoryBytes
	}
	return window
}
