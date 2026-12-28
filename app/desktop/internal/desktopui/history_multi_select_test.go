package desktopui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func TestHistoryMultiSelectInspectorAndDock(t *testing.T) {
	data := fixtures.Desktop("dark")
	data.Layout = "list"
	data.Status.Pending = nil
	data.Entries = []fixtures.EntrySeed{
		{ID: "e1", Title: "prototype/devices.html", Text: "prototype/devices.html", Size: "22 B"},
		{ID: "e2", Title: "同步路径状态说明", Text: "同步路径状态说明正文内容", Size: "4.0 KB"},
		{ID: "e3", Title: "/private/tmp/unic-pr-228", Text: "/private/tmp/unic-pr-228", Size: "39 B"},
		{ID: "e4", Title: "fourth item", Text: "fourth item", Size: "11 B"},
	}
	desktop := openFixtureDesktop(t, "history", data)
	d := desktop.d
	d.history.SelectGroup([]string{"e1", "e2", "e3"})
	d.live.Browse.Selected = "e1"
	d.history.OpenDetails()
	d.publishView()

	tt := ui.NewTesterWith(desktop.View, 1200, 800, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(tt.Close)
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText("已选择 3 项") {
		t.Fatal("missing multi-select heading")
	}
	if !tt.HasText("0 / 3") {
		t.Fatal("missing favorite ratio fact")
	}
	if !tt.HasText("已选项目") {
		t.Fatal("missing selected items section")
	}
	if _, ok := tt.AccessByRole(ui.RoleToolbar, "批量操作"); !ok {
		t.Fatal("missing floating batch action dock")
	}

	// Batch favorite from the floating dock toggles all selected items and updates facts.
	if err := tt.Click("收藏"); err != nil {
		t.Fatalf("click favorite: %v", err)
	}
	proof.WaitView(t, tt, func() bool { return !d.live.Busy && d.live.Browse.History.AllFavorited([]string{"e1", "e2", "e3"}) })
	if !tt.HasText("3 / 3") {
		t.Fatal("favorite fact did not update to 3 / 3")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "取消收藏"); !ok {
		t.Fatal("dock button did not switch to 取消收藏")
	}

	// Removing one item from the selected-items card keeps multi-select with 2 items.
	if err := tt.Click("移出选择：同步路径状态说明"); err != nil {
		t.Fatalf("click deselect row: %v", err)
	}
	tt.Frame()
	if got := selectedHistoryRows(tt, data.Entries); !slices.Equal(got, []string{"e1", "e3"}) {
		t.Fatalf("selection after removing e2 = %v, want [e1 e3]", got)
	}
	if !tt.HasText("已选择 2 项") {
		t.Fatal("heading did not update to 2 items")
	}

	// Removing another item transitions back to single-item detail view.
	if err := tt.Click("移出选择：/private/tmp/unic-pr-228"); err != nil {
		t.Fatalf("click second deselect row: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := selectedHistoryRows(tt, data.Entries); !slices.Equal(got, []string{"e1"}) {
		t.Fatalf("selection after removing e3 = %v, want [e1]", got)
	}
	if tt.HasText("已选择 2 项") {
		t.Fatal("multi-select heading still visible for single item")
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作"); !ok {
		t.Fatal("single-item action dock did not return")
	}

	// Re-select 3 items and click 取消选择 to clear selection cleanly.
	d.history.SelectGroup([]string{"e1", "e2", "e3"})
	d.live.Browse.Selected = "e1"
	d.publishView()
	tt.Frame()
	if err := tt.Click("取消选择"); err != nil {
		t.Fatalf("click clear selection: %v", err)
	}
	tt.Frame()
	if got := selectedHistoryRows(tt, data.Entries); len(got) != 0 {
		t.Fatalf("selection after clear = %v, want empty", got)
	}
	if !tt.HasText("未选择历史") {
		t.Fatal("expected empty detail state after clearing selection")
	}
}

func TestHistoryMultiSelectOverflowFooter(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Layout = "list"
	data.Status.Pending = nil
	data.Entries = nil
	const maxMultiPreviewItems = 10
	ids := make([]string, 0, maxMultiPreviewItems+3)
	for i := range maxMultiPreviewItems + 3 {
		id := fmt.Sprintf("item-%02d", i+1)
		ids = append(ids, id)
		data.Entries = append(data.Entries, fixtures.EntrySeed{ID: id, Title: id, Text: id, Size: "12 B"})
	}
	desktop := openFixtureDesktop(t, "history", data)
	d := desktop.d
	d.history.SelectGroup(ids)
	d.live.Browse.Selected = ids[0]
	d.history.OpenDetails()
	d.publishView()

	tt := ui.NewTesterWith(desktop.View, 1200, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(tt.Close)
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText("还有 3 项已选中") {
		t.Fatal("missing overflow footer for >10 selected items")
	}
}
