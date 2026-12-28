// Command i18ncheck validates the Desktop UI translation catalogue.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const cataloguePath = "app/desktop/internal/i18n/locales.json"

func main() {
	root := "."
	if len(os.Args) == 2 {
		root = os.Args[1]
	} else if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: i18ncheck [source-root]")
		os.Exit(2)
	}
	if err := check(os.DirFS(root)); err != nil {
		fmt.Fprintf(os.Stderr, "desktop i18n: %v\n", err)
		os.Exit(1)
	}
}

func check(source fs.FS) error {
	raw, err := fs.ReadFile(source, cataloguePath)
	if err != nil {
		return err
	}
	var translations map[string]map[string]string
	if err := json.Unmarshal(raw, &translations); err != nil {
		return fmt.Errorf("%s: %w", cataloguePath, err)
	}

	if err := checkTranslations(translations); err != nil {
		return err
	}
	return checkSourceKeys(source, translations)
}

func checkTranslations(translations map[string]map[string]string) error {
	formats := regexp.MustCompile(`%[-+.#0-9]*[dfs]`)
	for key, values := range translations {
		expected := formats.FindAllString(key, -1)
		for _, code := range []string{"en", "ja", "pt-BR", "ru", "de"} {
			text := values[code]
			if strings.TrimSpace(text) == "" {
				return fmt.Errorf("missing translation %s: %s", code, key)
			}
			if !slices.Equal(formats.FindAllString(text, -1), expected) {
				return fmt.Errorf("format mismatch %s: %s", code, key)
			}
		}
	}
	return nil
}

func checkSourceKeys(source fs.FS, translations map[string]map[string]string) error {
	const root = "app/desktop/internal/desktopui"
	return fs.WalkDir(source, root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if name == "testdata" || path == root+"/designspec" || strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") {
			return nil
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		return checkFile(path, data, translations)
	})
}

func checkFile(path string, data []byte, translations map[string]map[string]string) error {
	file, err := parser.ParseFile(token.NewFileSet(), path, data, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !translationCall(call.Fun) {
			continue
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		key, err := strconv.Unquote(lit.Value)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if translations[key] == nil {
			return fmt.Errorf("uncatalogued source in %s: %s", path, key)
		}
	}
	return nil
}

func translationCall(fn ast.Expr) bool {
	switch name := fn.(type) {
	case *ast.SelectorExpr:
		return name.Sel.Name == "tr" || name.Sel.Name == "Tr"
	case *ast.Ident:
		return name.Name == "translate" || name.Name == "tr"
	}
	return false
}
