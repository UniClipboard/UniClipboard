package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
)

func cmdCompare(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	budgetPath := fs.String("budget", "", "optional absolute budget JSON file")
	failOnReg := fs.Bool("fail-on-regression", false, "exit non-zero when any regression or budget alert occurs")
	outPath := fs.String("out", "", "optional path to write comparison output")
	asJSON := fs.Bool("json", false, "output JSON instead of Markdown")
	memPct := fs.Float64("mem-threshold-pct", report.DefaultThresholds().MemoryRelPct, "relative memory regression threshold (%)")
	cpuPct := fs.Float64("cpu-threshold-pct", report.DefaultThresholds().CPURelPct, "relative CPU regression threshold (%)")
	latMs := fs.Float64("latency-threshold-ms", report.DefaultThresholds().LatencyDeltaMs, "latency regression delta threshold (ms)")
	leakMiB := fs.Float64("leak-threshold-mib", 1.0, "leak slope threshold (MiB/round)")

	// Support flags either before or after positional <base.json> <cand.json>.
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &exitError{code: exitUsage, err: err}
	}
	if len(pos) != 2 {
		return &exitError{code: exitUsage, err: errors.New("usage: unic-bench compare <base.json> <cand.json> [--budget <file>] [--fail-on-regression]")}
	}

	base, err := report.ReadJSON(pos[0])
	if err != nil {
		return err
	}
	cand, err := report.ReadJSON(pos[1])
	if err != nil {
		return err
	}
	if !matchingWorkloads(base, cand) {
		return &exitError{exitIncompatible, errors.New("different workloads or incomplete evidence")}
	}
	if slices.ContainsFunc(base.Scenarios, func(sc report.ScenarioResult) bool { return mobilebench.Sync(sc.ID) }) {
		basePath, baseErr := filepath.Abs(pos[0])
		candidatePath, candidateErr := filepath.Abs(pos[1])
		dir := filepath.Dir(basePath)
		if baseErr != nil || candidateErr != nil || basePath != filepath.Join(dir, "base.json") || candidatePath != filepath.Join(dir, "candidate.json") {
			return &exitError{exitIncompatible, errors.New("D5 requires original paired directory")}
		}
		if err := replayD5(dir, base, cand); err != nil {
			return &exitError{exitIncompatible, err}
		}
	}
	var budget *report.BudgetFile
	if *budgetPath != "" {
		budget, err = report.LoadBudget(*budgetPath)
		if err != nil {
			return err
		}
	}

	res, err := report.Compare(base, cand, report.CompareOptions{
		Thresholds: report.Thresholds{
			MemoryRelPct:           *memPct,
			CPURelPct:              *cpuPct,
			LatencyDeltaMs:         *latMs,
			LeakSlopeBytesPerRound: *leakMiB * 1024 * 1024,
		},
		Budget: budget,
	})
	if err != nil {
		return err
	}

	if res.Incompatible {
		return &exitError{exitIncompatible, errors.New(res.IncompatibilityReason)}
	}
	var formatted string
	if *asJSON {
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		formatted = string(raw) + "\n"
	} else {
		formatted = report.RenderCompareMarkdown(res)
	}

	if _, err := io.WriteString(stdout, formatted); err != nil {
		return err
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, []byte(formatted), 0o600); err != nil {
			return fmt.Errorf("write comparison output: %w", err)
		}
	}

	if (*failOnReg || *asJSON || base.Harness != "") && res.HasRegressions() {
		return &exitError{
			code: exitRegression,
			err:  fmt.Errorf("%d regression/budget finding(s) detected", len(res.Findings)),
		}
	}
	return nil
}

func verifyD5(path string, stdout io.Writer) error {
	dir := filepath.Clean(path)
	var reports []*report.Report
	for _, name := range []string{"base.json", "candidate.json"} {
		file := filepath.Join(dir, name)
		if _, err := os.Stat(file); name == "base.json" && os.IsNotExist(err) {
			continue
		}
		rep, err := report.ReadJSON(file)
		if err != nil {
			return err
		}
		reports = append(reports, rep)
	}
	if err := replayD5(dir, reports...); err != nil {
		return &exitError{exitIncompatible, err}
	}
	return json.NewEncoder(stdout).Encode(reports)
}

func replayD5(dir string, reports ...*report.Report) error {
	manifest, _, err := checkedManifest(dir)
	if err != nil {
		return err
	}
	if err := checkD5Schedule(dir, &manifest, len(reports)); err != nil {
		return err
	}
	for index, rep := range reports {
		side := "candidate"
		if index == 0 && len(reports) == 2 {
			side = "base"
		}
		saved, err := manifest.verifySide(dir, side)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(saved, rep) {
			return errors.New("D5 report mismatch")
		}
	}
	if len(reports) == 2 {
		comparison, err := report.Compare(reports[0], reports[1], report.CompareOptions{Budget: manifest.Budget})
		var stored report.CompareResult
		if err != nil || comparison.Incompatible || readData(filepath.Join(dir, "comparison.json"), &stored) != nil ||
			!reflect.DeepEqual(comparison, &stored) || comparison.Verdict != manifest.Verdict || !slices.Equal(comparison.Unassessed, manifest.Unassessed) {
			return errors.New("incompatible D5 comparison")
		}
	}
	return nil
}

func checkD5Schedule(dir string, manifest *receipt, count int) error {
	lab := manifest.Mobile
	if manifest.Version != 1 || manifest.OS != "darwin" || manifest.Arch != "arm64" || manifest.Go == "" {
		return errors.New("invalid D5 host")
	}
	if lab == nil || !mobilebench.Sync(lab.Scenario) || !manifest.Complete || len(manifest.Work) != 1 || len(manifest.Skipped) != 0 || !lab.Cleaned ||
		!slices.Equal(manifest.Completed, []string{lab.Scenario}) || lab.Profile != manifest.Profile || lab.Power != "AC" || lab.Thermal != "nominal" ||
		lab.Host == "" || lab.Model == "" || lab.Runtime == "" || !mobilebench.Android(lab.Scenario) && !lab.ClipboardIsolated {
		return errors.New("invalid D5 lab")
	}
	work := manifest.Work[0]
	sides := []string{"candidate"}
	if count == 2 {
		sides = []string{"base", "candidate"}
	}
	validCount := lab.Profile == "quick" && work.Warmups == 0 && work.Repetitions == 1 || work.Warmups == 1 && (lab.Profile == "standard" && work.Repetitions >= 3 || lab.Profile == "soak" && work.Repetitions == 6)
	if work.ID != lab.Scenario || work.Dataset != "D5" || work.Track != mobilebench.Track(work.ID) || len(lab.Builds) != len(sides) || len(manifest.Sources) != len(sides) ||
		work.Repetitions < 1 || work.Repetitions > len(manifest.Order) || len(manifest.Order) != (work.Warmups+work.Repetitions)*len(sides) ||
		!validCount {
		return errors.New("invalid D5 schedule")
	}
	for index, name := range manifest.Order {
		round := index / len(sides)
		side := sides[(index+round)%len(sides)]
		if name != fmt.Sprintf("%s/%s/%d", side, work.ID, round+1-work.Warmups) {
			return errors.New("unexpected D5 order")
		}
		if err := manifest.verifyRound(dir, name, side); err != nil {
			return err
		}
	}
	return nil
}

func parseFlagsInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// Legacy dashboard rendering accepts cross-platform inputs. A CLI verdict
// additionally requires a complete pair for every track and dataset.
func matchingWorkloads(a, b *report.Report) bool {
	if a.Environment.HostArch != b.Environment.HostArch || a.Preset != b.Preset || len(a.Scenarios) == 0 || len(a.Scenarios) != len(b.Scenarios) {
		return false
	}
	for _, sc := range a.Scenarios {
		if sc.Status != "PASS" || !slices.ContainsFunc(b.Scenarios, func(c report.ScenarioResult) bool {
			return sc.ID == c.ID && sc.Track == c.Track && sc.Dataset == c.Dataset && sc.Preset == c.Preset && c.Status == "PASS" && sc.Rounds == c.Rounds
		}) {
			return false
		}
	}
	return true
}
