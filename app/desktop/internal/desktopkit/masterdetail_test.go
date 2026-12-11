package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func scenarioCompositionMasterDetail(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		key, clicks := ui.NewSignal("a"), 0
		view := func() {
			k.Apply()
			k.MasterDetail(MasterDetailProps{DetailKey: key.Get, DetailLabel: "Device detail"},
				func() {
					k.Button("Pick", ButtonProps{}).OnClick(func() {
						clicks++
					})
				},
				func() { k.Text("Detail "+key.Peek(), TextProps{}) })
		}
		tt := compositionTester(t, view, 800, 600)
		if !tt.HasText("Detail a") {
			t.Fatal("detail missing")
		}
		if err := tt.Click("Pick"); err != nil || clicks != 1 {
			t.Fatalf("click: %v %d", err, clicks)
		}
		key.Set("b")
		tt.Frame()
		if !tt.HasText("Detail b") || tt.HasText("Detail a") {
			t.Fatalf("detail not replaced: %v", tt.Texts())
		}
	})
}
