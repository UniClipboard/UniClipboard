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

func (d *Page) syncChannelOverview(k desktopkit.Kit, width float32, local bool) {
	title := d.tr("同步渠道管理")
	if local {
		title = d.tr("同步渠道运行概览")
	}
	subtitle := fmt.Sprintf(d.tr("%d 个渠道运行中"), len(d.runningSyncChannels()))
	deviceSectionCard(k).Style(s.Gap(14)).Children(func() {

		deviceSectionHeader(k, title, subtitle, func() {
			var variant desktopkit.ButtonVariant
			if local {
				variant = desktopkit.Link
			}

			k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: variant, Size: desktopkit.SizeSmall}).Key("plugins").OnClick(func() {
				d.host.OpenPlugin("")
			})
		})
		if len(d.actions.Pairing.Channels) == 0 {
			k.ContentUnavailable(desktopkit.ContentUnavailableProps{
				Icon: desktopkit.IconPackage, Title: d.tr("当前没有运行中的同步渠道（仅本地历史模式）"),
			}, nil).Key("empty")
			return
		}

		columns := 1
		if width >= 580 {
			columns = 2
		}
		ui.Column().Key("grid").Style(s.Gap(12)).Children(func() {

			for start := 0; start < len(d.actions.Pairing.Channels); start += columns {
				items := d.actions.Pairing.Channels[start:min(start+columns, len(d.actions.Pairing.Channels))]
				ui.Row().Key(items[0].ID).Style(s.Gap(12), s.Align(s.Stretch)).Children(func() {
					for _, ch := range items {

						d.syncChannelCard(k, ch, local)
					}
					if len(items) < columns {
						ui.Box().Key("space").Style(s.Grow(1), s.Basis(0))
					}
				})
			}
		})
	})
}

func (d *Page) syncChannelCard(k desktopkit.Kit, ch desktopmodel.SyncChannel, local bool) {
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

	deviceSubCard(k).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(10)).Children(func() {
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

			d.inlineBadge(k, d.tr("需重启"), desktopkit.StatusWarning).Style(s.AlignSelf(s.Start))
		}
		if local {
			return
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

func (d *Page) externalChannelDetail(k desktopkit.Kit, id string) {
	ch := d.channelByID(id)
	if ch == nil {
		return
	}
	busy := d.host.ShowBusy()
	ui.Column().Key("ext-ch-detail").Style(s.Gap(16)).Children(func() {
		d.channelHeader(k, ch, busy)

		if d.renaming {
			d.inlineRenameBox(k, d.tr("渠道名称"), "", "", false, func(val string) {
				if val != "" && !d.host.Busy() {
					d.updateLiveChannel(d.actions.RenameChannel(ch.ID, ch.Revision, val))
				}

			})
		}

		if ch.LastError != "" {
			ui.Row().Key("ch-err").Style(s.Padding(10, 14), s.Radius(12), s.Gap(8), s.Align(s.Center), s.Background(k.Color("notification-error-background")), s.BorderWidth(1), s.BorderColor(k.Color("text-error-primary").Alpha(0.30))).Children(func() {
				k.Text(d.bindingErrorLabel(ch.LastError), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Style(s.TextColor(k.Color("notification-error-foreground")))
			})
		}

		// Controls Card

		deviceSectionCard(k).Style(s.Gap(12)).Children(func() {
			deviceSectionHeader(k, d.tr("渠道控制"), d.tr("外部渠道无法提供 Unic 设备身份证明，因此没有设备指纹，也不共享设备级信任。"), nil)

			ui.Column().Key("box").Style(s.Radius(12), s.Background(k.SubtleCardSurface()), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Overflow(s.Clip)).Children(func() {
				ui.Row().Key("row-en").Style(s.Padding(12, 14), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Column().Key("info").Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						k.Text(d.tr("启用此渠道同步"), desktopkit.TextProps{Emphasized: true})
						k.Text(d.tr("关闭后停止经此外部渠道收发内容"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
					})
					en := ui.NewSignal(ch.Enabled)
					k.Switch(en, desktopkit.SwitchProps{Label: d.tr("启用此渠道同步"), Disabled: busy}).Key("sw-en")
					ui.Watch(en.Get, func(changed, _ bool) {
						if changed != ch.Enabled && !d.host.Busy() {
							d.updateLiveChannel(d.actions.EnableChannel(ch.ID, ch.Revision, changed))
						}
					})
				})

				ui.Box().Key("sep").Style(s.Height(1), s.Background(k.Color("separator-border")))
				ui.Row().Key("row-auto").Style(s.Padding(12, 14), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Column().Key("info").Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						k.Text(d.tr("收到时自动写入剪贴板"), desktopkit.TextProps{Emphasized: true})
						k.Text(d.tr("开启后来自此渠道的内容会自动应用到系统剪贴板"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
					})
					aa := ui.NewSignal(ch.AutoApply)
					k.Switch(aa, desktopkit.SwitchProps{Label: d.tr("收到时自动写入剪贴板"), Disabled: busy || !ch.Enabled}).Key("sw-auto")
					ui.Watch(aa.Get, func(changed, _ bool) {
						if changed != ch.AutoApply && !d.host.Busy() {
							d.updateLiveChannel(d.actions.AutoApply(ch.ID, ch.Revision, changed))
						}
					})
				})
			})
		})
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

func (d *Page) channelHeader(k desktopkit.Kit, ch *desktopmodel.ExternalChannel, busy bool) {
	// Hero Card

	deviceSectionCard(k).Children(func() {
		ui.Row().Key("hero-row").Style(s.Wrap(true), s.Gap(14), s.Align(s.Center)).Children(func() {
			ui.Row().Key("left").Style(s.Gap(14), s.Align(s.Center), s.Grow(1), s.MinWidth(220)).Children(func() {
				d.externalChannelIconTile(k, ch.BackendID, 54, true)
				ui.Column().Key("meta").Style(s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Row().Key("name-row").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
						k.Text(ch.Name, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true, Truncate: true}).Key("name").Style(s.MinWidth(0))
						rb := ui.ButtonBase().Key("rename").Label(d.tr("重命名")).Tooltip(d.tr("重命名")).Style(s.Width(26), s.Height(26), s.Radius(7), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true))

						rb.Style(s.Hover(s.Background(k.Color("background-secondary-hover"))))
						rb.Children(func() { k.Icon(desktopkit.IconEdit, 13).Style(s.TextColor(k.Color("foreground-icon-secondary"))) })

						rb.OnClick(func() {
							defer d.host.Publish()
							d.renaming, d.renameValue = true, ch.Name
						})
						stText, stTone := d.tr("已停用"), desktopkit.StatusNeutral
						if ch.Enabled {
							stText, stTone = d.tr("已启用"), desktopkit.StatusPositive
						}

						d.statusPill(k, stText, stTone)
					})
					ui.Row().Key("specs").Style(s.Wrap(true), s.Gap(7), s.Align(s.Center)).Children(func() {
						deviceSpecChip(k, "", d.tr("类型"), d.tr("外部渠道"), false)

						deviceSpecChip(k, "", d.tr("来源插件"), ch.BackendID, false)
					})
				})
			})

			deviceOutlineDangerButton(k, d.tr("移除渠道"), busy).OnClick(func() { d.removeExternalChannel(ch) })
		})
	})

}
