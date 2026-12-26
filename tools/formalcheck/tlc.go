package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type State struct {
	Index  int      `json:"index"`
	Action string   `json:"action"`
	Values []string `json:"values"`
}

type Trace struct {
	States []State `json:"states"`
	Loop   *string `json:"loop"`
}

type Verdict struct {
	Status    string  `json:"status"`
	Generated *int    `json:"generated"`
	Distinct  *int    `json:"distinct"`
	Queue     *int    `json:"queue"`
	Error     *string `json:"error"`
}

type Result struct {
	Verdict
	Domain     string            `json:"domain"`
	Module     string            `json:"module"`
	ID         string            `json:"id"`
	Path       string            `json:"path,omitempty"`
	Kind       string            `json:"kind"`
	Config     string            `json:"config"`
	Target     string            `json:"target"`
	Inputs     map[string]string `json:"inputs"`
	Options    []string          `json:"options"`
	Jar        string            `json:"jar_sha256"`
	Timeout    int               `json:"timeout"`
	Exit       *int              `json:"exit_code"`
	Seconds    float64           `json:"seconds"`
	TLC        string            `json:"tlc"`
	TraceHash  string            `json:"trace_sha256,omitempty"`
	Reproduced *bool             `json:"reproduced,omitempty"`
}

type Report struct {
	Domain    string         `json:"domain"`
	Operation string         `json:"operation"`
	Revision  string         `json:"revision"`
	Started   string         `json:"started"`
	Suite     string         `json:"suite_sha256"`
	Runner    string         `json:"runner_sha256"`
	Replay    string         `json:"replay_of,omitempty"`
	Results   []Result       `json:"results"`
	Counts    map[string]int `json:"counts"`
	Planned   int            `json:"planned"`
	OK        bool           `json:"ok"`
}

var (
	statsRE = regexp.MustCompile(`^(\d+) states generated, (\d+) distinct states found, (\d+) states left on queue\.$`)
	stateRE = regexp.MustCompile(`^State (\d+): (.+)$`)
	loopRE  = regexp.MustCompile(`^Back to state (\d+)`)
)

func integer(s string) int {
	v, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return v
}

func parse(log string, exit *int, target string) (Verdict, Trace) {
	v := Verdict{Status: "FAIL"}
	t := Trace{}
	finished, success, valid := false, false, true
	loop := 0
	for line := range strings.SplitSeq(strings.ReplaceAll(log, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "Finished in "):
			finished = true
		case line == "Model checking completed. No error has been found.":
			success = true
		case strings.HasPrefix(line, "Error: ") && v.Error == nil:
			v.Error = new(strings.TrimPrefix(line, "Error: "))
		case statsRE.MatchString(line):
			m := statsRE.FindStringSubmatch(line)
			v.Generated, v.Distinct, v.Queue = new(integer(m[1])), new(integer(m[2])), new(integer(m[3]))
		case stateRE.MatchString(line):
			m := stateRE.FindStringSubmatch(line)
			idx := integer(m[1])
			valid = valid && idx == len(t.States)+1
			t.States = append(t.States, State{idx, m[2], []string{}})
		case loopRE.MatchString(line):
			loop = integer(loopRE.FindStringSubmatch(line)[1])
			t.Loop = new(line)
		case len(t.States) > 0 && (strings.HasPrefix(line, "/\\ ") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")):
			s := &t.States[len(t.States)-1]
			s.Values = append(s.Values, line)
		}
	}
	n := len(t.States)
	want := 13
	if strings.HasPrefix(target, "Invariant ") {
		want = 12
	}
	switch {
	case exit == nil:
		v.Error = new("timeout")
	case !finished || v.Queue == nil:
		v.Generated, v.Distinct, v.Queue = nil, nil, nil
	case target == "" && *exit == 0 && success && v.Error == nil && *v.Queue == 0 && *v.Generated >= *v.Distinct && *v.Distinct > 1:
		v.Status = "PASS"
	case target != "" && *exit == want && v.Error != nil && *v.Error == target+"." && valid && n > 0 && t.States[0].Action == "<Initial predicate>" && len(t.States[0].Values) > 0:
		if target != temporal || t.States[n-1].Action == "Stuttering" || (loop > 0 && loop <= n) {
			v.Status = "TRACE"
		}
	}
	if v.Status == "FAIL" && v.Error == nil {
		v.Error = new("incomplete TLC run")
		if target != "" && exit != nil && *exit == 0 {
			v.Error = new("expected violation absent")
		}
	}
	return v, t
}

func prepare(o Options, c Case, dir string) (Result, error) {
	r := Result{Domain: o.Domain, Module: c.module(), ID: c.id(), Kind: c.Kind, Target: c.Target, Config: c.Config, Options: c.options(), Jar: jarHash, Timeout: o.Timeout, Inputs: map[string]string{}}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return r, err
	}
	files := map[string]string{c.module() + ".cfg": ""}
	for _, m := range c.Modules {
		files[filepath.Base(m)+".tla"] = "formal/" + o.Domain + "/" + m + ".tla"
	}
	for name, source := range files {
		data := []byte(c.Config)
		if o.Replay != "" {
			source = filepath.Join(o.Replay, name)
		}
		if source != "" {
			b, err := os.ReadFile(source)
			if err != nil {
				return r, err
			}
			data = b
		}
		if strings.HasSuffix(name, ".cfg") {
			r.Config = string(data)
		}
		r.Inputs[name] = hash(data)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return r, err
		}
	}
	old := o.Original
	if o.Replay != "" && (!maps.Equal(old.Inputs, r.Inputs) || !slices.Equal(old.Options, r.Options) || old.Jar != jarHash || old.Target != r.Target || old.Kind != r.Kind || old.Module != r.Module || old.Config != r.Config) {
		return r, errors.New("changed replay inputs or expectation")
	}
	return r, nil
}

func execute(o Options, c Case, dir string) (Result, error) {
	r, err := prepare(o, c, dir)
	if err != nil {
		return r, err
	}
	logPath := filepath.Join(dir, "tlc.log")
	f, err := os.Create(logPath)
	if err != nil {
		return r, err
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(o.Timeout)*time.Second)
	defer cancel()
	// TLC extracts standard modules into java.io.tmpdir. Concurrent runs must
	// not truncate or delete the other JVM's copies while the parser reads them.
	args := []string{"-Djava.io.tmpdir=.", "-XX:+UseParallelGC", "-Xmx1400m", "-cp", o.Jar, "tlc2.TLC"}
	cmd := exec.CommandContext(ctx, o.Java, append(append(args, r.Options...), r.Module)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, f, f
	runErr := cmd.Run()
	if err := f.Close(); err != nil {
		return r, err
	}
	if ctx.Err() == nil {
		if runErr != nil && cmd.ProcessState == nil {
			return r, runErr
		}
		r.Exit = new(cmd.ProcessState.ExitCode())
	}
	r.Seconds = time.Since(start).Seconds()
	data, err := os.ReadFile(logPath)
	if err != nil {
		return r, err
	}
	r.TLC, _, _ = strings.Cut(string(data), "\n")
	r.TLC = strings.TrimSpace(r.TLC)
	var trace Trace
	r.Verdict, trace = parse(string(data), r.Exit, r.Target)
	if len(trace.States) > 0 {
		path := filepath.Join(dir, "trace.json")
		if err := save(path, trace); err != nil {
			return r, err
		}
		r.TraceHash = digest(path)
	}
	if o.Replay != "" {
		var old Trace
		if err := read(filepath.Join(o.Replay, "trace.json"), &old); err != nil {
			return r, err
		}
		same := reflect.DeepEqual(trace, old) && reflect.DeepEqual(r.Error, o.Original.Error) && reflect.DeepEqual(r.Exit, o.Original.Exit)
		r.Reproduced = &same
		if !same {
			r.Status = "FAIL"
			r.Error = new("counterexample differs")
		}
	}
	return r, save(filepath.Join(dir, "result.json"), r)
}

func display[T any](p *T) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprint(*p)
}

// Each case owns its working directory. Only the caller writes the combined report.
func executeBatch(cases []Case, o Options, run func(Case) (Result, error)) ([]Result, error) {
	results := make([]Result, len(cases))
	errs := make([]error, len(cases))
	slots := make(chan struct{}, max(1, o.Jobs))
	var wg sync.WaitGroup
	order := make([]int, len(cases))
	for i := range cases {
		order[i] = i
	}
	weight := func(i int) int { return o.Layout.Costs[o.Domain+"/"+cases[i].id()] }
	slices.SortStableFunc(order, func(i, j int) int { return cmp.Compare(weight(j), weight(i)) })
	for _, i := range order {
		c := cases[i]
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			results[i], errs[i] = run(c)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}

func batch(o Options, cases []Case) (int, error) {
	rev, err := git("rev-parse", "HEAD")
	if err != nil {
		return 2, err
	}
	root := o.Output
	if root == "" {
		root, err = folder(o.Domain, "")
	}
	if err != nil {
		return 2, err
	}
	fmt.Println(root)
	report := Report{Domain: o.Domain, Operation: o.Op, Revision: rev, Started: time.Now().UTC().Format(time.RFC3339Nano), Suite: digest("formal/" + o.Domain + "/suite.yaml"), Runner: runnerHash(), Planned: len(cases), Counts: map[string]int{}}
	if o.Replay != "" {
		report.Replay = digest(filepath.Join(o.Replay, "result.json"))
	}
	summary, err := os.Create(filepath.Join(root, "summary.txt"))
	if err != nil {
		return 2, err
	}
	defer func() { _ = summary.Close() }()
	var md strings.Builder
	results, err := executeBatch(cases, o, func(c Case) (Result, error) {
		return execute(o, c, filepath.Join(root, c.id()))
	})
	if err != nil {
		return 2, err
	}
	for i, r := range results {
		c := cases[i]
		r.Path = r.ID
		report.Results = append(report.Results, r)
		report.Counts[r.Status]++
		line := fmt.Sprintln(r.ID, r.Status, display(r.Generated), display(r.Distinct), display(r.Queue))
		fmt.Print(line)
		if _, e := summary.WriteString(line); e != nil {
			return 2, e
		}
		link, target := "tlc.log", r.Target
		if r.TraceHash != "" {
			link = "trace.json"
		}
		if target == temporal {
			target += " " + c.targetName()
		}
		if r.Status == "FAIL" {
			target += " observed " + display(r.Error)
		}
		if r.Reproduced != nil && *r.Reproduced {
			target += " (reproduced)"
		}
		fmt.Fprintf(&md, "| [%s](%s/%s) | %s | %s | %s | %s | %s | %s | %.3f |\n", r.ID, r.ID, link, r.Kind, r.Status, target, display(r.Generated), display(r.Distinct), display(r.Queue), r.Seconds)
	}
	report.OK = report.Counts["FAIL"] == 0
	if err := save(filepath.Join(root, "report.json"), report); err != nil {
		return 2, err
	}
	header := fmt.Sprintf("# TLC %s / %s\n\n%s %s\n\n%v\n\n%s · [Details](report.json)\n\nPASS = completed bounded check. TRACE = expected counterexample.\n\n| Case | Kind | Result | Target | Generated | Distinct | Queue | Seconds |\n|---|---|---|---|---:|---:|---:|---:|\n", o.Domain, o.Op, rev, report.Started, report.Counts, report.Results[0].TLC)
	if err := os.WriteFile(filepath.Join(root, "report.md"), []byte(header+md.String()), 0o600); err != nil {
		return 2, err
	}
	fmt.Println(report.Counts)
	if !report.OK {
		return 1, nil
	}
	return 0, nil
}
