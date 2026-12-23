package desktopui

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

// PanelClipboard delegates application to the single adapter owner.
type PanelClipboard interface {
	Apply(context.Context, *api.Client, string, bool) (string, error)
	Matches(string) bool
}

// ProcessPanel belongs exclusively to the quick-panel process. Its persistent
// native platform never registers shortcuts and never acquires an adapter.
type ProcessPanel struct {
	ctx                context.Context
	client             *api.Client
	clipboard          PanelClipboard
	native             *capturedPlatform
	settings           func() config.Config
	root               func(string)
	openURL            func(string) error
	onVisibility       func(bool)
	onViewReleased     func()
	onStartStack       func([]string)
	onSendQueued       func(cuemodel.SendNotice)
	telemetry          func(observability.QuickPanelSample)
	state              *quickPanelState
	window             *mygo.Window
	resume             panelResume
	preferredLanguages []string
}

// SetOpenExternal supplies the native link handler to every new panel opening.
func (p *ProcessPanel) SetOpenExternal(open func(string) error) { p.openURL = open }

// SetPreferredLanguages sets the OS preferred languages used when desktop.language is unset.
func (p *ProcessPanel) SetPreferredLanguages(langs []string) {
	p.preferredLanguages = append([]string(nil), langs...)
}

type panelMergeResume struct {
	ids         []string
	entries     map[string]qpEntry
	sepID       string
	reqKey      string
	reqID       string
	committedID string
}

type panelResume struct {
	searchConditions
	buffer               string
	windowZoom, textZoom int
	merge                *panelMergeResume
}
type capturedPlatform struct {
	quickpanel.Platform
	target       quickpanel.Target
	captureError error
	keepFocus    bool
}

func (p *capturedPlatform) Capture() (quickpanel.Target, error) { return p.target, p.captureError }

// OwnsForeground lets a panel that kept the target's focus hand off to it.
// Activate then only confirms that the target is still in front.
func (p *capturedPlatform) OwnsForeground() bool {
	return p.keepFocus || p.Platform.OwnsForeground()
}
func (p *capturedPlatform) ActivateBeforeHide() bool {
	handoff, ok := p.Platform.(quickpanel.ForegroundHandoff)
	return ok && handoff.ActivateBeforeHide()
}
func (p *capturedPlatform) MayPromptPortalConsent() bool {
	prep, ok := p.Platform.(quickpanel.PortalConsentPreparer)
	return ok && prep.MayPromptPortalConsent()
}

func (p *capturedPlatform) PreparePaste(ctx context.Context) error {
	if prep, ok := p.Platform.(quickpanel.PastePreparer); ok {
		return prep.PreparePaste(ctx)
	}
	return nil
}
func NewProcessPanel(ctx context.Context, client *api.Client, clipboard PanelClipboard, settings func() config.Config, root func(string)) *ProcessPanel {
	return NewProcessPanelWithPlatform(ctx, client, clipboard, settings, root, quickpanel.NewNative())
}

// NewProcessPanelWithPlatform binds host-supplied target and input handling.
func NewProcessPanelWithPlatform(ctx context.Context, client *api.Client, clipboard PanelClipboard, settings func() config.Config, root func(string), platform quickpanel.Platform) *ProcessPanel {
	p := &ProcessPanel{ctx: ctx, client: client, clipboard: clipboard, native: &capturedPlatform{Platform: platform}, settings: settings, root: root}
	if fc, ok := p.native.Platform.(interface{ SetFocusChecker(func() bool) }); ok {
		fc.SetFocusChecker(func() bool {
			return p.window != nil && p.window.IsVisible() && p.window.IsFocused()
		})
	}
	return p
}
func (p *ProcessPanel) SetProfileDir(dir string) {
	if cfg, ok := p.native.Platform.(interface{ SetProfileDir(string) }); ok {
		cfg.SetProfileDir(dir)
	}
}
func (p *ProcessPanel) SetVisibilityCallback(fn func(bool)) {
	p.onVisibility = fn
}

// SetViewReleasedCallback observes completed window and operation teardown.
func (p *ProcessPanel) SetViewReleasedCallback(fn func()) {
	p.onViewReleased = fn
}

func (p *ProcessPanel) HasView() bool { return p.state != nil }

func (p *ProcessPanel) SetStackCallback(fn func([]string)) {
	p.onStartStack = fn
}

func (p *ProcessPanel) SetSendQueuedCallback(fn func(cuemodel.SendNotice)) {
	p.onSendQueued = fn
}
func (p *ProcessPanel) SetTelemetryCallback(fn func(observability.QuickPanelSample)) {
	p.telemetry = fn
}
func (p *ProcessPanel) Visible() bool {
	return p.state != nil && p.state.visible && p.window != nil && p.window.IsVisible()
}
func (p *ProcessPanel) Focused() bool {
	return p.Visible() && p.window.IsFocused()
}
func (p *ProcessPanel) Focus() {
	if p.Visible() && p.window != nil {
		p.showWindow()
		p.window.Invalidate()
	}
}
func (p *ProcessPanel) newOpenState(favorites bool) *quickPanelState {
	q := newLiveQuick(p.ctx, p.client, "system", p.root)
	q.live.d.openURL = p.openURL
	q.live.d.live.config = settings.New(config.State{Config: p.settings()})
	q.live.d.preferredLanguages = append([]string(nil), p.preferredLanguages...)
	q.live.d.language = q.live.d.live.config.Current().Config.Desktop.Language
	q.live.d.devices = []device{{id: "local"}}
	q.keepFocus = p.native.keepFocus
	// Routed typing appends to the buffer. Keep filters and failed merge recovery.
	if q.keepFocus && p.resume.merge == nil {
		p.resume.buffer = ""
	}
	s := q.search()
	s.searchConditions = p.resume.searchConditions
	s.buffer, s.last = p.resume.buffer, p.resume.buffer
	s.query = s.buffer
	s.start = len([]rune(s.buffer))
	s.end = s.start
	q.windowZoom, q.textZoom = p.resume.windowZoom, p.resume.textZoom
	q.onStartStack = p.onStartStack
	q.onSendQueued = p.onSendQueued
	if p.resume.merge != nil {
		q.multiMode = true
		q.multiIDs = slices.Clone(p.resume.merge.ids)
		q.multiEntries = maps.Clone(p.resume.merge.entries)
		q.mergeSepID = p.resume.merge.sepID
		q.mergeReqKey = p.resume.merge.reqKey
		q.mergeReqID = p.resume.merge.reqID
		q.mergeCommittedID = p.resume.merge.committedID
	}
	p.resume = panelResume{}
	if favorites {
		q.setFavoriteFilter(true)
	}
	q.live.resetSelection = true
	return q
}

// BeginView opens the production panel content without a native window.
func (p *ProcessPanel) BeginView(favorites bool) (func(), func()) {
	q := p.newOpenState(favorites)
	return q.panel, q.live.d.live.cancel
}

func (p *ProcessPanel) Open(target quickpanel.Target, captureError string, favorites bool) {
	p.OpenWithTelemetry(target, captureError, favorites, OpenTelemetryMeta{})
}
func (p *ProcessPanel) OpenWithTelemetry(target quickpanel.Target, captureError string, favorites bool, meta OpenTelemetryMeta) {
	if p.Visible() {
		if favorites {
			p.FilterFavorites()
		}
		p.Focus()
		if p.telemetry != nil && meta.Trigger != "" {
			action := meta.Action
			if action == "" {
				action = "open"
			}
			p.telemetry(observability.QuickPanelSample{
				Event:   "open_attempt",
				Trigger: meta.Trigger,
				Warmth:  "already_visible",
				Action:  action,
				Result:  "succeeded",
				Code:    "none",
			})
		}
		return
	}
	if p.state != nil {
		p.state.telemetry.setOutcome("superseded")
		p.release(p.state, true)
	}
	p.native.target = target
	p.native.captureError = nil
	if captureError != "" {
		p.native.captureError = quickpanel.FailureFromCode(captureError)
	}
	q := p.newOpenState(favorites)
	q.telemetry = newQPTelemetry(p.telemetry, meta)
	p.state = q
	show := func(visible bool) {
		if p.state != q {
			return
		}
		q.visible = visible
		if !visible {
			q.stopRoutedKeys()
		}
		if p.onVisibility != nil {
			p.onVisibility(visible)
		}
		q.blurDue = time.Time{}
		q.blurObservedDuringConsent = false
		if visible && p.window != nil {
			p.showWindow()
		}
		q.update()
	}
	var releaseQueued bool
	changed := func() {
		if p.state != q {
			return
		}
		q.update()
		if q.visible || q.live.system.Busy || releaseQueued {
			return
		}
		// Dismissal can run inside a frame. Destroy the windows after this
		// UI callback and after any synchronous keep-open decision.
		releaseQueued = true
		go mygo.RunOnMain(func() {
			releaseQueued = false
			if p.state == q && !q.visible && !q.live.system.Busy {
				p.release(q, true)
			}
		})
	}
	actionTelemetryFn := func(s observability.QuickPanelSample) {
		if s.Event == "action_result" {
			switch {
			case s.Result == "dispatched":
				q.telemetry.setOutcome("pasted")
			case s.Result == "succeeded" && s.Kind == "copy":
				q.telemetry.setOutcome("copied")
			case s.Result == "succeeded" && s.Kind == "plugin_action":
				q.telemetry.setOutcome("plugin_action")
			case s.Result == "failed":
				q.telemetry.setOutcome("failed")
			}
		}
		if p.telemetry != nil {
			p.telemetry(s)
		}
	}
	q.live.system = quickpanel.New(quickpanel.Options{
		Context:   q.live.d.live.ctx,
		Client:    p.client,
		Clipboard: p.clipboard,
		Platform:  p.native,
		Dispatch:  mygo.RunOnMain,
		Visible:   show,
		Changed:   changed,
		Telemetry: actionTelemetryFn,
	})
	q.live.system.Open()
	placeStart := time.Now()
	pos := p.resolvePanelPosition(q, target)
	q.telemetry.recordPlacement(time.Since(placeStart), q.live.d.live.config.Current().Config.Desktop.QuickPanelPositionOrDefault())
	// The first-page read runs while the native window is being created.
	q.telemetry.markHistoryLoadStart()
	q.live.d.browseHistory(history.Reconcile)
	winStart := time.Now()
	p.window = openQuickWindow(q, pos, func() { p.release(q, false) })
	p.showWindow()
	p.window.Invalidate()
	q.telemetry.recordWindowCreate(time.Since(winStart))
}

func (p *ProcessPanel) resolvePanelPosition(q *quickPanelState, target quickpanel.Target) *mygo.Point {
	q.bottomUp = false
	resolver, ok := p.native.Platform.(quickpanel.PositionResolver)
	if !ok {
		return nil
	}
	cfg := q.live.d.live.config.Current().Config.Desktop
	mode := cfg.QuickPanelPositionOrDefault()
	anchor, captured := resolver.CapturePlacement(mode, target)
	if !captured {
		return nil
	}
	rawDisplays := mygo.Screen.Displays()
	displays := make([]quickpanel.Display, len(rawDisplays))
	for i, d := range rawDisplays {
		displays[i] = quickpanel.Display{
			ID: d.ID,
			Bounds: quickpanel.Rect{
				X: d.Bounds.X, Y: d.Bounds.Y, Width: d.Bounds.Width, Height: d.Bounds.Height,
			},
			WorkArea: quickpanel.Rect{
				X: d.WorkArea.X, Y: d.WorkArea.Y, Width: d.WorkArea.Width, Height: d.WorkArea.Height,
			},
			ScaleFactor: d.ScaleFactor,
			Primary:     d.Primary,
		}
	}
	scale := zoomScale(q.windowZoom)
	panelW, panelH := int(qpPanelWidth*scale), int(qpPanelHeight*scale)
	res, resolved := quickpanel.ResolvePlacementResult(mode, panelW, panelH, anchor, displays)
	if !resolved {
		return nil
	}
	q.bottomUp = res.AboveAnchor && cfg.QuickPanelFlipAboveOrDefault()
	pt := mygo.Point{X: res.X, Y: res.Y}
	return &pt
}
func (p *ProcessPanel) FilterFavorites() {
	if p.Visible() {
		p.state.setFavoriteFilter(true)
		p.state.applySearch()
		p.state.update()
	}
}
func (p *ProcessPanel) Hide() {
	p.HideWithOutcome("dismissed_toggle")
}
func (p *ProcessPanel) HideWithOutcome(outcome string) {
	if p.state != nil {
		p.state.telemetry.setOutcome(outcome)
		p.state.live.system.Dismiss(true)
	}
}
func (p *ProcessPanel) Close() {
	if p.state != nil {
		p.release(p.state, true)
	}
	if closer, ok := p.clipboard.(interface{ Close() }); ok {
		closer.Close()
	}
	if closer, ok := p.native.Platform.(interface{ Close() }); ok {
		closer.Close()
	}
}

func (p *ProcessPanel) release(q *quickPanelState, destroy bool) {
	if p.state != q {
		return
	}
	if q.telemetry != nil {
		q.telemetry.closeSession("dismissed_escape")
	}
	if p.onVisibility != nil {
		p.onVisibility(false)
	}
	p.resume = panelResume{searchConditions: q.search().searchConditions, buffer: q.search().buffer, windowZoom: q.windowZoom, textZoom: q.textZoom}
	if !q.visible && q.live != nil && q.live.system != nil {
		if q.live.system.HiddenFailureMessage() != "" && q.inMultiSelect() && len(q.multiIDs) > 0 && q.mergeCommittedID != "" {
			p.resume.merge = &panelMergeResume{
				ids:         slices.Clone(q.multiIDs),
				entries:     maps.Clone(q.multiEntries),
				sepID:       q.mergeSepID,
				reqKey:      q.mergeReqKey,
				reqID:       q.mergeReqID,
				committedID: q.mergeCommittedID,
			}
		}
	}
	q.stopRoutedKeys()
	w := p.window
	p.state, p.window = nil, nil
	if q.live != nil {
		if q.live.system != nil {
			q.live.system.Dismiss(false)
		}
		q.live.d.live.cancel()
	}
	p.native.target = quickpanel.Target{}
	p.native.captureError = nil
	if destroy && w != nil {
		w.Destroy()
	}
	// Closed window callbacks can outlive the native window. Drop the
	// cancelled binding and projected rows once the view is gone.
	q.live, q.entries, q.rows = nil, nil, nil
	if p.onViewReleased != nil {
		p.onViewReleased()
	}
}

// GlobalShortcutConflict describes one global shortcut binding that failed to
// register with the operating system.
type GlobalShortcutConflict struct {
	ActionID string
	Binding  string
}

// SetExternalShortcut exposes the tray's global shortcut conflict receipt
// without owning a second global registration in the GUI process.
func (s *Desktop) SetExternalShortcut(conflicts func() []GlobalShortcutConflict, retry func()) {
	s.d.globalShortcutConflicts = conflicts
	s.d.retryGlobalShortcuts = retry
}

// OpenFromPanel navigates the main window to a route requested by the quick
// panel, tray menu, or a clicked system notification.
func (s *Desktop) OpenFromPanel(action string) {
	switch {
	case action == "settings":
		s.d.setWorkspace("settings")
		s.d.settings.Value = "quickPanel"
	case action == "settings:notifications":
		s.d.setWorkspace("settings")
		s.d.settings.Value = "notifications"
	case action == "devices":
		s.d.openPendingDevice("")
	case strings.HasPrefix(action, "devices:"):
		s.d.openPendingDevice(strings.TrimPrefix(action, "devices:"))
	case action == "main":
		s.d.setWorkspace("history")
	}
}

// SetQuickPanelOpener delegates opening the independent panel window to the host.
func (s *Desktop) SetQuickPanelOpener(open func(theme string)) {
	s.d.openQuickPanel = func() { open(s.d.theme) }
}
