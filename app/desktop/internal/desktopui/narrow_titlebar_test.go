package desktopui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

func attachWindowsControls(d *viewState) {
	actions := windowchrome.Actions{
		Minimize:       func() {},
		ToggleMaximize: func() {},
		Close:          func() {},
		IsMaximized:    func() bool { return false },
	}
	d.toolbarTrailing = func() {
		windowchrome.Controls(actions, d.live.Browse.CurrentLanguage())
	}
}

func assertToolbarNoOverlap(t *testing.T, tt *ui.Tester, toolbarTitle string, width float32) []ui.AccessInfo {
	t.Helper()
	return assertToolbarNoOverlapScaled(t, tt, toolbarTitle, float32(width), 1)
}

func assertToolbarNoOverlapScaled(t *testing.T, tt *ui.Tester, toolbarTitle string, width, scale float32) []ui.AccessInfo {
	t.Helper()
	bar, ok := tt.AccessByRole(ui.RoleToolbar, toolbarTitle)
	if !ok {
		t.Fatalf("missing toolbar %q", toolbarTitle)
	}
	wantH := desktopkit.DefaultShellChrome().TitleBarHeight * scale
	if bar.Bounds.H < wantH-0.2 || bar.Bounds.H > wantH+0.2 {
		t.Errorf("toolbar height=%v, want %v", bar.Bounds.H, wantH)
	}
	inset := min(float32(6), (desktopkit.DefaultShellChrome().TitleBarHeight-32)/2) * scale
	var controls []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		if n.Bounds.Y >= bar.Bounds.Y+bar.Bounds.H-0.1 || n.Bounds.Y+n.Bounds.H <= bar.Bounds.Y+0.1 {
			continue
		}
		if n.Role == ui.RoleToolbar {
			continue
		}
		// Keep top-level toolbar controls (avoid double-counting child buttons inside search or segmented group).
		if n.Role != ui.RoleSearch &&
			n.Role != ui.RoleGroup &&
			n.Name != "切换侧栏" &&
			n.Name != "返回历史" &&
			n.Name != "设备" &&
			n.Name != "发送到设备" &&
			n.Name != "切换收藏" &&
			n.Name != "动作" &&
			n.Name != "更多操作" &&
			n.Name != "收起搜索" &&
			n.Name != "刷新状态" &&
			n.Name != "添加设备" &&
			n.Name != "最小化" &&
			n.Name != "最大化" &&
			n.Name != "还原" &&
			n.Name != "关闭" {
			continue
		}
		b := n.Bounds
		// On macOS with an integrated titlebar and docked sidebar, the sidebar toggle sits
		// inside the sidebar's top band (left of the content toolbar) to align with traffic lights.
		if n.Name == "切换侧栏" && bar.Bounds.X > 0 && b.X+b.W <= bar.Bounds.X+0.1 && b.Y >= bar.Bounds.Y+inset && b.Y+b.H <= bar.Bounds.Y+bar.Bounds.H-inset+0.1 {
			continue
		}
		if b.X < bar.Bounds.X-0.1 || b.X+b.W > width+0.1 || b.Y < bar.Bounds.Y+inset || b.Y+b.H > bar.Bounds.Y+bar.Bounds.H-inset+0.1 {
			t.Errorf("control %v(%q) out of toolbar bounds: control=%+v toolbar=%+v", n.Role, n.Name, b, bar.Bounds)
		}
		controls = append(controls, n)
	}
	slices.SortFunc(controls, func(a, b ui.AccessInfo) int {
		if a.Bounds.X < b.Bounds.X {
			return -1
		}
		if a.Bounds.X > b.Bounds.X {
			return 1
		}
		return 0
	})
	for i := 1; i < len(controls); i++ {
		prev, cur := controls[i-1], controls[i]
		if prev.Bounds.X+prev.Bounds.W > cur.Bounds.X+0.1 {
			t.Errorf("toolbar controls overlap: %v(%q)=%+v overlaps %v(%q)=%+v", prev.Role, prev.Name, prev.Bounds, cur.Role, cur.Name, cur.Bounds)
		}
	}
	return controls
}

func saveOptionalCapture(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("UNIC_NARROW_TITLEBAR_CAPTURES")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNarrowTitlebarWindowsAllActionsAndDetail(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		for _, width := range []int{600, 640, 700, 800, 1100} {
			t.Run(theme+"/"+string(rune('0'+width/1000))+string(rune('0'+(width/100)%10))+string(rune('0'+(width/10)%10))+"0", func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				attachWindowsControls(d)
				// Populate live actions so the 4th toolbar command ("动作" pencil icon) renders,
				// matching the exact crowded production Windows titlebar.
				l := newStaticLiveState()
				l.Browse.Loaded = true
				l.Browse.RequestedKey = d.live.Browse.QueryKey()
				l.Browse.DisplayedKey = l.Browse.RequestedKey
				l.actions = []api.Action{
					{PluginID: "example.texttools", Key: "upper", Title: "转大写", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementHistoryToolbar}},
				}
				l.Browse.Items = map[string]api.HistoryItem{
					d.live.Browse.Rows[0].ID: {ID: d.live.Browse.Rows[0].ID, Kind: "text"},
				}
				d.attachFixture(l)

				tt := ui.NewTesterWith(func() { d.view() }, float32(width), 480, ui.TesterOptions{Dark: theme == "dark"})
				tt.SetScale(2)
				assertToolbarNoOverlap(t, tt, "工具栏", float32(width))
				if width == 600 {
					saveOptionalCapture(t, tt, "win-600-"+theme+"-idle-4cmds")
					// In narrow mode, search starts collapsed as a button trigger (not combobox).
					if _, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史"); ok {
						t.Fatal("expected narrow 600px Windows titlebar to collapse search at idle")
					}
					if _, ok := tt.AccessByRole(ui.RoleButton, "搜索历史"); !ok {
						t.Fatal("expected collapsed search trigger button in narrow idle toolbar")
					}

					// Open single-pane detail view (adds Back icon button) and verify still zero overlap.
					d.history.OpenDetails()
					d.publishView()
					tt.Frame()
					assertToolbarNoOverlap(t, tt, "工具栏", float32(width))
					saveOptionalCapture(t, tt, "win-600-"+theme+"-detail-back")
					d.history.CloseDetails()
					d.publishView()
					tt.Frame()
				}
			})
		}
	}
}

func TestNarrowTitlebarSearchTakeoverInteraction(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	attachWindowsControls(d)
	tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{Dark: true})
	tt.SetScale(2)

	// 1. Starts in Narrow Idle: search trigger button visible, commands visible, zero overlap.
	assertToolbarNoOverlap(t, tt, "工具栏", 600)
	if _, ok := tt.AccessByRole(ui.RoleButton, "搜索历史"); !ok {
		t.Fatal("expected search trigger button at 600px Windows idle")
	}

	// 2. Clicking the search trigger enters Search Takeover and focuses the omnibar.
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	assertToolbarNoOverlap(t, tt, "工具栏", 600)
	saveOptionalCapture(t, tt, "win-600-dark-takeover")
	input, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史")
	if !ok {
		t.Fatal("expected search combobox during narrow search takeover")
	}
	searchBox, ok := tt.AccessByRole(ui.RoleSearch, "")
	if !ok || searchBox.Bounds.W < 340 {
		t.Fatalf("expected wide takeover omnibar (>=340 DIP), got %+v", searchBox.Bounds)
	}
	filterBtn, ok := tt.AccessByRole(ui.RoleButton, "筛选条件")
	if !ok {
		t.Fatal("filter funnel button must be visible during narrow search takeover")
	}
	if filterBtn.Bounds.X+filterBtn.Bounds.W > searchBox.Bounds.X+searchBox.Bounds.W+0.5 {
		t.Fatalf("filter button clipped outside search box: btn=%+v box=%+v", filterBtn.Bounds, searchBox.Bounds)
	}
	if input.Bounds.W < 180 {
		t.Fatalf("expected comfortable input width in takeover, got %+v", input.Bounds)
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("clicking search trigger did not focus input")
	}

	// 3. Type query, then open Filter popover inside takeover: takeover must stay open.
	tt.Type("HTTP 服务示例")
	settleFixtureHistory(t, tt, d)
	if d.live.Browse.Search.Query != "HTTP 服务示例" || len(d.live.Browse.VisibleRows()) != 1 {
		t.Fatalf("expected query HTTP 服务示例 -> 1 match, got query=%q len=%d", d.live.Browse.Search.Query, len(d.live.Browse.VisibleRows()))
	}
	if err := tt.Click("筛选条件"); err != nil {
		t.Fatal(err)
	}
	if !historyFilterVisible(tt) || !historySearchExpanded(tt) {
		t.Fatalf("expected filter popover & takeover open: filterOpen=%v narrowSearchOpen=%v", historyFilterVisible(tt), historySearchExpanded(tt))
	}
	saveOptionalCapture(t, tt, "win-600-dark-takeover-filter")
	chip, ok := tt.AccessByRole(ui.RoleButton, "文本")
	if !ok {
		t.Fatal("filter chip 文本 missing")
	}
	tt.ClickAt(ui.Point{X: chip.Bounds.X + chip.Bounds.W/2, Y: chip.Bounds.Y + chip.Bounds.H/2})
	if d.live.Browse.Search.KindLabel() != "文本" || !historySearchExpanded(tt) {
		t.Fatalf("filter chip did not keep takeover open: kind=%q narrowSearchOpen=%v", d.live.Browse.Search.KindLabel(), historySearchExpanded(tt))
	}

	// 4. Clicking collapse button exits takeover while preserving query & filter, showing active indicator.
	if err := tt.Click("收起搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	if historySearchExpanded(tt) || historyFilterVisible(tt) {
		t.Fatalf("collapse button did not close takeover/filter: narrowSearchOpen=%v filterOpen=%v", historySearchExpanded(tt), historyFilterVisible(tt))
	}
	if d.live.Browse.Search.Query != "HTTP 服务示例" || d.live.Browse.Search.KindLabel() != "文本" {
		t.Fatalf("collapsing narrow takeover lost active search/filter: query=%q kind=%q", d.live.Browse.Search.Query, d.live.Browse.Search.KindLabel())
	}
	assertToolbarNoOverlap(t, tt, "工具栏", 600)
	saveOptionalCapture(t, tt, "win-600-dark-active-pill")
	// Layout toggle remains immediately reachable while search/filter stays active!
	if _, ok := tt.AccessByRole(ui.RoleGroup, "显示方式"); !ok {
		t.Fatal("layout switcher should be reachable after collapsing takeover with active filter")
	}

	// 5. Cmd/Ctrl+F re-opens takeover with existing query & filter intact.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Advance(200 * time.Millisecond)
	if !historySearchExpanded(tt) {
		t.Fatal("Cmd+F did not reopen narrow search takeover")
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("Cmd+F did not focus input in takeover")
	}

	// 6. Escape chain: first Escape clears query & filters (stays in takeover), second Escape collapses takeover.
	tt.Key(0, ui.KeyEscape)
	if d.live.Browse.Search.Query != "" || d.live.Browse.Search.KindLabel() != "" {
		t.Fatalf("first Escape should clear active query/filter: query=%q kind=%q", d.live.Browse.Search.Query, d.live.Browse.Search.KindLabel())
	}
	if !historySearchExpanded(tt) {
		t.Fatal("first Escape clearing query should keep search takeover open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	if historySearchExpanded(tt) {
		t.Fatal("second Escape on empty search should collapse takeover")
	}
	assertToolbarNoOverlap(t, tt, "工具栏", 600)

	// 7. Re-enter takeover, type query, click a list item (blur): collapses takeover while preserving query!
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Type("HTTP")
	if err := tt.Click("HTTP 服务示例"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	if historySearchExpanded(tt) {
		t.Fatal("clicking list item outside search should collapse narrow takeover")
	}
	if d.live.Browse.Search.Query != "HTTP" {
		t.Fatalf("blur collapse should preserve query, got %q", d.live.Browse.Search.Query)
	}

	// 8. Resize continuity: Wide (focused) -> Narrow preserves Search Takeover; Narrow -> Wide keeps query.
	tt.Resize(1100, 720)
	tt.Frame()
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("expected wide search focused")
	}
	tt.Resize(600, 480)
	tt.Frame()
	if !historySearchExpanded(tt) {
		t.Fatal("shrinking from focused wide search to narrow should preserve search takeover")
	}
	tt.Resize(1100, 720)
	tt.Frame()
	if historySearchExpanded(tt) {
		t.Fatal("widening back to 1100 should leave takeover mode")
	}
	if d.live.Browse.Search.Query != "HTTP" {
		t.Fatalf("widening lost query: %q", d.live.Browse.Search.Query)
	}
}

func TestNarrowTitlebarUltraNarrowZoomOverflow(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	attachWindowsControls(d)
	// Zoom to 150% on a 600px window -> scaled width = 400 -> availW ~ 232 < ToolbarUltraNarrowWidth (360).
	d.zoomStep = 5
	tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{Dark: true})
	assertToolbarNoOverlapScaled(t, tt, "工具栏", 600, desktopkit.ZoomScale(d.zoomStep))
	// Duplicated per-item top toolbar controls are removed; titlebar stays clean without overflow.
	if _, ok := tt.AccessByRole(ui.RoleButton, "切换收藏"); ok {
		t.Fatal("did not expect duplicated 切换收藏 button in history top toolbar")
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuButton, "更多操作"); ok {
		t.Fatal("did not expect duplicated 更多操作 button in history top toolbar")
	}
}

func TestNarrowTitlebarDevicesAndMacIntegrated(t *testing.T) {
	t.Run("devices-windows-600", func(t *testing.T) {
		for _, theme := range []string{"dark", "light"} {
			d := newFixtureDesktop(t, "devices", theme)
			d.setWorkspace("devices")
			attachWindowsControls(d)
			tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{Dark: theme == "dark"})
			t.Cleanup(tt.Close)
			tt.SetScale(2)
			assertToolbarNoOverlap(t, tt, "设备管理", 600)
			saveOptionalCapture(t, tt, "devices-win-600-"+theme)
			if _, ok := tt.AccessByRole(ui.RoleButton, "切换侧栏"); !ok {
				t.Fatal("sidebar toggle missing in narrow devices toolbar")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "历史"); !ok {
				t.Fatal("narrow device map lost workspace navigation")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "刷新状态"); !ok {
				t.Fatal("refresh button missing in narrow devices toolbar")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "添加设备"); !ok {
				t.Fatal("add device button missing in narrow devices toolbar")
			}
		}
	})

	if runtime.GOOS == "darwin" {
		t.Run("mac-integrated-600", func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "dark")
			tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{Dark: true})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 80})
			tt.SetScale(2)
			assertToolbarNoOverlap(t, tt, "工具栏", 600)
			if _, ok := tt.AccessByRole(ui.RoleButton, "搜索历史"); !ok {
				t.Fatal("expected narrow search trigger on 600px macOS integrated titlebar")
			}
			if err := tt.Click("搜索历史"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(200 * time.Millisecond)
			assertToolbarNoOverlap(t, tt, "工具栏", 600)
			saveOptionalCapture(t, tt, "mac-600-dark-takeover")
			searchBox, ok := tt.AccessByRole(ui.RoleSearch, "")
			if !ok || searchBox.Bounds.X < 80 || searchBox.Bounds.W < 360 {
				t.Fatalf("macOS takeover search must clear traffic lights and span toolbar: %+v", searchBox.Bounds)
			}
			// Verify ToolbarLayout thresholds directly.
			if desktopkit.ToolbarNarrowWidth <= 0 {
				t.Fatal("unexpected threshold")
			}
		})
	}
}

func TestDeviceCanvasTitlebarKeepsCommandsClearOfCaption(t *testing.T) {
	for _, locale := range []string{"ru", "de"} {
		t.Run(locale, func(t *testing.T) {
			d := localizedFixtureDesktop(t, "devices", "light", locale)
			attachWindowsControls(d)
			tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			t.Cleanup(tt.Close)
			for _, width := range []float32{600, 400, 800} {
				tt.Resize(width, 480)
				tt.Frame()
				var right float32
				for _, key := range []string{"刷新状态", "添加设备", "最小化"} {
					control, ok := tt.AccessByRole(ui.RoleButton, d.tr(key))
					if !ok || control.Bounds.W <= 0 || control.Bounds.X < right {
						t.Fatalf("%g DIP: missing or overlapping %s: %+v (previous right edge %g)", width, key, control.Bounds, right)
					}
					right = control.Bounds.X + control.Bounds.W
				}
			}
		})
	}
}

func TestDeviceCanvasWorkspaceNavigation(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.setWorkspace("devices")
	attachWindowsControls(d)
	tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(tt.Close)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(350 * time.Millisecond)
	}
	chrome := desktopkit.DefaultShellChrome()
	checkCanvas := func(left, width float32) {
		t.Helper()
		canvas, ok := tt.AccessByRole(ui.RoleRegion, "连接地图")
		if !ok || canvas.Bounds.X != left || canvas.Bounds.X+canvas.Bounds.W != width {
			t.Fatalf("map should span [%v,%v]: %+v", left, width, canvas.Bounds)
		}
	}
	rail := "设备"
	if n := len(d.live.Devices.Reviews()); n > 0 {
		rail = fmt.Sprintf("设备, %d", n)
	}
	checkCanvas(chrome.ActivityRailWidth+chrome.SidebarWidth, 1120)
	click(rail)
	checkCanvas(chrome.ActivityRailWidth, 1120)
	click(rail)
	checkCanvas(chrome.ActivityRailWidth+chrome.SidebarWidth, 1120)

	tt.Resize(480, 480)
	tt.Frame()
	assertToolbarNoOverlap(t, tt, "设备管理", 480)
	checkCanvas(0, 480)
	click("配置设备 · MacBook Pro")
	click("切换侧栏")
	saveOptionalCapture(t, tt, "devices-win-480-drawer")
	if _, ok := tt.AccessByRole(ui.RoleButton, "历史"); !ok {
		t.Fatal("ultra-narrow sidebar did not include workspace navigation")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(350 * time.Millisecond)
	if !d.sidebarHidden || d.page != "devices" || !tt.HasText("本机设备 ID") {
		t.Fatal("Escape should close only the sidebar drawer")
	}
	tt.Key(0, ui.KeyEscape)
	if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open || d.page != "devices" {
		t.Fatal("Escape should return to the map")
	}
	click("切换侧栏")
	click("历史")
	if d.page != "history" || !d.sidebarHidden {
		t.Fatalf("workspace navigation returned to %q with sidebar hidden=%v", d.page, d.sidebarHidden)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "切换侧栏"); !ok {
		t.Fatal("history lost its sidebar toggle")
	}
}

func TestDeviceSidebarFilterFollowsWorkspace(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1120, 688)
	search := func() {
		t.Helper()
		if err := tt.Click("查找设备"); err != nil {
			t.Fatal(err)
		}
		tt.Type("Linux")
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, "工作电脑"); ok {
			t.Fatal("unrelated device in filtered list")
		}
	}
	search()
	tt.Key(0, ui.KeyEscape)
	if _, ok := tt.AccessByRole(ui.RoleButton, "工作电脑"); !ok || d.page != "devices" {
		t.Fatal("Escape in the search field should clear the filter without leaving the map")
	}
	search()
	tt.Resize(640, 688)
	tt.Frame()
	if err := tt.Click("切换侧栏"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(350 * time.Millisecond)
	field, found := tt.AccessByRole(ui.RoleTextField, "查找设备")
	if _, ok := tt.AccessByRole(ui.RoleButton, "工作电脑"); ok || !found || field.Value != "Linux" {
		t.Fatal("switching from docked sidebar to drawer discarded the filter")
	}
	if err := tt.Click("历史"); err != nil {
		t.Fatal(err)
	}
	if d.page != "history" {
		t.Fatal("did not navigate to history")
	}
	d.setWorkspace("devices")
	tt.Resize(1120, 688)
	tt.Advance(350 * time.Millisecond)
	field, found = tt.AccessByRole(ui.RoleTextField, "查找设备")
	if _, ok := tt.AccessByRole(ui.RoleButton, "工作电脑"); !ok || !found || field.Value != "" {
		t.Fatal("leaving Device Management retained its filter")
	}
}

func TestSidebarOverlayBreakpoint(t *testing.T) {
	if desktopkit.SidebarOverlayWidth != 900 {
		t.Fatalf("SidebarOverlayWidth = %v, want 900", desktopkit.SidebarOverlayWidth)
	}

	// Widths at or above 900 DIP (including Windows outer-frame-adjusted 1084 DIP)
	// must keep the sidebar docked with inline search and zero toolbar overlap.
	for _, width := range []int{900, 960, 1000, 1084, 1100} {
		wLabel := string(rune('0'+width/1000)) + string(rune('0'+(width/100)%10)) + string(rune('0'+(width/10)%10)) + string(rune('0'+width%10))
		t.Run("docked-windows/"+wLabel, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "dark")
			attachWindowsControls(d)
			tt := ui.NewTesterWith(func() { d.view() }, float32(width), 640, ui.TesterOptions{Dark: true})
			tt.SetScale(2)
			if d.compact || d.sidebarHidden {
				t.Fatalf("width=%d should keep sidebar docked: compact=%v sidebarHidden=%v", width, d.compact, d.sidebarHidden)
			}
			pane, ok := tt.AccessByRole(ui.RoleRegion, "历史列表")
			chrome := desktopkit.DefaultShellChrome()
			wantDockedW := chrome.ActivityRailWidth + chrome.SidebarWidth
			if !ok || pane.Bounds.X < wantDockedW-0.5 || pane.Bounds.X > wantDockedW+0.5 {
				t.Fatalf("width=%d expected docked %.0f DIP rail+sidebar before list pane, got %+v", width, wantDockedW, pane.Bounds)
			}
			detail, ok := tt.AccessByRole(ui.RoleRegion, "历史详情")
			if !ok || detail.Bounds.W < 299.5 || detail.Bounds.X+detail.Bounds.W > float32(width)+0.5 {
				t.Fatalf("width=%d detail pane should fit cleanly without overflow: %+v", width, detail.Bounds)
			}
			if _, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史"); !ok {
				t.Fatalf("width=%d expected inline search combobox beside docked sidebar", width)
			}
			assertToolbarNoOverlap(t, tt, "工具栏", float32(width))
			if width == 900 || width == 1000 {
				saveOptionalCapture(t, tt, "sidebar-win-"+wLabel+"-dark")
			}
		})
	}

	if runtime.GOOS == "darwin" {
		for _, theme := range []string{"light", "dark"} {
			t.Run("docked-mac-900/"+theme, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				tt := ui.NewTesterWith(func() { d.view() }, 900, 640, ui.TesterOptions{Dark: theme == "dark"})
				tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 80})
				tt.SetScale(2)
				if d.compact || d.sidebarHidden {
					t.Fatalf("macOS 900 DIP should keep sidebar docked: compact=%v sidebarHidden=%v", d.compact, d.sidebarHidden)
				}
				if _, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史"); !ok {
					t.Fatal("macOS 900 DIP expected inline search combobox")
				}
				assertToolbarNoOverlap(t, tt, "工具栏", 900)
				saveOptionalCapture(t, tt, "sidebar-mac-0900-"+theme)
			})
		}
	}

	// Below 900 DIP the sidebar collapses into overlay mode, and widening back to 900 restores it.
	t.Run("resize-transition-and-zoom", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "dark")
		attachWindowsControls(d)
		tt := ui.NewTesterWith(func() { d.view() }, 900, 640, ui.TesterOptions{Dark: true})
		tt.SetScale(2)
		if d.compact || d.sidebarHidden {
			t.Fatalf("initial 900 DIP should dock sidebar: compact=%v hidden=%v", d.compact, d.sidebarHidden)
		}

		tt.Resize(899, 640)
		tt.Advance(350 * time.Millisecond)
		if !d.compact || !d.sidebarHidden {
			t.Fatalf("899 DIP should collapse sidebar to overlay: compact=%v hidden=%v", d.compact, d.sidebarHidden)
		}
		assertToolbarNoOverlap(t, tt, "工具栏", 899)
		saveOptionalCapture(t, tt, "sidebar-win-0899-overlay-collapsed-dark")

		// Clicking the sidebar toggle in overlay mode opens the overlay drawer over content.
		if err := tt.Click("切换侧栏"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(350 * time.Millisecond)
		if d.sidebarHidden {
			t.Fatal("clicking sidebar toggle at 899 DIP did not open overlay sidebar")
		}
		saveOptionalCapture(t, tt, "sidebar-win-0899-overlay-open-dark")
		tt.Key(0, ui.KeyEscape)
		tt.Advance(350 * time.Millisecond)
		if !d.sidebarHidden {
			t.Fatal("Escape did not dismiss overlay sidebar at 899 DIP")
		}

		tt.Resize(900, 640)
		tt.Advance(350 * time.Millisecond)
		if d.compact || d.sidebarHidden {
			t.Fatalf("widening back to 900 DIP should restore docked sidebar: compact=%v hidden=%v", d.compact, d.sidebarHidden)
		}

		// Zoom +1 (110%) at default 1100 DIP -> 1000 logical DIP >= 900 keeps sidebar docked.
		d.zoomStep = 1
		d.publishView()
		tt.Resize(1100, 720)
		tt.Advance(350 * time.Millisecond)
		if d.compact || d.sidebarHidden {
			t.Fatalf("1100 DIP at 110%% zoom (1000 logical DIP) should keep sidebar docked: compact=%v hidden=%v", d.compact, d.sidebarHidden)
		}
	})

	// Overlay drawer visual checks across light/dark and macOS/Windows narrow widths.
	t.Run("overlay-open-variants", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			theme   string
			width   int
			height  int
			macOS   bool
			windows bool
		}{
			{name: "win-0899-light", theme: "light", width: 899, height: 640, windows: true},
			{name: "win-0600-dark", theme: "dark", width: 600, height: 480, windows: true},
			{name: "mac-0899-light", theme: "light", width: 899, height: 640, macOS: true},
			{name: "mac-0899-dark", theme: "dark", width: 899, height: 640, macOS: true},
		} {
			if tc.macOS && runtime.GOOS != "darwin" {
				continue
			}
			t.Run(tc.name, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", tc.theme)
				if tc.windows {
					attachWindowsControls(d)
				}
				tt := ui.NewTesterWith(func() { d.view() }, float32(tc.width), float32(tc.height), ui.TesterOptions{Dark: tc.theme == "dark"})
				if tc.macOS {
					tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 80})
				}
				tt.SetScale(2)
				if !d.compact || !d.sidebarHidden {
					t.Fatalf("%s expected collapsed overlay sidebar: compact=%v hidden=%v", tc.name, d.compact, d.sidebarHidden)
				}
				if err := tt.Click("切换侧栏"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(350 * time.Millisecond)
				if d.sidebarHidden {
					t.Fatalf("%s clicking toggle did not open overlay sidebar", tc.name)
				}
				// Proposal 2 (Crisp Edge Slide): unified top bar stays anchored at full width,
				// main content canvas stays crisp and stationary (no scale distortion), and the
				// overlay sidebar slides cleanly to X == ActivityRailWidth.
				bar, ok := tt.AccessByRole(ui.RoleToolbar, "工具栏")
				if !ok || bar.Bounds.W < float32(tc.width)-1 {
					t.Fatalf("%s expected unified top toolbar to stay anchored at full width: bar=%+v width=%d", tc.name, bar.Bounds, tc.width)
				}
				chrome := desktopkit.DefaultShellChrome()
				pane, ok := tt.AccessByRole(ui.RoleRegion, "历史列表")
				if !ok || pane.Bounds.Y != chrome.TitleBarHeight {
					t.Fatalf("%s expected main content canvas to stay crisp and stationary (Y=%v): pane=%+v", tc.name, chrome.TitleBarHeight, pane.Bounds)
				}
				drawer, ok := tt.AccessByRole(ui.RoleDialog, "Sidebar")
				if !ok || drawer.Bounds.X != chrome.ActivityRailWidth || drawer.Bounds.W != chrome.SidebarWidth {
					t.Fatalf("%s expected Crisp Edge Slide overlay drawer beside ActivityRail: drawer=%+v", tc.name, drawer.Bounds)
				}
				// Verify the scrim is transparent/non-obscuring so underlying content remains visible.
				im := tt.Image()
				first := im.RGBAAt(280*2, 80*2)
				distinct := 0
				for y := 60 * 2; y < tc.height*2-40; y += 8 {
					for x := 270 * 2; x < tc.width*2-20; x += 8 {
						px := im.RGBAAt(x, y)
						if px != first {
							distinct++
						}
					}
				}
				if distinct < 50 {
					t.Fatalf("%s overlay scrim obscured underlying content (distinct pixels=%d)", tc.name, distinct)
				}
				saveOptionalCapture(t, tt, "sidebar-"+tc.name+"-overlay-open")
				tt.Key(0, ui.KeyEscape)
				tt.Advance(350 * time.Millisecond)
				if !d.sidebarHidden {
					t.Fatalf("%s Escape did not close overlay sidebar", tc.name)
				}
				barAfter, ok := tt.AccessByRole(ui.RoleToolbar, "工具栏")
				if !ok || barAfter.Bounds.W < float32(tc.width)-0.5 {
					t.Fatalf("%s main canvas did not restore full width after overlay closed: bar=%+v width=%d", tc.name, barAfter.Bounds, tc.width)
				}
			})
		}
	})

	// Settings page follows the same 900 DIP breakpoint.
	t.Run("settings-breakpoint", func(t *testing.T) {
		d := newFixtureDesktop(t, "settings", "dark")
		attachWindowsControls(d)
		tt := ui.NewTesterWith(func() { d.view() }, 900, 640, ui.TesterOptions{Dark: true})
		if d.compact || d.sidebarHidden {
			t.Fatalf("settings 900 DIP should dock sidebar: compact=%v hidden=%v", d.compact, d.sidebarHidden)
		}
		tt.Resize(860, 640)
		tt.Advance(350 * time.Millisecond)
		if !d.compact || !d.sidebarHidden {
			t.Fatalf("settings 860 DIP should collapse sidebar to overlay: compact=%v hidden=%v", d.compact, d.sidebarHidden)
		}
	})
}

func TestWorkspacePageTitleAlignment(t *testing.T) {
	pages := []struct {
		page  string
		title string
	}{
		{page: "history", title: "全部"},
		{page: "devices", title: "设备管理"},
		{page: "plugins", title: "插件市场"},
		{page: "settings", title: "通用"},
	}

	for _, mode := range []struct {
		name            string
		windowsControls bool
		titleBar        ui.TitleBar
	}{
		{name: "windows-host-chrome", windowsControls: true, titleBar: ui.TitleBar{}},
		{name: "macos-integrated-chrome", windowsControls: false, titleBar: ui.TitleBar{Height: 44, Left: 80}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var want ui.Rect
			for i, tc := range pages {
				d := newFixtureDesktop(t, tc.page, "light")
				if mode.windowsControls {
					attachWindowsControls(d)
				}
				tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{})
				tt.SetTitleBar(mode.titleBar)
				var got ui.Rect
				found := false
				barH := desktopkit.DefaultShellChrome().TitleBarHeight
				if mode.titleBar.Height > barH {
					barH = mode.titleBar.Height
				}
				for _, n := range tt.AccessAll() {
					if n.Role == ui.RoleText && n.Name == tc.title && n.Bounds.Y >= 0 && n.Bounds.Y+n.Bounds.H <= barH {
						got = n.Bounds
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("page %q title %q not found in %.0f-DIP top toolbar", tc.page, tc.title, barH)
				}
				saveOptionalCapture(t, tt, "title-align-"+mode.name+"-"+tc.page)
				if i == 0 {
					want = got
					continue
				}
				if got.X != want.X || got.Y != want.Y {
					t.Errorf("page %q title %q bounds=%+v do not align with %q bounds=%+v", tc.page, tc.title, got, pages[0].title, want)
				}
			}
		})
	}
}

func TestNarrowGridUsesFloatingDrawer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
	}{
		{"compact-820", 820},
		{"single-pane-600", 600},
		{"ultra-narrow-320", 320},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "light")
			d.live.Browse.Layout = "grid"
			attachWindowsControls(d)
			tt := ui.NewTesterWith(func() { d.view() }, float32(tc.width), 640, ui.TesterOptions{Dark: false})
			tt.Advance(300 * time.Millisecond)

			if !d.compact {
				t.Fatalf("%s expected compact mode", tc.name)
			}
			browseBefore, ok := tt.AccessByRole(ui.RoleRegion, "历史列表")
			if !ok {
				t.Fatalf("%s missing 历史列表 region before opening preview", tc.name)
			}

			// Simulate clicking a grid card (sets both detailOpen and inspector).
			d.history.OpenDetails()
			d.publishView()
			tt.Frame()
			tt.Advance(350 * time.Millisecond)

			// 1. Floating drawer must be open (with its close button) and stay within window bounds.
			drawer, ok := tt.AccessByRole(ui.RoleRegion, "历史详情")
			if !ok {
				t.Fatalf("%s expected floating 历史详情 drawer", tc.name)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "关闭详情"); !ok {
				t.Fatalf("%s expected floating drawer 关闭详情 button (not inline detail pane)", tc.name)
			}
			if drawer.Bounds.X < 0 || drawer.Bounds.X+drawer.Bounds.W > float32(tc.width)+0.5 {
				t.Fatalf("%s floating drawer out of bounds: drawer=%+v width=%d", tc.name, drawer.Bounds, tc.width)
			}

			// 2. Grid browse pane must keep its full width (allowing SplitView's subtle depth scale,
			//    and overlapping behind the floating drawer rather than splitting side-by-side).
			browseAfter, ok := tt.AccessByRole(ui.RoleRegion, "历史列表")
			if !ok {
				t.Fatalf("%s missing 历史列表 region while drawer is open", tc.name)
			}
			if browseAfter.Bounds.W < browseBefore.Bounds.W*0.95 || drawer.Bounds.X >= browseAfter.Bounds.X+browseAfter.Bounds.W-50 {
				t.Fatalf("%s grid browse pane did not stay behind floating drawer: before=%+v after=%+v drawer=%+v", tc.name, browseBefore.Bounds, browseAfter.Bounds, drawer.Bounds)
			}

			// 3. Toolbar must not show single-pane back button in grid mode.
			if _, ok := tt.AccessByRole(ui.RoleButton, "返回历史"); ok {
				t.Fatalf("%s unexpected single-pane 返回历史 back button in grid layout", tc.name)
			}

			// 4. Closing via button dismisses the floating drawer cleanly.
			if err := tt.Click("关闭详情"); err != nil {
				t.Fatalf("%s click 关闭详情 failed: %v", tc.name, err)
			}
			tt.Advance(300 * time.Millisecond)
			if historyDrawerVisible(tt) {
				t.Fatalf("%s expected drawer closed after clicking 关闭详情", tc.name)
			}

			// 5. Re-open and verify Escape closes the floating drawer.
			d.history.OpenDetails()
			d.publishView()
			tt.Frame()
			tt.Advance(350 * time.Millisecond)
			tt.Key(0, ui.KeyEscape)
			tt.Advance(300 * time.Millisecond)
			if historyDrawerVisible(tt) {
				t.Fatalf("%s expected Escape to close floating drawer", tc.name)
			}
		})
	}

	// Regression check: list layout at narrow width still uses single-pane detail + back button.
	t.Run("list-layout-unchanged", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		d.live.Browse.Layout = "list"
		attachWindowsControls(d)
		tt := ui.NewTesterWith(func() { d.view() }, 600, 640, ui.TesterOptions{Dark: false})
		d.history.OpenDetails()
		d.publishView()
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, "返回历史"); !ok {
			t.Fatal("expected single-pane 返回历史 back button in narrow list layout")
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, "关闭详情"); ok {
			t.Fatal("unexpected floating drawer 关闭详情 button in narrow list layout")
		}
	})
}
