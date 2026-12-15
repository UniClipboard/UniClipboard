package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

// Match resolved objects within one build. Only the rule and qualified names
// cross the baseline boundary, so moving a declaration does not reset it.
func inspectBoundaries(sdk *packages.Package, pkgs []*packages.Package) map[string]string {
	findings := make(map[string]string)
	uses := countUses(pkgs)
	inputs := make(map[*types.TypeName]*types.Func)
	sized := make(map[*types.Var]bool)
	for _, pkg := range pkgs {
		for _, file := range pkg.Syntax {
			for node := range ast.Preorder(file) {
				switch n := node.(type) {
				case *ast.FuncDecl:
					checkFunction(pkg, n, uses, inputs, findings)
				case *ast.CallExpr:
					if field := allocationSource(pkg.TypesInfo, n); field != nil {
						sized[field] = true
					}
				}
			}
		}
	}
	for _, file := range sdk.Syntax {
		for node := range ast.Preorder(file) {
			switch n := node.(type) {
			case *ast.CompositeLit:
				checkCollection(sdk, n, sized, findings)
			case *ast.CallExpr:
				// A direct type conversion can introduce the same copy.
			default:
				continue
			}
			src, dst := fieldCopy(sdk.TypesInfo, node.(ast.Expr))
			if dst == nil || inputs[dst.Obj()] == nil || !requestCopy(src, dst) {
				continue
			}
			key := "A03 " + name(src) + " -> " + name(dst)
			findings[key] = location(sdk, dst.Obj()) + " pass typed parameters directly to " + inputs[dst.Obj()].Name() + " and preserve the SDK request"
		}
	}
	return findings
}

// An SDK constructor or return type is a producer, not an internal consumer.
func countUses(pkgs []*packages.Package) map[types.Object]int {
	uses := make(map[types.Object]int)
	for _, pkg := range pkgs {
		for _, obj := range pkg.TypesInfo.Uses {
			if _, isType := obj.(*types.TypeName); pkg.PkgPath == root && isType {
				continue
			}
			uses[obj]++
		}
	}
	return uses
}

func name(t *types.Named) string {
	return strings.TrimPrefix(t.Obj().Pkg().Path(), rootPrefix) + "." + t.Obj().Name()
}

func location(pkg *packages.Package, obj types.Object) string {
	pos := pkg.Fset.PositionFor(obj.Pos(), false)
	path := strings.TrimPrefix(obj.Pkg().Path(), root)
	return fmt.Sprintf("%s:%d", filepath.ToSlash(filepath.Join("engine", path, filepath.Base(pos.Filename))), pos.Line)
}

func checkFunction(pkg *packages.Package, decl *ast.FuncDecl, uses map[types.Object]int, inputs map[*types.TypeName]*types.Func, findings map[string]string) {
	if decl.Body == nil {
		return
	}
	info := pkg.TypesInfo
	fn, ok := info.Defs[decl.Name].(*types.Func)
	if !ok {
		return
	}
	params := fn.Signature().Params()
	if pkg.PkgPath != root {
		for param := range params.Variables() {
			t, ok := param.Type().(*types.Named)
			if ok && uses[t.Obj()] == 1 && t.NumMethods() == 0 && onlyReadsFields(info, decl.Body, param, uses[param]) {
				inputs[t.Obj()] = fn
			}
		}
	}
	if fn.Exported() {
		return
	}
	expr := ast.Unparen(singleExpression(decl.Body.List))
	if expr == nil {
		return
	}
	id := strings.ReplaceAll(fn.FullName(), rootPrefix, "")
	if src, dst := fieldCopy(info, expr); dst != nil && uses[fn] == 1 {
		findings["A04 "+id] = location(pkg, fn) + " consider inlining the single-use mapping from " + name(src) + " to " + name(dst)
		return
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != params.Len() {
		return
	}
	callee, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok || callee == fn {
		return
	}
	for i, arg := range call.Args {
		ident, ok := arg.(*ast.Ident)
		if !ok || info.Uses[ident] != params.At(i) {
			return
		}
	}
	findings["A05 "+id] = location(pkg, fn) + " review direct delegation to " + callee.Name()
}

// Passing or storing the entire value can establish a separate lifetime.
func onlyReadsFields(info *types.Info, body *ast.BlockStmt, param *types.Var, uses int) bool {
	for n := range ast.Preorder(body) {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && info.Uses[id] == param {
				uses--
			}
		}
	}
	return uses == 0
}

// A03 applies only to untagged scalar mirrors. Collections, additional state
// and wire representations need human review.
func requestCopy(src, dst *types.Named) bool {
	owner := src.Obj().Pkg().Path()
	if (owner != root && owner != contractPath) || !src.Obj().Exported() || !strings.HasSuffix(src.Obj().Name(), "Request") ||
		!strings.HasPrefix(dst.Obj().Pkg().Path(), internal) {
		return false
	}
	fields := dst.Underlying().(*types.Struct)
	for i := range fields.NumFields() {
		if _, ok := fields.Field(i).Type().Underlying().(*types.Basic); !ok || fields.Tag(i) != "" || fields.Field(i).Embedded() {
			return false
		}
	}
	return true
}

// Recognize T(v) and T{X: v.X, Y: ID(v.Y)}. A call such as normalize(v.Y)
// or a field from a different object is a transformation.
func fieldCopy(info *types.Info, expr ast.Expr) (*types.Named, *types.Named) {
	dst, ok := info.TypeOf(expr).(*types.Named)
	if !ok {
		return nil, nil
	}
	fields, ok := dst.Underlying().(*types.Struct)
	if !ok || fields.NumFields() == 0 {
		return nil, nil
	}
	var source *types.Var
	switch x := expr.(type) {
	case *ast.CallExpr:
		id, ok := conversionInput(info, x).(*ast.Ident)
		if !ok {
			return nil, nil
		}
		source, _ = info.Uses[id].(*types.Var)
	case *ast.CompositeLit:
		source = literalSource(info, x, fields)
	}
	if source == nil {
		return nil, nil
	}
	src, ok := source.Type().(*types.Named)
	if !ok || src == dst {
		return nil, nil
	}
	from, ok := src.Underlying().(*types.Struct)
	if !ok || from.NumFields() != fields.NumFields() {
		return nil, nil
	}
	return src, dst
}

func literalSource(info *types.Info, lit *ast.CompositeLit, fields *types.Struct) *types.Var {
	if len(lit.Elts) != fields.NumFields() {
		return nil
	}
	var source *types.Var
	for i, elt := range lit.Elts {
		field := fields.Field(i)
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			field, _ = info.Uses[kv.Key.(*ast.Ident)].(*types.Var)
			elt = kv.Value
		}
		sel, ok := conversionInput(info, elt).(*ast.SelectorExpr)
		if !ok || field == nil || sel.Sel.Name != field.Name() || info.Selections[sel] == nil ||
			!types.Identical(info.TypeOf(sel).Underlying(), field.Type().Underlying()) {
			return nil
		}
		id, ok := ast.Unparen(sel.X).(*ast.Ident)
		if !ok || source != nil && source != info.Uses[id] {
			return nil
		}
		source, _ = info.Uses[id].(*types.Var)
	}
	return source
}

func conversionInput(info *types.Info, expr ast.Expr) ast.Expr {
	expr = ast.Unparen(expr)
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 && info.Types[call.Fun].IsType() {
		return ast.Unparen(call.Args[0])
	}
	return expr
}

// A06 links an SDK collection copy to make(..., len(req.Field)) by the
// destination field object. Equal field names in unrelated models cannot match.
func allocationSource(info *types.Info, call *ast.CallExpr) *types.Var {
	if len(call.Args) < 2 || typeutil.Callee(info, call) != types.Universe.Lookup("make") {
		return nil
	}
	size, ok := call.Args[len(call.Args)-1].(*ast.CallExpr)
	if !ok || typeutil.Callee(info, size) != types.Universe.Lookup("len") {
		return nil
	}
	sel, ok := size.Args[0].(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	field, _ := info.Uses[sel.Sel].(*types.Var)
	return field
}

func checkCollection(pkg *packages.Package, lit *ast.CompositeLit, sized map[*types.Var]bool, findings map[string]string) {
	dst, ok := pkg.TypesInfo.TypeOf(lit).(*types.Named)
	if !ok || !strings.HasPrefix(dst.Obj().Pkg().Path(), internal) {
		return
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		field, _ := pkg.TypesInfo.Uses[id].(*types.Var)
		call, ok := kv.Value.(*ast.CallExpr)
		if !ok || !sized[field] {
			continue
		}
		fn, ok := typeutil.Callee(pkg.TypesInfo, call).(*types.Func)
		if !ok || fn.Pkg() == nil {
			continue
		}
		if fn.Pkg() == pkg.Types && (fn.Name() == "convertList" || fn.Name() == "values") ||
			fn.Pkg().Path() == "slices" && fn.Name() == "Clone" {
			findings["A06 "+name(dst)+"."+field.Name()] = location(pkg, field) + " review the SDK collection copy and the allocation sized from this field"
		}
	}
}
