// Package desktopui owns the desktop renderer and production service binding.
package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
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
	syncBackends                        []api.HistoryBackendSync
	syncTargets                         []api.HistoryTargetSync
	contentError, previewError          string
	contentLost, contentBusy            bool
	syncState                           string
	lastSeenAt                          int64
	lastUsedAt                          int64
	id, title, text, source, date, size string
	kind                                desktopkit.ContentKind
	tags                                []string
	pinned                              bool
	folder                              *folderInfo
	linkPreview                         *linkPreviewInfo
	verificationCandidate               builtinpreview.VerificationCodeRange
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

// folderInfo is the display model of a folder entry. Rows exist only for snapshots.
type folderInfo struct {
	names     []string
	reference bool
	files     int
	dirs      int
	bytes     int64
	rows      []folderRow
	truncated bool
	listError bool // the live folder could not be read
}
type folderRow struct {
	depth int
	name  string
	dir   bool
	size  int64
}

func humanBytes(n int64) string {
	const u = "KMGT"
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n)/1024, 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %cB", f, u[i])
}

type syncChannel struct {
	id               string
	implementationID string
	transportKind    string
	state            string // running, restarting, unavailable, suspended, disabled
	pairing          bool
	externalChannels bool
	restart          bool
	policy           string
	noText           bool
	noImages         bool
	noFiles          bool
	autoFileMaxBytes int64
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
	lanRearmID        string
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

type pendingPath struct {
	id         string
	instanceID string
	state      string
	revision   int64
}

type pendingDevice struct {
	review      *fingerprintPanelState
	id          string
	name        string
	via         string
	byCode      bool
	fingerprint string
	revision    int64
	icon        desktopkit.IconName
	paths       []pendingPath
}

type deviceCandidate struct {
	id, name    string
	introducers []string
	backendID   string
	icon        desktopkit.IconName
}

// The same candidate can arrive via several sync instances. Keep its route
// with the selection so joining uses the instance the user inspected.
func (c deviceCandidate) selectionID() string {
	return "candidate:" + c.id + "\x00" + c.backendID
}

type viewState struct {
	mapArt             deviceMapArtState
	mapPolicy          deviceMapPolicyState
	deviceMap          deviceMapState
	workspaceLayout    *ui.Signal[workspaceLayout]
	revision           *ui.Signal[uint64]
	jsonDetail         jsonDetailState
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
	diagnostics        diagnosticsState
	backup             backupSettingsState
	shortcuts          shortcutSettingsState
	notifications      notificationSettingsState
	cli                cliInstallState
	cloud              cloudAccountState
	relay              relaySettingsState
	audit              *auditWorkspaceState

	language                                                            string
	preferredLanguages                                                  []string
	globalShortcutConflicts                                             func() []GlobalShortcutConflict
	retryGlobalShortcuts                                                func()
	live                                                                *liveState
	extAPI                                                              externalAPISettingsState
	tagEditor                                                           tagEditorState
	actionResult                                                        actionResultState
	toasts                                                              desktopkit.ToastStore
	dismissedRestart, dismissedCfgErr, dismissedApply, dismissedPending string
	pendingCountChanged                                                 func(int)
	lastPendingCount                                                    int
	openURL                                                             func(string) error
	copyText                                                            func(string) error
	openQuickPanel                                                      func()
	saveExportFile                                                      func(title, defaultName, mime string) (string, error)
	revealFile                                                          func(string) error
	announcement                                                        announcementState
	lightweightClose                                                    lightweightCloseState

	stackPreview                                                                        *stackModePreviewPair
	tags                                                                                []historyTag
	tagManager                                                                          tagManagerState
	search                                                                              historySearchState
	page, prevWorkspace, theme, layout                                                  string
	nav, settings, pluginsNav                                                           desktopkit.NavState
	list                                                                                desktopkit.ListState
	isQuickPanel                                                                        bool
	deviceList                                                                          desktopkit.SourceState
	entries                                                                             []entry
	syncChannels                                                                        []syncChannel
	devices                                                                             []device
	expandedBindings                                                                    map[string]bool
	expandedMapFingerprint                                                              string
	lanScopeReqID, lanScope                                                             string
	refreshingDevices                                                                   bool
	refreshingDeviceID                                                                  string
	channels                                                                            []externalChannel
	selected                                                                            string
	confirmEntries                                                                      []string
	drawerSwitchDir                                                                     int
	sidebarHidden, detailOpen, inspector, tagsOpen, quickLook, filterOpen, sortMenuOpen bool
	narrowSearchOpen, wasNarrow                                                         bool
	zoomStep                                                                            int
	shortcutReturnPage                                                                  string
	shortcutEditor                                                                      shortcutEditor
	keyboardSequence                                                                    shortcutSequence
	historySendMenu, historyActionsMenu                                                 bool
	dockPickerOpen                                                                      bool
	lastSendTarget, dockCopiedID                                                        string
	dockCopiedUntil                                                                     time.Time
	compact, ultraNarrow                                                                bool
	gridSize                                                                            float64
	deviceTask, deviceTaskForID                                                         string
	fieldError, notice, confirm, confirmDesc, confirmLabel, confirmID                   string
	deviceName                                                                          string
	pending                                                                             []pendingDevice
	candidates                                                                          []deviceCandidate
	inviteCode, inviteMode, connectInput, renameValue, deviceNote                       string
	compatPopoverDeviceID                                                               string
	pairingQR                                                                           pairingQRCache
	nearby                                                                              nearbyPairingState
	renaming, restartPending                                                            bool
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

func (d *viewState) publishViewState() {
	if d.page != "devices" && d.deviceTask == "nearby" {
		d.stopNearby()
		d.deviceTask = ""
	}
	if d.workspaceLayout != nil {
		// Rebuilding the sidebar on resize keeps the current filter.
		if d.page != "devices" && d.deviceMap.query != nil && d.workspaceLayout.Peek().page == "devices" {
			d.deviceMap.query.Set("")
		}
		d.workspaceLayout.Set(workspaceLayout{d.page, d.compact, d.ultraNarrow})
	}
}

func (d *viewState) setWorkspace(page string) {
	if page == "devices" {
		d.setMapSelection(deviceMapOverview)
	}
	d.page = page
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
	revision := d.viewRevision()
	workspace := ui.NewSignal(workspaceLayout{d.page, d.compact, d.ultraNarrow})
	d.workspaceLayout = workspace
	ui.OnCleanup(func() {
		if d.workspaceLayout == workspace {
			d.workspaceLayout = nil
		}
	})

	type appearance struct {
		system   bool
		dark     bool
		language string
		colors   *boardui.ColorTheme
		scale    float32
	}
	ui.Shortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
	window := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
	kit := desktopkit.For(false).WithScrollbarInput(window)
	return window.Children(func() {
		ui.DynamicOn(func() appearance {
			revision.Get()
			dark := c.Theme().Dark
			system := d.theme == "system"
			if !system {
				dark = d.theme == "dark"
			}
			return appearance{system, dark, d.currentLanguage(), d.colors, zoomScale(d.zoomStep)}
		}, func(theme appearance) {
			k := kit
			k.Dark, k.Colors = theme.dark, theme.colors
			ui.Watch(func() float32 { return c.Size().Get().Width }, func(width, _ float32) {
				d.resizeWorkspace(width, theme.scale)
			})
			root := k.ScaledUiRoot(theme.scale, func() {
				rail := desktopkit.NewRailPosition()
				previous := workspace.Peek().page
				ui.DynamicOn(workspace.Get, func(current workspaceLayout) {
					enter := previous != current.page
					previous = current.page
					d.renderWorkspace(k, rail, enter)
				})
				d.deviceTaskSheet(k)
				d.mapBatchSheet(k)
				d.mapAppearanceSheet(k)
				d.waylandShortcutSheet(k)
				d.backupImportDialog(k)
				type confirmation struct{ title, description, label, id string }
				ui.DynamicOn(func() confirmation {
					revision.Get()
					return confirmation{d.confirm, d.confirmDesc, d.confirmLabel, d.confirmID}
				}, func(_ confirmation) { d.confirmDialog(k) })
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

func (d *viewState) renderWorkspace(k desktopkit.Kit, rail *ui.Animated, enter bool) {

	d.bindWorkspaceKeys()
	d.renderWorkspaceShell(k, rail, enter)
	d.tagSheet(k)
	d.actionResultDialog(k)
	d.aboutDialogs(k)
	d.lightweightCloseDialog(k)
	d.announcementDetailSheet(k)
	d.toasterOverlay(k)
}

func (d *viewState) bindWorkspaceKeys() {
	c := ui.Current()
	type shortcuts struct {
		page, configRevision                                   string
		commands, settingsEscape, pluginsEscape, devicesEscape bool
	}
	ui.DynamicOn(func() shortcuts {
		d.viewRevision().Get()
		if d.quickLook || d.tagsOpen || d.tagEditor.open || d.actionResult.open || d.announcement.detailOpen || d.deviceTask != "" || d.confirm != "" ||
			d.mapPolicy.batch != nil || d.mapArt.target != "" ||
			d.about.alphaWarningOpen || d.about.manualUpdateOpen || d.backup.confirmOpen || (d.audit != nil && d.audit.management.dialogOpen()) || d.lightweightClose.open {
			return shortcuts{}
		}
		editing := d.page == "settings" && d.shortcutEditor.id != ""
		keys := shortcuts{
			page:           d.page,
			commands:       d.live != nil && !editing,
			settingsEscape: d.page == "settings" && !editing,
			pluginsEscape:  d.page == "plugins" && !d.pluginSettings.manualOpen && !d.pluginSettings.uninstallOpen && !d.pluginSettings.rollbackOpen,
			devicesEscape:  d.page == "devices",
		}
		if keys.commands {
			keys.configRevision = d.live.config.Revision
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
				d.devicesBack()
				d.publishView()
			})
		}
	})
}

func (d *viewState) escapePluginWorkspace(c *ui.Context) {
	if c.ShortcutRepeated() || d.compact && !d.sidebarHidden {
		return
	}
	defer d.publishView()
	p := &d.pluginSettings
	if p.id != "" {
		p.id = ""
		p.form = nil
		p.channelPair = weTypePairing{}
		p.marketDetailOpen = false
		return
	}
	if p.showingMarketplace() && p.marketDetailOpen {
		p.marketDetailOpen = false
		return
	}
	d.returnToHistory()
}

type workspaceView struct {
	props   desktopkit.SplitViewProps
	body    func()
	overlay func()
}

func (d *viewState) renderWorkspaceShell(k desktopkit.Kit, rail *ui.Animated, enter bool) {
	if d.page != "plugins" {
		d.leaveMarketplace()
	}
	leading := d.leadingToolbar()
	trailing := d.trailingToolbar()
	var ws workspaceView
	switch d.page {
	case "history":
		ws = d.historyWorkspace(k, leading, trailing)
	case "devices":
		ws = d.devicesWorkspace(k)
	case "plugins":
		ws = d.pluginsWorkspace(k)
	case "audit":
		ws = d.auditWorkspace(k)
	case "settings":
		ws = d.settingsWorkspace(k)
	default:
		d.page = "history"
		ws = d.historyWorkspace(k, leading, trailing)
	}
	scale := zoomScale(d.zoomStep)
	ws.props.ContentScale = scale
	if d.windowCornerRadius != nil {
		if r := d.windowCornerRadius(); r > 0 {
			ws.props.WorkspaceCornerRadius = r / scale
		}
	}
	ws.props.ToolbarLeadingControls = leading
	ws.props.ToolbarTrailing = trailing
	ws.props.HostLeadingWidth = d.hostLeadingW
	ws.props.HostTrailingWidth = d.hostTrailingW
	ws.props.EnterWorkspace = enter
	ws.props.ActivityRail = func() {
		d.renderActivityRail(k, false, rail)
	}
	ws.props.ActivityRailHidden = d.ultraNarrow
	ws.props.SidebarHidden = func() bool {
		d.viewRevision().Get()
		return d.sidebarHidden
	}
	ws.props.OnSidebarHidden = func(hidden bool) {
		d.sidebarHidden = hidden
		d.publishView()
	}
	ws.props.SidebarOverlay = d.compact
	if ws.props.SidebarToggleLabel == "" {
		ws.props.SidebarToggleLabel = d.tr("切换侧栏")
	}
	ws.props.SidebarBadge = d.workspaceSidebarBadge()
	ws.props.SidebarHeader = d.ultraNarrowRailHeader(k)

	k.SplitView(ws.props, ws.body).Key("workspace-shell")
	if ws.overlay != nil {
		ws.overlay()
	}
}

func (d *viewState) sourceName(id string) string {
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

func (d *viewState) current() *entry {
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

func (d *viewState) selectEntry(id string) {
	changed := d.selected != id
	if changed {
		d.tagEditor = tagEditorState{}
	}
	d.selected = id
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

func (d *viewState) requestEntryDelete(id string) {
	if d.list.Has(id) {
		d.requestDelete(d.list.Selection())
		return
	}
	d.requestDelete([]string{id})
}

func (d *viewState) requestDelete(ids []string) {
	if len(ids) == 0 {
		return
	}
	d.confirm, d.confirmID = fmt.Sprintf(d.tr("删除 %d 条历史？"), len(ids)), ""
	d.confirmEntries = slices.Clone(ids)
	d.publishView()
}

func (d *viewState) confirmDialog(k desktopkit.Kit) {
	if d.confirm == "" {
		return
	}
	open := ui.NewSignal(true)
	desc := d.confirmDesc
	if desc == "" {
		desc = d.tr("删除历史记录及应用管理的内容。此操作无法撤销。")

		if strings.HasPrefix(d.confirmID, "device:") {
			desc = d.tr("将撤销此设备的信任并移除全部同步路径。对方需要重新配对并批准。已同步到对方的内容无法撤回。")
		}
	}
	confirmLabel := d.confirmLabel
	if confirmLabel == "" {
		confirmLabel = d.tr("移除")
	}
	ui.Watch(open.Get, func(show, wasOpen bool) {
		if !show && wasOpen {
			d.confirm, d.confirmDesc, d.confirmLabel, d.confirmID = "", "", "", ""
			d.confirmEntries = nil
			d.publishView()
		}
	})
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open: open, Title: d.confirm, Description: desc, ConfirmLabel: confirmLabel,
		CancelLabel: d.tr("取消"), Destructive: true, OnConfirm: d.applyConfirmation,
	}, nil)

}

func (d *viewState) applyConfirmation() {
	switch {
	case d.confirmID == "history:clear-all":
		d.clearAllHistory()
	case strings.HasPrefix(d.confirmID, "device:"):
		id := strings.TrimPrefix(d.confirmID, "device:")
		client := d.live.client
		rev := int64(0)
		if peer, ok := d.live.peers[id]; ok {
			rev = peer.Revision
		} else if dev := d.deviceByID(id); dev != nil {
			rev = dev.revision
		}
		d.mutate(func(ctx context.Context) error {
			if rev > 0 {
				return client.UnpairAt(ctx, id, rev)
			}
			return client.Unpair(ctx, id)
		}, "设备已移除")
	case strings.HasPrefix(d.confirmID, "binding:"):
		rest := strings.TrimPrefix(d.confirmID, "binding:")
		devID, bindID, _ := strings.Cut(rest, ":")
		var rev int64
		if dev := d.deviceByID(devID); dev != nil {
			for _, b := range dev.bindings {
				if b.id == bindID {
					rev = b.revision
					break
				}
			}
		}
		client := d.live.client
		d.mutate(func(ctx context.Context) error { return client.RemoveBinding(ctx, bindID, rev) }, "同步路径已移除")
	case strings.HasPrefix(d.confirmID, "channel:"):
		id := strings.TrimPrefix(d.confirmID, "channel:")
		var rev int64
		if ch := d.channelByID(id); ch != nil {
			rev = ch.revision
		}
		client := d.live.client
		d.mutate(func(ctx context.Context) error { return client.RemoveChannel(ctx, id, rev) }, "外部渠道已移除")
	default:
		ids := d.confirmEntries
		d.deleteLiveEntries(ids, func() {
			if slices.Contains(ids, d.selected) {
				d.live.deletedHistorySelectionID = d.selected
			}
		})
	}
}

// Keep refresh commands at a fixed size while the busy icon changes.
func (d *viewState) refreshToolbarButton(k desktopkit.Kit, key, label string, state func() (bool, bool), refresh func()) {
	c := ui.Current()
	left, right := d.hostLeadingW, d.hostTrailingW
	if left <= 0 && d.toolbarLeading != nil {
		left = 144
	}
	if right <= 0 && d.toolbarTrailing != nil {
		right = 144
	}
	type presentation struct{ busy, disabled, compact bool }
	ui.DynamicOn(func() presentation {
		d.viewRevision().Get()
		busy, disabled := state()
		return presentation{busy, disabled, desktopkit.ToolbarLayoutWithHost(c, zoomScale(d.zoomStep), 0, left, right).Compact}
	}, func(p presentation) {
		text := label
		if p.compact {
			text = ""
		}
		k.ToolbarQuietButton(text, desktopkit.ToolbarQuietButtonProps{Icon: desktopkit.IconRetry, Label: label, Busy: p.busy, Disabled: p.disabled}).Key(key).OnClick(refresh)
	})
}
