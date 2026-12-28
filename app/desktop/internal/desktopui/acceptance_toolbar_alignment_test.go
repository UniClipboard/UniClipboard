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
	// A moving search field can cross the close button before reaching
	// its final position. Check the entry frames with a compact caption.
	t.Run("narrow-search-motion", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		if runtime.GOOS != "darwin" {
			attachWindowsControls(d)
		}
		tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{})
		t.Cleanup(tt.Close)
		const scale = 2
		tt.SetScale(scale)
		if runtime.GOOS == "darwin" {
			tt.SetTitleBar(ui.TitleBar{Height: desktopkit.DefaultShellChrome().TitleBarHeight, Left: 74})
		}
		tt.Frame()
		if err := tt.Click("搜索历史"); err != nil {
			t.Fatal(err)
		}
		var fixed ui.Rect
		for frame := range 11 {
			if frame > 0 {
				tt.Frame()
			}
			field, found := tt.AccessByRole(ui.RoleSearch, "")
			closeButton, shown := tt.AccessByRole(ui.RoleButton, "收起搜索")
			if !found || !shown || field.Offscreen || closeButton.Offscreen {
				t.Fatal("narrow search or close button missing during entry")
			}
			if frame == 0 {
				fixed = closeButton.Bounds
			}
			if closeButton.Bounds != fixed {
				t.Errorf("close button moved on frame %d: %v to %v", frame, fixed, closeButton.Bounds)
			}
			// The first software frame is already 16 ms into the slide.
			// Retain a visible pixel even between adjacent hit targets.
			if gap := closeButton.Bounds.X - field.Bounds.X - field.Bounds.W; gap*scale < 1 {
				t.Errorf("frame %d leaves %.3f pixels between search and close", frame, gap*scale)
			}
			results[fmt.Sprintf("narrow-search-motion/%d", frame)] = map[string]ui.Rect{"search": field.Bounds, "close": closeButton.Bounds}
			assertToolbarNoOverlap(t, tt, "工具栏", 600)
			if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" && (frame == 0 || frame == 10) {
				proof.SavePNG(t, filepath.Join(dir, fmt.Sprintf("narrow-search-%02d.png", frame)), tt.Image())
			}
		}
	})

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
