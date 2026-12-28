package desktopui

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Only a direct, expanded peer lane can be dragged. A channel has its
// own policy and an introduction is evidence of discovery, not a grant.
type mapLink struct {
	a, b, control, opposite           mapPoint
	id, name                          string
	color                             s.Color
	gear, channel, send, editable, on bool
	forward, backward                 bool
}

func (l mapLink) target() mapGearTarget {
	return mapGearTarget{id: l.id, channel: l.channel, send: l.send}
}

func (d *viewState) mapLinks(k desktopkit.Kit, f *mapScene, focus string) []mapLink {
	l := f.layout
	muted := k.Color("foreground-icon-secondary").Alpha(.6)
	links := make([]mapLink, 0, len(f.peers)*2+len(f.channels)+len(f.candidates))
	links = f.introductionLinks(links, muted)
	for i, ch := range f.channels {
		a, b := mapRay(l.Home, l.Channels[i], 0)
		color := k.Color("status-yellow-text")
		on := ch.enabled && d.globalSyncEnabled()
		if !on {
			color = muted
		}
		links = append(links, mapLink{a: f.point(a), b: f.point(b), control: f.point(l.ChannelGears[i]), color: color, id: ch.id, name: ch.name, channel: true, on: on, gear: true})
	}
	for i, v := range f.peers {
		if len(authorizedBindings(v)) == 0 {
			continue
		}
		links = d.peerLinks(k, f, links, focus, i, muted)
	}
	return links
}

func (l mapLink) draw(p *ui.Painter, r ui.Rect, scale float32) {
	a, b := mapPoint{r.X + l.a.X, r.Y + l.a.Y}, mapPoint{r.X + l.b.X, r.Y + l.b.Y}
	width := max(1, min(3, 1.9*scale))
	if !l.gear {
		width = max(1, width*.72)
	}
	if !l.on {
		p.StrokePath(new(ui.Path).MoveTo(a.X, a.Y).LineTo(b.X, b.Y).Dash(0, 4, 5), width, l.color)
		return
	}
	p.StrokePath(new(ui.Path).MoveTo(a.X, a.Y).LineTo(b.X, b.Y), width, l.color)
	head := func(start, end mapPoint) {
		dx, dy := end.X-start.X, end.Y-start.Y
		length := float32(math.Hypot(float64(dx), float64(dy)))
		if length < 1 {
			return
		}
		n := min(length*.25, width*5.3)
		dx, dy = dx*n/length, dy*n/length
		p.FillPath(new(ui.Path).MoveTo(end.X, end.Y).LineTo(end.X-dx+dy*.57, end.Y-dy-dx*.57).
			LineTo(end.X-dx-dy*.57, end.Y-dy+dx*.57).Close(), l.color)
	}
	if l.forward {
		head(a, b)
	}
	if l.backward {
		head(b, a)
	}
	if l.gear && !l.channel {
		radius := width * 1.8
		p.Fill(ui.Rect{X: a.X - radius, Y: a.Y - radius, W: 2 * radius, H: 2 * radius}, l.color, radius)
		p.Fill(ui.Rect{X: a.X - radius/2, Y: a.Y - radius/2, W: radius, H: radius}, s.RGB(255, 255, 255), radius/2)
	}
}

func (d *viewState) mapGear(k desktopkit.Kit, l mapLink, scale float32, viewport ui.Size, pointer func(ui.PointerEvent, *mapLink)) {
	var label, key string
	icon := desktopkit.IconGear
	if l.channel {
		label = d.tr("外部渠道设置") + " · " + l.name
		key = "channel:" + l.id
	} else {
		label, key = d.tr("本机")+" → "+l.name, "send:"+l.id
		if !l.send {
			label, key = l.name+" → "+d.tr("本机"), "receive:"+l.id
		}
		if !l.on && l.editable {
			icon = desktopkit.IconAdd
			label += " · " + d.tr("恢复此方向")
		} else if !l.editable {
			icon = desktopkit.IconLock
			label += " · " + d.tr("已暂停")
		}
	}
	size := max(17, min(34, 30*scale))
	tip := label
	ink := l.color
	if !l.on {
		ink = k.ControlInk()
	}
	if l.editable && l.on {
		tip += "\n" + d.tr("拖到空白处，关闭此方向的全部同步")
	}
	target := l.target()
	selected := func() bool { return d.deviceMap.popup.Get() == target }
	button := ui.ButtonBase().Key("map-gear:"+key).Label(label).Tooltip(func() string {
		if selected() {
			return ""
		}
		return tip
	}).OnClick(func() { l.click(d) }).
		Style(s.Position(s.Absolute), s.Left(l.control.X-size/2), s.Top(l.control.Y-size/2), s.Width(size), s.Height(size),
			s.Background(func() s.Color {
				if selected() {
					return deviceCardBg(k).MixOklab(ink, .2)
				}
				return deviceCardBg(k)
			}), s.BorderColor(func() s.Color {
				if selected() {
					return ink
				}
				return l.color.Alpha(.45)
			}), s.BorderWidth(1), s.Radius(size/2), s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.BorderColor(l.color), s.Background(deviceCardBg(k).MixOklab(l.color, .1)))).
		Children(func() { k.Icon(icon, size*.54).Style(s.TextColor(ink)) })
	ui.Show(selected, func() { d.mapGearPopover(k, button, l, viewport) })
	if l.editable && l.on {
		button.OnPointer(func(ev ui.PointerEvent) {
			ev.X += l.control.X - size/2
			ev.Y += l.control.Y - size/2
			pointer(ev, &l)
		})
	}
}

func (f *mapScene) introductionLinks(links []mapLink, muted s.Color) []mapLink {
	l := f.layout
	if len(f.candidates) > 0 {
		// The local service returns introducer names only. Never pick one
		// peer arbitrarily when multiple peers share an alias.
		names := map[string]int{}
		for i, v := range f.peers {
			name := v.displayName()
			if _, ok := names[name]; ok {
				names[name] = -1
			} else {
				names[name] = i
			}
		}
		for i, c := range f.candidates {
			for _, by := range c.introducers {
				j, ok := names[by]
				if !ok || j < 0 {
					continue
				}
				a, b := mapRay(l.Peers[j], l.Candidates[i], 0)
				links = append(links, mapLink{a: f.point(a), b: f.point(b), color: muted})
			}
		}
	}
	return links
}

func (d *viewState) peerLinks(k desktopkit.Kit, f *mapScene, links []mapLink, focus string, i int, muted s.Color) []mapLink {
	l, v := f.layout, f.peers[i]
	if l.Dense && v.id != focus {
		a, b := mapRay(l.Home, l.Peers[i], 0)
		send, _ := d.mapDirection(v, true)
		receive, _ := d.mapDirection(v, false)
		color := muted
		if send || receive {
			color = mapAccent(k).Alpha(.4)
		}
		links = append(links, mapLink{a: f.point(a), b: f.point(b), color: color, id: v.id, forward: send, backward: receive, on: send || receive})
		return links
	}
	for j, send := range [...]bool{true, false} {
		a, b := mapRay(l.Home, l.Peers[i], l.peerOffset(send))
		color := mapAccent(k)
		if !send {
			a, b = b, a
			color = s.RGB(17, 142, 206)
			if k.Dark {
				color = s.RGB(83, 195, 245)
			}
		}
		on, editable := d.mapDirection(v, send)
		if !on {
			color = muted
		}
		links = append(links, mapLink{a: f.point(a), b: f.point(b), control: f.point(l.PeerGears[i][j]), opposite: f.point(l.PeerGears[i][1-j]), color: color, id: v.id, name: v.displayName(), gear: true, send: send, editable: editable, on: on, forward: on})
	}
	return links
}
