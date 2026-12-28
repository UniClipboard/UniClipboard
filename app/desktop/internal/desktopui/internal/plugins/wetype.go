package plugins

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/internal/localdata"
)

type weTypePairing struct {
	code        string
	message     string
	busy        bool
	optionsOpen bool
	attempt     *bool
}

func isWeType(item localdata.PluginInfo) bool {
	return item.ExternalChannels && item.ImplementationID == "unic.wxime"
}

func (d *Page) channelForPlugin(id string) *desktopmodel.ExternalChannel {
	channels := d.host.Channels()
	for i := range channels {
		if channels[i].BackendID == id {
			return &channels[i]
		}
	}
	return nil
}

func (d *Page) weTypePairingContent(k desktopkit.Kit, item localdata.PluginInfo, status string, canPair bool) {
	p := &d.state.channelPair
	type connection struct {
		present, enabled bool
		name             string
	}
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("微信输入法共享空间")}, func() {
		ui.DynamicOn(func() connection {
			d.revision.Signal().Get()
			if ch := d.channelForPlugin(item.ID); ch != nil {
				return connection{true, ch.Enabled, ch.Name}
			}
			return connection{}
		}, func(channel connection) {
			if channel.present {
				label := d.tr("已加入共享空间")
				if !channel.enabled {
					label = d.tr("已暂停")
				}
				k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: channel.name}, nil, nil).Key("connected")
				return
			}
			if !canPair {
				var description string
				switch {
				case !item.Configured:
					description = d.tr("启用插件并重启后，即可输入配对码。")
				case item.Restart:
					description = d.tr("重启后即可输入配对码。")
				}
				k.SettingsRow(desktopkit.SettingsRowProps{Label: status, Description: description}, nil, nil).Key("not-ready")
				return
			}
			code := ui.NewSignal(p.code)
			pairing := func() bool { d.revision.Signal().Get(); return p.busy }
			busy := func() bool { return pairing() || d.pluginBusy() }
			submit := func() {
				if p.busy || d.host.Busy() || len(code.Peek()) != 6 {
					return
				}
				p.code = code.Peek()
				code.Set("")
				d.pairWeType(item.ID, false)
			}
			ui.Column().Key("pair-form").Style(s.Padding(14, 16), s.Gap(10)).Children(func() {
				k.Text(d.tr("在微信输入法的跨设备设置中获取配对码。如有提示，请在微信输入法中确认配对。"), secondary).Key("instructions")
				field := k.CodeField(desktopkit.CodeFieldProps{
					Label: d.tr("6 位配对码"), Length: 6, Value: code,
					OnChange: func() { p.code = code.Peek() }, OnSubmit: submit,
				})
				field.Element.Key("code")
				field.Input.Disabled(busy)
				ui.DynamicOn(pairing, func(pairing bool) {
					label := "加入共享空间"
					if pairing {
						label = "正在连接…"
					}
					k.Button(d.tr(label), desktopkit.ButtonProps{Variant: desktopkit.Primary, Busy: pairing}).Key("join").
						Disabled(func() bool { return busy() || len(code.Get()) != 6 }).OnClick(submit)
				})
			})
		})
	})
}

func (d *Page) weTypeConnectionOptions(k desktopkit.Kit, item localdata.PluginInfo, canPair bool) {
	p := &d.state.channelPair
	open := ui.NewSignal(p.optionsOpen)
	ui.Watch(open.Get, func(next, _ bool) { p.optionsOpen = next })
	k.Disclosure(d.tr("连接选项"), open, func() {
		if canPair {
			ui.Show(func() bool {
				d.revision.Signal().Get()
				return d.channelForPlugin(item.ID) == nil
			}, func() {
				k.Button(d.tr("恢复已有连接"), desktopkit.ButtonProps{}).Key("resume").
					Disabled(func() bool { return d.pluginBusy() || p.busy }).OnClick(func() {
					if !d.host.Busy() && !p.busy {
						d.pairWeType(item.ID, true)
					}
				})
			})
		}
		d.createPluginInstance(k, item)
	})
}

func (d *Page) pairWeType(id string, resume bool) {
	p := &d.state.channelPair
	if d.host.Busy() || p.busy {
		return
	}
	item, ok := d.market.Find(id)
	if !ok || d.state.id != id {
		return
	}
	run := d.instances.PairChannel(item, d.host.Backends(), p.code, resume)
	if run == nil {
		return
	}
	d.host.Invalidate(refresh.Devices)
	p.code, p.message = "", ""
	d.host.Toasts.Dismiss(toastIDWeTypePair)
	p.busy = true
	attempt := new(bool)
	p.attempt = attempt
	defer d.host.Publish()
	if !d.host.Submit(func(ctx context.Context) func() {
		finish := run(ctx)
		return func() {
			result := finish()
			d.host.Request(refresh.Devices | refresh.Plugins)
			if d.state.id != id || p.attempt != attempt {
				return
			}
			p.busy, p.attempt = false, nil
			switch result {
			case plugins.InvalidCode:
				p.message = "配对码无效或已过期。"
			case plugins.AlreadyPaired:
				p.message = "此插件已有配对。请在连接选项中恢复已有连接。"
			case plugins.CannotResume:
				p.message = "没有可恢复的连接。请使用新的配对码。"
			case plugins.PairFailed:
				p.message = "未能加入共享空间。请检查微信输入法并重试。"
			}
			if p.message != "" {
				d.host.Toasts.Error(d.tr(p.message), desktopkit.ToastOptions{ID: toastIDWeTypePair})
			}
		}
	}, plugins.PairTimeout) {
		p.busy, p.attempt = false, nil
	}
}
