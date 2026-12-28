package devices

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

func (d *Page) openMapChannel(id string) {
	if id == "" || d.channelByID(id) == nil {
		return
	}
	target := mapGearTarget{id: id, channel: true}
	if d.deviceMap.activeGear() == target {
		target = mapGearTarget{}
	}
	d.deviceMap.showGear(target)
}

// Keep the card and the arrow on the same revision-checked channel controls.
func (d *Page) externalChannelControls(k desktopkit.Kit, id string) {
	enabled, auto := ui.NewSignal(false), ui.NewSignal(false)
	revision := d.revision.Signal()
	syncValues := func(ch *desktopmodel.ExternalChannel) {
		if ch != nil {
			enabled.Set(ch.Enabled)
			auto.Set(ch.AutoApply)
		}
	}
	ui.Watch(revision.Get, func(_, _ uint64) {
		syncValues(d.channelByID(id))
	})
	row := func(key, label, hint string, value *ui.Signal[bool]) {
		autoApply := value == auto
		disabled := func() bool {
			revision.Get()
			ch := d.channelByID(id)
			return d.host.ShowBusy() || ch == nil || autoApply && !ch.Enabled
		}
		write := func() {
			ch := d.channelByID(id)
			if ch == nil {
				return
			}
			if d.host.Busy() || autoApply && !ch.Enabled {
				syncValues(ch)
				return
			}
			if autoApply {
				d.updateLiveChannel(d.actions.AutoApply(id, ch.Revision, value.Peek()))
			} else {
				d.updateLiveChannel(d.actions.EnableChannel(id, ch.Revision, value.Peek()))
			}
			d.host.Publish()
		}
		ui.Row().Key("row-"+key).Style(style.Padding(6, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Column().Key("info").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Truncate: true}).Tooltip(label + "\n" + hint)
			})
			k.Switch(value, desktopkit.SwitchProps{Label: label}).Key("sw-"+key).
				Disabled(disabled).Style(style.Disabled(style.Opacity(.5)), style.NoShrink(true)).OnChange(write)
		})
	}
	box := ui.Column().Key("box")

	box.Children(func() {
		row("en", d.tr("启用此渠道同步"), d.tr("关闭后停止经此外部渠道收发内容"), enabled)
		ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
		row("auto", d.tr("收到时自动写入剪贴板"), d.tr("开启后来自此渠道的内容会自动应用到系统剪贴板"), auto)
		if ch := d.channelByID(id); ch != nil && ch.BackendID != "" {
			d.externalChannelPluginRow(k, ch.BackendID)
		}
	})
}

func (d *Page) externalChannelPluginRow(k desktopkit.Kit, instanceID string) {
	name, installed := d.host.PluginName(instanceID)
	if !installed {
		name = d.tr("暂不可用")
	}
	ui.Box().Key("plugin-sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
	ui.Row().Key("plugin").Style(style.Padding(7, 0, 0, 0), style.Gap(6), style.Align(style.Center)).Children(func() {
		k.Icon(desktopkit.IconPlugins, 14).Style(style.TextColor(k.Color("foreground-icon-secondary")), style.NoShrink(true)).AccessHidden(true)
		k.Text(name, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).
			Style(style.Grow(1), style.MinWidth(0)).Tooltip(name)
		k.Button(d.tr("插件设置"), desktopkit.ButtonProps{
			Variant: desktopkit.Link, Size: desktopkit.SizeSmall, Disabled: !installed,
		}).Key("settings").Description(name).Style(style.NoShrink(true), style.MinHeight(26)).OnClick(func() {
			d.host.OpenPlugin(instanceID)
		})
	})
}
