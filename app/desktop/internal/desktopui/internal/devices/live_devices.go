package devices

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (d *Page) finishDeviceEdit(write devices.Write, notice string) {
	d.host.Write(write, notice, func(err error) {
		if err == nil {
			d.projectDevices()
			d.host.SourcesChanged()
		}
	})
}

func (d *Page) DecidePairing(shown desktopmodel.DeviceReview, choice desktopmodel.PairingChoice, modal bool, notice string) {
	l := d.actions
	if d.host.Busy() {
		return
	}
	nearby := modal && d.deviceTask == "nearby"
	write := l.Decide(shown, choice, nearby)
	if !shown.LAN {
		notice = "请求已处理"
		if choice == desktopmodel.RejectPairing && d.isExistingPendingDevice(shown.ID) {
			notice = "已拒绝新增路径请求"
		}
	}
	task, sheet := d.deviceTask, l.Sheet()
	admitted := d.host.Write(write, notice, func(err error) {
		if err != nil {
			return
		}
		d.observeReviews()
		if shown.LAN {
			if !nearby {
				d.host.ShowSuccess(notice, "")
			}
			return
		}
		d.projectDevices()
		d.host.SourcesChanged()
		if choice == desktopmodel.RejectPairing || d.deviceByID(shown.ID) == nil || l.Review(shown.ID).ID != "" {
			return
		}
		if d.deviceTask == task && sheet == l.Sheet() && (task == "invite" || task == "wait") {
			l.Pairing.Close()
			d.deviceTask, d.deviceTaskForID = "", ""
			d.clearPairingQR()
			if d.host.Active() {
				d.Select(shown.ID)
			}
		} else if d.host.Active() && (d.deviceList.Value == pendingQueue || d.deviceList.Value == "pending:"+shown.ID) {
			d.Select(shown.ID)
		}
	})
	if admitted && modal && !shown.LAN && choice == desktopmodel.RejectPairing {
		d.setDeviceTask("")
	}
}

func (d *Page) renameLivePeer(id string, rev int64, name string) {
	l := d.actions
	if d.host.Busy() {
		return
	}
	msg := "设备名称已保存"
	if name == "" {
		msg = "已恢复为对方自报名"
	}
	d.host.Write(l.Rename(id, rev, name), msg, func(err error) {
		if err == nil {
			d.patchLivePeer(id)
			d.host.SourcesChanged()
		}
	})
}

func (d *Page) patchLivePeer(id string) {
	row := d.deviceByID(id)
	if peer, ok := d.actions.Peer(id); ok && row != nil {
		*row = d.projectLivePeer(peer)
	}
}

func (d *Page) findDeviceBinding(id string) (*device, *deviceBinding) {
	for i := range d.devices {
		v := &d.devices[i]
		for j := range v.bindings {
			if v.bindings[j].id == id {
				return v, &v.bindings[j]
			}
		}
	}
	return nil, nil
}

func (d *Page) setLiveBindingChanges(changes []devices.PolicyEdit, notice string) {
	if d.host.Busy() || len(changes) == 0 {
		return
	}
	write := d.actions.EditPolicies(changes)
	if write == nil {
		return
	}
	// mapBatchChanges groups paths by peer. Project each affected row once,
	// both for the preview and after a possibly partial commit.
	patch := func() {
		for i, c := range changes {
			if i == 0 || c.PeerID != changes[i-1].PeerID {
				d.patchLivePeer(c.PeerID)
			}
		}
	}
	d.host.Write(write, notice, func(error) { patch() })
	patch()
}

func (d *Page) editLiveBinding(id string, rev int64, enabled *bool, policy *engineapi.BindingSyncPolicy, notice string) {
	l := d.actions
	if d.host.Busy() {
		return
	}
	peerID := l.BindingOwner(id)
	write := l.EditBinding(id, rev, enabled, policy)
	d.host.Write(write, notice, func(error) { d.patchLivePeer(peerID) })
	d.patchLivePeer(peerID)
}

func (d *Page) bindingPolicyPaused(b deviceBinding) bool {
	return !b.syncEnabled || !d.globalSyncEnabled()
}

func (d *Page) setBindingDirection(b deviceBinding, kind string, dir engineapi.SyncDirection) {
	if d.host.Busy() || d.bindingPolicyPaused(b) {
		return
	}
	d.setLiveBindingPolicy(b.id, b.revision, devices.WithDirection(b.policy, kind, dir))
}

func (d *Page) setLiveBindingPolicy(id string, rev int64, policy engineapi.BindingSyncPolicy) {
	d.editLiveBinding(id, rev, nil, &policy, "同步策略已保存")
}

func (d *Page) setLiveAllBindingsSync(id string, enabled bool) {
	l := d.actions
	if d.host.Busy() {
		return
	}
	msg := "已暂停全部路径"
	if enabled {
		msg = "已恢复全部路径"
	}
	d.host.Write(l.SetAll(id, enabled), msg, func(error) { d.patchLivePeer(id) })
	d.patchLivePeer(id)
}

func (d *Page) updateLiveChannel(write devices.Write) {
	d.host.Write(write, "渠道设置已保存", nil)
}

func (d *Page) Connect(input, backend string) {
	l := d.actions
	if d.host.Busy() {
		return
	}
	sheet := l.Sheet()
	d.fieldError = ""
	d.host.Write(l.Pairing.Connect(input, backend), "请求已发送，请核对指纹", func(err error) {
		if sheet != l.Sheet() {
			return
		}
		if err != nil {
			if d.deviceTask == "connect" {
				d.fieldError = d.host.ErrorMessage(err)
			}
		} else if l.Pairing.Join != nil {
			d.fieldError, d.deviceTask = "", "wait"
		}
	})
}

func (d *Page) invitationVisible() bool {
	return !d.host.Busy() && d.host.Active() && d.deviceTask == "invite" && d.matchingInlinePending() == nil
}

func (d *Page) UpdateInvitation() {
	kind := d.actions.Pairing.Due(d.invitationVisible(), d.inviteMode == "ticket", time.Now())
	if kind != devices.Invalid {
		d.generateInvitation(kind)
	}
}

func (d *Page) generateInvitation(kind devices.InputKind) {
	if !d.invitationVisible() {
		return
	}
	d.deviceNote = ""
	if kind == devices.Code && !time.Now().Before(d.actions.Pairing.Expires) {
		d.clearPairingQR()
	}
	notice := "配对码已生成"
	if kind == devices.Ticket {
		notice = "票据已生成"
	}
	l := d.actions
	d.host.Invite(l.Invite(kind), notice, nil)
}

func (d *Page) cancelLiveInvitation() {
	l := d.actions
	d.clearPairingQR()
	d.host.Enqueue(l.Pairing.Cancel())
}

func (d *Page) observeReviews() {
	previous := make(map[uint64]*fingerprintPanelState, len(d.pending))
	for _, p := range d.pending {
		previous[p.Version] = p.review
	}
	d.pending = nil
	for _, v := range d.actions.Reviews() {
		review := previous[v.Version]
		if review == nil {
			review = newFingerprintPanelState()
		}
		d.pending = append(d.pending, pendingDevice{DeviceReview: v, review: review})
	}
	if d.deviceTask == "invite" && d.matchingInlinePending() != nil {
		d.clearPairingQR()
	}
}

func (d *Page) Candidates(candidates []desktopmodel.DeviceCandidate) {
	d.candidates = candidates
	if d.host.Active() {
		d.ensureDeviceSelection()
	}
}
