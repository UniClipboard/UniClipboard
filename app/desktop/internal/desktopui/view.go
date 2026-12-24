// Package desktopui owns the desktop renderer and production service binding.
package desktopui

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/notifications"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	auditui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

type entry struct {
	generatedTitle                      bool
	rich                                *richtext.Document
	preview                             string
	highlights                          []engineapi.HistorySearchRange
	picture                             *historyImage
	image                               ui.ImageSource
	sourceAppName, sourceAppID          string
	sourceAppIcon                       ui.ImageSource
	sourceBackendID                     string
	syncBackends                        []localdata.HistoryBackendSync
	syncTargets                         []localdata.HistoryTargetSync
	contentError, previewError          string
	contentLost                         bool
	syncState                           string
	createdAt                           int64
	lastUsedAt                          int64
	id, title, text, source, date, size string
	kind                                desktopkit.ContentKind
	tags                                []string
	pinned                              bool
	folder                              *desktopmodel.Folder
	linkPreview                         *linkPreviewInfo
	verificationCode                    string
	colorPreview                        *builtinpreview.RGBColor
	jsonPreview                         *builtinpreview.JSONSummary
	qrPreview                           string
	videoPreview                        *builtinpreview.VideoPreview
	archivePreview                      *builtinpreview.ArchivePreview
	tablePreview                        *builtinpreview.TablePreview
	previewRevision                     uint64
}

// linkPreviewInfo holds the resolved link_preview.v1 annotation and decoded assets.
type linkPreviewInfo struct {
	siteName    string
	title       string
	description string
	canonical   string
	favicon     ui.ImageSource
	thumbnail   *historyImage
}

type deviceBinding struct {
	id               string
	instanceID       string
	implementationID string
	state            string // authorized, pending
	syncEnabled      bool
	policy           engineapi.BindingSyncPolicy
	connection       string // connected, connecting, disconnected
	connectionPath   string // direct, derp, peer_relay, unknown, ""
	latencyMs        int64
	lastChecked      string
	revision         int64
	lastActive       string
	lastError        string
	relayRouteReady  bool
}

// device holds unified live and preview display state backed by Engine device/binding facts.
type device struct {
	id                string
	name              string
	userName          string
	reportedName      string
	deviceID          string
	icon              desktopkit.IconName
	deviceInfo        *engineapi.DeviceInfo
	syncCompatibility *engineapi.SyncCompatibility
	online            bool
	lastSeen          string
	fingerprint       string
	revision          int64
	bindings          []deviceBinding
}

func (v device) displayName() string {
	if s := strings.TrimSpace(v.name); s != "" {
		return s
	}
	if s := strings.TrimSpace(v.userName); s != "" {
		return s
	}
	if s := strings.TrimSpace(v.reportedName); s != "" {
		return s
	}
	return "未命名设备"
}

type externalChannel struct {
	id               string
	name             string
	backendID        string
	enabled          bool
	autoApply        bool
	remoteRevocation bool
	revision         int64
	lastSeen         string
	lastError        string
}

type pendingDevice struct {
	snapshot    desktopmodel.DeviceReview
	review      *fingerprintPanelState
	id          string
	name        string
	via         string
	byCode      bool
	fingerprint string
	revision    int64
	icon        desktopkit.IconName
}

type deviceCandidate struct {
	id, name, introducer string
	backendID            string
	icon                 desktopkit.IconName
}

// Each opening binds its own history projections. Main-window controls
// attach workspace effects only when they exist.
type historyView struct {
	jsonDetail          jsonDetailState
	language            string
	preferredLanguages  []string
	live                *viewBinding
	toasts              desktopkit.ToastStore
	openURL             func(string) error
	copyText            func(string) error
	tags                []historyTag
	search              historySearchState
	page, theme, layout string
	nav                 desktopkit.NavState
	list                desktopkit.ListState
	isQuickPanel        bool
	entries             []entry
	syncChannels        []desktopmodel.SyncChannel
	devices             []device
	selected            string
	quickLook           bool
	notice              string
	applySelection      func(desktopmodel.HistoryPage)
}

type viewState struct {
	historyView
	settingsBinding    uint64
	workspaceLayout    *ui.Signal[workspaceLayout]
	updates            viewSignals
	colors             *boardui.ColorTheme
	toolbarLeading     func()
	toolbarTrailing    func()
	hostLeadingW       float32
	hostTrailingW      float32
	decorateRoot       func(ui.Element, float32, bool)
	windowCornerRadius func() float32
	windowFrame        *bool
	pluginSettings     builtinPluginSettings
	pluginImages       map[string]ui.ImageSource
	about              aboutState
	storage            storageSettingsState
	diagnostics        form.DiagnosticSession
	backup             backupSettingsState
	shortcuts          shortcutSettingsState
	notifications      notifications.PermissionSession
	cli                cliInstallState
	relay              relaySettingsState
	audit              *auditui.Page

	globalShortcutConflicts                                             func() []GlobalShortcutConflict
	retryGlobalShortcuts                                                func()
	extAPI                                                              externalAPISettingsState
	tagEditor                                                           tagEditorState
	actionResult                                                        actionResultState
	dismissedRestart, dismissedCfgErr, dismissedApply, dismissedPending string
	pendingCountChanged                                                 func(int)
	lastPendingCount                                                    int
	openQuickPanel                                                      func()
	saveExportFile                                                      func(title, defaultName, mime string) (string, error)
	openFile                                                            func(target, value string) error
	announcement                                                        announcementState
	lightweightClose                                                    lightweightCloseState

	stackPreview            *stackModePreviewPair
	tagManager              tagManagerState
	prevWorkspace           string
	settings, pluginsNav    desktopkit.NavState
	deviceList              desktopkit.SourceState
	expandedBindings        map[string]bool
	lanScopeReqID, lanScope string

	channels                                                                 []externalChannel
	confirm                                                                  *desktopkit.AlertDialogProps
	drawerSwitchDir                                                          int
	sidebarHidden, detailOpen, inspector, tagsOpen, filterOpen, sortMenuOpen bool
	narrowSearchOpen, wasNarrow                                              bool
	zoomStep                                                                 int
	shortcutReturnPage                                                       string
	shortcutEditor                                                           shortcutEditor
	keyboardSequence                                                         shortcutSequence
	historySendMenu, historyActionsMenu                                      bool
	dockPickerOpen                                                           bool
	lastSendTarget, dockCopiedID                                             string
	dockCopiedUntil                                                          time.Time
	compact, ultraNarrow                                                     bool
	gridSize                                                                 float64
	deviceTask, deviceTaskForID                                              string
	fieldError                                                               string
	deviceName                                                               string
	pending                                                                  []pendingDevice
	candidates                                                               []deviceCandidate
	inviteMode, connectInput, renameValue, deviceNote                        string
	compatPopoverDeviceID                                                    string
	pairingQR                                                                pairingQRCache
	renaming, deviceDetailOpen, restartPending                               bool
}

// SetPendingCountChanged registers a host callback notified whenever the number
// of pending device requests changes (used to update OS Dock/app badges).
func (s *Desktop) SetPendingCountChanged(fn func(int)) {
	s.d.pendingCountChanged = fn
	s.d.lastPendingCount = -1
}

type workspaceLayout struct {
	page        string
	compact     bool
	ultraNarrow bool
}

// Keep visit ownership at the mounted window. Prewarm and the standalone
// panel can publish data without opening an online workspace.
func (d *viewState) syncWorkspace() {
	if d.isQuickPanel || d.live == nil {
		return
	}
	d.bindAuditVisit()
	d.syncMarketplace()
	d.syncPluginDetail()
	d.reconcileOnline()
}

func (d *viewState) publishViewState() {
	if d.workspaceLayout != nil {
		d.syncWorkspace()
	}
	if d.page != "devices" && d.deviceTask == "nearby" {
		d.live.Devices.Discovery.Stop()
		d.deviceTask = ""
	}
	if d.workspaceLayout != nil {
		d.workspaceLayout.Set(workspaceLayout{d.page, d.compact, d.ultraNarrow})
	}
}

// Every entry, including a notification or shortcut, retires the old page
// before publishing its replacement. A resize never takes this path.
func (d *viewState) activateWorkspace(page string) {
	if d.page == page {
		return
	}
	d.confirm = nil
	d.notice = ""
	switch d.page {
	case "history":
		d.leaveHistory()
	case "devices":
		d.leaveDevices()
	case "plugins":
		d.leavePlugins()
	case "settings":
		d.endShortcutRecording()
	}
	d.page = page
}

func (d *viewState) setWorkspace(page string) {
	d.activateWorkspace(page)
	d.publishViewState()
}

func (d *viewState) resizeWorkspace(width, scale float32) {
	compact := width/scale < desktopkit.SidebarOverlayWidth
	ultraNarrow := width/scale < desktopkit.UltraNarrowWidth
	if d.page == "history" && (compact != d.compact || ultraNarrow != d.ultraNarrow) && d.search.wasFocused {
		d.search.restore = true
	}
	d.ultraNarrow = ultraNarrow
	if compact != d.compact {
		d.sidebarHidden, d.compact = compact, compact
	}
	d.publishViewState()
}

func (d *viewState) view() ui.Element {
	c := ui.Current()
	d.live.bindWake(d.applyLive)
	d.applyLive()
	appearanceChanged := ui.NewSignal(d.appearance())
	d.updates.appearance = appearanceChanged
	dialogs := d.updates.dialogs.Signal()
	workspace := ui.NewSignal(workspaceLayout{d.page, d.compact, d.ultraNarrow})
	d.workspaceLayout = workspace
	d.syncWorkspace()
	d.bindSettingsPages()
	ui.OnCleanup(func() {
		if d.workspaceLayout == workspace {
			d.confirm = nil
			d.workspaceLayout = nil
			d.updates.appearance = nil
			d.syncWorkspace()
		}
	})

	ui.Shortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
	return ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.DynamicOn(func() appearance {
			a := appearanceChanged.Get()
			if a.system {
				a.dark = c.Theme().Dark
			}
			return a
		}, func(theme appearance) {
			k := desktopkit.Kit{Dark: theme.dark, Colors: theme.colors}
			ui.Watch(func() float32 { return c.Size().Get().Width }, func(width, _ float32) {
				d.resizeWorkspace(width, theme.scale)
			})
			root := k.ScaledUiRoot(theme.scale, func() {
				ui.DynamicOn(workspace.Get, func(_ workspaceLayout) {
					d.renderWorkspace(k, theme.scale)
				})
				d.deviceTaskSheet(k)
				d.waylandShortcutSheet(k)
				d.backupImportDialog(k)
				ui.DynamicOn(func() *desktopkit.AlertDialogProps {
					dialogs.Get()
					return d.confirm
				}, func(request *desktopkit.AlertDialogProps) { d.confirmDialog(k, request) })
			})
			if d.decorateRoot != nil {
				d.decorateRoot(root, theme.scale, theme.dark)
			}
			if theme.system {
				light := desktopkit.Kit{Colors: theme.colors}
				dark := desktopkit.Kit{Dark: true, Colors: theme.colors}
				c.SetThemes(light.Theme(), dark.Theme())
			}
		})
	})
}

func (d *viewState) renderWorkspace(k desktopkit.Kit, scale float32) {

	d.bindWorkspaceKeys(scale)
	d.renderWorkspaceShell(k)
	d.tagSheet(k)
	d.actionResultDialog(k)
	d.aboutDialogs(k)
	d.lightweightCloseDialog(k)
	d.announcementDetailSheet(k)
	d.toasterOverlay(k)
}

func (d *viewState) bindWorkspaceKeys(scale float32) {
	c := ui.Current()
	type shortcuts struct {
		page, configRevision                                   string
		commands, settingsEscape, pluginsEscape, devicesEscape bool
	}
	ui.DynamicOn(func() shortcuts {
		d.updates.shell.Signal().Get()
		if d.confirm != nil || d.announcement.detailOpen || d.lightweightClose.open || d.deviceTask != "" ||
			d.historyOwnsKeys() || d.settingsOwnKeys() || d.page == "audit" && d.audit != nil && d.audit.DialogOpen() {
			return shortcuts{}
		}
		keys := shortcuts{
			page: d.page, commands: d.live != nil,
			settingsEscape: d.page == "settings",
			pluginsEscape:  d.page == "plugins" && !d.pluginOwnsEscape(),
			devicesEscape:  d.page == "devices",
		}
		if keys.commands {
			keys.configRevision = d.live.Settings.View().Revision
		}
		return keys
	}, func(keys shortcuts) {
		if keys.commands {
			d.bindKeyboardCommands()
		}
		if keys.settingsEscape {
			// A narrow sidebar drawer owns Escape before page navigation.
			ui.Shortcut(0, ui.KeyEscape, func() {
				if !d.compact || d.sidebarHidden {
					d.returnFromSettings()
					d.publishView()
				}
			})
		}
		if keys.pluginsEscape {
			ui.Shortcut(0, ui.KeyEscape, func() { d.escapePluginWorkspace(c) })
		}
		if keys.devicesEscape {
			ui.Shortcut(0, ui.KeyEscape, func() {
				if c.ShortcutRepeated() || d.compact && !d.sidebarHidden {
					return
				}
				d.devicesBack(c.Size().Peek().Width/scale < desktopkit.SinglePaneWidth)
				d.publishView()
			})
		}
	})
}

func (d *viewState) renderWorkspaceShell(k desktopkit.Kit) {
	leading := d.leadingToolbar()
	trailing := d.trailingToolbar()
	var ws frame.Workspace
	switch d.page {
	case "history":
		ws = d.historyWorkspace(k, leading, trailing)
	case "devices":
		ws = d.devicesWorkspace(k, leading, trailing)
	case "plugins":
		ws = d.pluginsWorkspace(k)
	case "audit":
		ws = d.audit.Workspace(k)
	case "settings":
		ws = d.settingsWorkspace(k)
	default:
		d.page = "history"
		ws = d.historyWorkspace(k, leading, trailing)
	}
	scale := zoomScale(d.zoomStep)
	ws.Props.ContentScale = scale
	if d.windowCornerRadius != nil {
		if r := d.windowCornerRadius(); r > 0 {
			ws.Props.WorkspaceCornerRadius = r / scale
		}
	}
	ws.Props.ToolbarLeadingControls = leading
	ws.Props.ToolbarTrailing = trailing
	ws.Props.HostLeadingWidth = d.hostLeadingW
	ws.Props.HostTrailingWidth = d.hostTrailingW
	ws.Props.ActivityRail = func() {
		d.renderActivityRail(k, false)
	}
	ws.Props.ActivityRailHidden = d.ultraNarrow
	ws.Props.SidebarHidden = func() bool {
		d.updates.shell.Signal().Get()
		return d.sidebarHidden
	}
	ws.Props.OnSidebarHidden = func(hidden bool) {
		d.sidebarHidden = hidden
		d.publishView()
	}
	ws.Props.SidebarOverlay = d.compact
	if ws.Props.SidebarToggleLabel == "" {
		ws.Props.SidebarToggleLabel = d.tr("切换侧栏")
	}
	ws.Props.SidebarBadge = d.workspaceSidebarBadge()
	ws.Props.SidebarHeader = d.ultraNarrowRailHeader(k)

	k.SplitView(ws.Props, ws.Body).Key("workspace-shell")
	if ws.Overlay != nil {
		ws.Overlay()
	}
}

func (d *historyView) sourceName(id string) string {
	if label := d.historyOriginLabel(id, ""); label != "" {
		return label
	}

	for _, v := range d.live.catalogue["source"] {
		if v.Value == id {
			return v.Label
		}
	}

	if id == "external" {
		return d.tr("外部来源")
	}
	for _, v := range d.devices {
		if v.id == id {
			return v.name
		}
	}
	return d.tr("已移除设备")
}

func kindName(kind desktopkit.ContentKind) string {
	return [...]string{
		desktopkit.KindText:   "文本",
		desktopkit.KindCode:   "代码",
		desktopkit.KindImage:  "图片",
		desktopkit.KindFile:   "文件",
		desktopkit.KindFolder: "文件夹",
	}[kind]
}

func (d *viewState) filtered() []entry {
	if d.unsupportedSearch() {
		return nil
	}
	return d.entries
}

func (d *historyView) current() *entry {
	for i := range d.entries {
		if d.entries[i].id == d.selected {
			return &d.entries[i]
		}
	}
	if d.live.retained != nil && d.live.retained.id == d.selected {
		return d.live.retained
	}
	return nil
}

func (d *viewState) setActiveEntry(id string) {
	d.selected = id
	if d.live != nil && !d.isQuickPanel {
		d.live.History.Select(id)
	}
}

func (d *viewState) selectEntry(id string) {
	changed := d.selected != id
	if changed {
		d.tagEditor = tagEditorState{}
	}
	d.setActiveEntry(id)
	if id == "" {
		d.list.Select()
	} else {
		d.list.Select(id)
	}
	d.notice = ""
	if changed && d.live != nil {
		d.live.wake()
	}
}

// The request itself identifies the active confirmation. A delayed dismissal or
// button from an earlier dialog cannot dismiss or execute its replacement.
func (d *viewState) ask(request desktopkit.AlertDialogProps) {
	d.confirm = &request
	d.publishView()
}

func (d *viewState) confirmDialog(k desktopkit.Kit, request *desktopkit.AlertDialogProps) {
	if request == nil {
		return
	}
	dialog := *request
	open := ui.NewSignal(true)
	dialog.Open = open
	dialog.CancelLabel = d.tr("取消")
	ui.Watch(open.Get, func(show, wasOpen bool) {
		if !show && wasOpen && d.confirm == request {
			d.confirm = nil
			d.publishView()
		}
	})
	dialog.OnConfirm = func() {
		if d.confirm != request || d.live.Context.Err() != nil {
			return
		}
		d.confirm = nil
		request.OnConfirm()
		d.publishView()
	}
	k.AlertDialog(dialog, nil)
}
