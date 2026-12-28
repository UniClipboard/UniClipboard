package desktopui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func (r mapRect) contains(p mapPoint) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X <= r.X+r.W && p.Y <= r.Y+r.H
}

func mapDistance2(a, b mapPoint) float32 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

func (l mapLink) distance2(p mapPoint) float32 {
	dx, dy := l.b.X-l.a.X, l.b.Y-l.a.Y
	t := min(1, max(0, ((p.X-l.a.X)*dx+(p.Y-l.a.Y)*dy)/max(1, dx*dx+dy*dy)))
	return mapDistance2(p, mapPoint{l.a.X + t*dx, l.a.Y + t*dy})
}

func (f *mapScene) linkAt(p mapPoint) *mapLink {
	best := float32(10 * 10)
	var hit *mapLink
	for i, l := range f.links {
		if l.id == "" {
			continue
		}
		if l.gear && mapDistance2(p, l.control) < 16*16 {
			return &f.links[i]
		}
		if d := l.distance2(p); d < best {
			best, hit = d, &f.links[i]
		}
	}
	return hit
}

func (f *mapScene) nodeAt(p mapPoint, current string) string {
	if f.box(f.layout.Home).contains(p) {
		return "local"
	}
	for i, rect := range f.layout.Peers {
		if f.box(rect).contains(p) {
			return f.peers[i].id
		}
	}
	for i, rect := range f.layout.Channels {
		if f.box(rect).contains(p) {
			return "channel:" + f.channels[i].id
		}
	}
	if l := f.linkAt(p); l != nil {
		return l.target().nodeID()
	}
	// Keep the controls reachable between the two lanes and along the
	// approach from the card. Only hover gets this wider tolerance.
	if current != "" {
		reach := max(32, f.layout.peerOffset(false)*f.scale+10)
		for _, l := range f.links {
			if l.gear && l.target().nodeID() == current && l.distance2(p) <= reach*reach {
				return current
			}
		}
	}
	return ""
}

func (f *mapScene) blank(p mapPoint, size ui.Size) bool {
	if !(mapRect{W: size.Width, H: size.Height}).contains(p) || p.Y < 54 || p.Y > size.Height-54 ||
		f.box(f.layout.Home).contains(p) || f.linkAt(p) != nil {
		return false
	}
	for _, group := range [][]mapRect{f.layout.Peers, f.layout.Channels, f.layout.Candidates} {
		for _, box := range group {
			if f.box(box).contains(p) {
				return false
			}
		}
	}
	return true
}

type mapDrag struct {
	active, drop   bool
	start, current mapPoint
	pose           mapPose
	link           mapLink
	paths          []deviceBinding
}

func (g *mapDrag) samePaths(d *viewState) bool {
	v := d.deviceByID(g.link.id)
	return v != nil && slices.EqualFunc(g.paths, authorizedBindings(*v), func(a, b deviceBinding) bool {
		return a.id == b.id && a.revision == b.revision
	})
}

func (g *mapDrag) pointer(d *viewState, stage ui.Element, f *mapScene, ev ui.PointerEvent, gear *mapLink) {
	if ev.Button != 0 {
		return
	}
	m := &d.deviceMap
	pos := mapPoint{ev.X, ev.Y}
	switch ev.Kind {
	case ui.PointerPress:
		*g = mapDrag{active: true, start: pos, current: pos, pose: m.pose.Peek()}
		link := gear
		if link == nil {
			link = f.linkAt(pos)
		}
		if link != nil {
			g.link = *link
			m.focus.Set(link.target().nodeID())
			if !link.channel {
				if v := d.deviceByID(link.id); v != nil {
					g.paths = authorizedBindings(*v)
				}
			}
		} else if ev.Clicks == 2 {
			g.active = false
			m.fit()
		}
	case ui.PointerCancel:
		m.focus.Set("")
		*g = mapDrag{}
		stage.Repaint()
	case ui.PointerMove, ui.PointerRelease:
		if !g.active {
			return
		}
		g.current = pos
		size := stage.Size().Peek()
		if g.link.id == "" {
			pose := g.pose
			pose.x += pos.X - g.start.X
			pose.y += pos.Y - g.start.Y
			m.pose.Set(pose.bounded(size))
		} else {
			g.drop = g.link.editable && g.link.on && g.link.distance2(pos) > 24*24 && f.blank(pos, size) && !d.live.busy && g.samePaths(d)
			stage.Repaint()
		}
		if ev.Kind == ui.PointerRelease {
			g.release(d, size, gear)
		}
	}
}

func (g *mapDrag) release(d *viewState, size ui.Size, gear *mapLink) {
	g.active = false
	// During a drag, leaving the stage keeps the source alive. An outside
	// release has no second hover-leave event to clear that highlight.
	if !(mapRect{W: size.Width, H: size.Height}).contains(g.current) {
		d.deviceMap.focus.Set("")
		return
	}
	if g.drop {
		d.deviceMap.focus.Set("")
		d.stopMapDirection(g.link.id, g.link.send)
	} else if gear == nil && mapDistance2(g.current, g.start) < 6*6 && g.link.gear {
		g.link.click(d)
	}
}

func (l mapLink) click(d *viewState) {
	if d.deviceList.Value != deviceMapOverview {
		d.selectDeviceDetail(deviceMapOverview)
	}
	if l.channel {
		d.openMapChannel(l.id)
		return
	}
	d.openMapDirection(l.id, l.send)
}

func (g *mapDrag) draw(p *ui.Painter, r ui.Rect, k desktopkit.Kit, d *viewState) {
	if !g.active || !g.link.on || !g.link.editable || mapDistance2(g.start, g.current) < 6*6 {
		return
	}
	link := g.link
	link.b = g.current
	text := d.tr("拖到空白处，关闭此方向的全部同步")
	if g.drop {
		link.color = k.Color("text-error-primary")
		text = d.tr("松开关闭此方向的全部同步")
	}
	link.draw(p, r, 1)
	layout := p.ShapeText(text, s.FontSize(12), max(1, r.W-26))
	w, h := layout.Width+18, layout.Height+12
	x := r.X + max(4, min(g.current.X-w/2, r.W-w-4))
	y := r.Y + max(4, min(g.current.Y-h-8, r.H-h-4))
	p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, deviceCardBg(k), 8)
	p.Text(layout, x+9, y+6, link.color)
}
