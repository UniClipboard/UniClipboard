package desktopkit

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionWithTooltip(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(60)).Children(func() {
				b := ui.ButtonBase().Style(s.Padding(8)).Label("Pin")
				b.Children(func() { ui.Text("Pin") })
				k.WithTooltip(b, "Pin this item")
				k.WithTooltip(ui.Text("plain"), "")
			})
		}
		tt := compositionTester(t, view, 400, 300)
		if tt.HasText("Pin this item") {
			t.Fatal("tooltip shown without hover")
		}
		r, ok := tt.Find("Pin")
		if !ok {
			t.Fatal("no anchor")
		}
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Advance(2 * time.Second)
		if !tt.HasText("Pin this item") {
			t.Fatalf("tooltip not shown on hover: %v", tt.Texts())
		}
	})
}
