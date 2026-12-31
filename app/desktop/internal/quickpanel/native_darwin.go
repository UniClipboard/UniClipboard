//go:build darwin

package quickpanel

import (
	"os"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

type macPlatform struct {
	focusChecker func() bool
	trusted      func() bool
	secure       func() bool
	flags        func(int32) uint64
	keyDown      func(int32, uint16) bool
	eventCount   func(int32, uint32) uint32
	eventAge     func(int32, uint32) float64
	create       func(uintptr, uint16, bool) uintptr
	setFlags     func(uintptr, uint64)
	setIntField  func(uintptr, uint32, int64)
	post         func(int32, uintptr)
	release      func(uintptr)

	placementBusy atomic.Bool
}

// NewNative creates the host adapter without requesting permissions or showing UI.
func NewNative() Platform {
	p := &macPlatform{}
	for _, lib := range []struct {
		path    string
		symbols map[string]any
	}{
		{"/System/Library/Frameworks/AppKit.framework/AppKit", nil},
		{"/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", map[string]any{"AXIsProcessTrusted": &p.trusted}},
		{"/System/Library/Frameworks/Carbon.framework/Carbon", map[string]any{"IsSecureEventInputEnabled": &p.secure}},
		{"/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", map[string]any{
			"CGEventSourceFlagsState": &p.flags, "CGEventSourceKeyState": &p.keyDown,
			"CGEventSourceCounterForEventType": &p.eventCount, "CGEventSourceSecondsSinceLastEventType": &p.eventAge,
			"CGEventCreateKeyboardEvent": &p.create, "CGEventSetFlags": &p.setFlags,
			"CGEventSetIntegerValueField": &p.setIntField, "CGEventPostToPid": &p.post,
		}},
		{"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", map[string]any{"CFRelease": &p.release}},
	} {
		handle, err := purego.Dlopen(lib.path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return unsupportedPlatform{}
		}
		for name, dest := range lib.symbols {
			symbol, err := purego.Dlsym(handle, name)
			if err != nil {
				return unsupportedPlatform{}
			}
			purego.RegisterFunc(dest, symbol)
		}
	}
	return p
}
func macSend(id objc.ID, sel string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(sel), args...)
}
func macApp(pid int) objc.ID {
	return macSend(objc.ID(objc.GetClass("NSRunningApplication")), "runningApplicationWithProcessIdentifier:", int32(pid))
}
func macFront() objc.ID {
	return macSend(macSend(objc.ID(objc.GetClass("NSWorkspace")), "sharedWorkspace"), "frontmostApplication")
}
func macIdentity(app objc.ID) (int, uint64) {
	if app == 0 {
		return 0, 0
	}
	pid := objc.Send[int32](app, objc.RegisterName("processIdentifier"))
	if pid <= 0 {
		return 0, 0
	}
	// AppKit's launchDate is only available for apps launched by LaunchServices.
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", int(pid))
	if err != nil || proc.Proc.P_pid != pid || objc.Send[bool](app, objc.RegisterName("isTerminated")) {
		return 0, 0
	}
	start := proc.Proc.P_starttime
	if start.Sec <= 0 {
		return 0, 0
	}
	return int(pid), uint64(start.Sec)*1_000_000 + uint64(start.Usec)
}
func (p *macPlatform) Capture() (Target, error) {
	app := macFront()
	pid, born := macIdentity(app)
	if pid <= 0 || pid == os.Getpid() || born == 0 {
		return Target{}, ErrTarget
	}
	name := macSend(app, "localizedName")
	ptr := objc.Send[*byte](name, objc.RegisterName("UTF8String"))
	var label string
	if ptr != nil {
		var b []byte
		for i := uintptr(0); i < 4096; i++ {
			v := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
			if v == 0 {
				break
			}
			b = append(b, v)
		}
		if len(b) > 0 {
			label = string(b)
		}
	}
	return Target{ID: uintptr(pid), PID: pid, Born: born, Name: label}, nil
}
func (p *macPlatform) valid(t Target) bool {
	pid, born := macIdentity(macApp(t.PID))
	return pid == t.PID && pid != os.Getpid() && born == t.Born && t.Born != 0
}
func (p *macPlatform) Check(t Target) error {
	if !p.valid(t) {
		return ErrTarget
	}
	if p.secure() {
		return ErrProtected
	}
	if !p.trusted() {
		return ErrPermission
	}
	if p.OwnsForeground() {
		if pid, born := macIdentity(macFront()); pid != t.PID || born != t.Born {
			return ErrFocus
		}
	}
	return nil
}
func (p *macPlatform) Activate(t Target) error {
	// The nonactivating panel leaves the original application active. Hiding
	// the window relinquishes keyboard focus. Ready verifies the handoff.
	if !p.valid(t) {
		return ErrTarget
	}
	return nil
}
func (p *macPlatform) SetFocusChecker(check func() bool) { p.focusChecker = check }

func (p *macPlatform) OwnsForeground() bool {
	return p.focusChecker != nil && p.focusChecker()
}
func (p *macPlatform) Ready(t Target) (bool, error) {
	if err := p.Check(t); err != nil {
		return false, err
	}
	pid, born := macIdentity(macFront())
	if pid == 0 || p.OwnsForeground() {
		return false, nil
	}
	if pid != t.PID || born != t.Born {
		return false, ErrFocus
	}
	// Never synthesize a chord while modifiers or the triggering keys remain held.
	if p.flags(1)&((1<<17)|(1<<18)|(1<<19)|(1<<20)|(1<<23)) != 0 {
		return false, nil
	}
	for _, key := range []uint16{9, 36, 76, 18, 19, 20, 21, 23, 22, 26, 28, 25} {
		if p.keyDown(1, key) {
			return false, nil
		}
	}
	return true, nil
}
func (p *macPlatform) Paste(t Target) error {
	ready, err := p.Ready(t)
	if err != nil {
		return err
	}
	if !ready {
		return ErrFocus
	}
	down, up := p.create(0, 9, true), p.create(0, 9, false)
	if down == 0 || up == 0 {
		if down != 0 {
			p.release(down)
		}
		if up != 0 {
			p.release(up)
		}
		return ErrInput
	}
	defer p.release(down)
	defer p.release(up)
	p.setFlags(down, 1<<20)
	p.setFlags(up, 1<<20)
	p.setIntField(down, cgEventSourceUserDataField, macPasteMagicTag)
	p.setIntField(up, cgEventSourceUserDataField, macPasteMagicTag)
	p.post(int32(t.PID), down)
	p.post(int32(t.PID), up)
	return nil
}

// PasteDirect synthesizes a Cmd+V chord directly to target without waiting for
// held Cmd modifiers to be released, tagged so our CGEventTap passes it through.
func (p *macPlatform) PasteDirect(t Target) error {
	if err := p.Check(t); err != nil {
		return err
	}
	pid, born := macIdentity(macFront())
	if pid == 0 || p.OwnsForeground() || pid != t.PID || born != t.Born {
		return ErrFocus
	}
	down, up := p.create(0, 9, true), p.create(0, 9, false)
	if down == 0 || up == 0 {
		if down != 0 {
			p.release(down)
		}
		if up != 0 {
			p.release(up)
		}
		return ErrInput
	}
	defer p.release(down)
	defer p.release(up)
	p.setFlags(down, 1<<20)
	p.setFlags(up, 1<<20)
	p.setIntField(down, cgEventSourceUserDataField, macPasteMagicTag)
	p.setIntField(up, cgEventSourceUserDataField, macPasteMagicTag)
	p.post(int32(t.PID), down)
	p.post(int32(t.PID), up)
	return nil
}

// HoldKey uses the same ANSI virtual key positions as Carbon global shortcuts.
// The selected modifier includes both sides. Never request access here.
func (p *macPlatform) HoldKey(key string) func() (bool, bool) {
	if !p.trusted() {
		return nil
	}
	mask := holdModifierMask(key)
	code, ok := nativekey.DarwinCode(key)
	if mask == 0 && !ok {
		return nil
	}
	return func() (bool, bool) {
		if !p.trusted() || p.secure() {
			return false, false
		}
		if mask != 0 {
			return p.flags(0)&mask != 0, true
		}
		return p.keyDown(0, code), true
	}
}

func holdModifierMask(key string) uint64 {
	return map[string]uint64{"shift": 1 << 17, "ctrl": 1 << 18, "alt": 1 << 19, "super": 1 << 20}[key]
}

const noPanelKey uint16 = 128

// Quartz can retain a key bit after the keyboard is idle. Only discount a
// single ordinary key present at registration, and only while the most
// recent keyboard event is a release. Never discount Fn or a modifier.
func (p *macPlatform) initialPanelKey() uint16 {
	if p.secure() || !p.lastKeyReleased() {
		return noPanelKey
	}
	key := noPanelKey
	for k := range noPanelKey {
		if (k >= 0x36 && k <= 0x3f) || !p.keyDown(0, k) {
			continue
		}
		if key != noPanelKey {
			return noPanelKey
		}
		key = k
	}
	return key
}

func (p *macPlatform) lastKeyReleased() bool {
	const cgEventKeyUp = 11
	return p.eventAge(0, cgEventKeyDown) > p.eventAge(0, cgEventKeyUp)
}

// Modifier presses generate flags-changed events, not key-down events.
// A new key-down cancels the hold even if the key was already reported
// down or was released between two polls. An ordinary hold counts itself.
func (p *macPlatform) PanelHoldChord(key string) func(bool) bool {
	mask := holdModifierMask(key)
	code, ordinary := nativekey.DarwinCode(key)
	initial := noPanelKey
	var presses uint32
	if mask != 0 {
		presses = p.eventCount(0, cgEventKeyDown)
		initial = p.initialPanelKey()
	}
	return func(down bool) bool {
		if initial != noPanelKey && !p.keyDown(0, initial) {
			initial = noPanelKey
		}
		if !down {
			if mask != 0 {
				presses = p.eventCount(0, cgEventKeyDown)
			}
			return false
		}
		if p.flags(0)&(macShortcutModifiers&^mask) != 0 {
			return true
		}
		for k := range noPanelKey {
			// Flags account for both sides of each modifier. Check physical
			// Fn separately since arrow and function keys set the Fn flag.
			if (k >= 0x36 && k <= 0x3e) || (ordinary && k == code) {
				continue
			}
			if p.keyDown(0, k) && (k != initial || !p.lastKeyReleased()) {
				return true
			}
		}
		return mask != 0 && p.eventCount(0, cgEventKeyDown) != presses
	}
}

func (p *macPlatform) modifierSnapshot(modifier string) func() (bool, bool) {
	mask := map[string]uint64{"alt": 1 << 19, "control": 1 << 18, "meta": 1 << 20}[modifier]
	if mask == 0 || !p.trusted() {
		return nil
	}
	const flagsMask = 1<<17 | 1<<18 | 1<<19 | 1<<20 | 1<<23
	// Ignore keys that are already down until released. Some Apple devices
	// report a phantom key at capture startup.
	var held [128]bool
	for key := range held {
		if key < 0x36 || key > 0x3f {
			held[key] = p.keyDown(0, uint16(key))
		}
	}
	return func() (bool, bool) {
		if !p.trusted() || p.secure() {
			return false, true
		}
		flags := p.flags(0)
		other := flags&(flagsMask&^mask) != 0
		for key := range held {
			if key >= 0x36 && key <= 0x3f {
				continue
			}
			if !p.keyDown(0, uint16(key)) {
				held[key] = false
			} else if !held[key] {
				other = true
			}
		}
		return flags&mask != 0, other
	}
}
