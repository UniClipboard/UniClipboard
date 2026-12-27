package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

func command(args []string) (int, error) {
	r, err := registry()
	if err != nil {
		return 2, err
	}
	if args[0] == "domains" {
		if len(args) != 1 {
			return 2, errors.New(usage)
		}
		for _, id := range slices.Sorted(maps.Keys(r.Domains)) {
			d := r.Domains[id]
			fmt.Println(id, d.Risk, d.Mode)
		}
		return 0, nil
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	base := f.String("base", "", "Git base for local selection")
	dev := args[0] == "dev"
	var risk, event, part, join string
	var modeled, affected bool
	if dev {
		f.StringVar(&risk, "risk", "", "highest risk of the changed guarantees (F0-F3)")
		f.BoolVar(&modeled, "modeled", false, "use a model for an F1 change")
	} else {
		f.StringVar(&event, "event", "", "verified event paths")
		f.BoolVar(&affected, "affected", false, "verify affected domains")
		f.StringVar(&part, "part", "", "CI partition to execute")
		f.StringVar(&join, "join", "", "directory of CI partitions to audit")
	}
	o := Options{Op: "all"}
	f.StringVar(&o.Jar, "jar", os.Getenv("TLA2TOOLS_JAR"), "pinned JAR")
	f.StringVar(&o.Java, "java", os.Getenv("TLC_JAVA"), "Java executable")
	f.IntVar(&o.Timeout, "timeout", 240, "seconds per TLC case")
	f.IntVar(&o.Jobs, "jobs", 2, "maximum concurrent TLC processes (1-4)")
	rest := args[1:]
	id := ""
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		id = rest[0]
		rest = rest[1:]
	}
	if err := f.Parse(rest); err != nil {
		return 2, err
	}
	if f.NArg() != 0 || o.Jobs < 1 || o.Jobs > 4 || dev && id != "" {
		return 2, errors.New(usage)
	}
	if dev {
		if !slices.Contains([]string{"F0", "F1", "F2", "F3"}, risk) || modeled && risk != "F1" {
			return 2, errors.New("dev requires --risk F0, F1, F2 or F3. Use --modeled only with F1")
		}
		if risk == "F0" || risk == "F1" && !modeled {
			fmt.Printf("%s: no model requested, skipping TLC\n", risk)
			return 0, nil
		}
		if *base == "" {
			return 2, errors.New("dev requires --base for model verification")
		}
	}
	names, layout, err := r.commandPlan(id, *base, event, dev || args[0] == "affected" || affected)
	if err != nil {
		return 2, err
	}
	if args[0] == "affected" {
		return 0, nil
	}
	if dev && len(names) == 0 {
		return 1, fmt.Errorf("%s: no affected model found, check the base and register the missing inputs", risk)
	}
	o.Layout = layout
	return r.verifyDomains(o, names, part, join)
}

func (r Registry) verifyDomains(o Options, names []string, part, join string) (int, error) {
	if part != "" && join != "" {
		return 2, errors.New("choose --part or --join")
	}
	if part != "" && !slices.Contains(o.Layout.Parts, part) {
		return 2, errors.New("unknown partition")
	}
	for _, domain := range names {
		if !o.Layout.runs(domain, part, r.Domains[domain]) {
			continue
		}
		o.Domain, o.Config = domain, r.Domains[domain]
		if err := verify(o, part, join); err != nil {
			return 1, fmt.Errorf("%s: %w", domain, err)
		}
	}
	return 0, nil
}

func (r Registry) commandPlan(id, base, event string, affected bool) ([]string, schedule, error) {
	if affected {
		if id != "" {
			return nil, schedule{}, errors.New(usage)
		}
		return r.plan(base, event)
	}
	if _, ok := r.Domains[id]; !ok || base != "" || event != "" {
		return nil, schedule{}, errors.New(usage)
	}
	layout, err := r.layout([]Selection{{Domain: id, Groups: []string{"*"}}}, nil)
	return []string{id}, layout, err
}

func replayCase(o Options, c Case, original Result, dest string) error {
	o.Replay = filepath.Join(o.Output, c.id())
	o.Op, o.ID, o.Output = "replay", c.id(), dest
	if err := read(filepath.Join(o.Replay, "result.json"), &o.Original); err != nil {
		return err
	}
	if o.Original.TraceHash == "" || o.Original.TraceHash != original.TraceHash || digest(filepath.Join(o.Replay, "trace.json")) != original.TraceHash {
		return fmt.Errorf("modified trace %s", c.id())
	}
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return err
	}
	code, err := runCases(o, map[string]Case{c.id(): c})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("replay failed: %s", c.id())
	}
	return nil
}

func replayAll(o Options, report Report, cases map[string]Case, dir string) error {
	log, err := os.Create(filepath.Join(dir, "replays.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	// Each replay has a separate directory. Publish receipts in suite order.
	type replay struct {
		ID     string `json:"id"`
		Report string `json:"report"`
		index  int
		err    error
	}
	var items []*replay
	var wg sync.WaitGroup
	slots := make(chan struct{}, max(1, o.Jobs))
	// Start the slowest measured searches first without reordering the receipts.
	for i, result := range report.Results {
		if result.Status != "TRACE" {
			continue
		}
		item := &replay{index: i, ID: result.ID, Report: filepath.Join(dir, "replays", result.ID)}
		items = append(items, item)
	}
	order := slices.Clone(items)
	slices.SortStableFunc(order, func(a, b *replay) int {
		return cmp.Compare(report.Results[b.index].Seconds, report.Results[a.index].Seconds)
	})
	for _, item := range order {
		result := report.Results[item.index]
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			item.err = replayCase(o, cases[result.ID], result, item.Report)
		})
	}
	wg.Wait()
	for _, item := range items {
		if item.err != nil {
			return item.err
		}
		if err := json.NewEncoder(log).Encode(item); err != nil {
			return err
		}
	}
	return nil
}

func blocking(a Audit) []string {
	failures := append([]string{}, a.Gaps...)
	if !a.Match || len(a.Rows) == 0 {
		failures = append(failures, "unverified source snapshot or empty matrix")
	}
	for _, row := range a.Rows {
		pending := map[string]bool{}
		for _, name := range row.Physical {
			pending[a.Config.Physical+"/"+name+" NOT_RUN"] = true
		}
		for _, name := range row.Engines {
			pending[a.Config.Engines+"/"+name+" NOT_RUN"] = true
		}
		for _, gap := range row.Gaps {
			if !pending[gap] {
				failures = append(failures, row.ID+" "+gap)
			}
		}
	}
	return failures
}

func checkModelEvidence(o Options, cases map[string]Case, rev string) error {
	results, err := tlcResults(o, cases, rev)
	if err != nil {
		return err
	}
	for id, status := range results {
		if status != "PASS" && status != "TRACE" {
			return fmt.Errorf("%s: %s", id, status)
		}
	}
	return nil
}

func verify(o Options, part, join string) error {
	cases, err := suite(o.Domain)
	if err != nil {
		return err
	}
	selected := o.Layout.subset(o.Domain, cases, "")
	if len(selected) == 0 {
		return errors.New("no cases in selected domain")
	}
	var dir string
	if part != "" {
		dir = filepath.Join(".artifacts", "formalcheck", part, o.Domain)
		err = os.MkdirAll(dir, 0o700)
	} else {
		dir, err = folder(o.Domain, "gate-")
	}
	if err != nil {
		return err
	}
	fmt.Println(dir)
	rev, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if o.Config.Mode == "matrix" {
		if err := writeSnapshot(o.Domain, &o.Sources); err != nil {
			return err
		}
	}
	o.Output = filepath.Join(dir, "tlc")
	if err := os.Mkdir(o.Output, 0o700); err != nil {
		return err
	}
	o.TLC = filepath.Join(o.Output, "report.json")
	var report Report
	if part != "" {
		return runPartition(o, selected, dir, part)
	}
	if join != "" {
		err = collect(&o, selected, join, rev, &report)
	} else {
		err = runModels(o, selected, dir, &report)
	}
	if err != nil {
		return err
	}
	return finishGate(o, dir, rev, report, cases, join != "")
}

func gateAudit(o Options, dir string, cases map[string]Case, joined bool) (Audit, error) {
	m, err := o.Config.matrix(o.Domain)
	if err != nil {
		return Audit{}, err
	}
	if !joined || o.Config.Catalog == "" {
		if err := regressions(&o, m, dir); err != nil {
			return Audit{}, err
		}
	}
	o.Output = filepath.Join(dir, "matrix")
	if err := os.Mkdir(o.Output, 0o700); err != nil {
		return Audit{}, err
	}
	if _, err := matrix(o, cases); err != nil {
		return Audit{}, err
	}
	var a Audit
	if err := read(filepath.Join(o.Output, "matrix.json"), &a); err != nil {
		return Audit{}, err
	}
	return a, nil
}

func finishGate(o Options, dir, rev string, report Report, cases map[string]Case, joined bool) error {
	if o.Config.Mode == "model" {
		if err := checkModelEvidence(o, o.Layout.subset(o.Domain, cases, ""), rev); err != nil {
			return err
		}
	}
	pass := true
	summary := map[string]any{"selected_cases": report.Planned, "suite_cases": len(cases), "domain": o.Domain, "revision": rev, "tlc": o.Output, "replayed": report.Counts["TRACE"], "counts": report.Counts, "machine_pass": true, "scope": o.Config.Mode}
	if o.Config.Mode == "matrix" {
		a, err := gateAudit(o, dir, cases, joined)
		if err != nil {
			return err
		}
		a.Config = o.Config
		gaps := blocking(a)
		summary["matrix"], summary["complete"], summary["counts"] = filepath.Join(dir, "matrix"), a.Complete, a.Counts
		summary["blocking"], summary["machine_pass"] = gaps, len(gaps) == 0
		pass = len(gaps) == 0
	}
	if head, err := git("rev-parse", "HEAD"); err != nil || head != rev {
		return errors.New("revision changed during verification")
	}
	if err := save(filepath.Join(dir, "gate.json"), summary); err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		return err
	}
	if !pass {
		return errors.New("blocking evidence gaps")
	}
	return nil
}

func runModels(o Options, cases map[string]Case, dir string, report *Report) error {
	code, err := runCases(o, cases)
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("TLC verification failed")
	}

	if err := read(o.TLC, report); err != nil {
		return err
	}
	if err := replayAll(o, *report, cases, dir); err != nil {
		return err
	}
	return nil
}

func regressions(o *Options, m Matrix, dir string) error {
	d := o.Config
	cat, err := catalog(m)
	if err != nil {
		return err
	}
	if d.Catalog == "" {
		o.GoTests = map[string]string{}
		for _, key := range slices.Sorted(maps.Keys(m.Selectors)) {
			if err := goRegression(m.Selectors[key], d, dir, strings.ReplaceAll(key, "/", "-")); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			o.GoTests[key] = "PASS"
		}
		return nil
	}
	// LAN and physical suites only contribute independently captured receipts.
	id := d.Regression
	args := []string{"-B", "e2e/run.py", "run", id}
	args = append(args, slices.Sorted(maps.Keys(cat[id]))...)
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	cmd := exec.Command(python(), args...)
	cmd.Env = append(os.Environ(), "DEVLOOP_RESOURCE_OUT="+abs)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, id+"-*", "result.json"))
	if err != nil || len(paths) != 1 {
		return fmt.Errorf("expected one receipt for %s", id)
	}
	o.E2E = append(o.E2E, paths[0])
	return nil
}

// Go emits success even if -run matches nothing. Require the exact test event.
func goRegression(sel []string, d Domain, dir, name string) error {
	parent, _, _ := strings.Cut(sel[1], "/")
	parts := strings.Split(sel[1], "/")
	for i, p := range parts {
		parts[i] = "^" + regexp.QuoteMeta(p) + "$"
	}
	args := []string{"test", "-race", "-count=1", "-json", "-run", strings.Join(parts, "/")}
	if slices.Contains(d.Tagged, parent) {
		args = append(args, "-tags=unic_e2e")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append(args, sel[0])...)
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var passed []string
	scanner := bufio.NewScanner(pipe)
	for scanner.Scan() {
		var item struct{ Action, Test string }
		if json.Unmarshal(scanner.Bytes(), &item) == nil && item.Action == "pass" && item.Test != "" {
			passed = append(passed, item.Test)
		}
	}
	if scanner.Err() != nil {
		cancel()
	}
	if err := cmd.Wait(); err != nil {
		return err
	}
	if !exactlyOnce(passed, sel[1]) || !exactlyOnce(passed, parent) {
		return errors.New("missing or skipped Go regression")
	}
	return save(filepath.Join(dir, name+".json"), passed)
}

func (r Registry) plan(base, event string) ([]string, schedule, error) {
	var names []string
	diff, err := changes(base, event)
	if err != nil {
		return nil, schedule{}, err
	}
	selected, err := r.selectDomains(diff)
	if err != nil {
		return nil, schedule{}, err
	}

	for _, item := range selected {
		names = append(names, item.Domain)
	}
	layout, err := r.layout(selected, diff.Timings)
	if err != nil {
		return nil, schedule{}, err
	}
	plan := map[string]any{"partitions": layout.Parts, "assignment": layout.Assignment, "estimated_worker_ms": layout.Loads, "candidate": diff.Candidate, "base": diff.Base, "tree": diff.Tree, "domains": selected, "selected": len(names) > 0}
	if err := json.NewEncoder(os.Stdout).Encode(plan); err != nil {
		return nil, schedule{}, err
	}
	return names, layout, nil
}
