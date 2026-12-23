package cue

import (
	"testing"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
)

func TestCoordinatorSuppressionMultiReason(t *testing.T) {
	c := New(Options{RunOnMain: func(func()) {}})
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
	c := New(Options{RunOnMain: func(func()) {}})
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

func TestCoordinatorPendingSendPreservedAcrossQuickPanelSuppression(t *testing.T) {
	c := New(Options{RunOnMain: func(func()) {}})
	c.SetSuppressed("quick_panel", true)

	// Drain wake from SetSuppressed.
	select {
	case <-c.wake:
	default:
	}

	c.NotifySend(model.SendNotice{
		OperationID: "op-qp-1",
		RequestID:   "req-qp-1",
		TargetName:  "工作电脑",
		TargetCount: 1,
	})
	select {
	case <-c.wake:
	default:
		t.Fatal("expected Wake() on NotifySend")
	}

	// Pending send stays available while Quick Panel is still dismissing.
	got := c.PendingSend()
	if got == nil || got.OperationID != "op-qp-1" || got.TargetName != "工作电脑" {
		t.Fatalf("expected pending send notice while suppressed, got %+v", got)
	}

	// Clearing Quick Panel suppression wakes reconciliation with notice intact.
	c.SetSuppressed("quick_panel", false)
	select {
	case <-c.wake:
	default:
		t.Fatal("expected Wake() when quick_panel suppression clears")
	}
	if got = c.PendingSend(); got == nil || got.OperationID != "op-qp-1" {
		t.Fatalf("expected pending send notice after unsuppress, got %+v", got)
	}

	// Clearing a different operation ID keeps the newer send notice.
	c.clearPendingSend("op-other")
	if got = c.PendingSend(); got == nil || got.OperationID != "op-qp-1" {
		t.Fatalf("clearPendingSend with mismatched opID dropped active notice: %+v", got)
	}
	c.clearPendingSend("op-qp-1")
	if got = c.PendingSend(); got != nil {
		t.Fatalf("expected nil pending send after clear, got %+v", got)
	}
}
