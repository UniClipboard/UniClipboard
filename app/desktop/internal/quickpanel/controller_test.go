package quickpanel

import (
	"context"
	"errors"
	"testing"

	api "github.com/uniclipboard/unic/internal/localapi"
)

type stubControllerPlatform struct {
	target         Target
	captureErr     error
	pasteErr       error
	ownsForeground bool
	ready          bool
}

func (s *stubControllerPlatform) Capture() (Target, error)   { return s.target, s.captureErr }
func (s *stubControllerPlatform) Check(Target) error         { return nil }
func (s *stubControllerPlatform) Activate(Target) error      { return nil }
func (s *stubControllerPlatform) Ready(Target) (bool, error) { return s.ready, nil }
func (s *stubControllerPlatform) Paste(Target) error         { return s.pasteErr }
func (s *stubControllerPlatform) OwnsForeground() bool       { return s.ownsForeground }

type stubControllerClipboard struct {
	applyErr error
}

func (s *stubControllerClipboard) Apply(context.Context, *api.Client, string, bool) (string, error) {
	if s.applyErr != nil {
		return "", s.applyErr
	}
	return "mark-1", nil
}
func (s *stubControllerClipboard) Matches(mark string) bool { return mark == "mark-1" }

func TestControllerMissingTargetDoesNotLeakFailureAcrossReopen(t *testing.T) {
	plat := &stubControllerPlatform{captureErr: ErrTarget}
	ctrl := New(Options{
		Context:   context.Background(),
		Clipboard: &stubControllerClipboard{},
		Platform:  plat,
		Dispatch:  func(fn func()) { fn() },
	})

	ctrl.Open()
	if ctrl.CanPaste {
		t.Fatal("expected CanPaste=false when Capture returns ErrTarget")
	}
	if got := ctrl.FailureMessage(); got != "" {
		t.Fatalf("FailureMessage() after missing-target Open = %q, want empty", got)
	}
	if got := ctrl.HiddenFailureMessage(); got != "" {
		t.Fatalf("HiddenFailureMessage() after missing-target Open = %q, want empty", got)
	}

	if err := ctrl.Start("h1", false, true, false); !errors.Is(err, ErrTarget) {
		t.Fatalf("Start(paste=true) without target = %v, want ErrTarget", err)
	}
	if got := ctrl.FailureMessage(); got != "" {
		t.Fatalf("FailureMessage() after missing-target Start = %q, want empty", got)
	}
	if got := ctrl.HiddenFailureMessage(); got != "" {
		t.Fatalf("HiddenFailureMessage() after missing-target Start = %q, want empty", got)
	}

	// Reopening with a valid target must not inherit any prior missing-target message.
	plat.captureErr = nil
	plat.target = Target{ID: 42, PID: 42, Name: "Notes"}
	ctrl.Open()
	if !ctrl.CanPaste {
		t.Fatal("expected CanPaste=true after capturing valid target")
	}
	if got := ctrl.FailureMessage(); got != "" {
		t.Fatalf("FailureMessage() after reopening with valid target = %q, want empty", got)
	}
	if got := ctrl.HiddenFailureMessage(); got != "" {
		t.Fatalf("HiddenFailureMessage() after reopening with valid target = %q, want empty", got)
	}
}

func TestControllerHiddenFailureRetainedOnlyUntilNextOpen(t *testing.T) {
	done := make(chan struct{}, 1)
	plat := &stubControllerPlatform{
		target:         Target{ID: 42, PID: 42, Name: "Notes"},
		ownsForeground: true,
		ready:          true,
		pasteErr:       ErrInput,
	}
	var ctrl *Controller
	ctrl = New(Options{
		Context:   context.Background(),
		Clipboard: &stubControllerClipboard{},
		Platform:  plat,
		Dispatch:  func(fn func()) { fn() },
		Changed: func() {
			if ctrl != nil && !ctrl.Busy && ctrl.HiddenFailureMessage() != "" {
				select {
				case done <- struct{}{}:
				default:
				}
			}
		},
	})

	ctrl.Open()
	if err := ctrl.Start("h1", false, true, false); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	<-done

	if got := ctrl.HiddenFailureMessage(); got == "" {
		t.Fatal("expected non-empty HiddenFailureMessage after post-hide paste failure")
	}
	if got := ctrl.FailureMessage(); got == "" {
		t.Fatal("expected non-empty FailureMessage after post-hide paste failure")
	}

	// Next Open surfaces the hidden failure once and clears hiddenFailure.
	ctrl.Open()
	if got := ctrl.FailureMessage(); got == "" {
		t.Fatal("expected next Open to retain hidden failure in FailureMessage")
	}
	if got := ctrl.HiddenFailureMessage(); got != "" {
		t.Fatalf("expected next Open to clear HiddenFailureMessage, got %q", got)
	}

	// A subsequent Open without a new failure clears FailureMessage.
	ctrl.Open()
	if got := ctrl.FailureMessage(); got != "" {
		t.Fatalf("expected subsequent Open to clear FailureMessage, got %q", got)
	}
}
