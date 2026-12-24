package desktopui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/sourceapp"
)

// Desktop uses the approved composition with service-owned data. Run View on
// the mygo thread; all completions are applied there, never by I/O workers.
type Desktop struct {
	d                 *viewState
	firstHistoryFrame func()
}

func NewDesktop(ctx context.Context, client *api.Client) *Desktop {
	return NewDesktopWithAudit(ctx, client, false)
}

// NewDesktopWithAudit applies the initial audit setting before starting event delivery.
func NewDesktopWithAudit(ctx context.Context, client *api.Client, enabled bool) *Desktop {
	d := &viewState{page: "history", theme: "system", layout: "list", nav: desktopkit.NavState{Value: "all"}, settings: desktopkit.NavState{Value: "general"}, deviceList: desktopkit.SourceState{Value: "local"}, gridSize: .4}
	d.live = newLiveState(ctx, client, false)
	d.workspace = d
	d.live.market = marketplace.New(d.live.ctx, client, d.live.post, &d.live.config)
	d.live.announcements = about.NewAnnouncements()
	d.setAuditEnabled(enabled)
	benchRegisterView(&d.historyView)
	return &Desktop{d: d}
}

func newLiveState(parent context.Context, client *api.Client, panel bool) *liveState {
	ctx, cancel := context.WithCancel(parent)
	l := &liveState{
		ctx: ctx, cancel: cancel, client: client,
		jobs: make(chan func(context.Context) func(), 16), results: make(chan func(), 32),
		items: map[string]api.HistoryItem{},
	}
	if panel {
		l.metadata = refresh.PanelReader()
	}
	l.history = history.New(ctx, client, panel, l.post)
	l.delivery = delivery.New(ctx, client, l.post)

	context.AfterFunc(ctx, l.stopWake)
	go l.work()
	go l.changes.Follow(ctx, client, l.wake)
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
		s.d.layout = layout
	}
	s.d.live.history.PendingID = selected
}

// SetTextClipboard delegates copying standalone text to the host.
func (s *Desktop) SetTextClipboard(copyText func(string) error) {
	s.d.copyText = copyText
	s.d.about.copyText = copyText
}

func (s *Desktop) View() {
	c := ui.Current()
	d := s.d
	d.live.trackPreviewHeap = runtime.GOOS == "darwin"
	d.view().DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if d.page == "history" && d.live.loaded {
			d.live.noteHistoryPaint(&d.historyView, time.Now())
		}
		if s.firstHistoryFrame != nil && d.page == "history" && d.live.connected && s.HistoryReady() &&
			d.live.displayedKey == d.liveQueryKey() && !c.WindowHidden().Peek() {
			ready := s.firstHistoryFrame
			s.firstHistoryFrame = nil
			ready()
		}
	})
}

func (d *viewState) applyLive() {
	d.live.poll(d)
	if d.pendingCountChanged != nil && len(d.pending) != d.lastPendingCount {
		d.lastPendingCount = len(d.pending)
		d.pendingCountChanged(d.lastPendingCount)
	}
	benchNotifyView(&d.historyView)
	d.publishView()
}

// HistoryReady reports whether the view has applied an authoritative history page.
func (s *Desktop) HistoryReady() bool { return s.d.live.loaded }

// Prewarm advances background data loading (history, sidebar counts, catalogue,
// operations, and initial detail) without rendering the workspace yet.
// Call on the view thread while the preparing screen is still displayed.
func (s *Desktop) Prewarm() { s.d.live.poll(s.d) }

// OnFirstHistoryFrame observes the first composed frame with current history.
// Register it on the view thread before display.
func (s *Desktop) OnFirstHistoryFrame(ready func()) { s.firstHistoryFrame = ready }

// SetPreferredLanguages sets the OS preferred languages used when desktop.language is unset.
func (s *Desktop) SetPreferredLanguages(langs []string) {
	s.d.preferredLanguages = slices.Clone(langs)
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
	s.d.live.cancel()
	s.d.extAPI.hide()
	s.d.notifications.Hide()
	s.d.live.devices.Discovery.Close()
	s.d.live.devices.Pairing.Close()
	s.d.clearPairingQR()
	if closeClipboard := s.d.live.closeClipboardFallback; closeClipboard != nil {
		closeClipboard()
	}
}

// SetLoginStatus connects the existing launcher-owned native login receipt.
// The callback is read only on the view thread.
func (s *Desktop) SetLoginStatus(read func() (bool, string), retry func()) {
	s.d.live.loginStatus = read
	s.d.live.retryLogin = retry
}

// SetClipboardFallback connects the explicit desktop copy path on sessions
// that cannot enable a background clipboard adapter.
func (s *Desktop) SetClipboardFallback(unavailable func() bool, copy func(context.Context, string) error, close func()) {
	s.d.live.clipboardUnavailable = unavailable
	s.d.live.copyFallback = copy
	s.d.live.closeClipboardFallback = close
}

// SetMigrationOpener delegates exclusive runtime ownership to the Desktop host.
func (s *Desktop) SetMigrationOpener(open func()) { s.d.live.openMigration = open }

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

type liveState struct {
	clipboardUnavailable   func() bool
	copyFallback           func(context.Context, string) error
	closeClipboardFallback func()

	wakeMu      sync.Mutex
	wakeContext weak.Pointer[ui.Context]
	wakeApply   func()
	wakePosted  bool
	wakeTimer   *time.Timer
	wakeDue     time.Time

	openMigration                func()
	restartApp                   func(restartService bool, done func(error))
	restarting                   bool
	stopServiceAndQuit           func(done func(error))
	stoppingService              bool
	appliedSerial, contentSerial uint64
	resultEpoch                  uint64

	trackPreviewHeap bool
	previewHeapDue   time.Time
	lastHistoryPaint time.Time
	history          history.Session
	changes          refresh.Inbox
	metadata         refresh.Reader
	tagIDs           []string
	delivery         delivery.Session

	catalogue map[string][]engineapi.HistorySearchCandidate

	ctx    context.Context
	cancel context.CancelFunc

	client  *api.Client
	jobs    chan func(context.Context) func()
	results chan func()

	audit         *audit.Session
	auditExporter audit.Destination

	connected, loaded, loading, busy, detailBusy bool
	// The binding tracks visible progress. The session owns read admission.
	foregroundLoading                                                bool
	loadingSince, detailLoadingSince, busySince                      time.Time
	busyNotice                                                       string
	message, readError, key, displayedKey, lastResultKind, detailKey string

	retained      *entry
	items         map[string]api.HistoryItem
	details       history.Details
	media         map[string]detailMedia
	config        settings.Session
	cloud         cloud.Session
	announcements about.Announcements
	sponsors      about.Sponsors
	updates       update.Workspace
	actions       []api.Action
	syncBackends  []api.SyncBackendInfo
	market        marketplace.Session
	pluginSession plugins.Session
	devices       devices.Session
	loginStatus   func() (bool, string)
	retryLogin    func()
}

func (l *liveState) work() {
	for {
		select {
		case <-l.ctx.Done():
			return
		case job := <-l.jobs:
			apply := job(l.ctx)
			select {
			case <-l.ctx.Done():
				return
			case l.results <- apply:
				l.wake()
			}
		}
	}
}
func (l *liveState) enqueue(job func(context.Context) func()) bool {
	return l.enqueueWithin(job, 15*time.Second)
}
func (l *liveState) enqueueWithin(job func(context.Context) func(), budget time.Duration) bool {
	wrapped := func(parent context.Context) func() {
		ctx, cancel := context.WithTimeout(parent, budget)
		defer cancel()
		return job(ctx)
	}
	if l.ctx.Err() != nil {
		return false
	}
	select {
	case l.jobs <- wrapped:
		return true
	default:
		l.message = "操作正在处理中，请稍后重试。"
		return false
	}
}
func (l *liveState) poll(d *viewState) {
	d.receiveUpdates()
	if l.audit != nil {
		l.audit.Update()
	}
	d.browseHistory(history.Reconcile)
	l.loadSidebarCounts(&d.historyView)
	l.loadDetail(&d.historyView)
	l.releasePreviewHeap()
	d.updateInvitation()
	if d.workspaceLayout != nil && d.page == "settings" && d.settings.Value == "diagnostics" && l.loaded {
		d.checkDiagnostics()
	}
	l.scheduleWake(&d.historyView)
}
func (d *historyView) liveQueryKey() string { return searchQueryKey(d.historySearchQuery()) }

func (d *historyView) unsupportedSearch() bool {
	return slices.Contains(d.search.types, "code") || slices.Contains(d.search.types, "link")
}
func (d *historyView) projectLivePeer(p desktopmodel.Peer) device {
	bindings := make([]deviceBinding, 0, len(p.Bindings))
	for _, b := range p.Bindings {
		impl := b.InstanceID
		if ch := d.syncChannelByID(b.InstanceID); ch != nil && ch.ImplementationID != "" {
			impl = ch.ImplementationID
		}
		bindings = append(bindings, deviceBinding{
			id:               b.ID,
			instanceID:       b.InstanceID,
			implementationID: impl,
			state:            b.State,
			syncEnabled:      b.SyncEnabled,
			policy:           b.Policy.Normalized(),
			connection:       string(b.Connection),
			connectionPath:   b.ConnectionPath,
			latencyMs:        b.LatencyMs,
			lastChecked:      formatLastActiveMs(b.LastCheckedMs),
			revision:         b.Revision,
			lastActive:       formatLastActiveMs(b.LastActiveMs),
			lastError:        b.LastError,
			relayRouteReady:  b.RelayRouteReady,
		})
	}
	info := p.DeviceInfo
	return device{
		id:                p.ID,
		name:              p.Name,
		userName:          p.UserName,
		reportedName:      p.ReportedName,
		icon:              deviceKindIcon(info),
		deviceInfo:        info,
		syncCompatibility: p.SyncCompatibility,
		online:            p.Connected,
		lastSeen:          formatSeen(p.LastSeen),
		fingerprint:       p.Fingerprint,
		revision:          p.Revision,
		bindings:          bindings,
	}
}

func localDeviceInfo() engineapi.DeviceInfo {
	switch runtime.GOOS {
	case "windows":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSWindows}
	case "darwin":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}
	case "linux":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux}
	default:
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindUnknown, OS: engineapi.DeviceOSUnknown}
	}
}

func deviceKindIcon(info *engineapi.DeviceInfo) desktopkit.IconName {
	if info == nil {
		return desktopkit.IconDesktop
	}
	switch engine.NormalizeDeviceInfo(*info).Kind {
	case engineapi.DeviceKindComputer:
		return desktopkit.IconDesktop
	case engineapi.DeviceKindPhone:
		return desktopkit.IconPhone
	case engineapi.DeviceKindTablet:
		return desktopkit.IconTablet
	default:
		return desktopkit.IconDevices
	}
}

func projectHistory(it api.HistoryItem) entry {
	v := projectHistoryRow(history.Row(it, engineapi.HistorySearchPreview{}))
	attachHistoryMetadata(&v, it)
	return v
}

func projectHistoryRow(it desktopmodel.HistoryRow) entry {
	kind := desktopkit.KindText
	title := "文本"
	switch it.Kind {
	case "image":
		kind = desktopkit.KindImage
		title = "图片"
	case "directory", "directory_reference":
		kind = desktopkit.KindFolder
		title = "目录快照"
		if it.Kind == "directory_reference" {
			title = "源目录引用"
		}
	case "files":
		kind = desktopkit.KindFile
		title = "文件"
	}
	v := entry{generatedTitle: true, id: it.ID, title: title, source: it.Source, date: formatDate(it.CreatedAt), size: humanBytes(it.TotalBytes), kind: kind, tags: history.VisibleTags(it.Tags), pinned: history.IsFavorite(it.Tags), createdAt: it.CreatedAt, lastUsedAt: it.LastUsedAt, sourceBackendID: it.SourceBackendID, preview: it.Preview.Text, highlights: it.Preview.Highlights}
	if v.preview != "" {
		v.title = shortText(v.preview, 90)
	}
	return v
}

func attachHistoryMetadata(v *entry, it api.HistoryItem) {
	v.syncState = it.SyncState
	v.syncBackends = it.Backends
	v.syncTargets = it.SyncTargets
	if app := it.SourceApplication; app != nil {
		v.sourceAppName, v.sourceAppID = strings.TrimSpace(app.Name), app.Identifier
		if v.sourceAppName == "" {
			v.sourceAppName = app.Identifier
		}
		if len(app.IconPNG) > 0 && sourceapp.ValidIcon(app.IconPNG) {
			v.sourceAppIcon, _ = ui.DecodeImage(app.IconPNG)
		}
	}
}
func formatDate(ms int64) string {
	t := time.UnixMilli(ms)
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !t.Before(day) {
		return "今天 " + t.Format("15:04")
	}
	if !t.Before(day.AddDate(0, 0, -1)) {
		return "昨天 " + t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}
func formatSeen(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return formatRelativeAt(time.Unix(sec, 0), time.Now())
}

func formatLastActiveMs(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return formatRelativeAt(time.UnixMilli(ms), time.Now())
}

func formatRelativeAt(t, now time.Time) string {
	t = t.In(now.Location())
	diff := now.Sub(t)
	if diff < time.Minute && diff > -time.Minute {
		return "刚刚"
	}
	if diff >= time.Minute && diff < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(diff/time.Minute))
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !t.Before(day) && !t.After(now.Add(time.Minute)) {
		return "今天 " + t.Format("15:04")
	}
	if !t.Before(day.AddDate(0, 0, -1)) && t.Before(day) {
		return "昨天 " + t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

func liveErrorMessage(err error) string {
	if errors.Is(err, history.ErrCopyUnsupported) {
		return "此设备不支持复制该内容。"
	}
	if errors.Is(err, history.ErrCopy) {
		return "复制失败，请重试。"
	}
	switch api.ReasonOf(err) {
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
	previous := l.devices.Pairing.Backend
	d.syncChannels, d.restartPending = l.devices.Pairing.SyncChannels(l.config.Current(), l.syncBackends, l.market.Installed)
	if previous != l.devices.Pairing.Backend {
		d.clearPairingQR()
	}
}

func shortText(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}

func (l *liveState) startBusy(notice string) {
	l.busy = true
	l.busySince = time.Now()
	l.busyNotice = notice
}

func (l *liveState) stopBusy() {
	l.busy = false
	l.busySince = time.Time{}
	l.busyNotice = ""
}

func (l *liveState) showBusy() bool {
	if !l.busy {
		return false
	}
	if l.busySince.IsZero() {
		return true
	}
	return time.Since(l.busySince) >= foregroundLoadingIndicatorDelay
}

// mutate queues one user intent. Writes are never automatically replayed.
func (d *historyView) mutate(fields refresh.Set, work func(context.Context) error, success string) {
	d.mutateOnSuccess(fields, work, success, nil)
}

func (d *historyView) mutateOnSuccess(fields refresh.Set, work func(context.Context) error, success string, onSuccess func()) {
	d.mutateWithResult(fields, func(ctx context.Context) func() error {
		err := work(ctx)
		return func() error { return err }
	}, success, onSuccess)
}

// Reconcile worker results on the serial owner before releasing the shared
// admission guard. A full queue never leaves an optimistic edit behind.
func (d *historyView) mutateWithResult(fields refresh.Set, work func(context.Context) func() error, success string, onSuccess func()) bool {
	l := d.live
	if l.busy {
		return false
	}
	selected := d.selected
	l.metadata.Invalidate(fields)
	if fields&refresh.History != 0 || l.history.Busy() && !l.loaded {
		l.invalidateSearch()
	}
	l.startBusy("正在处理…")
	l.message = ""
	if !l.enqueue(func(ctx context.Context) func() {
		finish := work(ctx)
		return func() {
			err := finish()
			l.stopBusy()
			d.receiveChanges(fields)
			if err != nil {
				l.message = liveErrorMessage(err)
				d.notice = "操作失败"
				d.toastError(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
			} else {
				l.message = ""
				d.notice = success
				if onSuccess != nil {
					onSuccess()
				}
			}
			if d.selected != selected {
				d.notice = ""
			}
		}
	}) {
		l.stopBusy()
		return false
	}
	l.scheduleWake(d)
	return true
}

func (d *viewState) markDockCopied(id string) {
	d.dockCopiedID = id
	now := time.Now()
	d.live.wakeMu.Lock()
	window := d.live.wakeContext.Value()
	d.live.wakeMu.Unlock()
	if window != nil {
		now = window.Now()
	}
	d.dockCopiedUntil = now.Add(1500 * time.Millisecond)
}
func (d *viewState) useEntry() {
	if d.live.busy || d.current() == nil {
		return
	}

	id := d.selected
	l := d.live
	restore := l.history.PrepareRestore(id, l.clipboardUnavailable, l.copyFallback)
	d.mutateOnSuccess(refresh.History, restore, "已复制", func() {
		d.markDockCopied(id)
	})
}
func (d *historyView) projectLiveConfig() {
	d.theme = d.live.config.Current().Config.Desktop.ColorMode
	if d.workspace != nil {
		d.workspace.syncRelayDraft()
	}
}

func (d *viewState) syncRelayDraft() {
	c := d.live.config.Current().Config
	if c.Sync.Relay.URL != d.relay.urlSynced && d.relay.urlDraft == d.relay.urlSynced {
		d.relay.urlDraft = c.Sync.Relay.URL
		d.relay.urlSynced = c.Sync.Relay.URL
		d.relay.urlErr = ""
	}
}
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
