package desktopkit

import (
	"testing"
)

func scenarioCompositionContentUnavailable(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		clicks := 0
		tt := compositionTester(t, func() {
			k.Apply()
			k.ContentUnavailable(ContentUnavailableProps{Icon: IconSearch, Title: "No results", Description: "Try another word"}, func() {
				k.Button("Clear search", ButtonProps{}).OnClick(func() {
					clicks++
				})
			})
		}, 600, 400)
		if !tt.HasText("No results") || !tt.HasText("Try another word") {
			t.Fatalf("texts: %v", tt.Texts())
		}
		if err := tt.Click("Clear search"); err != nil || clicks != 1 {
			t.Fatalf("action: %v %d", err, clicks)
		}
	})
}
