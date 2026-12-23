package report

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const ClipboardLatency = "service.clipboard-latency"

// ClipboardMedianLimits gives the per-format and first-write budgets in milliseconds.
// The sender limit covers the entire interval from copy to the first Relay request.
func ClipboardMedianLimits() map[string]float64 {
	return map[string]float64{
		"text_copy_to_request_ms":  30,
		"image_copy_to_request_ms": 50,
		"file_copy_to_request_ms":  80,
		"text_commit_to_write_ms":  10,
		"image_commit_to_write_ms": 10,
		"file_commit_to_write_ms":  10,
		"first_commit_to_write_ms": 10,
	}
}

func clipboardRule(name string, median float64) (string, bool) {
	limit, ok := ClipboardMedianLimits()[name]
	if !ok {
		return "", false
	}
	return fmt.Sprintf("median <= %g ms", limit), median > limit
}

// ClipboardObservations have no absolute gate. They include Relay or readback time.
func ClipboardObservations() []string {
	return []string{"file_copy_to_readback_ms", "file_transfer_ms", "image_copy_to_readback_ms",
		"image_transfer_ms", "text_copy_to_readback_ms", "text_transfer_ms"}
}

// GateFindings checks fixed workloads even when no baseline is available.
func GateFindings(r *Report) ([]CompareFinding, error) {
	findings, err := MemoryFindings(r)
	if err != nil {
		return nil, err
	}
	for _, s := range r.Scenarios {
		if s.ID != ClipboardLatency {
			continue
		}
		names := append(slices.Sorted(maps.Keys(ClipboardMedianLimits())), ClipboardObservations()...)
		if r.Environment.OS != "darwin" || r.Preset != "standard" || s.Rounds != 1 || len(s.Metrics) != len(names) {
			return nil, errors.New("incompatible clipboard latency profile")
		}
		for _, name := range names {
			d := s.Metrics[name]
			count := 10
			if name == "first_commit_to_write_ms" {
				count = 5
			}
			if d.Count != count || d.Rounds != 1 || d.Unit != "ms" || d.HigherBetter ||
				d.Min <= 0 || d.Min > d.Median || d.Median > d.Max || d.P95 != nil || d.P99 != nil {
				return nil, fmt.Errorf("missing or invalid clipboard timing %s", name)
			}
			if rule, failed := clipboardRule(name, d.Median); failed {
				findings = append(findings, CompareFinding{Severity: SeverityAlert, Scenario: s.ID, Metric: name,
					Candidate: fmt.Sprint(d.Median), Threshold: rule, Message: rule})
			}
		}
	}
	return findings, nil
}

func (r *Report) ClipboardSummary() string {
	if !slices.ContainsFunc(r.Scenarios, func(s ScenarioResult) bool { return s.ID == ClipboardLatency }) {
		return ""
	}
	findings, err := GateFindings(r)
	if err != nil {
		return "Incomplete benchmark evidence"
	}
	var failures []string
	for _, f := range findings {
		if f.Scenario == ClipboardLatency {
			failures = append(failures, f.Metric+" failed ("+f.Threshold+")")
		}
	}
	if len(failures) == 0 {
		return "All clipboard latency limits met"
	}
	return strings.Join(failures, ". ")
}
