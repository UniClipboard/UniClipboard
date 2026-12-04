package desktopui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

const (
	pendingQueue     = "pending:queue"
	channelsOverview = "channels:overview"
)

func (d *viewState) selectDeviceDetail(id string) {
	d.deviceList.Value, d.deviceDetailOpen = id, true
	d.renaming, d.deviceNote = false, ""
	if d.compact {
		d.sidebarHidden = true
	}
}

func (d *viewState) devicesSidebar(c *ui.Context, k desktopkit.Kit, announcement bool) {
	ui.Column(c).Grow(1).MinHeight(0).Gap(8).Padding(6, 10, 8, 4).
		Role(ui.RoleNavigation).Label(d.tr("设备管理")).Children(func() {
		names := make([]string, 0, len(d.pending))
		for _, p := range d.pending {
			names = append(names, p.name)
		}
		subtitle := d.tr("暂无待批准请求")
		if len(names) > 0 {
			subtitle = strings.Join(names, " · ")
		}
		pending := deviceSideRow(c, k, pendingQueue, d.tr("待批准请求"), subtitle, strings.HasPrefix(d.deviceList.Value, "pending:"), len(names) > 0)
		pending.Children(func() {
			k.Icon(c, desktopkit.IconShield, 16).Shrink(0).AccessHidden(true)
			d.deviceSideLabel(c, k, d.tr("待批准请求"), subtitle)
			tone := desktopkit.StatusNeutral
			if len(names) > 0 {
				tone = desktopkit.StatusWarning
			}
			d.inlineBadge(c.Key("count"), k, fmt.Sprint(len(names)), tone)
		})
		if pending.Clicked() {
			d.selectDeviceDetail(pendingQueue)
		}

		k.Scroll(c.Key("roster")).Grow(1).MinHeight(0).Gap(12).Padding(0, 4, 0, 0).Children(func() {
			ui.Column(c.Key("my-devices")).Gap(4).Children(func() {
				d.deviceSideHeading(c, k, "我的设备", len(d.devices))
				for _, v := range d.devices {
					status, tone, _ := d.deviceAggregateStatus(v)
					_, osKind := deviceCategoryAndOS(v)
					sub := d.deviceOSLabel(osKind)
					if v.id == "local" {
						sub += " · " + fmt.Sprintf(d.tr("%d 个渠道运行中"), len(d.runningSyncChannels()))
					} else {
						sub += " · " + status
					}
					name := v.displayName()
					row := deviceSideRow(c, k, v.id, name, sub, d.deviceList.Value == v.id, false)
					row.Children(func() {
						d.renderDeviceAvatar(c.Key("avatar"), k, v, 32, deviceCardBg(k))
						d.deviceSideLabel(c, k, name, sub)
						if v.id == "local" {
							d.inlineBadge(c.Key("local"), k, d.tr("本机"), desktopkit.StatusInfo)
						} else {
							deviceSideStatusDot(c.Key("status-dot"), k, tone)
						}
					})
					if row.Clicked() {
						d.selectDeviceDetail(v.id)
					}
				}
			})
			ui.Column(c.Key("external-channels")).Gap(4).Children(func() {
				d.deviceSideHeading(c, k, "外部渠道", len(d.channels))
				for _, ch := range d.channels {
					id := "channel:" + ch.id
					provider := ch.backendID
					if backend := d.syncChannelByID(ch.backendID); backend != nil && backend.implementationID != "" {
						provider = backend.implementationID
					}
					sub := provider + " · " + d.tr("第三方")
					row := deviceSideRow(c, k, id, ch.name, sub, d.deviceList.Value == id, false)
					row.Children(func() {
						d.externalChannelIconTile(c.Key("avatar"), k, ch.backendID, 32, false)
						d.deviceSideLabel(c, k, ch.name, sub)
						tone := desktopkit.StatusNeutral
						if ch.enabled {
							tone = desktopkit.StatusPositive
						}
						deviceSideStatusDot(c.Key("status-dot"), k, tone)
					})
					if row.Clicked() {
						d.selectDeviceDetail(id)
					}
				}
			})
			if len(d.candidates) > 0 {
				ui.Column(c.Key("candidates")).Gap(4).Children(func() {
					d.deviceSideHeading(c, k, "可能认识", len(d.candidates))
					for _, candidate := range d.candidates {
						id := "candidate:" + candidate.id
						sub := fmt.Sprintf(d.tr("由 %s 介绍"), candidate.introducer)
						row := deviceSideRow(c, k, id, candidate.name, sub, d.deviceList.Value == id, false)
						row.Children(func() {
							d.deviceIconTile(c.Key("avatar"), k, candidate.icon, 32, false, false)
							d.deviceSideLabel(c, k, candidate.name, sub)
							d.inlineBadge(c.Key("candidate"), k, d.tr("候选"), desktopkit.StatusNeutral)
						})
						if row.Clicked() {
							d.selectDeviceDetail(id)
						}
					}
				})
			}
		})

		if announcement {
			d.sidebarAnnouncement(c.Key("sidebar-announcement"), k)
		}
		running := d.runningSyncChannels()
		title := d.tr("同步渠道运行状态")
		subtitle = fmt.Sprintf(d.tr("%d 个渠道运行中"), len(running))
		footer := deviceSideRow(c, k, channelsOverview, title, subtitle, d.deviceList.Value == channelsOverview, false)
		footer.Children(func() {
			k.Icon(c, desktopkit.IconPackage, 16).Shrink(0).AccessHidden(true)
			d.deviceSideLabel(c, k, title, subtitle)
			for i := 0; i < min(len(running), 3); i++ {
				deviceSideStatusDot(c.Key(i), k, desktopkit.StatusPositive)
			}
		})
		if footer.Clicked() {
			d.selectDeviceDetail(channelsOverview)
		}
	})
}

func deviceSideRow(c *ui.Context, k desktopkit.Kit, id, name, subtitle string, selected, warning bool) ui.Element {
	row := ui.ButtonBase(c.Key(id)).Label(name).Description(subtitle).
		MinHeight(44).MinWidth(0).Padding(6, 7).Gap(7).Radius(9).AlignItems(ui.Center).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	row.AccessSelected(selected)
	switch {
	case selected:
		bg, edge := deviceAccentSurface(k)
		row.Background(bg).Border(1, edge)
	case warning:
		bg, edge, _ := deviceWarnBannerSurface(k)
		row.Background(bg).Border(1, edge)
	case id == channelsOverview:
		row.Background(deviceCardBg(k)).Border(1, deviceCardBorder(k))
	case row.Hovered():
		row.Background(k.Color("background-secondary-hover")).Border(1, ui.Transparent)
	default:
		row.Border(1, ui.Transparent)
	}
	return row
}

func (d *viewState) deviceSideLabel(c *ui.Context, k desktopkit.Kit, title, subtitle string) {
	ui.Column(c.Key("label")).Grow(1).MinWidth(0).Gap(2).Children(func() {
		k.Text(c.Key("title"), title, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true})
		k.Text(c.Key("subtitle"), subtitle, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true})
	})
}

func (d *viewState) deviceSideHeading(c *ui.Context, k desktopkit.Kit, title string, count int) {
	ui.Row(c.Key("heading")).Padding(0, 7).Gap(6).Children(func() {
		k.Text(c, d.tr(title), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Grow(1)
		k.Text(c, fmt.Sprint(count), footnote)
	})
}

func deviceSideStatusDot(c *ui.Context, k desktopkit.Kit, tone desktopkit.StatusTone) {
	_, _, dot := statusPillColors(k, tone)
	ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0).AccessHidden(true)
}
