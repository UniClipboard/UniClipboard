package desktopui

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

func (d *viewState) syncChannelOverview(k desktopkit.Kit, width float32, local bool) {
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
				d.openPluginSettings("")
			})
		})
		if len(d.syncChannels) == 0 {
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

			for start := 0; start < len(d.syncChannels); start += columns {
				items := d.syncChannels[start:min(start+columns, len(d.syncChannels))]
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

func (d *viewState) syncChannelCard(k desktopkit.Kit, ch desktopmodel.SyncChannel, local bool) {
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

					if icon := d.syncPluginImage(ch.ID); icon != nil {
						ui.Image(func() ui.ImageSource { return icon }).Fit(ui.Contain).Key("icon").Style(s.Width(18), s.Height(18), s.NoShrink(true)).AccessHidden(true)
					}

					k.Text(d.channelDisplayName(ch.ID), desktopkit.TextProps{Emphasized: true, Truncate: true}).Key("name").Style(s.MinWidth(0))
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
				d.openPluginSettings(ch.ID)
			})
		})
	})
}

func (d *viewState) syncChannelLinks(ch desktopmodel.SyncChannel) string {
	var links []string
	label := "关联设备：%s"
	if ch.ExternalChannels {
		label = "外部渠道：%s"
		for _, external := range d.channels {
			if external.backendID == ch.ID {
				links = append(links, external.name)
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
