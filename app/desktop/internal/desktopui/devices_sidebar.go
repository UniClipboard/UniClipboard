package desktopui

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

const (
	pendingQueue     = "pending:queue"
	channelsOverview = "channels:overview"
)

func (d *viewState) selectDeviceDetail(id string) {
	d.deviceList.Value, d.deviceDetailOpen = id, true
	d.renaming, d.deviceNote, d.compatPopoverDeviceID = false, "", ""
	if d.compact {
		d.sidebarHidden = true
	}
	d.publishView()
}

func (d *viewState) devicesSidebar(k desktopkit.Kit, inSidebar bool) {
	sidebarBg := k.Color("background-secondary-default")
	root := ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Gap(0)).
		Role(ui.RoleNavigation).Label(d.tr("设备管理"))
	if inSidebar {
		// SplitView contributes 8 DIP on the leading edge; 4 DIP here yields the
		// same symmetric 12-DIP grid as desktopkit.SidebarNav.
		root.Style(s.Padding(4, 0, 4, 4))
	} else {
		root.Style(s.Padding(12, 0, 12, 12))
	}

	root.Children(func() {
		k.Scroll().Key("roster").Style(s.Grow(1), s.MinHeight(0), s.Gap(14), s.Padding(0, 12, 0, 0)).Children(func() {
			ui.DynamicOn(d.updates.peers.Signal().Get, func(_ uint64) {
				d.renderPendingNavRow(k)
				d.renderMyDevicesSection(k, sidebarBg)
				d.renderExternalChannelsSection(k)
				if len(d.candidates) > 0 {
					d.renderCandidatesSection(k)
				}
			})
		})

		ui.Box().Key("footer-sep").Style(s.Height(1), s.NoShrink(true), s.Background(k.Color("separator-border")), s.Margin(6, 12, 6, 0))
		ui.Column().Key("footer-wrap").Style(s.NoShrink(true), s.Padding(0, 12, 4, 0)).Children(func() {
			ui.DynamicOn(d.updates.peers.Signal().Get, func(_ uint64) { d.renderChannelsFooter(k) })
		})
	})
}

func (d *viewState) renderMyDevicesSection(k desktopkit.Kit, sidebarBg s.Color) {
	ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
		d.deviceSideHeading(k, "我的设备", len(d.devices))
		for _, v := range d.devices {
			status, tone, _ := d.deviceAggregateStatus(v)
			_, osKind := deviceCategoryAndOS(v)
			sub := d.deviceOSLabel(osKind)
			if v.id == "local" {
				sub += " · " + d.tr("本机")
			} else {
				sub += " · " + status
			}
			compatTone, compatTip, hasCompat := d.syncCompatibilityBadge(v)
			name := v.displayName()
			selected := d.deviceList.Value == v.id
			row := deviceSideRow(k, v.id, name, sub, selected)
			if hasCompat {
				row.Description(sub + " · " + compatTip)
			}
			hovered := ui.NewSignal(false)
			row.OnHover(hovered.Set)
			ringBg := func() s.Color { return deviceSideRowBg(k, sidebarBg, selected, hovered.Get()) }
			row.Children(func() {
				d.renderDeviceAvatar(k, v, 28, ringBg)
				d.deviceSideLabel(k, name, sub, selected)
				ui.Row().Key("trail").Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					if hasCompat {
						d.deviceUpgradeBadge(k, compatTone, compatTip)
					}
					deviceSideStatusDot(k, tone)
				})
			})
			row.OnClick(func() {
				d.selectDeviceDetail(v.id)
			})
		}
	})
}

func (d *viewState) renderExternalChannelsSection(k desktopkit.Kit) {
	ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
		d.deviceSideHeading(k, "外部渠道", len(d.channels))
		for _, ch := range d.channels {
			id := "channel:" + ch.id
			provider := ch.backendID
			if backend := d.syncChannelByID(ch.backendID); backend != nil && backend.ImplementationID != "" {
				provider = backend.ImplementationID
			}
			sub := provider + " · " + d.tr("第三方")
			selected := d.deviceList.Value == id
			row := deviceSideRow(k, id, ch.name, sub, selected)
			row.Children(func() {
				d.externalChannelIconTile(k, ch.backendID, 28, false)
				d.deviceSideLabel(k, ch.name, sub, selected)
				tone := desktopkit.StatusNeutral
				if ch.enabled {
					tone = desktopkit.StatusPositive
				}
				deviceSideStatusDot(k, tone)
			})
			row.OnClick(func() {
				d.selectDeviceDetail(id)
			})
		}
	})
}

func (d *viewState) renderCandidatesSection(k desktopkit.Kit) {
	ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
		d.deviceSideHeading(k, "可能认识", len(d.candidates))
		for _, candidate := range d.candidates {
			id := "candidate:" + candidate.id
			sub := fmt.Sprintf(d.tr("由 %s 介绍"), candidate.introducer)
			selected := d.deviceList.Value == id
			row := deviceSideRow(k, id, candidate.name, sub, selected)
			row.Children(func() {
				d.deviceIconTile(k, candidate.icon, 28, false, false)
				d.deviceSideLabel(k, candidate.name, sub, selected)
				deviceSideStatusDot(k, desktopkit.StatusNeutral)
			})
			row.OnClick(func() {
				d.selectDeviceDetail(id)
			})
		}
	})
}

func (d *viewState) renderPendingNavRow(k desktopkit.Kit) {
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

	row := ui.ButtonBase().Key(pendingQueue).Label(d.tr("待批准请求")).Description(subtitle).
		Style(s.Height(30), s.MinWidth(0), s.Padding(0, 8), s.Gap(8), s.Radius(8), s.Align(s.Center), s.NoShrink(true)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	row.AccessSelected(selected)
	applyDeviceSideNavSurface(row, k, selected)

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
	}

	row.Children(func() {
		icon := k.Icon(desktopkit.IconShield, 16).Key("icon").
			Style(s.TextColor(iconColor), s.Shrink(0)).AccessHidden(true)
		if !selected && !warning {
			icon.Style(s.GroupHover(s.TextColor(k.Color("foreground-icon-primary"))))
		}
		ui.Text(d.tr("待批准请求")).Key("label").Style(s.FontSize(13), s.FontWeight(s.Weight(labelWeight)), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if warning {
			ui.Row().Key("badge").Style(s.MinWidth(18), s.Height(18), s.Padding(0, 5), s.Radius(9), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Background(k.Color("status-yellow-text"))).Children(func() {
				ui.Text(strconv.Itoa(len(names))).Key("t").Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
			})
		} else {
			countWeight := 400
			if selected {
				countWeight = 500
			}
			ui.Text("0").Key("count").Style(s.FontSize(11), s.FontWeight(s.Weight(countWeight)), s.FontFeatures("tnum"), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.NoShrink(true)).AccessHidden(true)
		}
	})
	row.OnClick(func() {
		d.selectDeviceDetail(pendingQueue)
	})
}

func (d *viewState) renderChannelsFooter(k desktopkit.Kit) {
	running := d.runningSyncChannels()
	title := d.tr("同步渠道运行状态")
	subtitle := fmt.Sprintf(d.tr("%d 个渠道运行中"), len(running))
	selected := d.deviceList.Value == channelsOverview

	footer := ui.ButtonBase().Key(channelsOverview).Style(s.Direction(s.Vertical), s.MinWidth(0), s.Padding(8, 10), s.Gap(5), s.Radius(8), s.Align(s.Stretch), s.NoShrink(true)).Label(title).Description(subtitle).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	footer.AccessSelected(selected)
	switch {
	case selected && k.Dark:
		footer.Style(s.Background(k.Color("text-primary").Alpha(.095))).Style(s.BorderWidth(1), s.BorderColor(k.Color("accent-400").Alpha(.45)))
	case selected:
		footer.Style(s.Background(k.Color("background-primary-default"))).Style(s.BorderWidth(1), s.BorderColor(k.Color("accent-500"))).
			Style(s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: k.Color("sidebar-selection-shadow")}))
	default:
		footer.Style(s.Background(deviceCardBg(k)), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Hover(s.BorderColor(deviceCardBorderHover(k))))
	}

	footer.Children(func() {
		titleColor := k.Color("text-secondary")
		if selected {
			titleColor = k.Color("text-primary")
		}
		ui.Row().Key("top").Style(s.Gap(4), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			ui.Text(title).Key("title").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(titleColor), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Textf("· %d", len(running)).Key("count").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
			k.Icon(desktopkit.IconChevronRight, 12).Key("chev").
				Style(s.TextColor(k.Color("foreground-icon-tertiary")), s.Shrink(0)).AccessHidden(true)
		})
		if len(running) == 0 {
			ui.Text(subtitle).Key("none").Style(s.FontSize(11), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
		} else {
			ch := running[0]
			ui.Row().Key("channels").Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				deviceSideStatusDot(k, desktopkit.StatusPositive)
				ui.Text(d.channelDisplayName(ch.ID)).Key("name").Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				if len(running) > 1 {
					ui.Textf("+%d", len(running)-1).Key("more").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
				}
			})
		}
	})
	footer.OnClick(func() {
		d.selectDeviceDetail(channelsOverview)
	})
}

func applyDeviceSideNavSurface(row ui.Element, k desktopkit.Kit, selected bool) {
	switch {
	case selected && k.Dark:
		row.Style(s.Background(k.Color("text-primary").Alpha(.095))).Style(s.BorderWidth(1), s.BorderColor(s.Transparent))
	case selected:
		row.Style(s.Background(k.Color("background-primary-default"))).
			Style(s.BorderWidth(1), s.BorderColor(k.Color("separator-border"))).
			Style(s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: k.Color("sidebar-selection-shadow")}))
	default:
		hoverBg := k.Color("background-secondary-hover")
		if k.Dark {
			hoverBg = k.Color("text-primary").Alpha(.045)
		}
		row.Style(s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(hoverBg)))
	}
}

func deviceSideRowBg(k desktopkit.Kit, sidebarBg s.Color, selected, hovered bool) s.Color {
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

func deviceSideRow(k desktopkit.Kit, id, name, subtitle string, selected bool) ui.Element {
	row := ui.ButtonBase().Key(id).Label(name).Description(subtitle).
		Style(s.MinHeight(42), s.MinWidth(0), s.Padding(5, 8), s.Gap(10), s.Radius(8), s.Align(s.Center), s.NoShrink(true)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	row.AccessSelected(selected)
	applyDeviceSideNavSurface(row, k, selected)
	return row
}

func (d *viewState) sideCountPill(k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, _ := statusPillColors(k, tone)
	return ui.Row().Style(s.MinWidth(20), s.Height(19), s.Padding(0, 6), s.Radius(9.5), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Background(bg)).Children(func() {
		k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("lbl").Style(s.TextColor(fg))
	})
}

func (d *viewState) deviceSideLabel(k desktopkit.Kit, title, subtitle string, selected bool) {
	titleWeight := 500
	if selected {
		titleWeight = 600
	}
	ui.Column().Key("label").Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
		ui.Text(title).Key("title").Style(s.FontSize(13), s.FixedLineHeight(18), s.FontWeight(s.Weight(titleWeight)), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.MinWidth(0))
		ui.Text(subtitle).Key("subtitle").Style(s.FontSize(11), s.FixedLineHeight(15), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.MinWidth(0))
	})
}

func (d *viewState) deviceSideHeading(k desktopkit.Kit, title string, count int) {
	ui.Row().Key("heading").Style(s.Align(s.Center), s.Height(24), s.Padding(0, 8, 0, 8), s.Gap(4)).Children(func() {
		ui.Text(d.tr(title)).Key("t").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.Grow(1)).Role(ui.RoleHeading).Level(2)
		ui.Text(strconv.Itoa(count)).Key("n").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
	})
}

func deviceSideStatusDot(k desktopkit.Kit, tone desktopkit.StatusTone) {
	_, _, dot := statusPillColors(k, tone)
	ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(dot), s.NoShrink(true)).AccessHidden(true)
}
