package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestPanelHeapRelease(t *testing.T) {
	for _, mode := range []string{"hot", "low"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := panelIdleLifetime{keepAlive: mode == "hot"}
				var calls int
				reclaim := func() { calls++ }
				p.touch() // Prewarm.
				time.Sleep(2 * time.Second)
				p.viewReleased(reclaim)
				time.Sleep(500 * time.Millisecond)
				p.cancelReclaim() // Rapid reopen.
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if calls != 0 {
					t.Fatal("reclaimed during prewarm or reopen")
				}
				p.viewReleased(reclaim)
				time.Sleep(3 * time.Second)
				synctest.Wait()
				if calls != 1 || p.deadline.IsZero() != p.keepAlive {
					t.Fatalf("releases = %d, deadline = %v", calls, p.deadline)
				}
				p.viewReleased(reclaim)
				p.stop()
				p.viewReleased(reclaim)
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if calls != 1 {
					t.Fatal("reclaimed after shutdown")
				}
			})
		})
	}
}

func TestPanelIdleLifetimeLowOccupancyRetires(t *testing.T) {
	var retired bool
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return true },
		retire:    func() { retired = true },
	}
	p.touch()
	p.timer.Stop()
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if !retired {
		t.Fatal("low-occupancy panel did not retire")
	}
}

func TestPanelIdleLifetimeHotCacheStaysResident(t *testing.T) {
	var retired bool
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return true },
		retire:    func() { retired = true },
		keepAlive: true,
	}
	p.touch()
	if !p.deadline.IsZero() {
		t.Fatal("hot-cache panel scheduled an idle deadline")
	}
	p.expire()
	if retired {
		t.Fatal("hot-cache panel retired")
	}
}

func TestPanelIdleLifetimeSwitchingToLowStartsIdleWindow(t *testing.T) {
	var retired bool
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return true },
		retire:    func() { retired = true },
		keepAlive: true,
	}
	p.setKeepAlive(false)
	if p.deadline.IsZero() {
		t.Fatal("switching to low occupancy did not set an idle deadline")
	}
	p.timer.Stop()
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if !retired {
		t.Fatal("switching to low occupancy did not start retirement")
	}
}

func TestPanelIdleLifetimeCannotRetireWhileClipboardIsHeld(t *testing.T) {
	var retired bool
	canRetire := false
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return canRetire },
		retire:    func() { retired = true },
	}
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if retired {
		t.Fatal("panel retired while resources were held")
	}
	canRetire = true
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if !retired {
		t.Fatal("panel did not retire after resources were released")
	}
}
