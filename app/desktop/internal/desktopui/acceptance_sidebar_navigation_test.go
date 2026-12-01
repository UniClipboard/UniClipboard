package desktopui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
)

// Failure inventory: hovered and selected rows paint identically; a hover
// mutates the filter; two rows expose selection; a scrollbar covers row counts;
// overflow pushes the fixed footer out; tag/all selection stops filtering.
// The keyboard focus ring can be invisible, clipped, or painted outside its row.
// Footer buttons can diverge in width, move with the scroll, or open the wrong page.
// Back can stay in the scrolling rows, overlap caption controls, lose its Esc hint,
// or fail to return to history by click or by Escape with no control focused.
// Drive the complete history fixture, including its actual sidebar and scroll.
func scenarioSidebarNavigation(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme+"/devices", func(t *testing.T) { checkSidebarDevices(t, theme) })
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("%s/scale%.0f", theme, scale), func(t *testing.T) {
				d := newDemo("history", theme)
				for i := 0; i < 24; i++ {
					d.devices = append(d.devices, device{id: fmt.Sprintf("overflow-%d", i), name: fmt.Sprintf("Sidebar overflow device %d", i)})
				}
				tt := ui.NewTesterWith(d.view, 1100, 900, ui.TesterOptions{Dark: theme == "dark"})
				tt.SetScale(scale)
				tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
				proof.Capture(t, tt)
				row := func(label string) ui.Rect {
					t.Helper()
					a, ok := tt.AccessByRole(ui.RoleListItem, label)
					if !ok {
						t.Fatalf("sidebar row missing: %s", label)
					}
					return a.Bounds
				}
				all, work := row("全部项目, 22"), row("工作, 3")
				// Overall layout: unified 250-DIP single-column sidebar with symmetric 12-DIP
				// leading margin (X=12), compact 30-DIP rows, and 12-DIP trailing scrollbar lane (right edge=238).
				if all.X != 12 || all.H != 30 || work.X != all.X || work.H != all.H || all.X+all.W != 238 {
					t.Errorf("sidebar has asymmetric padding or inconsistent row density: all=%+v tag=%+v", all, work)
				}
				for _, label := range []string{"文本, 20", "图片, 1", "文件, 1"} {
					if _, ok := tt.AccessByRole(ui.RoleListItem, label); !ok {
						t.Errorf("default content tag missing from the sidebar: %s", label)
					}
				}
				for _, label := range []string{"文件夹", "代码", "链接", "邮箱地址", "颜色", "版本号", "UUID", "IPv4 地址"} {
					if _, ok := tt.AccessByRole(ui.RoleListItem, label); ok {
						t.Errorf("optional content tag visible by default: %s", label)
					}
				}
				toggle, ok := tt.AccessByRole(ui.RoleButton, "切换侧栏")
				if !ok || toggle.Bounds.W != 28 || toggle.Bounds.H != 28 {
					t.Errorf("sidebar toggle must retain its 28-DIP hit target: %+v", toggle.Bounds)
				}
				if runtime.GOOS == "darwin" {
					if toggle.Bounds.X+toggle.Bounds.W != 238 {
						t.Errorf("macOS toggle is misaligned with navigation right edge: %+v", toggle.Bounds)
					}
				} else {
					bar, found := tt.AccessByRole(ui.RoleToolbar, "工具栏")
					if !found || toggle.Bounds.X != bar.Bounds.X+16 || toggle.Bounds.Y < bar.Bounds.Y || toggle.Bounds.Y+toggle.Bounds.H > bar.Bounds.Y+bar.Bounds.H {
						t.Errorf("host toolbar toggle is outside its leading inset: toggle=%+v toolbar=%+v", toggle.Bounds, bar.Bounds)
					}
				}
				action, ok := tt.AccessByRole(ui.RoleButton, "管理标签")
				if !ok || action.Bounds.W != 24 || action.Bounds.H != 24 {
					t.Errorf("section action is oversized: %+v", action.Bounds)
				}
				pinned := row("已收藏, 1")
				if action.Bounds.Y < pinned.Y+pinned.H+12 {
					t.Errorf("sidebar sections run together: pinned=%+v action=%+v", pinned, action.Bounds)
				}
				var tagLabel ui.Rect
				for _, a := range tt.AccessAll() {
					if a.Role != ui.RoleText || a.Bounds.X >= 250 {
						continue
					}
					if a.Name == "工作" {
						tagLabel = a.Bounds
					}
				}
				more, ok := tt.AccessByRole(ui.RoleButton, fmt.Sprintf("全部标签 · %d", len(d.tags)))
				if !ok || more.Bounds.Y+more.Bounds.H > 900 {
					t.Fatal("More must be visible for text alignment capture")
				}
				// Native buttons flatten their text into the accessible name. Measure
				// the actual rendered ink instead of requiring a duplicate AX text node.
				pixels := tt.Image()
				bg := pixels.RGBAAt(int((more.Bounds.X+2)*scale), int((more.Bounds.Y+2)*scale))
				inkLeft := more.Bounds.X + more.Bounds.W
				for x := int(more.Bounds.X * scale); x < int((more.Bounds.X+more.Bounds.W)*scale); x++ {
					found := false
					for y := int((more.Bounds.Y + 2) * scale); y < int((more.Bounds.Y+more.Bounds.H-2)*scale); y++ {
						p := pixels.RGBAAt(x, y)
						if absBoardUIChannel(int(p.R)-int(bg.R))+absBoardUIChannel(int(p.G)-int(bg.G))+absBoardUIChannel(int(p.B)-int(bg.B)) > 60 {
							found = true
							break
						}
					}
					if found {
						inkLeft = float32(x) / scale
						break
					}
				}
				if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
					name := fmt.Sprintf("sidebar-layout-%s-%.0fx", theme, scale)
					f, err := os.Create(filepath.Join(dir, name+".png"))
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(f, pixels); err != nil {
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					data, err := json.MarshalIndent(map[string]any{"all": all, "tag": work, "section_action": action.Bounds, "more": more.Bounds, "tag_label": tagLabel, "more_first_ink": inkLeft}, "", "  ")
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0644); err != nil {
						t.Fatal(err)
					}
				}
				if tagLabel.W == 0 || inkLeft < tagLabel.X-3 || inkLeft > tagLabel.X+3 {
					t.Errorf("More is not aligned with navigation labels: tag=%+v firstInk=%v", tagLabel, inkLeft)
				}
				for _, target := range []struct {
					name, label string
					role        ui.Role
					bounds      ui.Rect
				}{
					{"all-items", "全部项目, 22", ui.RoleListItem, all},
					{"all-tags", more.Name, ui.RoleButton, more.Bounds},
				} {
					t.Run("keyboard-focus/"+target.name, func(t *testing.T) {
						proof.Capture(t, tt)
						var focused ui.AccessInfo
						for range 12 {
							tt.Key(0, ui.KeyTab)
							focused, _ = tt.AccessByRole(target.role, target.label)
							if focused.Focused {
								break
							}
						}
						if !focused.Focused {
							t.Fatalf("Tab did not reach %q", target.label)
						}
						if focused.Bounds != target.bounds {
							t.Fatalf("keyboard focus moved the row from %+v to %+v", target.bounds, focused.Bounds)
						}
						ring := (boardui.Kit{Dark: theme == "dark"}).Color("border-focus-ring")
						ink := color.RGBA{R: ring.R, G: ring.G, B: ring.B, A: ring.A}
						frame := tt.Image()
						bounds := focused.Bounds
						for _, edge := range []struct {
							name         string
							x, y, dx, dy float32
						}{
							{"left", bounds.X, bounds.Y + bounds.H/2, 1, 0},
							{"top", bounds.X + bounds.W/2, bounds.Y, 0, 1},
							{"right", bounds.X + bounds.W, bounds.Y + bounds.H/2, -1, 0},
							{"bottom", bounds.X + bounds.W/2, bounds.Y + bounds.H, 0, -1},
						} {
							at := func(inset float32) color.RGBA {
								return frame.RGBAAt(int((edge.x+inset*edge.dx)*scale), int((edge.y+inset*edge.dy)*scale))
							}
							if inside, outside := at(2), at(-3); inside != ink || outside == ink {
								t.Errorf("%s focus ring: inside=%v outside=%v want ring=%v inside only", edge.name, inside, outside, ink)
							}
						}
					})
				}
				tt.SetSize(1100, 480)
				tt.Move(work.X+work.W/2, work.Y+work.H/2)
				tt.Frame()
				if d.nav.Value != "all" || d.tag != "" {
					t.Fatal("hover changed history filter")
				}
				image := tt.Image()
				selected := image.RGBAAt(int((all.X+3)*scale), int((all.Y+all.H/2)*scale))
				hovered := image.RGBAAt(int((work.X+3)*scale), int((work.Y+work.H/2)*scale))
				if selected == hovered {
					t.Errorf("hover and selected navigation paint are identical: %v", selected)
				}
				var scroll ui.Rect
				for _, a := range tt.AccessAll() {
					if a.Role == ui.RoleScroll && a.Bounds.X < 250 && a.Bounds.W > 100 {
						scroll = a.Bounds
						break
					}
				}
				if scroll.W == 0 {
					t.Fatal("sidebar scroll viewport missing")
				}
				if all.X+all.W > scroll.X+scroll.W-12 {
					t.Errorf("sidebar row overlaps scrollbar gutter: row=%+v scroll=%+v", all, scroll)
				}
				footerLabels := [...]string{"设备, 2", "插件", "设置"}
				footerBounds := func(label string) ui.Rect {
					t.Helper()
					button, ok := tt.AccessByRole(ui.RoleButton, label)
					if !ok {
						t.Fatalf("sidebar footer button missing: %s", label)
					}
					return button.Bounds
				}
				footer := [...]ui.Rect{footerBounds(footerLabels[0]), footerBounds(footerLabels[1]), footerBounds(footerLabels[2])}
				for i, btn := range footer {
					if btn.X != 12 || btn.W != 226 || btn.H != 30 || btn.Y+btn.H > 480 {
						t.Fatalf("sidebar footer button %q out of grid bounds: %+v", footerLabels[i], btn)
					}
					if i > 0 && btn.Y <= footer[i-1].Y+footer[i-1].H {
						t.Fatalf("sidebar footer buttons overlap or out of order: %+v", footer)
					}
				}
				if footer[0].Y <= scroll.Y+scroll.H {
					t.Fatalf("sidebar footer overlaps scroll viewport: footer=%+v scroll=%+v", footer[0], scroll)
				}
				tt.ClickAt(work.X+work.W/2, work.Y+work.H/2)
				tt.Frame()
				if d.nav.Value != "tag:工作" || d.tag != "工作" || len(d.filtered()) != 3 {
					t.Fatalf("tag selection failed: nav=%s tag=%s results=%d", d.nav.Value, d.tag, len(d.filtered()))
				}
				a, _ := tt.AccessByRole(ui.RoleListItem, "全部项目, 22")
				b, _ := tt.AccessByRole(ui.RoleListItem, "工作, 3")
				if a.Selected || !b.Selected {
					t.Fatalf("sidebar is not single selection: all=%v work=%v", a.Selected, b.Selected)
				}
				all = row("全部项目, 22")
				tt.ClickAt(all.X+all.W/2, all.Y+all.H/2)
				tt.Frame()
				if d.nav.Value != "all" || d.tag != "" || len(d.filtered()) != 22 {
					t.Fatal("all-items navigation did not clear the tag filter")
				}
				tt.Scroll(scroll.X+scroll.W-18, scroll.Y+scroll.H/2, 0, 120)
				tt.Advance(16 * time.Millisecond)
				for i, label := range footerLabels {
					if got := footerBounds(label); got != footer[i] {
						t.Fatalf("scrolling displaced footer button %q: got %+v, want %+v", label, got, footer[i])
					}
				}
				tt.Advance(800 * time.Millisecond)
				for _, target := range []struct{ label, page string }{{"设备, 2", "devices"}, {"插件", "plugins"}, {"设置", "settings"}} {
					btn := footerBounds(target.label)
					tt.ClickAt(btn.X+btn.W/2, btn.Y+btn.H/2)
					tt.Frame()
					if d.page != target.page {
						t.Fatalf("%q opened page %q, want %q", target.label, d.page, target.page)
					}
					back, ok := tt.AccessByRole(ui.RoleButton, "返回")
					if !ok || back.Bounds.Y < 0 || back.Bounds.Y+back.Bounds.H > 52 || back.Bounds.X+back.Bounds.W > 250 {
						t.Fatalf("Back is missing from the sidebar top band on %q: %+v", target.page, back.Bounds)
					}
					if runtime.GOOS == "darwin" {
						toggleLabel := "切换侧栏"
						if target.page == "settings" {
							toggleLabel = "切换设置侧栏"
						}
						toggle, ok := tt.AccessByRole(ui.RoleButton, toggleLabel)
						if !ok || back.Bounds.X < 80 || back.Bounds.X+back.Bounds.W > toggle.Bounds.X {
							t.Fatalf("Back overlaps macOS titlebar controls: back=%+v toggle=%+v", back.Bounds, toggle.Bounds)
						}
					}
					if !tt.HasText("Esc") {
						t.Fatalf("Back has no visible Esc hint on %q", target.page)
					}
					if err := tt.Click("返回"); err != nil || d.page != "history" {
						t.Fatalf("returning from %q via Back failed: err=%v page=%q", target.label, err, d.page)
					}
					tt.ClickAt(btn.X+btn.W/2, btn.Y+btn.H/2)
					tt.Key(0, ui.KeyEscape)
					if d.page != "history" {
						t.Fatalf("Escape did not return from %q: page=%q", target.label, d.page)
					}
				}
			})
		}
	}
}

// Device rows can lose their metadata, confuse simultaneous paths, keep stale
// status after an update, or route the header command to the tag manager.
func checkSidebarDevices(t *testing.T, theme string) {
	d := newDemo("history", theme)
	connecting := deviceBinding{state: engine.BindingAuthorized, syncEnabled: true, connection: string(engine.Connecting)}
	d.devices = []device{
		{id: "local", name: "This computer"},
		{id: "win", name: "Workstation", deviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindComputer, OS: engine.DeviceOSWindows}, online: true, bindings: []deviceBinding{connecting}},
		{id: "mac", name: "Laptop", deviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindComputer, OS: engine.DeviceOSMacOS}, bindings: []deviceBinding{connecting}},
		{id: "linux", name: "Server", deviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindComputer, OS: engine.DeviceOSLinux}},
		{id: "phone", name: "Mobile", deviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindPhone, OS: engine.DeviceOSAndroid}},
		{id: "legacy", name: "Older peer", bindings: []deviceBinding{
			{state: engine.BindingAuthorized, connection: string(engine.Connecting)},
			{state: engine.BindingPending, syncEnabled: true, connection: string(engine.Connecting)},
		}},
	}
	tt := ui.NewTesterWith(d.view, 1100, 900, ui.TesterOptions{Dark: theme == "dark"})
	proof.Capture(t, tt)
	deviceRow := func(name, platform, connection string) ui.Rect {
		t.Helper()
		row, ok := tt.AccessByRole(ui.RoleListItem, name)
		if !ok {
			t.Fatalf("device row %q is missing", name)
		}
		for _, want := range []struct {
			name string
			x    float32
			h    float32
		}{{platform, row.Bounds.X + 8, 16}, {connection, row.Bounds.X + row.Bounds.W - 24, 24}} {
			bounds := ui.Rect{X: want.x, Y: row.Bounds.Y + (row.Bounds.H-want.h)/2, W: 16, H: want.h}
			found := false
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleImage && a.Name == want.name && a.Bounds == bounds {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("device row %q is missing the %q icon at %+v", name, want.name, bounds)
			}
		}
		return row.Bounds
	}
	first := deviceRow("Workstation", "Windows", "已连接")
	laptop := deviceRow("Laptop", "macOS", "连接中")
	deviceRow("Server", "Linux", "离线")
	deviceRow("Mobile", "手机", "离线")
	deviceRow("Older peer", "未知设备", "离线")
	if _, ok := tt.AccessByRole(ui.RoleListItem, "This computer"); ok {
		t.Error("sidebar includes the local computer")
	}
	for _, label := range []string{"已连接", "连接中", "离线"} {
		if a, ok := tt.AccessByRole(ui.RoleText, label); ok && a.Bounds.X < 250 {
			t.Errorf("sidebar displays status %q as text", label)
		}
	}
	// Hover below the painted glyph, within the status column's hover area.
	tt.Move(laptop.X+laptop.W-16, laptop.Y+laptop.H/2+9)
	tt.Advance(time.Second)
	if !tt.HasText("连接中") {
		t.Error("connection icon did not show its tooltip on hover")
	}
	tt.Move(500, 400)
	d.devices[2].bindings = nil
	tt.Frame()
	if updated := deviceRow("Laptop", "macOS", "离线"); updated != laptop {
		t.Errorf("status change moved the device row: before=%+v after=%+v", laptop, updated)
	}
	d.devices[2].bindings = []deviceBinding{connecting}
	if err := tt.Click("Laptop"); err != nil || d.source != "mac" {
		t.Fatalf("device row did not select its history filter: %v, source=%q", err, d.source)
	}
	manage, ok := tt.AccessByRole(ui.RoleButton, "设备管理")
	if !ok || manage.Bounds.W != 24 || manage.Bounds.H != 24 || manage.Bounds.X+manage.Bounds.W != first.X+first.W-4 || manage.Bounds.Y+manage.Bounds.H > first.Y {
		t.Fatalf("device management button is missing or outside the section header: %+v", manage.Bounds)
	}
	if err := tt.Click("设备管理"); err != nil || d.page != "devices" || d.tagsOpen {
		t.Fatalf("device section action did not open Device Management: %v, page=%q, tags=%v", err, d.page, d.tagsOpen)
	}
	if err := tt.Click("返回"); err != nil || d.page != "history" {
		t.Fatalf("could not return to the history sidebar via Back: %v, page=%q", err, d.page)
	}
	tt.Move(500, 400)
	tt.Advance(time.Second)
}
