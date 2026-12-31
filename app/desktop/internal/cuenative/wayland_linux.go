package cuenative

import (
	"encoding/binary"
	"math"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	wl "github.com/uniclipboard/unic/internal/waylandwire"
)

// A compositor with no X display needs a non-keyboard layer surface. A
// regular xdg_toplevel could take focus away from the application being used.
type layer struct {
	conn                                          *wl.Conn
	owner                                         *surface
	compositor, shm, seat, pointer, surface, role uint32
	// New object IDs must reach the compositor in allocation order. A
	// newly attached pointer can arrive during a frame submission.
	write                sync.Mutex
	viewport, fractional uint32
	width                int
	x, y                 float64
}

func openLayer(w *surface) display {
	c, err := wl.Dial(wl.SocketPath())
	if err != nil {
		return nil
	}
	l := &layer{conn: c, owner: w}
	c.WriteTimeout = 250 * time.Millisecond
	if !l.bind() {
		c.Close()
		return nil
	}
	return l
}

func (l *layer) request(object uint32, opcode uint16, params ...uint32) bool {
	return l.conn.Send(object, opcode, wl.EncodeU32s(params...), nil) == nil
}

func (l *layer) bind() bool {
	reg, globals, err := l.conn.DiscoverRegistry()
	if err != nil {
		return false
	}
	bind := func(name string, v uint32) uint32 {
		g := globals[name]
		id := l.conn.AllocateID()
		if g.Version < v || l.conn.BindGlobal(reg, g.Name, name, v, id) != nil {
			return 0
		}
		return id
	}
	shell := bind("zwlr_layer_shell_v1", 1)
	l.compositor, l.shm, l.seat = bind("wl_compositor", 3), bind("wl_shm", 1), bind("wl_seat", 1)
	if shell == 0 || l.compositor == 0 || l.shm == 0 || l.seat == 0 {
		return false
	}
	l.surface, l.role = l.conn.AllocateID(), l.conn.AllocateID()
	if !l.request(l.compositor, 0, l.surface) {
		return false
	}
	// get_layer_surface, compositor-selected output, overlay, no keyboard.
	data := append(wl.EncodeU32s(l.role, l.surface, 0, 3), wl.EncodeString("unic-cue")...)
	anchor, gap := uint32(2), uint32(48)
	if l.owner.card != nil {
		gap = 20
		if l.owner.card.Position == "left" {
			anchor |= 4
		} else {
			anchor |= 8
		}
	}
	if l.conn.Send(shell, 0, data, nil) != nil ||
		!l.request(l.role, 1, anchor) || !l.request(l.role, 3, 0, gap, gap, gap) {
		return false
	}
	// A viewport maps the whole physical buffer to logical surface units.
	// The protocol requires wl_surface.buffer_scale to stay at its default 1.
	l.owner.scale = max(1, l.owner.scale)
	if globals["wp_viewporter"].Version > 0 {
		manager := bind("wp_viewporter", 1)
		l.viewport = l.conn.AllocateID()
		if manager == 0 || !l.request(manager, 1, l.viewport, l.surface) {
			return false
		}
		if globals["wp_fractional_scale_manager_v1"].Version > 0 {
			manager = bind("wp_fractional_scale_manager_v1", 1)
			l.fractional = l.conn.AllocateID()
			return manager != 0 && l.request(manager, 1, l.fractional, l.surface)
		}
		return true
	}
	l.owner.scale = math.Round(l.owner.scale)
	return l.request(l.surface, 8, uint32(l.owner.scale))
}

func (l *layer) available() int { return 640 }

func (l *layer) configure(w *surface, width int) bool {
	if l.viewport != 0 && !l.request(l.viewport, 2, uint32(width), uint32(w.frameHeight())) {
		return false
	}
	if !l.request(l.role, 0, uint32(width), uint32(w.frameHeight())) || !l.region(width) {
		return false
	}
	if l.width != 0 {
		return true
	}
	// The first commit must be bufferless. Wait for configure, acknowledge
	// its serial and only then attach pixels. Leave keyboard interactivity off.
	if !l.request(l.surface, 6) {
		return false
	}
	ready := false
	err := l.conn.Dispatch(time.Now().Add(250*time.Millisecond), func(id uint32, op uint16, b []byte) bool {
		if !l.handle(w, id, op, b) {
			return true
		}
		ready = id == l.role && op == 0
		return ready
	})
	return err == nil && ready
}

func (l *layer) region(width int) bool {
	region := l.conn.AllocateID()
	if !l.request(l.compositor, 1, region) {
		return false
	}
	h := l.owner.frameHeight()
	if l.owner.card != nil && l.owner.card.Compact {
		h = 0
	} // An empty input region passes every pointer event through.

	for i := range h {
		dy := max(0., radius-float64(i)-.5, float64(i)+.5-float64(h)+radius)
		x := uint32(math.Round(radius - math.Sqrt(radius*radius-dy*dy)))
		if !l.request(region, 1, x, uint32(i), uint32(width)-2*x, 1) {
			return false
		}
	}
	return l.request(l.surface, 5, region) && l.request(region, 0)
}

// Each frame has private kernel-backed storage. Close the descriptor after
// transfer and retire the buffer after commit. Never modify compositor-owned
// pixels or keep an idle shared-memory pool.
func (l *layer) buffer(data []byte, width, h int) uint32 {
	fd, err := unix.MemfdCreate("unic-cue", unix.MFD_CLOEXEC)
	if err != nil {
		return 0
	}
	defer func() { _ = unix.Close(fd) }()
	if n, err := unix.Write(fd, data); err != nil || n != len(data) {
		return 0
	}
	pool, buf := l.conn.AllocateID(), l.conn.AllocateID()
	if l.conn.Send(l.shm, 0, wl.EncodeU32s(pool, uint32(len(data))), unix.UnixRights(fd)) != nil {
		return 0
	}
	if !l.request(pool, 0, buf, 0, uint32(width), uint32(h), uint32(width)*4, 0) || !l.request(pool, 1) {
		return 0
	}
	return buf
}

func (l *layer) submit(data []byte, width, h, left int) bool {
	l.write.Lock()
	defer l.write.Unlock()
	logical := int(l.owner.width)
	first := l.width == 0
	if logical != l.width && !l.configure(l.owner, logical) {
		return false
	}
	l.width = logical
	damage := uint32(left * logical / width)
	buf := l.buffer(data, width, h)
	if buf == 0 || !l.request(l.surface, 1, buf, 0, 0) || !l.request(l.surface, 2, damage, 0, uint32(logical)-damage, uint32(l.owner.frameHeight())) || !l.request(l.surface, 6) || !l.request(buf, 0) {
		return false
	}
	if first {
		go l.read()
	}
	return true
}

func (l *layer) read() {
	_ = l.conn.Dispatch(time.Time{}, func(id uint32, op uint16, b []byte) bool {
		l.write.Lock()
		defer l.write.Unlock()
		return !l.handle(l.owner, id, op, b)
	})
	l.owner.lost()
}

func (l *layer) handle(w *surface, id uint32, op uint16, b []byte) bool {
	get := binary.LittleEndian.Uint32
	switch id {
	case l.fractional:
		if id != 0 && op == 0 && len(b) >= 4 {
			scale := float64(get(b)) / 120
			resident.Post(func() { l.applyScale(scale) })
		}
	case l.role:
		return op == 0 && len(b) >= 12 && l.request(l.role, 6, get(b))
	case l.seat:
		if op == 0 && len(b) >= 4 && get(b)&1 != 0 && l.pointer == 0 {
			l.pointer = l.conn.AllocateID()
			return l.request(l.seat, 0, l.pointer)
		}
	case l.pointer:
		switch {
		case op == 1:
			w.event(leave, 0, 0)
		case op == 0 && len(b) >= 16, op == 2 && len(b) >= 12:
			l.x, l.y = float64(int32(get(b[len(b)-8:])))/256, float64(int32(get(b[len(b)-4:])))/256
			w.event(move, l.x, l.y)
		case op == 3 && len(b) >= 16 && get(b[8:]) == 0x110:
			kind := up
			if get(b[12:]) == 1 {
				kind = down
			}
			w.event(kind, l.x, l.y)
		}
	}
	return true
}

// Preferred scale may arrive during configure or after a move to another
// output. Only the resident thread may replace the visible surface's bitmap.
func (l *layer) applyScale(scale float64) {
	w := l.owner
	if w.closed || w.display != l || scale < 1 || scale > 8 || scale == w.scale {
		return
	}
	w.scale = scale
	w.countdown = false
	if !w.renderAtScale() {
		w.input.Lost()
	}
}

func (l *layer) destroy() { l.conn.Close() }
