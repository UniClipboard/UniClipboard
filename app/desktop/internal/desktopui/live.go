package desktopui

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/wake"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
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
	d := &viewState{page: "history", theme: "system", gridSize: .4, live: bindBrowser(session.Browser)}
	d.live.read.Layout = "list"
	d.live.Workspace = &session.Workspace
	d.bindSettingsSessions()
	d.bindPlugins()
	d.bindDevices()
	d.bindHistory()
	d.live.workspaceDeadline = d.workspaceDeadline
	d.live.Events.Start(window.Observer{
		Wake: d.live.owner.Post, Update: d.applyWindowMetadata, Recover: d.recoverWorkspace,
		AddingPath: d.peers.AddingPath, AuditChanged: func(lost bool) {
			if a := d.live.audit; a != nil {
				a.Changed(lost)
			}
		},
	})
	d.setAuditEnabled(enabled)
	browse.RegisterProbe(d.live.read)
	return &Desktop{d: d}
}

func bindBrowser(browser window.Browser) *viewBinding {
	l := &viewBinding{Context: browser.Context, Events: browser.Events, Delivery: browser.Delivery,
		Devices: browser.Devices, Settings: browser.Settings, Reason: browser.Reason,
		owner: wake.New(browser.Context)}
	l.read = &browse.View{Context: browser.Context, History: browser.History, Details: browser.Details, Settings: browser.Settings,
		Post: browser.Events.Post, Toasts: &l.toasts, Busy: func() bool { return l.busy },
		Items: map[string]localdata.HistoryItem{}, Scope: desktopkit.NavState{Value: "all"}}
	return l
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
		s.d.live.read.Layout = layout
	}
	s.d.live.read.History.RevealOnLoad(selected)
}

// SetTextClipboard delegates copying standalone text to the host.
func (s *Desktop) SetTextClipboard(copyText func(string) error) {
	s.d.live.read.CopyText = copyText
}

func (s *Desktop) View() {
	c := ui.Current()
	d := s.d
	d.live.read.TrackPreviewHeap = runtime.GOOS == "darwin"
	d.view().DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if d.page == "history" && d.live.read.Loaded {
			if d.live.read.NotePaint(time.Now()) {
				d.live.scheduleWake()
			}
		}
		if s.firstHistoryFrame != nil && d.page == "history" && d.live.read.Connected && s.HistoryReady() &&
			d.live.read.DisplayedKey == d.live.read.QueryKey() && !c.WindowHidden().Peek() {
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
	browse.NotifyProbe(d.live.read)
	d.publishView()
}

// HistoryReady reports whether the view has applied an authoritative history page.
func (s *Desktop) HistoryReady() bool { return s.d.live.read.Loaded }

// Prewarm advances background data loading (history, sidebar counts, catalogue,
// operations, and initial detail) without rendering the workspace yet.
// Call on the view thread while the preparing screen is still displayed.
func (s *Desktop) Prewarm() { s.d.live.advance(s.d) }

// OnFirstHistoryFrame observes the first composed frame with current history.
// Register it on the view thread before display.
func (s *Desktop) OnFirstHistoryFrame(ready func()) { s.firstHistoryFrame = ready }

// SetPreferredLanguages sets the OS preferred languages used when desktop.language is unset.
func (s *Desktop) SetPreferredLanguages(langs []string) {
	s.d.live.read.PreferredLanguages = slices.Clone(langs)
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
	clipboardUnavailable   func() bool
	copyFallback           func(context.Context, string) error
	closeClipboardFallback func()

	owner             *wake.Owner
	workspaceDeadline func(time.Time) time.Time

	restartApp         func(restartService bool, done func(error))
	restarting         bool
	stopServiceAndQuit func(done func(error))
	stoppingService    bool
	read               *browse.View
	toasts             desktopkit.ToastStore
	notice             string
	Context            context.Context
	Events             window.Events
	Delivery           delivery.Session
	Devices            devmodel.Session
	Settings           form.Session
	Reason             func(error) string
	*window.Workspace

	audit         audit.Session
	auditExporter audit.Destination

	busy       bool
	busySince  time.Time
	busyNotice string
	message    string

	actions      []localdata.Action
	syncBackends []localdata.SyncBackendInfo
}

func (l *viewBinding) enqueue(job func(context.Context) func()) bool {
	return l.enqueueWithin(job, 15*time.Second)
}

func (l *viewBinding) enqueueWithin(job func(context.Context) func(), budget time.Duration) bool {
	if l.Events.Enqueue(job, budget) {
		return true
	}
	if l.Context.Err() == nil {
		l.message = "操作正在处理中，请稍后重试。"
	}
	return false
}

func (l *viewBinding) advance(d *viewState) {
	d.live.receiveUpdates()
	if l.audit != nil {
		l.audit.Update()
	}
	d.live.read.Browse(history.Reconcile)
	l.read.LoadSidebarCounts()
	l.read.LoadDetail()
	l.read.ReleasePreviewHeap()
	d.peers.UpdateInvitation()
	if d.workspaceLayout != nil && d.page == "settings" && l.read.Loaded {
		d.settings.Advance()
	}
	l.scheduleWake()
}

func (l *viewBinding) errorMessage(err error) string {
	if errors.Is(err, history.ErrCopyUnsupported) {
		return "此设备不支持复制该内容。"
	}
	if errors.Is(err, history.ErrCopy) {
		return "复制失败，请重试。"
	}
	return reasonMessage(l.Reason(err))
}

func reasonMessage(reason string) string {
	switch reason {
	case "config_apply_failed":
		return "设置已保存，但未能生效。请检查设置后重试。"
	case "action_apply_failed":
		return actionApplyFailed
	case "conflict":
		return "数据已变化。请刷新后重试。"
	case "invalid":
		return "配对码或票据格式无效，请检查后重试。"
	case "incomplete":
		return "请输入完整的 6 位配对码或完整票据。"
	case "expired":
		return "配对码或票据已过期，请让对方刷新后重试。"
	case "rate-limited":
		return "尝试次数过多，请稍后再试。"
	case "unsupported":
		return "当前选择的本地同步渠道与该票据不兼容，请切换为对应的同步渠道。"
	case "unavailable":
		return "对应同步渠道或网络当前不可用，请检查网络连接与插件状态。"
	case "identity_mismatch":
		return "设备身份校验不匹配，请核对指纹或重新配对。"
	case "timeout":
		return "连接超时，请确认双方网络可达后重试。"
	}
	return "操作未能确认完成。请刷新数据后检查结果。"
}

func (d *viewState) projectLiveSyncChannels() {
	l := d.live
	previous := l.Devices.Pairing.Backend
	l.Devices.Pairing.UpdateChannels(l.Settings.View(), l.syncBackends, l.Market.Installed)
	if previous != l.Devices.Pairing.Backend {
		d.peers.ClearInvitation()
	}
}

func (l *viewBinding) startBusy(notice string) {
	l.busy = true
	l.busySince = time.Now()
	l.busyNotice = notice
}

func (l *viewBinding) stopBusy() {
	l.busy = false
	l.busySince = time.Time{}
	l.busyNotice = ""
}

func (l *viewBinding) showBusy() bool {
	if !l.busy {
		return false
	}
	if l.busySince.IsZero() {
		return true
	}
	return time.Since(l.busySince) >= desktopkit.LazyLoadDelay
}

// mutate queues one user intent. Writes are never automatically replayed.
func (l *viewBinding) mutate(fields refresh.Set, work func(context.Context) error, success string) {
	l.mutateOnSuccess(fields, work, success, nil)
}

func (l *viewBinding) mutateOnSuccess(fields refresh.Set, work func(context.Context) error, success string, onSuccess func()) {
	l.mutateWithResult(fields, func(ctx context.Context) func() error {
		err := work(ctx)
		return func() error { return err }
	}, success, onSuccess)
}

// Reconcile worker results on the serial owner before releasing the shared
// admission guard. A full queue never leaves an optimistic edit behind.
func (l *viewBinding) mutateWithResult(fields refresh.Set, work func(context.Context) func() error, success string, onSuccess func()) bool {
	if l.busy {
		return false
	}
	selected := l.read.Selected
	l.Events.Invalidate(fields)
	if fields&refresh.History != 0 || l.read.History.Busy() && !l.read.Loaded {
		l.read.Invalidate()
	}
	l.startBusy("正在处理…")
	l.message = ""
	if !l.enqueue(func(ctx context.Context) func() {
		finish := work(ctx)
		return func() {
			err := finish()
			l.stopBusy()
			l.Events.Changed(fields)
			if err != nil {
				l.message = l.errorMessage(err)
				l.notice = "操作失败"
				l.toastError(l.read.Tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
			} else {
				l.message = ""
				l.notice = success
				if onSuccess != nil {
					onSuccess()
				}
			}
			if l.read.Selected != selected {
				l.notice = ""
			}
		}
	}) {
		l.stopBusy()
		return false
	}
	l.scheduleWake()
	return true
}

func (d *viewState) markDockCopied(id string) {
	d.dockCopiedID = id
	now := d.live.owner.Now()
	d.dockCopiedUntil = now.Add(1500 * time.Millisecond)
}

func (d *viewState) useEntry() {
	if d.live.busy || d.live.read.Current() == nil {
		return
	}

	id := d.live.read.Selected
	l := d.live
	restore := l.read.History.PrepareRestore(id, l.clipboardUnavailable, l.copyFallback)
	d.live.mutateOnSuccess(refresh.History, restore, "已复制", func() {
		d.markDockCopied(id)
	})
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

	d.live.read.ObserveMetadata(m.Fields, m.Tags, m.PreviousLanguage)
	if m.Fields&refresh.Devices != 0 {
		l.read.Connected = true
		d.applyWorkspaceDevices(m.Joined)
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

func (l *viewBinding) receiveUpdates() {
	l.Events.Drain()
	if !l.read.Loaded {
		return
	}
	if !l.busy && !l.read.History.Busy() {
		l.Events.Refresh()
	}
	l.read.LoadCatalogue()
}
