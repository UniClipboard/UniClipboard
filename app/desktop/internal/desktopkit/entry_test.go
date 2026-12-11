package desktopkit

import (
	"testing"
)

func scenarioCompositionEntryPage(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		back, next := 0, 0
		view := func() {
			k.Apply()
			k.EntryPage(EntryPageProps{
				Status: EntryPageStatus{Text: "Setting up", Tone: EntryPositive, Busy: true},
				Title:  "Welcome", Description: "Pair your first device", BackLabel: "Go back", OnBack: func() { back++ },
			}, func() { k.Text("StepBody", TextProps{}) }, func() {
				k.Button("Continue", ButtonProps{Variant: Primary, Size: SizeLarge}).OnClick(func() {
					next++
				})
			})
		}
		tt := compositionTester(t, view, 800, 600)
		for _, s := range []string{"Setting up", "Welcome", "Pair your first device", "StepBody"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		if err := tt.Click("Go back"); err != nil || back != 1 {
			t.Fatalf("back: %v %d", err, back)
		}
		if err := tt.Click("Continue"); err != nil || next != 1 {
			t.Fatalf("next: %v %d", err, next)
		}
	})
}
