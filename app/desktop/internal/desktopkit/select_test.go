package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionSelect(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		for _, filter := range []bool{false, true} {
			v, off := ui.NewSignal(""), ui.NewSignal("b")
			items := []SelectItem{{"a", "Alpha"}, {"b", "Beta"}, {"c", "Gamma"}}
			view := func() {
				k.Apply()
				ui.Column().Style(s.Padding(16), s.Gap(8)).Children(func() {
					k.Select(SelectProps{Items: items, Value: v, Label: "Kind", Placeholder: "Pick one", Filter: filter})
					k.Select(SelectProps{Items: items, Value: off, Label: "Locked", Disabled: true})
				})
			}
			tt := compositionTester(t, view, 400, 400)
			if !tt.HasText("Pick one") {
				t.Fatalf("placeholder missing: %v", tt.Texts())
			}
			if err := tt.Click("Kind"); err != nil {
				t.Fatal(err)
			}
			var err error

			{
				err = tt.Click("Gamma")
			}
			if err != nil {
				t.Fatal(err)
			}
			if v.Peek() != "c" {
				t.Fatalf("filter=%v v=%q", filter, v.Peek())
			}
			if !tt.HasText("Gamma") || tt.HasText("Pick one") {
				t.Fatalf("chosen label not shown: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyDown) // trigger keeps focus; arrows open/move
			tt.Key(0, ui.KeyEnter)

			_ = tt.Click("Locked")
			if off.Peek() != "b" {
				t.Fatal("disabled select changed")
			}
			if info, ok := tt.AccessByRole(ui.RolePopUpButton, "Locked"); ok && !info.Disabled {
				t.Fatalf("disabled select not exposed as disabled: %+v", info)
			}
		}
	})
}
