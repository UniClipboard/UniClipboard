package desktopui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

const (
	pendingQueue        = "pending:queue"
	channelsOverview    = "channels:overview"
	devicesSidebarWidth = 268
)

func (d *viewState) selectDeviceDetail(id string) {
	d.deviceList.Value, d.deviceDetailOpen = id, true
	d.renaming, d.deviceNote = false, ""
	if d.compact {
		d.sidebarHidden = true
	}
}

func (d *viewState) devicesSidebar(c *ui.Context, k desktopkit.Kit, announcement bool) {
	sidebarBg := k.Color("background-secondary-default")
	accentBg, _ := deviceAccentSurface(k)
	ui.Column(c).Grow(1).MinHeight(0).Gap(0).
		Role(ui.RoleNavigation).Label(d.tr("设备管理")).Children(func() {
		ui.Column(c.Key("body")).Grow(1).MinHeight(0).Gap(10).Padding(10, 10, 10, 10).Children(func() {
			names := make([]string, 0, len(d.pending))
			for _, p := range d.pending {
				names = append(names, p.name)
			}
			subtitle := d.tr("暂无待批准请求")
			if len(names) > 0 {
				subtitle = strings.Join(names, "、")
			}
			pendingSelected := strings.HasPrefix(d.deviceList.Value, "pending:")
			pendingWarning := len(names) > 0
			pending := deviceSideRow(c, k, pendingQueue, d.tr("待批准请求"), subtitle, pendingSelected, pendingWarning)
			pending.Children(func() {
				iconBg := k.Color("background-tertiary-default")
				iconFg := k.Color("foreground-icon-secondary")
				if pendingWarning {
					iconBg, iconFg, _ = statusPillColors(k, desktopkit.StatusWarning)
				} else if pendingSelected {
					iconBg, _ = deviceAccentSurface(k)
					iconFg = k.Color("accent-500")
				}
				ui.Row(c.Key("icon-box")).Size(34, 34).Radius(9).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
					Background(iconBg).AccessHidden(true).Children(func() {
					k.Icon(c, desktopkit.IconShield, 16).TextColor(iconFg).AccessHidden(true)
				})
				d.deviceSideLabel(c, k, d.tr("待批准请求"), subtitle)
				tone := desktopkit.StatusNeutral
				if pendingWarning {
					tone = desktopkit.StatusWarning
				}
				d.sideCountPill(c.Key("count"), k, fmt.Sprint(len(names)), tone)
			})
			if pending.Clicked() {
				d.selectDeviceDetail(pendingQueue)
			}

			k.Scroll(c.Key("roster")).Grow(1).MinHeight(0).Gap(14).Padding(0, 2, 0, 0).Children(func() {
				ui.Column(c.Key("my-devices")).Gap(3).Children(func() {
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
						selected := d.deviceList.Value == v.id
						ringBg := sidebarBg
						if selected {
							ringBg = accentBg
						}
						row := deviceSideRow(c, k, v.id, name, sub, selected, false)
						row.Children(func() {
							d.renderDeviceAvatar(c.Key("avatar"), k, v, 34, ringBg)
							d.deviceSideLabel(c, k, name, sub)
							if v.id == "local" {
								d.inlineBadge(c.Key("local"), k, d.tr("本机"), desktopkit.StatusPositive)
							} else {
								deviceSideStatusDot(c.Key("status-dot"), k, tone)
							}
						})
						if row.Clicked() {
							d.selectDeviceDetail(v.id)
						}
					}
				})
				ui.Column(c.Key("external-channels")).Gap(3).Children(func() {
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
							d.externalChannelIconTile(c.Key("avatar"), k, ch.backendID, 34, false)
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
					ui.Column(c.Key("candidates")).Gap(3).Children(func() {
						d.deviceSideHeading(c, k, "可能认识", len(d.candidates))
						for _, candidate := range d.candidates {
							id := "candidate:" + candidate.id
							sub := fmt.Sprintf(d.tr("由 %s 介绍"), candidate.introducer)
							row := deviceSideRow(c, k, id, candidate.name, sub, d.deviceList.Value == id, false)
							row.Children(func() {
								d.deviceIconTile(c.Key("avatar"), k, candidate.icon, 34, false, false)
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
		})

		ui.Box(c.Key("footer-sep")).Height(1).Background(k.Color("separator-border"))
		ui.Box(c.Key("footer-wrap")).Padding(10, 10, 10, 10).Children(func() {
			running := d.runningSyncChannels()
			title := d.tr("同步渠道运行状态")
			subtitle := fmt.Sprintf(d.tr("%d 个渠道运行中"), len(running))
			footer := deviceSideRow(c, k, channelsOverview, title, subtitle, d.deviceList.Value == channelsOverview, false)
			footer.Padding(9, 10).Gap(8)
			footer.Children(func() {
				ui.Column(c.Key("info")).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c.Key("top")).Gap(6).AlignItems(ui.Center).Children(func() {
						k.Text(c.Key("title"), title, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true, Truncate: true}).MinWidth(0)
						k.Text(c.Key("count"), fmt.Sprintf("· %d", len(running)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Shrink(0)
					})
					if len(running) == 0 {
						k.Text(c.Key("none"), subtitle, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary, Truncate: true})
					} else {
						ui.Row(c.Key("channels")).Gap(8).AlignItems(ui.Center).Children(func() {
							limit := min(len(running), 2)
							for i := 0; i < limit; i++ {
								ch := running[i]
								ui.Row(c.Key(ch.id)).Gap(5).AlignItems(ui.Center).MinWidth(0).Children(func() {
									deviceSideStatusDot(c.Key("dot"), k, desktopkit.StatusPositive)
									k.Text(c.Key("name"), d.channelDisplayName(ch.id), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true, Truncate: true}).MinWidth(0)
								})
							}
							if len(running) > limit {
								k.Text(c.Key("more"), fmt.Sprintf("+%d", len(running)-limit), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Shrink(0)
							}
						})
					}
				})
				k.Icon(c.Key("chev"), desktopkit.IconChevronRight, 13).TextColor(k.Color("foreground-icon-tertiary")).Shrink(0).AccessHidden(true)
			})
			if footer.Clicked() {
				d.selectDeviceDetail(channelsOverview)
			}
		})
	})
}

func deviceSideRow(c *ui.Context, k desktopkit.Kit, id, name, subtitle string, selected, warning bool) ui.Element {
	row := ui.ButtonBase(c.Key(id)).Label(name).Description(subtitle).
		MinHeight(46).MinWidth(0).Padding(7, 9).Gap(9).Radius(10).AlignItems(ui.Center).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	row.AccessSelected(selected)
	switch {
	case selected && warning:
		bg, _, fg := deviceWarnBannerSurface(k)
		row.Background(bg).Border(1.5, fg)
	case selected:
		bg, edge := deviceAccentSurface(k)
		row.Background(bg).Border(1, edge)
	case warning:
		bg, edge, _ := deviceWarnBannerSurface(k)
		row.Background(bg).Border(1, edge)
	case id == channelsOverview:
		row.Background(deviceCardBg(k)).Border(1, deviceCardBorder(k))
		if row.Hovered() {
			row.Background(k.Color("background-secondary-hover")).Border(1, deviceCardBorderHover(k))
		}
	case row.Hovered():
		row.Background(k.Color("background-secondary-hover")).Border(1, ui.Transparent)
	default:
		row.Border(1, ui.Transparent)
	}
	return row
}

func (d *viewState) sideCountPill(c *ui.Context, k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, _ := statusPillColors(k, tone)
	return ui.Row(c).MinWidth(20).Height(19).Padding(0, 6).Radius(9.5).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
		Background(bg).Children(func() {
		k.Text(c.Key("lbl"), text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).TextColor(fg)
	})
}

func (d *viewState) deviceSideLabel(c *ui.Context, k desktopkit.Kit, title, subtitle string) {
	ui.Column(c.Key("label")).Grow(1).MinWidth(0).Gap(2).Children(func() {
		k.Text(c.Key("title"), title, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true})
		k.Text(c.Key("subtitle"), subtitle, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true})
	})
}

func (d *viewState) deviceSideHeading(c *ui.Context, k desktopkit.Kit, title string, count int) {
	ui.Row(c.Key("heading")).Padding(0, 9, 2, 9).Gap(6).Children(func() {
		k.Text(c, d.tr(title), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary, Emphasized: true}).Grow(1)
		k.Text(c, fmt.Sprint(count), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
	})
}

func deviceSideStatusDot(c *ui.Context, k desktopkit.Kit, tone desktopkit.StatusTone) {
	_, _, dot := statusPillColors(k, tone)
	ui.Box(c).Size(7, 7).Radius(3.5).Background(dot).Shrink(0).AccessHidden(true)
}
