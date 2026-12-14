// Command enginecheck compares a Git revision with the working tree.
// The analysis dependencies are isolated from the SDK and applications.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fzipp/gocyclo"
	"github.com/uudashr/gocognit"
	"golang.org/x/exp/apidiff"
	"golang.org/x/tools/go/packages"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: enginecheck baseline-directory candidate-directory")
	}
	before, after := os.Args[1], os.Args[2]
	for _, dir := range []string{before, after} {
		if err := measure(dir); err != nil {
			log.Fatal(err)
		}
	}
	for _, tag := range []string{"", "unic_e2e"} {
		old := sdk(before, tag)
		current := sdk(after, tag)
		if diff := apidiff.Changes(old, current); len(diff.Changes) != 0 {
			log.Fatal(diff.String())
		}
		// A type alias can be source-compatible yet change runtime type identity.
		for _, name := range old.Scope().Names() {
			if t, ok := old.Scope().Lookup(name).(*types.TypeName); ok && t.Exported() {
				now, ok := current.Scope().Lookup(name).(*types.TypeName)
				if !ok || t.IsAlias() != now.IsAlias() {
					log.Fatalf("SDK type identity changed: %s", name)
				}
			}
		}
		fmt.Printf("SDK and dependency checks passed (tags=%q)\n", tag)
	}
}

const root = "github.com/uniclipboard/unic/engine"
const internal = root + "/internal/"

// Cross-feature imports must describe a one-way business dependency.
var allowed = map[string][]string{
	"policy":        {"ids", "runtime"},
	"content":       {"ids"},
	"operations":    {"ids"},
	"observability": {"ids", "content", "operations"},
	"plugins":       {"ids", "content", "runtime", "observability"},
	"usecase":       {"ids", "clipboard", "content", "delivery", "devices", "events", "history", "observability", "operations", "plugins", "policy", "receive", "runtime", "submission", "transport"},
	"clipboard":     {"submission", "history", "content", "devices", "policy", "operations", "ids", "runtime", "events", "observability"},
	"submission":    {"content", "delivery", "devices", "history", "plugins", "policy", "operations", "ids", "runtime", "events", "observability"},
	"history":       {"content", "plugins", "policy", "ids", "runtime", "events", "observability"},
	"devices":       {"operations", "policy", "transport", "ids", "runtime", "events", "observability"},
	"delivery":      {"devices", "policy", "content", "history", "operations", "plugins", "transport", "ids", "runtime", "events", "observability"},
	"receive":       {"content", "devices", "delivery", "history", "plugins", "policy", "submission", "clipboard", "operations", "transport", "ids", "runtime", "events", "observability"},
}

func sdk(dir, tag string) *types.Package {
	cfg := &packages.Config{Dir: dir, Mode: packages.NeedName | packages.NeedTypes | packages.NeedImports, BuildFlags: []string{"-mod=readonly", "-tags=" + tag}}
	pkgs, err := packages.Load(cfg, "./engine/...")
	if err != nil {
		log.Fatal(err)
	}
	if packages.PrintErrors(pkgs) > 0 {
		log.Fatal("cannot load Engine")
	}
	var api *types.Package
	for _, pkg := range pkgs {
		if pkg.PkgPath == root {
			api = pkg.Types
			continue
		}
		owner, _, _ := strings.Cut(strings.TrimPrefix(pkg.PkgPath, internal), "/")
		for dep := range pkg.Imports {
			path, local := strings.CutPrefix(dep, internal)
			target, _, _ := strings.Cut(path, "/")
			if dep == root || local && owner != target && target != "fault" && !slices.Contains(allowed[owner], target) {
				log.Fatalf("unexpected Engine dependency: %s imports %s", pkg.PkgPath, dep)
			}
		}
	}
	if api == nil {
		log.Fatal("missing public SDK")
	}
	return api
}

type totals struct{ Files, Functions, Decisions, Cognitive, SingleCall int }

func measure(dir string) error {
	var sdkRoot, all totals
	err := fs.WalkDir(os.DirFS(dir), "engine", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, path), nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		all.add(f)
		if filepath.Dir(path) == "engine" {
			sdkRoot.add(f)
		}
		return nil
	})
	if err == nil {
		fmt.Printf("SDK root %+v\nAll Engine %+v\n", sdkRoot, all)
	}
	return err
}

// A single call is a review candidate. Conversions and public entry points
// can be necessary, so this count is never a pass criterion.
func singleCall(body []ast.Stmt) bool {
	if len(body) != 1 {
		return false
	}
	var expr ast.Expr
	switch s := body[0].(type) {
	case *ast.ReturnStmt:
		if len(s.Results) == 1 {
			expr = s.Results[0]
		}
	case *ast.ExprStmt:
		expr = s.X
	}
	_, ok := expr.(*ast.CallExpr)
	return ok
}

func (t *totals) add(f *ast.File) {
	t.Files++
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		t.Functions++
		t.Decisions += gocyclo.Complexity(fn) - 1
		t.Cognitive += gocognit.Complexity(fn)
		if singleCall(fn.Body.List) {
			t.SingleCall++
		}
	}
}
