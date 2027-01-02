package devices

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Badges describe the local path switches. Online status and direction
// policies have separate indicators, even when a peer is disconnected.
type mapPathBadge struct {
	label, detail string
	icon          desktopkit.IconName
}

func (d *Page) mapBindingBadge(b deviceBinding, label string) mapPathBadge {
	badge := mapPathBadge{label: label}
	state := d.tr("已启用")
	badge.icon = desktopkit.IconCheck
	switch {
	case b.state == "pending":
		state, badge.icon = d.tr("待批准"), desktopkit.IconHistory
	case b.state != "authorized":
		state, badge.icon = d.tr("未添加"), desktopkit.IconRemove
	case !b.syncEnabled:
		state, badge.icon = d.tr("已暂停"), ""
	case !d.globalSyncEnabled():
		state, badge.icon = d.tr("全局同步已关闭"), desktopkit.IconLock
	case !d.pathEnabled(b):
		state, badge.icon = d.tr("渠道已关闭"), desktopkit.IconLock
	case b.instanceID != engineapi.LANInstance:
		if ch := d.actions.Pairing.Channel(b.instanceID); ch != nil && ch.State != "" && ch.State != "running" {
			state, badge.icon = d.channelStateLabel(ch.State), desktopkit.IconLock
		}
	}
	badge.detail = d.host.ChannelName(b.instanceID) + " · " + state
	if badge.icon == desktopkit.IconCheck {
		connection, _, _ := d.bindingStatus([]deviceBinding{b})
		badge.detail += " · " + connection
	}
	return badge
}

func (d *Page) mapDevicePaths(v device) []mapPathBadge {
	if v.id == "local" {
		return nil
	}
	// A direct transport reported by a cross-network binding is still a
	// cross-network path. Only the dedicated LAN instance represents LAN.
	cross := deviceBinding{instanceID: string(engineapi.BackendTailcat)}
	lan := deviceBinding{instanceID: engineapi.LANInstance}
	var extra []mapPathBadge
	for _, b := range v.bindings {
		switch b.instanceID {
		case cross.instanceID:
			cross = b
		case lan.instanceID:
			lan = b
		default:
			extra = append(extra, d.mapBindingBadge(b, d.host.ChannelName(b.instanceID)))
		}
	}
	if request := d.pendingForDevice(v.id); request != nil {
		for _, path := range request.Paths {
			if path.State != "pending" {
				continue
			}
			switch path.InstanceID {
			case cross.instanceID:
				cross.state = path.State
			case lan.instanceID:
				lan.state = path.State
			}
		}
		if request.LANRequestRestore {
			lan.state = "pending"
		}
	}
	if cross.state == "" && lan.state == "" {
		return extra
	}
	return append([]mapPathBadge{d.mapBindingBadge(cross, d.tr("跨网")), d.mapBindingBadge(lan, d.tr("局域网"))}, extra...)
}

func mapPathDescription(sub string, paths []mapPathBadge) string {
	if len(paths) == 0 {
		return sub
	}
	var text strings.Builder
	text.WriteString(sub)
	for _, path := range paths {
		text.WriteString("\n")
		text.WriteString(path.detail)
	}
	return text.String()
}

func mapPathBadges(k desktopkit.Kit, paths []mapPathBadge, scale float32) {
	ui.Row().Key("path-badges").AccessHidden(true).Style(s.Gap(3*scale), s.Align(s.Center), s.MinWidth(0)).Children(func() {
		for _, path := range paths[:min(2, len(paths))] {
			ink, fill := k.ControlInk(), k.Color("background-secondary-hover")
			switch path.icon {
			case desktopkit.IconCheck:
				ink = mapAccent(k)
				fill, _ = desktopkit.AccentSurface(k)
			case desktopkit.IconHistory, desktopkit.IconLock, "":
				ink = k.Color("status-yellow-text")
				fill = k.CardSurface().MixOklab(ink, .1)
			}
			ui.Row().Style(s.Gap(2*scale), s.Align(s.Center), s.Height(17*scale), s.MinWidth(0), s.Padding(0, 3*scale), s.Radius(5*scale), s.Background(fill)).Children(func() {
				if path.icon == "" {
					ui.Text("Ⅱ").Style(s.FontSize(10*scale), s.FontWeight(600), s.TextColor(ink), s.NoShrink(true))
				} else {
					k.Icon(path.icon, 9*scale).Style(s.TextColor(ink), s.NoShrink(true))
				}
				ui.Text(path.label).Style(s.FontSize(10.5*scale), s.FontWeight(500), s.SingleLine(true), s.MinWidth(0), s.TextColor(ink))
			})
		}
		if len(paths) > 2 {
			ui.Text("+"+strconv.Itoa(len(paths)-2)).Style(s.FontSize(10*scale), s.NoShrink(true), s.TextColor(k.ControlInk()))
		}
	})
}
