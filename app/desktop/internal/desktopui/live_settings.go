package desktopui

import (
	"context"
	"fmt"
	"iter"
	"runtime"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/wayland"
	settingsui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/settings"
)

func (d *viewState) bindSettingsSessions() {
	l := d.live
	d.nativeSettings.CaretPosition = runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	d.settings = settingsui.New(settingsui.Sessions{
		Policy: l.Settings, Cloud: &l.Cloud, Sponsors: &l.Sponsors, Updates: &l.Updates,
		Storage: l.Storage, CLI: l.CLI, Permission: l.ShortcutPermission, Notifications: l.Notifications,
		Diagnostics: l.Diagnostics, External: l.External,
	}, settingsui.Host{
		Native: &d.nativeSettings, Context: l.Context, Post: l.Events.Post, Enqueue: l.Enqueue, EnqueueWithin: l.EnqueueWithin,
		Active:  func() bool { return d.page == "settings" },
		Mounted: func() bool { return d.workspaceLayout != nil && d.page == "settings" },
		Loaded:  func() bool { return l.Browse.Loaded }, Busy: func() bool { return l.Busy }, ShowBusy: l.ShowBusy,
		ScheduleWake: l.Schedule, Publish: d.publishView,
		CollapseSidebar: func() {
			if d.compact {
				d.sidebarHidden = true
			}
		},
		ReadDialogs: func() uint64 { return d.updates.dialogs.Signal().Get() },
		Edit:        d.editSettingsThen, Confirm: d.ask, DismissConfirmation: func() { d.confirm = nil }, ClearHistory: d.clearAllHistory,
		ErrorMessage: l.ErrorMessage, Reason: l.Reason, ReportConflict: func(text string) { l.Message = text },
		Peers: l.Devices.Peers, Tags: d.settingsTags, TagLabel: d.live.Browse.TagLabel, Translate: d.tr,
		Language: d.live.Browse.CurrentLanguage, UpdateChannel: d.currentUpdateChannel, Version: d.versionParts, Toasts: &d.live.Toasts,
		OpenExternal: d.live.Browse.OpenExternalURL, Copy: func(text string) bool { return d.live.Browse.CopyText != nil && d.live.Browse.CopyText(text) == nil },
		CopyPreview:  d.live.Browse.CopyPreviewText,
		FramePending: func(system bool) bool { return d.windowFrame != nil && *d.windowFrame != system },
		CanStop:      func() bool { return l.stopServiceAndQuit != nil }, Stopping: func() bool { return l.stoppingService }, Stop: d.requestStopServiceAndQuit,
		ClipboardUnavailable: func() bool { return l.clipboardUnavailable != nil && l.clipboardUnavailable() },
	})
}

func (d *viewState) settingsTags() iter.Seq2[string, desktopkit.TagColor] {
	return func(yield func(string, desktopkit.TagColor) bool) {
		for _, tag := range d.live.Browse.Tags {
			if !yield(tag.ID, tag.Color) {
				return
			}
		}
	}
}

func (d *viewState) openSettingsSection(section string) {
	d.activateWorkspace("settings")
	d.settings.Select(section)
	d.publishView()
}

// SetExternalShortcut supplies the current conflicts and the explicit retry action.
func (s *Desktop) SetExternalShortcut(conflicts func() []desktopmodel.ShortcutConflict, retry func()) {
	s.d.nativeSettings.Conflicts = conflicts
	s.d.nativeSettings.RetryShortcuts = retry
}

// SetWaylandExport attaches the Linux host to the shortcut page.
func (s *Desktop) SetWaylandExport(sync wayland.Sync) {
	s.d.settings.SetWaylandExport(sync)
}

// SetShortcutPermissionActions binds the installed executable's permission
// status and explicit settings action. Call on the view thread. Callbacks run
// on independent workers and must not mutate view state. A read returns one of
// granted, denied, unknown or unsupported. Neither callback requests a grant.
func (s *Desktop) SetShortcutPermissionActions(read func(context.Context) (string, error), open func(context.Context) error) {
	s.d.live.ShortcutPermission.Configure(read, open)
}

// RefreshShortcutPermission schedules a passive re-read of the native
// permission status on the view thread. Safe to call from any goroutine.
func (s *Desktop) RefreshShortcutPermission() {
	l := s.d.live
	if l == nil || l.Context.Err() != nil {
		return
	}
	l.Events.TryPost(s.d.settings.RefreshPermission)
}

// SetOpenExternal overrides how external links are opened.
func (s *Desktop) SetOpenExternal(open func(string) error) {
	s.d.live.Browse.OpenURL = open
}

// SetStorageDirectoryOpener binds the host-owned profile directory action.
// Configure the callback on the view thread; it runs on the existing I/O worker.
func (s *Desktop) SetStorageDirectoryOpener(open func() error) {
	s.d.live.Storage.OpenDirectory = open
}

// SetReceiveDirectoryPicker binds the host-owned folder picker. An empty path
// with no error means the user canceled.
func (s *Desktop) SetReceiveDirectoryPicker(pick func(title, start string) (string, error)) {
	s.d.live.Storage.PickDirectory = pick
}

// SetNotificationActions binds host-owned passive notification status reading,
// opening OS notification settings, and sending an explicit test notification.
// Call on the view thread. Callbacks run on independent workers.
func (s *Desktop) SetNotificationActions(
	read func(context.Context) (string, error),
	open func(context.Context) error,
	sendTest func(context.Context) error,
) {
	s.d.live.Notifications.Configure(notifications.PermissionActions{Read: read, Open: open, SendTest: sendTest})
	s.d.settings.Rebind("notifications")
}

// SetCLIInstallActions binds host-owned user-bin CLI inspection, installation,
// and removal. Call on the view thread. Callbacks run on independent workers.
func (s *Desktop) SetCLIInstallActions(read, install, remove commands.Action) {
	s.d.settings.ConfigureCLI(read, install, remove)
}

// SetDiagnosticsActions binds Desktop-owned native dialogs and file actions.
// Both callbacks run on a worker and must not access view state. An empty export
// path means cancellation. The host selects the private installation/profile.
func (s *Desktop) SetDiagnosticsActions(export func(context.Context) (string, error), openLogs func(context.Context) error) {
	s.d.live.Diagnostics.Export = export
	s.d.live.Diagnostics.OpenLogs = openLogs
}

// SetBackupActions binds native file panels. Callbacks run outside the shared
// service job queue. Nil data/path denotes cancellation rather than success.
func (s *Desktop) SetBackupActions(export func(context.Context, []byte) (string, error), read func(context.Context) ([]byte, error)) {
	s.d.nativeSettings.ExportBackup = export
	s.d.nativeSettings.ReadBackup = read
}

// SetLANAddressLookup binds a host-owned lookup. It runs only for LAN listeners.
func (s *Desktop) SetLANAddressLookup(lookup func() string) {
	s.d.nativeSettings.LookupLAN = lookup
}

func (d *viewState) requestRestart(restartService bool) {
	if d.live.restartApp == nil || d.live.restarting {
		return
	}
	defer d.publishView()
	l := d.live
	l.restarting = true
	l.Message = ""
	d.toastDismiss(toastIDRestartError)
	l.restartApp(restartService, func(err error) {
		l.Events.Post(func() {
			l.restarting = false
			if err != nil {
				l.Message = "无法重启应用。请手动退出并重新启动桌面端。"
				d.live.ToastError(d.tr(l.Message), desktopkit.ToastOptions{ID: toastIDRestartError})
			}
		})
	})
}

func (d *viewState) requestStopServiceAndQuit() {
	if d.live.stopServiceAndQuit == nil || d.live.stoppingService {
		return
	}
	l := d.live
	l.stoppingService = true
	l.stopServiceAndQuit(func(err error) {
		l.Events.Post(func() {
			l.stoppingService = false
			if err != nil {
				d.live.ToastError(d.tr("无法停止后台服务，请重试或运行 unic daemon stop。"))
			}
		})
	})
}

func (d *viewState) clearAllHistory(failedRead func()) {
	l := d.live
	if l == nil || l.Busy {
		return
	}
	if l.Storage.Clear(l.EnqueueWithin, l.Browse.History, failedRead, func(deleted, total int, failed bool) {
		l.StopBusy()
		switch {
		case failed && total > 0:
			d.live.ToastError(fmt.Sprintf(d.tr("清空历史失败。已处理 %d/%d 条，请重试。"), deleted, total), desktopkit.ToastOptions{ID: "history-clear"})
		case failed:
			d.live.ToastError(d.tr("无法清空历史。请重试。"), desktopkit.ToastOptions{ID: "history-clear"})
		case total == 0:
			d.toastInfo(d.tr("没有可清空的历史记录。"), desktopkit.ToastOptions{ID: "history-clear"})
		default:
			d.live.ToastSuccess(fmt.Sprintf(d.tr("已删除 %d 条历史记录。"), deleted), desktopkit.ToastOptions{ID: "history-clear"})
		}
	}) {
		l.StartBusy("正在处理…")
	}
}
