// Package desktopui owns the desktop renderer and production service binding.
package desktopui

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	auditui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	deviceui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	pluginui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/plugins"
	settingsui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
)

type viewState struct {
	live               *viewBinding
	page, theme        string
	list               desktopkit.ListState
	quickLook          bool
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
	plugins            *pluginui.Page
	audit              *auditui.Page

	tagEditor                                                           tagEditorState
	actionResult                                                        actionResultState
	dismissedRestart, dismissedCfgErr, dismissedApply, dismissedPending string
	pendingCountChanged                                                 func(int)
	lastPendingCount                                                    int
	saveExportFile                                                      func(title, defaultName, mime string) (string, error)
	openFile                                                            func(target, value string) error
	announcement                                                        announcementState
	lightweightClose                                                    lightweightCloseState

	tagManager           tagManagerState
	prevWorkspace        string
	settings             *settingsui.Page
	nativeSettings       settingsui.Native
	version, buildNumber string

	peers *deviceui.Page

	confirm                                                                  *desktopkit.AlertDialogProps
	drawerSwitchDir                                                          int
	sidebarHidden, detailOpen, inspector, tagsOpen, filterOpen, sortMenuOpen bool
	narrowSearchOpen, wasNarrow                                              bool
	zoomStep                                                                 int
	shortcutReturnPage                                                       string
	keyboardSequence                                                         shortcutkey.Sequence
	historySendMenu, historyActionsMenu                                      bool
	dockPickerOpen                                                           bool
	lastSendTarget, dockCopiedID                                             string
	dockCopiedUntil                                                          time.Time
	compact, ultraNarrow                                                     bool
	gridSize                                                                 float64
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
	if d.live == nil {
		return
	}
	d.bindAuditVisit()
	d.plugins.Sync(d.workspaceLayout != nil && d.page == "plugins", d.live.Browse.History.ServiceID())
	d.reconcileOnline()
}

func (d *viewState) publishViewState() {
	if d.workspaceLayout != nil {
		d.syncWorkspace()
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
	d.live.Notice = ""
	switch d.page {
	case "history":
		d.leaveHistory()
	case "devices":
		d.peers.Leave()
	case "plugins":
		d.plugins.Leave()
	case "settings":
		d.settings.Leave()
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
	if d.page == "history" && (compact != d.compact || ultraNarrow != d.ultraNarrow) && d.live.Browse.Search.WasFocused {
		d.live.Browse.Search.Restore = true
	}
	d.ultraNarrow = ultraNarrow
	if compact != d.compact {
		d.sidebarHidden, d.compact = compact, compact
	}
	d.publishViewState()
}

func (d *viewState) view() ui.Element {
	c := ui.Current()
	d.live.Owner.Bind(d.applyLive)
	d.applyLive()
	appearanceChanged := ui.NewSignal(d.appearance())
	d.updates.appearance = appearanceChanged
	dialogs := d.updates.dialogs.Signal()
	workspace := ui.NewSignal(workspaceLayout{d.page, d.compact, d.ultraNarrow})
	d.workspaceLayout = workspace
	d.syncWorkspace()
	d.settings.BindVisits(func() bool { return workspace.Get().page == "settings" })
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
				d.peers.Sheet(k)
				d.settings.Dialogs(k)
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
	d.settings.AboutDialogs(k)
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
		if d.confirm != nil || d.announcement.detailOpen || d.lightweightClose.open || d.peers.SheetOpen() ||
			d.historyOwnsKeys() || d.settings.OwnsKeys() || d.page == "audit" && d.audit != nil && d.audit.DialogOpen() {
			return shortcuts{}
		}
		keys := shortcuts{
			page: d.page, commands: d.live != nil,
			settingsEscape: d.page == "settings",
			pluginsEscape:  d.page == "plugins" && !d.plugins.DialogOpen(),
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
			ui.Shortcut(0, ui.KeyEscape, func() {
				if !c.ShortcutRepeated() && (!d.compact || d.sidebarHidden) {
					d.plugins.Escape()
				}
			})
		}
		if keys.devicesEscape {
			ui.Shortcut(0, ui.KeyEscape, func() {
				if c.ShortcutRepeated() || d.compact && !d.sidebarHidden {
					return
				}
				d.peers.Back(c.Size().Peek().Width/scale < desktopkit.SinglePaneWidth)
				d.publishView()
			})
		}
	})
}

func (d *viewState) pageLayout(leading, trailing func()) frame.Layout {
	return frame.Layout{Scale: desktopkit.ZoomScale(d.zoomStep), LeadingWidth: d.hostLeadingW, TrailingWidth: d.hostTrailingW,
		Leading: leading != nil, Trailing: trailing != nil, Compact: d.compact, UltraNarrow: d.ultraNarrow,
		SidebarHidden: func() bool { return d.sidebarHidden }}
}

func (d *viewState) renderWorkspaceShell(k desktopkit.Kit) {
	leading := d.leadingToolbar()
	trailing := d.trailingToolbar()
	var ws frame.Workspace
	switch d.page {
	case "history":
		ws = d.historyWorkspace(k, leading, trailing)
	case "devices":
		ws = d.peers.Workspace(k, d.pageLayout(leading, trailing))
	case "plugins":
		ws = d.plugins.Workspace(k)
	case "audit":
		ws = d.audit.Workspace(k)
	case "settings":
		ws = d.settings.Workspace(k)
	default:
		d.page = "history"
		ws = d.historyWorkspace(k, leading, trailing)
	}
	scale := desktopkit.ZoomScale(d.zoomStep)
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

func kindName(kind desktopkit.ContentKind) string {
	return [...]string{
		desktopkit.KindText:   "文本",
		desktopkit.KindCode:   "代码",
		desktopkit.KindImage:  "图片",
		desktopkit.KindFile:   "文件",
		desktopkit.KindFolder: "文件夹",
	}[kind]
}

func (d *viewState) filtered() []browse.Entry {
	if d.live.Browse.UnsupportedSearch() {
		return nil
	}
	return d.live.Browse.Rows
}

func (d *viewState) setActiveEntry(id string) {
	d.live.Browse.Selected = id
	if d.live != nil {
		d.live.Browse.History.Select(id)
	}
}

func (d *viewState) selectEntry(id string) {
	changed := d.live.Browse.Selected != id
	if changed {
		d.tagEditor = tagEditorState{}
	}
	d.setActiveEntry(id)
	if id == "" {
		d.list.Select()
	} else {
		d.list.Select(id)
	}
	d.live.Notice = ""
	if changed && d.live != nil {
		d.live.Owner.Post()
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

var (
	secondary = desktopkit.TextProps{Tone: desktopkit.ToneSecondary}
	footnote  = desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}
)
