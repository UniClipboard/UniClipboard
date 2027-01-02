package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
)

func TestReadMobileRateRequiresExplicitZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	for _, name := range []string{"janky_pct", "hitch_ms_per_second"} {
		prefix := `{"schema_version":1,"mobile_build":{},"scenarios":[{"metrics":{"` + name + `":{`
		for _, fields := range []string{`"min":0,"median":0,"max":0`, `"min":0,"median":0`, `"min":0,"max":0`, `"median":0,"max":0`, `"min":0,"median":null,"max":0`} {
			if err := os.WriteFile(path, []byte(prefix+fields+`}}}]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ReadJSON(path)
			if (err == nil) != (fields == `"min":0,"median":0,"max":0`) {
				t.Fatalf("%s %s: %v", name, fields, err)
			}
		}
	}
}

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
	for _, id := range []string{mobilebench.Empty, mobilebench.History, mobilebench.AndroidEmpty, mobilebench.AndroidHistory, "mobile.ios.search-typing", "mobile.android.history-scroll"} {
		for _, rep := range []*Report{base, candidate} {
			scenario := &rep.Scenarios[0]
			scenario.ID, scenario.Dataset = id, mobilebench.Dataset(id)
			scenario.Track = mobilebench.Track(id)
			rep.MobileBuild.Bundle = "app.uniclipboard.UniClipboard.dev"
			if mobilebench.Android(id) {
				rep.MobileBuild.Bundle = "app.uniclipboard.android.dev"
			}
			expected := mobilebench.Expected(scenario.Dataset)
			rep.Fixture = FixtureInfo{Preset: scenario.Dataset, ManifestSHA256: expected.SHA256, TextCount: expected.Texts, ImageCount: expected.Images}
			scenario.Metrics = map[string]Distribution{}
			for index, name := range mobilebench.MetricNames(id) {
				unit := mobilebench.Unit(name)
				value := float64(index + 1)
				if unit == "%" || unit == "ms/s" {
					value = 0
				}
				scenario.Metrics[name] = Distribution{Count: 3, Rounds: 3, Unit: unit, Min: value, Median: value, Max: value}
			}
		}
		result, err := Compare(base, candidate, CompareOptions{})
		if err != nil || result.Verdict != "unassessed" || len(result.Unassessed) != len(mobilebench.MetricNames(id)) {
			t.Fatalf("%+v %v", result, err)
		}
		candidate.Fixture.ManifestSHA256 = "different"
		if compatible(base, candidate) {
			t.Fatal("accepted changed fixture")
		}
		candidate.Fixture = base.Fixture
		key := mobilebench.MetricNames(id)[0]
		value := candidate.Scenarios[0].Metrics[key]
		value.Unit = "wrong"
		candidate.Scenarios[0].Metrics[key] = value
		if compatible(base, candidate) {
			t.Fatal("accepted wrong unit")
		}
		value.Unit = mobilebench.Unit(key)
		value.Min = 0
		candidate.Scenarios[0].Metrics[key] = value
		if compatible(base, candidate) {
			t.Fatal("accepted missing frames or zero memory/time")
		}
		delete(candidate.Scenarios[0].Metrics, key)
		if compatible(base, candidate) {
			t.Fatal("accepted missing observation")
		}
	}
}
