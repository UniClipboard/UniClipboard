package desktopui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func scenarioHistoryDeleteSelection(t *testing.T) {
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
				if current := d.current(); current == nil || current.id != id || !slices.Equal(d.list.Selection(), []string{id}) {
					t.Fatalf("history selection is %q, detail ID is %q, want %s", d.list.Selection(), d.selected, id)
				}
				if layout == "list" {
					if row, ok := tt.AccessByRole(ui.RoleListItem, id); !ok || !row.Selected {
						t.Fatalf("history row %s is not selected in the rendered list", id)
					}
				}
			}
			deleteSelected := func(id string) {
				t.Helper()
				count := len(d.entries)
				tt.Key(0, ui.KeyDelete)
				if err := tt.Click("移除"); err != nil {
					t.Fatalf("confirm deletion of %s: %v", id, err)
				}
				waitFixtureView(t, tt, func() bool { return !d.live.busy && len(d.entries) == count-1 })
				if slices.ContainsFunc(d.entries, func(row entry) bool { return row.id == id }) {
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
			if d.current() != nil || d.selected != "" || len(d.list.Selection()) != 0 {
				t.Fatal("empty history still has a selection")
			}
		})
	}
}
