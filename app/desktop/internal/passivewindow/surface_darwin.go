package passivewindow

import (
	"image"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

func macSend(id objc.ID, sel string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(sel), args...)
}

// OpenPanel takes a lower-left AppKit origin and dimensions in points.
func OpenPanel(x, y, width, height, scale int) *Surface {
	if width <= 0 || height <= 0 {
		return nil
	}
	type Point struct{ X, Y float64 }
	type Size struct{ W, H float64 }
	type rect struct {
		Point
		Size
	}

	scale = max(1, scale)
	extent := Size{float64(width), float64(height)}
	frame := rect{Point{float64(x), float64(y)}, extent}
	alloc := func(class string) objc.ID { return macSend(objc.ID(objc.GetClass(class)), "alloc") }
	const (
		nonactivating       = 1 << 7
		buffered            = 2
		allSpaces           = 1 << 0
		transient           = 1 << 3
		ignoreCycle         = 1 << 6
		fullScreenAuxiliary = 1 << 8
	)
	// Defer the WindowServer allocation until the first frame is ready.
	panel := macSend(alloc("NSPanel"), "initWithContentRect:styleMask:backing:defer:", frame, nonactivating, buffered, true)
	if panel == 0 {
		return nil
	}
	macSend(panel, "setReleasedWhenClosed:", false)
	macSend(panel, "setOpaque:", false)
	macSend(panel, "setBackgroundColor:", macSend(objc.ID(objc.GetClass("NSColor")), "clearColor"))
	macSend(panel, "setHasShadow:", false)
	macSend(panel, "setIgnoresMouseEvents:", true)
	macSend(panel, "setHidesOnDeactivate:", false)
	macSend(panel, "setLevel:", 25) // NSStatusWindowLevel
	macSend(panel, "setCollectionBehavior:", allSpaces|transient|ignoreCycle|fullScreenAuxiliary)
	macSend(panel, "setAnimationBehavior:", 2) // NSWindowAnimationBehaviorNone
	pw, ph := width*scale, height*scale
	space := macSend(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", "NSDeviceRGBColorSpace")
	rep := macSend(alloc("NSBitmapImageRep"), "initWithBitmapDataPlanes:pixelsWide:pixelsHigh:bitsPerSample:samplesPerPixel:hasAlpha:isPlanar:colorSpaceName:bytesPerRow:bitsPerPixel:",
		0, pw, ph, 8, 4, true, false, space, pw*4, 32)
	if rep == 0 {
		macSend(panel, "release")
		return nil
	}
	macSend(rep, "setSize:", extent)
	img := macSend(alloc("NSImage"), "initWithSize:", extent)
	macSend(img, "addRepresentation:", rep)
	macSend(rep, "release")
	view := macSend(alloc("NSImageView"), "initWithFrame:", rect{Size: extent})
	macSend(view, "setImage:", img)
	macSend(panel, "setContentView:", view)
	macSend(view, "release")
	macSend(img, "release")

	sel := objc.RegisterName
	recache, redraw, bitmapData := sel("recache"), sel("setNeedsDisplay:"), sel("bitmapData")
	buf := image.NewRGBA(image.Rect(0, 0, pw, ph))
	shown := false
	return &Surface{
		Frame: buf,
		Move:  func(x, y int) { macSend(panel, "setFrameOrigin:", Point{float64(x), float64(y)}) },
		Present: func() {
			// AppKit may replace the backing store after displaying a frame.
			data := objc.Send[*byte](rep, bitmapData)
			if data == nil {
				return
			}
			copy(unsafe.Slice(data, len(buf.Pix)), buf.Pix)
			img.Send(recache)
			view.Send(redraw, true)
			if !shown {
				macSend(panel, "orderFrontRegardless")
				shown = true
			}
		},
		Close: func() {
			macSend(panel, "close")
			macSend(panel, "release")
		},
	}
}
