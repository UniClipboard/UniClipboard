package e2e

import (
	"debug/buildinfo"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Failure inventory: launcher built twice, Helper links windows, launcher embeds the tray,
// demo linked into production, shared renderer imports fixtures,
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
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	must(t, os.MkdirAll(private, 0o700))
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	race := runtime.GOOS != "windows" || runtime.GOARCH != "arm64"
	binaries := buildDesktopPair(t, root, private, suffix, "", race)
	// Inspect the installed programs and reuse their actual tags, including
	// the builder's client-only options. An untagged launcher includes the tray.
	tags := func(name string) string {
		t.Helper()
		info, err := buildinfo.ReadFile(filepath.Join(private, name+suffix))
		must(t, err)
		if info.Path != prefix+"cmd/"+name {
			t.Fatalf("%s built from %s", name, info.Path)
		}
		for _, setting := range info.Settings {
			if setting.Key == "-tags" {
				return setting.Value
			}
		}
		t.Fatalf("missing build tags for %s", name)
		return ""
	}
	launcherTags := tags("unic-desktop")
	deps := run("list", "-deps", "-tags", launcherTags, prefix+"cmd/unic-desktop")
	if strings.Contains(deps, prefix+"internal/helper\n") {
		t.Fatal("installed launcher imports the resident runtime")
	}
	helperTags := tags("unic-helper")
	resident := run("list", "-deps", "-tags", helperTags, prefix+"cmd/unic-helper")
	if !strings.Contains(resident, prefix+"internal/helper\n") {
		t.Fatal("missing resident runtime")
	}
	for _, forbidden := range []string{"boardui", "internal/desktopui", "internal/desktopkit", "internal/windowchrome", "internal/cue", "internal/stackui", "internal/cue/window", "internal/stackui/window", "internal/setupui", "internal/setuphost", "internal/desktopui/updatewindow", "internal/desktopdemo"} {
		if strings.Contains(resident, prefix+forbidden+"\n") {
			t.Fatalf("resident Helper imports %s", forbidden)
		}
	}
	checks = append(checks, "separate installed commands keep the resident runtime and window packages apart")
	checkDesktopLayers(t, run, launcherTags, helperTags, resident)
	checks = append(checks,
		"all application features, shared models, role decisions and the standalone driver exclude UI dependencies",
		"shared models and renderers exclude workflows, service and relay clients, runtime configuration and native adapters",
		"installed and instrumented launchers use the same boundaries and resident dependencies respect Helper tags")
	for _, required := range []string{"internal/desktopui", "internal/i18n"} {
		if !strings.Contains(deps, prefix+required+"\n") {
			t.Fatalf("missing production dependency: %s", required)
		}
	}
	if strings.Contains(deps, prefix+"internal/desktopdemo") {
		t.Fatal("production imports demo code")
	}
	checks = append(checks, "production uses desktopui and i18n without desktopdemo")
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
	path := filepath.Join(private, "unic-desktop-demo"+suffix)
	build := []string{"build"}
	if race {
		build = append(build, "-race")
	}
	run(append(build, "-o", path, "./app/desktop/cmd/unic-desktop-demo")...)
	binaries["unic-desktop-demo"] = hash(t, path)
	checks = append(checks, "production and demo commands build independently")
	cmd := exec.Command(path, "--help")
	out, err := cmd.CombinedOutput()
	must(t, err)
	if !strings.Contains(string(out), "-page") || !strings.Contains(string(out), "-theme") {
		t.Fatalf("missing demo help: %s", out)
	}
	checks = append(checks, "demo help exits without opening a native window")
	for _, page := range []string{"setup", "unlock", "startup", "recovery"} {
		cmd := exec.Command(path, "--page", page)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unknown demo page") {
			t.Fatalf("removed page %s accepted: %v %s", page, err, out)
		}
	}
	checks = append(checks, "removed entry pages remain rejected by the independent demo command")

	manifest := map[string]any{"status": "passed", "checks": checks, "binary_sha256": binaries, "native_window_opened": false}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(private, "manifest.json"), raw, 0600))
}

// Inspect whole dependency closures. A new model or application package must
// satisfy the boundary even before it is reachable from an installed command.
func checkDesktopLayers(t *testing.T, run func(...string) string, launcher, helper, resident string) {
	t.Helper()
	const module = "github.com/uniclipboard/unic/"
	const prefix = module + "app/desktop/"
	const model = "internal/desktopmodel"
	const app = "internal/desktopapp/"
	renderers := []string{"internal/desktopui", "internal/cue", "internal/stackui", "internal/setupui", "internal/desktopui/updatewindow"}
	// A feature may call only its own collaborators. The window owner and
	// the driver compose these features without native or rendering packages.
	collaborators := map[string][]string{
		app + "about":       {"internal/announcements"},
		app + "cloud":       {app + "settings"},
		app + "marketplace": {app + "settings"},
		app + "plugins":     {app + "devices", app + "settings"},
		app + "refresh":     {app + "devices"},
		app + "shortcuts":   {"internal/i18n"},
		app + "storage":     {app + "settings", app + "history"},
		app + "update":      {"internal/appupdates"},
	}
	visual := []string{"boardui", "internal/appicons", "internal/desktopkit", "internal/display", "internal/i18n", "internal/shortcutkey", "internal/windowchrome", "internal/cue"}
	isModel := func(pkg string) bool { return pkg == model || strings.HasPrefix(pkg, model+"/") }
	packages := []string{app + "...", model + "/...", "internal/setupflow", "internal/lifecycle", "internal/previewhost", "e2e/historydriver"}
	packages = append(packages, renderers...)
	for _, tags := range []string{launcher, launcher + ",bench_probe", helper} {
		args := []string{"list", "-tags", tags, "-f", "{{.ImportPath}} {{join .Deps \" \"}}"}
		for _, pkg := range packages {
			args = append(args, prefix+pkg)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(run(args...)), "\n") {
			path, deps, ok := strings.Cut(line, " ")
			if !ok || !strings.HasPrefix(path, prefix) {
				t.Fatalf("missing package dependency list for %q", path)
			}
			if tags == helper && helper != launcher && !strings.Contains(resident, path+"\n") {
				continue
			}
			pkg := strings.TrimPrefix(path, prefix)
			renderer := slices.Contains(renderers, pkg)
			for dep := range strings.FieldsSeq(deps) {
				if !renderer && strings.HasPrefix(dep, "github.com/egoist/mygo") {
					t.Fatalf("%s (%s) links %s", pkg, tags, dep)
				}
				if renderer || isModel(pkg) {
					switch strings.TrimPrefix(dep, module) {
					case "engine", "internal/localapi", "internal/localconfig", "internal/relayclient", "internal/observability":
						t.Fatalf("%s (%s) links %s", pkg, tags, dep)
					}
				}
				other, local := strings.CutPrefix(dep, prefix)
				if !local || isModel(other) {
					continue
				}
				if renderer && slices.Contains(visual, other) || slices.Contains(collaborators[pkg], other) {
					continue
				}
				if (pkg == app+"window" || pkg == "e2e/historydriver") && (strings.HasPrefix(other, app) || other == "internal/announcements" || other == "internal/appupdates") {
					continue
				}
				t.Fatalf("unexpected desktop dependency from %s (%s) to %s", pkg, tags, dep)
			}
		}
	}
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
