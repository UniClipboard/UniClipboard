package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const modelParts = 8
const engineParts = 4

func partitions() []string {
	parts := []string{"protocol"}
	for i := range engineParts {
		parts = append(parts, fmt.Sprintf("engines-%d", i))
	}
	for i := range modelParts {
		parts = append(parts, fmt.Sprintf("tlc-%d", i))
	}
	return parts
}

func regressionNames(names []string, engines bool, part string) []string {
	if !engines && part == "protocol" {
		return names
	}
	var selected []string
	for i, name := range names {
		if engines && part == fmt.Sprintf("engines-%d", i%engineParts) {
			selected = append(selected, name)
		}
	}
	return selected
}

func modelCases(cases map[string]Case, part string) map[string]Case {
	selected := map[string]Case{}
	for i, id := range slices.Sorted(maps.Keys(cases)) {
		if part == fmt.Sprintf("tlc-%d", i%modelParts) {
			selected[id] = cases[id]
		}
	}
	return selected
}

// A partition never emits a gate verdict. Only a complete join can do that.
func runPartition(o Options, cases map[string]Case, dir, part string) error {
	if strings.HasPrefix(part, "tlc-") {
		subset := modelCases(cases, part)
		if len(subset) == 0 {
			return nil
		}
		return runModels(o, subset, dir, new(Report))
	}
	if o.Config.Catalog == "" {
		return nil
	}
	m, err := o.Config.matrix(o.Domain)
	if err != nil {
		return err
	}
	return regressions(&o, m, dir, part)
}

// Recheck each case against the checkout before assembling the normal matrix input.
func collect(o *Options, cases map[string]Case, root, rev string, report *Report) error {
	*report = Report{Operation: "all", Domain: o.Domain, Revision: rev, Suite: digest("formal/" + o.Domain + "/suite.yaml"), Runner: runnerHash(), Planned: len(cases), Counts: map[string]int{}}
	for _, part := range partitions() {
		dir := filepath.Join(root, part, o.Domain)
		if !strings.HasPrefix(part, "tlc-") {
			paths, err := filepath.Glob(filepath.Join(dir, "*", "result.json"))
			if err != nil {
				return err
			}
			o.E2E = append(o.E2E, paths...)
			continue
		}
		subset := modelCases(cases, part)
		if len(subset) == 0 {
			continue
		}
		if err := collectModels(o, dir, part, subset, report); err != nil {
			return err
		}
	}
	report.OK = true
	if err := save(o.TLC, report); err != nil {
		return err
	}
	return checkModelEvidence(*o, cases, rev)
}

func checkReplay(dir string, c Case, r Result, report *Report) error {
	path := filepath.Join(dir, "replays", r.ID)
	var replay Report
	if err := read(filepath.Join(path, "report.json"), &replay); err != nil {
		return err
	}
	if !replay.OK || replay.Revision != report.Revision || replay.Runner != report.Runner || replay.Suite != report.Suite || replay.Replay != digest(filepath.Join(dir, "tlc", r.ID, "result.json")) || len(replay.Results) != 1 {
		return fmt.Errorf("invalid replay report %s", r.ID)
	}
	v := replay.Results[0]
	if v.ID != r.ID || v.Reproduced == nil || !*v.Reproduced || v.TraceHash != r.TraceHash || verifyCase(filepath.Join(path, r.ID), c, v, report.Domain) != "TRACE" {
		return fmt.Errorf("invalid replay %s", r.ID)
	}
	return nil
}

func collectModels(o *Options, dir, part string, subset map[string]Case, report *Report) error {
	src := filepath.Join(dir, "tlc")
	var shard Report
	if err := read(filepath.Join(src, "report.json"), &shard); err != nil {
		return err
	}
	if !shard.OK || shard.Domain != o.Domain || shard.Revision != report.Revision || shard.Runner != report.Runner || shard.Suite != report.Suite || shard.Planned != len(subset) || len(shard.Results) != len(subset) {
		return fmt.Errorf("invalid partition %s", part)
	}
	if report.Started == "" || shard.Started < report.Started {
		report.Started = shard.Started
	}
	for _, r := range shard.Results {
		c, ok := subset[r.ID]
		if !ok || (r.Status != "PASS" && r.Status != "TRACE") {
			return fmt.Errorf("invalid case %s in %s", r.ID, part)
		}
		delete(subset, r.ID)
		if r.Status == "TRACE" {
			if err := checkReplay(dir, c, r, report); err != nil {
				return err
			}
		}
		if err := os.CopyFS(filepath.Join(o.Output, r.ID), os.DirFS(filepath.Join(src, r.ID))); err != nil {
			return err
		}
		report.Results = append(report.Results, r)
		report.Counts[r.Status]++
	}
	return nil
}
