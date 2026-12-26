package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

func verifyCase(dir string, c Case, r Result, domain string) string {
	if r.Status == "FAIL" {
		return "FAIL"
	}
	var record Result
	if read(filepath.Join(dir, "result.json"), &record) != nil {
		return "INVALID"
	}
	if r.Path != c.id() {
		return "INVALID"
	}
	r.Path = ""
	if !reflect.DeepEqual(record, r) || r.Domain != domain || r.Config != c.Config || r.Kind != c.Kind || r.Module != c.module() || r.Target != c.Target || r.Jar != jarHash || !slices.Equal(r.Options, c.options()) {
		return "STALE"
	}
	files := map[string]string{c.module() + ".cfg": hash([]byte(c.Config))}
	for _, m := range c.Modules {
		files[filepath.Base(m)+".tla"] = digest("formal/" + domain + "/" + m + ".tla")
	}
	if !maps.Equal(files, r.Inputs) {
		return "STALE"
	}
	for name, h := range files {
		if h == "" || digest(filepath.Join(dir, name)) != h {
			return "STALE"
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "tlc.log"))
	if err != nil {
		return "INVALID"
	}
	verdict, trace := parse(string(b), r.Exit, r.Target)
	if !reflect.DeepEqual(verdict, r.Verdict) {
		return "INVALID"
	}
	if c.Target != "" {
		var saved Trace
		path := filepath.Join(dir, "trace.json")
		if r.TraceHash == "" || digest(path) != r.TraceHash || read(path, &saved) != nil || !reflect.DeepEqual(trace, saved) {
			return "INVALID"
		}
	}
	return verdict.Status
}

func tlcResults(o Options, cases map[string]Case, rev string) (map[string]string, error) {
	results := map[string]string{}
	for id := range cases {
		results[id] = "NOT_RUN"
	}
	if o.TLC == "" {
		return results, nil
	}
	var report Report
	if err := read(o.TLC, &report); err != nil {
		return nil, err
	}
	if report.Domain != o.Domain || report.Revision != rev || report.Runner != runnerHash() || report.Suite != digest("formal/"+o.Domain+"/suite.yaml") {
		for id := range results {
			results[id] = "STALE"
		}
		return results, nil
	}
	if len(report.Results) != report.Planned {
		return nil, errors.New("incomplete TLC report")
	}
	for _, r := range report.Results {
		if results[r.ID] != "NOT_RUN" {
			return nil, fmt.Errorf("duplicate or unknown case %s", r.ID)
		}
		results[r.ID] = verifyCase(filepath.Join(filepath.Dir(o.TLC), r.ID), cases[r.ID], r, o.Domain)
	}
	return results, nil
}

func sources() (map[string]string, error) {
	paths := map[string]string{}
	for _, args := range [][]string{{"diff", "--name-only", "-z", "--no-renames", "HEAD", "--"}, {"ls-files", "-z", "--others", "--exclude-standard", "--"}} {
		raw, err := git(append(args, "*.go", "go.mod", "go.sum", "e2e/*.py")...)
		if err != nil {
			return nil, err
		}
		for p := range strings.SplitSeq(raw, "\x00") {
			if p != "" {
				paths[p] = digest(p)
			}
		}
	}
	return paths, nil
}

func snapshot(domain string) error {
	current, err := sources()
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, p := range slices.Sorted(maps.Keys(current)) {
		if current[p] == "" || strings.ContainsAny(p, "\r\n") {
			return fmt.Errorf("cannot snapshot %q", p)
		}
		fmt.Fprintf(&b, "%s  %s\n", current[p], p)
	}
	dir, err := folder(domain, "sources-")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "sources.sha256")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

func matchSources(path string, physical bool) (bool, float64, error) {
	current, err := sources()
	if err != nil {
		return false, 0, err
	}
	saved := map[string]string{}
	var modified float64
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return false, 0, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return false, 0, err
		}
		modified = float64(info.ModTime().UnixNano()) / 1e9
		for line := range strings.SplitSeq(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			if line == "" {
				continue
			}
			h, p, ok := strings.Cut(line, "  ")
			if !ok || len(h) != 64 || saved[p] != "" {
				return false, 0, errors.New("invalid source manifest")
			}
			if strings.HasSuffix(p, ".go") || p == "go.mod" || p == "go.sum" || strings.HasPrefix(p, "e2e/") && strings.HasSuffix(p, ".py") {
				saved[p] = h
			}
		}
	}
	if !physical {
		unused := func(p, _ string) bool {
			return strings.HasPrefix(p, "e2e/mobile-to-desktop/") || strings.HasPrefix(p, "e2e/test_")
		}
		maps.DeleteFunc(current, unused)
		maps.DeleteFunc(saved, unused)
	}
	return maps.Equal(current, saved), modified, nil
}

type Catalog map[string]map[string][]string

const (
	protocol = "invite-protocol"
	engines  = "invite-engines"
	physical = "lan-invite"
)

var suites = []string{protocol, engines, physical}

// The E2E owner exports selectors without opening a lab or running tests.
func invitationCatalog() (Catalog, error) {
	py, err := exec.LookPath("python")
	if err != nil {
		py = "python3"
	}
	data, err := exec.Command(py, "-B", "e2e/invitations.py").Output()
	if err != nil {
		return nil, fmt.Errorf("E2E catalog: %w", err)
	}
	var cat Catalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return nil, err
	}
	for _, s := range suites {
		if len(cat[s]) == 0 {
			return nil, fmt.Errorf("missing suite %s", s)
		}
	}
	return cat, nil
}

type Receipt struct {
	Suite, Status, Revision string
	Dirty                   *bool
	Started                 float64
	Selected                []string
	Scratch                 bool   `json:"scratch_removed"`
	Entry                   string `json:"entry_sha256"`
	Runner                  string `json:"runner_sha256"`
	Scenarios               string `json:"scenarios_sha256"`
	Observations            map[string]json.RawMessage
}

func exactlyOnce(names []string, name string) bool {
	i := slices.Index(names, name)
	return i >= 0 && !slices.Contains(names[i+1:], name)
}

func faultObserved(dir, name string) bool {
	if strings.HasPrefix(name, "restore-") {
		var got map[string]any
		want := map[string]any{"deleted_dials": name == "restore-low" || name == "restore-wake" || name == "restore-peer", "restarted": name == "restore-restart" || name == "restore-peer", "declined_retained": true, "reauthorized": true}
		return read(filepath.Join(dir, name+".json"), &got) == nil && reflect.DeepEqual(got, want)
	}
	var fault struct {
		Wake                 *int `json:"wake_ms"`
		Initiator, Responder []string
	}
	if read(filepath.Join(dir, "fault-"+name+".json"), &fault) != nil || fault.Wake == nil {
		return false
	}
	if name == "drop-proofs" && *fault.Wake < 15000 || name != "drop-proofs" && *fault.Wake != 0 {
		return false
	}
	for _, role := range [][]string{fault.Initiator, fault.Responder} {
		if !exactlyOnce(role, "review") || !exactlyOnce(role, "allow") {
			return false
		}
	}
	return true
}
func engineObserved(dir, name string) bool {
	if !faultObserved(dir, name) {
		return false
	}
	var got map[string]any
	want := map[string]any{"restored": false, "lan_only": true, "acknowledged": true, "matching_receipts": float64(1), "revoked": true}
	return read(filepath.Join(dir, "auto-"+name+".json"), &got) == nil && reflect.DeepEqual(got, want)
}

func observed(dir, name string, r Receipt, selector []string) bool {
	obs := r.Observations
	if r.Suite == physical {
		var stored, reported map[string]any
		raw, err := json.Marshal(obs)
		if err != nil || len(r.Selected) != 1 || read(filepath.Join(dir, "observations.json"), &stored) != nil || json.Unmarshal(raw, &reported) != nil || !reflect.DeepEqual(stored, reported) {
			return false
		}
		var drivers map[string]string
		if json.Unmarshal(obs["drivers"], &drivers) != nil {
			return false
		}
		for _, p := range []string{"invite_driver.py", "lan_invite.py", "lan_paste.py"} {
			if drivers[p] == "" || drivers[p] != digest("e2e/mobile-to-desktop/"+p) {
				return false
			}
		}
		return true
	}
	var selection string
	if len(selector) != 2 || json.Unmarshal(obs["selection_sha256"], &selection) != nil || selection == "" || selection != digest("e2e/invitations.py") {
		return false
	}
	test := selector[1]
	parent, _, child := strings.Cut(test, "/")
	if r.Suite == protocol {
		key := name
		if child {
			key = "workers"
		}
		if json.Unmarshal(obs[key], &obs) != nil {
			return false
		}
	} else if !engineObserved(dir, name) {
		return false
	}
	var passed []string
	return json.Unmarshal(obs["passed"], &passed) == nil && exactlyOnce(passed, test) && exactlyOnce(passed, parent)
}

func receipts(o Options, cat Catalog, rev string) (map[string]string, bool, error) {
	reports := make([]Receipt, len(o.E2E))
	native := false
	for i, p := range o.E2E {
		if err := read(p, &reports[i]); err != nil {
			return nil, false, err
		}
		native = native || reports[i].Suite == physical
	}
	match, mtime, err := matchSources(o.Sources, native)
	if err != nil {
		return nil, false, err
	}
	out := map[string]string{}
	for i, r := range reports {
		if len(r.Selected) == 0 {
			return nil, false, errors.New("empty E2E selection")
		}
		for _, name := range r.Selected {
			selector, ok := cat[r.Suite][name]
			key := r.Suite + "/" + name
			if !ok || out[key] != "" {
				return nil, false, fmt.Errorf("unknown or duplicate selection %s", key)
			}
			status := r.Status
			switch status {
			case "FAIL", "NOT_RUN":
			case "PASS":
				if !match || !r.Scratch || r.Revision != rev || r.Dirty == nil || (*r.Dirty && (mtime == 0 || mtime > r.Started)) || r.Entry != digest("e2e/run.py") || r.Runner != digest("e2e/runner.py") || r.Scenarios != digest("e2e/scenarios.py") {
					status = "STALE"
				} else if !observed(filepath.Dir(o.E2E[i]), name, r, selector) {
					status = "INVALID"
				}
			default:
				status = "INVALID"
			}
			out[key] = status
		}
	}
	return out, match, nil
}
