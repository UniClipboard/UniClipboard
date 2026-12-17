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
	"maps"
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
	added := make(map[string]string)
	existing := make(map[string]bool)
	for _, tag := range []string{"", "unic_e2e"} {
		old, oldAPI, baseline := sdk(before, tag, true)
		current, api, findings := sdk(after, tag, false)
		if tag == "unic_e2e" {
			if engine := old.Types.Scope().Lookup("Engine"); engine != nil {
				projectControl(old.Types, current.Types, "PairLANForE2E", types.NewPointer(engine.Type()), types.Typ[types.Bool])
			}
		}
		checkSDK(old, current.Types, oldAPI, api)
		for key, detail := range findings {
			if _, found := baseline[key]; found {
				if strings.HasPrefix(key, "A03 ") {
					existing[key] = true
				}
			} else if _, seen := added[key]; !seen {
				added[key] = fmt.Sprintf("%s (tags=%q)", detail, tag)
			}
		}
		fmt.Printf("SDK and dependency checks passed (tags=%q)\n", tag)
	}
	report(added, existing)
}

func checkCompatibility(old, current *types.Package) {
	if diff := apidiff.Changes(old, current); len(diff.Changes) != 0 {
		log.Fatal(diff.String())
	}
	// A type alias can be source-compatible yet change runtime type identity.
	for _, name := range old.Scope().Names() {
		t, ok := old.Scope().Lookup(name).(*types.TypeName)
		if !ok || !t.Exported() {
			continue
		}
		now, ok := current.Scope().Lookup(name).(*types.TypeName)
		if !ok || t.IsAlias() != now.IsAlias() {
			log.Fatalf("SDK type identity changed: %s", name)
		}
		if old.Path() == contractPath || current.Path() == directoryPath {
			checkDataType(t, now)
		}
	}
}

func report(added map[string]string, existing map[string]bool) {
	for _, key := range slices.Sorted(maps.Keys(existing)) {
		if _, newVariant := added[key]; !newVariant {
			fmt.Println("existing:", key)
		}
	}
	blocked := false
	for _, key := range slices.Sorted(maps.Keys(added)) {
		level := "review"
		if strings.HasPrefix(key, "A03 ") {
			level, blocked = "error", true
		}
		fmt.Printf("%s: %s: %s\n", level, key, added[key])
	}
	if blocked {
		os.Exit(1)
	}
}

const rootPrefix = "github.com/uniclipboard/unic/"
const root = rootPrefix + "engine"
const internal = root + "/internal/"

// Cross-feature imports must describe a one-way business dependency.
var allowed = map[string][]string{
	"policy":        {"ids", "runtime"},
	"content":       {"ids"},
	"operations":    {"ids"},
	"observability": {"ids", "content", "operations"},
	"plugins":       {"ids", "content", "runtime", "observability"},
	"clipboard":     {"submission", "history", "content", "devices", "policy", "operations", "ids", "runtime", "events", "observability"},
	"submission":    {"content", "delivery", "devices", "history", "plugins", "policy", "operations", "ids", "runtime", "events", "observability"},
	"history":       {"content", "plugins", "policy", "ids", "runtime", "events", "observability"},
	"devices":       {"operations", "policy", "transport", "ids", "runtime", "events", "observability"},
	"delivery":      {"devices", "policy", "content", "history", "operations", "plugins", "transport", "ids", "runtime", "events", "observability"},
	"receive":       {"content", "devices", "history", "plugins", "policy", "clipboard", "operations", "transport", "ids", "runtime", "events", "observability"},
}

func sdk(dir, tag string, baseline bool) (*packages.Package, *types.Package, map[string]string) {
	cfg := &packages.Config{Dir: dir, Mode: packages.LoadSyntax, BuildFlags: []string{"-mod=readonly", "-tags=" + tag}}
	pkgs, err := packages.Load(cfg, "./engine/...")
	if err != nil {
		log.Fatal(err)
	}
	if packages.PrintErrors(pkgs) > 0 {
		log.Fatal("cannot load Engine")
	}
	var api *packages.Package
	var contract *types.Package
	for _, pkg := range pkgs {
		if pkg.PkgPath == contractPath || pkg.PkgPath == directoryPath {
			if pkg.PkgPath == contractPath {
				contract = pkg.Types
			}
			for dep := range pkg.Imports {
				// The directory validation package is a leaf.
				allowedField := pkg.PkgPath == contractPath && (dep == rootPrefix+"sourceapp" || dep == rootPrefix+"plugin" || dep == directoryPath)
				if strings.HasPrefix(dep, rootPrefix) && !allowedField {
					log.Fatalf("unexpected Engine dependency: %s imports %s", pkg.PkgPath, dep)
				}
			}
		}
		if pkg.PkgPath == root {
			api = pkg
			continue
		}
		checkImports(pkg, baseline)
	}
	if api == nil {
		log.Fatal("missing public SDK")
	}
	return api, contract, inspectBoundaries(api, pkgs)
}

func checkImports(pkg *packages.Package, baseline bool) {
	owner, _, _ := strings.Cut(strings.TrimPrefix(pkg.PkgPath, internal), "/")
	for dep := range pkg.Imports {
		path, local := strings.CutPrefix(dep, internal)
		target, _, _ := strings.Cut(path, "/")
		// Pre-0067 baselines delegated receipt processing and routing to these
		// owners. The candidate must never restore either direct import.
		if baseline && local && owner == "receive" && (target == "delivery" || target == "submission") {
			continue
		}
		if dep == root || local && owner != target && target != "fault" && !slices.Contains(allowed[owner], target) {
			log.Fatalf("unexpected Engine dependency: %s imports %s", pkg.PkgPath, dep)
		}
	}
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
func singleExpression(body []ast.Stmt) ast.Expr {
	if len(body) != 1 {
		return nil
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
	return expr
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
		if _, ok := singleExpression(fn.Body.List).(*ast.CallExpr); ok {
			t.SingleCall++
		}
	}
}
