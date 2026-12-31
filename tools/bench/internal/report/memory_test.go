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
		{"service.memory-gate", "settle_30_50_receiver_peak_bytes", 24_000_000},
		{"service.sync-memory", "cycle3_send_receiver_peak_bytes", 80_000_000},
		{"service.sync-soak", "cycle52_settle_30_35_sender_peak_bytes", 24_000_000},
		{"service.sync-memory", "receiver_growth_bytes", 8_000_000},
		{"service.capture-memory", "capture_peak_bytes", 192 << 20},
		{"service.capture-memory", "capture_allocated_bytes", 96 << 20},
		{"service.text-memory", "settled_peak_bytes", 24_000_000},
		{"service.search-memory", "settled_peak_bytes", 24_000_000},
		{"service.alloc-memory", "index_blob_bytes", 3 << 20},
		{"service.alloc-memory", "png_exact_bytes", 8 << 20},
		{"service.alloc-memory", "png_unknown_allocations", 64},
		{"service.alloc-memory", "relay_1k_bytes", 64 << 10},
		{"service.alloc-memory", "relay_1m_bytes", 1536 << 10},
		{"service.alloc-memory", "relay_4m_allocations", 256},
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

func TestQuickPanelGate(t *testing.T) {
	metrics := map[string]Distribution{}
	r := Report{Preset: "standard", Environment: EnvironmentInfo{OS: "windows", HostArch: "amd64"}, Scenarios: []ScenarioResult{{ID: QuickPanelMemory, Rounds: 1, Metrics: metrics}}}
	for _, key := range memoryWindows(QuickPanelMemory) {
		unit, v := "bytes", 1.0
		switch key {
		case "hidden_live_bitmaps":
			unit, v = "bitmaps", 0
		case "hotkey_to_visible_p95_ms":
			unit, v = "ms", 84.9
		case "hidden_growth_bytes":
			v = (6 << 20) - 1
		}
		metrics[key] = Distribution{Unit: unit, Count: 1, Rounds: 1, Min: v, Median: v, Max: v}
	}
	if f, err := GateFindings(&r); err != nil || len(f) != 0 {
		t.Fatalf("valid gate: %v %v", f, err)
	}
	for key, limit := range map[string]float64{"first_hidden_bytes": 40 << 20, "warm_hidden_bytes": 40 << 20, "open_bytes": 60 << 20, "hidden_growth_bytes": 6 << 20, "hotkey_to_visible_p95_ms": 85, "hidden_live_bitmaps": 1} {
		original := metrics[key]
		d := original
		d.Min, d.Median, d.Max = limit, limit, limit
		metrics[key] = d
		if f, err := GateFindings(&r); err != nil || len(f) != 1 || f[0].Metric != key {
			t.Fatalf("accepted %s at limit: %v %v", key, f, err)
		}
		if rule, fail := assess(MetricDiff{Scenario: QuickPanelMemory, Name: key}, d, d, Thresholds{}, ScenarioBudget{}); rule == "" || !fail {
			t.Fatalf("compare bypassed %s", key)
		}
		delete(metrics, key)
		if _, err := GateFindings(&r); err == nil {
			t.Fatalf("accepted missing %s", key)
		}
		metrics[key] = original
	}
	r.Environment.OS = "darwin"
	if _, err := GateFindings(&r); err == nil {
		t.Fatal("accepted non-Windows results")
	}
}

func TestRequiredMemoryMetrics(t *testing.T) {
	for _, id := range []string{"service.text-memory", "service.search-memory", "service.alloc-memory"} {
		metrics := map[string]Distribution{}
		for _, key := range memoryWindows(id) {
			unit := "bytes"
			if strings.HasSuffix(key, "_allocations") {
				unit = "allocations"
			}
			metrics[key] = Distribution{Unit: unit, Count: 1, Rounds: 1, Min: 1, Median: 1, Max: 1}
		}
		r := Report{Preset: "standard", Scenarios: []ScenarioResult{{ID: id, Rounds: 1, Metrics: metrics}}}
		for _, os := range []string{"linux", "darwin", "windows"} {
			r.Environment.OS = os
			if f, err := MemoryFindings(&r); err != nil || len(f) != 0 {
				t.Fatalf("%s/%s: %v %v", os, id, f, err)
			}
		}
		for _, key := range memoryWindows(id) {
			d := metrics[key]
			delete(metrics, key)
			if _, err := MemoryFindings(&r); err == nil {
				t.Fatalf("%s accepted missing %s", id, key)
			}
			metrics[key] = d
		}
	}
}
