package desktopui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Verifies the U1 centered unified search + filter omnibar: always visible in
// the toolbar without moving the trailing command group. Clear retains focus,
// Escape on an empty input releases focus, and Cmd+F can resume typing.
func scenarioSearchDisclosure(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: true})
	proof.Capture(t, tt)
	widths := []float32{}
	read := func() float32 {
		a, ok := tt.AccessByRole(ui.RoleSearch, "")
		if !ok {
			t.Fatal("search missing")
		}
		widths = append(widths, a.Bounds.W)
		return a.Bounds.W
	}
	defer func() {
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Error(err)
				return
			}
			b, _ := json.MarshalIndent(widths, "", "  ")
			if err := os.WriteFile(filepath.Join(dir, "search-disclosure.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	initialW := read()
	if initialW < 180 || initialW > 460 {
		t.Errorf("initial unified omnibar width=%v, want within [180, 460]", initialW)
	}
	layoutBefore, _ := tt.AccessByRole(ui.RoleGroup, "显示方式")
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	if d.live.Browse.Search.Open {
		t.Error("clicking empty unified search box must not open legacy suggestion panel")
	}
	if w := read(); w != initialW {
		t.Errorf("focusing unified omnibar shifted width: got %v want %v", w, initialW)
	}
	layoutAfter, _ := tt.AccessByRole(ui.RoleGroup, "显示方式")
	if layoutAfter.Bounds != layoutBefore.Bounds {
		t.Error("search moved the layout switcher")
	}
	tt.Type("HTTP 服务示例")
	settleFixtureHistory(t, tt, d)
	if d.live.Browse.Search.Query != "HTTP 服务示例" || len(d.live.Browse.VisibleRows()) != 1 {
		t.Errorf("search input/results: %q %d", d.live.Browse.Search.Query, len(d.live.Browse.VisibleRows()))
	}
	if d.live.Browse.Search.Open {
		t.Error("plain text search must not open legacy suggestion panel")
	}
	if err := tt.Click("全部项目"); err != nil {
		t.Fatal(err)
	}
	if w := read(); w != initialW {
		t.Error("unified omnibar width changed on focus loss")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatal(err)
	}
	settleFixtureHistory(t, tt, d)
	if d.live.Browse.Search.Query != "" || len(d.live.Browse.VisibleRows()) != 22 {
		t.Error("clear did not restore all results")
	}
	tt.Type("HTTP 服务示例")
	if d.live.Browse.Search.Query != "HTTP 服务示例" {
		t.Error("clear did not retain input focus")
	}
	tt.Key(0, ui.KeyEscape)
	if d.live.Browse.Search.Query != "" {
		t.Error("Escape on plain text query without popup did not clear the query")
	}
	tt.Key(0, ui.KeyEscape)
	if active, _ := tt.TextInputActive(); active {
		t.Error("Escape after clearing the query left the input focused")
	}
	// Integrated filter popover opens via the trailing funnel button.
	if err := tt.Click("筛选条件"); err != nil {
		t.Fatal(err)
	}
	if !historyFilterVisible(tt) {
		t.Error("filter funnel button did not open filter popover")
	}
	chip, ok := tt.AccessByRole(ui.RoleButton, "文本")
	if !ok {
		t.Fatal("filter chip button 文本 missing in popover")
	}
	tt.ClickAt(ui.Point{X: chip.Bounds.X + chip.Bounds.W/2, Y: chip.Bounds.Y + chip.Bounds.H/2})
	if d.live.Browse.Search.KindLabel() != "文本" {
		t.Errorf("filter chip did not apply kind=文本, got %q", d.live.Browse.Search.KindLabel())
	}
	// Cmd+F closes the filter popover and focuses the input.
	tt.Key(ui.Cmd, ui.KeyF)
	if historyFilterVisible(tt) {
		t.Error("Cmd+F did not dismiss open filter popover")
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Error("Cmd+F did not focus unified omnibar input")
	}

	t.Run("empty-history", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "dark")
		d.live.Browse.Rows = nil
		tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: true})
		proof.Capture(t, tt)
		if err := tt.Click("搜索历史"); err != nil {
			t.Fatal(err)
		}
		if active, _ := tt.TextInputActive(); !active || d.live.Browse.Search.Query != "" {
			t.Fatalf("expected a focused empty search input: active=%v query=%q", active, d.live.Browse.Search.Query)
		}
		tt.Key(0, ui.KeyEscape)
		if active, _ := tt.TextInputActive(); active {
			t.Fatal("Escape on empty history left the empty search input focused")
		}
		if _, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史"); !ok {
			t.Fatal("exiting search hid the wide toolbar's input")
		}
		tt.Type("ignored")
		if d.live.Browse.Search.Query != "" {
			t.Fatalf("typing after Escape changed the query: %q", d.live.Browse.Search.Query)
		}
		tt.Key(ui.Cmd, ui.KeyF)
		if active, _ := tt.TextInputActive(); !active {
			t.Fatal("Cmd+F did not re-enter search")
		}
	})
}

func scenarioSearchDisclosureReducedMotion(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	proof.Capture(t, tt)
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	info, ok := tt.AccessByRole(ui.RoleSearch, "")
	if !ok || info.Bounds.W < 180 {
		t.Fatalf("Reduce Motion unified omnibar: %+v", info.Bounds)
	}
	tt.Type("HTTP")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	if d.live.Browse.Search.Query != "" {
		t.Fatalf("Reduce Motion Escape did not clear query: %q", d.live.Browse.Search.Query)
	}
}
