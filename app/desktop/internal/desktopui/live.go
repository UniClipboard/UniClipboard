package desktopui

import (
	"context"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	historyui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	pluginui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/plugins"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
)

// Desktop uses the approved composition with service-owned data. Run View on
// the mygo thread; all completions are applied there, never by I/O workers.
type Desktop struct {
	d                 *viewState
	firstHistoryFrame func()
}

// NewDesktop attaches an already composed, independent workspace.
func NewDesktop(session window.Desktop, enabled bool) *Desktop {
	d := &viewState{page: "history", theme: "system", live: &viewBinding{Binding: opening.New(session.Browser), Workspace: &session.Workspace}}
	d.live.Browse.Layout = "list"

	d.bindSettingsSessions()
	d.bindPlugins()
	d.bindDevices()
	d.bindHistory()
	d.live.WorkspaceDeadline = d.workspaceDeadline
	d.live.Events.Start(window.Observer{
		Wake: d.live.Owner.Post, Update: d.applyWindowMetadata, Recover: d.recoverWorkspace,
		AddingPath: d.peers.AddingPath, AuditChanged: func(lost bool) {
			if a := d.live.audit; a != nil {
				a.Changed(lost)
			}
		},
	})
	d.setAuditEnabled(enabled)
	browse.RegisterProbe(d.live.Browse)
	return &Desktop{d: d}
}

// SetInitialWorkspace configures the host's opening workspace and history view.
func (s *Desktop) SetInitialWorkspace(page, layout, selected string) {
	if page == "audit" && s.d.audit == nil {
		page = "history"
	}
	switch page {
	case "history", "devices", "audit", "plugins", "settings":
		s.d.setWorkspace(page)
	}
	if layout == "grid" || layout == "list" {
		s.d.live.Browse.Layout = layout
	}
	s.d.live.Browse.History.RevealOnLoad(selected)
}

// SetHistoryFiles binds the role's native file picker and validated opener.
func (s *Desktop) SetHistoryFiles(save func(title, defaultName, mime string) (string, error), open func(target, value string) error) {
	s.d.history.SetFiles(save, open)
}

// SetTextClipboard delegates copying standalone text to the host.
func (s *Desktop) SetTextClipboard(copyText func(string) error) {
	s.d.live.Browse.CopyText = copyText
}

func (s *Desktop) View() {
	c := ui.Current()
	d := s.d
	if runtime.GOOS == "darwin" {
		// Let preview uploads and the renderer's idle trim settle.
		d.live.Browse.PreviewHeapDelay = 10 * time.Second
	}
	d.view().DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if d.page == "history" && d.live.Browse.Loaded {
			if d.live.Browse.NotePaint(time.Now()) {
				d.live.Schedule()
			}
		}
		if s.firstHistoryFrame != nil && d.page == "history" && d.live.Browse.Connected && s.HistoryReady() &&
			d.live.Browse.DisplayedKey == d.live.Browse.QueryKey() && !c.WindowHidden().Peek() {
			ready := s.firstHistoryFrame
			s.firstHistoryFrame = nil
			ready()
		}
	})
}

func (d *viewState) applyLive() {
	d.live.advance(d)
	if d.pendingCountChanged != nil && len(d.live.Devices.Reviews()) != d.lastPendingCount {
		d.lastPendingCount = len(d.live.Devices.Reviews())
		d.pendingCountChanged(d.lastPendingCount)
	}
	browse.NotifyProbe(d.live.Browse)
	d.publishView()
}

// HistoryReady reports whether the view has applied an authoritative history page.
func (s *Desktop) HistoryReady() bool { return s.d.live.Browse.Loaded }

// Prewarm advances background data loading (history, sidebar counts, catalogue,
// operations, and initial detail) without rendering the workspace yet.
// Call on the view thread while the preparing screen is still displayed.
func (s *Desktop) Prewarm() { s.d.live.advance(s.d) }

// OnFirstHistoryFrame observes the first composed frame with current history.
// Register it on the view thread before display.
func (s *Desktop) OnFirstHistoryFrame(ready func()) { s.firstHistoryFrame = ready }

// SetInitialLanguage supplies the host setting until the first history page
// publishes the service configuration.
func (s *Desktop) SetInitialLanguage(language string) { s.d.live.Browse.Language = language }

// SetPreferredLanguages sets the OS preferred languages used when desktop.language is unset.
func (s *Desktop) SetPreferredLanguages(langs []string) {
	s.d.live.Browse.PreferredLanguages = slices.Clone(langs)
}

// SetWindowToolbar binds host controls and the frame value used by this GUI.
// Call on the view thread before the first frame. A nil slot uses native controls.
func (s *Desktop) SetWindowToolbar(systemFrame bool, trailing func()) {
	s.d.windowFrame = &systemFrame
	s.d.toolbarTrailing = trailing
}

// SetWindowChrome configures dynamic leading/trailing host caption controls, exact toolbar
// width budgets, and root window corner/border framing.
func (s *Desktop) SetWindowChrome(leading func(), leadingWidth, trailingWidth float32, decorate func(ui.Element, float32, bool)) {
	s.d.toolbarLeading = leading
	s.d.hostLeadingW = leadingWidth
	s.d.hostTrailingW = trailingWidth
	s.d.decorateRoot = decorate
}

// SetWindowCornerRadius registers a host callback returning the OS window corner radius
// in physical DIPs so nested workspace corners stay aligned across platforms.
func (s *Desktop) SetWindowCornerRadius(fn func() float32) {
	s.d.windowCornerRadius = fn
}

func (d *viewState) leadingToolbar() func() {
	if d.toolbarLeading == nil {
		return nil
	}
	return func() { d.toolbarLeading() }
}

func (d *viewState) trailingToolbar() func() {
	if d.toolbarTrailing == nil {
		return nil
	}
	return func() { d.toolbarTrailing() }
}

func (s *Desktop) Close() {
	s.d.confirm = nil
	s.d.live.Events.Close()
	s.d.settings.Close()
	s.d.live.Devices.Discovery.Close()
	s.d.live.Devices.Pairing.Close()
	s.d.peers.ClearInvitation()
	if closeClipboard := s.d.live.closeClipboardFallback; closeClipboard != nil {
		closeClipboard()
	}
}

// SetLoginStatus connects the existing launcher-owned native login receipt.
// The callback is read only on the view thread.
func (s *Desktop) SetLoginStatus(read func() (bool, string), retry func()) {
	s.d.nativeSettings.LoginStatus = read
	s.d.nativeSettings.RetryLogin = retry
}

// SetClipboardFallback connects the explicit desktop copy path on sessions
// that cannot enable a background clipboard adapter.
func (s *Desktop) SetClipboardFallback(unavailable func() bool, copy func(context.Context, string) error, close func()) {
	s.d.live.clipboardUnavailable = unavailable
	s.d.live.copyFallback = copy
	s.d.live.closeClipboardFallback = close
}

// SetMigrationOpener delegates exclusive runtime ownership to the Desktop host.
func (s *Desktop) SetMigrationOpener(open func()) { s.d.nativeSettings.OpenMigration = open }

// SetRestarter delegates GUI recreation or a restart that includes the
// tray-owned service. The host reports failures to a still-open GUI.
func (s *Desktop) SetRestarter(restart func(restartService bool, done func(error))) {
	s.d.live.restartApp = restart
	if s.d.workspaceLayout != nil {
		s.d.publishView()
	}
}

// SetServiceStopper delegates stopping the active unicd service and quitting
// the desktop application.
func (s *Desktop) SetServiceStopper(stop func(done func(error))) {
	s.d.live.stopServiceAndQuit = stop
}

type viewBinding struct {
	*opening.Binding
	clipboardUnavailable   func() bool
	copyFallback           func(context.Context, string) error
	closeClipboardFallback func()

	restartApp         func(restartService bool, done func(error))
	restarting         bool
	stopServiceAndQuit func(done func(error))
	stoppingService    bool
	*window.Workspace

	audit         audit.Session
	auditExporter audit.Destination

	actions      []localdata.Action
	syncBackends []localdata.SyncBackendInfo
}

func (l *viewBinding) advance(d *viewState) {
	d.live.Drain()
	if l.audit != nil {
		l.audit.Update()
	}
	d.live.Browse.Browse(history.Reconcile)
	l.Browse.LoadSidebarCounts()
	l.Browse.LoadDetail()
	l.Browse.ReleasePreviewHeap()
	d.peers.UpdateInvitation()
	if d.workspaceLayout != nil && d.page == "settings" && l.Browse.Loaded {
		d.settings.Advance()
	}
	l.Schedule()
}

func (d *viewState) projectLiveSyncChannels() {
	l := d.live
	previous := l.Devices.Pairing.Backend
	l.Devices.Pairing.UpdateChannels(l.Settings.View(), l.syncBackends, l.Market.Installed)
	if previous != l.Devices.Pairing.Backend {
		d.peers.ClearInvitation()
	}
}

func (d *viewState) projectLiveConfig() {
	d.projectTheme()
	d.settings.SyncRelay()
}

func (d *viewState) projectTheme() { d.theme = d.live.Settings.View().Config.Desktop.ColorMode }

func (d *viewState) recoverWorkspace() {
	d.confirm = nil
	d.settings.Recover()
	d.projectLiveConfig()
	d.plugins.Recover()
	d.peers.Recover()
	d.live.Browse.ObserveDevices(d.live.Devices.SessionState, d.live.Devices.Peers())
}

func (d *viewState) applyWindowMetadata(m window.Metadata) {
	l := d.live
	if m.Fields&refresh.Plugins != 0 {
		l.actions, l.syncBackends = m.Actions, m.Backends
	}
	if m.Fields&refresh.Config != 0 {
		d.projectSavedSettings()
		d.settings.UpdateWaylandExport()
	}
	if m.Fields&(refresh.Config|refresh.Plugins) != 0 {
		d.projectLiveSyncChannels()
	}

	d.live.Browse.ObserveMetadata(m.Fields, m.Tags, m.PreviousLanguage)
	if m.Fields&refresh.Devices != 0 {
		l.Browse.Connected = !m.StatusUnavailable
		d.applyWorkspaceDevices(m.Joined)
	} else if m.Fields&refresh.Config != 0 {
		l.Browse.ObserveDevices(l.Devices.SessionState, l.Devices.Peers())
		d.peers.Publish()
	}
	if m.Fields&refresh.Candidates != 0 {
		d.peers.Candidates(m.Candidates)
	}
}

func (d *viewState) channelDisplayName(id string) string {
	if id == engineapi.LANInstance {
		return d.tr("局域网直连")
	}
	if id == string(engineapi.BackendTailcat) {
		return d.tr("跨网络同步")
	}
	return id
}

func (d *viewState) bindHistory() {
	l := d.live
	l.Browse.Original = func() bool { return d.page == "" || d.page == "history" }
	d.history = historyui.New(l.Browse, historyui.Host{
		Clear: func(failedRead func(), done func(int, int, bool)) bool {
			return l.Storage.Clear(l.EnqueueWithin, l.Browse.History, failedRead, done)
		},
		Writer: l.Binding, Directory: l.Devices, Policy: l.Settings, Delivery: l.Delivery,
		Post: l.Owner.Post, Publish: d.publishView, Now: l.Owner.Now, Confirm: d.ask, Edit: d.editSettingsThen,
		Blocked: func() bool { return d.confirm != nil || d.peers.SheetOpen() },
		Message: func(text string) { l.Message = text }, Notice: func(text string) { l.Notice = text },
		PrepareRestore: func(id string) func(context.Context) error {
			return l.Browse.History.PrepareRestore(id, l.clipboardUnavailable, l.copyFallback)
		},
		Actions:     func() []localdata.Action { return l.actions },
		ChannelName: d.channelDisplayName, BuiltinName: pluginui.BuiltinName,
		SyncName:  func(id string) string { return d.plugins.SyncName(id) },
		SyncImage: func(id string) ui.ImageSource { return d.plugins.SyncImage(id) },
		CollapseSidebar: func() {
			if d.compact {
				d.sidebarHidden = true
			}
		},
		OpenDevices: func() { d.setWorkspace("devices") },
		ManageDevices: func() {
			if len(l.Devices.Reviews()) > 0 {
				d.openPendingDevice("")
			} else {
				d.setWorkspace("devices")
				l.Browse.Scope.SetValue("all")
			}
		},
		OpenMigration: func() {
			if d.nativeSettings.OpenMigration != nil {
				d.nativeSettings.OpenMigration()
			} else {
				d.openSettingsSection("storage")
			}
		},
	})
}
