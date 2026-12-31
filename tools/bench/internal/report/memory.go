package report

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Fixed native checks use strict byte ceilings for their specified windows.
const (
	QuickPanelMemory = "desktop.quick-panel-memory"
	ServiceLimit     = 24_000_000
	HelperLimit      = 15_000_000
	DesktopLimit     = 100_000_000
)

// SyncCycles fixes the evidence required for both short and sustained runs.
func SyncCycles(id string) int {
	switch id {
	case "service.sync-memory", "service.auto-memory":
		return 3
	case "service.sync-soak", "service.auto-soak":
		return 52
	default:
		return 0
	}
}

func MemoryLimit(id string) uint64 {
	switch id {
	case "service.capture-memory":
		return 192 << 20
	case "service.alloc-memory":
		return 20 << 20
	case "service.text-memory", "service.search-memory", "service.auto-memory", "service.auto-soak", "service.sync-memory", "service.sync-soak", "service.memory-gate", "service.audit-memory", "service.reconnect":
		return ServiceLimit
	case QuickPanelMemory:
		return 40 << 20
	case "desktop.helper-memory":
		return HelperLimit
	case "desktop.idle-memory":
		return DesktopLimit
	default:
		return 0
	}
}

// AllocationCase identifies one required -benchmem result.
type AllocationCase struct {
	Benchmark, Key string
	Bytes, Objects uint64
}

// AllocationCases binds every required Go benchmark to both per-operation
// limits. The runner and offline reports must require the same subcases.
func AllocationCases() []AllocationCase {
	return []AllocationCase{
		{"ReceivePNG", "receive", 9 << 20, 32},
		{"SubmissionJSON", "submission", 20 << 20, 512},
		{"QRImage", "qr", 4 << 20, 2048},
		{"IndexBlob", "index_blob", 3 << 20, 32},
		{"ReadPNGPart/unknown", "png_unknown", 16 << 20, 64},
		{"ReadPNGPart/exact", "png_exact", 8 << 20, 16},
		{"DownloadGrantedChunk/1024", "relay_1k", 64 << 10, 256},
		{"DownloadGrantedChunk/1048592", "relay_1m", 1536 << 10, 256},
		{"DownloadGrantedChunk/4194320", "relay_4m", 5 << 20, 256},
	}
}

func memoryWindows(id string) []string {
	audit := []string{"startup_peak_bytes", "after_audit_peak_bytes"}
	hub := []string{"offline_peak_bytes", "after_search_peak_bytes", "online_peak_bytes"}
	switch id {
	case "service.text-memory", "service.search-memory":
		return []string{"settled_peak_bytes"}
	case "service.audit-memory":
		return audit
	case "service.reconnect":
		return hub
	case "service.capture-memory":
		return []string{"capture_peak_bytes", "capture_allocated_bytes"}
	case "service.alloc-memory":
		var keys []string
		for _, c := range AllocationCases() {
			keys = append(keys, c.Key+"_bytes", c.Key+"_allocations")
		}
		return keys
	case "service.auto-memory", "service.auto-soak", "service.sync-memory", "service.sync-soak":
		var keys []string
		for cycle := 1; cycle <= SyncCycles(id); cycle++ {
			for _, phase := range []string{"send", "settle_0_30", "settle_30_35"} {
				for _, role := range []string{"sender", "receiver"} {
					keys = append(keys, fmt.Sprintf("cycle%d_%s_%s_peak_bytes", cycle, phase, role))
				}
			}
		}
		return append(keys, "sender_growth_bytes", "receiver_growth_bytes")
	case "service.memory-gate":
		return slices.Concat(audit, []string{"connected_idle_sender_peak_bytes", "connected_idle_receiver_peak_bytes", "send_sender_peak_bytes", "send_receiver_peak_bytes", "settle_0_30_sender_peak_bytes", "settle_0_30_receiver_peak_bytes", "settle_30_50_sender_peak_bytes", "settle_30_50_receiver_peak_bytes"}, hub)
	case QuickPanelMemory:
		return []string{"first_hidden_bytes", "warm_hidden_bytes", "open_bytes", "hidden_growth_bytes", "hidden_live_bitmaps", "hotkey_to_visible_p95_ms"}
	case "desktop.helper-memory", "desktop.idle-memory":
		return []string{"idle_peak_bytes"}
	default:
		return nil
	}
}

// memoryRule is shared by standalone runs and baseline comparisons.
func memoryRule(id, name string, value float64) (string, bool) {
	if (id == "service.auto-memory" || id == "service.auto-soak") && (name == "sender_reader_peak_bytes" || name == "receiver_reader_peak_bytes") {
		return "reader footprint < 80000000 bytes", value >= 80_000_000
	}
	limit := MemoryLimit(id)
	if limit == 0 || !slices.Contains(memoryWindows(id), name) {
		return "", false
	}
	if id == QuickPanelMemory {
		switch name {
		case "hidden_live_bitmaps":
			return "hidden live bitmaps == 0", value != 0
		case "hotkey_to_visible_p95_ms":
			return "hotkey to visible P95 < 85 ms", value >= 85
		case "open_bytes":
			limit = 60 << 20
		case "hidden_growth_bytes":
			limit = 6 << 20
		}
		return fmt.Sprintf("value < %d bytes", limit), value >= float64(limit)
	}
	if id == "service.alloc-memory" {
		for _, c := range AllocationCases() {
			switch name {
			case c.Key + "_allocations":
				return fmt.Sprintf("allocations < %d", c.Objects), value >= float64(c.Objects)
			case c.Key + "_bytes":
				return fmt.Sprintf("value < %d bytes", c.Bytes), value >= float64(c.Bytes)
			}
		}
	}
	if name == "capture_allocated_bytes" {
		limit = 96 << 20
	}
	if strings.HasSuffix(name, "_growth_bytes") {
		limit = 8_000_000
	}
	if strings.Contains(name, "send_") || strings.Contains(name, "settle_0_30_") {
		limit = 80_000_000
	}
	return fmt.Sprintf("value < %d bytes", limit), value >= float64(limit)
}

// MemoryFindings validates complete windows even when both reports omit the same observation.
func MemoryFindings(r *Report) ([]CompareFinding, error) {
	var findings []CompareFinding
	for _, s := range r.Scenarios {
		limit := MemoryLimit(s.ID)
		if limit == 0 {
			continue
		}
		supported := r.Environment.OS == "darwin" && r.Environment.HostArch == "arm64"
		if s.ID == "service.capture-memory" || s.ID == "service.alloc-memory" || s.ID == "service.text-memory" || s.ID == "service.search-memory" || SyncCycles(s.ID) > 0 {
			supported = slices.Contains([]string{"windows", "linux", "darwin"}, r.Environment.OS)
		}
		if s.ID == QuickPanelMemory {
			supported = r.Environment.OS == "windows" && r.Environment.HostArch == "amd64"
		}
		if !supported || r.Preset != "standard" || s.Rounds != 1 {
			return nil, errors.New("incompatible native memory profile")
		}
		if s.ID == "service.memory-gate" || s.ID == "service.reconnect" {
			for name, unit := range map[string]string{"search_p95_us": "us", "recovery_ms": "ms"} {
				d := s.Metrics[name]
				if d.Count != 1 || d.Rounds != 1 || d.Unit != unit || d.HigherBetter || d.Min < 0 || d.Min != d.Median || d.Max != d.Median {
					return nil, fmt.Errorf("missing or invalid timing %s", name)
				}
			}
		}
		keys := memoryWindows(s.ID)
		if r.Environment.OS == "windows" && (s.ID == "service.auto-memory" || s.ID == "service.auto-soak") {
			keys = append(keys, "sender_reader_peak_bytes", "receiver_reader_peak_bytes")
		}
		for _, key := range keys {
			unit := "bytes"
			switch key {
			case "hotkey_to_visible_p95_ms":
				unit = "ms"
			case "hidden_live_bitmaps":
				unit = "bitmaps"
			}
			if strings.HasSuffix(key, "_allocations") {
				unit = "allocations"
			}
			d := s.Metrics[key]
			if d.Count != 1 || d.Rounds != 1 || d.Unit != unit || d.HigherBetter || d.Min < 0 || (d.Min == 0 && key != "hidden_live_bitmaps" && !strings.HasSuffix(key, "_growth_bytes")) || d.Min != d.Median || d.Median != d.Max {
				return nil, fmt.Errorf("missing or invalid window %s", key)
			}
			if rule, failed := memoryRule(s.ID, key, d.Max); failed {
				findings = append(findings, CompareFinding{Severity: SeverityAlert, Scenario: s.ID, Metric: key, Candidate: fmt.Sprint(d.Max), Threshold: rule, Message: rule})
			}
		}
	}
	return findings, nil
}

// MemorySummary also works for offline rendering without a run manifest.
func (r *Report) MemorySummary() string {
	var checks []string
	findings, err := MemoryFindings(r)
	if err != nil {
		return "Incomplete native memory evidence"
	}
	for _, s := range r.Scenarios {
		if s.ID == QuickPanelMemory || s.ID == "service.capture-memory" || s.ID == "service.alloc-memory" {
			for _, k := range memoryWindows(s.ID) {
				rule, _ := memoryRule(s.ID, k, 0)
				checks = append(checks, k+" "+rule)
			}
		} else if SyncCycles(s.ID) > 0 || s.ID == "service.memory-gate" {
			checks = append(checks, s.ID+" requires idle < 24 MB and active or early recovery < 80 MB per daemon")
			if SyncCycles(s.ID) > 0 {
				checks = append(checks, "Settled growth must stay below 8 MB")
			}
		} else if limit := MemoryLimit(s.ID); limit != 0 {
			checks = append(checks, fmt.Sprintf("%s requires each peak below %d bytes", s.ID, limit))
		}
	}
	if len(checks) == 0 {
		return ""
	}
	for _, f := range findings {
		checks = append(checks, fmt.Sprintf("%s failed at %s", f.Metric, f.Candidate))
	}
	if len(findings) == 0 {
		checks = append(checks, "All memory limits met")
	}
	return strings.Join(checks, ". ") + "."
}
