package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
)

// Failure cases: accidentally starting App.Run; exporting the old desktop
// composition; taking a frame before preview delay; exporting the wrong menu
// or grid state; clipping either window; omitting source identity.
// This opt-in E2E export uses the existing Tester.Image PNG path. Each image
// combines the real history and satellite rasters on a neutral canvas. It
// never opens a native window and is not native window-manager evidence.
func scenarioQuickPanelScreenshots(t *testing.T) {
	dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS")
	if dir == "" {
		t.Fatal("UNIC_DESKTOP_E2E_CASE_ARTIFACTS is required")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	head := os.Getenv("UNIC_DESKTOP_E2E_SOURCE_HEAD")
	type screenshot struct {
		File, Theme, Scenario, SHA256 string
		Width, Height, Scale          int
		History, Satellite            ui.Rect
	}
	receipt := struct {
		SourceSHA256       map[string]string
		SourceHEAD         string
		Reference          string
		Method             string
		NativeWindowOpened bool
		Screenshots        []screenshot
	}{SourceHEAD: head, Reference: quickPanelReference, Method: "mygo Tester.Image; two separately rendered views composed at 2x scale", NativeWindowOpened: false}
	receipt.SourceSHA256 = map[string]string{}
	var sources []string
	err := filepath.WalkDir("..", func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && (filepath.Ext(path) == ".go" || filepath.Ext(path) == ".gif") {
			rel, err := filepath.Rel("..", path)
			if err != nil {
				return err
			}
			sources = append(sources, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sources = append(sources, "../stackui/view.go", "../quickpanel/native_windows.go", "../../../../go.mod", "../../../../go.sum")
	for _, source := range sources {
		content, err := os.ReadFile(filepath.Join("..", source))
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(content)
		receipt.SourceSHA256[filepath.ToSlash(source)] = hex.EncodeToString(hash[:])
	}
	t.Run("localized-hints", func(t *testing.T) { checkFloatingHints(t, dir) })
	const scale = 2
	for _, theme := range []string{"light", "dark"} {
		for _, scenario := range []string{"history", "actions", "images"} {
			t.Run(scenario+"-"+theme, func(t *testing.T) {
				p := newFixtureQuick(t, theme, "history")
				options := ui.TesterOptions{Dark: theme == "dark"}
				history := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, options)
				proof.Capture(t, history)
				history.SetScale(scale)
				history.Advance(510 * time.Millisecond)
				width, height := 400, 240
				switch scenario {
				case "actions":
					history.Key(ui.Cmd, ui.KeyK)
					if p.menu != "main" {
						t.Fatal("actions did not open")
					}
					width, height = p.SatelliteSize()
				case "images":
					history.Type("/图片")
					history.Key(0, ui.KeyTab)
					history.Advance(310 * time.Millisecond)
					// The filtered result starts the preview timer.
					proof.WaitView(t, history, func() bool {
						row := p.active()
						return p.search().KindLabel() == "图片" && row != nil && row.kind == panelmodel.Image && p.quickImageAvailable(*row)
					})
					selectedID := p.active().id
					history.Advance(510 * time.Millisecond)
					if p.previewID != selectedID {
						t.Fatalf("image preview ID = %q, want %q", p.previewID, selectedID)
					}
					height = 310
				}
				if p.previewID == "" && p.menu == "" {
					t.Fatal("preview not ready")
				}
				satellite := ui.NewTesterWith(p.DrawSatellite, float32(width), float32(height), options)
				proof.Capture(t, satellite)
				satellite.SetScale(scale)
				satellite.Advance(160 * time.Millisecond)
				if scenario == "actions" && runtime.GOOS == "darwin" {
					texts := satellite.Texts()
					at := slices.Index(texts, "D")
					if at < 2 || !slices.Equal(texts[at-2:at+1], []string{"⇧", "⌘", "D"}) || satellite.HasExactText("⇧⌘D") {
						t.Fatal("Send To must show three separate keys")
					}
				}
				// The first selected row is near the top. Include the satellite's
				// centered placement even when its top extends above the history.
				previewY := int(p.anchor.Y+p.anchor.H/2) - height/2
				top := min(0, previewY)
				bottom := max(qpPanelHeight, previewY+height)
				pad, gap := 16, 8
				canvas := image.NewRGBA(image.Rect(0, 0, (pad*2+qpPanelWidth+gap+width)*scale, (pad*2+bottom-top)*scale))
				backdrop := color.RGBA{235, 236, 239, 255}
				if theme == "dark" {
					backdrop = color.RGBA{20, 21, 24, 255}
				}
				draw.Draw(canvas, canvas.Bounds(), image.NewUniform(backdrop), image.Point{}, draw.Src)
				historyPoint := image.Pt(pad*scale, (pad-top)*scale)
				satellitePoint := image.Pt((pad+qpPanelWidth+gap)*scale, (pad+previewY-top)*scale)
				panelImage, previewImage := history.Image(), satellite.Image()
				if runtime.GOOS == "darwin" && (scenario == "history" || scenario == "images") {
					checkShortcuts := func(phase string) {
						t.Helper()
						for _, digit := range "123456789" {
							key := "⌘" + string(digit)
							if !history.HasExactText(key) {
								t.Fatalf("missing result shortcut %s %s", key, phase)
							}
						}
					}
					checkShortcuts("before Command")
					history.HoldModifiers(ui.Cmd)
					checkShortcuts("while holding Command")
					proof.SavePNG(t, filepath.Join(dir, scenario+"-command-"+theme+".png"), history.Image())
					history.HoldModifiers(0)
					checkShortcuts("after releasing Command")
				}
				if panelImage.Bounds().Dx() != qpPanelWidth*scale || previewImage.Bounds().Dx() != width*scale {
					t.Fatal("unexpected raster scale")
				}
				draw.Draw(canvas, panelImage.Bounds().Add(historyPoint), panelImage, image.Point{}, draw.Over)
				draw.Draw(canvas, previewImage.Bounds().Add(satellitePoint), previewImage, image.Point{}, draw.Over)
				name := scenario + "-" + theme + ".png"
				file, err := os.Create(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(file, canvas); err != nil {
					_ = file.Close()
					t.Fatal(err)
				}
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
				bytes, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				hash := sha256.Sum256(bytes)
				receipt.Screenshots = append(receipt.Screenshots, screenshot{File: name, Theme: theme, Scenario: scenario, SHA256: hex.EncodeToString(hash[:]), Width: canvas.Bounds().Dx(), Height: canvas.Bounds().Dy(), Scale: scale, History: ui.Rect{X: float32(historyPoint.X), Y: float32(historyPoint.Y), W: float32(panelImage.Bounds().Dx()), H: float32(panelImage.Bounds().Dy())}, Satellite: ui.Rect{X: float32(satellitePoint.X), Y: float32(satellitePoint.Y), W: float32(width * scale), H: float32(height * scale)}})
			})
		}
	}
	if t.Failed() {
		return
	}
	data, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screenshots.json"), append(data, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
}

// Failure cases include untranslated fallback text, a stale language after
// switching, a translated application name and a paste hint without a target.
func checkFloatingHints(t *testing.T, dir string) {
	p := newFixtureQuick(t, "dark", "history")
	target := p.live.system.(*quickpanel.Controller)
	snap := stack.Snapshot{Active: true, Mode: stack.ModeEmptyCollect, Capacity: 50, ShortcutsActive: true, ExitKey: "escape"}
	w, h := stackui.WindowSize(stack.DisplayCursorStack, snap)
	settings := fixtureSession(p.live.binding).Settings
	for _, lang := range []string{"en", "zh-CN", "de", "ru", "pt-BR", "ja"} {
		snapshot := *settings.Current()
		snapshot.Config.Desktop.Language = lang
		settings.Observe(snapshot)
		options := ui.TesterOptions{Dark: true}
		panel := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, options)
		stack := ui.NewTesterWith(func() {
			stackui.Render(stack.DisplayCursorStack, snap, stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}, lang, stackui.Callbacks{})
		}, float32(w), float32(h), options)
		for name, tt := range map[string]*ui.Tester{"panel": panel, "stack": stack} {
			tt.SetScale(2)
			tt.Frame()
			proof.SavePNG(t, filepath.Join(dir, name+"-"+lang+".png"), tt.Image())
		}
		if !panel.HasText(i18n.Translate(lang, "粘贴到原应用")) {
			t.Errorf("%s: wrong fallback label %q", lang, p.pasteTargetLabel())
		}
		if !stack.HasText("Esc " + i18n.Translate(lang, "退出")) {
			t.Errorf("%s: missing localized exit hint", lang)
		}
	}
	target.TargetName = "Editor"
	if p.pasteTargetLabel() != p.tr("粘贴到 ")+"Editor" {
		t.Error("named target changed")
	}
	target.CanPaste = false
	if p.pasteTargetLabel() != p.tr("复制到剪贴板") {
		t.Error("unavailable target offered paste")
	}
}
