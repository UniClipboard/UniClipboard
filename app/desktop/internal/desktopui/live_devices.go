package desktopui

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

const deviceFields = refresh.Devices | refresh.Candidates

// The shared queue admits every Desktop mutation. Resolve the feature's
// result and update the affected controls before releasing the busy guard.
func (d *viewState) writeDevice(fields refresh.Set, write devices.Write, notice string, update func(error)) bool {
	run := d.live.devices.Begin(write)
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

func (d *viewState) finishDeviceEdit(write devices.Write, notice string) {
	d.writeDevice(deviceFields, write, notice, func(err error) {
		if err == nil {
			d.projectDevices()
		}
	})
}

func (d *viewState) decidePairing(shown desktopmodel.DeviceReview, choice desktopmodel.PairingChoice, modal bool, notice string) {
	l := d.live
	if l.busy {
		return
	}
	nearby := modal && d.deviceTask == "nearby"
	write := l.devices.Decide(l.client, shown, choice, nearby)
	if !shown.LAN {
		notice = "请求已处理"
		if choice == desktopmodel.RejectPairing && d.isExistingPendingDevice(shown.ID) {
			notice = "已拒绝新增路径请求"
		}
	}
	task, sheet := d.deviceTask, l.devices.Sheet()
	admitted := d.writeDevice(deviceFields, write, notice, func(err error) {
		if err != nil {
			return
		}
		d.projectPending()
		if shown.LAN {
			if !nearby {
				d.toastSuccess(notice, desktopkit.ToastOptions{ID: toastIDLiveMessage})
			}
			return
		}
		d.projectDevices()
		if choice == desktopmodel.RejectPairing || d.deviceByID(shown.ID) == nil || l.devices.Review(shown.ID).ID != "" {
			return
		}
		if d.deviceTask == task && sheet == l.devices.Sheet() && (task == "invite" || task == "wait") {
			l.devices.Pairing.Close()
			d.deviceTask, d.deviceTaskForID = "", ""
			d.clearPairingQR()
			if d.page == "devices" {
				d.selectDeviceDetail(shown.ID)
			}
		} else if d.page == "devices" && (d.deviceList.Value == pendingQueue || d.deviceList.Value == "pending:"+shown.ID) {
			d.selectDeviceDetail(shown.ID)
		}
	})
	if admitted && modal && !shown.LAN && choice == desktopmodel.RejectPairing {
		d.setDeviceTask("")
	}
}

func (d *viewState) renameLivePeer(id string, rev int64, name string) {
	l := d.live
	if l.busy {
		return
	}
	msg := "设备名称已保存"
	if name == "" {
		msg = "已恢复为对方自报名"
	}
	d.writeDevice(deviceFields, l.devices.Rename(l.client, id, rev, name), msg, func(err error) {
		if err == nil {
			d.patchLivePeer(id)
			l.history.InvalidateCatalogue()
		}
	})
}

func (d *viewState) patchLivePeer(id string) {
	row := d.deviceByID(id)
	if peer, ok := d.live.devices.Peer(id); ok && row != nil {
		*row = d.projectLivePeer(peer)
	}
}

func (d *viewState) editLiveBinding(id string, rev int64, enabled *bool, policy *engineapi.BindingSyncPolicy, notice string) {
	l := d.live
	if l.busy {
		return
	}
	peerID := l.devices.BindingOwner(id)
	write := l.devices.EditBinding(l.client, id, rev, enabled, policy)
	d.writeDevice(deviceFields, write, notice, func(error) { d.patchLivePeer(peerID) })
	d.patchLivePeer(peerID)
}

func (d *viewState) setBindingDirection(b deviceBinding, kind string, dir engineapi.SyncDirection) {
	if d.live.busy {
		return
	}
	enabled, policy := devices.WithDirection(b.syncEnabled, b.policy, kind, dir)
	d.setLiveBindingPolicy(b.id, b.revision, enabled, policy)
}

func (d *viewState) setLiveBindingPolicy(id string, rev int64, enabled *bool, policy engineapi.BindingSyncPolicy) {
	d.editLiveBinding(id, rev, enabled, &policy, "同步策略已保存")
}

func (d *viewState) setLiveAllBindingsSync(id string, enabled bool) {
	l := d.live
	if l.busy {
		return
	}
	msg := "已暂停全部路径"
	if enabled {
		msg = "已恢复全部路径"
	}
	d.writeDevice(deviceFields, l.devices.SetAll(l.client, id, enabled), msg, func(error) { d.patchLivePeer(id) })
	d.patchLivePeer(id)
}

func (d *viewState) updateLiveChannel(write devices.Write) {
	d.writeDevice(deviceFields, write, "渠道设置已保存", func(error) { d.projectChannels() })
	d.projectChannels()
}

func (d *viewState) enableLiveGlobalSync() {
	d.editSettings(settings.SyncEnabled(true))
}

func (d *viewState) pairLive(input, backend string) {
	l := d.live
	if l.busy {
		return
	}
	sheet := l.devices.Sheet()
	d.fieldError = ""
	d.writeDevice(deviceFields, l.devices.Pairing.Connect(l.client, input, backend), "请求已发送，请核对指纹", func(err error) {
		if sheet != l.devices.Sheet() {
			return
		}
		if err != nil {
			if d.deviceTask == "connect" {
				d.fieldError = liveErrorMessage(err)
			}
		} else if l.devices.Pairing.Join != nil {
			d.fieldError, d.deviceTask = "", "wait"
		}
	})
}

func (d *viewState) invitationVisible() bool {
	return !d.live.busy && d.page == "devices" && d.deviceTask == "invite" && d.matchingInlinePending() == nil
}

func (d *viewState) updateInvitation() {
	kind := d.live.devices.Pairing.Due(d.invitationVisible(), d.inviteMode == "ticket", time.Now())
	if kind != devices.Invalid {
		d.generateInvitation(kind)
	}
}

func (d *viewState) generateInvitation(kind devices.InputKind) {
	if !d.invitationVisible() {
		return
	}
	notice := "配对码已生成"
	if kind == devices.Ticket {
		notice = "票据已生成"
	}
	l := d.live
	d.writeDevice(refresh.Devices, l.devices.Invite(l.client, kind), notice, nil)
}

func (d *viewState) cancelLiveInvitation() {
	l := d.live
	d.clearPairingQR()
	l.enqueue(l.devices.Pairing.Cancel(l.client))
}

func (d *viewState) refreshLiveDevices(id string) {
	l := d.live
	if l.busy || l.devices.Refreshing {
		return
	}
	l.message = ""
	l.devices.Refresh(l.ctx, l.client, id, l.post, func(err error) {
		if err != nil {
			l.message = "无法刷新连接状态，请重试。"
			d.toastWarning(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
		}
		l.metadata.Request(deviceFields)
	})
}
