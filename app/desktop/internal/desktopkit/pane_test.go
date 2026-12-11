package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionPane(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		view := func() {
			k.Apply()
			ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				for i, kind := range []PaneKind{PaneList, PaneDetail, PaneMain} {
					k.Pane(PaneProps{Kind: kind, Label: "pane"}, func() { k.Text([]string{"A", "B", "C"}[i], TextProps{}) })
				}
			})
		}
		tt := compositionTester(t, view, 1200, 500)
		for _, s := range []string{"A", "B", "C"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %s", s)
			}
		}
	})
}
