package desktopui

import (
	"fmt"
	"strconv"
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

func (d *viewState) devicesSidebar(c *ui.Context, k desktopkit.Kit, announcement, inSidebar bool) {
	sidebarBg := k.Color("background-secondary-default")
	root := ui.Column(c).Grow(1).MinHeight(0).Gap(0).
		Role(ui.RoleNavigation).Label(d.tr("设备管理"))
	if inSidebar {
		// SplitView contributes 8 DIP on the leading edge; 4 DIP here yields the
		// same symmetric 12-DIP grid as desktopkit.SidebarNav.
		root.Padding(4, 0, 4, 4)
	} else {
		root.Padding(12, 0, 12, 12)
	}

	root.Children(func() {
		k.Scroll(c.Key("roster")).Grow(1).MinHeight(0).Gap(14).Padding(0, 12, 0, 0).Children(func() {
			d.renderPendingNavRow(c.Key("pending-sec"), k)
			d.renderMyDevicesSection(c.Key("my-devices"), k, sidebarBg)
			d.renderExternalChannelsSection(c.Key("external-channels"), k)
			if len(d.candidates) > 0 {
				d.renderCandidatesSection(c.Key("candidates"), k)
			}
		})

		if announcement {
			slot := ui.Column(c.Key("announcement-slot")).Shrink(0).Padding(0, 12, 0, 0)
			slot.Children(func() {
				if res := d.sidebarAnnouncement(c.Key("sidebar-announcement"), k); res.Present {
					res.Margin(8, 0, 4, 0)
				}
			})
		}

		ui.Box(c.Key("footer-sep")).Height(1).Shrink(0).Background(k.Color("separator-border")).Margin(6, 12, 6, 0)
		ui.Column(c.Key("footer-wrap")).Shrink(0).Padding(0, 12, 4, 0).Children(func() {
			d.renderChannelsFooter(c, k)
		})
	})
}

func (d *viewState) renderMyDevicesSection(c *ui.Context, k desktopkit.Kit, sidebarBg ui.Color) {
	ui.Column(c).Gap(2).Shrink(0).Children(func() {
		d.deviceSideHeading(c, k, "我的设备", len(d.devices))
		for _, v := range d.devices {
			status, tone, _ := d.deviceAggregateStatus(v)
			_, osKind := deviceCategoryAndOS(v)
			sub := d.deviceOSLabel(osKind)
			if v.id == "local" {
				sub += " · " + d.tr("本机")
			} else {
				sub += " · " + status
			}
			name := v.displayName()
			selected := d.deviceList.Value == v.id
			row := deviceSideRow(c, k, v.id, name, sub, selected)
			ringBg := deviceSideRowBg(k, sidebarBg, selected, row.Hovered())
			row.Children(func() {
				d.renderDeviceAvatar(c.Key("avatar"), k, v, 28, ringBg)
				d.deviceSideLabel(c, k, name, sub, selected)
				deviceSideStatusDot(c.Key("status-dot"), k, tone)
			})
			if row.Clicked() {
				d.selectDeviceDetail(v.id)
			}
		}
	})
}

func (d *viewState) renderExternalChannelsSection(c *ui.Context, k desktopkit.Kit) {
	ui.Column(c).Gap(2).Shrink(0).Children(func() {
		d.deviceSideHeading(c, k, "外部渠道", len(d.channels))
		for _, ch := range d.channels {
			id := "channel:" + ch.id
			provider := ch.backendID
			if backend := d.syncChannelByID(ch.backendID); backend != nil && backend.implementationID != "" {
				provider = backend.implementationID
			}
			sub := provider + " · " + d.tr("第三方")
			selected := d.deviceList.Value == id
			row := deviceSideRow(c, k, id, ch.name, sub, selected)
			row.Children(func() {
				d.externalChannelIconTile(c.Key("avatar"), k, ch.backendID, 28, false)
				d.deviceSideLabel(c, k, ch.name, sub, selected)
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
}

func (d *viewState) renderCandidatesSection(c *ui.Context, k desktopkit.Kit) {
	ui.Column(c).Gap(2).Shrink(0).Children(func() {
		d.deviceSideHeading(c, k, "可能认识", len(d.candidates))
		for _, candidate := range d.candidates {
			id := "candidate:" + candidate.id
			sub := fmt.Sprintf(d.tr("由 %s 介绍"), candidate.introducer)
			selected := d.deviceList.Value == id
			row := deviceSideRow(c, k, id, candidate.name, sub, selected)
			row.Children(func() {
				d.deviceIconTile(c.Key("avatar"), k, candidate.icon, 28, false, false)
				d.deviceSideLabel(c, k, candidate.name, sub, selected)
				deviceSideStatusDot(c.Key("status-dot"), k, desktopkit.StatusNeutral)
			})
			if row.Clicked() {
				d.selectDeviceDetail(id)
			}
		}
	})
}

func (d *viewState) renderPendingNavRow(c *ui.Context, k desktopkit.Kit) {
	names := make([]string, 0, len(d.pending))
	for _, p := range d.pending {
		names = append(names, p.name)
	}
	subtitle := d.tr("暂无待批准请求")
	if len(names) > 0 {
		subtitle = strings.Join(names, "、")
	}
	selected := strings.HasPrefix(d.deviceList.Value, "pending:")
	warning := len(names) > 0

	row := ui.ButtonBase(c.Key(pendingQueue)).Label(d.tr("待批准请求")).Description(subtitle).
		Height(30).MinWidth(0).Padding(0, 8).Gap(8).Radius(8).AlignItems(ui.Center).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	row.AccessSelected(selected)
	hovered := row.Hovered()
	applyDeviceSideNavSurface(row, k, selected, hovered)

	iconColor := k.Color("foreground-icon-secondary")
	labelWeight := 400
	switch {
	case selected:
		labelWeight = 500
		if k.Dark {
			iconColor = k.Color("accent-400")
		} else {
			iconColor = k.Color("accent-600")
		}
	case warning:
		iconColor = k.Color("status-yellow-text")
	case hovered:
		iconColor = k.Color("foreground-icon-primary")
	}

	row.Children(func() {
		k.Icon(c.Key("icon"), desktopkit.IconShield, 16).TextColor(iconColor).Shrink(0).AccessHidden(true)
		ui.Text(c.Key("label"), d.tr("待批准请求")).FontSize(13).FontWeight(labelWeight).
			TextColor(k.Color("text-primary")).SingleLine().Grow(1).MinWidth(0)
		if warning {
			ui.Row(c.Key("badge")).MinWidth(18).Height(18).Padding(0, 5).Radius(9).
				Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
				Background(k.Color("status-yellow-text")).Children(func() {
				ui.Text(c.Key("t"), strconv.Itoa(len(names))).FontSize(11).FontWeight(600).
					FontFeatures("tnum").TextColor(ui.RGB(255, 255, 255)).SingleLine()
			})
		} else {
			countWeight := 400
			if selected {
				countWeight = 500
			}
			ui.Text(c.Key("count"), "0").FontSize(11).FontWeight(countWeight).FontFeatures("tnum").
				TextColor(k.Color("text-secondary")).SingleLine().Shrink(0).AccessHidden(true)
		}
	})
	if row.Clicked() {
		d.selectDeviceDetail(pendingQueue)
	}
}

func (d *viewState) renderChannelsFooter(c *ui.Context, k desktopkit.Kit) {
	running := d.runningSyncChannels()
	title := d.tr("同步渠道运行状态")
	subtitle := fmt.Sprintf(d.tr("%d 个渠道运行中"), len(running))
	selected := d.deviceList.Value == channelsOverview

	footer := ui.ButtonBase(c.Key(channelsOverview)).Column().Label(title).Description(subtitle).
		MinWidth(0).Padding(8, 10).Gap(5).Radius(8).AlignItems(ui.Stretch).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	footer.AccessSelected(selected)
	switch {
	case selected && k.Dark:
		footer.Background(k.Color("text-primary").Alpha(.095)).Border(1, k.Color("accent-400").Alpha(.45))
	case selected:
		footer.Background(k.Color("background-primary-default")).Border(1, k.Color("accent-500")).
			Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
	case footer.Hovered():
		footer.Background(deviceCardBg(k)).Border(1, deviceCardBorderHover(k))
	default:
		footer.Background(deviceCardBg(k)).Border(1, deviceCardBorder(k))
	}

	footer.Children(func() {
		titleColor := k.Color("text-secondary")
		if selected {
			titleColor = k.Color("text-primary")
		}
		ui.Row(c.Key("top")).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c.Key("title"), title).FontSize(11).FontWeight(600).
				TextColor(titleColor).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c.Key("count"), fmt.Sprintf("· %d", len(running))).FontSize(11).FontFeatures("tnum").
				TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
			k.Icon(c.Key("chev"), desktopkit.IconChevronRight, 12).
				TextColor(k.Color("foreground-icon-tertiary")).Shrink(0).AccessHidden(true)
		})
		if len(running) == 0 {
			ui.Text(c.Key("none"), subtitle).FontSize(11).TextColor(k.Color("text-tertiary")).SingleLine()
		} else {
			ch := running[0]
			ui.Row(c.Key("channels")).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				deviceSideStatusDot(c.Key("dot"), k, desktopkit.StatusPositive)
				ui.Text(c.Key("name"), d.channelDisplayName(ch.id)).FontSize(11.5).FontWeight(500).
					TextColor(k.Color("text-primary")).SingleLine().Grow(1).MinWidth(0)
				if len(running) > 1 {
					ui.Text(c.Key("more"), fmt.Sprintf("+%d", len(running)-1)).FontSize(11).FontFeatures("tnum").
						TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
				}
			})
		}
	})
	if footer.Clicked() {
		d.selectDeviceDetail(channelsOverview)
	}
}

func applyDeviceSideNavSurface(row ui.Element, k desktopkit.Kit, selected, hovered bool) {
	switch {
	case selected && k.Dark:
		row.Background(k.Color("text-primary").Alpha(.095)).Border(1, ui.Transparent)
	case selected:
		row.Background(k.Color("background-primary-default")).
			Border(1, k.Color("separator-border")).
			Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
	case hovered && k.Dark:
		row.Background(k.Color("text-primary").Alpha(.045)).Border(1, ui.Transparent)
	case hovered:
		row.Background(k.Color("background-secondary-hover")).Border(1, ui.Transparent)
	default:
		row.Border(1, ui.Transparent)
	}
}

func deviceSideRowBg(k desktopkit.Kit, sidebarBg ui.Color, selected, hovered bool) ui.Color {
	switch {
	case selected && k.Dark:
		return sidebarBg.MixOklab(k.Color("text-primary"), 0.095)
	case selected:
		return k.Color("background-primary-default")
	case hovered && k.Dark:
		return sidebarBg.MixOklab(k.Color("text-primary"), 0.045)
	case hovered:
		return k.Color("background-secondary-hover")
	default:
		return sidebarBg
	}
}

func deviceSideRow(c *ui.Context, k desktopkit.Kit, id, name, subtitle string, selected bool) ui.Element {
	row := ui.ButtonBase(c.Key(id)).Label(name).Description(subtitle).
		MinHeight(42).MinWidth(0).Padding(5, 8).Gap(10).Radius(8).AlignItems(ui.Center).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	row.AccessSelected(selected)
	applyDeviceSideNavSurface(row, k, selected, row.Hovered())
	return row
}

func (d *viewState) sideCountPill(c *ui.Context, k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, _ := statusPillColors(k, tone)
	return ui.Row(c).MinWidth(20).Height(19).Padding(0, 6).Radius(9.5).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
		Background(bg).Children(func() {
		k.Text(c.Key("lbl"), text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).TextColor(fg)
	})
}

func (d *viewState) deviceSideLabel(c *ui.Context, k desktopkit.Kit, title, subtitle string, selected bool) {
	titleWeight := 500
	if selected {
		titleWeight = 600
	}
	ui.Column(c.Key("label")).Grow(1).MinWidth(0).Gap(1).Children(func() {
		ui.Text(c.Key("title"), title).FontSize(13).FontWeight(titleWeight).
			TextColor(k.Color("text-primary")).SingleLine().MinWidth(0)
		ui.Text(c.Key("subtitle"), subtitle).FontSize(11).
			TextColor(k.Color("text-secondary")).SingleLine().MinWidth(0)
	})
}

func (d *viewState) deviceSideHeading(c *ui.Context, k desktopkit.Kit, title string, count int) {
	ui.Row(c.Key("heading")).AlignItems(ui.Center).Height(24).Padding(0, 8, 0, 8).Gap(4).Children(func() {
		ui.Text(c.Key("t"), d.tr(title)).FontSize(11).FontWeight(600).
			TextColor(k.Color("text-tertiary")).SingleLine().Grow(1).Role(ui.RoleHeading).Level(2)
		ui.Text(c.Key("n"), strconv.Itoa(count)).FontSize(11).FontFeatures("tnum").
			TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
	})
}

func deviceSideStatusDot(c *ui.Context, k desktopkit.Kit, tone desktopkit.StatusTone) {
	_, _, dot := statusPillColors(k, tone)
	ui.Box(c).Size(7, 7).Radius(3.5).Background(dot).Shrink(0).AccessHidden(true)
}
