package resident

import (
	"errors"
	"os"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

type xKey struct {
	code xproto.Keycode
	mods uint16
}

type xKeyboard struct {
	conn     *xgb.Conn
	root     xproto.Window
	keycodes map[xproto.Keysym]xproto.Keycode
	locks    uint16
	handlers map[xKey]func()
	dragAtom xproto.Atom
	onDrag   func(bool)
}

var keyboard *xKeyboard

func openKeyboard() (*xKeyboard, error) {
	if os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		return nil, errors.New("global keys on Wayland require the shortcut portal")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	setup := xproto.Setup(conn)
	count := byte(int(setup.MaxKeycode) - int(setup.MinKeycode) + 1)
	mapping, err := xproto.GetKeyboardMapping(conn, setup.MinKeycode, count).Reply()
	if err != nil || mapping == nil || mapping.KeysymsPerKeycode == 0 {
		conn.Close()
		return nil, errors.New("missing X11 keyboard mapping")
	}
	k := &xKeyboard{conn: conn, root: setup.DefaultScreen(conn).Root, handlers: make(map[xKey]func()), keycodes: make(map[xproto.Keysym]xproto.Keycode), locks: xproto.ModMaskLock}
	for i := range int(count) {
		sym := mapping.Keysyms[i*int(mapping.KeysymsPerKeycode)]
		if k.keycodes[sym] == 0 {
			k.keycodes[sym] = setup.MinKeycode + xproto.Keycode(i)
		}
	}
	if mods, e := xproto.GetModifierMapping(conn).Reply(); e == nil && mods != nil && mods.KeycodesPerModifier != 0 {
		for i, code := range mods.Keycodes {
			if code != 0 && (code == k.keycodes[0xff7f] || code == k.keycodes[0xff14]) {
				k.locks |= 1 << uint(i/int(mods.KeycodesPerModifier))
			}
		}
	}

	go k.events()
	return k, nil
}

func (k *xKeyboard) events() {
	for {
		ev, err := k.conn.WaitForEvent()
		if err != nil || ev == nil {
			return
		}
		if selection, ok := ev.(xfixes.SelectionNotifyEvent); ok {
			Post(func() {
				if selection.Selection == k.dragAtom && k.onDrag != nil {
					k.onDrag(selection.Owner != 0)
				}
			})
		}
		if key, ok := ev.(xproto.KeyPressEvent); ok {
			binding := xKey{key.Detail, (key.State & 0xff) &^ k.locks}
			Post(func() {
				if action := k.handlers[binding]; action != nil {
					action()
				}
			})
		}
	}
}

func xMods(s nativekey.Stroke) uint16 {
	var mods uint16
	if s.Ctrl {
		mods |= xproto.ModMaskControl
	}
	if s.Alt {
		mods |= xproto.ModMask1
	}
	if s.Shift {
		mods |= xproto.ModMaskShift
	}
	if s.Super {
		mods |= xproto.ModMask4
	}
	return mods
}

func registerKey(s nativekey.Stroke, fn func()) (func(), error) {
	if keyboard == nil {
		k, err := openKeyboard()
		if err != nil {
			return nil, err
		}
		keyboard = k
	}
	k := keyboard
	syms := nativekey.XKeysyms(s.Key)
	if len(syms) != 1 || k.keycodes[syms[0]] == 0 {
		return nil, errors.New("unsupported X11 key")
	}
	key := xKey{k.keycodes[syms[0]], xMods(s)}
	if k.handlers[key] != nil {
		return nil, errors.New("X11 key already registered")
	}
	var grabbed []uint16
	stop := func() {
		delete(k.handlers, key)
		for _, mods := range grabbed {
			xproto.UngrabKey(k.conn, key.code, k.root, mods)
		}
	}
	// X11 requires a passive grab for each combination of lock modifiers.
	for lock := k.locks; ; lock = (lock - 1) & k.locks {
		mods := key.mods | lock
		if err := xproto.GrabKeyChecked(k.conn, false, k.root, mods, key.code, xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
			stop()
			return nil, err
		}
		grabbed = append(grabbed, mods)
		if lock == 0 {
			break
		}
	}
	k.handlers[key] = fn
	return stop, nil
}
