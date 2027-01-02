//go:build linux || freebsd

package nativeboard

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/uniclipboard/unic/sourceapp"
)

func isWaylandSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
}

func localX11() *xgb.Conn {
	display := os.Getenv("DISPLAY")
	if !strings.HasPrefix(display, ":") && !strings.HasPrefix(display, "unix:") {
		return nil
	}
	c, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil
	}
	return c
}

// Wayland does not expose another client's clipboard application. The
// XWayland clipboard owner can be the compositor's bridge window.
func sourceX11() *xgb.Conn {
	if isWaylandSession() {
		return nil
	}
	return localX11()
}

func sourceAtom(c *xgb.Conn, name string) xproto.Atom {
	a, err := xproto.InternAtom(c, true, uint16(len(name)), name).Reply()
	if err != nil {
		return 0
	}
	return a.Atom
}
func selectionOwner(c *xgb.Conn) xproto.Window {
	atom := sourceAtom(c, "CLIPBOARD")
	if atom == 0 {
		return 0
	}
	r, err := xproto.GetSelectionOwner(c, atom).Reply()
	if err != nil {
		return 0
	}
	return r.Owner
}
func ClipboardOwnerRevision() uint64 {
	c := sourceX11()
	if c == nil {
		return 0
	}
	defer c.Close()
	return uint64(selectionOwner(c))
}
func ClipboardSource() (uint64, *sourceapp.Application) {
	c := sourceX11()
	if c == nil {
		return 0, nil
	}
	defer c.Close()
	owner := selectionOwner(c)
	return uint64(owner), x11Source(c, owner)
}

func x11Source(c *xgb.Conn, owner xproto.Window) *sourceapp.Application {
	// The public source application vocabulary has no FreeBSD identity.
	if runtime.GOOS == "freebsd" || owner == 0 {
		return nil
	}
	// WM_CLASS is an application identity, unlike WM_NAME (a window title).
	r, err := xproto.GetProperty(c, false, owner, xproto.AtomWmClass, xproto.AtomString, 0, 128).Reply()
	if err != nil || r == nil || r.Format != 8 {
		return nil
	}
	names := strings.Split(strings.TrimRight(string(r.Value), "\x00"), "\x00")
	id := names[len(names)-1]
	a := &sourceapp.Application{Platform: "linux", Identifier: id, Name: id, Attribution: "clipboard_owner"}
	if a.Validate() != nil {
		return nil
	}
	a.IconPNG = CachedIcon("linux:"+id, func() []byte {
		atom := sourceAtom(c, "_NET_WM_ICON")
		if atom == 0 {
			return nil
		}
		r, err := xproto.GetProperty(c, false, owner, atom, xproto.AtomCardinal, 0, 1<<20).Reply()
		if err != nil || r == nil || r.Format != 32 || r.BytesAfter != 0 {
			return nil
		}
		data := r.Value
		for len(data) >= 8 {
			w, h := uint64(xgb.Get32(data)), uint64(xgb.Get32(data[4:]))
			data = data[8:]
			if w == 0 || h == 0 || w*h > uint64(len(data)/4) {
				return nil
			}
			if w <= 128 && h <= 128 {
				img := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
				for y := 0; y < int(h); y++ {
					for x := 0; x < int(w); x++ {
						v := xgb.Get32(data[(y*int(w)+x)*4:])
						img.SetNRGBA(x, y, color.NRGBA{byte(v >> 16), byte(v >> 8), byte(v), byte(v >> 24)})
					}
				}
				var b bytes.Buffer
				if png.Encode(&b, img) == nil {
					return SmallPNG(b.Bytes())
				}
				return nil
			}
			data = data[int(w*h)*4:]
		}
		return nil
	})
	return a
}
