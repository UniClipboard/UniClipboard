package devices

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

func (d *Page) syncChannelOverview(k desktopkit.Kit) {
	ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
		k.Text(fmt.Sprintf(d.tr("%d 个渠道运行中"), len(d.runningSyncChannels())), footnote).Style(s.Grow(1), s.MinWidth(0))
		k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("plugins").OnClick(func() {
			d.host.OpenPlugin("")
		})
	})
	if len(d.actions.Pairing.Channels) == 0 {
		k.ContentUnavailable(desktopkit.ContentUnavailableProps{
			Icon: desktopkit.IconPackage, Title: d.tr("当前没有运行中的同步渠道（仅本地历史模式）"),
		}, nil).Key("empty")
	}
	for _, ch := range d.actions.Pairing.Channels {
		d.syncChannelCard(k, ch)
	}
}

func (d *Page) syncChannelCard(k desktopkit.Kit, ch desktopmodel.SyncChannel) {
	tone := desktopkit.StatusNeutral
	switch ch.State {
	case "running":
		tone = desktopkit.StatusPositive
	case "unavailable":
		tone = desktopkit.StatusCritical
	case "restarting":
		tone = desktopkit.StatusWarning
	}
	var kinds []string
	if !ch.NoText {
		kinds = append(kinds, d.tr("文本"))
	}
	if !ch.NoImages {
		kinds = append(kinds, d.tr("图片"))
	}
	if !ch.NoFiles {
		kinds = append(kinds, d.tr("文件"))
	}
	if len(kinds) == 0 {
		kinds = append(kinds, d.tr("无"))
	}

	deviceSubCard(k).Key(ch.ID).Style(s.MinWidth(0), s.Gap(10), s.NoShrink(true)).Children(func() {
		ui.Row().Key("top").Style(s.Gap(8), s.Align(s.Start)).Children(func() {
			ui.Column().Key("meta").Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Key("title-row").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					if icon := d.host.PluginImage(ch.ID); icon != nil {
						ui.Image(func() ui.ImageSource { return icon }).Fit(ui.Contain).Key("icon").Style(s.Width(18), s.Height(18), s.NoShrink(true)).AccessHidden(true)
					}
					k.Text(d.host.ChannelName(ch.ID), desktopkit.TextProps{Emphasized: true, Truncate: true}).Key("name").Style(s.MinWidth(0))
				})
				meta := strings.Join(kinds, " · ")
				if showImplementationID(ch.ImplementationID) {
					meta = ch.ImplementationID + " · " + meta
				}
				k.Text(meta, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("meta-line")
			})

			d.statusPill(k, d.channelStateLabel(ch.State), tone).Style(s.NoShrink(true))
		})
		if ch.Restart {
			k.InlineBadge(d.tr("需重启"), desktopkit.StatusWarning).Style(s.AlignSelf(s.Start))
		}

		ui.Box().Key("sep").Style(s.Height(1), s.Background(k.Color("separator-border")))
		ui.Row().Key("foot").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			k.Text(d.syncChannelLinks(ch), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("links").Style(s.Grow(1)).Style(s.MinWidth(0))
			k.Button(d.tr("插件设置"), desktopkit.ButtonProps{
				Variant: desktopkit.Link, Size: desktopkit.SizeSmall,
			}).Key("settings").Style(s.Shrink(0)).OnClick(func() {
				d.host.OpenPlugin(ch.ID)
			})
		})
	})
}

func (d *Page) syncChannelLinks(ch desktopmodel.SyncChannel) string {
	var links []string
	label := "关联设备：%s"
	if ch.ExternalChannels {
		label = "外部渠道：%s"
		for _, external := range d.actions.Channels() {
			if external.BackendID == ch.ID {
				links = append(links, external.Name)
			}
		}
	} else {
		for _, v := range d.devices {
			if slices.ContainsFunc(v.bindings, func(b deviceBinding) bool {
				return b.state == "authorized" && b.instanceID == ch.ID
			}) {
				links = append(links, v.displayName())
			}
		}
	}
	if len(links) == 0 {
		links = append(links, d.tr("无"))
	}
	return fmt.Sprintf(d.tr(label), strings.Join(links, " · "))
}

func (d *Page) mapChannelSettings(k desktopkit.Kit, ch *desktopmodel.ExternalChannel) {
	if d.renaming {
		d.inlineRenameBox(k, d.tr("渠道名称"), "", "", false, func(val string) {
			d.updateLiveChannel(d.actions.RenameChannel(ch.ID, ch.Revision, val))
		})
	}
	if ch.LastError != "" {
		k.Text(d.bindingErrorLabel(ch.LastError), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Style(s.TextColor(k.Color("text-error-primary")))
	}
	d.externalChannelControls(k, ch.ID)
	ui.Row().Style(s.Align(s.Center), s.Gap(8), deviceRowDivider(k), s.Padding(10, 0, 0, 0)).Children(func() {
		k.Text(d.tr("外部渠道无法提供 Unic 设备身份证明，因此没有设备指纹，也不共享设备级信任。"), footnote).Style(s.Grow(1), s.MinWidth(0))
		deviceQuietDangerButton(k, d.tr("移除渠道"), d.host.ShowBusy()).OnClick(func() { d.removeExternalChannel(ch) })
	})
}

func (d *Page) removeExternalChannel(ch *desktopmodel.ExternalChannel) {
	if d.host.Busy() {
		return
	}
	description := d.tr("此操作仅从本机移除该外部渠道记录，不影响第三方远端群组状态。")
	if ch.RemoteRevocation {
		description = d.tr("将停用并尝试退出远端群组，退出成功后清除本机记录；若退出失败将保留并标示异常。")
	}
	d.confirmDeviceEdit(d.actions.RemoveChannel(ch.ID), "外部渠道已移除",
		fmt.Sprintf(d.tr("移除外部渠道「%s」？"), ch.Name), description, d.tr("移除渠道"))
}
