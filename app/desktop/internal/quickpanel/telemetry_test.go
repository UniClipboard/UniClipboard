package quickpanel

import (
	"context"
	"sync"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

type stubPlatform struct {
	target     Target
	captureErr error
	checkErr   error
	pasteErr   error
	prepErr    error
	ownsFG     bool
	ready      bool
}

func (s *stubPlatform) Capture() (Target, error)           { return s.target, s.captureErr }
func (s *stubPlatform) Check(Target) error                 { return s.checkErr }
func (s *stubPlatform) Activate(Target) error              { return nil }
func (s *stubPlatform) Ready(Target) (bool, error)         { return s.ready, nil }
func (s *stubPlatform) Paste(Target) error                 { return s.pasteErr }
func (s *stubPlatform) OwnsForeground() bool               { return s.ownsFG }
func (s *stubPlatform) PreparePaste(context.Context) error { return s.prepErr }

type stubClipboard struct {
	applyErr error
	matches  bool
}

func (s *stubClipboard) Apply(context.Context, *api.Client, string, bool) (string, error) {
	if s.applyErr != nil {
		return "", s.applyErr
	}
	return "mark-1", nil
}
func (s *stubClipboard) Matches(string) bool { return s.matches }

func TestControllerTelemetryPasteCopyAndFailure(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var samples []observability.QuickPanelSample
	dispatched := make(chan func(), 16)
	drainDispatch := func() {
		select {
		case fn := <-dispatched:
			fn()
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for dispatched callback")
		}
	}
	record := func(s observability.QuickPanelSample) {
		mu.Lock()
		samples = append(samples, s)
		mu.Unlock()
	}

	plat := &stubPlatform{target: Target{ID: 42, PID: 100}, ownsFG: true, ready: true}
	clip := &stubClipboard{matches: true}
	c := New(Options{
		Context:   context.Background(),
		Clipboard: clip,
		Platform:  plat,
		Dispatch:  func(fn func()) { dispatched <- fn },
		Visible:   func(bool) {},
		Changed:   func() {},
		Telemetry: record,
	})
	c.Open()

	// 1. Successful paste -> prepare, apply, focus_return, total, action_result(dispatched).
	if err := c.Start("item-1", false, true, false); err != nil {
		t.Fatalf("paste Start failed: %v", err)
	}
	drainDispatch()

	// 2. Successful copy -> apply, total, action_result(succeeded).
	if err := c.Start("item-2", false, false, false); err != nil {
		t.Fatalf("copy Start failed: %v", err)
	}
	drainDispatch()

	// 3. Permission failure -> action_result(failed, permission).
	plat.checkErr = ErrPermission
	if err := c.Start("item-3", false, true, false); err == nil {
		t.Fatal("expected permission error")
	}

	mu.Lock()
	defer mu.Unlock()
	var sawPrepare, sawApply, sawFocusReturn, sawPasteDispatched, sawCopySucceeded, sawPermFail bool
	for _, s := range samples {
		if !observability.ValidateQuickPanelSample(&s) {
			t.Fatalf("controller emitted invalid sample: %+v", s)
		}
		if s.Event == "action_duration" && s.Kind == "paste" && s.Stage == "prepare" {
			sawPrepare = true
		}
		if s.Event == "action_duration" && s.Kind == "paste" && s.Stage == "apply" {
			sawApply = true
		}
		if s.Event == "action_duration" && s.Kind == "paste" && s.Stage == "focus_return" {
			sawFocusReturn = true
		}
		if s.Event == "action_result" && s.Kind == "paste" && s.Result == "dispatched" && s.Reason == "none" {
			sawPasteDispatched = true
		}
		if s.Event == "action_result" && s.Kind == "copy" && s.Result == "succeeded" && s.Reason == "none" {
			sawCopySucceeded = true
		}
		if s.Event == "action_result" && s.Kind == "paste" && s.Result == "failed" && s.Reason == "permission" {
			sawPermFail = true
		}
	}
	if !sawPrepare || !sawApply || !sawFocusReturn || !sawPasteDispatched || !sawCopySucceeded || !sawPermFail {
		t.Fatalf("missing expected controller telemetry: prepare=%v apply=%v focus_return=%v paste=%v copy=%v perm=%v samples=%+v",
			sawPrepare, sawApply, sawFocusReturn, sawPasteDispatched, sawCopySucceeded, sawPermFail, samples)
	}
}
