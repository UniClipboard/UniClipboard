package desktopui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func scenarioHistoryDeleteSelection(t *testing.T) {
	for _, action := range []string{"menu", "hover", "grid", "button"} {
		t.Run(action, func(t *testing.T) { scenarioHistoryRangeDelete(t, action) })
	}
	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			data := fixtures.Desktop("light")
			data.Layout = layout
			data.Entries = nil
			for _, id := range []string{"first", "second", "third", "fourth"} {
				data.Entries = append(data.Entries, fixtures.EntrySeed{ID: id, Title: id, Text: id})
			}
			desktop := openFixtureDesktop(t, "history", data)
			d := desktop.d
			tt := ui.NewTesterWith(desktop.View, 1200, 800, ui.TesterOptions{})
			tt.Advance(250 * time.Millisecond)
			assertSelection := func(id string) {
				t.Helper()
				tt.Frame()
				if current := d.live.Browse.Current(); current == nil || current.ID != id || !slices.Equal(selectedHistoryRows(tt, data.Entries), []string{id}) {
					t.Fatalf("history selection is %q, detail ID is %q, want %s", selectedHistoryRows(tt, data.Entries), d.live.Browse.Selected, id)
				}
				if layout == "list" {
					if row, ok := tt.AccessByRole(ui.RoleListItem, id); !ok || !row.Selected {
						t.Fatalf("history row %s is not selected in the rendered list", id)
					}
				}
			}
			deleteSelected := func(id string) {
				t.Helper()
				count := len(d.live.Browse.Rows)
				tt.Key(0, ui.KeyDelete)
				if err := tt.Click("移除"); err != nil {
					t.Fatalf("confirm deletion of %s: %v", id, err)
				}
				proof.WaitView(t, tt, func() bool { return !d.live.Busy && len(d.live.Browse.Rows) == count-1 })
				if slices.ContainsFunc(d.live.Browse.Rows, func(row browse.Entry) bool { return row.ID == id }) {
					t.Fatalf("deleted history %s remains", id)
				}
			}
			row, ok := tt.AccessByRole(ui.RoleListItem, "second")
			if !ok {
				t.Fatalf("second history item is missing: %v", tt.Texts())
			}
			tt.ClickAt(row.Bounds.Center())
			assertSelection("second")
			deleteSelected("second")
			assertSelection("third")
			proof.Capture(t, tt)

			key := ui.KeyDown
			if layout == "grid" {
				key = ui.KeyRight
			}
			tt.Key(0, key)
			assertSelection("fourth")
			deleteSelected("fourth")
			assertSelection("third")
			deleteSelected("third")
			assertSelection("first")
			deleteSelected("first")
			if d.live.Browse.Current() != nil || d.live.Browse.Selected != "" || len(selectedHistoryRows(tt, data.Entries)) != 0 {
				t.Fatal("empty history still has a selection")
			}
		})
	}
}

type deletionProbe struct {
	history.Browser
	history.Edits
	history.Completions
	targets []string
}

func (p *deletionProbe) PrepareDelete(ids []string) func(context.Context) error {
	p.targets = slices.Clone(ids)
	return p.Edits.PrepareDelete(ids)
}

func scenarioHistoryRangeDelete(t *testing.T, action string) {
	data := fixtures.Desktop("light")
	data.Layout = "list"
	data.Status.Pending = nil
	if action == "grid" {
		data.Layout = "grid"
	}
	data.Entries = nil
	for _, id := range []string{"first", "second", "third", "fourth", "fifth"} {
		data.Entries = append(data.Entries, fixtures.EntrySeed{ID: id, Title: id, Text: id})
	}
	desktop := openFixtureDesktop(t, "history", data)
	d := desktop.d
	browser := d.live.Browse.History
	probe := &deletionProbe{Browser: browser, Edits: browser, Completions: browser}
	d.live.Browse.History = probe
	tt := ui.NewTesterWith(desktop.View, 1200, 800, ui.TesterOptions{})
	proof.Capture(t, tt)
	tt.Advance(250 * time.Millisecond)
	point := func(id string) ui.Point {
		t.Helper()
		// A grid row with one card inherits the card name. Hit the nested card.
		for _, row := range slices.Backward(tt.AccessAll()) {
			if row.Role == ui.RoleListItem && row.Name == id {
				return row.Bounds.Center()
			}
		}
		t.Fatalf("missing row %s", id)
		return ui.Point{}
	}
	extend := func(id string) {
		t.Helper()
		if action == "grid" {
			tt.Advance(300 * time.Millisecond)
			if err := tt.Click("关闭详情"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(300 * time.Millisecond)
		}
		target := point(id)
		tt.MoveTo(target)
		// A list row paints its hover before the quick-copy action appears.
		// Keep the pointer on the same card through the hover delay.
		proof.WaitView(t, tt, func() bool {
			for _, row := range slices.Backward(tt.AccessAll()) {
				if row.Role == ui.RoleListItem && row.Name == id && row.Bounds.Center() == target && historyQuickCopyIn(tt, row.Bounds) {
					return true
				}
			}
			return false
		})
		tt.Press(target, ui.Shift)
		tt.Release(target)
		tt.HoldModifiers(0)
	}
	tt.ClickAt(point("second"))
	d.live.Browse.ContentRevision++
	d.publishView()
	tt.Frame()
	extend("fifth")
	if got := selectedHistoryRows(tt, data.Entries); !slices.Equal(got, []string{"second", "third", "fourth", "fifth"}) {
		t.Fatalf("extended range %v", got)
	}
	extend("fourth")
	tt.Advance(300 * time.Millisecond)
	want := []string{"second", "third", "fourth"}
	if got := selectedHistoryRows(tt, data.Entries); !slices.Equal(got, want) {
		t.Fatalf("range %v, want %v", got, want)
	}
	t.Run("selection", func(t *testing.T) { proof.Capture(t, tt) })
	if action == "button" {
		tt.Key(0, ui.KeyDelete)
		if !slices.Equal(probe.targets, want) {
			t.Fatalf("delete key targets %v", probe.targets)
		}
		if err := tt.Click("取消"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(250 * time.Millisecond)
		probe.targets = nil
		if len(d.live.Browse.Rows) != 5 || !slices.Equal(selectedHistoryRows(tt, data.Entries), want) {
			t.Fatal("cancel changed history or selection")
		}
	}
	switch action {
	case "hover":
		tt.MoveTo(point("third"))
		tt.Key(0, ui.KeyD)
	default:
		if action == "menu" {
			tt.RightClickAt(point("third"))
		}
		if err := tt.Click("删除"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(probe.targets, want) {
		t.Fatalf("confirm %v, want %v", probe.targets, want)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("删除 3 条历史？") {
		t.Fatal("missing three-entry deletion prompt")
	}
	t.Run("confirmation", func(t *testing.T) { proof.Capture(t, tt) })
	if err := tt.Click("移除"); err != nil {
		t.Fatal(err)
	}
	proof.WaitView(t, tt, func() bool { return !d.live.Busy && len(d.live.Browse.Rows) == 2 })
	if d.live.Browse.Rows[0].ID != "first" || d.live.Browse.Rows[1].ID != "fifth" {
		t.Fatal("unselected rows changed")
	}
}

// Single-card groups can repeat a card's name. Keep the display order
// and count each fixture record once, regardless of the group wrapper.
func selectedHistoryRows(tt *ui.Tester, records []fixtures.EntrySeed) []string {
	selected := map[string]bool{}
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleListItem && node.Selected {
			selected[node.Name] = true
		}
	}
	var ids []string
	for _, record := range records {
		if selected[record.Title] {
			ids = append(ids, record.ID)
		}
	}
	return ids
}
