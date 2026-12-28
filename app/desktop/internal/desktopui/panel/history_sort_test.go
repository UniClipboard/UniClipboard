package panel

import (
	"testing"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestHistorySortQuickPanelFooterToggleAndActionMenu(t *testing.T) {
	p := newFixtureQuick(t, "light", "history")
	if got := p.currentHistorySort(); got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("default quick panel sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}
	if got := p.live.binding.Browse.Query().Sort; got != engineapi.HistorySearchSortRecentUse {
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
	if !hasAction("排序：切换到最近记录") {
		t.Fatalf("expected toggle_sort action for switching to created_at, got %+v", p.actions())
	}

	tt := ui.NewTester(func() { p.Draw() }, 380, 366)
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
	if got := p.live.binding.Browse.Query().Sort; got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("after footer click, quick panel searchQuery().Sort = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	if !hasAction("排序：切换到最近使用") {
		t.Fatalf("expected toggle_sort action for switching back to recent_use, got %+v", p.actions())
	}

	// SubmitSettings rejects a second edit while the footer save is pending.
	waitFixtureQuick(t, p, func() bool { return !p.live.binding.Busy })
	if got := p.currentHistorySort(); got != engineapi.HistorySearchSortCreatedAt {
		t.Fatalf("saved footer sort = %q, want %q", got, engineapi.HistorySearchSortCreatedAt)
	}
	p.RunAction("toggle_sort")
	waitFixtureQuick(t, p, func() bool { return !p.live.binding.Busy })
	if got := p.currentHistorySort(); got != engineapi.HistorySearchSortRecentUse {
		t.Fatalf("after action toggle_sort, quick panel sort = %q, want %q", got, engineapi.HistorySearchSortRecentUse)
	}
}
