package cuehelper

import (
	"testing"
	"time"
)

func TestCoordinatorSuppressionMultiReason(t *testing.T) {
	c := New("", "", nil, nil)
	c.mu.Lock()
	c.desired = binding{
		cueID:   "cue-1",
		key:     "space",
		expires: time.Now().Add(time.Minute),
	}
	c.mu.Unlock()

	if b := c.currentBinding(); b.cueID != "cue-1" || b.key != "space" {
		t.Fatalf("expected active binding before suppression, got %+v", b)
	}

	// Suppress by quick_panel: binding must clear immediately.
	c.SetSuppressed("quick_panel", true)
	if !c.IsSuppressed() {
		t.Fatal("expected IsSuppressed=true after quick_panel suppression")
	}
	if b := c.currentBinding(); b.key != "" {
		t.Fatalf("expected binding suppressed, got %+v", b)
	}

	// Also suppress by floating_stack, then clear quick_panel: must stay suppressed.
	c.SetSuppressed("floating_stack", true)
	c.SetSuppressed("quick_panel", false)
	if !c.IsSuppressed() {
		t.Fatal("expected IsSuppressed=true while floating_stack remains active")
	}

	// Clear floating_stack: now unsuppressed and wake channel signaled.
	c.SetSuppressed("floating_stack", false)
	if c.IsSuppressed() {
		t.Fatal("expected IsSuppressed=false after all reasons cleared")
	}
	select {
	case <-c.wake:
	default:
		t.Fatal("expected Wake() signal when suppression clears")
	}
}

func TestCoordinatorGlobalShortcutsDisabled(t *testing.T) {
	c := New("", "", nil, nil)
	c.mu.Lock()
	c.desired = binding{
		cueID:   "cue-1",
		key:     "space",
		expires: time.Now().Add(time.Minute),
	}
	c.mu.Unlock()

	c.SetGlobalShortcutsDisabled(true)
	if b := c.currentBinding(); b.key != "" {
		t.Fatalf("expected empty binding when global shortcuts disabled, got %+v", b)
	}

	c.SetGlobalShortcutsDisabled(false)
	if b := c.currentBinding(); b.cueID != "cue-1" || b.key != "space" {
		t.Fatalf("expected binding restored after re-enabling, got %+v", b)
	}
}
