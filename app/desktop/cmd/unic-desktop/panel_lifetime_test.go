package main

import (
	"testing"
	"time"
)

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
