package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

// A declaration is pinned by source file and receiver, never by line number.
type Declaration struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Symbol    string `json:"symbol"`
	Signature string `json:"signature"`
	Digest    string `json:"sha256"`
	Tagged    bool   `json:"unic_e2e,omitempty"`
}

type CallRule struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Before   string `json:"before,omitempty"`
	FirstArg string `json:"first_arg,omitempty"`
}

type CallCheck struct {
	CallRule
	Status      string `json:"status"`
	Lines       []int  `json:"lines,omitempty"`
	BeforeLines []int  `json:"before_lines,omitempty"`
}

type declaration struct {
	Declaration
	fn   *types.Func
	node *ast.FuncDecl
	info *types.Info
	set  *token.FileSet
}

type sourceIndex struct {
	// Multiple hits must be reported, not resolved by directory traversal order.
	byName   map[string][]*declaration
	problems []string
}

func symbol(fn *types.Func) string {
	recv := fn.Signature().Recv()
	if recv == nil {
		return fn.Name()
	}
	name := types.TypeString(recv.Type(), func(*types.Package) string { return "" })
	if strings.HasPrefix(name, "*") {
		name = "(" + name + ")"
	}
	return name + "." + fn.Name()
}

func describe(file string, decl *ast.FuncDecl, p *packages.Package, tagged bool) (*declaration, error) {
	fn, ok := p.TypesInfo.Defs[decl.Name].(*types.Func)
	if !ok || decl.Body == nil {
		return nil, nil
	}
	// Printing the AST with a fresh file set drops formatting and comments.
	copyDecl := *decl
	copyDecl.Doc = nil
	var buf bytes.Buffer
	if err := format.Node(&buf, token.NewFileSet(), &copyDecl); err != nil {
		return nil, err
	}
	d := Declaration{File: file, Line: p.Fset.PositionFor(decl.Pos(), false).Line, Symbol: symbol(fn),
		Signature: fn.Signature().String(), Digest: hash(buf.Bytes()), Tagged: tagged}
	return &declaration{d, fn, decl, p.TypesInfo, p.Fset}, nil
}

func testKey(pkg, name string, tagged bool) string {
	return fmt.Sprintf("%s#%s:%t", filepath.ToSlash(filepath.Clean(pkg)), name, tagged)
}

// Match the existing E2E owner's two build configurations.
func taggedTest(sel []string) bool {
	return strings.HasPrefix(sel[1], "TestInviteProcesses/") || strings.HasPrefix(sel[1], "TestInviteFaultEndToEnd/")
}

func sourceTargets(m Matrix, tagged bool) (map[string]bool, map[string]bool) {
	wanted, dirs := map[string]bool{}, map[string]bool{}
	if !tagged {
		for _, r := range m.Rows {
			for _, ref := range r.Implementation {
				file, name, _ := strings.Cut(ref, "#")
				dirs["./"+filepath.ToSlash(filepath.Dir(file))] = true
				wanted[file+"#"+bareName(name)] = true
			}
		}
	}
	for _, sel := range m.Selectors {
		if taggedTest(sel) == tagged {
			dirs[sel[0]] = true
			parent, _, _ := strings.Cut(sel[1], "/")
			wanted[testKey(sel[0], parent, tagged)] = true
		}
	}
	return wanted, dirs
}

func loadSource(m Matrix, overlay map[string][]byte) (sourceIndex, error) {
	idx := sourceIndex{byName: map[string][]*declaration{}}
	root, err := os.Getwd()
	if err != nil {
		return idx, err
	}
	for _, tagged := range []bool{false, true} {
		wanted, dirs := sourceTargets(m, tagged)
		if len(dirs) == 0 {
			continue
		}
		flags := []string{"-mod=readonly"}
		if tagged {
			flags = append(flags, "-tags=unic_e2e")
		}
		pkgs, err := packages.Load(&packages.Config{Mode: packages.LoadSyntax | packages.NeedForTest, Tests: true, BuildFlags: flags, Overlay: overlay}, slices.Sorted(maps.Keys(dirs))...)
		if err != nil {
			return idx, err
		}
		for _, p := range pkgs {
			if strings.HasSuffix(p.PkgPath, ".test") {
				continue
			}
			// Keep diagnostics free of source text and absolute host paths.
			if len(p.Errors) > 0 || p.IllTyped {
				idx.problems = append(idx.problems, "Go package errors "+p.ID)
			}
			if err := idx.indexPackage(root, p, wanted, tagged); err != nil {
				return idx, err
			}
		}
	}
	slices.Sort(idx.problems)
	idx.problems = slices.Compact(idx.problems)
	return idx, nil
}

func bareName(s string) string { return s[strings.LastIndex(s, ".")+1:] }

func (idx sourceIndex) indexPackage(root string, p *packages.Package, wanted map[string]bool, tagged bool) error {
	for _, file := range p.Syntax {
		path, err := filepath.Rel(root, p.Fset.PositionFor(file.Pos(), false).Filename)
		if err != nil {
			continue
		}
		path = filepath.ToSlash(path)
		test := strings.HasSuffix(path, "_test.go")
		if test != (p.ForTest != "") || (!test && tagged) {
			continue
		}
		for _, n := range file.Decls {
			fn, ok := n.(*ast.FuncDecl)
			if !ok {
				continue
			}
			key := path + "#" + fn.Name.Name
			if test {
				key = testKey(filepath.Dir(path), fn.Name.Name, tagged)
			}
			if !wanted[key] {
				continue
			}
			d, err := describe(path, fn, p, tagged)
			if err != nil {
				return err
			}
			if d != nil {
				idx.byName[key] = append(idx.byName[key], d)
			}
		}
	}
	return nil
}

func (idx sourceIndex) implementation(ref string) (*declaration, string) {
	file, name, _ := strings.Cut(ref, "#")
	hits := idx.byName[file+"#"+bareName(name)]
	var found *declaration
	for _, d := range hits {
		if d.Symbol != name {
			continue
		}
		if found != nil {
			return nil, "ambiguous Go symbol " + ref
		}
		found = d
	}
	if found != nil {
		return found, ""
	}
	if len(hits) != 0 {
		return nil, "changed receiver " + ref + " found " + hits[0].Symbol
	}
	return nil, "missing Go symbol " + ref
}

func testSignature(d *declaration) bool {
	suffix, isTest := strings.CutPrefix(d.fn.Name(), "Test")
	first, _ := utf8.DecodeRuneInString(suffix)
	if !isTest || unicode.IsLower(first) {
		return false
	}
	sig := d.fn.Signature()
	if sig.Recv() != nil || sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Params().Len() != 1 || sig.Results().Len() != 0 {
		return false
	}
	ptr, ok := types.Unalias(sig.Params().At(0).Type()).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(ptr.Elem()).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing" && named.Obj().Name() == "T"
}

func literal(info *types.Info, expr ast.Expr, want string) bool {
	v := info.Types[expr].Value
	return v != nil && v.Kind() == constant.String && constant.StringVal(v) == want
}

// Accept named literal children and the range-over-literals pattern used by
// invite-protocol and invite-engines. Dynamic names still require live evidence.
func (d *declaration) hasChild(name string) bool {
	found := false
	ast.PreorderStack(d.node.Body, nil, func(n ast.Node, stack []ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		fn := typeutil.StaticCallee(d.info, call)
		if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "testing" || symbol(fn) != "(*T).Run" {
			return true
		}
		if literal(d.info, call.Args[0], name) {
			found = true
			return false
		}
		id, ok := call.Args[0].(*ast.Ident)
		if !ok {
			return true
		}
		for _, parent := range stack {
			loop, ok := parent.(*ast.RangeStmt)
			if !ok {
				continue
			}
			iterator, ok := loop.Value.(*ast.Ident)
			if !ok || d.info.Defs[iterator] == nil || d.info.Defs[iterator] != d.info.Uses[id] {
				continue
			}
			if list, ok := loop.X.(*ast.CompositeLit); ok && slices.ContainsFunc(list.Elts, func(e ast.Expr) bool { return literal(d.info, e, name) }) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func (idx sourceIndex) test(sel []string) (*declaration, string) {
	if len(sel) != 2 {
		return nil, "INVALID_SELECTOR"
	}
	parent, child, hasChild := strings.Cut(sel[1], "/")
	hits := idx.byName[testKey(sel[0], parent, taggedTest(sel))]
	if len(hits) == 0 {
		return nil, "MISSING_TEST"
	}
	if len(hits) > 1 {
		return nil, "AMBIGUOUS_TEST"
	}
	d := hits[0]
	if !testSignature(d) {
		return d, "INVALID_TEST_SIGNATURE"
	}
	if hasChild && !d.hasChild(child) {
		return d, "MISSING_SUBTEST"
	}
	return d, ""
}

// Each load has its own type universe. Compare fully-qualified identities,
// including the defining package and declared receiver, across test variants.
func (d *declaration) calls(target *declaration, arg string) map[token.Pos]bool {
	result := map[token.Pos]bool{}
	ast.Inspect(d.node.Body, func(n ast.Node) bool {
		switch c := n.(type) {
		case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
			return strings.HasSuffix(d.File, "_test.go")
		case *ast.CallExpr:
			fn := typeutil.StaticCallee(d.info, c)
			if fn != nil && fn.FullName() == target.fn.FullName() && (arg == "" || (len(c.Args) > 0 && literal(d.info, c.Args[0], arg))) {
				result[c.Pos()] = true
			}
		}
		return true
	})
	return result
}

func (d *declaration) lines(sites map[token.Pos]bool) []int {
	var lines []int
	for pos := range sites {
		lines = append(lines, d.set.PositionFor(pos, false).Line)
	}
	slices.Sort(lines)
	return lines
}

// Require an unconditional call statement or assignment on every path to the
// guarded call. Do not credit a short-circuited expression or a deferred call.
func directCall(n ast.Node) token.Pos {
	var expr ast.Expr
	switch s := n.(type) {
	case *ast.ExprStmt:
		expr = s.X
	case *ast.AssignStmt:
		if len(s.Rhs) == 1 {
			expr = s.Rhs[0]
		}
	}
	if call, ok := expr.(*ast.CallExpr); ok {
		return call.Pos()
	}
	return token.NoPos
}

func ordered(body *ast.BlockStmt, first, last map[token.Pos]bool) bool {
	graph := cfg.New(body, func(*ast.CallExpr) bool { return true })
	seen := map[*cfg.Block]bool{}
	var bypass func(*cfg.Block) bool
	bypass = func(b *cfg.Block) bool {
		if seen[b] {
			return false
		}
		seen[b] = true
		for _, n := range b.Nodes {
			for child := range ast.Preorder(n) {
				if _, ok := child.(*ast.CallExpr); ok && last[child.Pos()] {
					return true
				}
			}
			if first[directCall(n)] {
				return false
			}
		}
		return slices.ContainsFunc(b.Succs, bypass)
	}
	return !bypass(graph.Blocks[0])
}

func (rule CallRule) check(refs map[string]*declaration) CallCheck {
	result := CallCheck{CallRule: rule, Status: "UNRESOLVED_CALL"}
	caller, callee := refs[rule.From], refs[rule.To]
	if caller == nil || callee == nil {
		return result
	}
	calls := caller.calls(callee, "")
	result.Lines = caller.lines(calls)
	if len(calls) == 0 {
		result.Status = "MISSING_CALL"
		return result
	}
	if rule.Before != "" {
		next := refs[rule.Before]
		if next == nil {
			return result
		}
		sites := caller.calls(next, rule.FirstArg)
		result.BeforeLines = caller.lines(sites)
		if len(sites) == 0 {
			result.Status = "MISSING_GUARDED_CALL"
			return result
		}
		if !ordered(caller.node.Body, calls, sites) {
			result.Status = "CALL_ORDER"
			return result
		}
	}
	result.Status = "MATCH"
	return result
}

func loadBaseline(o Options, decision string) (map[string]Assessment, error) {
	if o.Baseline == "" {
		return nil, nil
	}
	var previous Audit
	if err := read(o.Baseline, &previous); err != nil {
		return nil, err
	}
	if previous.Domain != o.Domain || previous.Decision != decision || len(previous.Rows) == 0 {
		return nil, fmt.Errorf("wrong source baseline for %s", decision)
	}
	rows := map[string]Assessment{}
	for _, row := range previous.Rows {
		if row.Declarations == nil || rows[row.ID].ID != "" {
			return nil, fmt.Errorf("invalid source baseline for %s", row.ID)
		}
		rows[row.ID] = row
	}
	return rows, nil
}

func (e Evidence) link(a *Assessment) {
	refs := map[string]*declaration{}
	a.Declarations = map[string]Declaration{}
	for _, ref := range a.Implementation {
		d, issue := e.Source.implementation(ref)
		if issue != "" {
			a.gap(issue)
			continue
		}
		if _, exists := refs[d.Symbol]; exists {
			a.gap("ambiguous call reference " + d.Symbol)
			refs[d.Symbol] = nil
			continue
		}
		refs[d.Symbol] = d
		a.Declarations[ref] = d.Declaration
	}
	for key, sel := range a.Selectors {
		d, issue := e.Source.test(sel)
		if d != nil {
			a.Declarations[key] = d.Declaration
		}
		if issue == "" {
			refs[key] = d
		}
	}
	for _, rule := range a.Calls {
		check := rule.check(refs)
		a.CallChecks = append(a.CallChecks, check)
		if check.Status != "MATCH" {
			a.gap(check.Status + " " + rule.From + " -> " + rule.To)
		}
	}
	if e.Baseline != nil {
		a.compareSource(e.Baseline[a.ID])
	}
}

func (a *Assessment) compareSource(old Assessment) {
	for _, key := range slices.Sorted(maps.Keys(old.Declarations)) {
		before := old.Declarations[key]
		now, ok := a.Declarations[key]
		switch {
		case !ok:
			a.gap("source removed " + key)
		case before.File != now.File || before.Symbol != now.Symbol || before.Tagged != now.Tagged:
			a.gap("source binding changed " + key)
		case before.Signature != now.Signature:
			a.gap("signature changed " + key)
		case before.Digest != now.Digest:
			a.gap("declaration changed " + key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(a.Declarations)) {
		if _, ok := old.Declarations[key]; !ok {
			a.gap("source added " + key)
		}
	}
	for _, rule := range old.Calls {
		if !slices.Contains(a.Calls, rule) {
			a.gap("call rule removed " + rule.From + " -> " + rule.To)
		}
	}
}
