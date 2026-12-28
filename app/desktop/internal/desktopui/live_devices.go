package desktopui

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	deviceui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
)

const deviceFields = refresh.Devices | refresh.Candidates

func (d *viewState) bindDevices() {
	l := d.live
	d.peers = deviceui.New(&l.Devices, deviceui.Host{
		Translate: d.tr, ChannelName: d.channelDisplayName, Language: d.live.Browse.CurrentLanguage,
		Active: func() bool { return d.page == "devices" }, Loaded: func() bool { return l.Browse.Loaded },
		Busy: func() bool { return l.Busy }, ShowBusy: l.ShowBusy,
		PluginImage: d.plugins.SyncImage,
		PluginName: func(id string) (string, bool) {
			if _, ok := l.Market.Find(id); !ok {
				return "", false
			}
			return d.plugins.SyncName(id), true
		},
		AppearancePath: l.AppearancePath,
		Confirming:     func() bool { return d.confirm != nil },
		ShowError:      func(text string) { l.ToastError(text) },
		Publish:        d.publishView, ResetKeys: func() { d.keyboardSequence = shortcutkey.Sequence{} }, Back: d.returnToHistory,
		CollapseSidebar: func() {
			if d.compact {
				d.sidebarHidden = true
			}
		},
		OpenPlugin: d.openPluginSettings, OpenSync: func() { d.visitSettings("sync") }, CheckUpdate: d.openLocalUpdateCheck,
		Sync:       func() *form.Sync { return &l.Settings.View().Config.Sync },
		EnableSync: d.enableLiveGlobalSync, RenameLocal: func(value string) { d.editSettings(l.Settings.DeviceName(value)) },
		Confirm: d.ask, Copy: func(value string) bool {
			if d.live.Browse.CopyText == nil || d.live.Browse.CopyText(value) != nil {
				d.live.ToastError(d.tr("复制失败"))
				return false
			}
			return true
		},
		ShowSuccess: func(notice, id string) {
			if id == "" {
				id = desktopkit.LiveMessage
			}
			d.live.ToastSuccess(notice, desktopkit.ToastOptions{ID: id})
		}, ErrorMessage: l.ErrorMessage,
		Write: func(w devices.Write, notice string, update func(error)) bool {
			return d.writeDevice(deviceFields, w, notice, update)
		},
		Invite: func(w devices.Write, notice string, update func(error)) bool {
			return d.writeDevice(refresh.Devices, w, notice, update)
		},
		IgnoreCandidate: func(id string) { d.live.Mutate(refresh.Candidates, l.Devices.IgnoreCandidate(id), "已忽略") },
		Refresh:         d.refreshLiveDevices, Enqueue: l.Enqueue, Wake: l.Owner.Post, StartNearby: d.startNearby,
		SourcesChanged: func() { d.live.Browse.ObserveDevices(d.live.Devices.SessionState, d.live.Devices.Peers()) },
	})
}

func (d *viewState) openPendingDevice(id string) {
	d.confirm = nil
	d.activateWorkspace("devices")
	d.live.Browse.Scope.Value = "all"
	d.peers.OpenPending(id)
}

func (d *viewState) applyWorkspaceDevices(joined string) {
	d.settings.ObserveName(d.live.Devices.LocalName)
	d.live.Browse.ObserveDevices(d.live.Devices.SessionState, d.live.Devices.Peers())
	d.peers.Observe(joined)
}

// The shared queue admits every Desktop mutation. Resolve the feature's
// result and update the affected controls before releasing the busy guard.
func (d *viewState) writeDevice(fields refresh.Set, write devices.Write, notice string, update func(error)) bool {
	run := d.live.Devices.Begin(write)
	if run == nil {
		return false
	}
	if d.live.MutateWithResult(fields, func(ctx context.Context) func() error {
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
	if l.Busy || l.Devices.Refreshing {
		return
	}
	l.Message = ""
	l.Devices.Refresh(l.Context, id, l.Events.Post, func(err error) {
		if err != nil {
			l.Message = "无法刷新连接状态，请重试。"
			d.live.ToastWarning(d.tr(l.Message), desktopkit.ToastOptions{ID: desktopkit.LiveMessage})
		}
		l.Events.Request(deviceFields)
	})
}

func (d *viewState) enableLiveGlobalSync() {
	d.editSettings(d.live.Settings.SyncEnabled(true))
}

func (d *viewState) openLocalUpdateCheck() {
	d.visitSettings("about")
	if !d.live.Busy {
		d.settings.ShowUpdateResult(d.live.Updates.Trigger())
	}
}
