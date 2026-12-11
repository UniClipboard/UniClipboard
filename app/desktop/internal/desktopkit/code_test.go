package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionCodeField(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		code := ui.NewSignal("")
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(16)).Children(func() {
				k.CodeField(CodeFieldProps{Label: "Pairing code", Length: 6, Value: code})
			})
		}
		tt := compositionTester(t, view, 500, 300)
		tt.Key(0, ui.KeyTab)
		tt.Type("4a8-2")
		if code.Peek() != "482" {
			t.Fatalf("only digits are kept: %q", code.Peek())
		}
		tt.Type("1399999")
		if code.Peek() != "482139" {
			t.Fatalf("length is capped: %q", code.Peek())
		}
		if !tt.HasText("4") || !tt.HasText("9") {
			t.Fatalf("digits not drawn in boxes: %v", tt.Texts())
		}
		code.Set("１２３ ４５６")
		tt.Frame()
		if code.Peek() != "123456" || !tt.HasText("6") {
			t.Fatalf("full-width input not normalized before rendering: %q", code.Peek())
		}
	})
}
