//go:build darwin

package setuphost

import (
	"context"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/setupui"
)

func TestAccessibilityGuideCloseIsReentrantSafe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	g := &AccessibilityGuide{
		ctx:    ctx,
		cancel: cancel,
	}
	// Simulate re-entrant Close() calls (e.g. win.Close() firing win.OnClosed
	// synchronously on the same goroutine while Close is already in flight).
	done := make(chan struct{})
	go func() {
		g.Close()
		g.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("re-entrant Close() deadlocked")
	}
	if ctx.Err() == nil {
		t.Fatal("expected guide context to be canceled by Close()")
	}
}

func TestGuideTrackStateClosesWhenSettingsWindowDismissed(t *testing.T) {
	t0 := time.Unix(1000, 0)
	state := guideTrackState{started: t0}
	frame := setupui.GuideRect{X: 200, Y: 140, W: 640, H: 480}

	// System Settings becomes visible and frontmost → dock and show.
	act := state.step(t0, 42, true, false, frame, true)
	if !act.sync || !act.show || act.stop || act.frame != frame {
		t.Fatalf("initial show act = %+v, want sync=true show=true stop=false", act)
	}

	// Switching away to another app/Space hides the floating guide without stopping.
	act = state.step(t0.Add(time.Second), 42, false, false, setupui.GuideRect{}, false)
	if !act.sync || act.show || act.stop {
		t.Fatalf("background hide act = %+v, want sync=true show=false stop=false", act)
	}
	for range guideSettingsMisses + 2 {
		act = state.step(t0.Add(2*time.Second), 42, false, false, setupui.GuideRect{}, false)
		if act.stop {
			t.Fatal("expected guide not to stop while System Settings is merely backgrounded")
		}
	}

	// System Settings returns, then user closes its window while process remains alive.
	act = state.step(t0.Add(3*time.Second), 42, true, false, frame, true)
	if !act.sync || !act.show {
		t.Fatalf("reshow act = %+v, want sync=true show=true", act)
	}
	act = state.step(t0.Add(4*time.Second), 42, true, false, setupui.GuideRect{}, false)
	if !act.sync || act.show || act.stop {
		t.Fatalf("first missing window tick act = %+v, want immediate hide without stop", act)
	}
	stopped := false
	for range guideSettingsMisses {
		act = state.step(t0.Add(5*time.Second), 42, true, false, setupui.GuideRect{}, false)
		if act.stop {
			stopped = true
			break
		}
	}
	if !stopped {
		t.Fatal("expected guide tracker to stop once frontmost System Settings has no window")
	}
}
