package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionTokenSearchField(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		q, hi := ui.NewSignal(""), ui.NewSignal(0)
		tokens := []SearchFieldToken{{ID: "t1", Field: "Tag", Value: "#deploy", Kind: SearchKindTag, RemoveLabel: "Remove Tag #deploy"}}
		sugg := []SearchSuggestion{
			{ID: "a", Label: "arch-desktop", Group: "Sources", Kind: SearchKindSource, Detail: "12 items"},
			{ID: "b", Label: "iPhone", Kind: SearchKindSource, Selected: true},
			{ID: "c", Label: "Create #re", Create: true, Muted: true},
		}
		var keys []ui.Key
		picked, removed, cleared := -1, "", 0
		open := ui.NewSignal(false)
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16), s.Gap(8)).Children(func() {
				k.TokenSearchField(TokenSearchFieldProps{
					Label: "Search clips", Placeholder: "Search", ShortcutHint: "Ctrl+F", Value: q,
					Tokens: tokens, Suggestions: sugg, Highlighted: hi, Open: open,
					ClearLabel: "Clear search", SuggestionsFooter: "Up/Down to move", Feedback: "Literal search",
					OnSelect:      func(index int) { picked = index },
					OnRemoveToken: func(id string) { removed = id },
					OnClear:       func() { cleared++ },
					OnKey: func(key SearchFieldKey) bool {
						keys = append(keys, key.Key)
						return key.Key == ui.KeyDown
					},
				})
			})
		}
		tt := compositionTester(t, view, 600, 500)
		if tt.HasText("arch-desktop") {
			t.Fatal("menu shown without focus")
		}
		if err := tt.Click("Search clips"); err != nil {
			t.Fatal(err)
		}
		tt.Type("ab")
		if q.Peek() != "ab" {
			t.Fatalf("q=%q", q.Peek())
		}
		for _, want := range []string{"arch-desktop", "Up/Down to move", "Literal search"} {
			if !tt.HasText(want) {
				t.Fatalf("menu lacks %q: %v", want, tt.Texts())
			}
		}
		if info, ok := tt.AccessByRole(ui.RoleComboBox, "Search clips"); !ok {
			t.Fatalf("combobox role missing: %+v", info)
		}
		tt.Key(0, ui.KeyDown)
		if len(keys) == 0 || keys[len(keys)-1] != ui.KeyDown {
			t.Fatalf("OnKey did not see Down: %v", keys)
		}
		if err := tt.Click("iPhone"); err != nil {
			t.Fatal(err)
		}
		if picked != 1 {
			t.Fatalf("picked=%d", picked)
		}
		if !tt.Focused("Search clips") {
			t.Fatal("clicking a suggestion must keep focus in the field")
		}
		if err := tt.Click("Remove Tag #deploy"); err != nil {
			t.Fatal(err)
		}
		if removed != "t1" {
			t.Fatalf("removed=%q", removed)
		}
		if err := tt.Click("Clear search"); err != nil {
			t.Fatal(err)
		}
		if cleared != 1 {
			t.Fatalf("cleared=%d", cleared)
		}
	})
}
