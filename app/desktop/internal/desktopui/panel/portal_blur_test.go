package panel

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/panelhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

// Failure inventory (written before implementation):
// - F1: GNOME first-time RemoteDesktop.Start modal triggers OnBlur and ~163ms later dismissBlur cancels PreparePaste ctx and closes panel.
// - F2: Approved portal consent with delayed wl_keyboard.enter focus return fails ErrFocus or steals focus instead of polling boundedly and pasting once.
// - F3: External window switch during portal consent bypasses OwnsForeground, pastes into wrong app, steals focus, or leaves an unfocused orphan panel.
// - F4: Explicit Start consent decline (ErrConsentDeclined) fails to fall back to Copy (writes=0, Sent=false, "已复制", copy/succeeded telemetry, Dismiss(false)).
// - F5/F7: Explicit decline with plain=true on HTML-only rejects ErrPlain; timeout/ErrInput/ErrPermission never falls back to Copy.
// - F6: Escape / Cancel during Start fails to cancel ctx or allows late response to copy/paste.
// - F8/F9/F10: Blur during CreateSession/Select, warm session, or non-portal panelhost.Host wrongly suppresses blur or changes the original timeout.
// - F11: Multi-select merge (StartLocalOnly) loses selection during portal modal blur or clears selection/mergeCommittedID on ErrFocus.

type portalBlurTestPlatform struct {
	mu          sync.Mutex
	mayPrompt   bool
	focused     bool
	ready       bool
	prepareFn   func(context.Context) error
	pastes      int
	activations int
}

func (p *portalBlurTestPlatform) Capture() (quickpanel.Target, error) {
	return quickpanel.Target{ID: 0x5741594c}, nil
}
func (p *portalBlurTestPlatform) Check(t quickpanel.Target) error {
	if t.ID != 0x5741594c {
		return quickpanel.ErrTarget
	}
	return nil
}
func (p *portalBlurTestPlatform) OwnsForeground() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.focused
}
func (p *portalBlurTestPlatform) Activate(quickpanel.Target) error {
	p.mu.Lock()
	p.activations++
	p.focused = false
	p.mu.Unlock()
	return nil
}
func (p *portalBlurTestPlatform) Ready(quickpanel.Target) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ready && !p.focused, nil
}
func (p *portalBlurTestPlatform) Paste(quickpanel.Target) error {
	p.mu.Lock()
	p.pastes++
	p.mu.Unlock()
	return nil
}
func (p *portalBlurTestPlatform) PreparePaste(ctx context.Context) error {
	p.mu.Lock()
	fn := p.prepareFn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}
func (p *portalBlurTestPlatform) MayPromptPortalConsent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mayPrompt
}

func openPortalBlurQuickPanel(t *testing.T, plat quickpanel.Platform, telemetry func(observability.QuickPanelSample)) (*View, *ui.Tester, *stubQuickPanelClipboard) {
	t.Helper()
	client := api.NewClientWithHandler(demoapi.New(fixtures.Desktop("light"), "history"))
	p := fixtureLiveQuick(t.Context(), client, "light", nil)
	t.Cleanup(p.live.binding.Events.Close)

	clip := &stubQuickPanelClipboard{restore: client.UseHistory}
	p.nativeFocused = plat.OwnsForeground
	// Deliver completions on the retained UI thread, as the native panel does.
	// A consent dialog can finish while no search or preview is pending.
	var owner *ui.Context
	p.live.system = quickpanel.New(quickpanel.Options{
		Context:   p.live.binding.Context,
		Client:    client,
		Clipboard: clip,
		Platform:  plat,
		Dispatch:  func(apply func()) { owner.Post(apply) },
		Visible:   func(visible bool) { p.visible = visible; p.update() },
		Changed:   func() { p.update() },
		Telemetry: telemetry,
	})
	p.live.system.Open()

	tt := ui.NewTesterWith(func() {
		owner = ui.Current()
		p.Draw()
	}, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)
	proof.WaitView(t, tt, func() bool {
		return fixtureQuickReady(p) && len(p.rows) > 0
	})
	return p, tt, clip
}

// A paste preference read posts target validation back to the UI thread.
// Keep pumping frames until the portal worker reaches the requested phase.
func waitPanelPhase[T any](t *testing.T, tt *ui.Tester, ready <-chan T) T {
	t.Helper()
	var value T
	proof.WaitView(t, tt, func() bool {
		select {
		case value = <-ready:
			return true
		default:
			return false
		}
	})
	return value
}

func simulatePortalBlurAfter(t *testing.T, p *View, tt *ui.Tester, plat *portalBlurTestPlatform, ready <-chan struct{}, advance time.Duration) {
	t.Helper()
	waitPanelPhase(t, tt, ready)
	plat.mu.Lock()
	plat.focused = false
	plat.mu.Unlock()
	p.handleNativeBlur(p.panelNow(), p.panelNow())
	tt.Advance(advance)
}

func TestQuickPanelPortalBlurSuppressionAndApproval(t *testing.T) {
	inStart, releaseStart := make(chan struct{}), make(chan struct{})
	var ctxCanceled atomic.Bool
	plat := &portalBlurTestPlatform{
		mayPrompt: true,
		focused:   true,
		ready:     true,
		prepareFn: func(ctx context.Context) error {
			quickpanel.NotifyPortalConsentWait(ctx, true)
			close(inStart)
			select {
			case <-releaseStart:
				return nil
			case <-ctx.Done():
				ctxCanceled.Store(true)
				return ctx.Err()
			}
		},
	}

	p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
	p.restore(true, false, false)
	simulatePortalBlurAfter(t, p, tt, plat, inStart, 200*time.Millisecond)

	if ctxCanceled.Load() || !p.visible || !p.live.system.IsBusy() || !p.live.system.PendingPortalConsent() {
		t.Fatalf("OnBlur during Start consent broke state: canceled=%v vis=%v busy=%v pending=%v",
			ctxCanceled.Load(), p.visible, p.live.system.IsBusy(), p.live.system.PendingPortalConsent())
	}

	close(releaseStart)
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if !p.visible || !p.live.system.IsBusy() {
		t.Fatalf("panel dropped out before focus returned: vis=%v busy=%v msg=%q", p.visible, p.live.system.IsBusy(), p.live.system.(*quickpanel.Controller).Message)
	}

	plat.mu.Lock()
	plat.focused = true
	plat.mu.Unlock()
	p.handleNativeFocus()
	proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() && p.live.system.(*quickpanel.Controller).Sent })

	if p.visible || len(clip.applied) != 1 || plat.pastes != 1 || plat.activations != 1 {
		t.Fatalf("approved portal paste mismatch: vis=%v app=%d paste=%d act=%d", p.visible, len(clip.applied), plat.pastes, plat.activations)
	}
	if alert, ok := tt.AccessByRole(ui.RoleAlert, ""); ok {
		t.Fatalf("Quick Panel must never render RoleAlert: %+v", alert)
	}
}

func TestQuickPanelPortalBlurNotSuppressedBeforeStartOrOnWarmOrNonPortal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mayPrompt bool
	}{
		{name: "CreateSession-before-Start", mayPrompt: true},
		{name: "warm-or-non-portal", mayPrompt: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inPrepare := make(chan struct{})
			var ctxCanceled atomic.Bool
			plat := &portalBlurTestPlatform{
				mayPrompt: tc.mayPrompt,
				focused:   true,
				ready:     true,
				prepareFn: func(ctx context.Context) error {
					close(inPrepare)
					<-ctx.Done()
					ctxCanceled.Store(true)
					return ctx.Err()
				},
			}
			p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
			p.restore(true, false, false)
			simulatePortalBlurAfter(t, p, tt, plat, inPrepare, 150*time.Millisecond)
			proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() && ctxCanceled.Load() })
			if !ctxCanceled.Load() || p.visible || len(clip.applied) != 0 || plat.pastes != 0 {
				t.Fatalf("%s expected blur dismissal: canceled=%v vis=%v app=%d paste=%d",
					tc.name, ctxCanceled.Load(), p.visible, len(clip.applied), plat.pastes)
			}
		})
	}
}

func TestQuickPanelPortalConsentOutcomes(t *testing.T) {
	t.Run("explicit-decline-falls-back-to-copy-and-telemetry", func(t *testing.T) {
		var mu sync.Mutex
		var samples []observability.QuickPanelSample
		inStart, release := make(chan struct{}), make(chan struct{})
		plat := &portalBlurTestPlatform{
			mayPrompt: true,
			focused:   true,
			ready:     true,
			prepareFn: func(ctx context.Context) error {
				quickpanel.NotifyPortalConsentWait(ctx, true)
				close(inStart)
				<-release
				return quickpanel.ErrConsentDeclined
			},
		}
		p, tt, clip := openPortalBlurQuickPanel(t, plat, func(s observability.QuickPanelSample) {
			mu.Lock()
			samples = append(samples, s)
			mu.Unlock()
		})
		p.restore(true, false, false)
		simulatePortalBlurAfter(t, p, tt, plat, inStart, 200*time.Millisecond)
		close(release)
		proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() })

		if p.visible || p.live.system.(*quickpanel.Controller).Sent || p.live.system.(*quickpanel.Controller).Message != "已复制" || len(clip.applied) != 1 || plat.pastes != 0 || plat.activations != 0 {
			t.Fatalf("decline fallback mismatch: vis=%v sent=%v msg=%q app=%d paste=%d act=%d",
				p.visible, p.live.system.(*quickpanel.Controller).Sent, p.live.system.(*quickpanel.Controller).Message, len(clip.applied), plat.pastes, plat.activations)
		}
		mu.Lock()
		gotSamples := append([]observability.QuickPanelSample(nil), samples...)
		mu.Unlock()
		var sawCopySucceeded, sawDispatched bool
		for _, s := range gotSamples {
			cp := s
			if !observability.ValidateQuickPanelSample(&cp) {
				t.Fatalf("invalid telemetry sample: %+v", s)
			}
			if s.Event == "action_result" && s.Kind == "copy" && s.Result == "succeeded" && s.Reason == "none" {
				sawCopySucceeded = true
			}
			if s.Event == "action_result" && s.Result == "dispatched" {
				sawDispatched = true
			}
		}
		if !sawCopySucceeded || sawDispatched {
			t.Fatalf("decline telemetry mismatch: copy=%v dispatched=%v", sawCopySucceeded, sawDispatched)
		}
	})

	t.Run("external-focus-loss-aborts-and-cleans-orphan-panel", func(t *testing.T) {
		inStart, release := make(chan struct{}), make(chan struct{})
		plat := &portalBlurTestPlatform{
			mayPrompt: true,
			focused:   true,
			ready:     true,
			prepareFn: func(ctx context.Context) error {
				quickpanel.NotifyPortalConsentWait(ctx, true)
				close(inStart)
				<-release
				return nil
			},
		}
		p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
		p.restore(true, false, false)
		simulatePortalBlurAfter(t, p, tt, plat, inStart, 200*time.Millisecond)
		close(release)
		proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() && !p.visible })

		if p.live.system.(*quickpanel.Controller).Sent || len(clip.applied) != 0 || plat.pastes != 0 || plat.activations != 0 || p.live.system.FailureMessage() == "" {
			t.Fatalf("external focus loss mismatch: sent=%v app=%d paste=%d act=%d fail=%q",
				p.live.system.(*quickpanel.Controller).Sent, len(clip.applied), plat.pastes, plat.activations, p.live.system.FailureMessage())
		}
	})

	t.Run("escape-during-Start-cancels-zero-copy", func(t *testing.T) {
		inStart := make(chan struct{})
		var ctxCanceled atomic.Bool
		plat := &portalBlurTestPlatform{
			mayPrompt: true,
			focused:   true,
			ready:     true,
			prepareFn: func(ctx context.Context) error {
				quickpanel.NotifyPortalConsentWait(ctx, true)
				close(inStart)
				<-ctx.Done()
				ctxCanceled.Store(true)
				return ctx.Err()
			},
		}
		p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
		p.restore(true, false, false)
		waitPanelPhase(t, tt, inStart)
		p.escape()
		// Escape hides the panel before the portal worker can observe cancellation.
		proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() && !p.visible && ctxCanceled.Load() })
		if !ctxCanceled.Load() || len(clip.applied) != 0 || plat.pastes != 0 {
			t.Fatalf("escape must cancel Start with 0 writes/0 pastes: canceled=%v app=%d paste=%d", ctxCanceled.Load(), len(clip.applied), plat.pastes)
		}
	})
}

func TestQuickPanelMultiSelectMergePortalConsent(t *testing.T) {
	for _, tc := range []struct {
		name           string
		prepErr        error
		wantApplied    int
		wantMultiCount int
		wantCommitted  bool
	}{
		{name: "decline-local-copy-clears-selection", prepErr: quickpanel.ErrConsentDeclined, wantApplied: 1, wantMultiCount: 0, wantCommitted: false},
		{name: "external-focus-loss-preserves-queue", prepErr: nil, wantApplied: 0, wantMultiCount: 2, wantCommitted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inStart, release := make(chan struct{}), make(chan struct{})
			plat := &portalBlurTestPlatform{
				mayPrompt: true,
				focused:   true,
				ready:     true,
				prepareFn: func(ctx context.Context) error {
					quickpanel.NotifyPortalConsentWait(ctx, true)
					close(inStart)
					<-release
					return tc.prepErr
				},
			}
			p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
			p.multiMode = true
			p.addMultiEntry(p.rows[0])
			p.addMultiEntry(p.rows[1])
			restoreCommittedMerge(p, "portal", p.rows[0].id)
			p.startMergedApply(p.queue.CommittedID(), true, false, p.queue.Generation())

			simulatePortalBlurAfter(t, p, tt, plat, inStart, 200*time.Millisecond)
			if len(p.queue.IDs()) != 2 || p.queue.CommittedID() == "" {
				t.Fatal("modal blur during StartLocalOnly wrongly cleared multi-select state")
			}

			close(release)
			proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() && !p.visible })
			if len(clip.applied) != tc.wantApplied || plat.pastes != 0 || len(p.queue.IDs()) != tc.wantMultiCount || (p.queue.CommittedID() != "") != tc.wantCommitted {
				t.Fatalf("%s mismatch: app=%d paste=%d multi=%v committed=%q",
					tc.name, len(clip.applied), plat.pastes, p.queue.IDs(), p.queue.CommittedID())
			}
			if tc.wantApplied == 1 && !slices.Equal(clip.appliedLocal, []bool{true}) {
				t.Fatalf("expected local_only=true copy, got %v", clip.appliedLocal)
			}
		})
	}
}

func TestCapturedPlatformMayPromptPortalConsent(t *testing.T) {
	plain := &panelhost.Host{Platform: &stubQuickPanelPlatform{}}
	if plain.MayPromptPortalConsent() {
		t.Fatal("non-portal panelhost.Host must return MayPromptPortalConsent=false")
	}
	inner := &portalBlurTestPlatform{mayPrompt: true}
	portal := &panelhost.Host{Platform: inner}
	if !portal.MayPromptPortalConsent() {
		t.Fatal("panelhost.Host must forward MayPromptPortalConsent from PortalConsentPreparer")
	}
	inner.mayPrompt = false
	if portal.MayPromptPortalConsent() {
		t.Fatal("panelhost.Host must reflect false when inner PortalConsentPreparer returns false")
	}
	var _ quickpanel.PortalConsentPreparer = plain
}

func TestQuickPanelFilteredEscapeDuringPortalPaste(t *testing.T) {
	for _, phase := range []string{"warm-write", "consent", "decline-cleanup"} {
		t.Run(phase, func(t *testing.T) {
			entered := make(chan context.Context, 1)
			release := make(chan struct{})
			wait := func(ctx context.Context) error {
				entered <- ctx
				select {
				case <-release:
					return ctx.Err()
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			plat := &portalBlurTestPlatform{mayPrompt: true, focused: true, ready: true}
			if phase != "warm-write" {
				plat.prepareFn = func(ctx context.Context) error {
					quickpanel.NotifyPortalConsentWait(ctx, true)
					if phase == "decline-cleanup" {
						quickpanel.NotifyPortalConsentWait(ctx, false)
						_ = wait(ctx)
						return quickpanel.ErrConsentDeclined
					}
					return wait(ctx)
				}
			}
			p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
			if phase == "warm-write" {
				clip.restore = func(ctx context.Context, _ string) error { return wait(ctx) }
			}
			p.search().Favorite = true
			p.restore(true, false, false)
			ctx := waitPanelPhase(t, tt, entered)
			p.escape()
			canceled := ctx.Err() != nil
			close(release)
			if !p.visible || p.hasActiveFilter() || canceled != (phase != "warm-write") {
				t.Fatalf("filtered Escape: visible=%v filtered=%v canceled=%v", p.visible, p.hasActiveFilter(), canceled)
			}
			if phase == "warm-write" {
				proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() })
				if !p.live.system.(*quickpanel.Controller).Sent || len(clip.applied) != 1 || plat.pastes != 1 {
					t.Fatal("warm session must complete exactly one write and paste")
				}
			} else if p.live.system.IsBusy() || p.live.system.(*quickpanel.Controller).Sent {
				t.Fatal("canceled portal operation remained active")
			}
		})
	}
}

func TestQuickPanelCopyOnlyNumberedResult(t *testing.T) {
	var prepared atomic.Bool
	plat := &portalBlurTestPlatform{focused: true, ready: true, mayPrompt: true, prepareFn: func(context.Context) error { prepared.Store(true); return nil }}
	p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
	p.live.binding.Settings.View().Config.Desktop.QuickPanelCopyOnly = true
	if len(p.rows) < 5 {
		t.Fatal("fixture needs five items")
	}
	want := p.rows[4].id
	if p.canPaste() || p.pasteTargetLabel() != p.tr("复制到剪贴板") {
		t.Fatal("copy-only footer offered paste")
	}
	p.selectAndPaste(4, false)
	proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() })
	if prepared.Load() || plat.pastes != 0 || p.visible || !slices.Equal(clip.applied, []string{want}) {
		t.Fatal("expected only the fifth item to be copied and the panel dismissed")
	}
}

func TestQuickPanelCopyOnlySavedAfterOpening(t *testing.T) {
	t.Run("numbered", func(t *testing.T) { testCopyOnlySavedAfterOpening(t, false) })
	t.Run("double-click", func(t *testing.T) { testCopyOnlySavedAfterOpening(t, true) })
}

func testCopyOnlySavedAfterOpening(t *testing.T, doubleClick bool) {
	var prepared atomic.Bool
	plat := &portalBlurTestPlatform{focused: true, ready: true, mayPrompt: true, prepareFn: func(context.Context) error { prepared.Store(true); return nil }}
	p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
	savePanelCopyOnly(t, p)
	if p.copyOnly() || !p.canPaste() {
		t.Fatal("expected a stale panel that still offers paste")
	}
	want := p.rows[0].id
	activateCopyOnlyResult(t, p, tt, doubleClick)
	proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() })
	if prepared.Load() || plat.pastes != 0 || p.visible || !slices.Equal(clip.applied, []string{want}) {
		t.Fatal("saved Copy only must suppress portal preparation and paste even with a stale panel")
	}
}

func savePanelCopyOnly(t *testing.T, p *View) {
	t.Helper()
	client := fixtureSession(p.live.binding).Client
	before, err := client.Config(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := client.SaveConfig(t.Context(), before.Revision, []byte("[desktop]\nquick_panel_copy_only = true\nquick_panel_double_click = \"paste_reopen\"\n"))
	if err != nil || !saved.Config.Desktop.QuickPanelCopyOnly {
		t.Fatalf("saving Copy only: %v", err)
	}
}

func TestQuickPanelCopyOnlySavedDuringConsent(t *testing.T) {
	t.Run("numbered", func(t *testing.T) { testCopyOnlySavedDuringConsent(t, false) })
	t.Run("double-click", func(t *testing.T) { testCopyOnlySavedDuringConsent(t, true) })
}

func testCopyOnlySavedDuringConsent(t *testing.T, doubleClick bool) {
	entered, approve := make(chan struct{}), make(chan struct{})
	plat := &portalBlurTestPlatform{focused: true, ready: true, mayPrompt: true, prepareFn: func(ctx context.Context) error {
		quickpanel.NotifyPortalConsentWait(ctx, true)
		close(entered)
		select {
		case <-approve:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	p, tt, clip := openPortalBlurQuickPanel(t, plat, nil)
	want := p.rows[0].id
	activateCopyOnlyResult(t, p, tt, doubleClick)
	waitPanelPhase(t, tt, entered)
	savePanelCopyOnly(t, p)
	close(approve)
	proof.WaitView(t, tt, func() bool { return !p.live.system.IsBusy() })
	if plat.pastes != 0 || p.visible || p.live.system.(*quickpanel.Controller).Sent || !slices.Equal(clip.applied, []string{want}) {
		t.Fatal("enabling Copy only during consent must stop after one clipboard write")
	}
}

func activateCopyOnlyResult(t *testing.T, p *View, tt *ui.Tester, doubleClick bool) {
	t.Helper()
	if doubleClick {
		row, ok := tt.AccessByRole(ui.RoleButton, p.tr("历史：")+p.rows[0].title)
		if !ok {
			t.Fatal("first result missing")
		}
		tt.ClickCount(row.Bounds.Center(), 1)
		p.live.binding.Settings.View().Config.Desktop.QuickPanelDoubleClick = "paste_reopen"
		tt.ClickCount(row.Bounds.Center(), 2)
	} else {
		p.selectAndPaste(0, false)
	}
}
