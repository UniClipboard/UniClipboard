package quickpanel

import (
	"image"
	"math"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

// OpenHoldSurface uses a nonactivating NSPanel and one AppKit bitmap.
func (*macPlatform) OpenHoldSurface() *HoldSurface {
	cursor, work, primaryHeight, scale := macCursorScreen()
	if work.Width <= 0 || work.Height <= 0 {
		return nil
	}
	x, y := holdPosition(cursor, work)
	size := macAXSize{HoldRingSize, HoldRingSize}
	frame := macAXRect{macAXPoint{float64(x), float64(primaryHeight - y - HoldRingSize)}, size}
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
	pixels := HoldRingSize * max(1, scale)
	space := macSend(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", "NSDeviceRGBColorSpace")
	rep := macSend(alloc("NSBitmapImageRep"), "initWithBitmapDataPlanes:pixelsWide:pixelsHigh:bitsPerSample:samplesPerPixel:hasAlpha:isPlanar:colorSpaceName:bytesPerRow:bitsPerPixel:",
		0, pixels, pixels, 8, 4, true, false, space, pixels*4, 32)
	if rep == 0 {
		macSend(panel, "release")
		return nil
	}
	macSend(rep, "setSize:", size)
	img := macSend(alloc("NSImage"), "initWithSize:", size)
	macSend(img, "addRepresentation:", rep)
	macSend(rep, "release")
	view := macSend(alloc("NSImageView"), "initWithFrame:", macAXRect{macAXSize: size})
	macSend(view, "setImage:", img)
	macSend(panel, "setContentView:", view)
	macSend(view, "release")
	macSend(img, "release")

	sel := objc.RegisterName
	recache, redraw, bitmapData := sel("recache"), sel("setNeedsDisplay:"), sel("bitmapData")
	buf := image.NewRGBA(image.Rect(0, 0, pixels, pixels))
	shown := false
	return &HoldSurface{
		Frame: buf,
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

// NSScreen uses a lower-left origin. Placement and accessibility use the
// top-left of the same primary display. Keep negative display origins intact.
func macCursorScreen() (cursor Point, work Rect, primaryHeight, scale int) {
	sel := objc.RegisterName
	screens := macSend(objc.ID(objc.GetClass("NSScreen")), "screens")
	count := int(macSend(screens, "count"))
	if count == 0 {
		return
	}
	first := macSend(screens, "objectAtIndex:", 0)
	primary := objc.Send[macAXRect](first, sel("frame"))
	primaryHeight = int(primary.H)
	pt := objc.Send[macAXPoint](objc.ID(objc.GetClass("NSEvent")), sel("mouseLocation"))
	cursor = Point{int(math.Floor(pt.X)), int(math.Floor(primary.H - pt.Y))}
	screen := first
	for i := range count {
		d := macSend(screens, "objectAtIndex:", i)
		f := objc.Send[macAXRect](d, sel("frame"))
		if pt.X >= f.X && pt.X < f.X+f.W && pt.Y >= f.Y && pt.Y < f.Y+f.H {
			screen = d
			break
		}
	}
	r := objc.Send[macAXRect](screen, sel("visibleFrame"))
	work = Rect{int(r.X), int(primary.H - r.Y - r.H), int(r.W), int(r.H)}
	scale = int(objc.Send[float64](screen, sel("backingScaleFactor")))
	return
}
