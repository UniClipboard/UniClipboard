package desktopkit

import (
	"runtime"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// fieldEachKit retains the existing complete editor interaction scenarios.
func fieldEachKit(t *testing.T, fn func(t *testing.T, k Kit)) {
	t.Helper()
	eachKit(t, fn)
}

func scenarioCompositionTextField(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		text, submits, escapes := ui.NewSignal(""), 0, 0
		off := ui.NewSignal("locked")
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16), s.Gap(10)).Children(func() {
				k.TextField(TextFieldProps{
					Label: "Name", Value: text, Placeholder: "Tag name", Error: "exists",
					OnSubmit: func() { submits++ }, OnEscape: func() { escapes++ },
				})
				k.TextField(TextFieldProps{Label: "Off", Value: off, Disabled: true})
			})
		}
		tt := compositionTester(t, view, 400, 300)
		if err := tt.Click("Name"); err != nil {
			t.Fatal(err)
		}
		tt.Type("你好 abc")
		if text.Peek() != "你好 abc" {
			t.Fatalf("text=%q", text.Peek())
		}
		tt.Key(0, ui.KeyEnter)
		if submits != 1 {
			t.Fatalf("submits=%d", submits)
		}
		tt.Key(0, ui.KeyEscape)
		if escapes != 1 {
			t.Fatalf("escapes=%d", escapes)
		}
		if !tt.HasText("exists") {
			t.Fatal("error text missing")
		}
		_ = tt.Click("Off")
		tt.Type("x")
		if off.Peek() != "locked" {
			t.Fatalf("disabled field edited: %q", off.Peek())
		}
	})
}

func scenarioCompositionSearchField(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		q, submits := ui.NewSignal(""), 0
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16)).Children(func() {
				k.SearchField(SearchFieldProps{Label: "Search", Value: q, Placeholder: "Search", ShortcutHint: "Ctrl+F", OnSubmit: func() { submits++ }})
			})
		}
		tt := compositionTester(t, view, 400, 200)
		hint := "Ctrl+F"
		if runtime.GOOS == "darwin" {
			hint = "⌃F"
		}
		if !tt.HasExactText(hint) {
			t.Fatalf("missing search shortcut %q in %q", hint, tt.Texts())
		}
		if err := tt.Click("Search"); err != nil {
			t.Fatal(err)
		}
		tt.Type("abc")
		tt.Key(0, ui.KeyEnter)
		if q.Peek() != "abc" || submits != 1 {
			t.Fatalf("q=%q submits=%d", q.Peek(), submits)
		}
		if tt.HasText("Ctrl+F") || tt.HasText("⌃F") {
			t.Fatal("hint should hide while there is text")
		}
		if _, ok := tt.AccessByRole(ui.RoleSearch, ""); !ok {
			t.Log("search landmark not found by empty name")
		}
	})
}

func scenarioCompositionSearchToken(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		removed := 0
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16), s.Gap(6)).Children(func() {
				for i, kind := range []SearchTokenKind{SearchKindDefault, SearchKindTag, SearchKindSource, SearchKindTime, SearchKindType, SearchKindOther} {
					k.SearchToken(SearchTokenProps{Field: "from:", Value: "iPhone", Kind: kind, RemoveLabel: "Remove token", OnRemove: func() { removed++ }}).Key(i)
				}
			})
		}
		tt := compositionTester(t, view, 400, 300)
		if err := tt.Click("Remove token"); err != nil {
			t.Fatal(err)
		}
		if removed != 1 {
			t.Fatalf("removed=%d", removed)
		}
	})
}
