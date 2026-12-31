package devices

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Resolve the anchor on the current frame. A live refresh can change the
// order and size of the rings while a device is being configured.
func (f *mapScene) anchor(id string) (mapRect, bool) {
	if id == "local" {
		return f.box(f.layout.Home), true
	}
	for i, v := range f.peers {
		if v.id == id {
			return f.box(f.layout.Peers[i]), true
		}
	}
	for i, c := range f.channels {
		if "channel:"+c.ID == id {
			return f.box(f.layout.Channels[i]), true
		}
	}
	for i, c := range f.candidates {
		if candidateSelectionID(c) == id {
			return f.box(f.layout.Candidates[i]), true
		}
	}
	return mapRect{}, false
}

// The panel is a sibling of the canvas controls. Its width, scrolling and
// placement never change the zoom, the size of the stage or any card position.
func (d *Page) mapPanel(k desktopkit.Kit, f *mapScene, size ui.Size) ui.Element {
	id := d.deviceList.Value
	if id == deviceMapOverview || id == "" {
		return ui.Element{}
	}
	left, top, width := d.mapPanelPlacement(f, id, size)
	panel := ui.Column().Key("map-panel:"+id).Role(ui.RolePopup).Label(d.tr("设备设置")).Style(
		s.Position(s.Absolute), s.ZIndex(3), s.Left(left), s.Top(top), s.Width(width), s.MinWidth(0),
		s.Radius(15), s.Background(k.CardSurface()), s.BorderWidth(1), s.BorderColor(k.Color("border-button-default")),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 22, Color: k.Color("shadow-dropdown-0")}),
	)
	panel.Children(func() {
		ui.Column().Role(ui.RoleGroup).Label(d.tr("设备设置")).Style(s.Gap(8), s.Padding(12, 0)).Children(func() {
			d.mapPanelHeader(k, id)
			inset := float32(14)
			if id == "local" {
				inset = desktopkit.WorkspaceInset
			}
			scroll := k.Scroll().Key("map-panel-content").Style(s.MinHeight(0), s.MaxHeight(max(70, size.Height-top-130)), s.Padding(0, inset), s.Gap(10))
			if id == "local" {
				scroll.Role(ui.RoleRegion).Label(d.tr("设备设置"))
			}
			scroll.Children(func() {
				d.mapPanelContent(k, id)
			})
		})
	})
	return panel
}

func (d *Page) mapPanelPlacement(f *mapScene, id string, size ui.Size) (left, top, width float32) {
	pending := strings.HasPrefix(id, "pending:")
	width = 440
	device := d.deviceByID(id) != nil
	if device {
		width = 372
	} else if pending || id == channelsOverview {
		width = 540
	}
	width = min(width, size.Width-24)
	left = size.Width - width - 12
	top = 56
	room := float32(340)
	if device && id != "local" {
		room = 428
		if d.expandedMapFingerprint == id || d.pendingForDevice(id) != nil {
			room = 592
		}
	}
	if r, ok := f.anchor(id); ok {
		// Fit the gap beside a central node before allowing the panel to
		// cover any part of the selected card on compact windows.
		space := max(r.X, size.Width-r.X-r.W) - 24
		if space >= 360 || device && space >= 304 {
			width = min(width, space)
		}
		left = size.Width - width - 12
		if r.center().X > size.Width/2 {
			left = max(12, r.X-width-12)
		} else {
			left = min(left, r.X+r.W+12)
		}
		top = max(56, min(r.Y, size.Height-room))
		if device && space < 304 && r.Y+r.H+313 <= size.Height {
			// A small window may only have room below the selected card.
			top = r.Y + r.H + 8
			left = max(12, min(size.Width-width-12, r.center().X-width/2))
		}
	}
	top = max(10, min(top, size.Height-305))
	return left, top, width
}

func (d *Page) mapPanelHeader(k desktopkit.Kit, id string) {
	ui.Row().Key("map-head").Style(s.Align(s.Center), s.Padding(0, 12, 0, 14), s.Gap(4), s.Height(40), s.NoShrink(true)).Children(func() {
		name := ""
		var editable, appearance bool
		switch {
		case id == channelsOverview:
			name = d.tr("同步渠道管理")
			k.Icon(desktopkit.IconPlugins, 16)
		case strings.HasPrefix(id, "pending:"):
			name = d.tr("待批准请求")
			k.Icon(desktopkit.IconShield, 16)
		case strings.HasPrefix(id, "candidate:"):
			name = d.tr("可能认识")
			k.Icon(desktopkit.IconDevices, 16)
		case strings.HasPrefix(id, "channel:"):
			if ch := d.channelByID(strings.TrimPrefix(id, "channel:")); ch != nil {
				d.externalChannelIconTile(k, ch.BackendID, 34, true)
				name, editable = ch.Name, true
			}
		default:
			if v := d.deviceByID(id); v != nil {
				d.renderDeviceAvatar(k, *v, 34, k.CardSurface)
				name, editable, appearance = v.displayName(), true, true
			}
		}
		ui.Column().Key("identity").Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Padding(0, 0, 0, 5)).Children(func() {
			k.Text(name, desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true, Truncate: true}).Key("name").Tooltip(name).Style(s.MinWidth(0))
			if v := d.deviceByID(id); v != nil {
				d.mapDeviceSubtitle(k, v)
			}
		})
		action := func(label string, icon desktopkit.IconName, fn func()) {
			k.Button("", desktopkit.ButtonProps{Label: label, Tooltip: label, Size: desktopkit.SizeSmall, Variant: desktopkit.Subtle, Icon: icon}).Key(label).OnClick(fn)
		}
		if editable {
			action(d.tr("重命名"), desktopkit.IconEdit, func() {
				d.renaming, d.renameValue = !d.renaming, name
				d.host.Publish()
			})
		}
		if appearance {
			action(d.tr("设备外观"), desktopkit.IconImage, func() { d.openMapAppearance(id) })
		}
		action(d.tr("关闭"), desktopkit.IconDismiss, func() { d.Select(deviceMapOverview) })
	})
}

func (d *Page) mapDeviceSubtitle(k desktopkit.Kit, v *device) {
	kind, os := deviceCategoryAndOS(*v)
	status, tone := d.mapDeviceStatus(*v)
	label := desktopkit.DeviceCategoryLabel(d.tr, kind) + " · " + desktopkit.DeviceOSLabel(d.tr, os) + " · " + status
	tip := label
	if seen := d.displayRelativeTime(v.lastSeen); seen != "" {
		tip += "\n" + d.tr("最近活动") + " " + seen
	}
	if v.userName != "" && v.reportedName != "" && v.userName != v.reportedName {
		tip += "\n" + d.tr("对方自报：") + v.reportedName
	}
	_, _, dot := k.StatusPillColors(tone)
	ui.Row().Key("specs").Style(s.MinWidth(0), s.Height(22), s.Gap(5), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dot), s.NoShrink(true))
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("status").Tooltip(tip).Style(s.MinWidth(0), s.Grow(1))
		d.deviceCompatPillAndPopover(k, v)
	})
}

func (d *Page) mapPanelContent(k desktopkit.Kit, id string) {
	switch {
	case strings.HasPrefix(id, "pending:"):
		d.pendingWorkspace(k, id)
	case id == channelsOverview:
		d.syncChannelOverview(k)
	case strings.HasPrefix(id, "channel:"):
		if ch := d.channelByID(strings.TrimPrefix(id, "channel:")); ch != nil {
			d.mapChannelSettings(k, ch)
		}
	case strings.HasPrefix(id, "candidate:"):
		d.candidateDetail(k, id)
	case id == "local":
		if home := d.deviceByID(id); home != nil {
			ui.Column().Role(ui.RoleGroup).Label(d.tr("本机")).Style(s.Gap(10), s.MinWidth(0)).Children(func() { d.mapLocalSettings(k, home) })
		}
	default:
		if peer := d.deviceByID(id); peer != nil {
			d.trustedDeviceDetail(k, peer)
		}
	}
}
