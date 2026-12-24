package desktopui

import (
	"context"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

const deviceFields = refresh.Devices | refresh.Candidates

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
	write := l.Devices.Decide(shown, choice, nearby)
	if !shown.LAN {
		notice = "请求已处理"
		if choice == desktopmodel.RejectPairing && d.isExistingPendingDevice(shown.ID) {
			notice = "已拒绝新增路径请求"
		}
	}
	task, sheet := d.deviceTask, l.Devices.Sheet()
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
		if choice == desktopmodel.RejectPairing || d.deviceByID(shown.ID) == nil || l.Devices.Review(shown.ID).ID != "" {
			return
		}
		if d.deviceTask == task && sheet == l.Devices.Sheet() && (task == "invite" || task == "wait") {
			l.Devices.Pairing.Close()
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
	d.writeDevice(deviceFields, l.Devices.Rename(id, rev, name), msg, func(err error) {
		if err == nil {
			d.patchLivePeer(id)
			l.History.InvalidateCatalogue()
		}
	})
}

func (d *viewState) patchLivePeer(id string) {
	row := d.deviceByID(id)
	if peer, ok := d.live.Devices.Peer(id); ok && row != nil {
		*row = d.projectLivePeer(peer)
	}
}

func (d *viewState) editLiveBinding(id string, rev int64, enabled *bool, policy *engineapi.BindingSyncPolicy, notice string) {
	l := d.live
	if l.busy {
		return
	}
	peerID := l.Devices.BindingOwner(id)
	write := l.Devices.EditBinding(id, rev, enabled, policy)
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
	d.writeDevice(deviceFields, l.Devices.SetAll(id, enabled), msg, func(error) { d.patchLivePeer(id) })
	d.patchLivePeer(id)
}

func (d *viewState) updateLiveChannel(write devices.Write) {
	d.writeDevice(deviceFields, write, "渠道设置已保存", func(error) { d.projectChannels() })
	d.projectChannels()
}

func (d *viewState) enableLiveGlobalSync() {
	d.editSettings(d.live.Settings.SyncEnabled(true))
}

func (d *viewState) pairLive(input, backend string) {
	l := d.live
	if l.busy {
		return
	}
	sheet := l.Devices.Sheet()
	d.fieldError = ""
	d.writeDevice(deviceFields, l.Devices.Pairing.Connect(input, backend), "请求已发送，请核对指纹", func(err error) {
		if sheet != l.Devices.Sheet() {
			return
		}
		if err != nil {
			if d.deviceTask == "connect" {
				d.fieldError = d.live.errorMessage(err)
			}
		} else if l.Devices.Pairing.Join != nil {
			d.fieldError, d.deviceTask = "", "wait"
		}
	})
}

func (d *viewState) invitationVisible() bool {
	return !d.live.busy && d.page == "devices" && d.deviceTask == "invite" && d.matchingInlinePending() == nil
}

func (d *viewState) updateInvitation() {
	kind := d.live.Devices.Pairing.Due(d.invitationVisible(), d.inviteMode == "ticket", time.Now())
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
	d.writeDevice(refresh.Devices, l.Devices.Invite(kind), notice, nil)
}

func (d *viewState) cancelLiveInvitation() {
	l := d.live
	d.clearPairingQR()
	l.enqueue(l.Devices.Pairing.Cancel())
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

func (d *viewState) projectChannels() {
	d.channels = d.channels[:0]
	for _, ch := range d.live.Devices.Channels() {
		d.channels = append(d.channels, externalChannel{
			id: ch.ID, name: ch.Name, backendID: ch.BackendID, enabled: ch.Enabled,
			autoApply: ch.AutoApply, remoteRevocation: ch.RemoteRevocation,
			revision: ch.Revision, lastSeen: formatSeen(ch.LastSeen), lastError: ch.LastError,
		})
	}
}

func (d *viewState) projectPending() {
	previous := make(map[uint64]*fingerprintPanelState, len(d.pending))
	for _, p := range d.pending {
		previous[p.snapshot.Version] = p.review
	}
	d.pending = nil
	for _, v := range d.live.Devices.Reviews() {
		review := previous[v.Version]
		if review == nil {
			review = newFingerprintPanelState()
		}
		d.pending = append(d.pending, pendingDevice{
			review: review, snapshot: v, id: v.ID, name: v.Name, via: v.Via, byCode: v.ByCode,
			fingerprint: v.Fingerprint, revision: v.Revision, icon: desktopkit.IconDesktop,
		})
	}
	if d.deviceTask == "invite" && d.matchingInlinePending() != nil {
		d.clearPairingQR()
	}
}

func (d *viewState) applyCandidates(candidates []desktopmodel.DeviceCandidate) {
	d.candidates = nil
	for _, c := range candidates {
		d.candidates = append(d.candidates, deviceCandidate{id: c.ID, name: c.Name, introducer: strings.Join(c.IntroducedBy, "、"), backendID: c.BackendID, icon: desktopkit.IconDesktop})
	}
}

func (d *viewState) applyWorkspaceDevices(m window.Metadata) {
	l := d.live
	facts := &l.Devices
	joined := m.Joined
	if d.deviceName == "" || len(d.devices) > 0 && d.deviceName == d.devices[0].name {
		d.deviceName = facts.LocalName
	}
	d.projectDevices()
	d.projectChannels()
	d.projectPending()
	if joined != "" {
		d.deviceTask, d.deviceTaskForID = "", ""
		d.deviceList.Value = joined
	}

}
