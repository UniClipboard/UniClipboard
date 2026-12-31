package quickpanel

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

type preparerPlatform struct {
	mu          sync.Mutex
	prepareErr  error
	prepareFn   func(context.Context) error
	mayPrompt   bool
	prepares    int
	pastes      int
	activations int
	focused     bool
}

func (p *preparerPlatform) Capture() (Target, error) {
	return Target{ID: 0x5741594c}, nil
}
func (p *preparerPlatform) Check(t Target) error {
	if t.ID != 0x5741594c {
		return ErrTarget
	}
	return nil
}
func (p *preparerPlatform) OwnsForeground() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.focused
}
func (p *preparerPlatform) Activate(Target) error {
	p.mu.Lock()
	p.activations++
	p.focused = false
	p.mu.Unlock()
	return nil
}
func (p *preparerPlatform) Ready(Target) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.focused, nil
}
func (p *preparerPlatform) PreparePaste(ctx context.Context) error {
	p.mu.Lock()
	p.prepares++
	err, fn := p.prepareErr, p.prepareFn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return err
}
func (p *preparerPlatform) MayPromptPortalConsent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mayPrompt
}
func (p *preparerPlatform) Paste(Target) error {
	p.mu.Lock()
	p.pastes++
	p.mu.Unlock()
	return nil
}

type spyClipboard struct {
	mu       sync.Mutex
	applies  int
	applyErr error
	mark     string
	mismatch bool
}

func (s *spyClipboard) Apply(context.Context, *api.Client, string, bool) (string, error) {
	s.mu.Lock()
	s.applies++
	err, m := s.applyErr, s.mark
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	return m, nil
}
func (s *spyClipboard) Matches(mark string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.mismatch && s.mark == mark
}

type preparerHarness struct {
	mu          sync.Mutex
	telemetryMu sync.Mutex
	ctrl        *Controller
	plat        *preparerPlatform
	cb          *spyClipboard
	visible     bool
	samples     []observability.QuickPanelSample
}

func newPreparerHarness(ctx context.Context, t *testing.T, plat *preparerPlatform, cb *spyClipboard) *preparerHarness {
	t.Helper()
	if cb == nil {
		cb = &spyClipboard{mark: "m1"}
	}
	h := &preparerHarness{plat: plat, cb: cb, visible: true}
	h.ctrl = New(Options{
		Context:   ctx,
		Clipboard: cb,
		Platform:  plat,
		Dispatch: func(fn func()) {
			h.mu.Lock()
			defer h.mu.Unlock()
			fn()
		},
		Visible: func(v bool) { h.visible = v },
		Telemetry: func(s observability.QuickPanelSample) {
			h.telemetryMu.Lock()
			h.samples = append(h.samples, s)
			h.telemetryMu.Unlock()
		},
	})
	h.mu.Lock()
	h.ctrl.Open()
	h.mu.Unlock()
	return h
}

func (h *preparerHarness) start(t *testing.T, id string, plain, paste, keep bool) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.ctrl.Start(id, plain, paste, keep); err != nil {
		t.Fatalf("Start: %v", err)
	}
}

func (h *preparerHarness) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		busy := h.ctrl.Busy
		h.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for controller to become idle")
}

func (h *preparerHarness) snapshotSamples() []observability.QuickPanelSample {
	h.telemetryMu.Lock()
	defer h.telemetryMu.Unlock()
	return append([]observability.QuickPanelSample(nil), h.samples...)
}

func TestControllerPastePreparerConsentAndAbort(t *testing.T) {
	plat := &preparerPlatform{focused: true, mayPrompt: true, prepareErr: ErrPermission}
	h := newPreparerHarness(t.Context(), t, plat, nil)
	if !h.ctrl.CanPaste {
		t.Fatal("expected CanPaste=true for Wayland-capable platform")
	}

	// 1. Generic ErrPermission (CreateSession/Select/code=2/missing device) is NOT explicit decline: zero writes, zero pastes.
	h.start(t, "item-1", false, true, false)
	h.waitIdle(t)
	if h.ctrl.Sent || !h.visible || h.ctrl.PendingPortalConsent() || h.cb.applies != 0 || plat.pastes != 0 || plat.prepares != 1 {
		t.Fatalf("non-decline ErrPermission mismatch: sent=%v vis=%v pending=%v prep=%d app=%d paste=%d",
			h.ctrl.Sent, h.visible, h.ctrl.PendingPortalConsent(), plat.prepares, h.cb.applies, plat.pastes)
	}

	// 2. Explicit Start decline (ErrConsentDeclined) falls back to Copy with Dismiss(false) and copy/succeeded telemetry.
	plat.prepareErr = ErrConsentDeclined
	plat.focused = false
	h.visible = true
	h.telemetryMu.Lock()
	h.samples = nil
	h.telemetryMu.Unlock()
	h.start(t, "item-1", false, true, false)
	h.waitIdle(t)
	if h.ctrl.Sent || h.visible || h.ctrl.Message != copiedMessage || h.ctrl.PendingPortalConsent() || h.cb.applies != 1 || plat.pastes != 0 || plat.activations != 0 {
		t.Fatalf("explicit decline fallback mismatch: sent=%v vis=%v msg=%q pending=%v app=%d paste=%d act=%d",
			h.ctrl.Sent, h.visible, h.ctrl.Message, h.ctrl.PendingPortalConsent(), h.cb.applies, plat.pastes, plat.activations)
	}
	var sawCopySucceeded, sawPasteDispatched bool
	for _, s := range h.snapshotSamples() {
		cp := s
		if !observability.ValidateQuickPanelSample(&cp) {
			t.Fatalf("invalid telemetry sample: %+v", s)
		}
		if s.Event == "action_result" && s.Kind == "copy" && s.Result == "succeeded" && s.Reason == "none" {
			sawCopySucceeded = true
		}
		if s.Event == "action_result" && s.Result == "dispatched" {
			sawPasteDispatched = true
		}
	}
	if !sawCopySucceeded || sawPasteDispatched {
		t.Fatalf("decline telemetry mismatch: copy=%v dispatched=%v", sawCopySucceeded, sawPasteDispatched)
	}

	// 3. Approved portal consent applies clipboard, hides panel, waits for focus leave, and pastes once.
	plat.prepareErr = nil
	plat.focused = true
	h.visible = true
	h.start(t, "item-1", false, true, false)
	h.waitIdle(t)
	if !h.ctrl.Sent || h.visible || h.cb.applies != 2 || plat.pastes != 1 {
		t.Fatalf("approved consent mismatch: sent=%v vis=%v app=%d paste=%d", h.ctrl.Sent, h.visible, h.cb.applies, plat.pastes)
	}

	// 4. Copy-only (paste=false) skips PreparePaste completely.
	plat.prepareErr = errors.New("should not be called on copy")
	h.start(t, "item-1", false, false, false)
	h.waitIdle(t)
	if plat.prepares != 3 || h.cb.applies != 3 || plat.pastes != 1 {
		t.Fatalf("Copy unexpectedly called PreparePaste or Paste: prep=%d app=%d paste=%d", plat.prepares, h.cb.applies, plat.pastes)
	}
}

func TestControllerPortalConsentStartOnlyScopeAndAsyncFocusReturn(t *testing.T) {
	preStartGate := make(chan struct{})
	inStart := make(chan struct{})
	releaseStart := make(chan struct{})
	var sawDeadline atomic.Int64

	plat := &preparerPlatform{
		focused:   true,
		mayPrompt: true,
		prepareFn: func(ctx context.Context) error {
			if dl, ok := ctx.Deadline(); ok {
				sawDeadline.Store(int64(time.Until(dl)))
			}
			<-preStartGate
			NotifyPortalConsentWait(ctx, true)
			close(inStart)
			<-releaseStart
			return nil
		},
	}
	h := newPreparerHarness(t.Context(), t, plat, nil)

	h.start(t, "item-1", false, true, false)
	h.mu.Lock()
	pendingPreStart := h.ctrl.PendingPortalConsent()
	h.mu.Unlock()
	if pendingPreStart {
		t.Fatal("PendingPortalConsent must be false during CreateSession/SelectDevices before Start")
	}

	close(preStartGate)
	<-inStart
	h.mu.Lock()
	pendingInStart := h.ctrl.PendingPortalConsent()
	h.mu.Unlock()
	if !pendingInStart || time.Duration(sawDeadline.Load()) <= 50*time.Second {
		t.Fatalf("expected PendingPortalConsent=true and >50s portal deadline, got pending=%v deadline=%v",
			pendingInStart, time.Duration(sawDeadline.Load()))
	}

	plat.mu.Lock()
	plat.focused = false
	plat.mu.Unlock()
	close(releaseStart)

	time.Sleep(15 * time.Millisecond)
	h.mu.Lock()
	busyWait, pendingWait := h.ctrl.Busy, h.ctrl.PendingPortalConsent()
	h.mu.Unlock()
	if !busyWait || !pendingWait || h.cb.applies != 0 {
		t.Fatalf("expected bounded focus-return wait before OwnsForeground returns: busy=%v pending=%v app=%d", busyWait, pendingWait, h.cb.applies)
	}

	plat.mu.Lock()
	plat.focused = true
	plat.mu.Unlock()
	h.waitIdle(t)
	if !h.ctrl.Sent || h.visible || h.ctrl.PendingPortalConsent() || h.cb.applies != 1 || plat.pastes != 1 || plat.activations != 1 {
		t.Fatalf("async focus return paste failed: sent=%v vis=%v pending=%v app=%d paste=%d act=%d msg=%q",
			h.ctrl.Sent, h.visible, h.ctrl.PendingPortalConsent(), h.cb.applies, plat.pastes, plat.activations, h.ctrl.Message)
	}
}

func TestControllerPortalConsentExternalFocusLossAbortsZeroWrite(t *testing.T) {
	plat := &preparerPlatform{
		focused:   false,
		mayPrompt: true,
		prepareFn: func(ctx context.Context) error {
			NotifyPortalConsentWait(ctx, true)
			return nil
		},
	}
	h := newPreparerHarness(t.Context(), t, plat, nil)
	h.start(t, "item-1", false, true, false)
	h.waitIdle(t)
	if h.ctrl.Sent || !h.visible || h.ctrl.PendingPortalConsent() || h.ctrl.FailureMessage() != message(ErrFocus) || h.cb.applies != 0 || plat.pastes != 0 || plat.activations != 0 {
		t.Fatalf("external focus loss mismatch: sent=%v vis=%v pending=%v fail=%q app=%d paste=%d act=%d",
			h.ctrl.Sent, h.visible, h.ctrl.PendingPortalConsent(), h.ctrl.FailureMessage(), h.cb.applies, plat.pastes, plat.activations)
	}
}

func TestControllerPortalConsentDeclineVariantsAndNonDeclineErrors(t *testing.T) {
	t.Run("keep-open-decline-copies", func(t *testing.T) {
		h := newPreparerHarness(t.Context(), t, &preparerPlatform{focused: true, mayPrompt: true, prepareErr: ErrConsentDeclined}, nil)
		h.start(t, "item-1", false, true, true)
		h.waitIdle(t)
		if h.ctrl.Sent || !h.visible || h.ctrl.Message != copiedMessage || h.cb.applies != 1 || h.plat.pastes != 0 {
			t.Fatalf("keep-open decline failed: sent=%v vis=%v msg=%q app=%d paste=%d", h.ctrl.Sent, h.visible, h.ctrl.Message, h.cb.applies, h.plat.pastes)
		}
	})

	t.Run("plain-decline-html-only-rejects-ErrPlain", func(t *testing.T) {
		h := newPreparerHarness(t.Context(), t, &preparerPlatform{focused: true, mayPrompt: true, prepareErr: ErrConsentDeclined}, &spyClipboard{applyErr: ErrPlain})
		h.start(t, "item-html", true, true, false)
		h.waitIdle(t)
		if h.ctrl.Sent || h.ctrl.FailureMessage() != message(ErrPlain) || h.plat.pastes != 0 {
			t.Fatalf("plain decline expected ErrPlain: sent=%v fail=%q paste=%d", h.ctrl.Sent, h.ctrl.FailureMessage(), h.plat.pastes)
		}
		var sawCopyPlainFail bool
		for _, s := range h.snapshotSamples() {
			if s.Event == "action_result" && s.Kind == "copy" && s.Result == "failed" && s.Reason == "plain" {
				sawCopyPlainFail = true
			}
		}
		if !sawCopyPlainFail {
			t.Fatal("expected copy/failed/plain telemetry")
		}
	})

	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "ErrInput", err: ErrInput},
		{name: "DeadlineExceeded", err: context.DeadlineExceeded},
		{name: "CanceledBeforeReturn", err: ErrConsentDeclined},
	} {
		t.Run("never-copy-"+tc.name, func(t *testing.T) {
			baseCtx, cancelBase := context.WithCancel(context.Background())
			defer cancelBase()
			plat := &preparerPlatform{
				focused:   true,
				mayPrompt: true,
				prepareFn: func(context.Context) error {
					if tc.name == "CanceledBeforeReturn" {
						cancelBase()
					}
					return tc.err
				},
			}
			h := newPreparerHarness(baseCtx, t, plat, nil)
			h.start(t, "item-1", false, true, false)
			h.waitIdle(t)
			if h.cb.applies != 0 || plat.pastes != 0 || h.ctrl.Sent {
				t.Fatalf("%s must not copy or paste: app=%d paste=%d sent=%v", tc.name, h.cb.applies, plat.pastes, h.ctrl.Sent)
			}
		})
	}

	t.Run("non-portal-preparer-keeps-original-timeout", func(t *testing.T) {
		var sawDeadline atomic.Int64
		plat := &preparerPlatform{
			focused:   true,
			mayPrompt: false,
			prepareFn: func(ctx context.Context) error {
				if dl, ok := ctx.Deadline(); ok {
					sawDeadline.Store(int64(time.Until(dl)))
				}
				return nil
			},
		}
		h := newPreparerHarness(t.Context(), t, plat, nil)
		h.start(t, "item-1", false, true, false)
		h.mu.Lock()
		pending := h.ctrl.PendingPortalConsent()
		h.mu.Unlock()
		if pending {
			t.Fatal("non-portal preparer must never report PendingPortalConsent")
		}
		h.waitIdle(t)
		if got := time.Duration(sawDeadline.Load()); got < 60*time.Second || got > 65*time.Second {
			t.Fatalf("non-portal preparer timeout = %v, want original 65s budget", got)
		}
	})
}

func TestControllerPortalConsentCancelSupersedeAndClipboardTamper(t *testing.T) {
	t.Run("cancel-during-start-discards-late-return", func(t *testing.T) {
		inStart := make(chan struct{})
		release := make(chan struct{})
		prepDone := make(chan struct{})
		var ctxCanceled atomic.Bool
		plat := &preparerPlatform{
			focused:   true,
			mayPrompt: true,
			prepareFn: func(ctx context.Context) error {
				defer close(prepDone)
				NotifyPortalConsentWait(ctx, true)
				close(inStart)
				<-ctx.Done()
				ctxCanceled.Store(true)
				<-release
				return nil
			},
		}
		h := newPreparerHarness(t.Context(), t, plat, nil)
		h.start(t, "item-1", false, true, false)
		<-inStart

		h.mu.Lock()
		h.ctrl.Cancel()
		pending := h.ctrl.PendingPortalConsent()
		h.mu.Unlock()
		if pending {
			t.Fatal("Cancel must immediately clear PendingPortalConsent")
		}
		close(release)
		<-prepDone
		time.Sleep(20 * time.Millisecond)
		h.cb.mu.Lock()
		applies := h.cb.applies
		h.cb.mu.Unlock()
		plat.mu.Lock()
		pastes := plat.pastes
		plat.mu.Unlock()
		if !ctxCanceled.Load() || applies != 0 || pastes != 0 {
			t.Fatalf("cancel failed: ctxCanceled=%v app=%d paste=%d", ctxCanceled.Load(), applies, pastes)
		}
	})

	t.Run("tampered-clipboard-blocks-paste", func(t *testing.T) {
		h := newPreparerHarness(t.Context(), t, &preparerPlatform{focused: true, mayPrompt: true}, &spyClipboard{mark: "m1", mismatch: true})
		h.start(t, "item-1", false, true, false)
		h.waitIdle(t)
		if h.ctrl.Sent || h.plat.pastes != 0 || h.ctrl.FailureMessage() != message(ErrClipboard) {
			t.Fatalf("tampered clipboard was not blocked: sent=%v paste=%d fail=%q", h.ctrl.Sent, h.plat.pastes, h.ctrl.FailureMessage())
		}
	})
}

func TestControllerCopiesWhenPastePreferenceIsUnavailable(t *testing.T) {
	plat := &preparerPlatform{focused: true, mayPrompt: true}
	h := newPreparerHarness(t.Context(), t, plat, nil)
	h.ctrl.options.Client = api.NewClientWithHandler(http.NotFoundHandler())
	h.start(t, "item-1", false, true, false)
	h.waitIdle(t)
	if plat.prepares != 0 || plat.pastes != 0 || h.cb.applies != 1 || h.ctrl.Sent {
		t.Fatal("an unavailable preference must not authorize paste")
	}
	for _, sample := range h.snapshotSamples() {
		if sample.Event == "action_result" && sample.Kind == "copy" && sample.Result == "succeeded" {
			return
		}
	}
	t.Fatal("missing copy result")
}

func TestControllerCopyOnlyBeforeTargetCheck(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		plat := &preparerPlatform{focused: true, mayPrompt: true}
		h := newPreparerHarness(t.Context(), t, plat, nil)
		h.ctrl.CanPaste = false
		h.ctrl.captureErr = ErrPermission
		h.ctrl.options.Client = api.NewClientWithHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if enabled {
				_, _ = w.Write([]byte(`{"config":{"desktop":{"quick_panel_copy_only":true}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"config":{}}`))
		}))
		h.start(t, "item-1", false, true, false)
		h.waitIdle(t)
		if plat.prepares != 0 || plat.pastes != 0 {
			t.Fatal("invalid paste target reached the platform")
		}
		if enabled && (h.cb.applies != 1 || h.ctrl.Message != copiedMessage) {
			t.Fatal("copy was blocked by a paste-only permission")
		}
		if !enabled && (h.cb.applies != 0 || h.ctrl.FailureMessage() != message(ErrPermission)) {
			t.Fatal("missing paste permission must fail before applying the clipboard")
		}
	}
}

func TestControllerPastePreferenceTimeoutAndCancel(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		plat := &preparerPlatform{focused: true, mayPrompt: true}
		h := newPreparerHarness(t.Context(), t, plat, nil)
		started := make(chan struct{})
		h.ctrl.options.Client = api.NewClientWithHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		}))
		h.start(t, "item-1", false, true, false)
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("preference request never started")
		}
		if cancel {
			h.mu.Lock()
			h.ctrl.Cancel()
			h.mu.Unlock()
		}
		h.waitIdle(t)
		if plat.prepares != 0 || plat.pastes != 0 || (cancel && h.cb.applies != 0) || (!cancel && h.cb.applies != 1) {
			t.Fatalf("cancel=%v: prepared=%d pasted=%d copied=%d", cancel, plat.prepares, plat.pastes, h.cb.applies)
		}
	}
}
