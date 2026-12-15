package servicebench

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func (r run) lifecycle(ctx context.Context, bin string) ([]sample.Metric, error) {
	repeats := 30
	if r.profile == "soak" {
		repeats = 90
	}
	overlay, err := r.overlay("e2e/cli/lifecycle_bench_test.go",
		[2]string{`baseDir, candDir := os.Getenv("UNIC_BENCH_BASE"), os.Getenv("UNIC_BENCH_CAND")`, `candDir := os.Getenv("UNIC_BENCH_CAND")`},
		[2]string{`baseDir == "" || `, ""},
		[2]string{`base := warm(baseDir, "warm-base")`, ""},
		[2]string{`if cand-base > warmOverheadMax {
		t.Errorf("warm status overhead %s exceeds %s (baseline %s, candidate %s)", cand-base, warmOverheadMax, base, cand)
	}`, ""},
		[2]string{`"baseline":      map[string]any{"commit": "clean HEAD checkout", "warm_status_median_ms": base.Milliseconds(), "cold_status": "not available: the command failed without a running service"},`, ""},
		[2]string{"repeatCold        = 30", "repeatCold = " + strconv.Itoa(repeats)},
		[2]string{", same toolchain on both sides", ""})
	if err != nil {
		return nil, err
	}
	env := []string{"UNIC_E2E=1", "UNIC_E2E_BIN=" + bin, "UNIC_BENCH_CAND=" + bin, "UNIC_E2E_ARTIFACTS=" + r.out}
	if err := r.command(ctx, env, "go", "test", "-mod=readonly", overlay, "-run", "^TestServiceLifecycleResources$", "-count=1", "./e2e/cli"); err != nil {
		return nil, err
	}
	var receipt struct{ Candidate map[string]int64 }
	if err := read(filepath.Join(r.out, "resource-bench.json"), &receipt); err != nil {
		return nil, err
	}
	if receipt.Candidate["repeat_cold_invocations"] != int64(repeats) {
		return nil, errors.New("incomplete lifecycle workload")
	}
	var metrics []sample.Metric
	for _, key := range []string{"warm_status_median_ms", "cold_status_median_ms", "concurrent_16_wall_ms"} {
		v, ok := receipt.Candidate[key]
		if !ok || v < 0 {
			return nil, errors.New("missing lifecycle timing")
		}
		metrics = append(metrics, sample.Metric{Name: key, Unit: "ms", Value: float64(v)})
	}
	return metrics, nil
}

func (r run) audit(ctx context.Context, bin string) ([]sample.Metric, error) {
	const pkg = "tools/bench/cmd/unic-audit-service-bench"
	overlay, err := r.overlay(pkg+"/main.go",
		[2]string{`baselineDir == "" || currentDir == "" || offPath == ""`, `currentDir == ""`},
		[2]string{`{"pre-audit", filepath.Join(baselineDir, "unic"), filepath.Join(baselineDir, "unicd")},
		{"current-off", filepath.Join(currentDir, "unic"), offPath},`, ""},
		[2]string{`if log, readErr := os.ReadFile(filepath.Join(p.HomeDir, "bench-unicd.log")); readErr == nil {
			err = errors.Join(err, os.WriteFile(stem+".log", log, 0o600))
		}`, ""})
	if err != nil {
		return nil, err
	}
	program := filepath.Join(bin, "audit")
	if err := r.command(ctx, nil, "go", "build", "-mod=readonly", overlay, "-o", program, "./"+pkg); err != nil {
		return nil, err
	}
	n, q := 400, 50
	switch r.profile {
	case "quick":
		n, q = 40, 5
	case "soak":
		n, q = 1200, 150
	}
	dir := filepath.Join(r.out, "audit")
	if err := r.command(ctx, nil, program, "--current-bin", bin, "--output", dir, "--rounds", "1", "--submissions", strconv.Itoa(n), "--queries", strconv.Itoa(q)); err != nil {
		return nil, err
	}
	var receipt struct {
		Runs []struct {
			Arm, Error  string
			History     int `json:"history_count"`
			Traces      int `json:"audit_traces"`
			Submissions []struct {
				Latency float64 `json:"latency_ms"`
			}
			List   []float64 `json:"audit_list_ms"`
			Detail []float64 `json:"audit_detail_ms"`
		}
	}
	if err := read(filepath.Join(dir, "service-report.json"), &receipt); err != nil {
		return nil, err
	}
	if len(receipt.Runs) != 1 {
		return nil, errors.New("expected one audit run")
	}
	a := receipt.Runs[0]
	if a.Arm != "current-on" || a.Error != "" || a.History != n || a.Traces != n || len(a.Submissions) != n || len(a.List) != q || len(a.Detail) != q {
		return nil, errors.New("incomplete audit verification")
	}
	var metrics []sample.Metric
	for _, s := range a.Submissions {
		metrics = append(metrics, sample.Metric{Name: "submit_ms", Unit: "ms", Value: s.Latency})
	}
	for i, v := range a.List {
		metrics = append(metrics, sample.Metric{Name: "audit_list_ms", Unit: "ms", Value: v}, sample.Metric{Name: "audit_detail_ms", Unit: "ms", Value: a.Detail[i]})
	}
	return metrics, nil
}
