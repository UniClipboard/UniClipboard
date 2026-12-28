package devices

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

const (
	deviceMapOverview = "devices:map"
	pendingQueue      = "pending:queue"
	channelsOverview  = "channels:overview"
)

type deviceMapState struct {
	focus                        *ui.Signal[string]
	pose                         *ui.Signal[mapPose]
	popup                        *ui.Signal[mapGearTarget]
	pathScroll                   *ui.ScrollState
	stageSize                    ui.Size
	showCandidates, hideChannels bool
	query                        *ui.Signal[string]
}

func (m *deviceMapState) init() {
	if m.focus == nil {
		m.focus = ui.NewSignal("")
		m.pose = ui.NewSignal(mapPose{zoom: 1})
		m.popup = ui.NewSignal(mapGearTarget{})
		m.query = ui.NewSignal("")
	}
}

func (m *deviceMapState) fit() {
	m.popup.Set(mapGearTarget{})
	m.pose.Set(mapPose{zoom: 1})
	m.focus.Set("")
}

func (d *Page) deviceMapPeers() []device {
	peers := make([]device, 0, len(d.devices))
	for _, v := range d.devices {
		if v.id != "local" {
			peers = append(peers, v)
		}
	}
	return peers
}

func (d *Page) candidateIntroduction(c desktopmodel.DeviceCandidate) string {
	return fmt.Sprintf(d.tr("由 %s 介绍"), strings.Join(c.IntroducedBy, "、"))
}

func (d *Page) Select(id string) {
	d.setMapSelection(id)
	d.host.Publish()
}

// Keep the map and the roster on the same device. Searching a hidden layer
// reveals it, but selecting a visible card shouldn't discard a custom zoom.
func (d *Page) selectMapRow(id string) {
	m := &d.deviceMap
	m.init()
	switch {
	case strings.HasPrefix(id, "candidate:"):
		m.showCandidates = true
	case strings.HasPrefix(id, "channel:"):
		m.hideChannels = false
	}
	if size, pose := m.stageSize, m.pose.Peek(); size.Width > 0 && pose != (mapPose{zoom: 1}) {
		if r, ok := d.newMapScene(size, pose).anchor(id); ok && (r.X < 0 || r.Y < 0 || r.X+r.W > size.Width || r.Y+r.H > size.Height) {
			m.fit()
		}
	}
	d.host.CollapseSidebar()
	d.Select(id)
}

func (d *Page) setMapSelection(id string) {
	d.deviceList.Value = id
	d.renaming, d.deviceNote, d.compatPopoverDeviceID, d.expandedMapFingerprint = false, "", "", ""
	if m := &d.deviceMap; m.popup != nil {
		m.popup.Set(mapGearTarget{})
		m.focus.Set("")
	}
}

func (d *Page) toggleMapPanel(id string) {
	if d.deviceList.Value == id {
		id = deviceMapOverview
	}
	d.Select(id)
}

func (d *Page) sideCountPill(k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, _ := k.StatusPillColors(tone)
	return ui.Row().Style(s.MinWidth(20), s.Height(19), s.Padding(0, 6), s.Radius(9.5), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Background(bg)).Children(func() {
		k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Style(s.TextColor(fg))
	})
}

func mapToolGroup(k desktopkit.Kit) ui.Element {
	return ui.Row().Style(s.Position(s.Absolute), s.Gap(2), s.Padding(3), s.Align(s.Center), s.Radius(11),
		s.Background(k.CardSurface()), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)),
		s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: k.Color("shadow-dropdown-0")}))
}

func (d *Page) mapTools(k desktopkit.Kit, size ui.Size) {
	m := &d.deviceMap
	compact := size.Width < 720
	button := func(title, tip string, icon desktopkit.IconName, show, selected bool) ui.Element {
		label := ""
		if show && !compact {
			label = title
		}
		b := k.Button(label, desktopkit.ButtonProps{Label: title, Tooltip: tip, Icon: icon, Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).Key(title).AccessSelected(selected)
		if selected {
			bg, _ := desktopkit.AccentSurface(k)
			b.Style(s.Background(bg), s.TextColor(mapAccent(k)))
		}
		return b
	}
	mapToolGroup(k).Key("approvals").Style(s.Right(12), s.Top(12)).Children(func() {
		name := d.tr("待批准请求")
		button(name, name, desktopkit.IconShield, true, strings.HasPrefix(d.deviceList.Value, "pending:")).OnClick(func() { d.toggleMapPanel(pendingQueue) })
		if len(d.pending) > 0 {
			d.sideCountPill(k, strconv.Itoa(len(d.pending)), desktopkit.StatusWarning).OnClick(func() { d.toggleMapPanel(pendingQueue) })
		}
	})
	mapToolGroup(k).Key("tools").Style(s.Right(12), s.Bottom(12)).Children(func() {
		channelTip := d.tr("隐藏外部渠道")
		if m.hideChannels {
			channelTip = d.tr("显示外部渠道")
		}
		if len(d.actions.Channels()) > 0 {
			button(d.tr("外部渠道"), channelTip, desktopkit.IconLink, false, !m.hideChannels).OnClick(func() {
				m.hideChannels = !m.hideChannels
				m.fit()
				d.Select(deviceMapOverview)
			})
		}
		if len(d.candidates) > 0 {
			tip := d.tr("显示可能认识的设备")
			if m.showCandidates {
				tip = d.tr("隐藏可能认识的设备")
			}
			button(d.tr("可能认识"), tip, desktopkit.IconDevices, true, m.showCandidates).OnClick(func() {
				m.showCandidates = !m.showCandidates
				m.fit()
				d.Select(deviceMapOverview)
			})
		}
		status := d.tr("同步渠道运行状态")
		button(status, status+" · "+fmt.Sprintf(d.tr("%d 个渠道运行中"), len(d.runningSyncChannels())), desktopkit.IconPlugins, false, d.deviceList.Value == channelsOverview).OnClick(func() { d.toggleMapPanel(channelsOverview) })
		ui.Box().Style(s.Height(16), s.Width(1), s.Margin(0, 3), s.Background(k.Color("separator-border")))
		batch := d.tr("批量设置")
		editable := slices.ContainsFunc(d.devices, func(v device) bool { _, ok := d.mapDirection(v, true); return ok })
		button(batch, batch, desktopkit.IconGrid, true, false).Disabled(!editable).OnClick(d.openMapBatch)
	})
}
