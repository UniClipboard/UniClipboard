package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

// Distribution pools observations after the warm-up. Rounds remain separate
// from Count so a single long batch cannot establish repeatability.
type Distribution struct {
	Unit         string   `json:"unit"`
	HigherBetter bool     `json:"higher_better"`
	Count        int      `json:"n"`
	Rounds       int      `json:"rounds"`
	Min          float64  `json:"min"`
	Median       float64  `json:"median"`
	Max          float64  `json:"max"`
	P50          *float64 `json:"p50,omitempty"`
	P95          *float64 `json:"p95,omitempty"`
	P99          *float64 `json:"p99,omitempty"`
}

const WelcomeMemory = mobilebench.ID

func requireMobileStatistics(raw []byte) error {
	var wire struct {
		Scenarios []struct {
			Metrics map[string]struct {
				Min    *float64 `json:"min"`
				Median *float64 `json:"median"`
				Max    *float64 `json:"max"`
			} `json:"metrics"`
		} `json:"scenarios"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	for _, scenario := range wire.Scenarios {
		for _, metric := range scenario.Metrics {
			if metric.Min == nil || metric.Median == nil || metric.Max == nil {
				return errors.New("missing mobile statistics")
			}
		}
	}
	return nil
}

func validMobile(rep *Report, sc ScenarioResult) bool {
	build := rep.MobileBuild
	if sc.ID != WelcomeMemory {
		expected := mobilebench.Expected(sc.Dataset)
		if expected.SHA256 == "" || rep.Fixture != (FixtureInfo{Preset: sc.Dataset, ManifestSHA256: expected.SHA256, TextCount: expected.Texts, ImageCount: expected.Images}) {
			return false
		}
	}
	if sc.ID == mobilebench.Empty || sc.ID == mobilebench.History {
		for _, phase := range []string{"restart", "resume"} {
			if sc.Metrics[phase+"_interactive_ms"].Median <= sc.Metrics[phase+"_visible_ms"].Median {
				return false
			}
		}
	}
	validRounds := rep.Preset == "standard" && sc.Rounds >= 3 || rep.Preset == "quick" && sc.Rounds == 1
	validRounds = validRounds || mobilebench.Sync(sc.ID) && rep.Preset == "soak" && sc.Rounds == 6
	bundle := "app.uniclipboard.UniClipboard.dev"
	if mobilebench.Android(sc.ID) {
		bundle = "app.uniclipboard.android.dev"
	}
	if build == nil || build.Commit != rep.Environment.GitCommit || len(build.Commit) != 40 || len(build.SHA256) != 64 ||
		build.Configuration != "Release" || build.Bundle != bundle || build.Arch != "arm64" ||
		rep.Environment.OS != "darwin" || rep.Environment.HostArch != "arm64" || rep.Environment.OSVersion == "" ||
		sc.Track != mobilebench.Track(sc.ID) || sc.Dataset != mobilebench.Dataset(sc.ID) || len(sc.Metrics) != len(mobilebench.MetricNames(sc.ID)) ||
		!validRounds {
		return false
	}
	for _, name := range mobilebench.MetricNames(sc.ID) {
		value := sc.Metrics[name]
		if value.Count != sc.Rounds || !mobilebench.ValidValue(name, value.Min) || !mobilebench.ValidValue(name, value.Max) ||
			value.Unit != mobilebench.Unit(name) || value.HigherBetter {
			return false
		}
	}
	return true
}

func Pool(rounds [][]sample.Metric) (map[string]Distribution, error) {
	series := map[string][]float64{}
	result := map[string]Distribution{}
	for _, round := range rounds {
		if len(round) == 0 {
			return nil, errors.New("empty benchmark round")
		}
		seen := map[string]bool{}
		for _, m := range round {
			d, ok := result[m.Name]
			if ok && (d.Unit != m.Unit || d.HigherBetter != m.HigherBetter) {
				return nil, errors.New("metric definition changed")
			}
			d.Unit, d.HigherBetter = m.Unit, m.HigherBetter
			if !seen[m.Name] {
				d.Rounds++
				seen[m.Name] = true
			}
			result[m.Name] = d
			series[m.Name] = append(series[m.Name], m.Value)
		}
	}
	for name, values := range series {
		d := result[name]
		stats := sampler.SummarizeValues(values)
		d.Count, d.Min, d.Median, d.Max = stats.Count, stats.Min, stats.Median, stats.Max
		// Engine uses nearest rank, unlike interpolated native phase summaries.
		if len(values) >= 100 && d.Rounds >= 3 {
			slices.Sort(values)
			rank := func(p int) *float64 { return &values[(len(values)*p+99)/100-1] }
			d.P50, d.P95, d.P99 = rank(50), rank(95), rank(99)
		}
		result[name] = d
	}
	return result, nil
}

type MetricDiff struct {
	Scenario   string   `json:"scenario"`
	Name       string   `json:"name"`
	Unit       string   `json:"unit"`
	Base       float64  `json:"base_median"`
	Candidate  float64  `json:"candidate_median"`
	Change     *float64 `json:"change_percent,omitempty"`
	Assessment string   `json:"assessment"`
}

func compatible(a, b *Report) bool {
	if _, err := GateFindings(a); err != nil {
		return false
	}
	if _, err := GateFindings(b); err != nil {
		return false
	}
	if a.Harness == "" || a.Harness != b.Harness || a.InputHash == "" || b.InputHash == "" || a.Preset != b.Preset || len(a.Scenarios) == 0 || len(a.Scenarios) != len(b.Scenarios) || a.Environment.HostArch != b.Environment.HostArch || a.Environment.GoVersion != b.Environment.GoVersion {
		return false
	}
	for i, x := range a.Scenarios {
		y := b.Scenarios[i]
		if mobilebench.IsMobile(x.ID) && (!validMobile(a, x) || !validMobile(b, y) || a.Environment.OSVersion != b.Environment.OSVersion ||
			!strings.HasSuffix(a.RunID, "-base") || b.RunID != strings.TrimSuffix(a.RunID, "-base")+"-candidate") {
			return false
		}
		// Device proofs are intentionally scoped to one paired invocation.
		if x.ID == "sync.devices" && strings.TrimSuffix(a.RunID, "-base") != strings.TrimSuffix(b.RunID, "-candidate") {
			return false
		}
		if x.ID != y.ID || x.Track != y.Track || x.Dataset != y.Dataset || x.Rounds != y.Rounds || x.Rounds < 1 || x.Status != "PASS" || y.Status != "PASS" || len(x.Metrics) == 0 || len(x.Metrics) != len(y.Metrics) {
			return false
		}
		for name, d := range x.Metrics {
			e, ok := y.Metrics[name]
			if !ok || d.Unit == "" || d.Min > d.Median || d.Median > d.Max || e.Min > e.Median || e.Median > e.Max || e.Unit != d.Unit || e.HigherBetter != d.HigherBetter || d.Count != e.Count || d.Count < x.Rounds || d.Rounds != x.Rounds || e.Rounds != y.Rounds {
				return false
			}
		}
	}
	return true
}

func compareObservations(a, b *Report, res *CompareResult, budget *BudgetFile) *CompareResult {
	if res.Incompatible || !compatible(a, b) {
		res.Incompatible = true
		res.IncompatibilityReason = "different environment, harness, workload, metric definitions or incomplete samples"
		res.Verdict = "incompatible"
		return res
	}
	res.Verdict = "unassessed"
	for i, sc := range b.Scenarios {
		var limits ScenarioBudget
		if budget != nil {
			limits = budget.Scenarios[sc.ID]
		}
		for _, name := range slices.Sorted(maps.Keys(sc.Metrics)) {
			x, y := a.Scenarios[i].Metrics[name], sc.Metrics[name]
			row := MetricDiff{Scenario: sc.ID, Name: name, Unit: y.Unit, Base: x.Median, Candidate: y.Median, Assessment: "unassessed"}
			if x.Median != 0 {
				delta := 100 * (y.Median/x.Median - 1)
				row.Change = &delta
			}
			rule, failed := assess(row, x, y, res.Thresholds, limits)
			switch {
			case rule == "":
				res.Unassessed = append(res.Unassessed, sc.ID+"/"+name)
			case failed:
				row.Assessment = "regression"
				base, candidate := x.Median, y.Median
				if usesLatencyTail(row, x, y, limits) {
					base, candidate = *x.P95, *y.P95
				}
				res.Findings = append(res.Findings, CompareFinding{Severity: SeverityAlert, Scenario: sc.ID, Metric: name, Baseline: fmt.Sprint(base), Candidate: fmt.Sprint(candidate), Threshold: rule, Message: rule})
				res.Verdict = "regression"
			default:
				row.Assessment = "within limits"
				if res.Verdict == "unassessed" {
					res.Verdict = "no_regression_detected"
				}
			}
			res.MetricDiffs = append(res.MetricDiffs, row)
		}
	}
	if b.Preset == "quick" {
		res.Verdict = "insufficient_evidence"
	}
	return res
}

func usesLatencyTail(row MetricDiff, x, y Distribution, b ScenarioBudget) bool {
	_, explicit := b.MetricMax[row.Name]
	return !explicit && row.Unit == "ms" && x.Count >= 100 && y.Count >= 100 && x.P95 != nil && y.P95 != nil &&
		!strings.HasPrefix(row.Scenario, "sync.") && row.Scenario != "service.lifecycle"
}

func assess(row MetricDiff, x, y Distribution, t Thresholds, b ScenarioBudget) (string, bool) {
	if mobilebench.IsMobile(row.Scenario) {
		return "", false
	}
	if row.Scenario == ClipboardLatency {
		return clipboardRule(row.Name, y.Median)
	}
	if rule, failed := memoryRule(row.Scenario, row.Name, y.Max); rule != "" {
		return rule, failed
	}
	if y.Rounds < 3 || y.HigherBetter {
		return "", false
	}
	if limit, ok := b.MetricMax[row.Name]; ok {
		return fmt.Sprintf("median <= %g %s", limit, y.Unit), y.Median > limit
	}
	limit := nativeLimit(row, b)
	if limit > 0 && y.Median > limit {
		return fmt.Sprintf("median <= %g %s", limit, y.Unit), true
	}
	if row.Scenario == "service.lifecycle" && row.Name == "warm_status_median_ms" {
		return "warm overhead <= 50 ms", y.Median-x.Median > 50
	}
	switch y.Unit {
	case "bytes/round":
		return "leak slope budget", y.Median > t.LeakSlopeBytesPerRound
	case "ms":
		if usesLatencyTail(row, x, y, b) {
			if limit := b.MaxLatencyP95Ms[row.Name]; limit > 0 && *y.P95 > limit {
				return fmt.Sprintf("P95 <= %g ms", limit), true
			}
			return fmt.Sprintf("P95 increase <= %g ms", t.LatencyDeltaMs), *y.P95-*x.P95 > t.LatencyDeltaMs
		}
		// Standard panel runs have only 3 cold and 30 or 60 warm samples.
		if row.Scenario == "desktop.quick-panel" || row.Scenario == "desktop.drop" {
			return fmt.Sprintf("median increase <= %g ms", t.LatencyDeltaMs), y.Median > x.Median+t.LatencyDeltaMs
		}
	case "pp":
		if row.Scenario == "desktop.drop" && strings.HasSuffix(row.Name, "/visible_delta_cpu") {
			return dropIncrease(x.Median, y.Median, t.CPURelPct, 1, y.Unit)
		}
	case "%":
		if x.Median > 0.05 {
			return fmt.Sprintf("CPU increase <= %g%%", t.CPURelPct), relPct(x.Median, y.Median) > t.CPURelPct
		}
	case "bytes":
		if row.Scenario == "desktop.drop" {
			switch {
			case strings.HasSuffix(row.Name, "/visible_delta_bytes"):
				return dropIncrease(x.Median, y.Median, t.MemoryRelPct, 4<<20, y.Unit)
			case strings.HasSuffix(row.Name, "/retained_bytes"):
				return dropIncrease(x.Median, y.Median, 0, 4<<20, y.Unit)
			}
		}
		if strings.Contains(row.Name, "footprint") || strings.Contains(row.Name, "private_working_set") {
			if x.Median > 0 {
				return fmt.Sprintf("memory increase <= %g%%", t.MemoryRelPct), relPct(x.Median, y.Median) > t.MemoryRelPct
			}
		}
	}
	if limit > 0 {
		return fmt.Sprintf("median <= %g %s", limit, y.Unit), false
	}
	return "", false
}

// Standby subtraction can produce negative deltas. Keep the signed samples,
// but do not let a negative baseline tighten the next run's ceiling.
func dropIncrease(base, candidate, pct, floor float64, unit string) (string, bool) {
	baseline := max(0, base)
	limit := baseline + max(floor, baseline*pct/100)
	return fmt.Sprintf("median <= %g %s", limit, unit), candidate > limit
}

func nativeLimit(row MetricDiff, b ScenarioBudget) float64 {
	switch row.Unit {
	case "%":
		return b.MaxCPUPercent
	case "bytes/round":
		return b.MaxLeakSlopeBytesPerRound
	case "bytes":
		if strings.Contains(row.Name, "footprint") || strings.Contains(row.Name, "private_working_set") {
			if strings.Contains(row.Name, "peak_") || strings.HasSuffix(row.Name, "_peak_bytes") {
				return float64(b.MaxPeakPrimaryMemoryBytes)
			}
			return float64(b.MaxPrimaryMemoryBytes)
		}
	}
	return 0
}

func observationMarkdown(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Benchmark %s\n\n%s/%s · %s · %s\n\n| Scenario | Metric | Unit | Rounds | N | Min | Median | Max | P95 | P99 |\n|---|---|---|---:|---:|---:|---:|---:|---:|---:|\n", r.RunID, r.Environment.OS, r.Environment.HostArch, r.Preset, r.Environment.GitCommit)
	for _, sc := range r.Scenarios {
		for _, name := range slices.Sorted(maps.Keys(sc.Metrics)) {
			d := sc.Metrics[name]
			tails := "— | —"
			if d.P95 != nil && d.P99 != nil {
				tails = fmt.Sprintf("%g | %g", *d.P95, *d.P99)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | %g | %g | %g | %s |\n", sc.ID, name, d.Unit, d.Rounds, d.Count, d.Min, d.Median, d.Max, tails)
		}
	}
	if msg := r.MemorySummary(); msg != "" {
		fmt.Fprintf(&b, "\n%s\n", msg)
	}
	if msg := r.ClipboardSummary(); msg != "" {
		fmt.Fprintf(&b, "\n%s\n", msg)
	}
	return b.String()
}
