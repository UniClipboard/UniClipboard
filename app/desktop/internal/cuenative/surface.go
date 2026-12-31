// Package cuenative draws a transient Cue with system drawing and text APIs.
// All methods except the platform event readers run on the resident thread.
package cuenative

import (
	"math"

	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	cueapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cue"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

const (
	height     = cueview.PillHeight
	radius     = height / 2
	closeSize  = cueview.CircularButtonSize
	button     = cueview.PrimaryButtonHeight
	outside    = -2
	background = -1
	dismiss    = 3
)

type pointerEvent int

const (
	move pointerEvent = iota
	down
	up
	leave
)

type control struct {
	x, w         float64
	contentWidth float64 // full action layout, before clipping at the close control
}

type surface struct {
	card *CopyCard
	platform
	changed, countdown bool
	mode               string
	input              cueapp.Input
	state              cuemodel.PillState
	colors             cueview.Palette[ink]
	width              float64
	controls           [4]control
	hot, pressed       int
	language           string
	closed             bool
}

// Open allocates only a visible session. The first presentation creates the
// native window using its final size, content and hit regions.
func Open(input cueapp.Input) cueapp.Surface {
	return &surface{input: input, pressed: outside, hot: outside}
}

func (w *surface) DefaultLanguage() string {
	if w.language == "" {
		w.language = i18n.ResolveLanguage("", resident.PreferredLanguages())
	}
	return w.language
}

func (w *surface) Present(state cuemodel.PillState, mode string) bool {
	if w.closed {
		return false
	}
	width := float64(cueview.Width(state))
	w.changed = !sameContent(state, w.state) || (state.ActionOpacity() > 0) != (w.state.ActionOpacity() > 0)
	// While counting down, the close control is the only animated region.
	w.countdown = width == w.width && !w.changed && state.Slot != nil && !state.IsMorphing() && !w.state.IsMorphing() &&
		state.Shortcut == w.state.Shortcut && state.Language == w.state.Language && mode == w.mode
	w.mode = mode
	if w.changed {
		w.pressed = outside
	}
	w.state = state
	return w.present(width, mode)
}

func sameContent(a, b cuemodel.PillState) bool {
	switch {
	case a.Slot != nil:
		return b.Slot != nil && a.Slot.CueID == b.Slot.CueID
	case a.IsReceiveMode():
		return b.IsReceiveMode() && a.Receive.OperationID == b.Receive.OperationID && a.Receive.Phase == b.Receive.Phase
	case a.IsSendMode():
		return b.IsSendMode() && a.Send.OperationID == b.Send.OperationID && a.Send.Phase == b.Send.Phase
	}
	return false
}

func (w *surface) Close() {
	if w.closed {
		return
	}
	w.closed = true
	w.close()
	w.state = cuemodel.PillState{}
	w.input = cueapp.Input{}
}

func (w *surface) layout(width float64, dark bool) {
	w.colors = cueview.PaletteFor(dark, rgba)
	w.width = width
	w.controls = [4]control{dismiss: {x: width - 6 - closeSize, w: closeSize}}
	if w.card != nil {
		if w.card.Image != nil {
			w.controls[0] = control{x: 0, w: width - 40}
		}
		return
	}
	if w.state.ActionOpacity() == 0 {
		return
	}
	actions := w.state.Slot.Actions
	n := min(len(actions), dismiss)
	// Preserve the close target and equal minimum action targets. When a
	// translated label needs more space, the OS truncates only the text.
	// During an expansion the incoming labels already have their final
	// widths. A screen constraint still limits all of the controls.
	layoutWidth := width
	if width >= float64(cueview.Width(w.state)) {
		layoutWidth = float64(cueview.TargetWidth(w.state))
	}
	room := layoutWidth - 12 - closeSize - 6
	if n > 1 {
		room -= 17 + 6*float64(n-2)
	}
	// Distribute any shortage among the translated labels instead of
	// truncating only the last action.
	minimum := min(56.0, room/float64(n))
	extra := room - minimum*float64(n)
	total := float64(0)
	for i, a := range actions[:n] {
		weight := max(0, float64(cueview.ActionWidth(cueview.ActionTitle(w.state.Language, a), w.state.Shortcut, i == 0))-minimum)
		w.controls[i].w = weight
		total += weight
	}
	x := float64(6)
	for i := range n {
		if i == 1 {
			x += 17
		} else if i > 1 {
			x += 6
		}
		size := room
		if i+1 < n {
			size = minimum
			if total > 0 {
				size += math.Floor(extra * w.controls[i].w / total)
			}
		}
		visible := min(size, max(0, w.controls[dismiss].x-6-x))
		w.controls[i] = control{x: x, w: visible, contentWidth: size}
		x += size
		room -= size
	}
}

func inside(x, y, width, h float64) bool {
	r := h / 2
	dx, dy := max(0, r-x, x-width+r), y-r
	return dx*dx+dy*dy <= r*r
}

func (w *surface) hit(x, y float64) int {
	if w.card != nil {
		if x < 0 || y < 0 || x >= w.width || y >= float64(w.frameHeight()) {
			return outside
		}
		if y <= height && x > w.width-40 {
			return dismiss
		}
		if w.card.Image != nil {
			return 0
		}
		return background
	}
	if !inside(x, y, w.width, height) {
		return outside
	}
	for i, c := range w.controls {
		h := float64(button)
		if i == dismiss {
			h = closeSize
		}
		// Test the original rounded button, then intersect its shape with
		// the same straight reveal edge used by the painter.
		if c.w > 0 && x < c.x+c.w && inside(x-c.x, y-(height-h)/2, max(c.w, c.contentWidth), h) {
			return i
		}
	}
	return background
}

func (w *surface) pointer(kind pointerEvent, x, y float64) {
	if w.closed {
		return
	}
	hit := w.hit(x, y)
	if kind == leave {
		hit = outside
	}
	prev := w.hot
	w.hot = hit
	if (prev == outside) != (hit == outside) {
		w.input.Hover(hit != outside)
	}
	pressed := w.pressed
	switch kind {
	case down:
		w.pressed = hit
	case leave:
		w.pressed = outside
	case up:
		w.pressed = outside
	}
	// Restore the hover color before activation can close the surface.
	if prev != hit || (w.pressed != pressed && w.card == nil && hit >= 0 && hit < dismiss) {
		w.invalidate()
	}
	if kind == up && pressed == hit && hit >= 0 {
		w.activate(hit)
	}
}

func (w *surface) activate(index int) {
	if w.closed {
		return
	}
	if index == dismiss {
		w.input.Dismiss()
	} else if w.card != nil {
		w.input.Activate("", "")
	} else if slot := w.state.Slot; w.state.ActionOpacity() > 0 && index >= 0 && index < len(slot.Actions) {
		w.input.Activate(slot.CueID, slot.Actions[index].Key)
	}
}
