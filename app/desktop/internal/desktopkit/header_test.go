package desktopkit

import (
	"testing"
)

func scenarioCompositionDetailHeader(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var pin, del int
		view := func() {
			k.Apply()
			k.DetailHeader(DetailHeaderProps{
				PinLabel: "Pin", DeleteLabel: "Delete",
				OnPin: func() { pin++ }, OnDelete: func() { del++ },
			}, func() { k.Text("Meta", TextProps{}) })
		}
		tt := compositionTester(t, view, 600, 200)
		if !tt.HasText("Meta") {
			t.Fatal("body missing")
		}
		if err := tt.Click("Pin"); err != nil || pin != 1 {
			t.Fatalf("pin: %v %d", err, pin)
		}
		if err := tt.Click("Delete"); err != nil || del != 1 {
			t.Fatalf("delete: %v %d", err, del)
		}
	})
}

func scenarioCompositionEntityHeader(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		clicks := 0
		view := func() {
			k.Apply()
			k.EntityHeader(EntityHeaderProps{
				Icon: IconDesktop, Title: "Office PC", Badge: "This device",
				Status:      EntityStatus{Text: "Online", Tone: StatusPositive, Detail: "LAN"},
				Description: "Paired yesterday",
			}, func() {
				k.Button("Unpair", ButtonProps{Variant: Destructive}).OnClick(func() {
					clicks++
				})
			})
		}
		tt := compositionTester(t, view, 700, 200)
		for _, s := range []string{"Office PC", "This device", "Online", "LAN", "Paired yesterday"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		if err := tt.Click("Unpair"); err != nil || clicks != 1 {
			t.Fatalf("unpair: %v %d", err, clicks)
		}
	})
}
