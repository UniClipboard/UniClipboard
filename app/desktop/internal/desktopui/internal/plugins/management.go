package plugins

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/plugin"
)

type managementDialog struct {
	op      plugin.ManagementOperation
	id      string
	text    string
	image   *ui.Bitmap
	display bool
}

func (d *Page) managementGroup(k desktopkit.Kit, item localdata.PluginInfo) {
	d.managementRows(k, item, true)
}

func (d *Page) managementButtons(k desktopkit.Kit, item localdata.PluginInfo) {
	d.managementRows(k, item, false)
}

func (d *Page) managementRows(k desktopkit.Kit, item localdata.PluginInfo, standalone bool) {
	if !plugins.CanManage(item) {
		return
	}
	session := d.instances
	ui.DynamicOn(func() *plugins.Availability {
		d.revision.Signal().Get()
		return session.Availability()
	}, func(result *plugins.Availability) {
		if result == nil || !result.Failed && len(result.Operations) == 0 {
			return
		}
		rows := func() {
			if result.Failed {
				k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("操作失败")}, nil, func() {
					k.Button(d.tr("重试"), desktopkit.ButtonProps{}).OnClick(func() { session.Retry(); d.host.Publish() })
				})
				return
			}
			for _, op := range result.Operations {
				k.SettingsRow(desktopkit.SettingsRowProps{}, nil, func() {
					k.Button(op.Label, desktopkit.ButtonProps{}).Key("management-" + op.ID).OnClick(func() { d.openManagement(item.ID, op) })
				}).Key("operation-" + op.ID)
			}
		}
		if standalone {
			k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("插件设置")}, rows).Key("management-settings")
		} else {
			rows()
		}
	})
}

func (d *Page) openManagement(id string, op plugin.ManagementOperation) {
	p := &d.state
	dialog := &managementDialog{id: id, op: op}
	if !d.instances.Start(d.host.Context, d.host.Post, id, op, dialog.show, func(result plugins.Outcome) {
		dialog.clear()
		p.management = nil
		switch result {
		case plugins.Succeeded:
			d.host.Toasts.Success(d.tr("已完成"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		case plugins.Failed:
			d.host.Toasts.Error(d.tr("操作失败"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		}
		if p.form != nil && p.id == id {
			d.requestPluginForm(id, p.form, false)
		}
	}) {
		return
	}
	if p.management != nil {
		p.management.clear()
	}
	p.management = dialog
	d.host.Publish()
}

func (m *managementDialog) clear() { m.image = nil; m.text = ""; m.display = false }
func (m *managementDialog) show(out plugin.ManagementResult) {
	m.clear()
	if out.Kind == "" {
		return
	}
	if out.Kind == "wait" {
		m.text = strconv.Itoa(out.Progress) + "%"
		return
	}
	m.text = out.Text
	m.display = true
	if out.QR != "" {
		if img := desktopkit.EncodeQRMatrixImage(out.QR, qrcode.Low, 512); img != nil {
			m.image = ui.NewBitmap(img)
		}
	}
}
func (d *Page) closeManagement(m *managementDialog) {
	m.clear()
	if d.state.management == m {
		d.instances.Cancel()
		d.state.management = nil
		d.host.Publish()
	}
}

func (d *Page) managementModal(k desktopkit.Kit) {
	ui.DynamicOn(func() *managementDialog { d.revision.Signal().Get(); return d.state.management }, func(m *managementDialog) {
		if m == nil {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(next, _ bool) {
			if !next {
				d.closeManagement(m)
			}
		})
		k.Dialog(desktopkit.DialogProps{Open: open, Title: m.op.Label, Description: m.id, Width: 420}, func() {
			ui.Column().Key("management-content").Style(s.Height(244), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.DynamicOn(func() *ui.Bitmap { d.revision.Signal().Get(); return m.image }, func(b *ui.Bitmap) {
					if b != nil {
						ui.Image(b).Fit(ui.Contain).Key("management-image").Style(s.Width(184), s.Height(184)).Role(ui.RoleImage).Label(m.op.Label)
					}
				})
				ui.DynamicOn(func() string { d.revision.Signal().Get(); return m.text }, func(text string) { k.Text(text, desktopkit.TextProps{}).Key("management-message") })
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				k.Button(d.tr("关闭"), desktopkit.ButtonProps{}).Key("management-close").OnClick(func() { d.closeManagement(m) })
				k.Button(d.tr("刷新"), desktopkit.ButtonProps{}).Key("management-refresh").OnClick(func() { d.openManagement(m.id, m.op) })
				k.Button(d.tr("继续"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("management-submit").Disabled(func() bool { d.revision.Signal().Get(); return !m.display }).OnClick(func() {
					if m.display && d.state.management == m {
						m.clear()
						d.instances.Submit()
						d.host.Publish()
					}
				})
			})
		})
	})
}
