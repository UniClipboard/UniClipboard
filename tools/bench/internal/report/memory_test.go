package report

import (
	"strings"
	"testing"
)

func TestMemoryCeilings(t *testing.T) {
	for _, c := range []struct {
		id, key string
		limit   float64
	}{
		{"service.memory-gate", "send_sender_peak_bytes", 80_000_000},
		{"service.memory-gate", "settle_0_30_receiver_peak_bytes", 80_000_000},
		{"service.memory-gate", "settle_30_50_receiver_peak_bytes", 32_000_000},
		{"service.sync-memory", "cycle3_send_receiver_peak_bytes", 80_000_000},
		{"service.sync-soak", "cycle52_settle_30_35_sender_peak_bytes", 32_000_000},
		{"service.sync-memory", "receiver_growth_bytes", 8_000_000},
		{"service.capture-memory", "capture_peak_bytes", 192 << 20},
		{"service.capture-memory", "capture_allocated_bytes", 96 << 20},
		{"service.alloc-memory", "qr_allocations", 2048},
		{"service.alloc-memory", "receive_bytes", 9 << 20},
		{"service.alloc-memory", "submission_bytes", 20 << 20},
	} {
		for _, v := range []float64{c.limit - 1, c.limit, c.limit + 1} {
			if rule, fail := memoryRule(c.id, c.key, v); rule == "" || fail != (v >= c.limit) {
				t.Errorf("%s %v: %s failed=%v", c.key, v, rule, fail)
			}
		}
	}
	if len(memoryWindows("service.memory-gate")) != 13 {
		t.Fatal("missing paired peaks")
	}
}

func TestMemoryWindowsRequired(t *testing.T) {
	for _, os := range []string{"darwin", "linux", "windows"} {
		const id = "service.sync-memory"
		metrics := map[string]Distribution{}
		for _, key := range memoryWindows(id) {
			v := 1.0
			if strings.HasSuffix(key, "growth_bytes") {
				v = 0
			}
			metrics[key] = Distribution{Unit: "bytes", Rounds: 1, Count: 1, Min: v, Median: v, Max: v}
		}
		r := Report{Environment: EnvironmentInfo{OS: os}, Preset: "standard", Scenarios: []ScenarioResult{{ID: id, Rounds: 1, Metrics: metrics}}}
		if f, err := MemoryFindings(&r); err != nil || len(f) != 0 {
			t.Fatalf("%s %v %v", os, f, err)
		}
		const key = "cycle2_settle_0_30_receiver_peak_bytes"
		metrics[key] = Distribution{Unit: "bytes", Rounds: 1, Count: 1}
		if _, err := MemoryFindings(&r); err == nil {
			t.Fatal("accepted zero sample")
		}
		delete(metrics, key)
		if _, err := MemoryFindings(&r); err == nil {
			t.Fatal("accepted missing window")
		}
	}
}
func TestAutoMemoryRequiresSeparateWindowsReaders(t *testing.T) {
	const id = "service.auto-memory"
	m := map[string]Distribution{}
	for _, key := range memoryWindows(id) {
		m[key] = Distribution{Unit: "bytes", Rounds: 1, Count: 1, Min: 1, Median: 1, Max: 1}
	}
	r := Report{Environment: EnvironmentInfo{OS: "windows"}, Preset: "standard", Scenarios: []ScenarioResult{{ID: id, Rounds: 1, Metrics: m}}}
	if _, err := MemoryFindings(&r); err == nil {
		t.Fatal("accepted missing reader samples")
	}
	m["sender_reader_peak_bytes"] = Distribution{Unit: "bytes", Rounds: 1, Count: 1, Min: 1, Median: 1, Max: 1}
	m["receiver_reader_peak_bytes"] = Distribution{Unit: "bytes", Rounds: 1, Count: 1, Min: 80_000_000, Median: 80_000_000, Max: 80_000_000}
	findings, err := MemoryFindings(&r)
	if err != nil || len(findings) != 1 || findings[0].Metric != "receiver_reader_peak_bytes" {
		t.Fatalf("%v: %v", findings, err)
	}
}
