package desktopui

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func TestQuickPanelBottomUpLayoutNavigationAndAnchors(t *testing.T) {
	p, _ := newFixtureQuickWithClipboard(t, "dark", "history")
	p.bottomUp = true
	p.revealSelection = true
	p.keyboard = true

	tt := ui.NewTesterWith(p.panel, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
	// Advance a couple frames so post-layout ScrollIntoView and geometry sync settle.
	tt.Frame()
	tt.Frame()

	actionsBtn, ok := tt.AccessByRole(ui.RoleButton, "操作")
	if !ok {
		t.Fatal("missing footer actions button")
	}
	search, ok := tt.AccessByRole(ui.RoleTextField, "搜索快捷面板")
	if !ok {
		t.Fatal("missing search input")
	}
	if actionsBtn.Bounds.Y >= 34 {
		t.Fatalf("expected footer at top in bottom-up mode, got actions Y=%v", actionsBtn.Bounds.Y)
	}
	if search.Bounds.Y < qpPanelHeight-qpSearchRowHeight {
		t.Fatalf("expected search field at bottom in bottom-up mode, got Y=%v (panelH=%d)", search.Bounds.Y, qpPanelHeight)
	}

	row0, ok := tt.AccessByRole(ui.RoleButton, "历史："+p.rows[0].title)
	if !ok {
		t.Fatalf("missing row 0 %q", p.rows[0].title)
	}
	row1, ok := tt.AccessByRole(ui.RoleButton, "历史："+p.rows[1].title)
	if !ok {
		t.Fatalf("missing row 1 %q", p.rows[1].title)
	}
	row2, ok := tt.AccessByRole(ui.RoleButton, "历史："+p.rows[2].title)
	if !ok {
		t.Fatalf("missing row 2 %q", p.rows[2].title)
	}
	if !(row0.Bounds.Y > row1.Bounds.Y && row1.Bounds.Y > row2.Bounds.Y) {
		t.Fatalf("expected bottom-to-top row order (row0.Y > row1.Y > row2.Y), got row0=%v row1=%v row2=%v",
			row0.Bounds.Y, row1.Bounds.Y, row2.Bounds.Y)
	}
	if row0.Bounds.Y+row0.Bounds.H > search.Bounds.Y+10 {
		t.Fatalf("expected row 0 above search row, got row0=%+v search=%+v", row0.Bounds, search.Bounds)
	}

	// Satellite anchor follows active row (starting at bottom row 0, moving upward as Up is pressed).
	if got := p.satellitePlacement(); got != mygo.PlacementRight {
		t.Fatalf("normal preview satellite placement = %q, want %q", got, mygo.PlacementRight)
	}
	anchor0 := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
	if anchor0.Y < qpPanelHeight/2 {
		t.Fatalf("expected initial satellite anchor near bottom for row 0, got %+v", anchor0)
	}

	// Up key advances visually upward (0 -> 1 -> 2), Down key moves back toward 0.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if p.selected != 1 {
		t.Fatalf("KeyUp in bottom-up mode selected %d, want 1", p.selected)
	}
	anchor1 := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
	if anchor1.Y >= anchor0.Y {
		t.Fatalf("expected satellite anchor to follow row 1 upward, got row0.Y=%d row1.Y=%d", anchor0.Y, anchor1.Y)
	}

	tt.Key(ui.Ctrl, ui.KeyP)
	tt.Frame()
	if p.selected != 2 {
		t.Fatalf("Ctrl+P in bottom-up mode selected %d, want 2", p.selected)
	}

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if p.selected != 1 {
		t.Fatalf("KeyDown in bottom-up mode selected %d, want 1", p.selected)
	}

	tt.Key(ui.Ctrl, ui.KeyN)
	tt.Frame()
	if p.selected != 0 {
		t.Fatalf("Ctrl+N in bottom-up mode selected %d, want 0", p.selected)
	}

	// Shift+Up extends multi-select upward (0 -> 1).
	tt.Key(ui.Shift, ui.KeyUp)
	tt.Frame()
	if !p.inMultiSelect() || p.selected != 1 {
		t.Fatalf("Shift+Up in bottom-up mode = (multi=%v selected=%d), want (true, 1)", p.inMultiSelect(), p.selected)
	}
	if got := p.satellitePlacement(); got != mygo.PlacementRightEnd {
		t.Fatalf("multi-select satellite placement in bottom-up mode = %q, want %q", got, mygo.PlacementRightEnd)
	}

	// Action menu remains top-to-bottom even when panel is bottom-up.
	p.exitMultiSelect()
	p.openActions()
	tt.Frame()
	firstCursor := p.cursor
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if p.cursor <= firstCursor {
		t.Fatalf("action menu KeyDown should advance downward, got %d -> %d", firstCursor, p.cursor)
	}
	p.menu = ""

	// Suggestion flyout anchors at the bottom search row.
	sugAnchor := p.suggestionAnchorBounds(qpPanelWidth, qpSuggestFlyoutWidth)
	if sugAnchor.Y < qpPanelHeight-qpSearchRowHeight-4 {
		t.Fatalf("expected suggestion anchor at bottom search row, got %+v", sugAnchor)
	}
}

func TestQuickPanelBottomUpFallbackAnchorAndStableSatellite(t *testing.T) {
	p, _ := newFixtureQuickWithClipboard(t, "dark", "history")
	p.bottomUp = true
	p.anchor = ui.Rect{}
	p.listViewport = ui.Rect{}

	fallback := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
	if fallback.Y < qpPanelHeight-qpSearchRowHeight-40 {
		t.Fatalf("expected bottom-up fallback satellite anchor near bottom, got %+v", fallback)
	}

	p.stableSatellite = true
	if got := p.satellitePlacement(); got != mygo.PlacementRightEnd {
		t.Fatalf("stableSatellite placement in bottom-up mode = %q, want %q", got, mygo.PlacementRightEnd)
	}
	p.bottomUp = false
	if got := p.satellitePlacement(); got != mygo.PlacementRightStart {
		t.Fatalf("stableSatellite placement in top-down mode = %q, want %q", got, mygo.PlacementRightStart)
	}
}

func TestQuickPanelBottomUpOverflowInitialScrollShowsNewestItems(t *testing.T) {
	p, _ := newFixtureQuickWithClipboard(t, "dark", "history")
	// Stop background fixture sync so synthetic overflow rows are never overwritten by async refreshes.
	p.live.binding.Events.Close()
	p.bottomUp = true
	// Simulate opening empty while async loadHistory is in-flight.
	p.live.binding.read.Rows = nil
	p.rows = nil
	p.entries = nil
	p.revealSelection = false

	tt := ui.NewTesterWith(p.panel, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
	tt.Frame()

	// Populate 30 items (overflowing the ~284px list viewport) through live.poll
	// so the real empty->populated revealSelection path in live_quick.go is exercised.
	entries := make([]browse.Entry, 30)
	for i := range entries {
		entries[i] = browse.Entry{
			ID:     "overflow-" + string(rune('a'+i/26)) + string(rune('a'+i%26)),
			Title:  "条目 " + string(rune('A'+i%26)) + "-" + string(rune('0'+i/10)) + string(rune('0'+i%10)),
			Text:   "body",
			Kind:   desktopkit.KindText,
			Source: "local",
		}
	}
	p.live.binding.read.Rows = entries
	p.live.seen = 0
	p.keyboard = false // Even if pointer touched the panel before history arrived, newest item must still be revealed.
	p.live.poll(p)

	tt.Frame()
	tt.Frame()
	tt.Frame()

	newest, ok := tt.AccessByRole(ui.RoleButton, "历史："+entries[0].Title)
	if !ok {
		t.Fatalf("missing newest item %q", entries[0].Title)
	}
	oldest, ok := tt.AccessByRole(ui.RoleButton, "历史："+entries[len(entries)-1].Title)
	if !ok {
		t.Fatalf("missing oldest item %q", entries[len(entries)-1].Title)
	}
	if p.listViewport.H <= 0 {
		t.Fatalf("expected non-empty listViewport, got %+v", p.listViewport)
	}
	vpTop := p.listViewport.Y
	vpBottom := p.listViewport.Y + p.listViewport.H
	if newest.Bounds.Y < vpTop || newest.Bounds.Y+newest.Bounds.H > vpBottom+1 {
		t.Fatalf("expected newest item (⌘1) visible at bottom of viewport [%v, %v], got %+v", vpTop, vpBottom, newest.Bounds)
	}
	if oldest.Bounds.Y+oldest.Bounds.H > vpTop {
		t.Fatalf("expected oldest item scrolled above viewport top %v, got %+v", vpTop, oldest.Bounds)
	}
}
