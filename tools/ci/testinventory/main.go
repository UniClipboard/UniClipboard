// Command testinventory reads the test sources selected by go list for this build.
// It discovers names without linking or starting test binaries and their TestMain.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var sources map[string][]string
	if err := json.NewDecoder(os.Stdin).Decode(&sources); err != nil {
		return err
	}
	names := make(map[string][]string)
	var inputs []dependency
	for pkg, files := range sources {
		names[pkg] = []string{}
		for _, file := range files {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, file, nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			names[pkg] = append(names[pkg], functions(f)...)
			inputs = append(inputs, dependencies(fset, f)...)
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"names": names, "inputs": inputs})
}

func functions(file *ast.File) []string {
	var result []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		name := fn.Name.Name
		if name == "TestMain" && isMain(fn) {
			continue
		}
		for _, prefix := range []string{"Test", "Fuzz"} {
			suffix, match := strings.CutPrefix(name, prefix)
			first, _ := utf8.DecodeRuneInString(suffix)
			if match && !unicode.IsLower(first) {
				result = append(result, name)
			}
		}
	}
	for _, example := range doc.Examples(file) {
		if example.Output != "" || example.EmptyOutput {
			result = append(result, "Example"+example.Name)
		}
	}
	return result
}

func isMain(fn *ast.FuncDecl) bool {
	if fn.Type.Params.NumFields() != 1 {
		return false
	}
	ptr, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch typ := ptr.X.(type) {
	case *ast.SelectorExpr:
		return typ.Sel.Name == "M"
	case *ast.Ident:
		return typ.Name == "M"
	}
	return false
}
