package desktopui

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure inventory: toolbar shrinks under body pressure; asymmetric vertical
// insets; expanded search pushes commands outside compact windows; menu hit
// targets lose alignment. Drive the complete history view at supported sizes.
func scenarioToolbarAlignment(t *testing.T) {
	results := map[string]map[string]ui.Rect{}
	rimResults := map[string]map[string]float64{}
	defer func() {
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Error(err)
				return
			}
			b, err := json.MarshalIndent(map[string]any{"geometry": results, "visible_control_pixels": rimResults}, "", "  ")
			if err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(filepath.Join(dir, "toolbar-alignment.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	// The inline editor can become too narrow when the heading, grid slider,
	// and caption buttons all share the toolbar. Typing must leave space to edit.
	t.Run("inline-search-with-caption-controls", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		d.live.Browse.Layout = "grid"
		attachWindowsControls(d)
		tt := ui.NewTesterWith(func() { d.view() }, 1080, 600, ui.TesterOptions{})
		modifier := ui.Ctrl
		if runtime.GOOS == "darwin" {
			modifier = ui.Cmd
		}
		tt.Key(modifier, ui.KeyF)
		tt.Advance(350 * time.Millisecond)
		query := "HTTP 服务示例"
		tt.Type(query)
		proof.Capture(t, tt)
		input, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史")
		results["inline-search-with-caption-controls"] = map[string]ui.Rect{"input": input.Bounds}
		if !ok || input.Bounds.W < 120 || d.live.Browse.Search.Query != query {
			t.Errorf("inline search after typing: input=%+v query=%q", input.Bounds, d.live.Browse.Search.Query)
		}
		assertToolbarNoOverlap(t, tt, "工具栏", 1080)
	})

	for _, width := range []int{600, 800, 1100, 1440} {
		height := 480
		if width == 1100 {
			height = 720
		}
		scale := float32(1)
		if width == 600 || width == 1100 {
			scale = 2
		}
		for _, layout := range []string{"list", "grid"} {
			for _, expanded := range []bool{false, true} {
				for _, theme := range []string{"dark", "light"} {
					name := fmt.Sprintf("%s/%dx%d/scale%.0f/%s/search%t", theme, width, height, scale, layout, expanded)
					t.Run(name, func(t *testing.T) {
						d := newFixtureDesktop(t, "history", theme)
						d.live.Browse.Layout = layout
						tt := ui.NewTesterWith(func() { d.view() }, float32(width), float32(height), ui.TesterOptions{Dark: theme == "dark"})
						tt.SetScale(scale)
						if expanded {
							tt.Key(ui.Cmd, ui.KeyF)
							tt.Advance(350 * time.Millisecond)
						}
						proof.Capture(t, tt)
						layoutGrp, ok := tt.AccessByRole(ui.RoleGroup, "显示方式")
						if !ok {
							t.Fatal("layout switcher missing")
						}
						results[name] = map[string]ui.Rect{"layout": layoutGrp.Bounds}
						bar, ok := tt.AccessByRole(ui.RoleToolbar, "工具栏")
						if !ok {
							t.Fatal("toolbar missing")
						}
						results[name]["toolbar"] = bar.Bounds
						if theme == "light" {
							// Retain a pixel visibility assertion for every command, but
							// sample the actual BoardUI controls. A removed glass capsule
							// outline is not part of the unified source reference.
							frames := map[string]ui.Rect{}
							for _, target := range []struct {
								role ui.AccessRole
								name string
							}{
								{ui.RoleGroup, "显示方式"}, {ui.RoleSearch, ""},
							} {
								info, ok := tt.AccessByRole(target.role, target.name)
								if !ok {
									t.Fatalf("toolbar control missing: %v %q", target.role, target.name)
								}
								frames[string(target.role)+":"+target.name] = info.Bounds
							}
							rimResults[name] = map[string]float64{}
							im := tt.Image()
							for label, frame := range frames {
								background := im.RGBAAt(int((frame.X+frame.W/2)*scale), int((frame.Y-5)*scale))
								visible := 0
								for y := int(frame.Y * scale); y < int((frame.Y+frame.H)*scale); y++ {
									for x := int(frame.X * scale); x < int((frame.X+frame.W)*scale); x++ {
										ink := im.RGBAAt(x, y)
										delta := absBoardUIChannel(int(ink.R)-int(background.R)) + absBoardUIChannel(int(ink.G)-int(background.G)) + absBoardUIChannel(int(ink.B)-int(background.B))
										if delta >= 36 {
											visible++
										}
									}
								}
								rimResults[name][label] = float64(visible)
								if visible < 12 {
									t.Errorf("light BoardUI control is not visible: %s pixels=%d", label, visible)
								}
							}
						}

						if expanded {
							search, ok := tt.AccessByRole(ui.RoleSearch, "")
							if !ok {
								t.Fatal("search missing")
							}
							input, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史")
							if !ok {
								t.Fatal("search input missing")
							}
							b, frame := input.Bounds, search.Bounds
							if b.X < frame.X || b.X+b.W > frame.X+frame.W || b.Y < frame.Y || b.Y+b.H > frame.Y+frame.H {
								t.Errorf("search hit target outside visible field: input=%+v field=%+v", b, frame)
							}
						}

						chrome := desktopkit.DefaultShellChrome()
						if math.Abs(float64(bar.Bounds.H-chrome.TitleBarHeight)) > .1 {
							t.Errorf("toolbar height=%v, want %v", bar.Bounds.H, chrome.TitleBarHeight)
						}
						minInset := min(float32(8), (chrome.TitleBarHeight-32)/2)
						for _, a := range tt.AccessAll() {
							if a.Name != "显示方式" && a.Role != ui.RoleSearch {
								continue
							}
							results[name][string(a.Role)+":"+a.Name] = a.Bounds
							b := a.Bounds
							if b.X < bar.Bounds.X || b.X+b.W > bar.Bounds.X+bar.Bounds.W+.1 || b.Y < bar.Bounds.Y+minInset-.1 || b.Y+b.H > bar.Bounds.Y+bar.Bounds.H-minInset+.1 {
								t.Errorf("%s outside toolbar insets: control=%+v toolbar=%+v", a.Name, b, bar.Bounds)
							}
						}
					})
				}
			}
		}
	}
}
