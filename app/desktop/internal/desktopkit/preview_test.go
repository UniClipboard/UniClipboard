package desktopkit

import (
	"testing"
)

func scenarioCompositionPreviewFrame(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		for _, kind := range []PreviewKind{PreviewPlain, PreviewCode, PreviewImage, PreviewFile} {
			fit := 0
			tt := compositionTester(t, func() {
				k.Apply()
				k.PreviewFrame(PreviewFrameProps{
					Kind: kind, Caption: "3 lines", CaptionTrailing: "Space",
					TopEnd: func() {
						k.Button("Fit", ButtonProps{}).OnClick(func() {
							fit++
						})
					},
					BottomStart: func() { k.Text("QL", TextProps{}) },
				}, func() { k.Text("Content", TextProps{}) })
			}, 600, 500)
			for _, s := range []string{"3 lines", "Space", "Content", "QL"} {
				if !tt.HasText(s) {
					t.Fatalf("kind %d missing %q", kind, s)
				}
			}
			if err := tt.Click("Fit"); err != nil || fit != 1 {
				t.Fatalf("kind %d corner control: %v %d", kind, err, fit)
			}
			_ = tt.Image()
		}
	})
}
