package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionTaskPanel(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		backs, nexts := 0, 0
		disabled := ui.NewSignal(false)
		view := func() {
			k.Apply()
			ui.Column().Style(style.Padding(20), style.Grow(1)).Children(func() {
				ui.Dynamic(func() {
					k.TaskPanel(TaskPanelProps{
						Title: "Pair device", Description: "Enter the code", Stage: "Step 2 of 3",
						BackLabel: "Back", BackDisabled: disabled.Get(), OnBack: func() { backs++ },
					}, func() { ui.Text("form body") }, func() {
						k.Button("Next", ButtonProps{Variant: Primary}).OnClick(func() {
							nexts++
						})
					})
				})
			})
		}
		tt := compositionTester(t, view, 700, 600)
		for _, s := range []string{"Pair device", "Enter the code", "Step 2 of 3", "form body"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		_ = tt.Click("Back")
		_ = tt.Click("Next")
		if backs != 1 || nexts != 1 {
			t.Fatalf("backs=%d nexts=%d", backs, nexts)
		}
		disabled.Set(true)
		tt.Frame()
		_ = tt.Click("Back")
		if backs != 1 {
			t.Fatal("disabled Back fired")
		}
	})
}
