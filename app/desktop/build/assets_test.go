package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestI18nSourcePerLanguageDispatchAndParity(t *testing.T) {
	cataloguePath := filepath.Join("..", "internal", "i18n", "locales.json")
	raw, err := os.ReadFile(cataloguePath)
	if err != nil {
		t.Fatalf("read locales.json: %v", err)
	}
	generated, err := i18nSource(raw)
	if err != nil {
		t.Fatalf("i18nSource: %v", err)
	}
	src := generated.String()
	if strings.Contains(src, "//go:embed") || strings.Contains(src, "encoding/json") {
		t.Fatal("generated overlay should not embed or parse JSON")
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "i18n.go", src, 0)
	if err != nil {
		t.Fatalf("parse generated i18n.go: %v", err)
	}
	var translateDecl *ast.FuncDecl
	helperCount := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Name.Name == "Translate" {
			translateDecl = fn
		} else if strings.HasPrefix(fn.Name.Name, "translateLang") {
			helperCount++
		}
	}
	if translateDecl == nil {
		t.Fatal("missing generated Translate function")
	}
	if helperCount != 5 {
		t.Fatalf("generated language helper count = %d, want 5", helperCount)
	}
	sw, ok := translateDecl.Body.List[0].(*ast.SwitchStmt)
	if !ok {
		t.Fatalf("Translate first statement = %T, want *ast.SwitchStmt", translateDecl.Body.List[0])
	}
	tag, ok := sw.Tag.(*ast.Ident)
	if !ok || tag.Name != "language" {
		t.Fatalf("Translate outer switch tag = %v, want language", sw.Tag)
	}

	// Verify the generated overlay compiles and matches every catalogue entry.
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module i18noverlaycheck\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "i18n.go"), generated.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	absCatalogue, err := filepath.Abs(cataloguePath)
	if err != nil {
		t.Fatal(err)
	}
	testSrc := `package i18n

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOverlayParity(t *testing.T) {
	raw, err := os.ReadFile(` + quoteGoString(absCatalogue) + `)
	if err != nil {
		t.Fatal(err)
	}
	var full map[string]map[string]string
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatal(err)
	}
	for source, row := range full {
		if got := Translate("", source); got != source {
			t.Fatalf("Translate(\"\", %q) = %q, want source", source, got)
		}
		if got := Translate("zh-CN", source); got != source {
			t.Fatalf("Translate(\"zh-CN\", %q) = %q, want source", source, got)
		}
		if got := Translate("fr", source); got != source {
			t.Fatalf("Translate(\"fr\", %q) = %q, want source", source, got)
		}
		for lang, want := range row {
			if got := Translate(lang, source); got != want {
				t.Fatalf("Translate(%q, %q) = %q, want %q", lang, source, got, want)
			}
		}
	}
	if got := Translate("en", "unknown-user-text"); got != "unknown-user-text" {
		t.Fatalf("Translate(en, unknown) = %q", got)
	}
}
`
	if err := os.WriteFile(filepath.Join(tmp, "parity_test.go"), []byte(testSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", ".")
	cmd.Dir = tmp
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("overlay parity test failed: %v\n%s", err, out)
	}
}

func TestDesktopAssetsOverlays(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repoRoot); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	for _, tc := range []struct {
		target        string
		wantHelperLen int
	}{
		{target: "darwin", wantHelperLen: 2},
		{target: "linux", wantHelperLen: 1},
		{target: "windows", wantHelperLen: 1},
	} {
		t.Run(tc.target, func(t *testing.T) {
			overlays, err := desktopAssets(t.TempDir(), tc.target)
			if err != nil {
				t.Fatalf("desktopAssets(%s): %v", tc.target, err)
			}
			desktopMap := readOverlayMap(t, overlays.desktop)
			if len(desktopMap) != 1 {
				t.Fatalf("desktop overlay entries = %v, want 1", desktopMap)
			}
			helperMap := readOverlayMap(t, overlays.helper)
			if len(helperMap) != tc.wantHelperLen {
				t.Fatalf("helper overlay entries = %v, want %d", helperMap, tc.wantHelperLen)
			}
			i18nKey := filepath.Join(repoRoot, "app", "desktop", "internal", "i18n", "i18n.go")
			if desktopMap[i18nKey] == "" || helperMap[i18nKey] == "" {
				t.Fatalf("missing i18n overlay entry for %s", i18nKey)
			}
			if desktopMap[i18nKey] != helperMap[i18nKey] {
				t.Fatalf("desktop and helper should share generated i18n.go: %q vs %q", desktopMap[i18nKey], helperMap[i18nKey])
			}
		})
	}
}

func readOverlayMap(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read overlay %s: %v", path, err)
	}
	var doc struct {
		Replace map[string]string
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal overlay %s: %v", path, err)
	}
	return doc.Replace
}

func quoteGoString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
