package desktopkit

import (
	"testing"
)

func scenarioCompositionSettings(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		clicks := 0
		tt := compositionTester(t, func() {
			k.Apply()
			k.SettingsContent(SettingsContentProps{Label: "General"}, func() {
				k.SettingsGroup(SettingsGroupProps{Title: "Sync"}, func() {
					k.SettingsRow(SettingsRowProps{Label: "Auto sync", Description: "Send copies automatically"},
						func() { k.Text("Beta", TextProps{}) },
						func() {
							k.Button("Configure", ButtonProps{}).OnClick(func() {
								clicks++
							})
						})
					k.SettingsRow(SettingsRowProps{}, nil, func() { k.Text("Bare control", TextProps{}) })
				})
			})
		}, 800, 500)
		for _, s := range []string{"Sync", "Auto sync", "Send copies automatically", "Beta", "Bare control"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		if _, ok := tt.AccessNamed("General"); !ok {
			t.Fatal("settings region not named")
		}
		if err := tt.Click("Configure"); err != nil || clicks != 1 {
			t.Fatalf("control: %v %d", err, clicks)
		}
	})
}
