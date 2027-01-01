package quickpanel

import "github.com/ebitengine/purego/objc"

func (*macPlatform) DropButtonDown() bool {
	return macSend(objc.ID(objc.GetClass("NSEvent")), "pressedMouseButtons")&1 != 0
}

// Observe transitions on the existing AppKit loop. No event tap, idle timer,
// general pasteboard access, or reads of dragged content.
func (p *macPlatform) WatchDrop(key string, changed func(bool), motion func(int, int, bool)) func() {
	const (
		leftDown     = 1
		leftUp       = 2
		leftDragged  = 6
		flagsChanged = 12
	)
	events := objc.ID(objc.GetClass("NSEvent"))
	var mask uint64
	var board, baseline objc.ID
	var pressed, dragging bool
	if changed != nil {
		mask |= 1 << flagsChanged
	}
	if motion != nil {
		mask |= 1<<leftDown | 1<<leftUp | 1<<leftDragged
		// NSPasteboard.Name.drag.rawValue, separate from the system clipboard.
		name := macSend(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", "Apple CFPasteboard drag")
		board = macSend(macSend(objc.ID(objc.GetClass("NSPasteboard")), "pasteboardWithName:", name), "retain")
	}
	modifier := holdModifierMask(key)
	block := objc.NewBlock(func(_ objc.Block, event objc.ID) {
		switch macSend(event, "type") {
		case flagsChanged:
			changed(uint64(macSend(event, "modifierFlags"))&modifier != 0)
		case leftDown, leftUp:
			pressed = macSend(event, "type") == leftDown
			dragging = false
			motion(0, 0, false)
			if pressed {
				baseline = macSend(board, "changeCount")
			}
		case leftDragged:
			if !pressed || p.secure() {
				return
			}
			if !dragging {
				if macSend(board, "changeCount") == baseline || !macDropTypes(board) {
					return
				}
				dragging = true
			}
			pt := objc.Send[macAXPoint](events, objc.RegisterName("mouseLocation"))
			motion(int(pt.X), int(pt.Y), true)
		}
	})
	observer := macSend(events, "addGlobalMonitorForEventsMatchingMask:handler:", mask, block)
	cleanup := func() {
		if board != 0 {
			macSend(board, "release")
		}
		block.Release()
	}
	if observer == 0 {
		cleanup()
		return nil
	}
	return func() { macSend(events, "removeMonitor:", observer); cleanup() }
}

// Check only advertised formats. Reading a promised file here can force its download.
func macDropTypes(board objc.ID) bool {
	types := macSend(board, "types")
	for _, name := range []string{"public.file-url", "public.utf8-plain-text", "public.png", "public.tiff", "NSFilenamesPboardType"} {
		format := macSend(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", name)
		if objc.Send[bool](types, objc.RegisterName("containsObject:"), format) {
			return true
		}
	}
	return false
}
