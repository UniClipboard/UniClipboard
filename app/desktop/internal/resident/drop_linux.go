package resident

import (
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// WatchDrag observes only ownership changes of XdndSelection. No grabs,
// reading selection data, or polling the clipboard. All callbacks run on
// the existing shortcut dispatcher.
func WatchDrag(changed func(bool)) func() {
	if keyboard == nil {
		k, err := openKeyboard()
		if err != nil {
			return nil
		}
		keyboard = k
	}
	k := keyboard
	if k.dragAtom == 0 {
		const name = "XdndSelection"
		atom, err := xproto.InternAtom(k.conn, false, uint16(len(name)), name).Reply()
		if err != nil || atom == nil || xfixes.Init(k.conn) != nil {
			return nil
		}
		if _, err := xfixes.QueryVersion(k.conn, 5, 0).Reply(); err != nil {
			return nil
		}
		k.dragAtom = atom.Atom
	}
	const mask = xfixes.SelectionEventMaskSetSelectionOwner | xfixes.SelectionEventMaskSelectionWindowDestroy | xfixes.SelectionEventMaskSelectionClientClose
	if err := xfixes.SelectSelectionInputChecked(k.conn, k.root, k.dragAtom, mask).Check(); err != nil {
		return nil
	}
	k.onDrag = changed
	return func() {
		k.onDrag = nil
		xfixes.SelectSelectionInput(k.conn, k.root, k.dragAtom, 0)
	}
}
