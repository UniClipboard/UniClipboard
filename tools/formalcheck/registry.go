package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type Registry struct {
	Shared  []string
	Domains map[string]Domain
}

type Domain struct {
	Risk, Mode, Catalog, Regression, Engines, Physical string
	Inputs, Tagged                                     []string
}

func (d Domain) suites() []string {
	return slices.DeleteFunc([]string{d.Regression, d.Engines, d.Physical}, func(s string) bool { return s == "" })
}

func registry() (Registry, error) {
	var r Registry
	data, err := os.ReadFile("formal/registry.yaml")
	if err != nil {
		return r, err
	}
	if err := decode(data, "registry", &r); err != nil {
		return r, err
	}
	for name, d := range r.Domains {
		ids := d.suites()
		slices.Sort(ids)
		if len(slices.Compact(ids)) != len(ids) || slices.Contains(ids, "tlc") {
			return r, fmt.Errorf("%s: conflicting suite names", name)
		}
		if d.Mode == "model" && digest("formal/"+name+"/matrix.yaml") != "" {
			return r, fmt.Errorf("%s: model mode would ignore matrix", name)
		}
		cases, err := suite(name)
		if err != nil {
			return r, fmt.Errorf("%s: %w", name, err)
		}
		if err := validateCoverage(d, cases); err != nil {
			return r, fmt.Errorf("%s: %w", name, err)
		}
		if d.Mode == "matrix" {
			if _, err := d.matrix(name); err != nil {
				return r, err
			}
		}
	}
	files, err := filepath.Glob("formal/*/suite.yaml")
	if err != nil {
		return r, err
	}
	for _, f := range files {
		if _, ok := r.Domains[filepath.Base(filepath.Dir(f))]; !ok {
			return r, fmt.Errorf("unregistered suite %s", f)
		}
	}
	return r, nil
}

func (d Domain) matrix(name string) (Matrix, error) {
	var m Matrix
	if err := load(name, "matrix", &m); err != nil {
		return m, err
	}
	if m.Domain != name || m.Risk != d.Risk {
		return m, fmt.Errorf("%s: registry and matrix disagree", name)
	}
	m.Config = d
	for _, row := range m.Rows {
		if (d.Engines == "" && len(row.Engines) > 0) || (d.Physical == "" && len(row.Physical) > 0) {
			return m, fmt.Errorf("%s: unmapped evidence role in %s", name, row.ID)
		}
	}
	return m, nil
}

type eventDiff struct {
	Timings                         map[string]int
	Candidate, Tree, Base, Fallback string
	Paths                           []string
}

type Selection struct {
	Domain string   `json:"domain"`
	Reason string   `json:"reason"`
	Groups []string `json:"groups"`
}

func pathMatch(path string, patterns []string) bool {
	for _, p := range patterns {
		if path == p || ((strings.HasSuffix(p, "/") || strings.HasSuffix(p, "*")) && strings.HasPrefix(path, strings.TrimSuffix(p, "*"))) {
			return true
		}
	}
	return false
}

// Shared and unclassified inputs dominate direct matches, regardless of path order.
func (r Registry) selectDomains(diff eventDiff) ([]Selection, error) {
	selected := []Selection{}
	for _, name := range slices.Sorted(maps.Keys(r.Domains)) {
		d := r.Domains[name]
		var s Suite
		if err := load(name, "suite", &s); err != nil {
			return nil, err
		}
		var m Matrix
		if d.Mode == "matrix" {
			var err error
			m, err = d.matrix(name)
			if err != nil {
				return nil, err
			}
		}
		hits, reason, all := d.matchInputs(name, s, m, r.Shared, diff)
		if reason != "" {
			groups := slices.Sorted(maps.Keys(hits))
			if all || !coveredGroups(d, s, groups) {
				groups = []string{"*"}
			}
			selected = append(selected, Selection{name, reason, groups})
		}
	}
	return selected, nil
}

func (d Domain) matchInputs(name string, s Suite, m Matrix, shared []string, diff eventDiff) (map[string]bool, string, bool) {
	hits := map[string]bool{}
	reason := diff.Fallback
	all := reason != ""
	for _, p := range diff.Paths {
		if p == "" {
			continue
		}
		if all {
			break
		}
		direct := directGroups(p, name, s, m, hits)
		match := pathMatch(p, shared) || pathMatch(p, d.Inputs) || p == m.Plan || p == d.Catalog ||
			strings.HasPrefix(p, "formal/"+name+"/") || strings.HasPrefix(p, "formal/schema/") || p == "formal/registry.yaml" || p == "formal/README.md"
		match = match || packageInput(m, p)
		if !match && !direct {
			continue
		}
		if reason == "" {
			reason = p
		}
		all = !direct || pathMatch(p, shared)
	}
	return hits, reason, all
}

// A group without its own positive and required negative controls depends
// on other groups. Keep the whole domain when that boundary is unclear.
func coveredGroups(d Domain, suite Suite, groups []string) bool {
	for _, group := range groups {
		var check, mutant bool
		for _, c := range suite.Groups[group].Cases {
			check = check || c.Kind == "check"
			mutant = mutant || c.Kind == "mutate"
		}
		if !check || d.Risk != "F1" && !mutant {
			return false
		}
	}
	return len(groups) > 0
}

func changes(base, event string) (eventDiff, error) {
	var d eventDiff
	rev, err := git("rev-parse", "HEAD")
	if err != nil {
		return d, err
	}
	if event != "" {
		if base != "" {
			return d, errors.New("choose --base or --event")
		}
		if err := read(event, &d); err != nil {
			return d, err
		}
		tree, err := git("rev-parse", "HEAD^{tree}")
		if err != nil || rev != d.Candidate || tree != d.Tree || d.Paths == nil {
			return d, errors.New("stale or incomplete event")
		}
		return d, nil
	}
	d.Candidate = rev
	if base == "" {
		d.Fallback = "full suite"
		return d, nil
	}
	d.Base, err = git("rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return fullDiff(rev, "unreadable base", err)
	}
	for _, args := range [][]string{{"diff", "--no-renames", "--name-only", "-z", d.Base, "--"}, {"ls-files", "--others", "--exclude-standard", "-z"}} {
		data, err := exec.Command("git", args...).Output()
		if err != nil {
			return fullDiff(rev, "unreadable worktree", err)
		}
		d.Paths = append(d.Paths, strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")...)
	}
	return d, nil
}

func directGroups(p, name string, s Suite, m Matrix, hits map[string]bool) bool {
	direct := false
	for group, g := range s.Groups {
		for _, module := range g.Modules {
			if p == "formal/"+name+"/"+module+".tla" {
				hits[group] = true
				direct = true
			}
		}
	}
	for _, row := range m.Rows {
		for _, ref := range append(slices.Clone(row.Implementation), row.Contract) {
			if strings.SplitN(ref, "#", 2)[0] != p {
				continue
			}
			for _, key := range slices.Concat(slices.Sorted(maps.Keys(row.Checks)), row.Mutations, row.Probes, row.Actions) {
				hits[strings.SplitN(key, "/", 2)[0]] = true
				direct = true
			}
		}
	}
	return direct
}

func packageInput(m Matrix, p string) bool {
	for _, sel := range m.Selectors {
		if strings.HasSuffix(p, ".go") && "./"+filepath.ToSlash(filepath.Dir(p)) == sel[0] {
			return true
		}
	}
	return false
}

func fullDiff(rev, reason string, err error) (eventDiff, error) {
	fmt.Fprintf(os.Stderr, "%s: %v, selecting all domains\n", reason, err)
	return eventDiff{Candidate: rev, Fallback: reason}, nil
}

func validateCoverage(d Domain, cases map[string]Case) error {
	kinds := map[string]bool{}
	for _, c := range cases {
		kinds[c.Kind] = true
	}
	if !kinds["check"] || d.Risk != "F1" && !kinds["mutate"] {
		return errors.New("missing normal check or required mutation")
	}
	return nil
}
