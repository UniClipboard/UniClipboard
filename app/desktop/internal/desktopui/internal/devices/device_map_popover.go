package devices

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
)

// A live status refresh rebuilds map elements. Keep only the logical target
// so a fresh gear can reattach the editor without retaining a stale element.
type mapGearTarget struct {
	id            string
	send, channel bool
}

func (t mapGearTarget) nodeID() string {
	if t.channel {
		return "channel:" + t.id
	}
	return t.id
}

// Keep both directions available while the pointer is in the popover.
func (m *deviceMapState) activeNode() string {
	if t := m.popup.Get(); t.id != "" {
		return t.nodeID()
	}
	return m.focus.Get()
}

func (m *deviceMapState) activeGear() mapGearTarget {
	if m.popup == nil {
		return mapGearTarget{}
	}
	return m.popup.Peek()
}

func (m *deviceMapState) showGear(t mapGearTarget) {
	m.init()
	m.pathScroll = nil
	if t.id != "" {
		m.focus.Set(t.nodeID())
	}
	m.popup.Set(t)
}

func (d *Page) mapPopupValid(t mapGearTarget) bool {
	if t.id == "" {
		return true
	}
	if !d.host.Active() || d.deviceList.Value != deviceMapOverview || d.deviceTask != "" || d.host.Confirming() || d.mapArt.target != "" {
		return false
	}
	if t.channel {
		return !d.deviceMap.hideChannels && d.channelByID(t.id) != nil
	}
	v := d.deviceByID(t.id)
	return v != nil && len(authorizedBindings(*v)) > 0
}

// Use the same side for both directions, leaving the two gears exposed.
func (l mapLink) popupPlacement(view ui.Size, width float32) (ui.Placement, float32) {
	pos, other := l.control, l.opposite
	if l.channel {
		other = pos
	}
	left, right := min(pos.X, other.X), view.Width-max(pos.X, other.X)
	above, below := min(pos.Y, other.Y), view.Height-max(pos.Y, other.Y)
	place := ui.Placement{Offset: 9, EdgeMargin: 9, Align: style.Center}
	// With stacked gears, prefer a panel above or below the two wires.
	stacked := max(pos.Y, other.Y)-min(pos.Y, other.Y) > max(pos.X, other.X)-min(pos.X, other.X)
	if max(left, right) < width+36 || stacked && max(above, below) >= 275 {
		if above > below {
			place.Side = ui.SideTop
			place.Offset += max(0, pos.Y-other.Y)
		} else {
			place.Side = ui.SideBottom
			place.Offset += max(0, other.Y-pos.Y)
		}
		return place, max(96, max(above, below)-94)
	}
	if left >= right {
		place.Side = ui.SideLeft
		place.Offset += max(0, pos.X-other.X)
	} else {
		place.Side = ui.SideRight
		place.Offset += max(0, other.X-pos.X)
	}
	return place, max(96, view.Height-86)
}

func (d *Page) mapGearPopover(k desktopkit.Kit, anchor ui.Element, l mapLink, view ui.Size) {
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(shown, was bool) {
		if !shown && was {
			d.deviceMap.popup.Set(mapGearTarget{})
		}
	})
	width := min(float32(304), view.Width-18)
	placement, maxBody := l.popupPlacement(view, width)
	title := l.name
	if !l.channel {
		from, to := d.tr("本机"), l.name
		if !l.send {
			from, to = to, from
		}
		title = from + " → " + to
	}
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Key("map-gear-popover").Label(title).Style(
			style.Width(width), style.Padding(10, 13, 12, 13), style.Gap(6), style.Radius(13),
			style.Background(k.Color("background-primary-default")),
			style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")),
			style.Shadow(style.BoxShadow{Y: 5, Blur: 20, Color: k.Color("shadow-dropdown-0")}),
		)
		ui.Row().Key("head").Style(style.Height(28), style.Align(style.Center), style.Gap(6)).Children(func() {
			if l.channel {
				k.Icon(desktopkit.IconLink, 15).Style(style.TextColor(k.Color("status-yellow-text")))
			}
			ui.Text(title).Role(ui.RoleHeading).Level(2).Tooltip(title).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			k.Button("", desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconDismiss, Label: d.tr("关闭")}).Key("dismiss").OnClick(func() { open.Set(false) })
		})
		if l.channel {
			d.externalChannelControls(k, l.id)
			return
		}
		if v := d.deviceByID(l.id); v != nil {
			d.mapDirectionContent(k, *v, l.send, maxBody)
		}
	}, placement)
}

func (d *Page) mapDirectionContent(k desktopkit.Kit, v device, send bool, maxBody float32) {
	paths := authorizedBindings(v)
	label := d.tr("本机接收")
	if send {
		label = d.tr("本机自动发送")
	}
	multi := len(paths) > 1
	if multi {
		label += " · " + d.tr("选择同步路径")
	}
	k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("direction").Tooltip(label)
	var rows ui.Element
	if multi {
		// Refreshes rebuild the gear, but must not scroll the current path out of view.
		if d.deviceMap.pathScroll == nil {
			d.deviceMap.pathScroll = ui.NewScrollState()
		}
		rows = k.Scroll().TrackScroll(d.deviceMap.pathScroll).Style(style.MaxHeight(min(270, maxBody-24)), style.Padding(0, 12, 0, 0))
	} else {
		rows = ui.Column()
	}
	rows.Key("paths").Style(style.Gap(6), style.MinHeight(0)).Children(func() {
		for i, b := range paths {
			if i > 0 {
				ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(k.Color("separator-border")))
			}
			d.mapPolicyPath(k, mapPolicyKey{v.id, b.id, send}, b, multi)
		}
	})
}

func (d *Page) mapPolicyPath(k desktopkit.Kit, key mapPolicyKey, b deviceBinding, multi bool) {
	allowed := d.mapEditableKinds(b)
	active := mapDirectionKinds(b.policy, key.send) & allowed
	path := d.host.ChannelName(b.instanceID)
	ui.Column().Key("path-"+b.id).Style(style.Gap(5), style.NoShrink(true)).Children(func() {
		status := func() {
			ui.Row().Key("path-title").Style(style.Height(28), style.Align(style.Center), style.Gap(6)).Children(func() {
				k.Text(path, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Style(style.Grow(1), style.MinWidth(0)).Tooltip(path)
				d.mapPolicyAction(k, key, b, allowed, active)
			})
		}
		if multi {
			status()
		}
		if b.syncEnabled {
			ui.Row().Key("kinds").Style(style.Gap(6), style.Height(32), style.Align(style.Center)).Children(func() {
				for _, item := range mapPolicyKinds {
					name, icon := d.mapKindLabel(item.bit)
					label := name
					if multi {
						label = path + " · " + label
					}
					reason, restriction := d.bindingTypeLockedReason(d.actions.Pairing.Channel(b.instanceID), item.kind)
					locked := restriction != devices.Unrestricted
					if locked {
						icon = desktopkit.IconLock
					}
					on := ui.NewSignal(active&item.bit != 0)
					button := mapTypeSwitch(k, on, name, icon).Key(item.kind).Label(label).Disabled(d.host.ShowBusy() || allowed&item.bit == 0)
					if locked {
						button.Tooltip(reason)
					} else {
						button.Tooltip(label)
					}
					button.OnChange(func() {
						d.setMapType(key, b.revision, item.bit, on)
					})
				}
			})
		} else {
			k.Text(d.tr("已暂停同步路径，请先恢复路径。"), footnote)
		}
		if !multi {
			status()
		}
	})
}

func (d *Page) mapPolicyAction(k desktopkit.Kit, key mapPolicyKey, b deviceBinding, allowed, active mapKinds) {
	busy := d.host.ShowBusy()
	if !b.syncEnabled {
		k.Button(d.tr("恢复同步"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall, Disabled: busy || !d.globalSyncEnabled()}).Key("resume").OnClick(func() {
			v, cur := d.findDeviceBinding(b.id)
			if d.host.Busy() || !d.globalSyncEnabled() || cur == nil || v.id != key.deviceID || cur.revision != b.revision || cur.state != "authorized" || cur.syncEnabled {
				return
			}
			enabled := true
			d.editLiveBinding(b.id, b.revision, &enabled, nil, "同步路径设置已保存")
			d.host.Publish()
		})
		return
	}
	label := d.tr("关闭此方向")
	if active == 0 {
		if d.deviceMap.savedDirections[key]&allowed == 0 {
			return
		}
		label = d.tr("恢复此方向")
	}
	k.Button(label, desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall, Disabled: busy}).Key("toggle").OnClick(func() { d.toggleMapDirection(key, b, active == 0) })
}

func (d *Page) mapKindLabel(bit mapKinds) (string, desktopkit.IconName) {
	switch bit {
	case mapText:
		return d.tr("文本"), desktopkit.IconText
	case mapImages:
		return d.tr("图片"), desktopkit.IconImage
	default:
		return d.tr("文件"), desktopkit.IconFile
	}
}

func (d *Page) setMapType(key mapPolicyKey, revision int64, bit mapKinds, on *ui.Signal[bool]) {
	if d.host.Busy() {
		on.Set(!on.Peek())
		return
	}
	edit := mapPolicyEdit{changed: bit}
	if on.Peek() {
		edit.enabled = bit
	}
	d.editMapDirection(key, revision, edit)
}

func mapTypeSwitch(k desktopkit.Kit, on *ui.Signal[bool], name string, icon desktopkit.IconName) ui.Element {
	fill, border := desktopkit.AccentSurface(k)
	ink := func() style.Color {
		if on.Get() {
			return mapAccent(k)
		}
		return k.ControlInk()
	}
	return ui.SwitchBase(on).Style(style.Height(32), style.Grow(1), style.Basis(style.Auto), style.MinWidth(0),
		style.Radius(8), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 5), style.Gap(4),
		style.BorderWidth(1), style.BorderColor(func() style.Color {
			if on.Get() {
				return border
			}
			return desktopkit.CardBorder(k)
		}),
		style.Background(func() style.Color {
			if on.Get() {
				return fill
			}
			return k.CardSurface()
		}),
		style.Hover(style.BorderColor(mapAccent(k))), style.Disabled(style.Opacity(.55)),
	).FocusRingColor(k.Color("border-focus-ring")).Children(func() {
		ui.DynamicOn(on.Get, func(checked bool) {
			glyph := icon
			if checked {
				glyph = desktopkit.IconCheck
			}
			k.Icon(glyph, 14).Style(style.NoShrink(true), style.TextColor(ink)).AccessHidden(true)
		})
		ui.Text(name).Style(style.FontSize(12), style.FontWeight(500), style.MinWidth(0), style.SingleLine(true), style.TextColor(ink))
	})
}
