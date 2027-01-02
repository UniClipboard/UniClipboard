package report

import (
	"strings"
	"testing"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
)

func TestWelcomeComparison(t *testing.T) {
	create := func(side string, value float64) *Report {
		metrics := map[string]Distribution{}
		for _, name := range mobilebench.Names() {
			metrics[name] = Distribution{Count: 3, Rounds: 3, Unit: "MiB", Min: value, Median: value, Max: value}
		}
		commit := strings.Repeat("a", 40)
		return &Report{RunID: "run-1-" + side, SchemaVersion: SchemaVersion, Harness: "same", InputHash: "input", Preset: "standard",
			Environment: EnvironmentInfo{OS: "darwin", HostArch: "arm64", OSVersion: "sim", GitCommit: commit},
			MobileBuild: &mobilebench.Build{SHA256: strings.Repeat("f", 64), Commit: commit, Configuration: "Release", Bundle: "app.uniclipboard.UniClipboard.dev", Arch: "arm64", Name: "Unic"},
			Scenarios:   []ScenarioResult{{ID: WelcomeMemory, Status: "PASS", Track: "simulator-host", Dataset: "D0", Rounds: 3, Metrics: metrics}}}
	}
	base := create("base", 1)
	candidate := create("candidate", 10)
	result, err := Compare(base, candidate, CompareOptions{})
	if err != nil || result.Verdict != "unassessed" || len(result.Unassessed) != 4 {
		t.Fatalf("%+v %v", result, err)
	}
	if strings.Contains(RenderCompareMarkdown(result), "No regressions") {
		t.Fatal("unassessed metrics cannot establish a regression verdict")
	}
	for _, change := range []func(*Report){
		func(rep *Report) { rep.Environment.OSVersion = "other" },
		func(rep *Report) { rep.RunID = "run-2-candidate" },
		func(rep *Report) { rep.MobileBuild = nil },
		func(rep *Report) { rep.MobileBuild.Commit = "other" },
		func(rep *Report) { delete(rep.Scenarios[0].Metrics, "phys_footprint_20s") },
	} {
		bad := create("candidate", 1)
		change(bad)
		result, err = Compare(base, bad, CompareOptions{})
		if err != nil || !result.Incompatible || len(result.MetricDiffs) != 0 {
			t.Fatal("accepted incompatible comparison")
		}
		if strings.Contains(RenderCompareMarkdown(result), "No regressions") {
			t.Fatal("incompatible reports cannot establish a regression verdict")
		}
	}
}
