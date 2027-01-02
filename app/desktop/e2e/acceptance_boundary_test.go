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

// Failure inventory: launcher built twice, Helper links MyGo or windows, launcher embeds the tray,
// demo linked into production, shared renderer imports fixtures,
// i18n depends on UI, missing embedded catalogue, broken demo entry, GUI on help,
// an application window or flyout bypasses the shared chrome package,
// a nested page imports a sibling, a layout or timer links a model, a panel
// or shared binding takes the wrong window contract through an alias, a
// fingerprint view loads the identity key store, or a new renderer goes unchecked.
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
		if name == "unic-helper" {
			for _, dep := range info.Deps {
				if dep.Path == "github.com/egoist/mygo" {
					t.Fatal("installed Helper links MyGo")
				}
			}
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
	for pkg := range strings.FieldsSeq(resident) {
		if pkg == "github.com/egoist/mygo" || strings.HasPrefix(pkg, "github.com/egoist/mygo/") {
			t.Fatalf("resident Helper depends on %s", pkg)
		}
	}
	checks = append(checks, "installed Helper excludes MyGo from the dependency graph and linked modules")
	for dep := range strings.FieldsSeq(resident) {
		for _, forbidden := range []string{"boardui", "internal/desktopui", "internal/desktopkit", "internal/windowchrome", "internal/cue", "internal/stackui", "internal/setupui", "internal/dropui", "internal/setuphost", "internal/desktopdemo"} {
			if dep == prefix+forbidden || strings.HasPrefix(dep, prefix+forbidden+"/") {
				t.Fatalf("resident Helper imports %s", dep)
			}
		}
	}
	checks = append(checks, "separate installed commands keep the resident runtime and window packages apart")
	checkDesktopLayers(t, run, launcherTags, helperTags, resident)
	checks = append(checks,
		"nested UI packages follow their entry, workspace and shared presentation roles",
		"main, panel and shared bindings use only their own window capabilities",
		"all application features, shared models, role decisions and the standalone driver exclude UI dependencies",
		"shared models and renderers exclude workflows, service and relay clients, runtime configuration, credential stores and native adapters",
		"installed and instrumented launchers use the same boundaries and resident dependencies respect Helper tags")
	for _, required := range []string{"internal/desktopui", "internal/i18n"} {
		if !strings.Contains(deps, prefix+required+"\n") {
			t.Fatalf("missing production dependency: %s", required)
		}
	}
	if strings.Contains(deps, prefix+"internal/desktopui/designspec") {
		t.Fatal("production imports DesignSpec tooling")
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
	renderers := []string{"internal/cueview", "internal/cue", "internal/stackui", "internal/setupui", "internal/dropui"}
	// Each list covers the whole transitive UI closure. Go's internal
	// visibility alone still lets a page import a sibling or the shell.
	const ui = "internal/desktopui"
	const part = ui + "/internal/"
	allowed := map[string][]string{
		ui:                   {part + "audit", part + "devices", part + "history", part + "plugins", part + "settings", part + "frame", part + "browse", part + "wake", part + "opening", ui + "/reportui", "internal/dropui"},
		part + "devices":     {part + "frame"},
		part + "audit":       {part + "frame"},
		part + "plugins":     {part + "frame"},
		part + "settings":    {part + "frame", ui + "/reportui", "internal/dropui"},
		ui + "/reportui":     nil,
		part + "history":     {part + "frame", part + "browse"},
		part + "frame":       nil,
		part + "browse":      nil,
		part + "wake":        nil,
		part + "opening":     {part + "browse", part + "wake"},
		ui + "/panel":        {part + "browse", part + "wake", part + "opening"},
		ui + "/updatewindow": nil,
	}
	checkWorkspaceImports(t)
	// A feature may call only its own collaborators. The window owner and
	// the driver compose these features without native or rendering packages.
	collaborators := map[string][]string{
		app + "cue":         {"internal/cueview", "internal/i18n", "internal/nativekey"},
		app + "about":       {"internal/announcements"},
		app + "cloud":       {app + "settings"},
		app + "marketplace": {app + "settings"},
		app + "plugins":     {app + "devices", app + "settings"},
		app + "refresh":     {app + "devices"},
		app + "shortcuts":   {"internal/i18n"},
		app + "storage":     {app + "settings", app + "history"},
		app + "update":      {"internal/appupdates"},
	}
	visual := []string{"boardui", "internal/appicons", "internal/desktopkit", "internal/display", "internal/i18n", "internal/shortcutkey", "internal/nativekey", "internal/keycap", "internal/cueview", "internal/windowchrome", "internal/cue"}
	isModel := func(pkg string) bool { return pkg == model || strings.HasPrefix(pkg, model+"/") }
	packages := []string{ui + "/...", app + "...", model + "/...", "internal/setupflow", "internal/lifecycle", "internal/previewhost", "e2e/historydriver"}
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
			if pkg == ui+"/designspec" {
				continue
			}
			links, classified := allowed[pkg]
			if strings.HasPrefix(pkg, ui+"/") && !classified {
				t.Fatalf("unclassified renderer %s (%s)", pkg, tags)
			}
			renderer := classified || slices.Contains(renderers, pkg)
			for dep := range strings.FieldsSeq(deps) {
				if !renderer && strings.HasPrefix(dep, "github.com/egoist/mygo") {
					t.Fatalf("%s (%s) links %s", pkg, tags, dep)
				}
				if renderer || isModel(pkg) {
					if strings.HasPrefix(dep, module+"app/service/") {
						t.Fatalf("%s (%s) links %s", pkg, tags, dep)
					}
					switch strings.TrimPrefix(dep, module) {
					case "engine", "internal/localapi", "internal/localconfig", "internal/relayclient", "internal/observability",
						"internal/identity", "internal/cloudauth", "internal/tcnet", "internal/v1migration":
						t.Fatalf("%s (%s) links %s", pkg, tags, dep)
					}
				}
				other, local := strings.CutPrefix(dep, prefix)
				if classified && pkg != ui && pkg != ui+"/panel" && pkg != part+"opening" && other == model+"/window" {
					t.Fatalf("%s (%s) links the full window contract", pkg, tags)
				}
				if (pkg == part+"frame" || pkg == part+"wake") && isModel(other) {
					t.Fatalf("%s (%s) links a model through %s", pkg, tags, other)
				}
				if classified && pkg != ui+"/panel" && other == "internal/windowchrome" {
					t.Fatalf("%s (%s) links window chrome outside the panel host", pkg, tags)
				}
				if !local || isModel(other) || slices.Contains(links, other) {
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

// A package dependency cannot distinguish Desktop, Panel and Browser.
// Check the selectors in all production files, including platform variants.
func checkWorkspaceImports(t *testing.T) {
	t.Helper()
	allowed := map[string][]string{
		".":                {"Desktop", "Workspace", "Observer", "Metadata"},
		"panel":            {"Panel", "Observer", "Metadata"},
		"internal/opening": {"Browser", "Events"},
	}
	for dir, members := range allowed {
		base := filepath.Join("..", "internal", "desktopui", dir)
		files, err := filepath.Glob(filepath.Join(base, "*.go"))
		must(t, err)
		if len(files) == 0 {
			t.Fatalf("empty renderer %s", dir)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			must(t, err)
			for _, imp := range parsed.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				must(t, err)
				if path != "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window" {
					continue
				}
				local := "window"
				if imp.Name != nil {
					local = imp.Name.Name
				}
				switch local {
				case ".":
					t.Fatalf("dot import of window in %s", file)
				case "_":
					t.Fatalf("blank import of window in %s", file)
				}
				ast.Inspect(parsed, func(node ast.Node) bool {
					if sel, ok := node.(*ast.SelectorExpr); ok {
						id, ok := sel.X.(*ast.Ident)
						if ok && id.Name == local && !slices.Contains(members, sel.Sel.Name) {
							t.Fatalf("unexpected window.%s in %s", sel.Sel.Name, file)
						}
					}
					return true
				})
			}
		}
	}
}
