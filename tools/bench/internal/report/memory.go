package report

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Fixed native checks use strict decimal byte ceilings on window maxima.
const (
	ServiceLimit = 32_000_000
	HelperLimit  = 15_000_000
	DesktopLimit = 100_000_000
)

func MemoryLimit(id string) uint64 {
	switch id {
	case "service.memory-gate", "service.audit-memory", "service.reconnect":
		return ServiceLimit
	case "desktop.helper-memory":
		return HelperLimit
	case "desktop.idle-memory":
		return DesktopLimit
	default:
		return 0
	}
}

func memoryWindows(id string) []string {
	audit := []string{"startup_peak_bytes", "after_audit_peak_bytes"}
	hub := []string{"offline_peak_bytes", "after_search_peak_bytes", "online_peak_bytes"}
	switch id {
	case "service.audit-memory":
		return audit
	case "service.reconnect":
		return hub
	case "service.memory-gate":
		return slices.Concat(audit, []string{"connected_idle_sender_peak_bytes", "connected_idle_receiver_peak_bytes", "settle_30_50_sender_peak_bytes", "settle_30_50_receiver_peak_bytes"}, hub)
	case "desktop.helper-memory", "desktop.idle-memory":
		return []string{"idle_peak_bytes"}
	default:
		return nil
	}
}

// memoryRule is shared by standalone runs and baseline comparisons.
func memoryRule(id, name string, value float64) (string, bool) {
	limit := MemoryLimit(id)
	if limit == 0 || !slices.Contains(memoryWindows(id), name) {
		return "", false
	}
	return fmt.Sprintf("peak < %d bytes", limit), value >= float64(limit)
}

// MemoryFindings validates complete windows even when both reports omit the same observation.
func MemoryFindings(r *Report) ([]CompareFinding, error) {
	var findings []CompareFinding
	for _, s := range r.Scenarios {
		limit := MemoryLimit(s.ID)
		if limit == 0 {
			continue
		}
		if r.Environment.OS != "darwin" || r.Environment.HostArch != "arm64" || r.Preset != "standard" || s.Rounds != 1 {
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
		for _, key := range memoryWindows(s.ID) {
			d := s.Metrics[key]
			if d.Count != 1 || d.Rounds != 1 || d.Unit != "bytes" || d.HigherBetter || d.Min <= 0 || d.Min != d.Median || d.Median != d.Max {
				return nil, fmt.Errorf("missing or invalid window %s", key)
			}
			if rule, failed := memoryRule(s.ID, key, d.Max); failed {
				findings = append(findings, CompareFinding{Severity: SeverityAlert, Scenario: s.ID, Metric: key, Candidate: fmt.Sprintf("%.0f", d.Max), Threshold: rule, Message: rule})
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
		if limit := MemoryLimit(s.ID); limit != 0 {
			checks = append(checks, fmt.Sprintf("%s requires each peak below %d bytes", s.ID, limit))
		}
	}
	if len(checks) == 0 {
		return ""
	}
	for _, f := range findings {
		checks = append(checks, fmt.Sprintf("%s failed at %s bytes", f.Metric, f.Candidate))
	}
	if len(findings) == 0 {
		checks = append(checks, "All memory limits met")
	}
	return strings.Join(checks, ". ") + "."
}
