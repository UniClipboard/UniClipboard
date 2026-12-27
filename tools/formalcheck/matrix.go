package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Claim struct {
	ID             string              `json:"id"`
	Claim          string              `json:"claim"`
	Contract       string              `json:"contract"`
	Checks         map[string][]string `json:"checks"`
	Actions        []string            `json:"actions,omitempty"`
	Mutations      []string            `json:"mutations"`
	Probes         []string            `json:"probes"`
	Calls          []CallRule          `json:"calls"`
	Implementation []string            `json:"implementation"`
	Regression     []string            `json:"regression"`
	Engines        []string            `json:"engines"`
	Physical       []string            `json:"physical"`
	Limitation     string              `json:"limitation,omitempty"`
}

func (r Claim) selections(d Domain) map[string][]string {
	return map[string][]string{d.Regression: r.Regression, d.Engines: r.Engines, d.Physical: r.Physical}
}

type Matrix struct {
	Config    Domain              `json:"-"`
	Version   int                 `json:"version"`
	Domain    string              `json:"domain"`
	Decision  string              `json:"decision"`
	Risk      string              `json:"risk"`
	Plan      string              `json:"plan"`
	Selectors map[string][]string `json:"selectors"`
	Rows      []Claim             `json:"rows"`
}

type Property struct {
	Group string `json:"group"`
	Name  string `json:"property"`
}

type Assessment struct {
	Claim
	Declarations map[string]Declaration `json:"declarations"`
	CallChecks   []CallCheck            `json:"call_checks"`
	Selectors    map[string][]string    `json:"selectors"`
	Evidence     map[string]string      `json:"evidence"`
	Gaps         []string               `json:"gaps"`
	Targets      map[string]string      `json:"mutation_targets"`
	Missing      []Property             `json:"missing_mutations"`
	Verdict      string                 `json:"verdict"`
}

type Audit struct {
	Matrix
	Rows     []Assessment              `json:"rows"`
	Revision string                    `json:"revision"`
	Match    bool                      `json:"sources_match"`
	Counts   map[string]map[string]int `json:"counts"`
	Complete bool                      `json:"complete"`
	Gaps     []string                  `json:"gaps"`
	Inputs   []map[string]string       `json:"inputs"`
}

func inventory(m Matrix, cases map[string]Case, cat Catalog) ([]string, error) {
	data, err := os.ReadFile(m.Plan)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, hit := range regexp.MustCompile(`(?m)^\| (T\d+) `).FindAllSubmatch(data, -1) {
		ids[string(hit[1])] = true
	}
	used := map[string]bool{}
	for _, row := range m.Rows {
		if !ids[row.ID] {
			return nil, fmt.Errorf("duplicate or unknown ID %s", row.ID)
		}
		delete(ids, row.ID)
		for id := range row.Checks {
			used[id] = true
		}
		for _, id := range slices.Concat(row.Mutations, row.Probes) {
			used[id] = true
		}
		for suite, names := range row.selections(m.Config) {
			for _, name := range names {
				used[suite+"/"+name] = true
			}
		}
	}
	if len(ids) > 0 {
		return nil, fmt.Errorf("missing IDs %v", slices.Sorted(maps.Keys(ids)))
	}
	return unmapped(m, cases, cat, used), nil
}

func unmapped(m Matrix, cases map[string]Case, cat Catalog, used map[string]bool) []string {
	gaps := []string{}
	for id := range cases {
		if !used[id] {
			gaps = append(gaps, "unmapped TLC "+id)
		}
	}
	for key, want := range m.Selectors {
		suite, name, _ := strings.Cut(key, "/")
		if !slices.Equal(cat[suite][name], want) {
			gaps = append(gaps, "changed Go selector "+key)
		}
	}
	for suite, items := range cat {
		for name, sel := range items {
			key := suite + "/" + name
			if len(sel) > 0 && len(m.Selectors[key]) == 0 {
				gaps = append(gaps, "missing selector "+key)
			}
			if !used[key] {
				gaps = append(gaps, "unmapped "+key)
			}
		}
	}
	slices.Sort(gaps)
	return gaps
}

func matches(file, pattern string) bool {
	data, err := os.ReadFile(file)
	return err == nil && regexp.MustCompile(pattern).Match(data)
}

func defined(domain string, c Case, name string) bool {
	for _, m := range c.Modules {
		if matches("formal/"+domain+"/"+m+".tla", `(?m)^`+regexp.QuoteMeta(name)+`(?:\([^)]*\))?\s*==`) {
			return true
		}
	}
	return false
}

func contract(ref string) bool {
	file, anchor, _ := strings.Cut(ref, "#")
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	clean := regexp.MustCompile(`[^\w -]`)
	for _, m := range regexp.MustCompile(`(?m)^#+ (.+)$`).FindAllSubmatch(b, -1) {
		title := clean.ReplaceAllString(strings.ToLower(string(m[1])), "")
		if strings.ReplaceAll(title, " ", "-") == anchor {
			return true
		}
	}
	return false
}

type Evidence struct {
	Config     Domain
	Domain     string
	Cases      map[string]Case
	TLC, Tests map[string]string
	Catalog    Catalog
	Source     sourceIndex
	Baseline   map[string]Assessment
}

func (e Evidence) assess(r Claim) Assessment {
	a := Assessment{Claim: r, Gaps: []string{}, Targets: map[string]string{}, Evidence: map[string]string{}, Selectors: map[string][]string{}, Missing: []Property{}, Verdict: "COMPLETE"}
	gap := a.gap
	if len(r.Implementation) == 0 {
		gap("missing implementation")
	}
	if len(r.Checks) == 0 {
		gap("missing checks")
	}
	if len(r.Mutations) == 0 {
		gap("missing mutations")
	}
	if len(r.Regression) == 0 {
		gap("missing regression")
	}
	if e.Config.Physical != "" && len(r.Physical) == 0 {
		gap("missing physical")
	}
	if !contract(r.Contract) {
		gap("invalid contract")
	}
	e.checkProperties(&a)
	e.checkResults(&a)
	e.link(&a)
	return a
}

func (a *Assessment) gap(s string) {
	a.Gaps = append(a.Gaps, s)
	a.Verdict = "GAPS"
}

func (e Evidence) checkProperties(a *Assessment) {
	r, gap := a.Claim, a.gap
	pairs := map[Property]bool{}
	for id, names := range r.Checks {
		c := e.Cases[id]
		if c.Kind != "check" {
			gap("invalid check " + id)
			continue
		}
		for _, name := range names {
			if !slices.Contains(c.properties(), name) || !defined(e.Domain, c, name) {
				gap("unchecked " + id + ":" + name)
				continue
			}
			pairs[Property{c.Group, name}] = true
		}
	}
	for _, action := range r.Actions {
		id, name, _ := strings.Cut(action, ":")
		if !defined(e.Domain, e.Cases[id], name) {
			gap("unknown action " + action)
		}
	}
	targeted := map[Property]bool{}
	for _, id := range r.Mutations {
		c := e.Cases[id]
		p := Property{c.Group, c.targetName()}
		switch {
		case c.Kind != "mutate":
			gap("wrong case kind " + id)
		case !pairs[p]:
			gap("unmatched mutation " + id)
		default:
			targeted[p] = true
			a.Targets[id] = p.Name
		}
	}
	for _, id := range r.Probes {
		if e.Cases[id].Kind != "probe" {
			gap("wrong case kind " + id)
		}
	}
	for p := range pairs {
		if !targeted[p] {
			a.Missing = append(a.Missing, p)
		}
	}
	slices.SortFunc(a.Missing, func(x, y Property) int { return strings.Compare(x.Group+":"+x.Name, y.Group+":"+y.Name) })
	for _, p := range a.Missing {
		gap("no direct mutant " + p.Group + ":" + p.Name)
	}
}

func (e Evidence) checkResults(a *Assessment) {
	r, gap := a.Claim, a.gap
	for _, id := range slices.Concat(slices.Sorted(maps.Keys(r.Checks)), r.Mutations, r.Probes) {
		status := e.TLC[id]
		if status == "" {
			status = "NOT_RUN"
		}
		a.Evidence[id] = status
		if status == "OUT_OF_SCOPE" {
			if a.Verdict == "COMPLETE" {
				a.Verdict = "PARTIAL"
			}
			continue
		}
		want := "TRACE"
		if _, ok := r.Checks[id]; ok {
			want = "PASS"
		}
		if status != want {
			gap(id + " " + status)
		}
	}
	selections := r.selections(e.Config)
	for _, suite := range e.Config.suites() {
		for _, name := range selections[suite] {
			key := suite + "/" + name
			status := e.Tests[key]
			if status == "" {
				status = "NOT_RUN"
			}
			if sel, ok := e.Catalog[suite][name]; !ok {
				status = "UNKNOWN"
			} else if len(sel) > 0 {
				a.Selectors[key] = sel
				if _, issue := e.Source.test(sel); issue != "" {
					status = issue
				}
			}
			a.Evidence[key] = status
			if status != "PASS" {
				gap(key + " " + status)
			}
		}
	}
}

func (a Audit) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s · %s\n\n%s\n\nEvidence coverage only. Independent review remains a separate gate.\n\n", a.Decision, a.Domain, a.Revision)
	for _, key := range slices.Sorted(maps.Keys(a.Counts)) {
		fmt.Fprintf(&b, "- %s %v\n", key, a.Counts[key])
	}
	b.WriteString("\n| ID | Claim | Gaps |\n|---|---|---|\n")
	for _, r := range a.Rows {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", r.ID, r.Claim.Claim, strings.Join(r.Gaps, ", "))
	}
	fmt.Fprintf(&b, "\n%s\n\n[Details](matrix.json)\n", strings.Join(a.Gaps, "\n"))
	for _, r := range a.Rows {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n\n- Contract %s\n- Go %s\n", r.ID, r.Limitation, r.Contract, strings.Join(r.Implementation, ", "))
		for _, key := range slices.Sorted(maps.Keys(r.Declarations)) {
			d := r.Declarations[key]
			fmt.Fprintf(&b, "- `%s` → `%s:%d` · `%s %s`\n", key, d.File, d.Line, d.Symbol, d.Signature)
		}
		for _, link := range r.CallChecks {
			fmt.Fprintf(&b, "- %s → %s (%s, lines %v)", link.From, link.To, link.Status, link.Lines)
			if link.Before != "" {
				fmt.Fprintf(&b, " before %s(%q) at %v", link.Before, link.FirstArg, link.BeforeLines)
			}
			b.WriteByte('\n')
		}
		for _, key := range slices.Sorted(maps.Keys(r.Evidence)) {
			detail := r.Targets[key] + strings.Join(r.Selectors[key], " ") + strings.Join(r.Checks[key], ", ")
			fmt.Fprintf(&b, "- %s (%s) %s\n", key, r.Evidence[key], detail)
		}
	}
	return b.String()
}

func (a *Audit) countEvidence(layout schedule, ev Evidence) {
	// A manual matrix has no layout. Missing evidence must remain NOT_RUN.
	for id, status := range ev.TLC {
		if layout.Assignment != nil && status == "NOT_RUN" && layout.Assignment[ev.Domain+"/"+id] == "" {
			ev.TLC[id] = "OUT_OF_SCOPE"
			a.Complete = false
		}
	}
	for _, s := range ev.TLC {
		a.Counts["tlc"][s]++
	}
	for suite, items := range ev.Catalog {
		a.Counts[suite] = map[string]int{}
		for name := range items {
			status := ev.Tests[suite+"/"+name]
			if status == "" {
				status = "NOT_RUN"
			}
			a.Counts[suite][status]++
		}
	}
}

func matrix(o Options, cases map[string]Case) (int, error) {
	if o.Snapshot {
		if o.Baseline != "" || len(o.E2E) > 0 || o.Sources != "" || o.TLC != "" {
			return 2, errors.New("snapshot must precede verification")
		}
		return 0, snapshot(o.Domain)
	}
	m, err := o.Config.matrix(o.Domain)
	if err != nil {
		return 2, err
	}
	cat, err := catalog(m)
	if err != nil {
		return 2, err
	}
	gaps, err := inventory(m, cases, cat)
	if err != nil {
		return 2, err
	}
	rev, err := git("rev-parse", "HEAD")
	if err != nil {
		return 2, err
	}
	tlc, err := tlcResults(o, cases, rev)
	if err != nil {
		return 2, err
	}
	tests, match, err := receipts(o, cat, rev)
	if err != nil {
		return 2, err
	}
	source, err := loadSource(m, nil)
	if err != nil {
		return 2, err
	}
	gaps = append(gaps, source.problems...)
	baseline, err := loadBaseline(o, m.Decision)
	if err != nil {
		return 2, err
	}
	maps.Copy(tests, o.GoTests)
	ev := Evidence{o.Config, o.Domain, cases, tlc, tests, cat, source, baseline}
	a := Audit{Matrix: m, Revision: rev, Match: match, Gaps: gaps, Complete: len(gaps) == 0, Counts: map[string]map[string]int{"tlc": {}}}
	a.countEvidence(o.Layout, ev)
	for _, r := range m.Rows {
		result := ev.assess(r)
		a.Rows = append(a.Rows, result)
		a.Complete = a.Complete && len(result.Gaps) == 0
	}
	src := "formal/" + o.Domain + "/"
	for _, path := range append([]string{"formal/registry.yaml", "formal/schema/registry.schema.json", o.Config.Catalog, src + "matrix.yaml", src + "suite.yaml", "formal/schema/suite.schema.json", "formal/schema/matrix.schema.json", "tools/formalcheck/matrix.go", "tools/formalcheck/evidence.go", "tools/formalcheck/source.go", o.Baseline, m.Plan, o.TLC, o.Sources}, o.E2E...) {
		if path != "" {
			a.Inputs = append(a.Inputs, map[string]string{"file": filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path), "sha256": digest(path)})
		}
	}
	root := o.Output
	if root == "" {
		root, err = folder(o.Domain, "matrix-")
	}
	if err != nil {
		return 2, err
	}
	if err := save(filepath.Join(root, "matrix.json"), a); err != nil {
		return 2, err
	}
	if err := os.WriteFile(filepath.Join(root, "matrix.md"), []byte(a.markdown()), 0o600); err != nil {
		return 2, err
	}
	fmt.Println(root)
	fmt.Println(a.Counts)
	if !a.Complete {
		fmt.Println("GAPS")
		return 1, nil
	}
	fmt.Println("COMPLETE")
	return 0, nil
}
