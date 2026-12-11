package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionFormField(t *testing.T) {
	fieldEachKit(t, func(t *testing.T, k Kit) {
		user, pass, submits := ui.NewSignal(""), ui.NewSignal(""), 0

		view := func() {
			k.Apply()
			ui.Column().Style(style.Padding(16), style.Gap(10)).Children(func() {
				k.FormField(FormFieldProps{Label: "Device name", Value: user, Hint: "Shown to peers"})
				k.FormField(FormFieldProps{Label: "Passphrase", Value: pass, Password: true,
					RevealShow: "Show passphrase", RevealHide: "Hide passphrase", Error: "Too short", OnSubmit: func() { submits++ }})
			})
		}
		tt := compositionTester(t, view, 400, 400)
		for _, s := range []string{"Device name", "Shown to peers", "Too short"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		tt.Key(0, ui.KeyTab)
		tt.Type("Mac")
		if user.Peek() != "Mac" {
			t.Fatalf("user=%q", user.Peek())
		}
		tt.Key(0, ui.KeyTab)
		tt.Type("secret")
		tt.Key(0, ui.KeyEnter)
		if pass.Peek() != "secret" || submits != 1 {
			t.Fatalf("pass=%q submits=%d", pass.Peek(), submits)
		}
		if tt.HasText("secret") {
			t.Fatal("password must be masked")
		}
		if err := tt.Click("Show passphrase"); err != nil {
			t.Fatal(err)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, "Hide passphrase"); !ok {
			t.Fatal("reveal button did not flip its name")
		}
	})
}
