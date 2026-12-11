package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionTable(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var st ListState
		var del []string
		cell := func(s string) func() {
			return func() { ui.Text(s) }
		}
		rows := []TableRow{
			{ID: "r1", Cells: map[string]func(){"name": cell("Phone"), "state": cell("online")}},
			{ID: "r2", Cells: map[string]func(){"name": cell("Laptop"), "state": cell("offline")}},
			{ID: "r3", Cells: map[string]func(){"name": cell("Tablet")}},
		}
		tt := compositionTester(t, func() {
			k.Apply()
			k.Table(&st, TableProps{Label: "Devices",
				Columns: []TableColumn{{ID: "name", Label: "Name", Fill: true}, {ID: "state", Label: "State", Width: 100, Align: style.End}},
				Rows:    rows,
				OnEvent: func() {
					if ids, ok := st.DeleteRequested(); ok {
						del = ids
					}
				},
			}).Style(style.Height(300))
		}, 500, 400)
		if !tt.HasText("Phone") || !tt.HasText("State") {
			t.Fatalf("missing: %v", tt.Texts())
		}
		if err := tt.Click("Laptop"); err != nil {
			t.Fatal(err)
		}
		if got := st.Selection(); len(got) != 1 || got[0] != "r2" {
			t.Fatalf("click: %v", got)
		}
		tt.Key(ui.Shift, ui.KeyDown)
		if len(st.Selection()) != 2 {
			t.Fatalf("shift: %v", st.Selection())
		}
		tt.Key(0, ui.KeyDelete)
		if len(del) != 2 {
			t.Fatalf("delete: %v", del)
		}
	})
}

func scenarioCompositionTableEmpty(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var st ListState
		tt := compositionTester(t, func() {
			k.Apply()
			k.Table(&st, TableProps{Label: "T", Empty: "No devices"}).Style(style.Height(200))
		}, 300, 300)
		if !tt.HasText("No devices") {
			t.Fatalf("empty text: %v", tt.Texts())
		}
	})
}
