package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestBalancedColdAndGrowingSuites(t *testing.T) {
	// Equal ID order on a round-robin plan would put both costly cases on one runner.
	costs := map[string]int{"a": 80_000, "b": 10_000, "c": 80_000, "d": 10_000}
	s := balance(costs)
	if !slices.Equal(s.Loads, []int{90_000, 90_000}) || s.Assignment["a"] == s.Assignment["c"] {
		t.Fatal(s)
	}
	if !maps.Equal(s.Assignment, balance(costs).Assignment) {
		t.Fatal("unstable partitioning")
	}
	for i := range 2000 {
		costs[fmt.Sprint(i)] = 6000
	}
	s = balance(costs)
	if len(s.Parts) != maxModelParts || len(s.Assignment) != len(costs) {
		t.Fatal(s.Loads)
	}
	if len(balance(nil).Parts) != 0 {
		t.Fatal("empty plan dispatched work")
	}
}

func TestAffectedLayout(t *testing.T) {
	workspace(t)
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	all, err := suite(domain)
	if err != nil {
		t.Fatal(err)
	}
	const recovery = "formal/lan-invite/recovery/Recovery.tla"
	const packaging = "e2e/packaging/windows-lifecycle.ps1"
	for _, tc := range []struct{ paths, groups []string }{
		{[]string{recovery}, []string{"lifecycle", "recovery"}},
		{[]string{packaging, recovery}, []string{"lifecycle", "recovery"}},
		{[]string{recovery, packaging}, []string{"lifecycle", "recovery"}},
		{[]string{packaging, "internal/wire/invite.go"}, []string{"basic", "distributed", "negotiation", "pending"}},
		{[]string{packaging, "e2e/runner.py"}, nil},
		{[]string{"e2e/invitations.py", packaging}, nil},
		{[]string{recovery, "formal/lan-invite/LanInvite.tla"}, []string{"basic", "lifecycle", "recovery"}},
		{[]string{recovery, "go.sum"}, nil},
		{[]string{"formal/lan-invite/matrix.yaml", recovery}, nil},
		{[]string{"formal/lan-invite/new.tla"}, nil},
	} {
		selected, err := r.selectDomains(eventDiff{Paths: tc.paths})
		if err != nil {
			t.Fatal(err)
		}
		for _, times := range []map[string]int{nil, {}, {"bogus": 100_000, domain + "/basic/safety": -5}} {
			layout, err := r.layout(selected, times)
			if err != nil {
				t.Fatal(err)
			}
			subset := layout.subset(domain, all, "")
			for id, c := range all {
				_, ok := subset[id]
				if ok != (tc.groups == nil || slices.Contains(tc.groups, c.Group)) {
					t.Fatalf("%v: wrong coverage for %s", tc.paths, id)
				}
			}
			if !slices.Contains(layout.Parts, "protocol") {
				t.Fatal("regression omitted")
			}
			t.Log(tc.paths, len(subset), layout.Loads)
		}
	}
}

func TestDirectClaimIncludesWitnesses(t *testing.T) {
	m := Matrix{Rows: []Claim{{Implementation: []string{"impl.go#Commit"}, Checks: map[string][]string{"a/safe": {"Safe"}}, Probes: []string{"b/reachable"}, Mutations: []string{"c/bad"}, Actions: []string{"d/send:Send"}}}}
	hits := map[string]bool{}
	if !directGroups("impl.go", "test", Suite{}, m, hits) || strings.Join(slices.Sorted(maps.Keys(hits)), ",") != "a,b,c,d" {
		t.Fatal(hits)
	}
}

func TestScopedEvidenceStillBlocksMissingSelectedCase(t *testing.T) {
	a := Assessment{Evidence: map[string]string{}, Verdict: "COMPLETE",
		Checks: map[string][]string{"one/check": nil, "two/check": nil}}
	e := Evidence{TLC: map[string]string{"one/check": "OUT_OF_SCOPE", "two/check": "PASS"}}
	e.checkResults(&a)
	if len(a.Gaps) != 0 || a.Verdict != "PARTIAL" {
		t.Fatal(a)
	}
	delete(e.TLC, "two/check")
	e.checkResults(&a)
	if !slices.Equal(a.Gaps, []string{"two/check NOT_RUN"}) {
		t.Fatal(a.Gaps)
	}
}

func TestLongestSearchStartsFirst(t *testing.T) {
	o := Options{Domain: "d", Jobs: 1, Layout: balance(map[string]int{"d/g/short": 20, "d/g/long": 200})}
	var order []string
	results, err := executeBatch([]Case{{Group: "g", Name: "short"}, {Group: "g", Name: "long"}}, o, func(c Case) (Result, error) {
		order = append(order, c.Name)
		return Result{ID: c.Name}, nil
	})
	if err != nil || !slices.Equal(order, []string{"long", "short"}) || results[0].ID != "short" {
		t.Fatal(order, err)
	}
}
