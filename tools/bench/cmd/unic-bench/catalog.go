package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/enginebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	s "github.com/uniclipboard/unic/tools/bench/internal/scenarios"
	"github.com/uniclipboard/unic/tools/bench/internal/servicebench"
)

type workload struct {
	Warmups     int      `json:"warmup_rounds"`
	Window      string   `json:"window"`
	Tags        []string `json:"build_tags,omitempty"`
	ID          string   `json:"id"`
	Purpose     string   `json:"purpose"`
	Legacy      string   `json:"suite,omitempty"`
	Track       string   `json:"track"`
	Dataset     string   `json:"dataset"`
	Metrics     string   `json:"metrics"`
	Default     bool     `json:"default"`
	Platforms   []string `json:"platforms"`
	Requires    []string `json:"requires"`
	Missing     []string `json:"missing"`
	Effects     []string `json:"side_effects"`
	Comparisons []string `json:"comparisons"`
	Estimate    *int     `json:"estimated_seconds"`
	Repetitions int      `json:"repetitions"`
}

func catalog() []workload {
	var all []workload
	add := func(id, purpose, legacy, track, data, metrics string, standard bool) {
		w := workload{ID: id, Purpose: purpose, Legacy: legacy, Track: track, Dataset: data, Metrics: metrics, Default: standard, Platforms: []string{"darwin", "linux", "windows"}, Requires: []string{"go", "git"}, Effects: []string{"private profiles", "local artifacts"}, Comparisons: []string{"reports", "revisions"}, Repetitions: 3, Missing: []string{}}
		switch {
		case strings.HasPrefix(id, "engine."):
			w.Platforms = []string{"darwin", "linux"}
			if id == "engine.commit" {
				w.Requires = append(w.Requires, "ps", "/usr/bin/time")
			}
		case strings.HasPrefix(id, "desktop."):
			w.Platforms = []string{"darwin", "windows"}
			w.Effects = append(w.Effects, "desktop session", "clipboard integrity check")
			if runtime.GOOS == "darwin" {
				w.Requires = append(w.Requires, "top", "footprint")
			}
		case id == "sync.devices":
			w.Effects = append(w.Effects, "remote devices", "network")
		default:
			w.Effects = append(w.Effects, "local sockets")
		}
		switch id {
		case "service.idle", "service.image", "service.image-paired":
			w.Platforms = []string{"darwin", "windows"}
		case "service.audit":
			w.Platforms = []string{"darwin"}
		case "service.lifecycle":
			w.Platforms = []string{"darwin", "linux"}
			w.Requires = append(w.Requires, "pgrep")
		}
		all = append(all, w)
	}
	add("engine.commit", "Commit unique text and verify persistence", "", "test", "100 commits", "commit latency, idle and peak memory", true)
	add("engine.retention", "Plan SQLite eviction under byte pressure", "", "store counters", "history shortfalls", "queries, duration, allocations", true)
	add("engine.selection", "Select formats for bindings", "", "test", "text, HTML, PNG", "allocations", true)
	add("engine.subscription", "Subscribe with multiple devices", "", "test", "device counts", "allocations", true)
	add("engine.contention", "Profile concurrent commits", "", "pprof", "3 batches of 20", "cumulative mutex delay", true)
	add("engine.lifecycle", "Reopen after failed starts", "", "test", "6 failures", "heap, goroutines", true)
	add("service.idle", "Observe idle daemon", "", "production", "empty", "memory", true)
	add("service.image", "Import images", s.ScenarioUnicdImage, "both", "six-1536px-png", "memory, CPU", true)
	add("service.image-paired", "Transfer images between paired profiles", s.ScenarioUnicdImagePaired, "both", "six-1536px-png", "memory, CPU", false)
	add("service.lifecycle", "Check daemon resource budgets", "", "production", "lifecycle", "resources", true)
	add("service.audit", "Exercise audit history", "", "production", "audit", "latency", false)
	add("desktop.startup", "Open populated history", s.ScenarioFgStartup, "interactive", "startup-10k", "startup latency", false)
	add("desktop.idle", "Measure background residency", s.ScenarioBgIdleNormal, "production", "empty,standard", "memory, CPU", true)
	add("desktop.lightweight", "Measure lightweight daemon", s.ScenarioBgIdleLightweight, "production", "standard", "memory, CPU", true)
	add("desktop.foreground", "Keep history visible", s.ScenarioFgVisibleIdle, "production", "empty,standard", "memory, CPU", true)
	add("desktop.interaction", "Exercise history", s.ScenarioFgInteractive, "interactive", "standard", "latency, memory", true)
	add("desktop.audit", "Open audit workspace", s.ScenarioFgAuditInteractive, "interactive", "standard", "latency, memory", false)
	add("desktop.settings", "Open settings workspace", s.ScenarioFgSettingsInteractive, "interactive", "standard", "latency, memory", false)
	add("desktop.reclaim", "Measure memory after close", s.ScenarioFgCloseReclaim, "production", "standard", "memory, slope", true)
	add("desktop.quick-panel", "Open cold and warm panels", s.ScenarioQpLifecycle, "both", "standard", "latency, memory", true)
	add("sync.local", "Verify shared-host transfers", "", "production", "two local nodes, 1 KiB", "receive estimate, uncertainty, verification", true)
	add("sync.devices", "Verify distinct machines", "", "production", "device inventory", "receive estimate, uncertainty, verification", false)
	return all
}

func selectWork(target string) ([]workload, error) {
	var selected []workload
	for key := range strings.SplitSeq(target, ",") {
		found := false
		for _, w := range catalog() {
			group, _, _ := strings.Cut(w.ID, ".")
			if key == w.ID || (key == group && w.Default) {
				found = true
				if !slices.ContainsFunc(selected, func(x workload) bool { return x.ID == w.ID }) {
					selected = append(selected, w)
				}
			}
		}
		if !found {
			return nil, errors.New("unknown benchmark group or scenario")
		}
	}
	return selected, nil
}

func (w *workload) check(inventory string) {
	if !slices.Contains(w.Platforms, runtime.GOOS) {
		w.Missing = append(w.Missing, "requires "+strings.Join(w.Platforms, " or "))
	}
	for _, tool := range w.Requires {
		if _, err := exec.LookPath(tool); err != nil {
			w.Missing = append(w.Missing, "install "+tool)
		}
	}
	switch {
	case strings.HasPrefix(w.ID, "engine."):
		w.Missing = append(w.Missing, enginebench.Missing(w.ID, inventory)...)
	case !strings.HasPrefix(w.ID, "desktop."):
		w.Missing = append(w.Missing, servicebench.Missing(w.ID, inventory)...)
	}
}

func discover(ctx context.Context, cmd string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	inventory := fs.String("inventory", "", "device inventory")
	output := ".cache/bench"
	if cmd == "run" || cmd == "compare" {
		fs.StringVar(&output, "output", output, "parent for unique run directory")
	}
	var base, candidate, budgetPath string
	if cmd == "compare" {
		fs.StringVar(&budgetPath, "budget", "", "absolute budgets")
		fs.StringVar(&base, "base", "", "baseline revision")
		fs.StringVar(&candidate, "candidate", "", "candidate revision (default working tree)")
	}
	var flags profileFlags
	if cmd != "list" {
		flags.bind(fs)
	} else {
		flags.rounds = 3
	}
	pos, err := parseFlagsInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return &exitError{exitUsage, err}
	}
	if cmd == "compare" && base == "" {
		return &exitError{exitUsage, errors.New("revision comparison requires --base")}
	}
	profile, rounds, err := flags.resolve(fs)
	if err != nil {
		return &exitError{exitUsage, err}
	}
	work, err := plan(cmd, pos, *inventory, profile, rounds)
	if err != nil {
		return err
	}
	if cmd == "doctor" || cmd == "run" || cmd == "compare" {
		if err := requireWork(work, *asJSON, stdout); err != nil {
			return err
		}
	}
	if cmd == "run" || cmd == "compare" {
		var budget *report.BudgetFile
		if budgetPath != "" {
			budget, err = report.LoadBudget(budgetPath)
			if err != nil {
				return &exitError{exitUsage, err}
			}
		}
		return (request{Budget: budget, Base: base, Candidate: candidate, Work: work, Profile: profile, Inventory: *inventory, Output: output}).execute(ctx, stdout, stderr, *asJSON)
	}
	if *asJSON {
		if err := json.NewEncoder(stdout).Encode(map[string]any{"scenarios": work, "profile": profile}); err != nil {
			return err
		}
	} else {
		for _, w := range work {
			_, _ = fmt.Fprintf(stdout, "%s  %s  [%s, %s, %dx] missing=%v\n", w.ID, w.Purpose, w.Track, w.Dataset, w.Repetitions, w.Missing)
		}
	}
	return nil
}

func requireWork(work []workload, machine bool, stdout io.Writer) error {
	skipped := map[string]string{}
	var reasons []string
	for _, w := range work {
		if len(w.Missing) > 0 {
			skipped[w.ID] = strings.Join(w.Missing, ", ")
			reasons = append(reasons, w.ID+": "+skipped[w.ID])
		} else {
			skipped[w.ID] = "blocked by missing prerequisite"
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	if machine {
		if err := json.NewEncoder(stdout).Encode(map[string]any{"scenarios": work, "skipped": skipped}); err != nil {
			return err
		}
	}
	return &exitError{exitUnavailable, errors.New(strings.Join(reasons, ", "))}
}

func plan(cmd string, pos []string, inventory, profile string, rounds int) ([]workload, error) {
	var err error
	work := catalog()
	if cmd == "list" {
		if len(pos) != 0 || inventory != "" {
			return nil, &exitError{exitUsage, errors.New("list accepts only --json")}
		}
	} else {
		if len(pos) != 1 {
			return nil, &exitError{exitUsage, errors.New("select one group or comma-separated scenarios")}
		}
		work, err = selectWork(pos[0])
		if err != nil {
			return nil, &exitError{exitUsage, err}
		}
		if inventory != "" && !slices.ContainsFunc(work, func(w workload) bool { return w.ID == "sync.devices" }) {
			return nil, &exitError{exitUsage, errors.New("--inventory requires explicit sync.devices")}
		}
	}
	for i := range work {
		work[i].configure(profile, rounds)
		if cmd != "list" {
			work[i].check(inventory)
		}
	}
	return work, nil
}
