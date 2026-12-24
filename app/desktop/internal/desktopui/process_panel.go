package desktopui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"

	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/internal/diagnostics"
)

// PanelHost provides the native operations for one opening. The renderer
// sees only routed input, display geometry and presentation-safe results.
type PanelHost interface {
	BindFocus(func() bool)
	KeepFocus() bool
	NewSession() window.Panel
	Controller(context.Context, func(bool), func(), func(diagnostics.QuickPanelSample)) panelmodel.System
	Listen(func(panelmodel.PanelKey)) (func(), error)
	Position(string, int, int) (*mygo.Point, bool)
	Release()
	Close()
}

// ProcessPanel belongs exclusively to the quick-panel process. Its persistent
// native platform never registers shortcuts and never acquires an adapter.
type ProcessPanel struct {
	host               PanelHost
	root               func(string)
	copyText           func(string) error
	openURL            func(string) error
	onVisibility       func(bool)
	onViewReleased     func()
	onStartStack       func([]string)
	onSendQueued       func(cuemodel.SendNotice)
	telemetry          func(diagnostics.QuickPanelSample)
	state              *quickPanelState
	window             *mygo.Window
	resume             panelResume
	preferredLanguages []string
}

func (p *ProcessPanel) SetTextClipboard(copyText func(string) error) { p.copyText = copyText }

// SetOpenExternal supplies the native link handler to every new panel opening.
func (p *ProcessPanel) SetOpenExternal(open func(string) error) { p.openURL = open }

// SetPreferredLanguages sets the OS preferred languages used when desktop.language is unset.
func (p *ProcessPanel) SetPreferredLanguages(langs []string) {
	p.preferredLanguages = append([]string(nil), langs...)
}

type panelResume struct {
	searchConditions
	buffer               string
	windowZoom, textZoom int
	merge                *panelmodel.Resume
}

func NewProcessPanel(host PanelHost, root func(string)) *ProcessPanel {
	p := &ProcessPanel{host: host, root: root}
	host.BindFocus(func() bool { return p.window != nil && p.window.IsVisible() && p.window.IsFocused() })
	return p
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
func (p *ProcessPanel) SetTelemetryCallback(fn func(diagnostics.QuickPanelSample)) {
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
	q := bindQuick(p.host.NewSession(), "system", p.root)
	q.live.history.openURL = p.openURL
	q.live.history.copyText = p.copyText

	q.live.history.preferredLanguages = append([]string(nil), p.preferredLanguages...)

	q.live.history.language = q.live.history.live.Settings.View().Config.Desktop.Language
	q.live.history.devices = []device{{id: "local"}}
	q.keepFocus = p.host.KeepFocus()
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
		q.restoreMerge(*p.resume.merge)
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
	return q.panel, q.live.history.live.Events.Close
}

// Present releases the previous view before binding a new native target.
func (p *ProcessPanel) Present(prepare func(), favorites bool, meta OpenTelemetryMeta) {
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
			p.telemetry(diagnostics.QuickPanelSample{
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
	if prepare != nil {
		prepare()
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
		if q.visible || q.live.system.IsBusy() || releaseQueued {
			return
		}
		// Dismissal can run inside a frame. Destroy the windows after this
		// UI callback and after any synchronous keep-open decision.
		releaseQueued = true
		go mygo.RunOnMain(func() {
			releaseQueued = false
			if p.state == q && !q.visible && !q.live.system.IsBusy() {
				p.release(q, true)
			}
		})
	}
	q.live.system = p.host.Controller(q.live.history.live.Context, show, changed, func(s diagnostics.QuickPanelSample) { p.actionTelemetry(q, s) })
	q.live.system.Open()
	placeStart := time.Now()
	pos := p.resolvePanelPosition(q)
	q.telemetry.recordPlacement(time.Since(placeStart), q.live.history.live.Settings.View().Config.Desktop.QuickPanelPositionOrDefault())
	// The first-page read runs while the native window is being created.
	q.telemetry.markHistoryLoadStart()
	q.live.history.browseHistory(history.Reconcile)
	winStart := time.Now()
	p.window = openQuickWindow(q, pos, func() { p.release(q, false) })
	p.showWindow()
	p.window.Invalidate()
	q.telemetry.recordWindowCreate(time.Since(winStart))
}

func (p *ProcessPanel) resolvePanelPosition(q *quickPanelState) *mygo.Point {
	cfg := q.live.history.live.Settings.View().Config.Desktop
	scale := zoomScale(q.windowZoom)
	pos, above := p.host.Position(cfg.QuickPanelPositionOrDefault(), int(qpPanelWidth*scale), int(qpPanelHeight*scale))
	q.bottomUp = above && cfg.QuickPanelFlipAboveOrDefault()
	return pos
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
	p.host.Close()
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
		p.resume.merge = q.queue.FailedPaste(q.live.system.HiddenFailureMessage() != "")
	}
	q.queue.Clear()
	q.multiEntries = nil
	q.stopRoutedKeys()
	w := p.window
	p.state, p.window = nil, nil
	if q.live != nil {
		if q.live.system != nil {
			q.live.system.Dismiss(false)
		}
		q.live.history.live.Events.Close()
	}
	p.host.Release()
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

func (p *ProcessPanel) actionTelemetry(q *quickPanelState, s diagnostics.QuickPanelSample) {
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
