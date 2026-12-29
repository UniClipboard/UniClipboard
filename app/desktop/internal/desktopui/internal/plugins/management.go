package plugins

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/plugin"
)

type managementDialog struct {
	op      plugin.ManagementOperation
	id      string
	text    string
	image   *ui.Bitmap
	display bool
	digits  int
	input   string
	kind    string
	serial  int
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
	type state struct {
		available *plugins.Availability
		name      string
		enabled   bool
	}
	ui.DynamicOn(func() state {
		d.revision.Signal().Get()
		current := state{available: session.Availability()}
		if item.ExternalChannels {
			for _, ch := range d.host.Channels() {
				if ch.BackendID == item.ID {
					current.name, current.enabled = ch.Name, ch.Enabled
					break
				}
			}
		}
		return current
	}, func(current state) {
		result := current.available
		if result == nil {
			return
		}
		rows := func() {
			if current.name != "" {
				label := "已连接"
				if !current.enabled {
					label = "已暂停"
				}
				k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr(label), Description: current.name}, nil, nil)
			}
			if result.Failed {
				k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("操作失败")}, nil, func() {
					k.Button(d.tr("重试"), desktopkit.ButtonProps{}).OnClick(func() { session.Retry(); d.host.Publish() })
				})
				return
			}
			ops := result.Operations
			// Channel enrollment may also invite another device to an existing group.
			// The plugin's describe result owns operation availability.
			for i, op := range ops {
				if i > 0 && op.Group == ops[i-1].Group && op.Advanced == ops[i-1].Advanced {
					continue
				}
				section := func() {
					ui.Row().Style(s.Wrap(true), s.Gap(10), s.Padding(12, 16)).Children(func() {
						for _, entry := range ops[i:] {
							if entry.Group != op.Group || entry.Advanced != op.Advanced {
								break
							}
							k.Button(entry.Label, desktopkit.ButtonProps{}).Key("management-" + entry.ID).OnClick(func() { d.openManagement(item.ID, entry) })
						}
					})
				}
				if op.Advanced && op.Group != "" {
					k.Disclosure(op.Group, ui.NewSignal(false), section)
				} else {
					if op.Group != "" {
						ui.Column().Style(s.Padding(10, 16)).Children(func() { k.Text(op.Group, secondary) })
					}
					section()
				}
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
		if op.Channel {
			d.host.Request(refresh.Devices | refresh.Plugins)
		}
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
	d.host.Toasts.Dismiss(toastIDPluginFeedback)
	p.management = dialog
	d.host.Publish()
}

func (m *managementDialog) clear() {
	m.image = nil
	m.text = ""
	m.display = false
	m.input = ""
	m.digits = 0
	m.kind = ""
	m.serial++
}
func (m *managementDialog) show(out plugin.ManagementResult) {
	m.clear()
	if out.Kind == "" {
		return
	}
	if out.Kind == "wait" {
		m.text = strconv.Itoa(out.Progress) + "%"
		if out.Progress == 0 {
			m.kind = "waiting"
			m.text = ""
		}
		return
	}
	m.text = out.Text
	m.kind = out.Kind
	m.digits = out.Digits
	m.display = !out.Poll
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
		length := ui.NewSignal(0)
		ui.Watch(open.Get, func(next, _ bool) {
			if !next {
				d.closeManagement(m)
			}
		})
		k.Dialog(desktopkit.DialogProps{Open: open, Title: m.op.Label, Description: m.id, Width: 420}, func() {
			ui.Column().Key("management-content").Style(s.Dynamic(func() s.Attr {
				d.revision.Signal().Get()
				if m.image != nil {
					return s.Height(244)
				}
				return s.Height(138)
			}), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.DynamicOn(func() *ui.Bitmap { d.revision.Signal().Get(); return m.image }, func(b *ui.Bitmap) {
					if b != nil {
						ui.Image(b).Fit(ui.Contain).Key("management-image").Style(s.Width(184), s.Height(184)).Role(ui.RoleImage).Label(m.op.Label)
					}
				})
				ui.DynamicOn(func() int { d.revision.Signal().Get(); return m.serial }, func(_ int) {
					text := m.text
					if m.kind == "" || m.kind == "waiting" {
						ui.Spinner().Style(s.Width(24), s.Height(24), s.TextColor(k.Color("accent-500"))).AccessHidden(true)
						text = d.tr("正在处理…")
					}
					if m.kind == "display" && m.image == nil && len(text) >= 4 && len(text) <= 8 && strings.Trim(text, "0123456789") == "" {
						k.Text(text, desktopkit.TextProps{Large: true, Monospace: true}).Key("management-message").Style(s.FontSize(38), s.FontWeight(600), s.LetterSpacing(6))
						if m.op.Channel && !m.display {
							k.Text(d.tr("在另一台设备上输入此配对码"), secondary)
						}
						return
					}
					if m.kind == "register" {
						k.Text(d.tr("允许此插件连接以下外部渠道并同步剪贴板？"), secondary)
					}
					k.Text(text, desktopkit.TextProps{}).Key("management-message")
				})
				ui.DynamicOn(func() int { d.revision.Signal().Get(); return m.serial }, func(serial int) {
					if m.kind != "form" {
						return
					}
					value := ui.NewSignal("")
					length.Set(0)
					k.CodeField(desktopkit.CodeFieldProps{Label: m.op.Label, AutoFocus: true, Length: m.digits, Value: value, OnChange: func() {
						if m.serial == serial && d.state.management == m {
							m.input = value.Peek()
							length.Set(len(m.input))
						}
					}, OnSubmit: func() {
						if m.serial == serial {
							d.submitManagement(m)
						}
					}}).Element.Key("management-code")
				})
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				k.Button(d.tr("取消"), desktopkit.ButtonProps{}).Key("management-close").OnClick(func() { d.closeManagement(m) })
				ui.DynamicOn(func() int { d.revision.Signal().Get(); return m.serial }, func(serial int) {
					if m.kind == "display" {
						k.Button(d.tr("刷新"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("management-refresh").OnClick(func() {
							if m.serial == serial && d.state.management == m {
								d.openManagement(m.id, m.op)
							}
						})
					}
					if !m.display {
						return
					}
					label := "继续"
					if m.kind == "confirm" || m.kind == "register" {
						label = "确认"
					}
					k.Button(d.tr(label), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("management-submit").Disabled(func() bool {
						d.revision.Signal().Get()
						return m.serial != serial || m.kind == "form" && length.Get() != m.digits
					}).OnClick(func() {
						if m.serial == serial {
							d.submitManagement(m)
						}
					})
				})
			})
		})
	})
}

func (d *Page) submitManagement(m *managementDialog) {
	if !m.display || d.state.management != m || len(m.input) != m.digits {
		return
	}
	input := m.input
	m.clear()
	d.instances.Submit(input)
	d.host.Publish()
}
