package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionSegmentedControl(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		v := ui.NewSignal("list")
		changes := 0
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16)).Children(func() {
				k.SegmentedControl(SegmentedControlProps{Label: "View", Value: v, Items: []SegmentedItem{
					{Value: "list", Label: "List", Icon: IconList},
					{Value: "grid", Label: "Grid", Icon: IconGrid, IconOnly: true},
					{Value: "text", Label: "Text"},
				}}).OnChange(func() { changes++ })
			})
		}
		tt := compositionTester(t, view, 500, 200)
		if err := tt.Click("Text"); err != nil {
			t.Fatal(err)
		}
		if v.Peek() != "text" || changes != 1 {
			t.Fatalf("v=%q changes=%d", v.Peek(), changes)
		}
		tt.Key(0, ui.KeyLeft)
		if v.Peek() != "text" {
			t.Fatalf("source arrows move focus without committing selection: %q", v.Peek())
		}
		if info, ok := tt.AccessByRole(ui.RoleToggleButton, "Grid"); !ok || !info.Focused {
			t.Fatalf("Grid focus after arrow: %+v ok=%v", info, ok)
		}
		tt.Key(0, ui.KeySpace)
		if v.Peek() != "grid" || changes != 2 {
			t.Fatalf("Space commits grid: value=%q changes=%d", v.Peek(), changes)
		}
		if info, ok := tt.AccessByRole(ui.RoleToggleButton, "Grid"); !ok || !info.Checked {
			t.Fatalf("grid toggle: %+v ok=%v", info, ok)
		}
	})
}
