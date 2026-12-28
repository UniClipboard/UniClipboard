package cuenative

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework QuartzCore -framework CoreText
#include "cue_darwin.h"
#include <CoreGraphics/CoreGraphics.h>
#include <pthread.h>
#include <pthread/qos.h>

static inline void cue_clip_actions(uintptr_t context, double width, double height) {
    CGContextRef ctx = (CGContextRef)context;
    CGContextSaveGState(ctx);
    CGContextClipToRect(ctx, CGRectMake(0, 0, width, height));
}
static inline void cue_end_clip(uintptr_t context) {
    CGContextRestoreGState((CGContextRef)context);
}

static inline pthread_override_t cue_begin_frame(void) {
    return pthread_override_qos_class_start_np(pthread_self(), QOS_CLASS_USER_INTERACTIVE, 0);
}
static inline void cue_end_frame(pthread_override_t task) {
    if (task) pthread_override_qos_class_end_np(task);
}

// Borrow the Go string only during this synchronous drawing call.
static inline void cue_text(uintptr_t context, _GoString_ text, double x, double y,
                            double width, double size, uint32_t color, bool center) {
    cue_label(context, _GoStringPtr(text), _GoStringLen(text), x, y, width, size, color, center);
}
*/
import "C"

import (
	"runtime"

	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

type platform struct {
	panel C.uintptr_t
	first <-chan C.uintptr_t
}

// The single visible panel and all of its callbacks belong to AppKit's main
// thread. No Go memory is retained by the native window.
var current *surface

func (w *surface) present(width float64, mode string) bool {
	if w.panel == 0 {
		// Both the AppKit thread and the bitmap job are on the critical
		// path for the first frame. Restore their priorities on every exit.
		defer C.cue_end_frame(C.cue_begin_frame())
	}
	at := C.cue_placement(C.double(width))
	if at.width <= 0 {
		return false
	}
	w.layout(float64(at.width), mode == "dark" || mode != "light" && bool(at.dark))
	if w.panel == 0 {
		// Join the one-shot drawing job even when creating or ordering the
		// panel fails. No backing store is allocated before an admitted Cue.
		w.first = prepareFrame(*w, at)
		defer func() {
			if w.first != nil {
				C.cue_drop(<-w.first)
				w.first = nil
			}
		}()
		w.panel = C.cue_panel(at)
		if w.panel == 0 {
			return false
		}
		current = w
	}
	return bool(C.cue_present(w.panel, at, C.bool(w.changed), C.bool(w.countdown)))
}

func prepareFrame(frame surface, at C.CuePlacement) <-chan C.uintptr_t {
	ready := make(chan C.uintptr_t, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer C.cue_end_frame(C.cue_begin_frame())
		bitmap := C.cue_pixels(at.width, at.scale)
		if bitmap == 0 {
			ready <- 0
			return
		}
		frame.paint(canvas(bitmap), false)
		ready <- C.cue_snapshot(bitmap)
	}()
	return ready
}

func (w *surface) close() {
	if current == w {
		current = nil
	}
	if w.panel != 0 {
		C.cue_close(w.panel)
		w.panel = 0
	}
}

func (w *surface) invalidate() {
	if w.panel != 0 {
		C.cue_invalidate(w.panel)
	}
}

//export goCueDraw
func goCueDraw(panel, ctx C.uintptr_t, partial C.bool) C.bool {
	if w := current; w != nil && w.panel == panel {
		if w.first != nil {
			image := <-w.first
			w.first = nil
			if image != 0 {
				C.cue_blit(ctx, image, C.double(w.width))
				C.cue_drop(image)
				return true
			}
		}
		w.paint(canvas(ctx), bool(partial) && w.countdown)
		return true
	}
	return false
}

//export goCuePointer
func goCuePointer(panel C.uintptr_t, event C.int, x, y C.double) {
	if w := current; w != nil && w.panel == panel {
		w.pointer(pointerEvent(event), float64(x), float64(y))
	}
}

// VoiceOver enumerates the same targets and labels as the pointer. Build
// the accessibility elements only when AppKit requests them.
//
//export goCueButton
func goCueButton(panel C.uintptr_t, index C.int, x, width *C.double) *C.char {
	w := current
	i := int(index)
	if w == nil || w.panel != panel || i < 0 || i >= len(w.controls) || w.controls[i].w == 0 {
		return nil
	}
	r, s := w.controls[i], w.state
	*x, *width = C.double(r.x), C.double(r.w)
	if i < dismiss {
		if s.Slot == nil || i >= len(s.Slot.Actions) {
			return nil
		}
		return C.CString(cueview.ActionTitle(s.Language, s.Slot.Actions[i]))
	}
	label := "关闭"
	if s.IsReceiveMode() && s.Receive.Phase == cuemodel.ReceivePhaseReceiving {
		label = "放弃接收"
	}
	if s.IsSendMode() && s.Send.Phase == cuemodel.SendPhaseSending {
		label = "取消发送"
	}
	return C.CString(i18n.Translate(s.Language, label))
}

//export goCuePress
func goCuePress(panel C.uintptr_t, index C.int) C.bool {
	if w := current; w != nil && w.panel == panel {
		w.activate(int(index))
		return true
	}
	return false
}

type canvas C.uintptr_t

func (g canvas) clipActions(right float64) {
	C.cue_clip_actions(C.uintptr_t(g), C.double(right), height)
}
func (g canvas) endClip() { C.cue_end_clip(C.uintptr_t(g)) }

func (g canvas) box(x, y, width, h, r, stroke float64, c ink) {
	if width > 0 && h > 0 {
		C.cue_box(C.uintptr_t(g), C.double(x), C.double(y), C.double(width), C.double(h), C.double(r), C.double(stroke), C.uint32_t(c))
	}
}
func (g canvas) line(x1, y1, x2, y2 float64, c ink) {
	C.cue_line(C.uintptr_t(g), C.double(x1), C.double(y1), C.double(x2), C.double(y2), C.uint32_t(c))
}
func (g canvas) arc(x, y, r, fraction float64, c ink) {
	C.cue_arc(C.uintptr_t(g), C.double(x), C.double(y), C.double(r), C.double(fraction), C.uint32_t(c))
}
func (g canvas) label(text string, x, y, width, size float64, c ink, center bool) {
	if text != "" && width > 0 {
		C.cue_text(C.uintptr_t(g), text, C.double(x), C.double(y), C.double(width), C.double(size), C.uint32_t(c), C.bool(center))
	}
}
