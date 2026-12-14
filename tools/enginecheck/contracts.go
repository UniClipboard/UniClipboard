package main

import (
	"go/ast"
	"go/types"
	"log"
	"slices"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/packages"
)

const contractPath = root + "/api"

// Only the first move to engine/api changes the defining package. Check each
// original declaration before comparing all SDK uses under its new identity.
// This adapter can be deleted once all supported baselines contain engine/api.
func relocatedSDK(old *packages.Package, contract *types.Package) *types.Package {
	names := []string{"PluginID", "TransportKind", "SyncTargetKind", "BackendDisposition", "SyncBackendInfo",
		"TransferPart", "TransferOffer", "TransferRepresentation", "TransferFile", "TransferContent"}
	imports := packageImports{contractPath: contract}
	for path, pkg := range old.Imports {
		imports[path] = pkg.Types
	}
	for _, file := range old.Syntax {
		changed := false
		for node := range ast.Preorder(file) {
			ts, ok := node.(*ast.TypeSpec)
			if !ok || !slices.Contains(names, ts.Name.Name) {
				continue
			}
			before := old.TypesInfo.Defs[ts.Name]
			if before.Parent() != old.Types.Scope() {
				continue
			}
			checkDataType(before, contract.Scope().Lookup(ts.Name.Name))
			ts.Assign = ts.Name.End()
			ts.Type = &ast.SelectorExpr{X: ast.NewIdent("contractAPI"), Sel: ast.NewIdent(ts.Name.Name)}
			changed = true
		}
		if changed {
			astutil.AddNamedImport(old.Fset, file, "contractAPI", contractPath)
		}
	}
	cfg := types.Config{Importer: imports, IgnoreFuncBodies: true, DisableUnusedImportCheck: true}
	pkg, err := cfg.Check(root, old.Fset, old.Syntax, nil)
	if err != nil {
		log.Fatal(err)
	}
	return pkg
}

// apidiff ignores struct tags. Compare the full shape, including field order
// and JSON tags, relative to each owner. Shared data types have no methods.
func checkDataType(before, after types.Object) {
	shape := func(obj types.Object) string {
		t, ok := obj.(*types.TypeName)
		if !ok || t.IsAlias() {
			return ""
		}
		n, ok := t.Type().(*types.Named)
		if !ok || n.NumMethods() != 0 || n.TypeParams().Len() != 0 {
			return ""
		}
		return types.TypeString(n.Underlying(), types.RelativeTo(obj.Pkg()))
	}
	if want := shape(before); want == "" || want != shape(after) {
		log.Fatalf("public contract changed: %s", before.Name())
	}
}

type packageImports map[string]*types.Package

func (p packageImports) Import(path string) (*types.Package, error) { return p[path], nil }
