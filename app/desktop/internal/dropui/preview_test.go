package dropui

import (
	"bytes"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func TestPreviewLoop(t *testing.T) {
	for _, strength := range []string{"", "light", "medium", "strong"} {
		t.Run("shake="+strength, func(t *testing.T) {
			phase := ui.NewSignal(0.0)
			k := desktopkit.Kit{}
			tt := ui.NewTester(func() { k.UiRoot(func() { Preview(k, strength, phase.Get) }) }, 252, 108)
			defer tt.Close()
			frame := func(seconds float64) []byte {
				phase.Set(seconds)
				tt.Frame()
				return tt.Image().Pix
			}
			start := bytes.Clone(frame(0))
			x := 126
			if strength != "" {
				x -= 78
			}
			// Sample inside the dark pointer, offset from the file center.
			checkPointer := func(cx, cy int) {
				t.Helper()
				if pixel := tt.Image().RGBAAt(cx+11, cy+14); pixel.R > 90 || pixel.A < 200 {
					t.Errorf("missing pointer at %d,%d", cx, cy)
				}
			}
			checkPointer(x, 54)
			frame(2.6)
			checkPointer(214, 54)
			frame(3.53)
			checkPointer((214+x)/2, 66)
			if !bytes.Equal(start, frame(PreviewSeconds-1.0/30)) {
				t.Error("last frame does not match pickup")
			}
		})
	}
}
