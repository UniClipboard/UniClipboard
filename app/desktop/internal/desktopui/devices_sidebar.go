package desktopui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Store the avatar's inputs by value. Live refreshes can change the same
// device in place, while connection changes should leave its cat mounted.
type deviceSideAvatar struct {
	deviceID, fingerprint string
	info                  engineapi.DeviceInfo
	channel               string
	icon                  desktopkit.IconName
}

type deviceSideItem struct {
	id, name, sub string
	tone          desktopkit.StatusTone
	avatar        deviceSideAvatar
}

type deviceSideList struct {
	devices, channels, candidates []deviceSideItem
}

func (d *viewState) deviceSideItems(query string) *deviceSideList {
	list := new(deviceSideList)
	query = strings.ToLower(strings.TrimSpace(query))
	matches := func(name string) bool { return query == "" || strings.Contains(strings.ToLower(name), query) }
	for _, v := range d.devices {
		name := v.displayName()
		kind, os := deviceCategoryAndOS(v)
		system := d.deviceOSLabel(os)
		status, tone := d.mapDeviceStatus(v)
		if !matches(name) && !matches(system) && !matches(status) && !matches(v.reportedName) {
			continue
		}
		list.devices = append(list.devices, deviceSideItem{
			id: v.id, name: name, sub: system + " · " + status, tone: tone,
			avatar: deviceSideAvatar{deviceID: v.deviceID, fingerprint: v.fingerprint, icon: v.icon, info: engineapi.DeviceInfo{Kind: kind, OS: os}},
		})
	}
	for _, ch := range d.channels {
		plugin := d.syncPluginName(ch.backendID)
		if !matches(ch.name) && !matches(plugin) && !matches(ch.backendID) {
			continue
		}
		tone, state := desktopkit.StatusNeutral, d.tr("已停用")
		if ch.enabled {
			tone, state = desktopkit.StatusPositive, d.tr("已启用")
		}
		if plugin != "" && plugin != ch.name {
			state += " · " + plugin
		}
		list.channels = append(list.channels, deviceSideItem{
			id: "channel:" + ch.id, name: ch.name, sub: state, tone: tone,
			avatar: deviceSideAvatar{channel: ch.backendID},
		})
	}
	if query != "" {
		for _, c := range d.candidates {
			if matches(c.name) {
				list.candidates = append(list.candidates, deviceSideItem{
					id: c.selectionID(), name: c.name, sub: d.candidateIntroduction(c), avatar: deviceSideAvatar{icon: c.icon},
				})
			}
		}
	}
	return list
}

func (d *viewState) devicesSidebar(k desktopkit.Kit) {
	m := &d.deviceMap
	m.init()
	items := ui.NewMemo(func() *deviceSideList {
		d.viewRevision().Get()
		return d.deviceSideItems(m.query.Get())
	})
	// SplitView contributes 8 DIP on the leading edge, as in SidebarNav.
	nav := ui.Column().Role(ui.RoleNavigation).Label(d.tr("设备管理")).
		Style(s.Grow(1), s.MinHeight(0), s.Padding(4, 0, 4, 4), s.Gap(12))
	nav.Children(func() {
		label := d.tr("查找设备")
		k.SearchField(desktopkit.SearchFieldProps{
			Unified: true, Label: label, Placeholder: label, Value: m.query,
			OnEscape: func() {
				if m.query.Peek() != "" {
					m.query.Set("")
					return
				}
				nav.Focus()
			},
		}).Element.Style(s.Margin(0, 12, 0, 0), s.NoShrink(true))
		scroll := k.Scroll().Key("roster").Style(s.Grow(1), s.MinHeight(0), s.Gap(14), s.Padding(0, 12, 0, 0))
		ui.Watch(m.query.Get, func(_, _ string) { scroll.ScrollTo(0, 0) })
		scroll.Children(func() {
			d.deviceSideSection(k, d.tr("设备"), func() []deviceSideItem { return items.Get().devices })
			d.deviceSideSection(k, d.tr("外部渠道"), func() []deviceSideItem { return items.Get().channels })
			d.deviceSideSection(k, d.tr("可能认识"), func() []deviceSideItem { return items.Get().candidates })
			ui.Show(func() bool {
				v := items.Get()
				return len(v.devices)+len(v.channels)+len(v.candidates) == 0
			}, func() {
				k.Text(d.tr("未找到设备"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Style(s.Padding(4, 8))
			})
		})
	})
}

func (d *viewState) deviceSideSection(k desktopkit.Kit, title string, items func() []deviceSideItem) {
	ui.Show(func() bool { return len(items()) > 0 }, func() {
		ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Height(24), s.Padding(0, 8), s.Gap(4)).Children(func() {
				ui.Text(title).Role(ui.RoleHeading).Level(2).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(k.ControlInk()), s.SingleLine(true), s.MinWidth(0), s.Grow(1))
				ui.Text(func() string { return strconv.Itoa(len(items())) }).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.ControlInk()), s.NoShrink(true))
			})
			// Keep the pressed button mounted when a status refresh arrives.
			ui.ForStore(items, func(v deviceSideItem) string { return v.id }, func(item *ui.Store[deviceSideItem]) {
				d.deviceSideRow(k, item)
			})
		})
	})
}

func (d *viewState) deviceSideRow(k desktopkit.Kit, item *ui.Store[deviceSideItem]) {
	id := item.Peek().id
	selected := func() bool { d.viewRevision().Get(); return d.deviceList.Value == id }
	focus := d.deviceMap.focus
	background := func() s.Color {
		base := k.Color("background-secondary-default")
		switch {
		case selected():
			return base.MixOklab(mapAccent(k), .12)
		case focus.Get() == id:
			return k.Color("background-secondary-hover")
		default:
			return base
		}
	}
	name := func() string { return item.Get().name }
	sub := func() string { return item.Get().sub }
	row := ui.ButtonBase().Key(id).Label(name).Description(sub).AccessSelected(selected).TooltipTruncated().
		Style(s.Height(46), s.MinWidth(0), s.Padding(0, 8), s.Gap(10), s.Radius(8), s.Align(s.Center), s.NoShrink(true), s.Background(background)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-3)
	row.OnHover(func(over bool) {
		if over {
			focus.Set(id)
		} else if focus.Peek() == id {
			focus.Set("")
		}
	}).OnClick(func() { d.selectMapRow(id) })
	row.Children(func() {
		ui.DynamicOn(func() deviceSideAvatar { return item.Get().avatar }, func(v deviceSideAvatar) {
			switch {
			case strings.HasPrefix(id, "channel:"):
				d.externalChannelIconTile(k, v.channel, 28, false)
			case strings.HasPrefix(id, "candidate:"):
				d.deviceIconTile(k, v.icon, 28, false, false)
			default:
				d.renderDeviceAvatar(k, device{id: id, deviceID: v.deviceID, fingerprint: v.fingerprint, deviceInfo: &v.info, icon: v.icon}, 28, background)
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(name).Style(s.FontSize(13), s.FixedLineHeight(18), s.FontWeight(500), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.MinWidth(0))
			ui.Text(sub).Style(s.FontSize(11), s.FixedLineHeight(15), s.TextColor(k.ControlInk()), s.SingleLine(true), s.MinWidth(0))
		})
		ui.Box().AccessHidden(true).Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true), s.Background(func() s.Color {
			_, _, dot := statusPillColors(k, item.Get().tone)
			return dot
		}))
	})
}
