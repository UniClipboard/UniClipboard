package cuehelper

import (
	"math"
	"runtime"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	// PillHeight is the exact 44 DIP Floating Pill height from prototype/cue.html
	// and prototype/cue-receive-progress.html.
	PillHeight = 44

	// PrimaryButtonHeight is the 32 DIP full-pill action button height.
	PrimaryButtonHeight = 32

	// CircularButtonSize is the 30x30 DIP circular badge / dismiss button size.
	CircularButtonSize = 30

	// DividerHeight is the 1x16 DIP hairline vertical divider height.
	DividerHeight = 16

	// Transparent stage padding around the pill inside the frameless window so
	// the dual-layer drop shadow renders smoothly on all OSes without window-edge
	// clipping or macOS continuous-squircle corner distortion.
	ShadowPadX      = 32
	ShadowPadTop    = 14
	ShadowPadBottom = 42
)

// EaseOutMorph uses the prototype's cubic-bezier(0.22, 1, 0.36, 1).
// Solve x(u) for elapsed time before evaluating y(u). The x derivative
// stays above 0.62, so four Newton steps suffice over the whole interval.
func EaseOutMorph(t float32) float32 {
	t = max(0, min(1, t))
	u := t
	for range 4 {
		x := u * (.66 + u*(-.24+.58*u))
		u -= (x - t) / (.66 + u*(-.48+1.74*u))
	}
	inv := 1 - u
	return 1 - inv*inv*inv
}

func FormatShortcutBadge(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.EqualFold(s, "space") {
		return "Space"
	}
	if runtime.GOOS == "darwin" {
		return strings.ReplaceAll(nativekey.DisplayLabel(s), "+", "")
	}
	return s
}

func EstimateTextWidth(s string, cjkPx, asciiPx int) int {
	w := 0
	for _, r := range s {
		if r > 0x7f {
			w += cjkPx
		} else {
			w += asciiPx
		}
	}
	return w
}

func ShortcutWidth(badge string) int {
	if runtime.GOOS == "darwin" {
		return EstimateTextWidth(badge, 12, 8) + 2
	}
	return EstimateTextWidth(badge, 11, 7) + 12
}

// ActionWidth includes icon, label, padding and the optional primary badge.
func ActionWidth(title, shortcut string, primary bool) int {
	w := EstimateTextWidth(title, 14, 8)
	if !primary {
		return w + 40
	}
	if badge := FormatShortcutBadge(shortcut); badge != "" {
		w += ShortcutWidth(badge) + 10
	}
	return w + 44
}

// ActionTitle translates host actions and preserves plugin-provided titles.
func ActionTitle(lang string, action api.CueActionItem) string {
	if action.Kind != api.CueActionKindHostOpen {
		return action.Title
	}
	return i18n.Translate(lang, action.Title)
}

func EstimateActionPillWidth(lang string, slot *api.CueSlot, shortcut string) int {
	if slot == nil {
		return 180
	}
	// Include the close target and its gap, outer padding and a font margin.
	w := 68
	for i, a := range slot.Actions[:min(3, len(slot.Actions))] {
		switch i {
		case 1:
			w += 17
		case 2:
			w += 6
		}
		w += ActionWidth(ActionTitle(lang, a), shortcut, i == 0)
	}
	return clampPillWidth(w)
}

func estimateTransferWidth(title, badge, detail string, active bool) int {
	badgeWidth := EstimateTextWidth(badge, 12, 7)
	detailWidth := EstimateTextWidth(detail, 11, 7)
	if active {
		// Leave room for a newly discovered total, unit changes and 100%.
		// Longer labels truncate inside the same frame.
		badgeWidth = max(badgeWidth, len("100%")*7)
		detailWidth = max(detailWidth, len("1023.9 MB / 1023.9 MB")*7)
	}
	top := EstimateTextWidth(title, 13, 8) + 12 + badgeWidth
	bottom := 96 + 8 + detailWidth
	// Outer padding, icon, gaps, close control and font margin.
	return clampPillWidth(max(196, top, bottom) + 107)
}

func estimateReceiveWidth(lang string, r *ReceiveSnapshot) int {
	return estimateTransferWidth(FormatReceiveTitle(lang, r), FormatReceiveBadgeText(lang, r),
		FormatReceiveBytesText(lang, r), r.Phase == ReceivePhaseReceiving)
}

func clampPillWidth(w int) int {
	return max(180, min(640, w))
}

// A visible Cue owns one width transition. Progress samples never change
// its endpoints. An interrupted transition starts at the last painted width.
type pillWidth struct {
	from, to int
}

func (w pillWidth) at(t float32) int {
	if t >= 1 || w.from == w.to {
		return w.to
	}
	return w.from + int(math.Round(float64(w.to-w.from)*float64(EaseOutMorph(t))))
}

func (s PillState) targetWidth() int {
	switch {
	case s.Slot != nil && len(s.Slot.Actions) > 0:
		return EstimateActionPillWidth(s.Language, s.Slot, s.Shortcut)
	case s.Receive != nil:
		return estimateReceiveWidth(s.Language, s.Receive)
	case s.Send != nil:
		return estimateTransferWidth(FormatSendTitle(s.Language, s.Send), FormatSendBadgeText(s.Language, s.Send),
			FormatSendBytesText(s.Language, s.Send), s.Send.Phase == SendPhaseSending)
	default:
		return 180
	}
}

// Fixed design previews can supply a state without a live controller.
func (s PillState) widths() pillWidth {
	if s.width.to != 0 {
		return s.width
	}
	target := s.targetWidth()
	if s.IsMorphing() {
		return pillWidth{from: estimateReceiveWidth(s.Language, s.PrevRecv), to: target}
	}
	return pillWidth{from: target, to: target}
}

// TargetWidth lets an entering layer keep its final text layout while
// the visible capsule reveals it.
func (s PillState) TargetWidth() int {
	return s.widths().to
}

// Width is the visible capsule width, including the close control.
func (s PillState) Width() int {
	return s.widths().at(s.MorphT)
}

// EstimatePillWidth keeps the standalone transparent window large enough for
// both endpoints so its centered contents can animate without being clipped.
func EstimatePillWidth(s PillState) int {
	w := s.widths()
	if s.MorphT < 1 {
		return max(w.from, w.to)
	}
	return w.to
}
