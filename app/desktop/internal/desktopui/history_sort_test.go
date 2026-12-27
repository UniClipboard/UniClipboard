package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestHistorySortMainWindowToggleAndDateGrouping(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	if got := d.live.Browse.SortMode(); got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default historySortMode = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}
	if got := d.live.Browse.Query().Sort; got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default search query Sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}

	// An item last recorded yesterday and used today displays under today in recent_use mode
	// and back under yesterday in created_at mode.
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	e := browse.Entry{
		ID:         "hist-1",
		LastSeenAt: yesterday.UnixMilli(),
		LastUsedAt: now.UnixMilli(),
		Date:       browse.FormatDate(yesterday.UnixMilli()),
	}
	if got := d.live.Browse.EntryDisplayDate(e); got != browse.FormatDate(now.UnixMilli()) {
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

	if err := tt.Click("最近记录"); err != nil {
		t.Fatalf("click 最近记录: %v", err)
	}
	tt.Frame()

	if got := d.live.Browse.SortMode(); got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after selecting created_at, historySortMode = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if got := d.live.Browse.Query().Sort; got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after selecting created_at, search query Sort = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if got := d.live.Browse.EntryDisplayDate(e); got != browse.FormatDate(yesterday.UnixMilli()) {
		t.Fatalf("created_at entryDisplayDate = %q, want yesterday's date %q", got, browse.FormatDate(yesterday.UnixMilli()))
	}
}
