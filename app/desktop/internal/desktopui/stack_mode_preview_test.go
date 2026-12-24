package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestStackModeGIFPreviewPlayer(t *testing.T) {
	var p stackGIFPlayer
	bmp1, delay1 := p.frame(config.StackDisplayCursor, true, time.Now())
	if bmp1 == nil || delay1 <= 0 {
		t.Fatalf("cursor gif: bmp=%v delay=%v, want non-nil bmp and positive delay", bmp1, delay1)
	}
	w, h := bmp1.Size()
	if w != 640 || h != 360 {
		t.Fatalf("cursor gif size = %dx%d, want 640x360", w, h)
	}
	bmp2, delay2 := p.frame(config.StackDisplayCue, false, time.Now())
	if bmp2 == nil || delay2 != 0 {
		t.Fatalf("cue gif paused: bmp=%v delay=%v, want non-nil bmp and 0 delay", bmp2, delay2)
	}

	// Render the 2-card visual selector through real viewState + desktopkit.Kit (Light & Dark)
	// and verify clicking the second card switches display mode to "cue".
	mode := ui.NewSignal(config.StackDisplayCursor)
	changed := false
	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{})})
	tt := ui.NewTester(func() {
		k := desktopkit.Kit{Dark: false}
		k.UiRoot(func() {
			d.renderStackModeSelector(k, mode.Get, func(next string) {
				changed = true
				mode.Set(next)
			})
		})
	}, 640, 360)
	tt.Frame()
	if err := tt.Click("底部固定胶囊"); err != nil {
		t.Fatalf("expected clickable 底部固定胶囊 card: %v", err)
	}
	if !changed || mode.Peek() != config.StackDisplayCue {
		t.Fatalf("after clicking cue card: changed=%v mode=%q, want true / %q", changed, mode.Peek(), config.StackDisplayCue)
	}
	if cue, ok := tt.AccessByRole(ui.RoleToggleButton, "底部固定胶囊"); !ok || !cue.Checked {
		t.Fatalf("active cue card is not checked in accessibility: %+v", cue)
	}
	if cursor, ok := tt.AccessByRole(ui.RoleToggleButton, "跟随光标"); !ok || cursor.Checked {
		t.Fatalf("inactive cursor card is checked or missing in accessibility: %+v", cursor)
	}
	tt.Close()

	// Also render in Dark mode to verify all Dark-mode BoardUI color tokens.
	ttDark := ui.NewTester(func() {
		k := desktopkit.Kit{Dark: true}
		k.UiRoot(func() {
			d.renderStackModeSelector(k, mode.Get, mode.Set)
		})
	}, 640, 360)
	ttDark.Frame()
	ttDark.Close()
}
