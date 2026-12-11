package desktopkit

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionComboField(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		text, hi := ui.NewSignal("re"), ui.NewSignal(-1)
		color := ui.NewSignal(TagColor("orange"))
		sugg := []SearchSuggestion{
			{ID: "1", Label: "recipes", Swatch: "green", Detail: "3"},
			{ID: "2", Label: "Create #re", Create: true},
		}
		picked, dismissed := -1, 0
		var keys []ui.Key
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16), s.Gap(8)).Children(func() {
				k.ComboField(ComboFieldProps{
					Label: "Tag", Prefix: "#", Value: text, Suggestions: sugg, Highlighted: hi,
					Footer: "Return to add", MaxLength: 8,
					CreateColor: &ComboFieldCreateColor{Label: "Color", Colors: []TagColor{"orange", "blue", "#ff00aa"}, Value: color},
					OnKey:       func(key SearchFieldKey) bool { keys = append(keys, key.Key); return false },
					OnSelect:    func(index int) { picked = index },
					OnDismiss:   func() { dismissed++ },
				})
			})
		}
		tt := compositionTester(t, view, 600, 500)
		if err := tt.Click("Tag"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("recipes") || !tt.HasText("Return to add") {
			t.Fatalf("menu missing: %v", tt.Texts())
		}
		tt.Type("x")
		if text.Peek() != "rex" {
			t.Fatalf("text=%q", text.Peek())
		}
		tt.Key(0, ui.KeyDown)
		if len(keys) == 0 {
			t.Fatal("OnKey saw no key")
		}
		if err := tt.Click("blue"); err != nil {
			t.Fatal(err)
		}
		if color.Peek() != "blue" {
			t.Fatalf("color=%q", color.Peek())
		}
		if err := tt.Click("recipes"); err != nil {
			t.Fatal(err)
		}
		if picked != 0 {
			t.Fatalf("picked=%d", picked)
		}
		tt.ClickAt(ui.Point{X: 590, Y: 490}) // empty window area: focus leaves the field and its menu
		tt.Advance(time.Second)
		if dismissed != 1 {
			t.Fatalf("dismissed=%d", dismissed)
		}
	})
}
