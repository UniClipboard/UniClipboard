package e2e

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Failure inventory: demo linked into production, shared renderer imports fixtures,
// i18n depends on UI, missing embedded catalogue, broken demo entry, GUI on help,
// an application window or flyout bypasses the shared chrome package.
func scenarioProductionBoundary(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	checks := []string{}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	prefix := "github.com/uniclipboard/unic/app/desktop/"
	deps := run("list", "-deps", "./app/desktop/cmd/unic-desktop")
	for _, required := range []string{"internal/desktopui", "internal/i18n"} {
		if !strings.Contains(deps, prefix+required+"\n") {
			t.Fatalf("missing production dependency: %s", required)
		}
	}
	if strings.Contains(deps, prefix+"internal/desktopdemo") {
		t.Fatal("production imports demo code")
	}
	checks = append(checks, "production uses desktopui and i18n without desktopdemo")
	const module = "github.com/uniclipboard/unic/"
	forbidden := []string{
		module + "engine", module + "internal/store", "modernc.org/sqlite",
		module + "internal/tcnet", "github.com/tailscale/tailcat",
		module + "internal/localapi", module + "internal/localconfig", module + "internal/observability",
		"go.opentelemetry.io", "github.com/posthog/posthog-go", module + "internal/v1migration",
		"github.com/egoist/mygo/ui", prefix + "boardui", prefix + "internal/desktopui",
		prefix + "internal/desktopkit", prefix + "internal/desktopdemo", prefix + "internal/windowchrome",
	}
	trayGraphs := map[string][]string{}
	for _, tags := range []string{"", "desktop_e2e,desktop_split_tray,bench_probe"} {
		packages := strings.Fields(run("list", "-deps", "-tags", tags, "./app/desktop/cmd/unic-helper"))
		for _, pkg := range packages {
			for _, blocked := range forbidden {
				if pkg == blocked || strings.HasPrefix(pkg, blocked+"/") {
					t.Fatalf("private tray links %s with tags %q", pkg, tags)
				}
			}
		}
		trayGraphs[tags] = packages
	}
	checks = append(checks, "tray and its isolated probe exclude Engine, SQLite, Tailcat, telemetry and window rendering packages")
	shared := run("list", "-deps", "./app/desktop/internal/desktopui")
	if strings.Contains(shared, prefix+"internal/desktopdemo") {
		t.Fatal("shared renderer imports fixture data")
	}
	checks = append(checks, "shared renderer has no fixture dependency")
	var catalogue struct {
		Imports    []string
		EmbedFiles []string
	}
	must(t, json.Unmarshal([]byte(run("list", "-json", "./app/desktop/internal/i18n")), &catalogue))
	for _, name := range catalogue.Imports {
		if strings.Contains(name, "github.com/") {
			t.Fatalf("translation module has a non-standard dependency: %s", name)
		}
	}
	if len(catalogue.EmbedFiles) != 1 || catalogue.EmbedFiles[0] != "locales.json" {
		t.Fatalf("translation catalogue not embedded: %v", catalogue.EmbedFiles)
	}
	checks = append(checks, "i18n embeds locales.json and depends only on the standard library")
	checkWindowCreationBoundary(t, filepath.Join(root, "app", "desktop"))
	if t.Failed() {
		return
	}
	checks = append(checks, "application windows and flyouts use windowchrome")
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	must(t, os.MkdirAll(private, 0700))
	binaries := map[string]string{}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	for _, name := range []string{"unic-desktop", "unic-desktop-demo", "unic-helper"} {
		path := filepath.Join(private, name+suffix)
		args := []string{"build"}
		if runtime.GOOS != "windows" || runtime.GOARCH != "arm64" {
			args = append(args, "-race")
		}
		run(append(args, "-o", path, "./app/desktop/cmd/"+name)...)
		binaries[name] = hash(t, path)
	}
	checks = append(checks, "production, private helper and demo commands build independently")
	trayVersion, err := exec.Command(filepath.Join(private, "unic-helper"+suffix), "--version", "--json").Output()
	must(t, err)
	var identity struct{ Program, Product string }
	must(t, json.Unmarshal(trayVersion, &identity))
	if identity.Program != "unic-helper" || identity.Product != "desktop" {
		t.Fatalf("unexpected private helper version identity: %s", trayVersion)
	}
	cmd := exec.Command(filepath.Join(private, "unic-desktop-demo"+suffix), "--help")
	out, err := cmd.CombinedOutput()
	must(t, err)
	if !strings.Contains(string(out), "-page") || !strings.Contains(string(out), "-theme") {
		t.Fatalf("missing demo help: %s", out)
	}
	checks = append(checks, "demo help exits without opening a native window")
	for _, page := range []string{"setup", "unlock", "startup", "recovery"} {
		cmd := exec.Command(filepath.Join(private, "unic-desktop-demo"+suffix), "--page", page)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unknown demo page") {
			t.Fatalf("removed page %s accepted: %v %s", page, err, out)
		}
	}
	checks = append(checks, "removed entry pages remain rejected by the independent demo command")

	manifest := map[string]any{"status": "passed", "checks": checks, "binary_sha256": binaries, "tray_dependencies": trayGraphs, "native_window_opened": false}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(private, "manifest.json"), raw, 0600))
}

func checkWindowCreationBoundary(t *testing.T, desktop string) {
	t.Helper()
	chrome := filepath.Join(desktop, "internal", "windowchrome")
	files := token.NewFileSet()
	must(t, filepath.WalkDir(desktop, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == chrome {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, imp := range file.Imports {
			pkg, _ := strconv.Unquote(imp.Path.Value)
			if pkg != "github.com/egoist/mygo" {
				continue
			}
			alias := "mygo"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			ast.Inspect(file, func(node ast.Node) bool {
				member, ok := node.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				receiver, ok := member.X.(*ast.Ident)
				if ok && receiver.Name == alias && (member.Sel.Name == "NewWindow" || member.Sel.Name == "NewFlyout") {
					t.Errorf("%s: route mygo.%s through windowchrome", files.Position(member.Pos()), member.Sel.Name)
				}
				return true
			})
		}
		return nil
	}))
}
