package desktopui

import (
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestHistorySortMainWindowToggleAndDateGrouping(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	if got := d.live.read.SortMode(); got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default historySortMode = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}
	if got := d.live.read.Query().Sort; got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default search query Sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}

	// An item created yesterday and used today displays under today in recent_use mode
	// and back under yesterday in created_at mode.
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	e := browse.Entry{
		ID:         "hist-1",
		CreatedAt:  yesterday.UnixMilli(),
		LastUsedAt: now.UnixMilli(),
		Date:       browse.FormatDate(yesterday.UnixMilli()),
	}
	if got := d.live.read.EntryDisplayDate(e); got != browse.FormatDate(now.UnixMilli()) {
		t.Fatalf("recent_use entryDisplayDate = %q, want today's date %q", got, browse.FormatDate(now.UnixMilli()))
	}

	tt := ui.NewTester(func() { d.view() }, 1024, 700)
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleMenuButton, "排序方式"); !ok {
		t.Fatal("expected main window toolbar sort menu button")
	}
	if err := tt.Click("排序方式"); err != nil {
		t.Fatalf("click 排序方式: %v", err)
	}
	tt.Frame()

	if err := tt.Click("入库时间"); err != nil {
		t.Fatalf("click 入库时间: %v", err)
	}
	tt.Frame()

	if got := d.live.read.SortMode(); got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after selecting created_at, historySortMode = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if got := d.live.read.Query().Sort; got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after selecting created_at, search query Sort = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if got := d.live.read.EntryDisplayDate(e); got != browse.FormatDate(yesterday.UnixMilli()) {
		t.Fatalf("created_at entryDisplayDate = %q, want yesterday's date %q", got, browse.FormatDate(yesterday.UnixMilli()))
	}
}

func TestHistorySortQuickPanelFooterToggleAndActionMenu(t *testing.T) {
	p := newFixtureQuick(t, "light", "history")
	if got := p.currentHistorySort(); got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default quick panel sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}
	if got := p.live.binding.read.Query().Sort; got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default quick panel searchQuery().Sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}

	hasAction := func(wantLabel string) bool {
		for _, a := range p.actions() {
			if a.id == "toggle_sort" && a.label == wantLabel {
				return true
			}
		}
		return false
	}
	if !hasAction("排序：切换到入库时间") {
		t.Fatalf("expected toggle_sort action for switching to created_at, got %+v", p.actions())
	}

	tt := ui.NewTester(func() { p.panel() }, 380, 366)
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleButton, "排序方式"); !ok {
		t.Fatal("expected quick panel footer sort toggle button")
	}
	if err := tt.Click("排序方式"); err != nil {
		t.Fatalf("click 排序方式: %v", err)
	}
	tt.Frame()

	if got := p.currentHistorySort(); got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after footer click, quick panel sort = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if got := p.live.binding.read.Query().Sort; got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after footer click, quick panel searchQuery().Sort = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if !hasAction("排序：切换到最近使用") {
		t.Fatalf("expected toggle_sort action for switching back to recent_use, got %+v", p.actions())
	}

	// Toggling via action menu flips back to recent_use.
	p.runAction("toggle_sort")
	if got := p.currentHistorySort(); got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("after action toggle_sort, quick panel sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}
}
