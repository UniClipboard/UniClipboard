package desktopui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Failure inventory: hovered and selected rows paint identically; a hover
// mutates the filter; two rows expose selection; a scrollbar covers row counts;
// overflow pushes the fixed footer out; tag/all selection stops filtering.
// The keyboard focus ring can be invisible, clipped, or painted outside its row.
// Footer buttons can diverge in width, move with the scroll, or open the wrong page.
// Back can stay in the scrolling rows, overlap caption controls, lose its Esc hint,
// or fail to return to history by click or by Escape with no control focused.
// A host navigation can leave a stale confirmation or menu, submit a
// delivery, or change the selected record without a user action.
// Drive the complete history fixture, including its actual sidebar and scroll.
func scenarioSidebarNavigation(t *testing.T) {
	t.Run("confirmation ownership", checkNavigationConfirmation)
	for _, trigger := range []string{"发送到…", "更多动作"} {
		t.Run(trigger, func(t *testing.T) { checkHistoryMenuExit(t, trigger) })
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme+"/devices", func(t *testing.T) { checkSidebarDevices(t, theme) })
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("%s/scale%.0f", theme, scale), func(t *testing.T) {
				d := openFixtureDesktop(t, "history", fixtures.Desktop(theme)).d
				for i := 0; i < 24; i++ {
					d.live.Browse.Sources = append(d.live.Browse.Sources, browse.Source{ID: fmt.Sprintf("overflow-%d", i), Name: fmt.Sprintf("Sidebar overflow device %d", i)})
				}
				tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{Dark: theme == "dark"})
				tt.SetScale(scale)
				tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 80})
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
				// Overall layout: ActivityRail + contextual sidebar below the unified top chrome bar,
				// with symmetric 12-DIP margins inside the contextual sidebar (H=30).
				chrome := desktopkit.DefaultShellChrome()
				railW := chrome.ActivityRailWidth
				totalNavW := chrome.ActivityRailWidth + chrome.SidebarWidth
				if all.X != railW+12 || all.H != 30 || work.X != all.X || work.H != all.H || all.X+all.W != totalNavW-12 {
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
					// Solution A: toggle sits inside the unified top chrome bar cleanly after macOS traffic lights (Left=80 + 12 = 92).
					if toggle.Bounds.X != 92 || toggle.Bounds.Y < 0 || toggle.Bounds.Y+toggle.Bounds.H > chrome.TitleBarHeight {
						t.Errorf("macOS unified top-bar toggle is misaligned: %+v", toggle.Bounds)
					}
				} else {
					bar, found := tt.AccessByRole(ui.RoleToolbar, "工具栏")
					if !found || toggle.Bounds.X != bar.Bounds.X+chrome.ToolbarPadLeft || toggle.Bounds.Y < bar.Bounds.Y || toggle.Bounds.Y+toggle.Bounds.H > bar.Bounds.Y+bar.Bounds.H {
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
					if a.Role != ui.RoleText || a.Bounds.X < railW || a.Bounds.X >= totalNavW {
						continue
					}
					if a.Name == "工作" {
						tagLabel = a.Bounds
					}
				}
				more, ok := tt.AccessByRole(ui.RoleButton, fmt.Sprintf("全部标签 · %d", len(d.live.Browse.Tags)))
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
					role        ui.AccessRole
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
				tt.Resize(1100, 480)
				tt.MoveTo(ui.Point{X: work.X + work.W/2, Y: work.Y + work.H/2})
				tt.Frame()
				if d.live.Browse.Scope.Value != "all" || len(d.live.Browse.Search.Tags) != 0 {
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
					if a.Role == ui.RoleScroll && a.Bounds.X >= railW && a.Bounds.X < totalNavW && a.Bounds.W > 100 {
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
				railLabels := [...]string{"历史", "设备, 2", "插件", "设置"}
				railBounds := func(label string) ui.Rect {
					t.Helper()
					button, ok := tt.AccessByRole(ui.RoleButton, label)
					if !ok {
						t.Fatalf("activity rail button missing: %s", label)
					}
					return button.Bounds
				}
				railBtns := [...]ui.Rect{railBounds(railLabels[0]), railBounds(railLabels[1]), railBounds(railLabels[2]), railBounds(railLabels[3])}
				wantBtnX := (chrome.ActivityRailWidth - chrome.ActivityButtonSize) / 2
				for i, btn := range railBtns {
					// ActivityRail starts cleanly below the unified top bar so traffic lights never cross a vertical divider.
					if btn.X != wantBtnX || btn.W != chrome.ActivityButtonSize || btn.H != chrome.ActivityButtonSize || btn.Y < chrome.TitleBarHeight || btn.Y+btn.H > 480 {
						t.Fatalf("activity rail button %q out of rail bounds: %+v", railLabels[i], btn)
					}
					if i > 0 && btn.Y <= railBtns[i-1].Y+railBtns[i-1].H {
						t.Fatalf("activity rail buttons overlap or out of order: %+v", railBtns)
					}
				}
				tt.ClickAt(ui.Point{X: work.X + work.W/2, Y: work.Y + work.H/2})
				settleFixtureHistory(t, tt, d)
				if d.live.Browse.Scope.Value != "tag:工作" || strings.Join(d.live.Browse.Search.Tags, ",") != "工作" || len(d.live.Browse.VisibleRows()) != 3 {
					t.Fatalf("tag selection failed: nav=%s tag=%s results=%d", d.live.Browse.Scope.Value, strings.Join(d.live.Browse.Search.Tags, ","), len(d.live.Browse.VisibleRows()))
				}
				a, _ := tt.AccessByRole(ui.RoleListItem, "全部项目, 22")
				b, _ := tt.AccessByRole(ui.RoleListItem, "工作, 3")
				if a.Selected || !b.Selected {
					t.Fatalf("sidebar is not single selection: all=%v work=%v", a.Selected, b.Selected)
				}
				all = row("全部项目, 22")
				tt.ClickAt(ui.Point{X: all.X + all.W/2, Y: all.Y + all.H/2})
				settleFixtureHistory(t, tt, d)
				if d.live.Browse.Scope.Value != "all" || len(d.live.Browse.Search.Tags) != 0 || len(d.live.Browse.VisibleRows()) != 22 {
					t.Fatal("all-items navigation did not clear the tag filter")
				}
				tt.Scroll(ui.Point{X: scroll.X + scroll.W - 18, Y: scroll.Y + scroll.H/2}, 0, 120)
				tt.Advance(16 * time.Millisecond)
				for i, label := range railLabels {
					if got := railBounds(label); got != railBtns[i] {
						t.Fatalf("scrolling displaced activity rail button %q: got %+v, want %+v", label, got, railBtns[i])
					}
				}
				tt.Advance(800 * time.Millisecond)
				// Workspace switching via persistent ActivityRail (no top Back button needed).
				for _, target := range []struct{ label, page string }{{"设备, 2", "devices"}, {"插件", "plugins"}, {"设置", "settings"}} {
					btn := railBounds(target.label)
					tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
					tt.Frame()
					if d.page != target.page {
						t.Fatalf("%q opened page %q, want %q", target.label, d.page, target.page)
					}
					if _, hasBack := tt.AccessByRole(ui.RoleButton, "返回"); hasBack {
						t.Fatalf("unexpected top Back button on %q with persistent ActivityRail", target.page)
					}
					if target.page == "settings" {
						// Zero-travel toggle back: clicking Settings again returns to previous workspace (history).
						tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
						tt.Frame()
						if d.page != "history" {
							t.Fatalf("re-clicking Settings did not toggle back to history: page=%q", d.page)
						}
					} else {
						histBtn := railBounds("历史")
						tt.ClickAt(ui.Point{X: histBtn.X + histBtn.W/2, Y: histBtn.Y + histBtn.H/2})
						tt.Frame()
						if d.page != "history" {
							t.Fatalf("clicking History rail item did not return from %q: page=%q", target.page, d.page)
						}
					}
					tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
					tt.Key(0, ui.KeyEscape)
					if d.page != "history" {
						t.Fatalf("Escape did not return from %q: page=%q", target.label, d.page)
					}
				}
				// Re-clicking active History rail icon toggles contextual sidebar collapse/expand.
				histBtn := railBounds("历史")
				tt.ClickAt(ui.Point{X: histBtn.X + histBtn.W/2, Y: histBtn.Y + histBtn.H/2})
				tt.Frame()
				if !d.sidebarHidden {
					t.Fatal("re-clicking active History rail icon did not collapse contextual sidebar")
				}
				tt.ClickAt(ui.Point{X: histBtn.X + histBtn.W/2, Y: histBtn.Y + histBtn.H/2})
				tt.Frame()
				if d.sidebarHidden {
					t.Fatal("re-clicking active History rail icon did not reopen contextual sidebar")
				}
			})
		}
	}
}

// Device rows can lose their metadata, confuse simultaneous paths, keep stale
// status after an update, or route the header command to the tag manager.
func checkSidebarDevices(t *testing.T, theme string) {
	d := newFixtureDesktop(t, "history", theme)
	connecting := engineapi.DeviceBinding{State: engineapi.BindingAuthorized, SyncEnabled: true, Connection: engineapi.Connecting}
	d.live.Browse.Sources = []browse.Source{
		{ID: "local", Name: "This computer"},
		{ID: "win", Name: "Workstation", DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSWindows}, Online: true, Connecting: browse.SourceConnecting([]engineapi.DeviceBinding{connecting})},
		{ID: "mac", Name: "Laptop", DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}, Connecting: browse.SourceConnecting([]engineapi.DeviceBinding{connecting})},
		{ID: "linux", Name: "Server", DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux}},
		{ID: "phone", Name: "Mobile", DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid}},
		{ID: "legacy", Name: "Older peer", Connecting: browse.SourceConnecting([]engineapi.DeviceBinding{
			{State: engineapi.BindingAuthorized, Connection: engineapi.Connecting},
			{State: engineapi.BindingPending, SyncEnabled: true, Connection: engineapi.Connecting},
		})},
	}
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{Dark: theme == "dark"})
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
	tt.MoveTo(ui.Point{X: laptop.X + laptop.W - 16, Y: laptop.Y + laptop.H/2 + 9})
	tt.Advance(time.Second)
	if !tt.HasText("连接中") {
		t.Error("connection icon did not show its tooltip on hover")
	}
	tt.MoveTo(ui.Point{X: 500, Y: 400})
	d.live.Browse.Sources[2].Connecting = false
	// Publish the fixture change through the retained sidebar's view revision.
	d.publishView()
	tt.Frame()
	if updated := deviceRow("Laptop", "macOS", "离线"); updated != laptop {
		t.Errorf("status change moved the device row: before=%+v after=%+v", laptop, updated)
	}
	d.live.Browse.Sources[2].Connecting = browse.SourceConnecting([]engineapi.DeviceBinding{connecting})
	d.publishView()
	tt.Frame()
	if err := tt.Click("Laptop"); err != nil || d.live.Browse.Search.SourceID() != "mac" {
		t.Fatalf("device row did not select its history filter: %v, source=%q", err, d.live.Browse.Search.SourceID())
	}
	manage, ok := tt.AccessByRole(ui.RoleButton, "设备管理")
	if !ok || manage.Bounds.W != 24 || manage.Bounds.H != 24 || manage.Bounds.X+manage.Bounds.W != first.X+first.W-4 || manage.Bounds.Y+manage.Bounds.H > first.Y {
		t.Fatalf("device management button is missing or outside the section header: %+v", manage.Bounds)
	}
	if err := tt.Click("设备管理"); err != nil || d.page != "devices" || d.history.OwnsKeys() {
		t.Fatalf("device section action did not open Device Management: %v, page=%q, tags=%v", err, d.page, d.history.OwnsKeys())
	}
	if err := tt.Click("历史"); err != nil || d.page != "history" {
		t.Fatalf("could not return to the history sidebar via ActivityRail: %v, page=%q", err, d.page)
	}
	tt.MoveTo(ui.Point{X: 500, Y: 400})
	tt.Advance(time.Second)
}

// A stale modal must not delete a record from a replacement page. Escape
// cancels only the top layer and leaves the sidebar and selection intact.
func checkNavigationConfirmation(t *testing.T) {
	desktop := openFixtureDesktop(t, "history", fixtures.Desktop("light"))
	d := desktop.d
	tt := ui.NewTester(desktop.View, 820, 720)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)
	if !d.compact || !d.sidebarHidden || d.live.Browse.Current() == nil {
		t.Fatal("expected a narrow history view with a current entry")
	}
	id, count := d.live.Browse.Selected, len(d.live.Browse.Rows)
	if err := tt.Click("切换侧栏"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(350 * time.Millisecond)
	if d.sidebarHidden {
		t.Fatal("narrow sidebar did not open")
	}
	open := func() {
		t.Helper()
		d.history.RequestEntryDelete(id)
		tt.Advance(300 * time.Millisecond)
		if !tt.HasText("删除 1 条历史？") {
			t.Fatal("delete confirmation did not open")
		}
	}
	open()
	proof.Capture(t, tt)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(350 * time.Millisecond)
	if tt.HasText("删除 1 条历史？") || d.sidebarHidden || d.page != "history" || d.live.Browse.Selected != id || d.live.Busy || len(d.live.Browse.Rows) != count {
		t.Fatal("one Escape must dismiss only the confirmation")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(350 * time.Millisecond)
	if !d.sidebarHidden || d.page != "history" {
		t.Fatal("second Escape must dismiss the sidebar")
	}
	open()
	desktop.OpenFromPanel("settings")
	desktop.PublishHostState()
	tt.Advance(350 * time.Millisecond)
	proof.Capture(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleButton, "移除"); ok || tt.HasText("删除 1 条历史？") || d.page != "settings" {
		t.Fatal("external navigation retained a stale deletion")
	}
	desktop.OpenFromPanel("main")
	desktop.PublishHostState()
	tt.Advance(350 * time.Millisecond)
	if d.live.Busy || d.page != "history" || d.live.Browse.Selected != id || len(d.live.Browse.Rows) != count || tt.HasText("删除 1 条历史？") {
		t.Fatal("returning to history revived the old action or changed the original entry")
	}
	proof.Capture(t, tt)
}

// A host navigation can replace History while a menu still owns the pointer.
// A detached popup must neither execute a command nor return with the page.
func checkHistoryMenuExit(t *testing.T, trigger string) {
	desktop := openFixtureDesktop(t, "history", fixtures.Desktop("light"))
	d := desktop.d
	tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{})
	settleFixtureHistory(t, tt, d)
	id := d.live.Browse.Selected
	button, ok := tt.AccessByRole(ui.RoleMenuButton, trigger)
	if !ok || button.Offscreen || button.Disabled || id == "" {
		t.Fatalf("missing active History menu %q or selection", trigger)
	}
	tt.ClickAt(button.Bounds.Center())
	if len(boarduiMenuItems(tt)) == 0 {
		t.Fatalf("empty menu for %q", trigger)
	}
	proof.Capture(t, tt)
	for _, step := range []struct{ action, page string }{{"settings", "settings"}, {"main", "history"}} {
		desktop.OpenFromPanel(step.action)
		desktop.PublishHostState()
		tt.Advance(350 * time.Millisecond)
		proof.Capture(t, tt)
		if d.page != step.page || len(boarduiMenuItems(tt)) != 0 || d.history.OwnsKeys() ||
			d.live.Browse.Selected != id || d.live.Delivery.Sending() || d.live.Busy {
			t.Fatalf("leaving %q for %s retained a popup or changed the active entry", trigger, step.page)
		}
	}
	ops, err := fixtureSession(d.live).Client.Operations(t.Context(), api.OperationsFilter{HistoryID: id})
	if err != nil || len(ops) != 0 {
		t.Fatalf("leaving %q submitted a delivery or failed to read operations: count=%d err=%v", trigger, len(ops), err)
	}
}
