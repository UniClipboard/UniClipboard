package main

import (
	"go/ast"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// An empty target means the consumer must remain in the broad run.
type dependency struct {
	Source string
	Line   int
	Kind   string
	Target string
}

type scanner struct {
	imports map[string]string
	values  map[string]string
}

func (s scanner) function(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return s.imports[id.Name] + "." + sel.Sel.Name
}

func (s scanner) value(expr ast.Expr) string {
	switch v := expr.(type) {
	case *ast.Ident:
		return s.values[v.Name]
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			text, _ := strconv.Unquote(v.Value)
			return text
		}
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			if a, b := s.value(v.X), s.value(v.Y); a != "" && b != "" {
				return a + b
			}
		}
	case *ast.CallExpr:
		if s.function(v) == "path/filepath.Join" || s.function(v) == "path.Join" {
			parts := make([]string, 0, len(v.Args))
			for _, arg := range v.Args {
				part := s.value(arg)
				if part == "" {
					return ""
				}
				parts = append(parts, part)
			}
			return path.Join(parts...)
		}
	}
	return ""
}

func (s scanner) inputs(call *ast.CallExpr) (string, []string) {
	name := s.function(call)
	switch name {
	case "os.ReadFile", "os.Open", "os.OpenFile", "os.ReadDir", "io/ioutil.ReadFile", "os.Stat":
		if len(call.Args) > 0 {
			return "inputs", []string{s.value(call.Args[0])}
		}
	case "os/exec.Command", "os/exec.CommandContext":
		args := call.Args
		if name == "os/exec.CommandContext" && len(args) > 0 {
			args = args[1:]
		}
		if len(args) > 1 && s.value(args[0]) == "go" {
			var targets []string
			for _, arg := range args[1:] {
				if target := s.value(arg); strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
					targets = append(targets, target)
				}
			}
			if len(targets) > 0 {
				return "builds", targets
			}
		}
		return "builds", []string{""}
	}
	return "", nil
}

// Resolve simple paths without interpreting arbitrary Go expressions. Keep
// dynamic reads and commands visible even when a different call is resolvable.
func dependencies(fset *token.FileSet, file *ast.File) []dependency {
	s := scanner{imports: make(map[string]string), values: make(map[string]string)}
	for _, imp := range file.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		s.imports[name] = p
	}
	// Treat shadowed or reassigned names as opaque instead of guessing scope.
	set := func(id *ast.Ident, value string) {
		if _, exists := s.values[id.Name]; exists {
			value = ""
		}
		s.values[id.Name] = value
	}
	var result []dependency
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Field:
			for _, id := range n.Names {
				set(id, "")
			}
		case *ast.ValueSpec:
			if len(n.Names) == 1 && len(n.Values) == 1 {
				set(n.Names[0], s.value(n.Values[0]))
			}
		case *ast.AssignStmt:
			if len(n.Lhs) == 1 && len(n.Rhs) == 1 {
				if id, ok := n.Lhs[0].(*ast.Ident); ok {
					set(id, s.value(n.Rhs[0]))
				}
			}
		case *ast.CallExpr:
			kind, paths := s.inputs(n)
			for _, target := range paths {
				pos := fset.PositionFor(n.Pos(), false)
				result = append(result, dependency{pos.Filename, pos.Line, kind, target})
			}
		}
		return true
	})
	return result
}
