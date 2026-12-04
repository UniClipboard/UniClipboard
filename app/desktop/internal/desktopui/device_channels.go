package desktopui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func (d *viewState) syncChannelOverview(c *ui.Context, k desktopkit.Kit, width float32, local bool) {
	title := d.tr("同步渠道管理")
	if local {
		title = d.tr("同步渠道运行概览")
	}
	ui.Column(c).Gap(10).Children(func() {
		ui.Row(c.Key("heading")).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key("summary")).Grow(1).Gap(3).Children(func() {
				k.Text(c, title, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true})
				k.Text(c, fmt.Sprintf(d.tr("%d 个渠道运行中"), len(d.runningSyncChannels())), footnote)
			})
			if k.Button(c.Key("plugins"), d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).Clicked() {
				d.openPluginSettings("")
			}
		})
		if len(d.syncChannels) == 0 {
			k.ContentUnavailable(c.Key("empty"), desktopkit.ContentUnavailableProps{
				Icon: desktopkit.IconPackage, Title: d.tr("当前没有运行中的同步渠道（仅本地历史模式）"),
			}, nil)
			return
		}

		columns := 1
		if width >= 620 {
			columns = 2
		}
		for start := 0; start < len(d.syncChannels); start += columns {
			items := d.syncChannels[start:min(start+columns, len(d.syncChannels))]
			ui.Row(c.Key(items[0].id)).Gap(10).AlignItems(ui.Stretch).Children(func() {
				for _, ch := range items {
					d.syncChannelCard(c.Key(ch.id), k, ch, local)
				}
				if len(items) < columns {
					ui.Box(c.Key("space")).Grow(1).Basis(0)
				}
			})
		}
	})
}

func (d *viewState) syncChannelCard(c *ui.Context, k desktopkit.Kit, ch syncChannel, local bool) {
	tone := desktopkit.StatusNeutral
	switch ch.state {
	case "running":
		tone = desktopkit.StatusPositive
	case "unavailable":
		tone = desktopkit.StatusCritical
	case "restarting":
		tone = desktopkit.StatusWarning
	}
	var kinds []string
	if !ch.noText {
		kinds = append(kinds, d.tr("文本"))
	}
	if !ch.noImages {
		kinds = append(kinds, d.tr("图片"))
	}
	if !ch.noFiles {
		kinds = append(kinds, d.tr("文件"))
	}
	if len(kinds) == 0 {
		kinds = append(kinds, d.tr("无"))
	}

	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(12).Gap(8).Radius(12).
		Background(deviceCardBg(k)).Border(1, deviceCardBorder(k)).Children(func() {
		ui.Row(c.Key("top")).Gap(8).AlignItems(ui.Center).Children(func() {
			if icon := d.syncPluginImage(ch.id); icon != nil {
				ui.Image(c.Key("icon"), icon).Size(22, 22).Fit(ui.Contain).Shrink(0).AccessHidden(true)
			} else {
				k.Icon(c.Key("icon"), desktopkit.IconPackage, 18).Shrink(0).AccessHidden(true)
			}
			k.Text(c.Key("name"), d.channelDisplayName(ch.id), desktopkit.TextProps{Emphasized: true, Truncate: true}).Grow(1).MinWidth(0)
			d.statusPill(c.Key("state"), k, d.channelStateLabel(ch.state), tone).Shrink(0)
		})
		k.Text(c.Key("implementation"), ch.implementationID, footnote)
		k.Text(c.Key("content-types"), strings.Join(kinds, " · "), footnote)
		if ch.restart {
			d.inlineBadge(c.Key("restart"), k, d.tr("需重启"), desktopkit.StatusWarning).AlignSelf(ui.Start)
		}
		if local {
			return
		}
		var links []string
		label := "关联设备：%s"
		if ch.externalChannels {
			label = "外部渠道：%s"
			for _, external := range d.channels {
				if external.backendID == ch.id {
					links = append(links, external.name)
				}
			}
		} else {
			for _, v := range d.devices {
				if slices.ContainsFunc(v.bindings, func(b deviceBinding) bool {
					return b.state == "authorized" && b.instanceID == ch.id
				}) {
					links = append(links, v.displayName())
				}
			}
		}
		if len(links) == 0 {
			links = append(links, d.tr("无"))
		}
		k.Text(c.Key("links"), fmt.Sprintf(d.tr(label), strings.Join(links, " · ")), footnote)
		if k.Button(c.Key("settings"), d.tr("插件设置"), desktopkit.ButtonProps{
			Variant: desktopkit.Subtle, Icon: desktopkit.IconSettings, Size: desktopkit.SizeSmall,
		}).AlignSelf(ui.Start).Clicked() {
			d.openPluginSettings(ch.id)
		}
	})
}
