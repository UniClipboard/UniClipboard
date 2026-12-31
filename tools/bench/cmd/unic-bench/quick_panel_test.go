package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func TestQuickPanelGateExit(t *testing.T) {
	work, err := selectWork(report.QuickPanelMemory)
	if err != nil || len(work) != 1 {
		t.Fatalf("work=%v err=%v", work, err)
	}
	configure(&work[0], "standard", 3)
	if work[0].Repetitions != 1 || work[0].Warmups != 0 {
		t.Fatalf("expected fixed workload: %+v", work)
	}
	for _, tc := range []struct {
		name      string
		live, p95 float64
		fail      bool
	}{
		{"released", 0, 70, false}, {"one retained image", 1, 70, true}, {"late presentation", 0, 85, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dst := filepath.Join(dir, "candidate", report.QuickPanelMemory, "1")
			if err := os.MkdirAll(dst, 0o700); err != nil {
				t.Fatal(err)
			}
			metrics := []sample.Metric{
				{Name: "first_hidden_bytes", Unit: "bytes", Value: 36 << 20},
				{Name: "warm_hidden_bytes", Unit: "bytes", Value: 37 << 20},
				{Name: "open_bytes", Unit: "bytes", Value: 52 << 20},
				{Name: "hidden_growth_bytes", Unit: "bytes", Value: 0},
				{Name: "hidden_live_bitmaps", Unit: "bitmaps", Value: tc.live},
				{Name: "hotkey_to_visible_p95_ms", Unit: "ms", Value: tc.p95},
			}
			if err := writeData(filepath.Join(dst, "samples.json"), metrics); err != nil {
				t.Fatal(err)
			}
			r := receipt{OS: "windows", Arch: "amd64", Profile: "standard", Work: work, Artifacts: map[string]string{"manifest": filepath.Join(dir, "manifest.json")}}
			err := r.finish(dir, nil)
			var e *exitError
			if !r.Complete || (tc.fail && (!errors.As(err, &e) || e.code != exitRegression || len(r.Findings) != 1 || r.Verdict != "regression")) || (!tc.fail && (err != nil || r.Verdict != "within_limits")) {
				t.Fatalf("complete=%t verdict=%q findings=%v err=%v", r.Complete, r.Verdict, r.Findings, err)
			}
		})
	}
}
