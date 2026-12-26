package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const protocol = "invite-protocol"
const engines = "invite-engines"
const physical = "lan-invite"
const domain = "lan-invite"
const end = "4 states generated, 3 distinct states found, 0 states left on queue.\nFinished in 1s\n"
const success = "Model checking completed. No error has been found.\n" + end
const states = "State 1: <Initial predicate>\n/\\ x = 0\nState 2: <Send>\n/\\ x = 1\n"

func TestCompletion(t *testing.T) {
	for _, tc := range []struct {
		log  string
		code *int
		want string
	}{
		{success, new(0), "PASS"}, {success, nil, "FAIL"}, {success, new(1), "FAIL"},
		{strings.Split(success, "Finished")[0], new(0), "FAIL"},
		{strings.ReplaceAll(success, "0 states left", "10 states left"), new(0), "FAIL"},
		{"Error: failed\n" + success, new(0), "FAIL"},
	} {
		if v, _ := parse(tc.log, tc.code, ""); v.Status != tc.want {
			t.Errorf("wrong verdict %+v", v)
		}
	}
}

func TestExpectedViolation(t *testing.T) {
	const target = "Invariant Safe is violated"
	const fault = "Error: " + target + ".\n" + states + end
	for _, tc := range []struct {
		log  string
		code int
		want string
	}{
		{fault, 12, "TRACE"}, {fault, 13, "FAIL"}, {success, 0, "FAIL"},
		{strings.ReplaceAll(fault, "Safe", "Other"), 12, "FAIL"},
		{strings.ReplaceAll(fault, states, ""), 12, "FAIL"},
		{strings.ReplaceAll(fault, "State 2", "State 3"), 12, "FAIL"},
	} {
		if v, _ := parse(tc.log, &tc.code, target); v.Status != tc.want {
			t.Errorf("wrong verdict %+v", v)
		}
	}
}

func TestTemporalLoop(t *testing.T) {
	for suffix, want := range map[string]string{"": "FAIL", "Back to state 4: <Retry>": "FAIL", "Back to state 1: <Retry>": "TRACE", "State 3: Stuttering": "TRACE"} {
		v, tr := parse("Error: "+temporal+".\n"+states+suffix+"\n"+end, new(13), temporal)
		if v.Status != want || tr.States[1].Values[0] != "/\\ x = 1" {
			t.Errorf("wrong temporal trace %q", suffix)
		}
	}
}

func workspace(t *testing.T) {
	t.Helper()
	t.Chdir("../..")
}

func TestStrictYAML(t *testing.T) {
	workspace(t)
	for _, kind := range []string{"suite", "matrix"} {
		b, err := os.ReadFile("formal/lan-invite/" + kind + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		invalid := []string{"unknown: true\n" + text, "version: 1\n" + text, text + "\n---\n{}\n", strings.Replace(text, "version: 1", "version: '1'", 1)}
		if kind == "suite" {
			invalid = append(invalid, strings.Replace(text, "kind: check", "kind: mutate", 1), strings.Replace(text, "allow_terminal: false", "allow_terminal: 'false'", 1), strings.Replace(text, "LanInvite", "../LanInvite", 1))
		} else {
			invalid = append(invalid, strings.Replace(text, "claim:", "cliam:", 1), strings.Replace(text, "T01", "1", 1))
		}
		for i, bad := range invalid {
			var dest any
			if decode([]byte(bad), kind, &dest) == nil {
				t.Errorf("%s invalid variant %d accepted", kind, i)
			}
		}
	}
}

func TestLANInventory(t *testing.T) {
	workspace(t)
	cases, err := suite(domain)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, c := range cases {
		counts[c.Kind]++
	}
	if counts["check"] != 21 || counts["mutate"] != 83 || counts["probe"] != 26 {
		t.Fatal(counts)
	}
	if code, err := run([]string{"check", domain, "--case", "lifecycle/noTimer"}); code != 2 || err == nil {
		t.Fatal("empty selection accepted")
	}
}

func TestReplayInputs(t *testing.T) {
	workspace(t)
	cases, err := suite(domain)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := cases["lifecycle/noTimer"]
	o := Options{Domain: domain}
	r, err := prepare(o, c, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Options, []string{"-workers", "1", "-seed", "1", "-fp", "0", "-lncheck", "final", "-deadlock"}) {
		t.Fatal(r.Options)
	}
	o.Original, o.Replay = r, dir
	if _, err = prepare(o, c, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Lifecycle.cfg"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = prepare(o, c, t.TempDir()); err == nil {
		t.Fatal("accepted changed inputs")
	}
	r.TraceHash = "altered"
	if err := save(filepath.Join(dir, "result.json"), r); err != nil {
		t.Fatal(err)
	}
	if _, err = run([]string{"replay", dir}); err == nil || !strings.Contains(err.Error(), "counterexample") {
		t.Fatal(err)
	}
}

func TestMatrixInventory(t *testing.T) {
	workspace(t)
	var m Matrix
	if err := load(domain, "matrix", &m); err != nil {
		t.Fatal(err)
	}
	cases, err := suite(domain)
	if err != nil {
		t.Fatal(err)
	}
	m.Config = Domain{Regression: protocol, Engines: engines, Physical: physical}
	cat := Catalog{protocol: {}, engines: {}, physical: {}}
	for key, sel := range m.Selectors {
		s, name, _ := strings.Cut(key, "/")
		cat[s][name] = sel
	}
	for _, r := range m.Rows {
		for _, name := range r.Physical {
			cat[physical][name] = nil
		}
	}
	if len(m.Rows) != 11 || len(cat[physical]) != 25 || len(m.Selectors) != 23 {
		t.Fatal("missing coverage")
	}
	if gaps, err := inventory(m, cases, cat); err != nil || len(gaps) > 0 {
		t.Fatal(gaps, err)
	}
	m.Selectors["invite-protocol/store"] = []string{"./internal/store", "TestOther"}
	if gaps, _ := inventory(m, cases, cat); !slices.Contains(gaps, "changed Go selector invite-protocol/store") {
		t.Fatal(gaps)
	}
	m.Rows = m.Rows[:10]
	if _, err = inventory(m, cases, cat); err == nil {
		t.Fatal("missing guarantee accepted")
	}
}

func TestMissingEvidence(t *testing.T) {
	workspace(t)
	cases, err := suite(domain)
	if err != nil {
		t.Fatal(err)
	}
	e := Evidence{Cases: cases, Domain: domain}
	a := e.assess(Claim{Actions: []string{"basic/safety:Propose"}})
	if !slices.Contains(a.Gaps, "missing checks") || !slices.Contains(a.Gaps, "missing mutations") {
		t.Fatal(a.Gaps)
	}
	a = e.assess(Claim{Checks: map[string][]string{"lifecycle/safety": {"PublishAfterWrite", "Recovered"}}, Mutations: []string{"lifecycle/spin", "lifecycle/fullWitness"}, Implementation: []string{"absent.go#Gone"}})
	for _, gap := range []string{"missing Go symbol absent.go#Gone", "unchecked lifecycle/safety:Recovered", "unmatched mutation lifecycle/spin", "wrong case kind lifecycle/fullWitness", "no direct mutant lifecycle:PublishAfterWrite"} {
		if !slices.Contains(a.Gaps, gap) {
			t.Error(gap, a.Gaps)
		}
	}
}

func TestStaleAndDuplicate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "result.json")
	if err := save(p, Report{Revision: "old"}); err != nil {
		t.Fatal(err)
	}
	res, err := tlcResults(Options{TLC: p}, map[string]Case{"test": {}}, "new")
	if err != nil || res["test"] != "STALE" {
		t.Fatal(res, err)
	}
	workspace(t)
	if err := save(p, Receipt{Suite: protocol, Selected: []string{"hello"}, Status: "FAIL"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = receipts(Options{E2E: []string{p, p}}, Catalog{protocol: {"hello": nil}}, "new"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatal(err)
	}
}

func TestSelectedChild(t *testing.T) {
	workspace(t)
	path := filepath.Join(t.TempDir(), "result.json")
	sh := digest("e2e/invitations.py")
	if sh == "" {
		t.Fatal("missing catalog")
	}
	for _, child := range []string{"sealed", "grant"} {
		r := Receipt{Suite: protocol, Observations: map[string]json.RawMessage{
			"selection_sha256": json.RawMessage(`"` + sh + `"`),
			"workers":          json.RawMessage(`{"passed":["TestInviteProcesses","TestInviteProcesses/` + child + `"]}`),
		}}
		if err := save(path, map[string]any{"suite": r.Suite, "selected": []string{"sealed"}, "observations": r.Observations}); err != nil {
			t.Fatal(err)
		}
		if observed(path, Domain{Catalog: "e2e/invitations.py"}) != (child == "sealed") {
			t.Error(child)
		}
	}
}

func TestPartitionCoverage(t *testing.T) {
	workspace(t)
	cases, err := suite(domain)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var engines, protocols []string
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	layout, err := r.layout([]Selection{{Domain: domain, Groups: []string{"*"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range layout.Parts {
		for id := range layout.subset(domain, cases, part) {
			if seen[id] {
				t.Fatalf("duplicate case %s", id)
			}
			seen[id] = true
		}
		engines = append(engines, regressionNames(names, true, part)...)
		protocols = append(protocols, regressionNames(names, false, part)...)
	}
	slices.Sort(engines)
	if len(seen) != len(cases) || !slices.Equal(names, engines) || !slices.Equal(names, protocols) {
		t.Fatal(len(seen), engines, protocols)
	}
}

func TestJoinRejectsIncompleteEvidence(t *testing.T) {
	workspace(t)
	root := t.TempDir()
	dir := filepath.Join(root, "tlc-0", domain, "tlc")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	o := Options{Domain: domain, Output: t.TempDir(), Layout: balance(map[string]int{domain + "/one": 1})}
	cases := map[string]Case{"one": {Name: "one"}}
	if err := collect(&o, cases, root, "rev", new(Report)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	shard := Report{Domain: domain, Revision: "rev", Suite: digest("formal/" + domain + "/suite.yaml"), Runner: runnerHash(), Planned: 1, OK: true, Results: []Result{{ID: "one", Status: "TRACE"}}}
	if err := save(filepath.Join(dir, "report.json"), shard); err != nil {
		t.Fatal(err)
	}
	if err := collect(&o, cases, root, "rev", new(Report)); !os.IsNotExist(err) || !strings.Contains(err.Error(), "replays") {
		t.Fatal(err)
	}
}

func TestBatchOrder(t *testing.T) {
	done := make(chan struct{})
	results, err := executeBatch([]Case{{Name: "a"}, {Name: "b"}}, Options{Jobs: 2}, func(c Case) (Result, error) {
		if c.Name == "a" {
			<-done
		} else {
			close(done)
		}
		return Result{ID: c.Name}, nil
	})
	if err != nil || results[0].ID != "a" || results[1].ID != "b" {
		t.Fatal(results, err)
	}
}
