package desktopui

import (
	"context"
	"encoding/json"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

func TestGridA1AndGlobalDrawerD1a(t *testing.T) {
	snapDir := os.Getenv("UNIC_GRID_SNAP_DIR")
	saveSnap := func(tt *ui.Tester, name string) {
		if snapDir == "" {
			return
		}
		if err := os.MkdirAll(snapDir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(snapDir, name+".png"))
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

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", theme)
			d.live.Browse.Layout = "grid"
			d.inspector = false
			tt := ui.NewTesterWith(func() { d.view() }, 1180, 760, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			if snapDir != "" {
				tt.SetScale(2)
			}

			// 1. Grid initially shows full-width cards without the drawer open.
			if _, ok := tt.AccessByRole(ui.RoleRegion, "历史详情"); ok {
				t.Fatal("grid detail drawer must start closed")
			}
			// Source app provenance is surfaced directly on A1 cards, and the first
			// card aligns on the same 16-DIP leading rail as the toolbar and filters.
			if !tt.HasText("Google Chrome") {
				t.Fatal("expected A1 grid card to display Google Chrome source app")
			}
			gridList, ok := tt.AccessByRole(ui.RoleList, "历史网格")
			if !ok {
				t.Fatal("history grid missing")
			}
			firstCard, ok := tt.AccessByRole(ui.RoleListItem, "周一产品讨论")
			if !ok {
				t.Fatal("first grid card missing")
			}
			if got := firstCard.Bounds.X - gridList.Bounds.X; got < 15.5 || got > 16.5 {
				t.Errorf("first grid card left inset=%v, want 16 (card=%+v grid=%+v)", got, firstCard.Bounds, gridList.Bounds)
			}
			saveSnap(tt, "grid-a1-"+theme)

			// 2. Clicking the Google Chrome link card opens the D1-b floating inset full-height card with M5 motion.
			if err := tt.Click("Unic"); err != nil {
				t.Fatalf("click Unic card: %v", err)
			}
			// Mid-motion frame should still be animating in before 280ms settle.
			tt.Advance(80 * time.Millisecond)
			midDrawer, ok := tt.AccessByRole(ui.RoleRegion, "历史详情")
			if !ok {
				t.Fatal("global detail drawer missing during enter motion")
			}
			// Settle enter motion completely.
			tt.Advance(260 * time.Millisecond)
			drawer, ok := tt.AccessByRole(ui.RoleRegion, "历史详情")
			if !ok {
				t.Fatal("global detail drawer did not settle open after clicking grid card")
			}
			if midDrawer.Bounds.X <= drawer.Bounds.X {
				t.Errorf("expected M5 enter slide from right: midX=%v finalX=%v", midDrawer.Bounds.X, drawer.Bounds.X)
			}
			if drawer.Bounds.Y < 7.5 || drawer.Bounds.Y > 8.5 {
				t.Errorf("drawer top=%v, want 8 (floating inset covering titlebar)", drawer.Bounds.Y)
			}
			if drawer.Bounds.H < 743 || drawer.Bounds.H > 745 {
				t.Errorf("drawer height=%v, want 744 (window height - 16 inset)", drawer.Bounds.H)
			}
			if d.live.Browse.Selected != "link" {
				t.Errorf("selected=%q, want link", d.live.Browse.Selected)
			}
			saveSnap(tt, "grid-a1-d1b-drawer-"+theme)

			// 3. Stepping next/previous via drawer topbar pager triggers S1 content transition and settles cleanly.
			if err := tt.Click("下一条"); err != nil {
				t.Fatalf("click next in drawer: %v", err)
			}
			tt.Advance(60 * time.Millisecond)
			tt.Advance(220 * time.Millisecond)
			if d.live.Browse.Selected == "link" {
				t.Error("clicking next did not advance selection")
			}
			if err := tt.Click("上一条"); err != nil {
				t.Fatalf("click prev in drawer: %v", err)
			}
			tt.Advance(260 * time.Millisecond)
			if d.live.Browse.Selected != "link" {
				t.Errorf("clicking prev did not return to link, got %q", d.live.Browse.Selected)
			}

			// 4. Closing the drawer via Close button hides it immediately from assistive tree while playing M5 exit,
			// and clicking the already-selected card re-opens it.
			if err := tt.Click("关闭详情"); err != nil {
				t.Fatalf("click close drawer: %v", err)
			}
			if _, ok := tt.AccessByRole(ui.RoleRegion, "历史详情"); ok {
				t.Fatal("drawer remained accessible after clicking close")
			}
			tt.Advance(260 * time.Millisecond)
			if err := tt.Click("Unic"); err != nil {
				t.Fatalf("re-click already-selected card: %v", err)
			}
			tt.Advance(320 * time.Millisecond)
			if _, ok := tt.AccessByRole(ui.RoleRegion, "历史详情"); !ok {
				t.Fatal("re-clicking already-selected card did not reopen drawer")
			}

			// 5. Pressing Escape closes the drawer cleanly.
			tt.Key(0, ui.KeyEscape)
			tt.Advance(260 * time.Millisecond)
			if _, ok := tt.AccessByRole(ui.RoleRegion, "历史详情"); ok {
				t.Fatal("Escape did not close global drawer")
			}
		})
	}
}

func TestListL1UnifiedSearchU1AndMotionV3(t *testing.T) {
	snapDir := os.Getenv("UNIC_GRID_SNAP_DIR")
	saveSnap := func(tt *ui.Tester, name string) {
		if snapDir == "" {
			return
		}
		if err := os.MkdirAll(snapDir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(snapDir, name+".png"))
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

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", theme)
			d.live.Browse.Layout = "list"
			tt := ui.NewTesterWith(func() { d.view() }, 1180, 760, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			if snapDir != "" {
				tt.SetScale(2)
			}

			// 1. U1 centered unified omnibar is present in the 52-DIP toolbar with filter funnel button,
			// and the old separate 4-dropdown filter bar is gone.
			search, ok := tt.AccessByRole(ui.RoleSearch, "")
			if !ok || search.Bounds.W < 200 {
				t.Fatalf("U1 omnibar missing or too narrow: %+v", search.Bounds)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "筛选条件"); !ok {
				t.Fatal("U1 integrated filter button missing")
			}
			if _, ok := tt.AccessByRole(ui.RoleComboBox, "内容类型"); ok {
				t.Fatal("legacy standalone filter select must be removed")
			}
			saveSnap(tt, "list-l1-u1-"+theme)

			// 2. Open the U1 filter popover and toggle a chip.
			if err := tt.Click("筛选条件"); err != nil {
				t.Fatalf("click filter funnel: %v", err)
			}
			if !d.filterOpen {
				t.Fatal("filter popover did not open")
			}
			tt.Advance(220 * time.Millisecond)
			saveSnap(tt, "list-l1-u1-popover-"+theme)
			chip, ok := tt.AccessByRole(ui.RoleButton, "文本")
			if !ok {
				t.Fatal("text chip is missing")
			}
			tt.ClickAt(ui.Point{X: chip.Bounds.X + chip.Bounds.W/2, Y: chip.Bounds.Y + chip.Bounds.H/2})
			if d.live.Browse.Search.KindLabel() != "文本" {
				t.Fatalf("kind=%q, want 文本", d.live.Browse.Search.KindLabel())
			}
			// Clear all filters from inside the popover.
			if err := tt.Click("清除全部"); err != nil {
				t.Fatalf("click clear all: %v", err)
			}
			if d.live.Browse.Search.KindLabel() != "" || d.filterOpen {
				t.Fatalf("clear all did not reset state: kind=%q filterOpen=%v", d.live.Browse.Search.KindLabel(), d.filterOpen)
			}

			// 3. Switch List -> Grid (V3 directional slide + smooth card-size slider reveal).
			if err := tt.Click("网格"); err != nil {
				t.Fatalf("switch to grid: %v", err)
			}
			tt.Advance(60 * time.Millisecond)
			tt.Advance(240 * time.Millisecond)
			if d.live.Browse.Layout != "grid" {
				t.Fatalf("layout=%q, want grid", d.live.Browse.Layout)
			}
			if _, ok := tt.AccessByRole(ui.RoleSlider, "卡片大小"); !ok {
				t.Fatal("card size slider did not reveal in grid mode")
			}
			saveSnap(tt, "grid-a1-u1-"+theme)

			// 4. Switch Grid -> List and confirm card size slider hides cleanly.
			if err := tt.Click("列表"); err != nil {
				t.Fatalf("switch back to list: %v", err)
			}
			tt.Advance(260 * time.Millisecond)
			if d.live.Browse.Layout != "list" {
				t.Fatalf("layout=%q, want list", d.live.Browse.Layout)
			}
			if _, ok := tt.AccessByRole(ui.RoleSlider, "卡片大小"); ok {
				t.Fatal("card size slider remained visible in list mode")
			}
		})
	}
}

func TestOtherPagesDarkAudit(t *testing.T) {
	snapDir := os.Getenv("UNIC_GRID_SNAP_DIR")
	saveSnap := func(tt *ui.Tester, name string) {
		if snapDir == "" {
			return
		}
		if err := os.MkdirAll(snapDir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(snapDir, name+".png"))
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

	for _, page := range []string{"devices", "settings", "quick-panel"} {
		t.Run(page, func(t *testing.T) {
			d := newFixtureDesktop(t, page, "dark")
			w, h := 1180, 760
			if page == "quick-panel" {
				w, h = 420, 420
			}
			tt := ui.NewTesterWith(func() { d.view() }, float32(w), float32(h), ui.TesterOptions{Dark: true})
			if page != "quick-panel" {
				tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			}
			if snapDir != "" {
				tt.SetScale(2)
			}
			tt.Frame()
			saveSnap(tt, page+"-dark")
		})
	}
}

func TestLiveProductionParityHelpers(t *testing.T) {
	// 1. projectHistory formats TotalBytes with desktopkit.FormatBytes for readable cards and facts.
	small := browse.ProjectHistory(api.HistoryItem{ID: "a", Kind: "text", TotalBytes: 42})
	if small.Size != "42 B" {
		t.Fatalf("small size=%q, want 42 B", small.Size)
	}
	large := browse.ProjectHistory(api.HistoryItem{ID: "b", Kind: "image", TotalBytes: 286 * 1024})
	if large.Size != "286.0 KB" {
		t.Fatalf("large size=%q, want 286.0 KB", large.Size)
	}

	// 2. entryBodyText falls back to search preview before detail text is prefetched.
	e := browse.Entry{Title: "Title", Preview: "Title\nSecond line preview"}
	if got := browse.BodyText(e); got != e.Preview {
		t.Fatalf("entryBodyText=%q, want preview fallback", got)
	}
	if got := listRowExcerpt(e, e.Title); got != "Second line preview" {
		t.Fatalf("listRowExcerpt=%q, want Second line preview", got)
	}

	// 3. Live filter popover exposes only Engine-supported types, includes catalogue sources,
	//    and generates prospective count queries.
	d := newFixtureDesktop(t, "history", "light")
	d.attachFixture(fixtureBinding(&fixtureOptions{
		catalogue: map[string][]engineapi.HistorySearchCandidate{
			"source": {
				{Value: "local", Label: "本机"},
				{Value: "external", Label: "外部来源"},
			},
		},
	}))
	kinds := browse.Types
	for _, k := range kinds {
		if k[1] == "代码" || k[1] == "链接" {
			t.Fatalf("live filter popover must not expose unsupported kind %q", k)
		}
	}
	foundRich := false
	for _, k := range kinds {
		if k[1] == "富文本" {
			foundRich = true
		}
	}
	if !foundRich {
		t.Fatalf("live filter popover missing 富文本: %v", kinds)
	}
	foundExternal := false
	for _, src := range d.filterPopoverSources() {
		if src[0] == "external" {
			foundExternal = true
		}
	}
	if !foundExternal {
		t.Fatalf("live filter popover missing catalogue source external: %v", d.filterPopoverSources())
	}
	if qs := d.filterPopoverProspectiveQueries(); len(qs) == 0 {
		t.Fatal("expected prospective queries for live filter popover")
	}
}

func TestListL1HoverHasZeroLayoutJitter(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	d.live.Browse.Layout = "list"
	tt := ui.NewTesterWith(func() { d.view() }, 1180, 760, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	waitFixtureHistoryPreviews(t, tt, d)

	labels := []string{"周一产品讨论", "HTTP 服务示例", "Unic", "桌面布局.png", "设计交付 · 3 个文件"}
	baseline := make(map[string]ui.Rect, len(labels))
	for _, lbl := range labels {
		a, ok := tt.AccessByRole(ui.RoleListItem, lbl)
		if !ok {
			t.Fatalf("missing list row %q", lbl)
		}
		baseline[lbl] = a.Bounds
	}

	// Hover each row in sequence and assert every row keeps exact baseline bounds (0px jitter).
	for _, target := range labels {
		b := baseline[target]
		tt.MoveTo(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		for _, lbl := range labels {
			a, ok := tt.AccessByRole(ui.RoleListItem, lbl)
			if !ok {
				t.Fatalf("missing list row %q while hovering %q", lbl, target)
			}
			if a.Bounds != baseline[lbl] {
				t.Fatalf("row %q jittered while hovering %q: got %+v want %+v", lbl, target, a.Bounds, baseline[lbl])
			}
		}
	}
}

func TestHistoryItemContextMenu(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	// Entry 0 ("note") is pinned; entry 1 ("code") is unpinned.
	pinnedMenu := d.historyItemMenu([]string{"note"})
	if len(pinnedMenu) != 5 {
		t.Fatalf("menu entries=%d, want 5", len(pinnedMenu))
	}
	if pinnedMenu[0].ID != "copy" || pinnedMenu[1].ID != "pin" || pinnedMenu[1].Label != "取消收藏" || pinnedMenu[2].ID != "send" || !pinnedMenu[3].Separator || pinnedMenu[4].ID != "delete" || !pinnedMenu[4].Destructive {
		t.Fatalf("unexpected pinned item menu: %+v", pinnedMenu)
	}
	if len(pinnedMenu[2].Children) < 2 || pinnedMenu[2].Children[0].ID != "send:all" {
		t.Fatalf("expected send submenu targets, got %+v", pinnedMenu[2].Children)
	}

	unpinnedMenu := d.historyItemMenu([]string{"code"})
	if unpinnedMenu[1].Label != "收藏" {
		t.Fatalf("unpinned label=%q, want 置顶", unpinnedMenu[1].Label)
	}

	// Verify in-window BoardUI right-click context menu works in both list and grid layouts.
	snapDir := os.Getenv("UNIC_GRID_SNAP_DIR")
	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "dark")
			d.live.Browse.Layout = layout
			tt := ui.NewTesterWith(func() { d.view() }, 1180, 760, ui.TesterOptions{Dark: true})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			if snapDir != "" {
				tt.SetScale(2)
			}
			openMenu := func() {
				var target ui.AccessInfo
				proof.WaitView(t, tt, func() bool {
					var ok bool
					target, ok = tt.AccessByRole(ui.RoleListItem, "HTTP 服务示例")
					return ok
				})
				tt.RightClickAt(target.Bounds.Center())
				tt.Advance(200 * time.Millisecond)
			}
			clickMenu := func(label string) {
				t.Helper()
				item, ok := tt.AccessByRole(ui.RoleMenuItem, label)
				if !ok {
					t.Fatalf("BoardUI context menu missing %q", label)
				}
				tt.ClickAt(item.Bounds.Center())
			}
			openMenu()
			for _, lbl := range []string{"复制", "收藏", "发送到", "删除"} {
				if !tt.HasText(lbl) {
					t.Fatalf("BoardUI context menu missing %q", lbl)
				}
			}
			if snapDir != "" {
				if err := os.MkdirAll(snapDir, 0755); err == nil {
					if f, err := os.Create(filepath.Join(snapDir, "ctxmenu-"+layout+"-dark.png")); err == nil {
						_ = png.Encode(f, tt.Image())
						_ = f.Close()
					}
				}
			}
			clickMenu("收藏")
			settleFixtureHistory(t, tt, d)
			if !d.live.Browse.Rows[1].Pinned {
				t.Fatal("context menu pin did not pin HTTP 服务示例")
			}
			openMenu()
			clickMenu("复制")
			settleFixtureHistory(t, tt, d)
			if d.live.Notice == "" {
				t.Fatal("context menu copy did not trigger copy notice")
			}
			openMenu()
			clickMenu("删除")
			if d.confirm == nil {
				t.Fatal("context menu delete did not open confirmation dialog")
			}
		})
	}
}

func TestHistoryItemContextMenuRevealsReceivedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "received report.pdf")
	if err := os.WriteFile(path, []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		layout  string
		missing bool
	}{{layout: "list"}, {layout: "grid"}, {layout: "grid", missing: true}} {
		name := tc.layout
		if tc.missing {
			name += "_missing_file"
		}
		t.Run(name, func(t *testing.T) {
			data := fixtures.Desktop("light")
			data.Entries = []fixtures.EntrySeed{
				{ID: "received", Kind: "file", Title: "received report.pdf", Text: "received report.pdf", Source: "windows", Date: "今天 09:50"},
				{ID: "note", Kind: "text", Title: "note", Text: "note", Date: "今天 09:49"},
			}
			backend := demoapi.New(data, "")
			client := api.NewClientWithHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/history/received/actions/host.open/reveal" {
					backend.ServeHTTP(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.missing {
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`{"reason":"source_changed","error":"the file is gone"}`))
					return
				}
				_ = json.NewEncoder(w).Encode(api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: "reveal", Value: path}})
			}))
			desktop := fixtureDesktop(t.Context(), client)
			t.Cleanup(desktop.Close)
			desktop.SetHistoryFiles(nil, cuehelper.ExecuteOpenEffect)
			desktop.SetInitialWorkspace("history", tc.layout, "")
			desktop.SetPreferredLanguages([]string{"zh-CN"})
			desktop.SetRemoteAnnouncements(nil)
			var opened api.HostOpenEffect
			t.Cleanup(cuehelper.SetOpenEffectForTest(func(target, value string) error {
				opened = api.HostOpenEffect{Target: target, Value: value}
				return nil
			}))
			d := desktop.d
			tt := ui.NewTester(func() { d.view() }, 1180, 760)
			var row ui.AccessInfo
			proof.WaitView(t, tt, func() bool {
				var ok bool
				row, ok = tt.AccessByRole(ui.RoleListItem, "received report.pdf")
				return ok
			})
			tt.RightClickAt(row.Bounds.Center())
			tt.Advance(200 * time.Millisecond)
			menuItem, ok := tt.AccessByRole(ui.RoleMenuItem, d.revealInFolderLabel())
			if !ok {
				t.Fatalf("file menu missing %q", d.revealInFolderLabel())
			}
			tt.ClickAt(menuItem.Bounds.Center())
			if tc.missing {
				proof.WaitView(t, tt, func() bool { return tt.HasText("文件内容不可用。") })
				if opened.Target != "" {
					t.Fatal("attempted to reveal an unavailable file")
				}
			} else {
				proof.WaitView(t, tt, func() bool { return opened.Target != "" })
				if opened.Target != "reveal" || opened.Value != path {
					t.Fatalf("unexpected open effect: %+v", opened)
				}
			}
			for _, ids := range [][]string{{"note"}, {"received", "note"}} {
				for _, entry := range d.historyItemMenu(ids) {
					if entry.ID == "reveal" {
						t.Errorf("unexpected reveal action for %v", ids)
					}
				}
			}
		})
	}
}

func TestHistoryItemContextMenuSuppressesHoverQuickCopy(t *testing.T) {
	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "dark")
			d.live.Browse.Layout = layout
			tt := ui.NewTesterWith(func() { d.view() }, 1180, 760, ui.TesterOptions{Dark: true})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			waitFixtureHistoryPreviews(t, tt, d)
			var target ui.AccessInfo
			proof.WaitView(t, tt, func() bool {
				var ok bool
				target, ok = tt.AccessByRole(ui.RoleListItem, "HTTP 服务示例")
				return ok
			})
			cx := target.Bounds.X + target.Bounds.W/2
			cy := target.Bounds.Y + target.Bounds.H/2

			hasQuickCopy := func() bool {
				for _, node := range tt.AccessAll() {
					if node.Role == ui.RoleButton && node.Name == "复制" {
						b := node.Bounds
						if b.X >= target.Bounds.X && b.Y >= target.Bounds.Y &&
							b.X+b.W <= target.Bounds.X+target.Bounds.W+4 &&
							b.Y+b.H <= target.Bounds.Y+target.Bounds.H+4 {
							return true
						}
					}
				}
				return false
			}
			hasMenu := func() bool {
				_, ok := tt.AccessByRole(ui.RoleMenuItem, "复制")
				return ok
			}

			// Hover shows quick-copy button.
			tt.MoveTo(ui.Point{X: cx, Y: cy})
			proof.WaitView(t, tt, hasQuickCopy)

			// Right-click opens context menu and suppresses hover quick-copy across all enter frames.
			tt.PressButton(ui.Point{X: cx, Y: cy}, 1, 1)
			if !hasMenu() {
				t.Fatal("expected context menu after right-click press")
			}
			if hasQuickCopy() {
				t.Error("quick-copy still visible on right-click press while menu open")
			}
			tt.ReleaseButton(ui.Point{X: cx, Y: cy}, 1)
			if hasQuickCopy() {
				t.Error("quick-copy still visible on right-click release while menu open")
			}
			for i := 0; i < 10; i++ {
				tt.Advance(16 * time.Millisecond)
				if hasQuickCopy() {
					t.Errorf("right-click #1 frame %d: quick-copy flashed while menu open", i+1)
				}
			}

			// Moving pointer onto the card outside the menu panel must not flash quick-copy.
			tt.MoveTo(ui.Point{X: target.Bounds.X + 10, Y: cy})
			if hasQuickCopy() {
				t.Error("quick-copy appeared on pointer move while menu open")
			}

			// Re-right-clicking at another point on the card must not flash quick-copy.
			nx, ny := target.Bounds.X+24, cy
			tt.PressButton(ui.Point{X: nx, Y: ny}, 1, 1)
			if hasQuickCopy() {
				t.Error("quick-copy flashed on second right-click press")
			}
			tt.ReleaseButton(ui.Point{X: nx, Y: ny}, 1)
			if hasQuickCopy() {
				t.Error("quick-copy flashed on second right-click release")
			}
			if !hasMenu() {
				t.Error("expected context menu open after second right-click")
			}
			for i := 0; i < 10; i++ {
				tt.Advance(16 * time.Millisecond)
				if hasQuickCopy() {
					t.Errorf("right-click #2 frame %d: quick-copy flashed while menu open", i+1)
				}
			}

			// Closing the menu restores hover quick-copy.
			tt.Key(0, ui.KeyEscape)
			if hasMenu() {
				t.Fatal("expected menu closed after Escape")
			}
			tt.MoveTo(ui.Point{X: cx, Y: cy})
			if !hasQuickCopy() {
				t.Error("expected quick-copy button to reappear on hover after menu closes")
			}
		})
	}
}

func TestHistoryItemContextMenuPluginActions(t *testing.T) {
	dir, err := os.MkdirTemp("", "unic-ctx-action-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	called := make(chan string, 4)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/history/") && strings.Contains(r.URL.Path, "/actions/") {
			called <- r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"applied":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})}
	defer func() { _ = srv.Close() }()
	go func() { _ = srv.Serve(ln) }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	live := fixtureBinding(&fixtureOptions{
		ctx:     ctx,
		client:  api.NewClient(socket),
		jobs:    make(chan func(context.Context) func(), 4),
		results: make(chan func(), 4),

		items: map[string]api.HistoryItem{
			"note":  {ID: "note", Kind: "text"},
			"code":  {ID: "code", Kind: "text"},
			"photo": {ID: "photo", Kind: "image"},
			"dir":   {ID: "dir", Kind: "directory"},
		},
		actions: []api.Action{
			{Key: "example.texttools/upper", PluginID: "example.texttools", Title: "转大写", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementHistoryToolbar}, PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify}},
			{Key: "example.toolbar/only", PluginID: "example.toolbar", Title: "仅工具栏", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementHistoryToolbar}, PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify}},
			{Key: "example.qp/only", PluginID: "example.qp", Title: "仅快捷面板", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementQuickPanel}, PostActions: []string{plugin.ActionPostCopy}},
			{Key: "unic.wenshushu/share", PluginID: "unic.wenshushu", Title: "临时分享", Accepts: []string{"text", "image", "files"}, Placements: []string{plugin.ActionPlacementHistoryItemMenu}, PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostPresent}},
		},
	})
	session := historyapp.New(ctx, fixtureSession(live).Client, false, live.Events.Post)
	live.Browse.History = &session
	go fixtureSession(live).Work()

	d := newFixtureDesktop(t, "history", "light")
	d.attachFixture(live)

	// 1. Single text item: only text + history.item_menu actions appear inside the "动作" submenu.
	textMenu := d.historyItemMenu([]string{"note"})
	if len(textMenu) != 6 || textMenu[3].ID != "actions" || textMenu[3].Label != "动作" {
		t.Fatalf("expected actions submenu at index 3, got %+v", textMenu)
	}
	var gotIDs []string
	for _, ch := range textMenu[3].Children {
		gotIDs = append(gotIDs, ch.ID)
	}
	wantIDs := []string{"action:example.texttools/upper", "action:unic.wenshushu/share"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("text submenu actions = %v, want %v", gotIDs, wantIDs)
	}
	if textMenu[3].Children[0].Subtitle != "example.texttools" || textMenu[3].Children[1].Subtitle != "unic.wenshushu" {
		t.Fatalf("unexpected plugin subtitles: %+v", textMenu[3].Children)
	}

	// 2. ActionDock more menu filtering respects history.actionbar_more / history.toolbar placement.
	toolbarEntries := d.historyActionsFor("note", "", plugin.ActionPlacementHistoryActionBarMore, plugin.ActionPlacementHistoryToolbar)
	var toolbarIDs []string
	for _, it := range toolbarEntries {
		toolbarIDs = append(toolbarIDs, it.ID)
	}
	wantToolbar := []string{"example.texttools/upper", "example.toolbar/only"}
	if !slices.Equal(toolbarIDs, wantToolbar) {
		t.Fatalf("toolbar actions = %v, want %v", toolbarIDs, wantToolbar)
	}

	// 3. Single image item: shows image-accepting item_menu action only.
	imgMenu := d.historyItemMenu([]string{"photo"})
	if len(imgMenu) != 6 || imgMenu[3].ID != "actions" || len(imgMenu[3].Children) != 1 || imgMenu[3].Children[0].ID != "action:unic.wenshushu/share" {
		t.Fatalf("unexpected image menu: %+v", imgMenu)
	}

	// 4. Directory item with no matching actions: hides "动作" submenu.
	dirMenu := d.historyItemMenu([]string{"dir"})
	if len(dirMenu) != 5 {
		t.Fatalf("expected actions submenu hidden for unmatched kind, got %+v", dirMenu)
	}

	// 5. Multi-selection: hides "动作" submenu.
	multiMenu := d.historyItemMenu([]string{"note", "code"})
	if len(multiMenu) != 5 {
		t.Fatalf("expected actions submenu hidden for multi-selection, got %+v", multiMenu)
	}

	// 6. Busy state disables the submenu and its children.
	live.Busy = true
	busyMenu := d.historyItemMenu([]string{"note"})
	if len(busyMenu) != 6 || !busyMenu[3].Disabled || !busyMenu[3].Children[0].Disabled {
		t.Fatalf("expected busy actions submenu disabled, got %+v", busyMenu)
	}
	live.Busy = false

	// 7. End-to-end BoardUI right-click -> submenu -> click executes the action on the item.
	snapDir := os.Getenv("UNIC_GRID_SNAP_DIR")
	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "dark")
			d.live.Browse.Layout = layout
			live.Browse.RequestedKey = d.live.Browse.QueryKey()
			live.Browse.History.(*historyapp.Session).Schedule(time.Now().Add(time.Hour))

			live.Message = ""
			live.Browse.Problem = ""
			d.attachFixture(live)
			tt := ui.NewTesterWith(func() { d.view() }, 1180, 760, ui.TesterOptions{Dark: true})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			if snapDir != "" {
				tt.SetScale(2)
			}
			target, ok := tt.AccessByRole(ui.RoleListItem, "HTTP 服务示例")
			if !ok {
				t.Fatal("missing HTTP 服务示例 item")
			}
			tt.RightClickAt(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
			tt.Advance(200 * time.Millisecond)
			sub, ok := tt.AccessByRole(ui.RoleMenuItem, "动作")
			if !ok {
				t.Fatalf("context menu missing 动作 submenu item for %s layout", layout)
			}
			tt.MoveTo(ui.Point{X: sub.Bounds.X + sub.Bounds.W/2, Y: sub.Bounds.Y + sub.Bounds.H/2})
			tt.Advance(200 * time.Millisecond)
			if !tt.HasText("转大写") || !tt.HasText("example.texttools") || !tt.HasText("临时分享") || !tt.HasText("unic.wenshushu") || tt.HasText("仅工具栏") || tt.HasText("仅快捷面板") {
				t.Fatalf("unexpected submenu items for %s layout: %v", layout, tt.Texts())
			}
			if snapDir != "" {
				if err := os.MkdirAll(snapDir, 0755); err == nil {
					if f, err := os.Create(filepath.Join(snapDir, "ctxmenu-actions-"+layout+"-dark.png")); err == nil {
						_ = png.Encode(f, tt.Image())
						_ = f.Close()
					}
				}
			}
			if err := tt.Click("转大写"); err != nil {
				t.Fatalf("click action in submenu: %v", err)
			}
			select {
			case path := <-called:
				if path != "/v1/history/code/actions/example.texttools/upper" {
					t.Fatalf("unexpected action path: %s", path)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("action endpoint was not called")
			}
			deadline := time.Now().Add(5 * time.Second)
			for live.Busy && time.Now().Before(deadline) {
				select {
				case apply := <-fixtureSession(live).Results:
					apply()
				case <-time.After(10 * time.Millisecond):
				}
			}
			if live.Busy || d.live.Notice != "已复制" {
				t.Fatalf("action did not complete cleanly: busy=%v notice=%q msg=%q", live.Busy, d.live.Notice, live.Message)
			}
		})
	}
}
