// Package quickpanel owns Desktop-only target sessions and paste ordering.
// All Controller and Shortcut methods run on the host event thread.
package quickpanel

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

var (
	ErrTarget          = errors.New("quick panel: target unavailable")
	ErrPermission      = errors.New("quick panel: permission required")
	ErrProtected       = errors.New("quick panel: secure input enabled")
	ErrPlain           = clipboardintegration.ErrPlain
	ErrFocus           = errors.New("quick panel: target focus changed")
	ErrInput           = errors.New("quick panel: input unavailable")
	ErrClipboard       = clipboardintegration.ErrClipboard
	ErrShortcut        = errors.New("quick panel: shortcut unavailable")
	ErrBusy            = errors.New("quick panel: operation in progress")
	ErrUnsupported     = errors.New("quick panel: unsupported session")
	ErrConsentDeclined = fmt.Errorf("%w: consent declined", ErrPermission)
)

// Target is an opaque process/window instance. Never log or persist it.
type Target struct {
	ID   uintptr
	PID  int
	Born uint64
	Name string // Leave empty when unknown so the panel can translate the full action.
}

// Platform methods must not block waiting for focus or held keys.
type Platform interface {
	Capture() (Target, error)
	Check(Target) error
	Activate(Target) error
	Ready(Target) (bool, error)
	Paste(Target) error
	OwnsForeground() bool
}

// PastePreparer is optionally implemented by platforms that must obtain or
// restore user-consented input authorization (such as the Wayland RemoteDesktop
// portal) before applying the clipboard and hiding the panel.
type PastePreparer interface {
	PreparePaste(context.Context) error
}

// PortalConsentPreparer is optionally implemented by platforms that may present
// an interactive Wayland portal authorization prompt during PreparePaste.
type PortalConsentPreparer interface {
	PastePreparer
	MayPromptPortalConsent() bool
}

type portalConsentWaitKey struct{}

type portalConsentState struct {
	waitingBlur  atomic.Bool
	startEntered atomic.Bool
}

// NotifyPortalConsentWait marks whether an interactive portal Start consent
// request is currently waiting for user action.
func NotifyPortalConsentWait(ctx context.Context, waiting bool) {
	state, ok := ctx.Value(portalConsentWaitKey{}).(*portalConsentState)
	if !ok || state == nil {
		return
	}
	if waiting {
		// Record cancellation eligibility before enabling blur suppression.
		state.startEntered.Store(true)
		state.waitingBlur.Store(true)
		return
	}
	state.waitingBlur.Store(false)
}

// ForegroundHandoff is used by platforms that must request foreground
// activation while the panel still holds it.
type ForegroundHandoff interface {
	ActivateBeforeHide() bool
}

// DirectPaster is optionally implemented by platforms that can synthesize a
// paste chord into the current foreground target without waiting for held
// modifier keys to be released (used when triggered by an intercepted Cmd+V /
// Ctrl+V in Floating Stack mode).
type DirectPaster interface {
	PasteDirect(Target) error
}

const (
	copiedMessage           = "已复制"
	defaultPortalFocusGrace = 500 * time.Millisecond
)

type Options struct {
	Context   context.Context
	Client    *api.Client
	Clipboard interface {
		Apply(context.Context, *api.Client, string, bool) (string, error)
		Matches(string) bool
	}
	Platform               Platform
	Dispatch               func(func())
	Visible                func(bool)
	Changed                func()
	Telemetry              func(observability.QuickPanelSample)
	RequestPastePermission func()
}
type actionTelemetry struct {
	kind             string
	startedAt        time.Time
	focusReturnStart time.Time
	done             bool
}
type Controller struct {
	captureErr           error
	options              Options
	target               Target
	generation           uint64
	cancel               context.CancelFunc
	activeAction         *actionTelemetry
	onComplete           func(bool)
	operationFailure     string
	hiddenFailure        string
	Busy, CanPaste, Sent bool
	TargetName, Message  string

	// Each operation owns an independent consent state. A late portal callback
	// cannot change the blur or cancellation policy of a newer generation.
	portalConsent *portalConsentState
}

// PendingPortalConsent includes the bounded wait for focus after Start.
func (c *Controller) PendingPortalConsent() bool {
	return c.portalConsent != nil && c.portalConsent.waitingBlur.Load()
}

func New(o Options) *Controller { return &Controller{options: o} }
func (c *Controller) changed() {
	if c.options.Changed != nil {
		c.options.Changed()
	}
}
func (c *Controller) visible(v bool) {
	if c.options.Visible != nil {
		c.options.Visible(v)
	}
}
func (c *Controller) emit(s observability.QuickPanelSample) {
	if c.options.Telemetry != nil {
		c.options.Telemetry(s)
	}
}
func actionKind(plain, paste, keep bool) string {
	if !paste {
		return "copy"
	}
	if plain {
		return "plain_paste"
	}
	if keep {
		return "paste_keep_open"
	}
	return "paste"
}
func actionSuccessResult(kind string) string {
	if kind == "copy" || kind == "plugin_action" {
		return "succeeded"
	}
	return "dispatched"
}
func actionErrorTelemetry(err error) (result, reason string) {
	if errors.Is(err, context.Canceled) {
		return "cancelled", "none"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "failed", "timeout"
	}
	if errors.Is(err, ErrBusy) {
		return "failed", "busy"
	}
	code := FailureCode(err)
	if code == "" {
		code = "internal"
	}
	return "failed", code
}
func (c *Controller) finishActionTelemetry(err error) {
	at := c.activeAction
	if at == nil || at.done {
		return
	}
	at.done = true
	c.activeAction = nil
	result := actionSuccessResult(at.kind)
	reason := "none"
	if err != nil {
		result, reason = actionErrorTelemetry(err)
	}
	totalSec := time.Since(at.startedAt).Seconds()
	if !at.focusReturnStart.IsZero() {
		frSec := time.Since(at.focusReturnStart).Seconds()
		c.emit(observability.QuickPanelSample{
			Event:           "action_duration",
			Kind:            at.kind,
			Stage:           "focus_return",
			Result:          result,
			DurationSeconds: &frSec,
		})
	}
	c.emit(observability.QuickPanelSample{
		Event:           "action_duration",
		Kind:            at.kind,
		Stage:           "total",
		Result:          result,
		DurationSeconds: &totalSec,
	})
	c.emit(observability.QuickPanelSample{
		Event:  "action_result",
		Kind:   at.kind,
		Result: result,
		Reason: reason,
	})
}
func (c *Controller) invalidate() {
	c.generation++
	c.portalConsent = nil
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if c.activeAction != nil && !c.activeAction.done {
		c.finishActionTelemetry(context.Canceled)
	}
	c.onComplete = nil
	c.Busy = false
	c.Sent = false
}
func (c *Controller) Open() {
	previousHiddenFailure := c.hiddenFailure
	c.invalidate()
	c.target = Target{}
	c.TargetName = ""
	c.Message = ""
	c.operationFailure = previousHiddenFailure
	c.hiddenFailure = ""
	if previousHiddenFailure != "" {
		c.Message = previousHiddenFailure
	}
	c.CanPaste = false
	t, err := c.options.Platform.Capture()
	c.captureErr = err
	if err == nil && t.ID == 0 {
		c.captureErr = ErrTarget
	}
	if err == nil && t.ID != 0 {
		c.target = t
		c.TargetName = t.Name
		c.CanPaste = true
	} else {
		c.Message = message(err)
	}
	c.changed()
}
func (c *Controller) FailureMessage() string {
	return c.operationFailure
}

// HiddenFailureMessage returns the latest failure message from an operation
// that failed after the panel hid itself for paste handoff.
func (c *Controller) HiddenFailureMessage() string {
	return c.hiddenFailure
}
func (c *Controller) Dismiss(restore bool) {
	c.invalidate()
	if restore && c.CanPaste && c.options.Platform.OwnsForeground() {
		_ = c.options.Platform.Activate(c.target)
	}
	c.visible(false)
	c.changed()
}
func (c *Controller) Start(id string, plain, paste, keep bool) error {
	return c.start(id, plain, paste, actionOptions{keep: keep})
}

// StartPasteReopen reopens after a paste, unlike an explicit keep-open
// shortcut which also keeps the panel open when Copy only takes effect.
func (c *Controller) StartPasteReopen(id string) error {
	return c.start(id, false, true, actionOptions{reopen: true})
}

func (c *Controller) StartLocalOnly(id string, plain, paste, keep bool, onComplete func(succeeded bool)) error {
	if plain {
		return ErrPlain
	}
	return c.start(id, false, paste, actionOptions{keep: keep, localOnly: true, onComplete: onComplete})
}

// Cancel invalidates any in-flight clipboard apply or paste dispatch without
// hiding the panel or changing focus.
func (c *Controller) Cancel() {
	if !c.Busy && c.cancel == nil && c.onComplete == nil {
		return
	}
	c.invalidate()
	c.changed()
}

// CancelPortalOperation cancels an in-flight Wayland portal consent operation
// (including post-Start session teardown) while leaving PendingPortalConsent's
// blur-suppression scope unchanged.
func (c *Controller) CancelPortalOperation() {
	if c.portalConsent != nil && c.portalConsent.startEntered.Load() {
		c.Cancel()
	}
}

func (c *Controller) applyClipboard(ctx context.Context, id string, plain, localOnly bool) (string, error) {
	if localOnly {
		if plain {
			return "", ErrPlain
		}
		localClip, ok := c.options.Clipboard.(interface {
			ApplyLocalOnly(context.Context, *api.Client, string, bool) (string, error)
		})
		if !ok {
			return "", ErrClipboard
		}
		return localClip.ApplyLocalOnly(ctx, c.options.Client, id, false)
	}
	return c.options.Clipboard.Apply(ctx, c.options.Client, id, plain)
}

func (c *Controller) handleApplied(ctx context.Context, generation uint64, mark string, err error, paste, keep, restoreOnCopy bool) {
	if generation != c.generation || ctx.Err() != nil {
		if generation == c.generation {
			c.finish(ctx.Err(), false)
		}
		return
	}
	if err != nil {
		c.finish(err, false)
		return
	}
	if !paste {
		c.finish(nil, false)
		if !keep {
			c.Dismiss(restoreOnCopy)
		}
		return
	}
	if !c.options.Platform.OwnsForeground() {
		c.finish(ErrFocus, false)
		return
	}
	handoff, ok := c.options.Platform.(ForegroundHandoff)
	activateFirst := ok && handoff.ActivateBeforeHide()
	if !activateFirst {
		c.visible(false)
	}
	if err = c.options.Platform.Activate(c.target); err != nil {
		if !activateFirst {
			c.failHidden(err)
		} else {
			c.finish(err, false)
		}
		return
	}
	if activateFirst {
		c.visible(false)
	}
	if c.activeAction != nil {
		c.activeAction.focusReturnStart = time.Now()
	}
	deadline := time.Now().Add(time.Second)
	if activateFirst {
		// Windows can report the target foreground before its focus handoff
		// and the clipboard listeners triggered by Apply have settled. Allow
		// one readiness interval, then recheck the generation, target and
		// clipboard. Never retry a chord already sent to another process.
		c.schedulePasteCheck(generation, mark, deadline, keep)
		return
	}
	c.await(generation, mark, deadline, keep)
}

type actionOptions struct {
	keep, reopen, localOnly bool
	onComplete              func(bool)
}

func (c *Controller) start(id string, plain, paste bool, opts actionOptions) error {
	keep := opts.keep || opts.reopen
	kind := actionKind(plain, paste, keep)
	if c.Busy {
		c.emit(observability.QuickPanelSample{Event: "action_result", Kind: kind, Result: "failed", Reason: "busy"})
		return ErrBusy
	}
	if id == "" {
		c.emit(observability.QuickPanelSample{Event: "action_result", Kind: kind, Result: "failed", Reason: "target"})
		return ErrTarget
	}
	c.Sent = false
	c.Message = ""
	c.operationFailure = ""
	c.hiddenFailure = ""
	c.generation++
	generation := c.generation
	preparer, hasPreparer := c.options.Platform.(PastePreparer)
	timeout := 10 * time.Second
	if paste && hasPreparer {
		timeout = 65 * time.Second
	}
	ctx, cancel := context.WithTimeout(c.options.Context, timeout)
	var portalState *portalConsentState
	if cp, ok := preparer.(PortalConsentPreparer); paste && ok && cp.MayPromptPortalConsent() {
		portalState = new(portalConsentState)
		ctx = context.WithValue(ctx, portalConsentWaitKey{}, portalState)
	}
	c.portalConsent = portalState
	c.cancel = cancel
	c.activeAction = &actionTelemetry{kind: kind, startedAt: time.Now()}
	c.onComplete = opts.onComplete
	c.Busy = true
	c.changed()
	apply := c.clipboardAction(ctx, generation, id, plain, opts)
	run := func() {
		var err error
		if paste && hasPreparer {
			err = c.runPrepareStage(ctx, kind, preparer)
		}
		if portalState != nil && (portalState.startEntered.Load() || errors.Is(err, ErrConsentDeclined)) {
			c.options.Dispatch(func() {
				c.afterPortal(ctx, generation, err, time.Now().Add(defaultPortalFocusGrace), func(declined bool) {
					if declined {
						c.activeAction.kind = "copy"
						go apply(nil, false, false, "copy")
						return
					}
					go apply(nil, true, true, kind)
				})
			})
			return
		}
		apply(err, paste, true, kind)
	}
	begin := func() error {
		if paste {
			if err := c.checkPasteTarget(); err != nil {
				c.finish(err, false)
				// Finish before System Settings can take focus. Never resume this paste.
				if errors.Is(err, ErrPermission) && generation == c.generation && c.options.RequestPastePermission != nil {
					c.options.RequestPastePermission()
				}
				return err
			}
		}
		go run()
		return nil
	}
	if !paste || c.options.Client == nil {
		return begin()
	}
	c.resolvePaste(ctx, generation, begin, func() { apply(nil, false, true, "copy") })
	return nil
}

func (c *Controller) clipboardAction(ctx context.Context, generation uint64, id string, plain bool, opts actionOptions) func(error, bool, bool, string) {
	return func(err error, sendPaste, restore bool, action string) {
		mark := ""
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			mark, err = c.runApplyStage(ctx, action, id, plain, opts.localOnly)
		}
		// Consent or clipboard work can outlive a settings change. The write
		// already succeeded, so stop at copy without repeating it.
		if err == nil && sendPaste && c.options.Client != nil && c.RequiresCopyOnly(ctx) {
			sendPaste, action = false, "copy"
		}
		c.options.Dispatch(func() {
			if generation == c.generation && c.activeAction != nil {
				c.activeAction.kind = action
			}
			// A declined portal request uses its own no-restore fallback.
			// Only a preference fallback overrides double-click reopening.
			keepOpen := opts.keep || (opts.reopen && (sendPaste || !restore))
			c.handleApplied(ctx, generation, mark, err, sendPaste, keepOpen, restore)
		})
	}
}

// RequiresCopyOnly reads the active preference off the UI thread and
// falls back to copy when the service cannot confirm paste is enabled.
func (c *Controller) RequiresCopyOnly(ctx context.Context) bool {
	if c.options.Client == nil {
		return false
	}
	// Leave time for the clipboard write if the local service stalls.
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	state, err := c.options.Client.Config(readCtx)
	return err != nil || state.Error != "" || state.Config.Desktop.QuickPanelCopyOnly
}

// An open panel can predate a Settings save. Resolve the service preference
// off the UI thread, before validating a target or asking for paste consent.
func (c *Controller) resolvePaste(ctx context.Context, generation uint64, begin func() error, copyOnly func()) {
	go func() {
		if c.RequiresCopyOnly(ctx) {
			copyOnly()
			return
		}
		c.options.Dispatch(func() {
			if c.generation != generation {
				return
			}
			if err := ctx.Err(); err != nil {
				c.finish(err, false)
				return
			}
			_ = begin()
		})
	}()
}

// The portal response and keyboard focus arrive on different connections.
// Never request activation to resolve this race.
func (c *Controller) afterPortal(ctx context.Context, generation uint64, err error, deadline time.Time, resume func(bool)) {
	if generation != c.generation {
		return
	}
	if ctx.Err() != nil {
		c.finish(ctx.Err(), false)
		return
	}
	if errors.Is(err, ErrConsentDeclined) {
		c.portalConsent = nil
		resume(true)
		return
	}
	if err == nil {
		err = c.options.Platform.Check(c.target)
	}
	if err != nil {
		if !c.options.Platform.OwnsForeground() {
			c.failHidden(err)
		} else {
			c.finish(err, false)
		}
		return
	}
	if !c.options.Platform.OwnsForeground() {
		if !time.Now().Before(deadline) {
			c.failHidden(ErrFocus)
			return
		}
		time.AfterFunc(20*time.Millisecond, func() {
			c.options.Dispatch(func() { c.afterPortal(ctx, generation, nil, deadline, resume) })
		})
		return
	}
	c.portalConsent = nil
	resume(false)
}

func (c *Controller) checkPasteTarget() error {
	if c.CanPaste {
		return c.options.Platform.Check(c.target)
	}
	if c.captureErr != nil {
		return c.captureErr
	}
	return ErrTarget
}

func (c *Controller) runPrepareStage(ctx context.Context, kind string, preparer PastePreparer) error {
	prepStart := time.Now()
	err := preparer.PreparePaste(ctx)
	prepSec := time.Since(prepStart).Seconds()
	res := actionSuccessResult(kind)
	if err != nil {
		res, _ = actionErrorTelemetry(err)
	}
	c.emit(observability.QuickPanelSample{Event: "action_duration", Kind: kind, Stage: "prepare", Result: res, DurationSeconds: &prepSec})
	return err
}

func (c *Controller) runApplyStage(ctx context.Context, kind, id string, plain, localOnly bool) (string, error) {
	applyStart := time.Now()
	applyCtx, applyCancel := context.WithTimeout(ctx, 10*time.Second)
	mark, err := c.applyClipboard(applyCtx, id, plain, localOnly)
	applyCancel()
	applySec := time.Since(applyStart).Seconds()
	res := actionSuccessResult(kind)
	if err != nil {
		res, _ = actionErrorTelemetry(err)
	}
	c.emit(observability.QuickPanelSample{Event: "action_duration", Kind: kind, Stage: "apply", Result: res, DurationSeconds: &applySec})
	return mark, err
}
func (c *Controller) await(generation uint64, mark string, deadline time.Time, keep bool) {
	if generation != c.generation {
		return
	}
	if c.options.Context.Err() != nil {
		c.finish(c.options.Context.Err(), false)
		return
	}
	ready, err := c.options.Platform.Ready(c.target)
	if err != nil {
		c.failHidden(err)
		return
	}
	if ready {
		if !c.options.Clipboard.Matches(mark) {
			c.failHidden(ErrClipboard)
			return
		}
		if err = c.options.Platform.Paste(c.target); err != nil {
			c.failHidden(err)
			return
		}
		if keep {
			// SendInput acknowledges queue insertion, not target consumption. Leave a
			// short dispatch interval before reclaiming focus, then respect user switches.
			time.AfterFunc(150*time.Millisecond, func() {
				c.options.Dispatch(func() {
					if generation != c.generation || c.options.Context.Err() != nil {
						return
					}
					ready, err := c.options.Platform.Ready(c.target)
					c.finish(nil, true)
					if err == nil && ready {
						c.visible(true)
					}
				})
			})
		} else {
			c.finish(nil, true)
		}
		return
	}
	if !time.Now().Before(deadline) {
		c.failHidden(ErrFocus)
		return
	}
	c.schedulePasteCheck(generation, mark, deadline, keep)
}
func (c *Controller) schedulePasteCheck(generation uint64, mark string, deadline time.Time, keep bool) {
	time.AfterFunc(20*time.Millisecond, func() { c.options.Dispatch(func() { c.await(generation, mark, deadline, keep) }) })
}
func (c *Controller) failHidden(err error) {
	// Do not steal focus back after a user switch. Reopening shows the error.
	c.finishWithVisibility(err, false, true)
}
func (c *Controller) finish(err error, sent bool) {
	c.finishWithVisibility(err, sent, false)
}
func (c *Controller) finishWithVisibility(err error, sent, hidden bool) {
	c.portalConsent = nil
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.finishActionTelemetry(err)
	done := c.onComplete
	c.onComplete = nil
	c.Busy = false
	c.Sent = sent
	if err != nil {
		c.Message = message(err)
		c.operationFailure = c.Message
		if !c.CanPaste && errors.Is(err, ErrTarget) {
			c.operationFailure = ""
		}
		if hidden {
			c.hiddenFailure = c.operationFailure
		} else {
			c.hiddenFailure = ""
		}
	} else if sent {
		c.Message = "已发送粘贴指令"
		c.operationFailure = ""
		c.hiddenFailure = ""
	} else {
		c.Message = copiedMessage
		c.operationFailure = ""
		c.hiddenFailure = ""
	}
	if done != nil {
		done(err == nil)
	}
	c.changed()
}
func message(err error) string {
	switch {
	case errors.Is(err, ErrPlain):
		return "此记录没有纯文本表示。请使用普通粘贴或复制。"
	case errors.Is(err, ErrProtected):
		return "原应用启用了安全输入。请使用复制。"
	case errors.Is(err, ErrPermission):
		return "自动粘贴需要系统辅助功能权限。请在系统设置中授权后重试。"
	case errors.Is(err, ErrUnsupported):
		return "当前桌面会话不支持自动粘贴。请使用复制。"
	case errors.Is(err, ErrFocus):
		return "原应用未取得焦点，或按键尚未松开。未发送粘贴指令。"
	case errors.Is(err, ErrClipboard):
		return "剪贴板已变化。未发送粘贴指令。"
	case errors.Is(err, ErrInput):
		return "系统未确认发送粘贴指令。请检查目标应用后重试。"
	case errors.Is(err, ErrTarget), err == nil:
		return "未找到原应用。请从其他应用使用全局快捷键打开面板。"
	default:
		return "操作未能确认完成。请检查剪贴板后重试。"
	}
}

func (c *Controller) IsBusy() bool         { return c.Busy }
func (c *Controller) PasteAvailable() bool { return c.CanPaste }
func (c *Controller) TargetLabel() string  { return c.TargetName }
