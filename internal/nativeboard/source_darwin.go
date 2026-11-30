//go:build darwin

package nativeboard

import (
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/sourceapp"
)

var appKit = sync.OnceValue(func() bool {
	_, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	return err == nil
})

type processSerialNumber struct {
	high uint32
	low  uint32
}

var (
	getFrontProcess func(*processSerialNumber) int16
	getProcessPID   func(*processSerialNumber, *int32) int32
)

var appServices = sync.OnceValue(func() bool {
	lib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return false
	}
	purego.RegisterLibFunc(&getFrontProcess, lib, "GetFrontProcess")
	purego.RegisterLibFunc(&getProcessPID, lib, "GetProcessPID")
	return true
})

// frontmostApplication queries LaunchServices/HIServices directly instead of
// relying on NSWorkspace.frontmostApplication, which stays frozen in processes
// like unicd that do not pump the main Cocoa run loop.
func frontmostApplication(ws objc.ID) objc.ID {
	if appServices() {
		var psn processSerialNumber
		var pid int32
		if getFrontProcess(&psn) == 0 && getProcessPID(&psn, &pid) == 0 && pid > 0 {
			app := objc.Send[objc.ID](
				objc.ID(objc.GetClass("NSRunningApplication")),
				objc.RegisterName("runningApplicationWithProcessIdentifier:"),
				pid,
			)
			if app != 0 {
				return app
			}
		}
	}
	return send(ws, "frontmostApplication")
}

func send(id objc.ID, sel string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(sel), args...)
}
func nsString(s string) objc.ID {
	return send(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", s)
}

const maxStringBytes = 64 << 10

func goString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	n := objc.Send[uint64](s, objc.RegisterName("lengthOfBytesUsingEncoding:"), uint64(4))
	if n == 0 || n > maxStringBytes {
		return ""
	}
	p := objc.Send[*byte](s, objc.RegisterName("UTF8String"))
	if p == nil {
		return ""
	}
	return string(unsafe.Slice(p, int(n)))
}
func pasteboard() objc.ID { return send(objc.ID(objc.GetClass("NSPasteboard")), "generalPasteboard") }
func Version() uint64 {
	if !appKit() {
		return 0
	}
	return uint64(objc.Send[int64](pasteboard(), objc.RegisterName("changeCount")))
}
func Source() (uint64, *sourceapp.Application) {
	if !appKit() {
		return 0, nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := send(send(objc.ID(objc.GetClass("NSAutoreleasePool")), "alloc"), "init")
	defer send(pool, "drain")
	return pasteboardSource(pasteboard())
}

func pasteboardSource(board objc.ID) (uint64, *sourceapp.Application) {
	token := changeCount(board)
	ws := send(objc.ID(objc.GetClass("NSWorkspace")), "sharedWorkspace")
	marker := send(board, "stringForType:", nsString("org.nspasteboard.source"))
	id := goString(marker)
	var app objc.ID
	attribution := "source_marker"
	if id != "" {
		apps := send(objc.ID(objc.GetClass("NSRunningApplication")), "runningApplicationsWithBundleIdentifier:", marker)
		if objc.Send[uint64](apps, objc.RegisterName("count")) > 0 {
			app = send(apps, "objectAtIndex:", uint64(0))
		}
	} else {
		app = frontmostApplication(ws)
		id = goString(send(app, "bundleIdentifier"))
		attribution = "foreground"
		if app != 0 && objc.Send[int32](app, objc.RegisterName("processIdentifier")) == int32(os.Getpid()) {
			return token, nil
		}
	}
	a := &sourceapp.Application{Platform: "darwin", Identifier: id, Name: goString(send(app, "localizedName")), Attribution: attribution}
	if a.Validate() != nil {
		return token, nil
	}
	a.IconPNG = CachedIcon("darwin:"+id, func() []byte {
		icon := send(app, "icon")
		if icon == 0 {
			url := send(ws, "URLForApplicationWithBundleIdentifier:", nsString(id))
			path := send(url, "path")
			if path != 0 {
				icon = send(ws, "iconForFile:", path)
			}
		}
		if icon == 0 {
			return nil
		}
		tiff := send(icon, "TIFFRepresentation")
		rep := send(objc.ID(objc.GetClass("NSBitmapImageRep")), "imageRepWithData:", tiff)
		if rep == 0 {
			return nil
		}
		data := send(rep, "representationUsingType:properties:", uint64(4), send(objc.ID(objc.GetClass("NSDictionary")), "dictionary"))
		n := objc.Send[uint64](data, objc.RegisterName("length"))
		if n == 0 || n > 4<<20 {
			return nil
		}
		p := objc.Send[unsafe.Pointer](data, objc.RegisterName("bytes"))
		if p == nil {
			return nil
		}
		return SmallPNG(unsafe.Slice((*byte)(p), int(n)))
	})
	return token, a
}
