package devices

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func (d *Page) mapBatchSheet(k desktopkit.Kit) {
	visible := func() bool {
		d.dialogs.Signal().Get()
		return d.mapPolicy.batch != nil && d.host.Active() && d.deviceTask == "" && !d.host.Confirming()
	}
	open := ui.NewSignal(visible())
	ui.Watch(visible, func(show, _ bool) { open.Set(show) })
	k.Sheet(desktopkit.SheetProps{
		Variant: desktopkit.SheetCompact, Open: open, Title: d.tr("批量设置"),
		Footer: func() {
			ui.DynamicOn(d.dialogs.Signal().Get, func(_ uint64) {
				if b := d.mapPolicy.batch; b != nil {
					ui.Column().Key("actions").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10)).Children(func() {
						d.mapBatchFooter(k, open, b)
					})
				}
			})
		},
		OnClosed: func() { d.mapPolicy.batch = nil; d.host.Publish() },
	}, func() {
		ui.DynamicOn(d.dialogs.Signal().Get, func(_ uint64) {
			if b := d.mapPolicy.batch; b != nil {
				ui.Column().Key("paths").Style(style.Gap(8)).Children(func() { d.mapBatchPaths(k, b) })
			}
		})
	})
}

func (d *Page) mapPolicyAction(k desktopkit.Kit, key mapPolicyKey, b deviceBinding, allowed, active mapKinds) {
	busy := d.host.ShowBusy()
	if !b.syncEnabled {
		k.Button(d.tr("恢复同步"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall, Disabled: busy || !d.globalSyncEnabled()}).Key("resume").OnClick(func() {
			v, cur := d.findDeviceBinding(b.id)
			if d.host.Busy() || !d.globalSyncEnabled() || cur == nil || v.id != key.deviceID || cur.revision != b.revision || cur.state != "authorized" || cur.syncEnabled {
				return
			}
			enabled := true
			d.editLiveBinding(b.id, b.revision, &enabled, nil, "同步路径设置已保存")
			d.host.Publish()
		})
		return
	}
	label := d.tr("关闭此方向")
	if active == 0 {
		if d.mapPolicy.saved[key]&allowed == 0 {
			return
		}
		label = d.tr("恢复此方向")
	}
	k.Button(label, desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall, Disabled: busy}).Key("toggle").OnClick(func() { d.toggleMapDirection(key, b, active == 0) })
}

func (d *Page) mapKindLabel(bit mapKinds) (string, desktopkit.IconName) {
	switch bit {
	case mapText:
		return d.tr("文本"), desktopkit.IconText
	case mapImages:
		return d.tr("图片"), desktopkit.IconImage
	default:
		return d.tr("文件"), desktopkit.IconFile
	}
}

func (d *Page) mapBatchPaths(k desktopkit.Kit, batch *mapPolicyBatch) {
	hasPaths := false
	for _, v := range d.devices {
		if v.id == "local" {
			continue
		}
		for _, b := range authorizedBindings(v) {
			hasPaths = true
			label := v.displayName() + " · " + d.host.ChannelName(b.instanceID)
			allowed := d.mapEditableKinds(b) != 0
			if !d.globalSyncEnabled() {
				label += " · " + d.tr("全局同步已关闭")
			} else if !b.syncEnabled {
				label += " · " + d.tr("已暂停")
			} else if !allowed {
				label += " · " + d.tr("暂不可用")
			}
			chosen := allowed && batch.selected[b.id] == v.id
			on := ui.NewSignal(chosen)
			ui.Row().Key("path-"+b.id).Style(style.Align(style.Center), style.Gap(10), style.Height(24)).Children(func() {
				k.Checkbox(on, desktopkit.CheckboxProps{Label: label, LabelHidden: true, Disabled: !allowed}).Key("check")
				text := k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Truncate: true}).Key("name").Style(style.Grow(1), style.MinWidth(0)).Tooltip(label)
				if allowed {
					text.OnClick(func() { on.Set(!on.Peek()) })
				}
			})
			ui.Watch(on.Get, func(next, _ bool) {
				if next == chosen {
					return
				}
				if next {
					batch.selected[b.id] = v.id
				} else {
					delete(batch.selected, b.id)
				}
				d.host.Publish()
			})
		}
	}
	if !hasPaths {
		k.Text(d.tr("暂不可用"), footnote).Key("empty")
	}
}

func (d *Page) mapBatchFooter(k desktopkit.Kit, open *ui.Signal[bool], batch *mapPolicyBatch) {
	summary, _ := d.mapBatchChanges(batch, false)
	deviceSubCard(k).Key("matrix").Children(func() {
		d.mapBatchRow(k, d.tr("本机自动发送"), &batch.send, summary.allowed, summary.anySend, summary.missingSend)
		d.mapBatchRow(k, d.tr("本机接收"), &batch.receive, summary.allowed, summary.anyReceive, summary.missingReceive)
	})
	k.Text(d.tr("横杠表示各设备设置不同。仅将你改动的项目应用到所选路径。"), footnote).Key("hint")
	ui.Row().Key("action").Style(style.Gap(8)).Children(func() {
		ui.Spacer()
		k.Button(d.tr("取消"), desktopkit.ButtonProps{}).Key("cancel").OnClick(func() { open.Set(false) })
		k.Button(d.tr("应用"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: d.host.ShowBusy() || !summary.changed(batch)}).Key("apply").OnClick(func() {
			if d.host.Busy() || !open.Peek() || batch != d.mapPolicy.batch {
				return
			}
			_, targets := d.mapBatchChanges(batch, true)
			d.setLiveBindingChanges(targets, "同步策略已保存")
			open.Set(false)
		})
	})
}

func (d *Page) mapBatchRow(k desktopkit.Kit, label string, edit *mapPolicyEdit, allowed, anyOn, anyOff mapKinds) {
	native := boardui.Kit{Dark: k.Dark, Colors: k.Colors}
	k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key(label + "-heading")
	ui.Row().Key(label).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		for _, item := range mapPolicyKinds {
			bit := item.bit
			name, _ := d.mapKindLabel(bit)
			value := ui.CheckOff
			if edit.changed&bit != 0 {
				if edit.enabled&bit != 0 {
					value = ui.CheckOn
				}
			} else if anyOn&bit != 0 {
				value = ui.CheckOn
				if anyOff&bit != 0 {
					value = ui.CheckMixed
				}
			}
			checked := ui.NewSignal(value)
			native.CheckboxState(checked, boardui.CheckboxProps{Label: name, Size: "sm", Disabled: allowed&bit == 0}).Key(item.kind).Label(label+" · "+name).Style(style.Grow(1), style.Basis(0))
			ui.Watch(checked.Get, func(next, _ ui.CheckState) {
				if next == value {
					return
				}
				edit.changed |= bit
				edit.enabled &^= bit
				if next == ui.CheckOn {
					edit.enabled |= bit
				}
				d.host.Publish()
			})
		}
	})
}
