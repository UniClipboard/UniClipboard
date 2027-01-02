package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/enginebench"
	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
	"github.com/uniclipboard/unic/tools/bench/internal/servicebench"
	"github.com/uniclipboard/unic/tools/bench/internal/snapshot"
)

type request struct {
	Mobile    *mobilebench.Lab   `json:"mobile,omitempty"`
	Budget    *report.BudgetFile `json:"budget,omitempty"`
	Base      string             `json:"-"`
	Candidate string             `json:"-"`
	Work      []workload         `json:"scenarios"`
	Profile   string             `json:"profile"`
	Inventory string             `json:"-"`
	Output    string             `json:"-"`
}

type receipt struct {
	Version    int                          `json:"schema_version"`
	Verdict    string                       `json:"verdict,omitempty"`
	Findings   []report.CompareFinding      `json:"findings,omitempty"`
	Unassessed []string                     `json:"unassessed,omitempty"`
	Sources    map[string]snapshot.Identity `json:"sources"`
	OS         string                       `json:"os"`
	Arch       string                       `json:"arch"`
	Go         string                       `json:"go"`
	request
	Artifacts map[string]string `json:"artifacts"`
	Order     []string          `json:"order"`
	Completed []string          `json:"completed"`
	Skipped   map[string]string `json:"skipped"`
	Complete  bool              `json:"complete"`
}

func writeData(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func (q request) execute(ctx context.Context, stdout, stderr io.Writer, machine bool) (err error) {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	parent, err := filepath.Abs(q.Output)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(parent, "run-")
	if err != nil {
		return err
	}
	manifest := filepath.Join(dir, "manifest.json")
	r := receipt{Version: 1, Sources: map[string]snapshot.Identity{}, OS: runtime.GOOS, Arch: runtime.GOARCH, Go: runtime.Version(), request: q, Artifacts: map[string]string{"directory": dir, "manifest": manifest}, Skipped: map[string]string{}}
	for _, w := range q.Work {
		r.Skipped[w.ID] = "not reached"
	}
	defer func() {
		err = r.finish(dir, err)
		if machine {
			err = errors.Join(err, json.NewEncoder(stdout).Encode(&r))
		} else {
			_, _ = fmt.Fprintln(stdout, dir)
		}
	}()
	tmp, err := os.MkdirTemp("", "unic-sources-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	frozen, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return err
	}
	if q.Inventory != "" {
		data, readErr := os.ReadFile(q.Inventory)
		if readErr != nil {
			return &exitError{exitUnavailable, errors.New("cannot freeze inventory")}
		}
		r.Inventory = filepath.Join(frozen, "lab.toml")
		if err := os.WriteFile(r.Inventory, data, 0o600); err != nil {
			return err
		}
	}
	return r.runFrozen(ctx, stderr, root, frozen)
}

func (r *receipt) runFrozen(ctx context.Context, stderr io.Writer, root, frozen string) (err error) {
	q := r.request
	sides := []string{"candidate"}
	if q.Base != "" {
		sides = []string{"base", "candidate"}
	}
	var fixtures []string
	if mobilebench.IsMobile(q.Work[0].ID) {
		fixtures = append(fixtures, mobilebench.Flow)
		if q.Work[0].ID != mobilebench.ID {
			fixtures = append(fixtures, mobilebench.HomeFlow, mobilebench.Fixture)
		}
		id := q.Work[0].ID
		if id == mobilebench.AndroidSync {
			fixtures = append(fixtures, mobilebench.Perf+"sync.mjs")
		}
		if mobilebench.Android(id) || mobilebench.Action(id) != "" {
			for _, file := range []string{"round.mjs", "android.mjs", "interaction.mjs", "parsers.mjs"} {
				fixtures = append(fixtures, mobilebench.Perf+file)
			}
			if action := mobilebench.Action(id); action != "" {
				fixtures = append(fixtures, mobilebench.Perf+"flows/"+action+".mjs")
				if !mobilebench.Android(id) {
					fixtures = append(fixtures, mobilebench.Perf+"animation.py")
				}
			}
		}
	}
	if slices.ContainsFunc(q.Work, func(w workload) bool { return w.ID == report.ClipboardLatency }) {
		fixtures = append(fixtures, "engine/clipboard_latency_darwin_test.go")
	}
	for _, side := range sides {
		ref := q.Candidate
		if side == "base" {
			ref = q.Base
		}
		id, err := snapshot.Freeze(ctx, root, filepath.Join(frozen, side), ref, fixtures...)
		if errors.Is(err, snapshot.ErrRevision) {
			return &exitError{exitUsage, err}
		}
		if err != nil {
			return err
		}
		r.Sources[side] = id
	}
	if q.Base != "" && r.Sources["base"].Harness != r.Sources["candidate"].Harness {
		return &exitError{exitIncompatible, errors.New("benchmark harness changed between snapshots")}
	}
	if mobilebench.IsMobile(q.Work[0].ID) {
		r.Mobile = &mobilebench.Lab{Scenario: q.Work[0].ID}
		if mobilebench.Sync(q.Work[0].ID) {
			r.Mobile.Profile = q.Profile
		}
		defer func() { err = errors.Join(err, r.Mobile.Close()) }()
		commits := map[string]string{}
		for side, id := range r.Sources {
			commits[side] = id.Commit
		}
		if err := r.Mobile.Start(ctx, filepath.Join(frozen, "candidate"), commits); err != nil {
			return err
		}
	}
	for _, w := range q.Work {
		if err := r.runWork(ctx, stderr, frozen, w, slices.Clone(sides)); err != nil {
			return err
		}
	}
	for _, side := range sides {
		if err := r.Sources[side].Verify(ctx, filepath.Join(frozen, side)); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (r *receipt) runWork(ctx context.Context, stderr io.Writer, frozen string, w workload, sides []string) error {
	r.Skipped[w.ID] = "incomplete"
	for round := 1 - w.Warmups; round <= w.Repetitions; round++ {
		for _, side := range sides {
			name := fmt.Sprintf("%s/%s/%d", side, w.ID, round)
			r.Order = append(r.Order, name)
			_, _ = fmt.Fprintln(stderr, name)
			if err := writeData(r.Artifacts["manifest"], r); err != nil {
				return err
			}
			if err := r.measure(ctx, r.Sources[side], filepath.Join(frozen, side), filepath.Join(r.Artifacts["directory"], name), w); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		slices.Reverse(sides)
	}
	delete(r.Skipped, w.ID)
	r.Completed = append(r.Completed, w.ID)
	return nil
}

func (q request) measure(ctx context.Context, source snapshot.Identity, root, out string, w workload) error {
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	var metrics []sample.Metric
	var err error
	switch {
	case mobilebench.IsMobile(w.ID):
		metrics, err = q.Mobile.Run(ctx, filepath.Base(root), out, w.Dataset)
	case w.ID == report.QuickPanelMemory:
		metrics, err = scenarios.QuickPanelMemory(ctx, root, out)
	case w.ID == "desktop.helper-memory":
		metrics, err = scenarios.DesktopHelperMemory(ctx, root, out)
	case w.ID == "desktop.idle-memory":
		metrics, err = scenarios.DesktopIdleMemory(ctx, root, out, source.Commit, source.WorkingTree)
	case strings.HasPrefix(w.ID, "desktop."):
		metrics, err = desktop(ctx, root, out, w, q.Profile)
	case strings.HasPrefix(w.ID, "engine."):
		metrics, err = enginebench.Run(ctx, root, out, w.ID, root+"-bin")
	default:
		metrics, err = servicebench.Run(ctx, root, out, w.ID, q.Profile, q.Inventory)
	}
	if err != nil {
		return err
	}
	if len(metrics) == 0 {
		return errors.New("no verified observations")
	}
	return writeData(filepath.Join(out, "samples.json"), metrics)
}

func desktop(ctx context.Context, root, out string, w workload, profile string) ([]sample.Metric, error) {
	opts := scenarios.Options{Suite: []string{w.Legacy}, RepoRoot: root, OutputDir: out, Track: scenarios.Track(w.Track), Profile: scenarios.ProfileDefault, Repetitions: 1}
	if profile == "soak" {
		opts.Profile = scenarios.ProfileSoak
	}
	if err := opts.SetDatasets(w.Dataset); err != nil {
		return nil, err
	}
	rep, err := scenarios.Run(ctx, opts)
	if rep != nil && !rep.ClipboardIntegrity.Available {
		return nil, errors.New("clipboard sequence unavailable")
	}
	if rep != nil && !rep.ClipboardIntegrity.Unchanged {
		return nil, errors.New("clipboard sequence changed during desktop measurement")
	}
	if err != nil {
		return nil, errors.New("desktop measurement failed, inspect the round report")
	}
	expected := len(opts.Datasets)
	if w.Track == "both" {
		expected *= 2
	}
	if rep == nil || len(rep.Scenarios) != expected {
		return nil, errors.New("incomplete desktop or clipboard verification")
	}
	mem := "physical_footprint"
	if runtime.GOOS == "windows" {
		mem = "private_working_set"
	}
	var metrics []sample.Metric
	for _, sc := range rep.Scenarios {
		if sc.ID != w.Legacy || sc.Status != "PASS" || len(sc.Phases)+len(sc.Latencies) == 0 {
			return nil, errors.New("incomplete desktop scenario")
		}
		prefix := sc.Track + "/" + sc.Dataset + "/"
		for _, p := range sc.Phases {
			if p.SampleCount == 0 || len(p.MissingRoles) > 0 {
				return nil, errors.New("incomplete desktop phase")
			}
			key := prefix + p.Phase + "/"
			metrics = append(metrics, sample.Metric{Name: key + mem, Unit: "bytes", Value: p.PrimaryMemoryBytes.Median}, sample.Metric{Name: key + "cpu", Unit: "%", Value: p.CPUPercentMean}, sample.Metric{Name: key + "peak_" + mem, Unit: "bytes", Value: float64(p.PeakPrimaryMemoryBytes)})
		}
		for key, lat := range sc.Latencies {
			for _, v := range lat.SamplesMs {
				metrics = append(metrics, sample.Metric{Name: prefix + key, Unit: "ms", Value: v})
			}
		}
		if sc.ID == scenarios.ScenarioDrop {
			if len(sc.Phases) != 3 || sc.Phases[0].Phase != "drop-standby" || sc.Phases[1].Phase != "drop-visible" || sc.Phases[2].Phase != "drop-closed" ||
				len(sc.Latencies["cold_first_frame_ms"].SamplesMs) != 1 || len(sc.Latencies["warm_first_frame_ms"].SamplesMs) != scenarios.DropCycles {
				return nil, errors.New("incomplete Drop lifecycle")
			}
			idle, open, closed := sc.Phases[0], sc.Phases[1], sc.Phases[2]
			metrics = append(metrics,
				sample.Metric{Name: prefix + "visible_delta_bytes", Unit: "bytes", Value: open.PrimaryMemoryBytes.Median - idle.PrimaryMemoryBytes.Median},
				sample.Metric{Name: prefix + "visible_delta_cpu", Unit: "pp", Value: open.CPUPercentMean - idle.CPUPercentMean},
				sample.Metric{Name: prefix + "retained_bytes", Unit: "bytes", Value: closed.PrimaryMemoryBytes.Median - idle.PrimaryMemoryBytes.Median})
		}
		if sc.LeakCheck != nil {
			metrics = append(metrics, sample.Metric{Name: prefix + "leak", Unit: "bytes/round", Value: sc.LeakCheck.SlopeBytesPerRound})
		}
	}
	return metrics, nil
}
