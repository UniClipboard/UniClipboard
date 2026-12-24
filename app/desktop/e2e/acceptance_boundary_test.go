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
	// Compile the same source set as the installed role. Allow only the
	// specific model and feature dependencies used by each owner.
	checkDependencies := func(pkg, buildTags string, allow []string) {
		t.Helper()
		graph := run("list", "-deps", "-tags", buildTags, prefix+pkg)
		for dep := range strings.FieldsSeq(graph) {
			if strings.HasPrefix(dep, "github.com/egoist/mygo") {
				t.Fatalf("%s links %s", pkg, dep)
			}
			if strings.HasPrefix(dep, prefix) && dep != prefix+pkg && !slices.Contains(allow, strings.TrimPrefix(dep, prefix)) {
				t.Fatalf("unexpected desktop dependency from %s to %s", pkg, dep)
			}
			if strings.HasPrefix(pkg, "internal/desktopmodel") && (strings.HasSuffix(dep, "/internal/localapi") || strings.HasSuffix(dep, "/internal/localconfig")) {
				t.Fatalf("%s imports %s", pkg, dep)
			}
		}
	}
	noUI := func(pkg string, allow ...string) {
		t.Helper()
		checkDependencies(pkg, launcherTags, allow)
		// A client-only file can introduce a dependency absent from the launcher.
		if helperTags != launcherTags && strings.Contains(resident, prefix+pkg+"\n") {
			checkDependencies(pkg, helperTags, allow)
		}
	}
	const model = "internal/desktopmodel"
	const history = "internal/desktopapp/history"
	const devices = "internal/desktopapp/devices"
	noUI(model)
	noUI(history, model)
	noUI(devices, model)
	const settings = "internal/desktopapp/settings"
	noUI(settings)
	noUI("internal/desktopapp/marketplace", settings)
	noUI("internal/desktopapp/plugins", settings, devices, model)
	noUI("internal/desktopapp/audit", model)
	noUI("internal/desktopapp/cloud", settings, model)
	noUI("internal/desktopapp/about", "internal/announcements")
	noUI("internal/desktopapp/commands")
	noUI("internal/desktopapp/storage", settings, history, model)
	checks = append(checks, "plugin, audit, account, storage and settings page work excludes UI dependencies")
	noUI("internal/desktopapp/refresh", model, devices)
	noUI("internal/desktopapp/delivery", model, model+"/cue")
	noUI(model + "/panel")
	noUI("internal/desktopapp/panel", model+"/panel")
	checks = append(checks, "panel selection, eligibility, merge submission and recovery exclude the native controller and UI")
	noUI("internal/previewhost", model, history)
	noUI("e2e/historydriver", model, history)
	checks = append(checks, "history, previews, settings, devices, delivery and event routing exclude UI dependencies and the shared model excludes service clients")
	noUI(model + "/cue")
	noUI(model + "/stack")
	noUI("internal/desktopapp/cue", model+"/cue")
	noUI("internal/desktopapp/stack", model+"/stack")
	noUI("internal/desktopapp/notifications")
	noUI("internal/desktopapp/update", model, "internal/appupdates")
	noUI("internal/desktopapp/shortcuts", model, "internal/i18n")
	noUI("internal/setupflow", model)
	noUI("internal/lifecycle")
	// Check the opposite direction as well. Borrowed Engine API values can
	// reach the renderer. The Engine runtime and the client cannot.
	for _, pkg := range []string{"internal/cue", "internal/stackui", "internal/setupui", "internal/desktopui/updatewindow"} {
		graph := run("list", "-deps", "-tags", launcherTags, prefix+pkg)
		for dep := range strings.FieldsSeq(graph) {
			if strings.HasPrefix(dep, prefix+"internal/desktopapp/") || dep == prefix+"internal/setupflow" || dep == prefix+"internal/setuphost" || dep == prefix+"internal/lifecycle" || dep == "github.com/uniclipboard/unic/engine" || strings.HasSuffix(dep, "/internal/localapi") || strings.HasSuffix(dep, "/internal/localconfig") {
				t.Fatalf("renderer %s imports %s", pkg, dep)
			}
		}
	}
	checks = append(checks, "role decisions exclude UI libraries and standalone renderers exclude workflows, service clients and runtime configuration")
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
