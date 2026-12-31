package quickpanel

import "github.com/ebitengine/purego/objc"

func (*macPlatform) DropButtonDown() bool {
	return macSend(objc.ID(objc.GetClass("NSEvent")), "pressedMouseButtons")&1 != 0
}

// Listen only to modifier transitions, without an event tap or a new run loop.
// A physical key press is rechecked against secure input by HoldKey.
func (p *macPlatform) WatchDropKey(key string, changed func(bool)) func() {
	const flagsChangedMask = 1 << 12
	mask := holdModifierMask(key)
	if mask == 0 || !p.trusted() {
		return nil
	}
	events := objc.ID(objc.GetClass("NSEvent"))
	block := objc.NewBlock(func(_ objc.Block, event objc.ID) {
		changed(uint64(macSend(event, "modifierFlags"))&mask != 0)
	})
	observer := macSend(events, "addGlobalMonitorForEventsMatchingMask:handler:", uint64(flagsChangedMask), block)
	if observer == 0 {
		block.Release()
		return nil
	}
	return func() { macSend(events, "removeMonitor:", observer); block.Release() }
}
