package desktopui

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	deviceui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/devices"
)

const deviceFields = refresh.Devices | refresh.Candidates

func (d *viewState) bindDevices() {
	l := d.live
	d.peers = deviceui.New(&l.Devices, deviceui.Host{
		Translate: d.tr, ChannelName: d.channelDisplayName, Language: d.currentLanguage,
		Active: func() bool { return d.page == "devices" }, Loaded: func() bool { return l.loaded },
		Busy: func() bool { return l.busy }, ShowBusy: l.showBusy,
		PluginImage: d.plugins.SyncImage,
		Publish:     d.publishView, ResetKeys: func() { d.keyboardSequence = shortcutSequence{} }, Back: d.returnToHistory,
		CollapseSidebar: func() {
			if d.compact {
				d.sidebarHidden = true
			}
		},
		OpenPlugin: d.openPluginSettings, OpenSync: func() { d.visitSettings("sync") }, CheckUpdate: d.openLocalUpdateCheck,
		Sync:       func() *form.Sync { return &l.Settings.View().Config.Sync },
		EnableSync: d.enableLiveGlobalSync, RenameLocal: func(value string) { d.editSettings(l.Settings.DeviceName(value)) },
		Confirm: d.ask, Copy: func(value string) bool {
			if d.copyText == nil || d.copyText(value) != nil {
				d.toastError(d.tr("复制失败"))
				return false
			}
			return true
		},
		ShowSuccess: func(notice, id string) {
			if id == "" {
				id = toastIDLiveMessage
			}
			d.toastSuccess(notice, desktopkit.ToastOptions{ID: id})
		}, ErrorMessage: l.errorMessage,
		Write: func(w devices.Write, notice string, update func(error)) bool {
			return d.writeDevice(deviceFields, w, notice, update)
		},
		Invite: func(w devices.Write, notice string, update func(error)) bool {
			return d.writeDevice(refresh.Devices, w, notice, update)
		},
		IgnoreCandidate: func(id string) { d.mutate(refresh.Candidates, l.Devices.IgnoreCandidate(id), "已忽略") },
		Refresh:         d.refreshLiveDevices, Enqueue: l.enqueue, Wake: l.wake, StartNearby: d.startNearby,
		SourcesChanged: func() { d.projectDevices() },
	})
}

func (d *viewState) openPendingDevice(id string) {
	d.confirm = nil
	d.activateWorkspace("devices")
	d.nav.Value = "all"
	d.peers.OpenPending(id)
}

func (d *viewState) applyWorkspaceDevices(joined string) {
	if d.deviceName == "" || len(d.devices) > 0 && d.deviceName == d.devices[0].name {
		d.deviceName = d.live.Devices.LocalName
	}
	d.projectDevices()
	d.peers.Observe(joined)
}

// The shared queue admits every Desktop mutation. Resolve the feature's
// result and update the affected controls before releasing the busy guard.
func (d *viewState) writeDevice(fields refresh.Set, write devices.Write, notice string, update func(error)) bool {
	run := d.live.Devices.Begin(write)
	if run == nil {
		return false
	}
	if d.mutateWithResult(fields, func(ctx context.Context) func() error {
		finish := run(ctx)
		return func() error {
			err := finish()
			if update != nil {
				update(err)
			}
			return err
		}
	}, notice, nil) {
		return true
	}
	write.Cancel()
	return false
}

func (d *viewState) refreshLiveDevices(id string) {
	l := d.live
	if l.busy || l.Devices.Refreshing {
		return
	}
	l.message = ""
	l.Devices.Refresh(l.Context, id, l.Events.Post, func(err error) {
		if err != nil {
			l.message = "无法刷新连接状态，请重试。"
			d.toastWarning(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
		}
		l.Events.Request(deviceFields)
	})
}

func (d *viewState) enableLiveGlobalSync() {
	d.editSettings(d.live.Settings.SyncEnabled(true))
}

func (d *viewState) openLocalUpdateCheck() {
	d.visitSettings("about")
	if !d.live.busy {
		d.showUpdateResult(d.live.Updates.Trigger())
	}
}
