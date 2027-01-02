package devices

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

func mapAccent(k desktopkit.Kit) s.Color {
	if k.Dark {
		return k.Color("accent-400")
	}
	return k.Color("accent-600")
}

func (d *Page) mapCardButton(k desktopkit.Kit, b mapRect, id, name, sub string, scale float32) ui.Element {
	label := d.tr("配置设备") + " · " + name
	card := ui.ButtonBase().Key("map-node:" + id).Label(label)
	if d.deviceList.Value == id {
		card.Description(sub)
	} else {
		card.Tooltip(name + " · " + sub)
	}
	return card.
		OnFocus(func(focused bool) {
			if focused {
				d.deviceMap.focus.Set(id)
			}
		}).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).
		Style(s.Position(s.Absolute), s.Left(b.X), s.Top(b.Y), s.Width(b.W), s.Height(b.H), s.Gap(8*scale),
			s.Padding(0, 9*scale), s.Align(s.Center), s.Justify(s.Center), s.Radius(13*scale), s.Overflow(s.Clip),
			s.Background(k.CardSurface()), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Hover(s.BorderColor(mapAccent(k)))).
		OnClick(func() { d.toggleMapPanel(id) })
}

func deviceStatusDot(scale float32, surface, color func() s.Color) {
	ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Right(-3*scale), s.Bottom(-3*scale),
		s.Width(14*scale), s.Height(14*scale), s.Radius(7*scale), s.Padding(2*scale), s.Background(surface)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(5*scale), s.Background(color))
	})
}

func mapCardText(k desktopkit.Kit, name, sub string, scale float32, channelTone *desktopkit.StatusTone, home bool, paths []mapPathBadge) {
	col := ui.Column().Style(s.Gap(4*scale), s.Grow(1), s.MinWidth(0))
	if home {
		col.Style(s.Width(s.Fill), s.Align(s.Center), s.Grow(0))
	}
	col.Children(func() {
		title := ui.Text(name).Style(s.FontSize(13*scale), s.FontWeight(600), s.SingleLine(true), s.MinWidth(0), s.TextColor(k.Color("text-primary")))
		if len(paths) > 0 {
			title.Style(s.Padding(0, max(24, 20*scale), 0, 0))
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(5*scale), s.MinWidth(0)).Children(func() {
			if channelTone != nil {
				_, _, dot := k.StatusPillColors(*channelTone)
				ui.Box().Style(s.Width(7*scale), s.Height(7*scale), s.Radius(4*scale), s.Background(dot), s.NoShrink(true))
			}
			ui.Text(sub).Style(s.FontSize(11*scale), s.SingleLine(true), s.MinWidth(0), s.TextColor(k.ControlInk()))
		})
		if len(paths) > 0 {
			mapPathBadges(k, paths, scale)
		}
	})
}

func (d *Page) mapDeviceStatus(v device) (string, desktopkit.StatusTone) {
	status, tone, online := d.deviceAggregateStatus(v)
	if online && v.id != "local" {
		status = d.tr("在线")
	} else if tone == desktopkit.StatusWarning {
		tone = desktopkit.StatusInfo
	}
	return status, tone
}

func (d *Page) compactStatus(status string, tone desktopkit.StatusTone) string {
	if tone == desktopkit.StatusInfo {
		return d.tr("连接中…")
	}
	return status
}

func (d *Page) mapDeviceCard(k desktopkit.Kit, v device, b mapRect, scale float32) {
	home := v.id == "local"
	name := v.displayName()
	status, tone := d.mapDeviceStatus(v)
	_, osKind := deviceCategoryAndOS(v)
	system := desktopkit.DeviceOSLabel(d.tr, osKind)
	sub := system + " · " + status
	if home {
		sub = d.tr("本机") + " · " + system
	}
	paths := d.mapDevicePaths(v)
	card := d.mapCardButton(k, b, v.id, name, mapPathDescription(sub, paths), scale)
	if tone, hint, show := d.syncCompatibilityBadge(v); show {
		card.Description(mapPathDescription(sub, paths) + " · " + hint)
		ui.Box().Key("upgrade:"+v.id).PassThrough(true).Style(s.Position(s.Absolute), s.Left(b.X+3), s.Top(b.Y+2), s.ZIndex(1)).Children(func() { d.deviceUpgradeBadge(k, tone, hint) })
	}
	card.Style(s.BorderColor(func() s.Color {
		if d.deviceList.Value == v.id {
			return mapAccent(k).Alpha(.72)
		}
		if d.deviceMap.activeNode() == v.id {
			return mapAccent(k)
		}
		if home {
			return mapAccent(k).Alpha(.5)
		}
		return desktopkit.CardBorder(k)
	}))
	art := min(58*scale, b.W*.30, b.H*.71)
	if home {
		card.Style(s.Direction(s.Vertical), s.Gap(6*scale))
		art = b.H * .58
	} else if b.W < 200*scale && len(paths) != 0 {
		// Keep both short path labels readable at the denser ring sizes.
		card.Style(s.Padding(0, 6*scale), s.Gap(5*scale))
		art = min(45*scale, b.W*.22)
	}
	card.Children(func() {
		if home {
			d.mapDeviceArt(k, v, art*1.38, art)
		} else {
			sub = d.compactStatus(status, tone)
			ui.Box().Style(s.Width(art), s.Height(art), s.NoShrink(true)).Children(func() {
				d.mapDeviceArt(k, v, art, art)
				deviceStatusDot(scale, k.CardSurface, func() s.Color {
					_, _, dot := k.StatusPillColors(tone)
					return dot
				})
			})
		}
		mapCardText(k, name, sub, scale, nil, home, paths)
	})
	// The panel also exposes appearance when a card is too small for an edit icon.
	if b.W < 108 || b.H < 56 {
		return
	}
	editX, editY := b.X+b.W-24, b.Y+2
	if !home && slices.ContainsFunc(v.bindings, func(path deviceBinding) bool { return path.state == "authorized" }) {
		label := d.tr("重连") + " · " + name
		ui.ButtonBase().Key("map-reconnect:"+v.id).Label(label).Tooltip(label).
			Disabled(d.host.ShowBusy() || d.actions.Refreshing).
			OnClick(func() { d.reconnectPeer(v) }).
			Style(s.Position(s.Absolute), s.Left(editX), s.Top(editY), s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Hover(s.Background(k.Color("background-secondary-hover")))).
			Children(func() { k.Icon(desktopkit.IconRetry, min(12, max(10, 12*scale))).Style(s.TextColor(k.ControlInk())) })
		// Keep the hover-only appearance action over the illustration.
		editX, editY = b.X+2, b.Y+b.H-24
	}
	ui.Show(func() bool { return d.deviceMap.activeNode() == v.id }, func() {
		label := d.tr("设备外观") + " · " + name
		ui.ButtonBase().Key("map-look:"+v.id).Label(label).Tooltip(label).OnClick(func() { d.openMapAppearance(v.id) }).
			Style(s.Position(s.Absolute), s.Left(editX), s.Top(editY), s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Hover(s.Background(k.Color("background-secondary-hover")))).
			Children(func() { k.Icon(desktopkit.IconEdit, 12).Style(s.TextColor(k.ControlInk())) })
	})
}

func (d *Page) mapChannelCard(k desktopkit.Kit, ch desktopmodel.ExternalChannel, b mapRect, scale float32) {
	tone, state := desktopkit.StatusNeutral, d.tr("已停用")
	if ch.Enabled {
		tone, state = desktopkit.StatusPositive, d.tr("已启用")
	}
	sub := d.tr("外部渠道") + " · " + state
	if b.W < 185*scale {
		sub = state
	}
	accent := k.Color("status-yellow-text")
	id := "channel:" + ch.ID
	d.mapCardButton(k, b, id, ch.Name, sub, scale).
		Style(s.BorderColor(func() s.Color {
			if d.deviceList.Value == id || d.deviceMap.activeNode() == id {
				return accent
			}
			return accent.Alpha(.48)
		}), s.Background(k.CardSurface().MixOklab(accent, .06)), s.Hover(s.BorderColor(accent))).
		Children(func() {
			art := min(58*scale, b.W*.30, b.H*.71)
			d.mapChannelArt(k, art, art)
			mapCardText(k, ch.Name, sub, scale, &tone, false, nil)
		})
}

func (d *Page) mapCandidateCard(k desktopkit.Kit, c desktopmodel.DeviceCandidate, b mapRect, scale float32) {
	sub := d.candidateIntroduction(c)
	if c.BackendID != "" {
		sub += " · " + d.host.ChannelName(c.BackendID)
	}
	d.mapCardButton(k, b, candidateSelectionID(c), c.Name, sub, scale).Style(s.Radius(8 * scale)).Children(func() {
		k.Icon(desktopkit.IconDesktop, 14*scale).Style(s.TextColor(k.Color("foreground-icon-secondary")), s.NoShrink(true))
		ui.Text(c.Name).Style(s.FontSize(11.5*scale), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextColor(k.ControlInk()))
	})
}
