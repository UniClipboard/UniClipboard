//go:build darwin

package nativeboard

import (
	"bytes"
	"os"
	"runtime"
	"structs"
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

type processSerialNumber [2]uint32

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
		return renderSourceIcon(icon)
	})
	return token, a
}

// sourceIconRect matches the by-value NSRect ABI on both macOS architectures.
type sourceIconRect struct {
	_      structs.HostLayout
	X, Y   float64
	Width  float64
	Height float64
}

// renderSourceIcon runs on the caller's locked OS thread with an autorelease pool.
func renderSourceIcon(icon objc.ID) []byte {
	if !objc.Send[bool](icon, objc.RegisterName("isValid")) {
		return nil
	}
	const edge = 64
	const bytesPerRow = edge * 4
	rep := send(send(objc.ID(objc.GetClass("NSBitmapImageRep")), "alloc"),
		"initWithBitmapDataPlanes:pixelsWide:pixelsHigh:bitsPerSample:samplesPerPixel:hasAlpha:isPlanar:colorSpaceName:bytesPerRow:bitsPerPixel:",
		uintptr(0), int64(edge), int64(edge), int64(8), int64(4), true, false, nsString("NSDeviceRGBColorSpace"), int64(bytesPerRow), int64(32))
	if rep == 0 {
		return nil
	}
	defer send(rep, "release")
	colorSpace := send(objc.ID(objc.GetClass("NSColorSpace")), "sRGBColorSpace")
	bitmap := send(rep, "bitmapImageRepByRetaggingWithColorSpace:", colorSpace)
	pixels := objc.Send[*byte](bitmap, objc.RegisterName("bitmapData"))
	if pixels == nil {
		return nil
	}
	clear(unsafe.Slice(pixels, bytesPerRow*edge))
	graphics := objc.ID(objc.GetClass("NSGraphicsContext"))
	ctx := send(graphics, "graphicsContextWithBitmapImageRep:", bitmap)
	if ctx == 0 {
		return nil
	}
	send(graphics, "saveGraphicsState")
	defer send(graphics, "restoreGraphicsState")
	send(graphics, "setCurrentContext:", ctx)
	const highInterpolation = 3
	send(ctx, "setImageInterpolation:", int64(highInterpolation))
	// AppKit selects a representation for the destination bitmap.
	send(icon, "drawInRect:", sourceIconRect{Width: edge, Height: edge})

	const pngFileType = 4
	data := send(bitmap, "representationUsingType:properties:", uint64(pngFileType), send(objc.ID(objc.GetClass("NSDictionary")), "dictionary"))
	n := objc.Send[uint64](data, objc.RegisterName("length"))
	if n == 0 || n > sourceapp.MaxIconBytes {
		return nil
	}
	png := objc.Send[*byte](data, objc.RegisterName("bytes"))
	if png == nil {
		return nil
	}
	return bytes.Clone(unsafe.Slice(png, int(n)))
}
