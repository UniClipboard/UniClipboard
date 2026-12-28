package desktopui

import "math"

// All positions are logical, relative to the top left of the zoomable map.
// Apply Scale to both cards and connectors when fitting them in the viewport.
type mapPoint struct{ X, Y float32 }

type mapRect struct {
	X, Y, W, H float32
	// The inward-facing attachment point relative to the card center. Zero
	// means a regular rectangle, intersected directly by the line of sight.
	port mapPoint
}

func (r mapRect) center() mapPoint {
	return mapPoint{r.X + r.W/2, r.Y + r.H/2}
}

type deviceMapLayout struct {
	Width, Height, Scale        float32
	Home                        mapRect
	Peers, Channels, Candidates []mapRect
	PeerGears                   [][2]mapPoint // send, receive
	ChannelGears                []mapPoint
	Dense                       bool // Only the active peer shows its two directional gears.
}

// The perimeter runs clockwise from the upper left. Equal side counts and
// an odd top count keep the first peer directly above the local device.
type deviceMapRing struct {
	top, side, bottom                  int
	center                             mapPoint
	width, height, cardW, cardH, curve float32
}

func newDeviceMapRing(n int) deviceMapRing {
	r := deviceMapRing{top: 1 + 2*(n/8), cardW: 205, cardH: 89, curve: 20}
	r.side = max(0, int(math.Round((float64(n-r.top)-max(1, float64(n)*.23))/2)))
	r.bottom = n - r.top - r.side*2
	switch n {
	case 0:
		r.top, r.bottom = 0, 0
	case 2:
		r.top, r.side, r.bottom = 0, 1, 0
	case 3:
		r.top, r.side, r.bottom = 2, 0, 1
	}
	switch {
	case n >= 15:
		r.cardW, r.cardH, r.curve = 166, 62, 22
	case n > 7:
		r.cardW, r.cardH, r.curve = 187, 75, 32
	}
	return r
}

func layoutDeviceMap(w, h float32, peers, channels, candidates int) deviceMapLayout {
	w, h = max(w, 1), max(h, 1)
	n := peers + channels
	r := newDeviceMapRing(n)
	cols := max(1, r.top, r.bottom)
	// Multiple rows keep large candidate lists from turning into a single
	// very wide strip. Reserve the same depth below the ring to center Home.
	introCols := max(8, int(math.Ceil(math.Sqrt(float64(candidates)))))
	introRows := (candidates + introCols - 1) / introCols
	introH := 44 * float32(introRows)
	minW := max(float32(858), 157*float32(cols)+46, 114*float32(min(introCols, candidates))+20)
	minH := max(float32(640), float32(r.side+2)*(r.cardH+11)+188) + 2*introH
	scale := min(1, w/minW, h/minH)
	l := deviceMapLayout{Width: w / scale, Height: h / scale, Scale: scale, Dense: n > 7}
	r.center = mapPoint{l.Width / 2, l.Height / 2}
	r.width = min(l.Width, max(1280, minW))
	r.height = min(l.Height, max(940, minH), max(minH, r.width*.80+2*introH)) - 2*introH
	r.cardW = min(r.cardW, (r.width-44)/float32(cols)-10)
	homeW, homeH := float32(167), float32(157)
	if n >= 15 {
		homeW, homeH = 150, 136
	}
	l.Home = mapCard(r.center.X, r.center.Y, homeW, homeH)
	l.Peers = make([]mapRect, peers)
	l.PeerGears = make([][2]mapPoint, peers)
	for i := range peers {
		// Alternate clockwise and counterclockwise. Remaining positions form
		// a contiguous lower arc for the external channels.
		delta := (i + 1) / 2
		if i%2 == 0 {
			delta = -delta
		}
		index := (r.top/2 + delta + n) % n
		if n == 3 {
			index = i
		}
		l.Peers[i] = r.at(index)
		l.PeerGears[i] = l.gears(l.Peers[i])
	}
	l.Channels = make([]mapRect, channels)
	l.ChannelGears = make([]mapPoint, channels)
	for i := range channels {
		index := (r.top/2 - (peers+1)/2 - i + n) % n
		if n == 3 {
			index = i + peers
		}
		if n == 1 {
			r.top, r.bottom = 0, 1
		}
		l.Channels[i] = r.at(index)
		l.ChannelGears[i] = l.channelGear(i)
	}
	l.Candidates = make([]mapRect, candidates)
	for i := range candidates {
		row := i / introCols
		count := min(introCols, candidates-row*introCols)
		pitch := min(float32(165), (r.width-20)/float32(count))
		x := r.center.X + (float32(i%introCols)-float32(count-1)/2)*pitch
		y := r.center.Y - r.height/2 - introH + 27 + 44*float32(row)
		l.Candidates[i] = mapCard(x, y, pitch-8, 32)
	}
	return l
}

func mapCard(cx, cy, w, h float32) mapRect {
	return mapRect{X: cx - w/2, Y: cy - h/2, W: w, H: h}
}

func (r deviceMapRing) at(i int) mapRect {
	switch {
	case i < r.top:
		return r.rowCard(i, r.top, -1)
	case i < r.top+r.side:
		return r.sideCard(i-r.top, 1)
	case i < r.top+r.side+r.bottom:
		return r.rowCard(i-r.top-r.side, r.bottom, 1)
	default:
		return r.sideCard(r.top+2*r.side+r.bottom-i-1, -1)
	}
}

func (r deviceMapRing) rowCard(i, n int, sign float32) mapRect {
	steps := float32(max(n-1, 1))
	k := sign * float32(n-1-2*i)
	t := k / steps
	pitch := max(r.cardW+10, min((r.width-r.cardW-44)/steps, r.width*max(.20, .48/steps)))
	x := r.center.X + k*pitch/2
	y := r.center.Y + sign*(r.height/2-38-r.cardH/2-r.curve*t*t)
	card := mapCard(x, y, r.cardW, r.cardH)
	// Aim toward the inside corner, leaving room for both directions and
	// routing clear of the first and last cards on each vertical side.
	card.port = mapPoint{-t * (r.cardW/2 - 25), -sign * r.cardH / 2}
	return card
}

func (r deviceMapRing) sideCard(i int, sign float32) mapRect {
	t := float32(2*i-r.side+1) / float32(max(1, r.side-1))
	extent := r.height/2 - 38 - r.cardH*1.5 - r.curve - 42
	if r.top == 1 && r.bottom <= 1 {
		extent = .23 * r.height
	}
	bow := min(float32(24), max(3, 32-float32(r.side)*8))
	x := r.center.X + sign*(r.width/2-r.cardW/2-22-bow*t*t)
	card := mapCard(x, r.center.Y+t*extent, r.cardW, r.cardH)
	card.port = mapPoint{-sign * r.cardW / 2, 0}
	return card
}

func (l deviceMapLayout) peerOffset(send bool) float32 {
	offset := float32(22)
	if l.Dense {
		offset = 18
	}
	if send {
		return -offset
	}
	return offset
}

// mapRay returns the visible segment in local-to-remote order. A negative
// offset is the send lane. Reverse the endpoints for a receive arrow.
func mapRay(home, node mapRect, offset float32) (start, end mapPoint) {
	a, b := home.center(), node.center()
	b.X += node.port.X
	b.Y += node.port.Y
	dx, dy := b.X-a.X, b.Y-a.Y
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length == 0 {
		return a, b
	}
	ox, oy := -offset*dy/length, offset*dx/length
	a.X += ox
	a.Y += oy
	if node.port.Y != 0 || node.port.X == 0 {
		b.X += ox
	}
	if node.port.Y == 0 {
		b.Y += oy
	}
	start = mapExit(home, a, b)
	end = mapExit(node, b, a)
	return start, end
}

func mapExit(box mapRect, a, b mapPoint) mapPoint {
	dx, dy := b.X-a.X, b.Y-a.Y
	t := float32(1)
	if dx > 0 {
		t = min(t, (box.X+box.W-a.X)/dx)
	} else if dx < 0 {
		t = min(t, (box.X-a.X)/dx)
	}
	if dy > 0 {
		t = min(t, (box.Y+box.H-a.Y)/dy)
	} else if dy < 0 {
		t = min(t, (box.Y-a.Y)/dy)
	}
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length > 0 {
		t += 4 / length
	}
	return mapPoint{a.X + dx*t, a.Y + dy*t}
}

func (l deviceMapLayout) gears(peer mapRect) [2]mapPoint {
	var pair [2]mapPoint
	var unit [2]mapPoint
	for i := range pair {
		a, b := mapRay(l.Home, peer, l.peerOffset(i == 0))
		pair[i] = mapPoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
		length := float32(math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)))
		if length > 0 {
			unit[i] = mapPoint{(b.X - a.X) / length, (b.Y - a.Y) / length}
		}
	}
	// Diagonal ports narrow the lane separation. Stagger the two controls
	// by the minimum distance needed to clear each other's hit areas.
	dx, dy := pair[1].X-pair[0].X, pair[1].Y-pair[0].Y
	if gap := 35*35 - dx*dx - dy*dy; gap > 0 {
		shift := float32(math.Sqrt(float64(gap))) / 2
		if dx*(unit[0].X+unit[1].X)+dy*(unit[0].Y+unit[1].Y) < 0 {
			shift = -shift
		}
		pair[0].X -= unit[0].X * shift
		pair[0].Y -= unit[0].Y * shift
		pair[1].X += unit[1].X * shift
		pair[1].Y += unit[1].Y * shift
	}
	return pair
}

func (l deviceMapLayout) channelGear(i int) mapPoint {
	a, b := mapRay(l.Home, l.Channels[i], 0)
	for _, t := range [...]float32{.66, .75, .56, .81, .45} {
		p := mapPoint{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t}
		if l.clearGear(p, i) {
			return p
		}
	}
	return mapPoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
}

func (l deviceMapLayout) clearGear(p mapPoint, i int) bool {
	nearby := func(q mapPoint) bool {
		dx, dy := p.X-q.X, p.Y-q.Y
		return dx*dx+dy*dy < 34*34
	}
	// Both groups are contiguous. The last pair of peers borders the channel arc.
	for _, pair := range l.PeerGears[max(0, len(l.PeerGears)-2):] {
		if nearby(pair[0]) || nearby(pair[1]) {
			return false
		}
	}
	return i == 0 || (!nearby(l.ChannelGears[0]) && !nearby(l.ChannelGears[i-1]))
}
