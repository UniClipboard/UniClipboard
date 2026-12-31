//go:build darwin

package quickpanel

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
)

const (
	cgSessionEventTap          = 1
	cgHeadInsertEventTap       = 0
	cgEventTapOptionDefault    = 0
	cgEventKeyDown             = 10
	cgEventTapDisabledTimeout  = 0xFFFFFFFE
	cgEventTapDisabledUserIn   = 0xFFFFFFFF
	cgKeyboardEventKeycode     = 9
	cgKeyboardEventAutorepeat  = 8
	cgEventSourceUserDataField = 42
	macKeyCodeV                = 9
	macFlagShift               = 1 << 17
	macFlagControl             = 1 << 18
	macFlagAlternate           = 1 << 19
	macFlagCommand             = 1 << 20
	macShortcutModifiers       = macFlagShift | macFlagControl | macFlagAlternate | macFlagCommand
	macPasteMagicTag           = int64(0x554E494350535431)
)

type macTapAPI struct {
	trusted        func() bool
	secure         func() bool
	tapCreate      func(uint32, uint32, uint32, uint64, uintptr, uintptr) uintptr
	tapEnable      func(uintptr, bool)
	getFlags       func(uintptr) uint64
	getIntField    func(uintptr, uint32) int64
	createSource   func(uintptr, uintptr, int64) uintptr
	runLoopCurrent func() uintptr
	runLoopAdd     func(uintptr, uintptr, uintptr)
	runLoopRemove  func(uintptr, uintptr, uintptr)
	runLoopRun     func()
	runLoopStop    func(uintptr)
	machInvalidate func(uintptr)
	cfRelease      func(uintptr)
	cfStringCreate func(uintptr, string, uint32) uintptr
	defaultMode    uintptr
}

var (
	macTapOnce     sync.Once
	macTapSymbols  *macTapAPI
	macTapLoadErr  error
	macTapCallback = sync.OnceValue(func() uintptr { return purego.NewCallback(macPasteTapProc) })
	activeMacTap   atomic.Pointer[macPasteTap]
)

func loadMacTapAPI() (*macTapAPI, error) {
	macTapOnce.Do(func() {
		api := &macTapAPI{}
		for _, lib := range []struct {
			path    string
			symbols map[string]any
		}{
			{"/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", map[string]any{"AXIsProcessTrusted": &api.trusted}},
			{"/System/Library/Frameworks/Carbon.framework/Carbon", map[string]any{"IsSecureEventInputEnabled": &api.secure}},
			{"/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", map[string]any{
				"CGEventTapCreate":            &api.tapCreate,
				"CGEventTapEnable":            &api.tapEnable,
				"CGEventGetFlags":             &api.getFlags,
				"CGEventGetIntegerValueField": &api.getIntField,
			}},
			{"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", map[string]any{
				"CFMachPortCreateRunLoopSource": &api.createSource,
				"CFRunLoopGetCurrent":           &api.runLoopCurrent,
				"CFRunLoopAddSource":            &api.runLoopAdd,
				"CFRunLoopRemoveSource":         &api.runLoopRemove,
				"CFRunLoopRun":                  &api.runLoopRun,
				"CFRunLoopStop":                 &api.runLoopStop,
				"CFMachPortInvalidate":          &api.machInvalidate,
				"CFRelease":                     &api.cfRelease,
				"CFStringCreateWithCString":     &api.cfStringCreate,
			}},
		} {
			handle, err := purego.Dlopen(lib.path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				macTapLoadErr = err
				return
			}
			for name, dest := range lib.symbols {
				sym, err := purego.Dlsym(handle, name)
				if err != nil {
					macTapLoadErr = err
					return
				}
				purego.RegisterFunc(dest, sym)
			}
		}
		const cfStringEncodingUTF8 = 0x08000100
		api.defaultMode = api.cfStringCreate(0, "kCFRunLoopDefaultMode", cfStringEncodingUTF8)
		macTapSymbols = api
	})
	return macTapSymbols, macTapLoadErr
}

type macPasteTap struct {
	api      *macTapAPI
	pressed  chan struct{}
	done     chan struct{}
	stopping atomic.Bool
	tap      atomic.Uintptr
	runLoop  atomic.Uintptr
}

// RegisterPasteIntercept temporarily intercepts physical Cmd+V via CGEventTap
// while a Floating Stack session has queued items. Self-injected Cmd+V chords
// tagged with macPasteMagicTag pass through untouched.
func RegisterPasteIntercept(onPaste func()) (func(), error) {
	api, err := loadMacTapAPI()
	if err != nil || api == nil {
		return nil, ErrUnsupported
	}
	if !api.trusted() {
		return nil, ErrPermission
	}

	t := &macPasteTap{
		api:     api,
		pressed: make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	ready := make(chan error, 1)
	go t.run(ready)
	if err := <-ready; err != nil {
		<-t.done
		return nil, err
	}

	go func() {
		for {
			select {
			case <-t.done:
				return
			case <-t.pressed:
				if t.stopping.Load() {
					return
				}
				if onPaste != nil {
					onPaste()
				}
			}
		}
	}()

	return sync.OnceFunc(func() {
		t.stopping.Store(true)
		if tap := t.tap.Load(); tap != 0 {
			api.tapEnable(tap, false)
		}
		if rl := t.runLoop.Load(); rl != 0 {
			api.runLoopStop(rl)
		}
		<-t.done
	}), nil
}

func (t *macPasteTap) run(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)

	mask := uint64(1) << cgEventKeyDown
	tap := t.api.tapCreate(cgSessionEventTap, cgHeadInsertEventTap, cgEventTapOptionDefault, mask, macTapCallback(), 0)
	if tap == 0 {
		ready <- errors.New("quick panel: CGEventTapCreate failed")
		return
	}
	source := t.api.createSource(0, tap, 0)
	if source == 0 {
		t.api.machInvalidate(tap)
		t.api.cfRelease(tap)
		ready <- errors.New("quick panel: CFMachPortCreateRunLoopSource failed")
		return
	}
	rl := t.api.runLoopCurrent()
	t.tap.Store(tap)
	t.runLoop.Store(rl)
	activeMacTap.Store(t)

	t.api.runLoopAdd(rl, source, t.api.defaultMode)
	t.api.tapEnable(tap, true)
	ready <- nil

	t.api.runLoopRun()

	activeMacTap.CompareAndSwap(t, nil)
	t.api.tapEnable(tap, false)
	t.api.runLoopRemove(rl, source, t.api.defaultMode)
	t.api.machInvalidate(tap)
	t.api.cfRelease(source)
	t.api.cfRelease(tap)
}

func macPasteTapProc(_, eventType, event, _ uintptr) uintptr {
	t := activeMacTap.Load()
	if t == nil || t.stopping.Load() {
		return event
	}
	evType := uint32(eventType)
	if evType == cgEventTapDisabledTimeout || evType == cgEventTapDisabledUserIn {
		if tap := t.tap.Load(); tap != 0 && !t.stopping.Load() {
			t.api.tapEnable(tap, true)
		}
		return event
	}
	if evType != cgEventKeyDown || event == 0 {
		return event
	}
	// Pass through our own self-injected Cmd+V events.
	if t.api.getIntField(event, cgEventSourceUserDataField) == macPasteMagicTag {
		return event
	}
	if t.api.secure() {
		return event
	}
	if t.api.getIntField(event, cgKeyboardEventKeycode) != macKeyCodeV {
		return event
	}
	if t.api.getFlags(event)&macShortcutModifiers != macFlagCommand {
		return event
	}
	// Swallow key-repeat of Cmd+V without triggering duplicate pastes.
	if t.api.getIntField(event, cgKeyboardEventAutorepeat) != 0 {
		return 0
	}
	select {
	case t.pressed <- struct{}{}:
	default:
	}
	return 0
}
