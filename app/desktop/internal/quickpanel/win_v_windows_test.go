package quickpanel

import (
	"os"
	"testing"
	"time"
)

// Run in a reserved Windows session with no other Win+V owner. This uses
// actual Win32 queues and hooks, without generating input or opening a panel.
func TestWinVNativePumpRestart(t *testing.T) {
	if os.Getenv("UNIC_WINDOWS_WINV_E2E") != "1" {
		t.Skip("requires a reserved Windows session")
	}
	stop, err := RegisterWinV(func() {}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	old := activeWinV.hook
	if old.watch.window == 0 {
		t.Fatal("keyboard activity observer was not created")
	}
	if posted, _, err := postHookMessage.Call(uintptr(old.threadID), quitMessage, 0, 0); posted == 0 {
		t.Fatal(err)
	}
	select {
	case <-old.done:
	case <-time.After(3 * time.Second):
		t.Fatal("message loop did not exit")
	}
	if err := RefreshWinV(); err != nil {
		t.Fatal(err)
	}
	fresh := currentWinVHook.Load()
	if fresh == nil || fresh == old || fresh != activeWinV.hook || fresh.watch.window == 0 {
		t.Fatal("refresh kept an exited message loop")
	}
	activeWinV.resume()
	if err := RefreshWinV(); err != nil {
		t.Fatal(err)
	}
	stop()
	if currentWinVHook.Load() != nil || activeWinV != nil || RefreshWinV() == nil {
		t.Fatal("stopping did not release the binding")
	}
}

func TestWinVWatchNeedsIndependentInput(t *testing.T) {
	now := time.Unix(100, 0)
	var w winVWatch
	for range 100 {
		w.sawCallback = true
		now = now.Add(time.Hour)
		if w.missing(now) || w.missing(now.Add(time.Millisecond)) {
			t.Fatal("idle or batched input caused recovery despite a live hook")
		}
	}
	if !w.missing(now.Add(time.Second)) {
		t.Fatal("continued input without a hook callback did not trigger recovery")
	}
	w.lastRecovery = now.Add(time.Second)
	if w.missing(now.Add(10 * time.Second)) {
		t.Fatal("retried inside the cooldown")
	}
	if !w.missing(now.Add(11 * time.Second)) {
		t.Fatal("did not retry after cooldown")
	}
	w.sawCallback = true
	if w.missing(now.Add(time.Minute)) || !w.missingSince.IsZero() {
		t.Fatal("live callback did not clear suspicion")
	}
}

func TestWinVRepeatAndRelease(t *testing.T) {
	for _, consumed := range []bool{false, true} {
		h := &winVHook{vDown: true, consumed: consumed}
		for _, msg := range []uintptr{keyDownMessage, sysKeyDownMessage, keyUpMessage} {
			if h.handleV(msg) != consumed {
				t.Fatalf("message %d changed suppression while held", msg)
			}
		}
		if h.vDown || h.consumed || h.handleV(sysKeyUpMessage) {
			t.Fatal("release left a stale press")
		}
	}
}

func BenchmarkWinVWatch(b *testing.B) {
	var w winVWatch
	for b.Loop() {
		w.sawCallback = true
		if w.missing(time.Now()) {
			b.Fatal("healthy hook marked missing")
		}
	}
}
