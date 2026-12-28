// Package cueview shares text, geometry and palette calculations between native and standalone Cues.
package cueview

import (
	"runtime"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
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
func ActionTitle(lang string, action model.Action) string {
	if !action.HostOpen {
		return action.Title
	}
	return i18n.Translate(lang, action.Title)
}

func EstimateActionPillWidth(lang string, slot *model.Slot, shortcut string) int {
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

func estimateReceiveWidth(lang string, r *model.ReceiveSnapshot) int {
	return estimateTransferWidth(FormatReceiveTitle(lang, r), FormatReceiveBadgeText(lang, r),
		FormatReceiveBytesText(lang, r), r.Phase == model.ReceivePhaseReceiving)
}

func clampPillWidth(w int) int {
	return max(180, min(640, w))
}

func Measure(s model.PillState) int {
	switch {
	case s.Slot != nil && len(s.Slot.Actions) > 0:
		return EstimateActionPillWidth(s.Language, s.Slot, s.Shortcut)
	case s.Receive != nil:
		return estimateReceiveWidth(s.Language, s.Receive)
	case s.Send != nil:
		return estimateTransferWidth(FormatSendTitle(s.Language, s.Send), FormatSendBadgeText(s.Language, s.Send),
			FormatSendBytesText(s.Language, s.Send), s.Send.Phase == model.SendPhaseSending)
	default:
		return 180
	}
}

// Fixed design previews can supply a state without a live controller.
func widths(s model.PillState) model.WidthTransition {
	if s.Transition.To != 0 {
		return s.Transition
	}
	target := Measure(s)
	if s.IsMorphing() {
		return model.WidthTransition{From: estimateReceiveWidth(s.Language, s.PrevRecv), To: target}
	}
	return model.WidthTransition{From: target, To: target}
}

// TargetWidth lets an entering layer keep its final text layout while
// the visible capsule reveals it.
func TargetWidth(s model.PillState) int {
	return widths(s).To
}

// Width is the visible capsule width, including the close control.
func Width(s model.PillState) int {
	return widths(s).At(s.MorphT)
}

// EstimatePillWidth keeps the standalone transparent window large enough for
// both endpoints so its centered contents can animate without being clipped.
func EstimatePillWidth(s model.PillState) int {
	w := widths(s)
	if s.MorphT < 1 {
		return max(w.From, w.To)
	}
	return w.To
}
