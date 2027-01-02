package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/enginebench"
	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
	"github.com/uniclipboard/unic/tools/bench/internal/servicebench"
)

type workload = scenarios.Workload

func selectWork(target string) ([]workload, error) {
	all := scenarios.Catalog()
	var selected []workload
	for key := range strings.SplitSeq(target, ",") {
		found := false
		for _, w := range all {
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

func checkWork(w *workload, inventory string) {
	if !slices.Contains(w.Platforms, runtime.GOOS) {
		w.Missing = append(w.Missing, "requires "+strings.Join(w.Platforms, " or "))
	}
	if w.Arch != "" && w.Arch != runtime.GOARCH {
		w.Missing = append(w.Missing, "requires "+w.Arch)
	}
	if (w.ID == "desktop.idle-memory" || w.ID == "desktop.helper-memory") && runtime.GOOS == "darwin" {
		if err := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d", os.Getuid())).Run(); err != nil {
			w.Missing = append(w.Missing, "requires a signed-in macOS desktop")
		}
	}
	if w.ID == report.QuickPanelMemory && os.Getenv("UNIC_E2E_GUI") != "1" {
		w.Missing = append(w.Missing, "requires an idle Windows desktop with UNIC_E2E_GUI=1")
	}
	if w.ID == "desktop.helper-memory" && os.Getenv("UNIC_E2E_GUI") != "1" && os.Getenv("GITHUB_ACTIONS") != "true" {
		w.Missing = append(w.Missing, "requires an authorized local desktop (UNIC_E2E_GUI=1) or a GitHub Actions macOS ARM64 runner")
	}
	for _, tool := range w.Requires {
		if _, err := exec.LookPath(tool); err != nil {
			w.Missing = append(w.Missing, "install "+tool)
		}
	}
	switch {
	case mobilebench.IsMobile(w.ID):
		if len(w.Missing) == 0 {
			if err := mobilebench.Check(context.Background(), w.ID); err != nil {
				w.Missing = append(w.Missing, err.Error())
			}
		}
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
	var base, candidate, budgetPath string
	output := ".cache/bench"
	if cmd == "run" || cmd == "compare" {
		fs.StringVar(&output, "output", output, "parent for unique run directory")
		fs.StringVar(&candidate, "candidate", "", "candidate revision (default working tree)")
	}
	if cmd == "compare" {
		fs.StringVar(&budgetPath, "budget", "", "absolute budgets")
		fs.StringVar(&base, "base", "", "baseline revision")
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
	if slices.ContainsFunc(work, workload.Fixed) && (profile != "standard" || flags.explicit) {
		return &exitError{exitUsage, errors.New("native gates require one full fixed pass without profile overrides")}
	}
	if cmd == "doctor" || cmd == "run" || cmd == "compare" {
		baseEnv := "UNIC_IOS_BASE_APP"
		if mobilebench.Android(work[0].ID) {
			baseEnv = "UNIC_ANDROID_BASE_APK"
		}
		if mobilebench.IsMobile(work[0].ID) && cmd == "compare" && os.Getenv(baseEnv) == "" {
			work[0].Missing = append(work[0].Missing, "provide "+baseEnv)
		}
		if err := requireWork(work, *asJSON, stdout); err != nil {
			return err
		}
	}
	if cmd == "run" || cmd == "compare" {
		if mobilebench.IsMobile(work[0].ID) && candidate == "" {
			candidate = "HEAD"
		}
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
		return json.NewEncoder(stdout).Encode(map[string]any{"scenarios": work, "profile": profile})
	}
	for _, w := range work {
		_, _ = fmt.Fprintf(stdout, "%s  %s  [%s, %s, %dx] missing=%v\n", w.ID, w.Purpose, w.Track, w.Dataset, w.Repetitions, w.Missing)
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
	work := scenarios.Catalog()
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
		if slices.ContainsFunc(work, func(w workload) bool { return mobilebench.IsMobile(w.ID) }) && (len(work) != 1 || profile == "soak" && !mobilebench.Sync(work[0].ID)) {
			return nil, &exitError{exitUsage, errors.New("select one mobile workload, soak requires D5")}
		}
		if inventory != "" && !slices.ContainsFunc(work, func(w workload) bool { return w.ID == "sync.devices" }) {
			return nil, &exitError{exitUsage, errors.New("--inventory requires explicit sync.devices")}
		}
	}
	for i := range work {
		configure(&work[i], profile, rounds)
		if cmd != "list" {
			checkWork(&work[i], inventory)
		}
	}
	return work, nil
}
