//go:build darwin

package quickpanel

import (
	"math"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const (
	macPlacementBudget = 60 * time.Millisecond

	macAXCannotComplete = -25204
	macAXUnsupported    = -25205
	macAXNoValue        = -25212

	macAXPointValue = 1
	macAXSizeValue  = 2
	macAXRectValue  = 3
	macAXRangeValue = 4

	macCFIndexNumber = 14
	macCFStringUTF8  = 0x08000100
)

type macAXAPI struct {
	createApplication   func(int32) uintptr
	setMessagingTimeout func(uintptr, float32) int32
	copyAttribute       func(uintptr, uintptr, *uintptr) int32
	copyParameterized   func(uintptr, uintptr, uintptr, *uintptr) int32
	getPID              func(uintptr, *int32) int32
	elementType         func() uintptr
	createValue         func(uint32, unsafe.Pointer) uintptr
	getValue            func(uintptr, uint32, unsafe.Pointer) bool
	valueType           func() uintptr
	createString        func(uintptr, string, uint32) uintptr
	stringType          func() uintptr
	getNumber           func(uintptr, int, *int) bool
	numberType          func() uintptr
	typeID              func(uintptr) uintptr
	equal               func(uintptr, uintptr) bool
}

var macAXPlacementAPI = sync.OnceValue(func() *macAXAPI {
	api := &macAXAPI{}
	// NewNative already loads ApplicationServices and CoreFoundation globally.
	// Keep these optional bindings out of the paste and shortcut paths.
	for name, dest := range map[string]any{
		"AXUIElementCreateApplication":               &api.createApplication,
		"AXUIElementSetMessagingTimeout":             &api.setMessagingTimeout,
		"AXUIElementCopyAttributeValue":              &api.copyAttribute,
		"AXUIElementCopyParameterizedAttributeValue": &api.copyParameterized,
		"AXUIElementGetPid":                          &api.getPID,
		"AXUIElementGetTypeID":                       &api.elementType,
		"AXValueCreate":                              &api.createValue,
		"AXValueGetValue":                            &api.getValue,
		"AXValueGetTypeID":                           &api.valueType,
		"CFStringCreateWithCString":                  &api.createString,
		"CFStringGetTypeID":                          &api.stringType,
		"CFNumberGetValue":                           &api.getNumber,
		"CFNumberGetTypeID":                          &api.numberType,
		"CFGetTypeID":                                &api.typeID,
		"CFEqual":                                    &api.equal,
	} {
		symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return nil
		}
		purego.RegisterFunc(dest, symbol)
	}
	return api
})

type macAXProbe struct {
	*macAXAPI
	release  func(uintptr)
	deadline time.Time
}

type macAXResult struct {
	kind AnchorKind
	rect Rect
}

type macAXPoint struct{ X, Y float64 }
type macAXSize struct{ W, H float64 }
type macAXRect struct {
	macAXPoint
	macAXSize
}
type macAXRange struct{ Location, Length int }

// CapturePlacement uses logical screen points. Accessibility geometry and
// mygo share the global top-left coordinate space on macOS.
func (p *macPlatform) CapturePlacement(mode string, target Target) (PlacementAnchor, bool) {
	mode = NormalizePosition(mode)
	if mode == PositionCenter {
		return PlacementAnchor{}, false
	}

	cursor := mygo.Screen.CursorScreenPoint()
	anchor := PlacementAnchor{
		HasCursor: true,
		Cursor:    Point{X: cursor.X, Y: cursor.Y},
		Logical:   true,
	}
	if mode != PositionCaret || !p.canProbePlacement(target) || !p.placementBusy.CompareAndSwap(false, true) {
		return anchor, true
	}

	bundleID := macSend(macFront(), "bundleIdentifier")
	prefix := macSend(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", "com.jetbrains.")
	jetBrains := objc.Send[bool](bundleID, objc.RegisterName("hasPrefix:"), prefix)
	deadline := time.Now().Add(macPlacementBudget)
	reply := make(chan macAXResult, 1)
	go func() {
		defer p.placementBusy.Store(false)
		api := macAXPlacementAPI()
		if api == nil || p.secure() {
			reply <- macAXResult{}
			return
		}
		probe := macAXProbe{macAXAPI: api, release: p.release, deadline: deadline}
		reply <- probe.caret(int32(target.PID), jetBrains)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case result := <-reply:
		if result.kind != AnchorNone && time.Now().Before(deadline) && p.canProbePlacement(target) {
			anchor.Kind, anchor.Rect = result.kind, result.rect
		}
	case <-timer.C:
	}
	return anchor, true
}

func (p *macPlatform) canProbePlacement(target Target) bool {
	if target.PID <= 0 || target.PID == os.Getpid() || target.Born == 0 ||
		p.secure() || !p.trusted() {
		return false
	}
	pid, born := macIdentity(macFront())
	return target.PID == pid && target.Born == born
}

func (p macAXProbe) copy(element uintptr, name string, parameter uintptr) (uintptr, int32) {
	remaining := time.Until(p.deadline)
	if remaining <= 0 {
		return 0, macAXCannotComplete
	}
	// Apple applies this timeout only to the given element instance.
	if status := p.setMessagingTimeout(element, float32(remaining.Seconds())); status != 0 {
		return 0, status
	}
	attribute := p.createString(0, name, macCFStringUTF8)
	if attribute == 0 {
		return 0, macAXCannotComplete
	}
	defer p.release(attribute)
	var value uintptr
	var status int32
	if parameter == 0 {
		status = p.copyAttribute(element, attribute, &value)
	} else {
		status = p.copyParameterized(element, attribute, parameter, &value)
	}
	if status != 0 && value != 0 {
		p.release(value)
		value = 0
	}
	return value, status
}

func (p macAXProbe) attribute(element uintptr, name string) uintptr {
	ref, _ := p.copy(element, name, 0)
	return ref
}

func (p macAXProbe) stringIs(value uintptr, name string) bool {
	if value == 0 || p.typeID(value) != p.stringType() {
		return false
	}
	expected := p.createString(0, name, macCFStringUTF8)
	if expected == 0 {
		return false
	}
	defer p.release(expected)
	return p.equal(value, expected)
}

func (p macAXProbe) number(element uintptr, name string, param uintptr) (int, bool) {
	ref, _ := p.copy(element, name, param)
	if ref == 0 {
		return 0, false
	}
	defer p.release(ref)
	var number int
	ok := p.typeID(ref) == p.numberType() && p.getNumber(ref, macCFIndexNumber, &number)
	return number, ok
}

func macAXReadValue[T any](p macAXProbe, element uintptr, name string, param uintptr, kind uint32) (T, bool) {
	ref, _ := p.copy(element, name, param)
	var value T
	if ref == 0 {
		return value, false
	}
	defer p.release(ref)
	ok := p.typeID(ref) == p.valueType() && p.getValue(ref, kind, unsafe.Pointer(&value))
	return value, ok
}

func (p macAXProbe) focusedElement(app uintptr, expectedPID int32) uintptr {
	ref := p.attribute(app, "AXFocusedUIElement")
	if ref == 0 {
		return 0
	}
	var pid int32
	if p.typeID(ref) != p.elementType() || p.getPID(ref, &pid) != 0 || pid != expectedPID {
		p.release(ref)
		return 0
	}
	return ref
}

func (p macAXProbe) caret(pid int32, jetBrains bool) macAXResult {
	app := p.createApplication(pid)
	if app == 0 {
		return macAXResult{}
	}
	defer p.release(app)
	focused := p.focusedElement(app, pid)
	if focused == 0 {
		return macAXResult{}
	}
	defer p.release(focused)

	result := p.anchor(focused, jetBrains)
	if result.kind == AnchorNone {
		return result
	}
	// Focus can move to a different control without changing the foreground PID.
	current := p.focusedElement(app, pid)
	if current == 0 {
		return macAXResult{}
	}
	defer p.release(current)
	if !p.equal(focused, current) {
		return macAXResult{}
	}
	return result
}

func (p macAXProbe) anchor(element uintptr, jetBrains bool) macAXResult {
	role := p.attribute(element, "AXRole")
	if role == 0 {
		return macAXResult{}
	}
	defer p.release(role)
	textArea := p.stringIs(role, "AXTextArea")
	if !textArea && !p.stringIs(role, "AXTextField") && !p.stringIs(role, "AXComboBox") {
		return macAXResult{}
	}

	subrole, status := p.copy(element, "AXSubrole", 0)
	if subrole != 0 {
		defer p.release(subrole)
	}
	if (status != 0 && status != macAXUnsupported && status != macAXNoValue) ||
		(subrole != 0 && p.typeID(subrole) != p.stringType()) || p.stringIs(subrole, "AXSecureTextField") {
		return macAXResult{}
	}

	field, hasField := p.frame(element)
	clip, hasClip := field, hasField
	if textArea {
		if viewport, ok := p.scrollArea(element); ok {
			clip, hasClip = viewport, true
		}
	}
	if !hasClip {
		return macAXResult{}
	}

	if rect, ok := p.markerCaret(element); ok && clip.contains(rect) {
		return macAXResult{kind: AnchorCaret, rect: rect.screenRect()}
	}
	searchField := hasField && p.stringIs(subrole, "AXSearchField")
	if rect, ok := p.rangeCaret(element, jetBrains, searchField, field); ok && clip.contains(rect) {
		return macAXResult{kind: AnchorCaret, rect: rect.screenRect()}
	}
	if hasField && clip.contains(field) && inputControlRectPlausible(field.screenRect(), 96, false, Rect{}) {
		return macAXResult{kind: AnchorInputControl, rect: field.screenRect()}
	}
	return macAXResult{}
}

func (p macAXProbe) frame(element uintptr) (macAXRect, bool) {
	point, ok := macAXReadValue[macAXPoint](p, element, "AXPosition", 0, macAXPointValue)
	if !ok {
		return macAXRect{}, false
	}
	size, ok := macAXReadValue[macAXSize](p, element, "AXSize", 0, macAXSizeValue)
	rect := macAXRect{point, size}
	return rect, ok && rect.valid() && rect.W > 0
}

func (p macAXProbe) scrollArea(element uintptr) (macAXRect, bool) {
	parent := p.attribute(element, "AXParent")
	if parent == 0 {
		return macAXRect{}, false
	}
	defer p.release(parent)
	if p.typeID(parent) != p.elementType() {
		return macAXRect{}, false
	}
	role := p.attribute(parent, "AXRole")
	if role == 0 {
		return macAXRect{}, false
	}
	defer p.release(role)
	if !p.stringIs(role, "AXScrollArea") {
		return macAXRect{}, false
	}
	return p.frame(parent)
}

func (p macAXProbe) markerCaret(element uintptr) (macAXRect, bool) {
	marker := p.attribute(element, "AXSelectedTextMarkerRange")
	if marker == 0 {
		return macAXRect{}, false
	}
	defer p.release(marker)
	length, hasLength := p.number(element, "AXLengthForTextMarkerRange", marker)
	if hasLength && length != 0 {
		return macAXRect{}, false
	}
	rect, ok := macAXReadValue[macAXRect](p, element, "AXBoundsForTextMarkerRange", marker, macAXRectValue)
	if !ok || !rect.valid() {
		return macAXRect{}, false
	}
	// Some empty editors return a whole line for their collapsed marker.
	if rect.W > 10 && hasLength {
		if count, known := p.number(element, "AXNumberOfCharacters", 0); known && count == 0 {
			rect.W = 0
		}
	}
	if !rect.isCaret() {
		return macAXRect{}, false
	}
	if hasLength || rect.W == 0 {
		return rect, true
	}
	// Some providers expose marker geometry without the marker length. A
	// nonzero width is ambiguous unless the ordinary selection is collapsed.
	_, collapsed := p.selectedInsertionRange(element)
	return rect, collapsed
}

func (p macAXProbe) selectedInsertionRange(element uintptr) (macAXRange, bool) {
	selected, ok := macAXReadValue[macAXRange](p, element, "AXSelectedTextRange", 0, macAXRangeValue)
	return selected, ok && selected.Location >= 0 && selected.Length == 0
}

func (p macAXProbe) rangeCaret(element uintptr, jetBrains, searchField bool, field macAXRect) (macAXRect, bool) {
	selected, ok := p.selectedInsertionRange(element)
	if !ok {
		return macAXRect{}, false
	}
	if jetBrains {
		// JetBrains Runtime can include the previous glyph in a zero-length
		// range, even when it is on another line.
		return p.characterCaret(element, selected.Location)
	}
	rect, ok := p.boundsForRange(element, selected)
	if !ok || !rect.isCaret() {
		return p.characterCaret(element, selected.Location)
	}
	if searchField {
		rect = p.alignSearchCaret(element, selected.Location, rect, field)
	}
	return rect, true
}

func (p macAXProbe) boundsForRange(element uintptr, r macAXRange) (macAXRect, bool) {
	value := p.createValue(macAXRangeValue, unsafe.Pointer(&r))
	if value == 0 {
		return macAXRect{}, false
	}
	defer p.release(value)
	rect, ok := macAXReadValue[macAXRect](p, element, "AXBoundsForRange", value, macAXRectValue)
	return rect, ok && rect.valid()
}

// Search fields can report an insertion point a row above their actual text.
func (p macAXProbe) alignSearchCaret(element uintptr, index int, caret, field macAXRect) macAXRect {
	count, ok := p.number(element, "AXNumberOfCharacters", 0)
	if !ok {
		return caret
	}
	if count > 0 {
		r := macAXRange{Location: min(index, count-1), Length: 1}
		if glyph, ok := p.boundsForRange(element, r); ok && glyph.H <= 200 && field.contains(glyph) {
			caret.Y, caret.H = glyph.Y, glyph.H
		}
	} else if count == 0 && !field.contains(caret) && caret.H <= field.H {
		caret.Y = field.Y + (field.H-caret.H)/2
	}
	return caret
}

func (p macAXProbe) characterCaret(element uintptr, index int) (macAXRect, bool) {
	count, ok := p.number(element, "AXNumberOfCharacters", 0)
	if !ok || count <= 0 || index > count {
		return macAXRect{}, false
	}
	// Approximate the insertion point from the adjacent glyph's geometry.
	// A zero-width glyph can be a line break and supplies no usable edge.
	glyph, ok := p.boundsForRange(element, macAXRange{Location: min(index, count-1), Length: 1})
	if !ok || glyph.W <= 0 || glyph.W > 200 {
		return macAXRect{}, false
	}
	if index == count {
		glyph.X += glyph.W
	}
	glyph.W = 0
	return glyph, glyph.isCaret()
}

func (r macAXRect) valid() bool {
	// Reject non-finite geometry and invalid server sentinels before converting
	// to integers or adding coordinates.
	const limit = 1 << 20
	return math.Abs(r.X) <= limit && math.Abs(r.Y) <= limit &&
		r.W >= 0 && r.W <= limit && r.H > 0 && r.H <= limit
}

func (r macAXRect) isCaret() bool {
	return r.valid() && r.W <= 10 && r.H <= 200
}

func (r macAXRect) contains(inner macAXRect) bool {
	const tolerance = 1
	return inner.X >= r.X-tolerance && inner.Y >= r.Y-tolerance &&
		inner.X+inner.W <= r.X+r.W+tolerance && inner.Y+inner.H <= r.Y+r.H+tolerance
}

func (r macAXRect) screenRect() Rect {
	return Rect{
		X:      int(math.Round(r.X)),
		Y:      int(math.Round(r.Y)),
		Width:  int(math.Round(r.W)),
		Height: max(1, int(math.Round(r.H))),
	}
}
