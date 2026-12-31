package devices

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

// Pose is relative to the fitted view. Changing device count or window size
// therefore keeps a centered map centered, without a second layout pass.
type mapPose struct{ zoom, x, y float32 }

func (m mapPose) bounded(size ui.Size) mapPose {
	dx, dy := size.Width*m.zoom/2, size.Height*m.zoom/2
	m.x, m.y = max(-dx, min(dx, m.x)), max(-dy, min(dy, m.y))
	return m
}

func (m mapPose) zoomAt(size ui.Size, x, y, factor float32) mapPose {
	zoom := min(5, max(.6, m.zoom*factor))
	x, y = x-size.Width/2, y-size.Height/2
	return mapPose{zoom, x + (m.x-x)*zoom/m.zoom, y + (m.y-y)*zoom/m.zoom}.bounded(size)
}

type mapScene struct {
	layout      deviceMapLayout
	peers       []device
	channels    []desktopmodel.ExternalChannel
	candidates  []desktopmodel.DeviceCandidate
	scale, x, y float32
	links       []mapLink
}

func (f *mapScene) point(p mapPoint) mapPoint {
	return mapPoint{p.X*f.scale + f.x, p.Y*f.scale + f.y}
}

func (f *mapScene) box(b mapRect) mapRect {
	return mapRect{X: b.X*f.scale + f.x, Y: b.Y*f.scale + f.y, W: b.W * f.scale, H: b.H * f.scale}
}

func (d *Page) newMapScene(size ui.Size, pose mapPose) *mapScene {
	f := &mapScene{peers: d.deviceMapPeers()}
	if !d.deviceMap.hideChannels {
		f.channels = d.actions.Channels()
	}
	if d.deviceMap.showCandidates {
		f.candidates = d.candidates
	}
	// Keep the ring centered and the discovery row clear of the approvals
	// and the floating tools at every fitted size.
	height := size.Height
	switch {
	case len(f.candidates) > 0:
		height = max(1, height-104)
	case size.Height < 640 || len(f.peers)+len(f.channels) > 7:
		height = max(1, height-72)
	}
	f.layout = layoutDeviceMap(size.Width, height, len(f.peers), len(f.channels), len(f.candidates))
	pose = pose.bounded(size)
	f.scale = f.layout.Scale * pose.zoom
	f.x = (size.Width-f.layout.Width*f.scale)/2 + pose.x
	f.y = (size.Height-f.layout.Height*f.scale)/2 + pose.y
	return f
}

func (d *Page) deviceMapBody(k desktopkit.Kit) {
	m := &d.deviceMap
	m.init()
	ui.OnCleanup(func() {
		m.popup.Set(mapGearTarget{})
		m.focus.Set("")
	})
	ui.Watch(func() bool {
		d.revision.Signal().Get()
		return d.mapPopupValid(m.popup.Get())
	}, func(valid, _ bool) {
		if !valid {
			m.popup.Set(mapGearTarget{})
		}
	})
	ui.Column().Key("device-map-workspace").Style(s.Width(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(0)).Children(func() {
		ui.DynamicOn(func() bool { d.revision.Signal().Get(); return d.globalSyncEnabled() }, func(_ bool) { d.deviceSyncWarning(k) })
		stage := ui.Box().Key("device-map").Role(ui.RoleRegion).Label(d.tr("连接地图")).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Overflow(s.Clip), s.Background(deviceCanvasBg(k)))
		size := stage.Size()
		var scene *mapScene
		var panel ui.Element
		var drag mapDrag
		pulses := mapPulseClock{start: ui.Current().Now()}
		dot := mapAccent(k).Alpha(.16)
		stage.Draw(func(p *ui.Painter, r ui.Rect) { drawMapGrid(p, r, dot) })
		stage.OnScroll(func(ev ui.ScrollEvent) bool {
			// mygo runs ancestor handlers before the panel's ScrollView.
			if panel.Valid() {
				x, y := stage.LocalToWindow(ev.X, ev.Y)
				if panel.Bounds().Contains(ui.Point{X: x, Y: y}) {
					return false
				}
			}
			if !drag.active && ev.DY != 0 {
				m.popup.Set(mapGearTarget{})
				factor := float32(math.Exp(float64(max(-120, min(120, -ev.DY))) * .003))
				m.pose.Set(m.pose.Peek().zoomAt(size.Peek(), ev.X, ev.Y, factor))
			}
			return true
		})
		stage.OnHover(func(hovered bool) {
			if !hovered && !drag.active {
				m.focus.Set("")
			}
		})
		stage.OnPointerMove(func(x, y float32) {
			if scene != nil && !drag.active {
				m.focus.Set(scene.nodeAt(mapPoint{x, y}, m.focus.Peek()))
			}
		})
		pointer := func(ev ui.PointerEvent, gear *mapLink) {
			if scene != nil {
				if gear == nil && ev.Kind == ui.PointerPress && d.deviceList.Value != deviceMapOverview {
					d.Select(deviceMapOverview)
				}
				drag.pointer(d, stage, scene, ev, gear)
			}
		}
		stage.OnPointer(func(ev ui.PointerEvent) { pointer(ev, nil) })
		stage.DrawOver(func(p *ui.Painter, r ui.Rect) { drag.draw(p, r, k, d) })
		stage.Children(func() {
			type frame struct {
				size     ui.Size
				pose     mapPose
				revision uint64
			}
			ui.DynamicOn(func() frame { return frame{size.Get(), m.pose.Get(), d.revision.Signal().Get()} }, func(view frame) {
				if view.size.Width < 1 || view.size.Height < 1 {
					return
				}
				m.stageSize = view.size
				scene = d.newMapScene(view.size, view.pose)
				d.renderMapScene(k, scene, view.size, pointer, &pulses)
				d.mapTools(k, view.size)
				panel = d.mapPanel(k, scene, view.size)
			})
			d.mapZoomButtons(k, size)
		})
	})
}

func drawMapGrid(p *ui.Painter, r ui.Rect, dot s.Color) {
	for x := r.X + 10; x < r.X+r.W; x += 20 {
		for y := r.Y + 10; y < r.Y+r.H; y += 20 {
			p.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, dot, 1)
		}
	}
}

func (d *Page) mapZoomButtons(k desktopkit.Kit, size ui.Reader[ui.Size]) {
	m := &d.deviceMap
	mapToolGroup(k).Key("map-zoom").Style(s.Left(12), s.Bottom(12)).Children(func() {
		for _, item := range []struct {
			title  string
			icon   desktopkit.IconName
			factor float32
		}{
			{d.tr("缩小地图"), desktopkit.IconRemove, .8},
			{d.tr("放大地图"), desktopkit.IconAdd, 1.25},
			{d.tr("适应画布"), desktopkit.IconMaximize, 0},
		} {
			k.Button("", desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Variant: desktopkit.Subtle, Icon: item.icon, Label: item.title, Tooltip: item.title}).Key(item.title).OnClick(func() {
				if item.factor == 0 {
					m.fit()
					return
				}
				sz := size.Peek()
				m.pose.Set(m.pose.Peek().zoomAt(sz, sz.Width/2, sz.Height/2, item.factor))
			})
		}
	})
}

func (d *Page) renderMapScene(k desktopkit.Kit, f *mapScene, size ui.Size, pointer func(ui.PointerEvent, *mapLink), pulses *mapPulseClock) {
	active := ui.NewMemo(d.deviceMap.activeNode)
	type wires struct{ links []mapLink }
	drawn := ui.NewMemo(func() *wires {
		focus := ""
		if f.layout.Dense {
			focus = active.Get()
		}
		return &wires{d.mapLinks(k, f, focus)}
	})
	ui.DynamicOn(active.Get, func(id string) {
		links := drawn.Peek().links
		f.links = links
		f.drawWires(size, links, id)
		// Keep the map still while checking a fingerprint or editing a device.
		if d.deviceList.Value == deviceMapOverview {
			pulses.render(f, id)
		}
	})
	// Track the group so that Tab can move from the card to its sibling
	// buttons without unmounting the next target on blur.
	nodes := ui.Box().Key("map-nodes").PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(size.Width), s.Height(size.Height))
	nodes.OnFocusLeave(func() {
		if d.deviceMap.activeGear().id == "" {
			d.deviceMap.focus.Set("")
		}
	})
	nodes.Children(func() {
		// Insert controls after their card in Tab order. The wires themselves
		// remain clickable and draggable even before their controls appear.
		controls := func(id string) {
			ui.Show(func() bool { return active.Get() == id }, func() {
				for _, link := range drawn.Peek().links {
					if link.gear && link.target().nodeID() == id {
						d.mapGear(k, link, f.scale, size, pointer)
					}
				}
			})
		}
		if home := d.deviceByID("local"); home != nil {
			d.mapDeviceCard(k, *home, f.box(f.layout.Home), f.scale)
		}
		for i, v := range f.peers {
			d.mapDeviceCard(k, v, f.box(f.layout.Peers[i]), f.scale)
			controls(v.id)
		}
		for i, ch := range f.channels {
			d.mapChannelCard(k, ch, f.box(f.layout.Channels[i]), f.scale)
			controls("channel:" + ch.ID)
		}
		for i, c := range f.candidates {
			d.mapCandidateCard(k, c, f.box(f.layout.Candidates[i]), f.scale)
		}
	})
}
func (f *mapScene) drawWires(size ui.Size, links []mapLink, focus string) {
	ui.Box().Key("map-wires").PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(size.Width), s.Height(size.Height)).Draw(func(p *ui.Painter, r ui.Rect) {
		for _, link := range links {
			if focus != "" && focus != "local" && link.gear && link.target().nodeID() != focus {
				link.color = link.color.Alpha(.4)
			}
			link.draw(p, r, f.scale)
		}
	})
}
