package cuehelper

import (
	"strings"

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

// EaseOutMorph approximates cubic-bezier(0.22, 1, 0.36, 1) smoothly on [0, 1].
func EaseOutMorph(t float32) float32 {
	t = max(0, min(1, t))
	inv := 1 - t
	return 1 - inv*inv*inv*inv
}

func FormatShortcutBadge(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.EqualFold(s, "space") {
		return "Space"
	}
	return nativekey.DisplayLabel(s)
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

// ActionWidth includes icon, label, padding and the optional primary badge.
func ActionWidth(title, shortcut string, primary bool) int {
	w := EstimateTextWidth(title, 14, 8)
	if !primary {
		return w + 40
	}
	if badge := FormatShortcutBadge(shortcut); badge != "" {
		w += EstimateTextWidth(badge, 11, 7) + 22
	}
	return w + 44
}

func EstimateActionPillWidth(slot *api.CueSlot, shortcut string) int {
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
		w += ActionWidth(a.Title, shortcut, i == 0)
	}
	return clampPillWidth(w)
}

func EstimateReceivePillWidth(lang string, recv *ReceiveSnapshot) int {
	if recv == nil {
		return 280
	}
	titleW := EstimateTextWidth(FormatReceiveTitle(lang, recv), 13, 8)
	pctW := EstimateTextWidth(FormatReceiveBadgeText(lang, recv), 12, 7)
	topW := titleW + 12 + pctW

	bytesW := EstimateTextWidth(FormatReceiveBytesText(lang, recv), 11, 7)
	bottomW := 96 + 8 + bytesW
	infoW := max(196, max(topW, bottomW))

	// outer padding(12) + badge(30) + gap(9) + infoW + padRight(4) + gap(6) + close(30) + font margin(16)
	return clampPillWidth(infoW + 107)
}

func EstimateSendPillWidth(lang string, send *SendSnapshot) int {
	if send == nil {
		return 280
	}
	titleW := EstimateTextWidth(FormatSendTitle(lang, send), 13, 8)
	pctW := EstimateTextWidth(FormatSendBadgeText(lang, send), 12, 7)
	topW := titleW + 12 + pctW

	bytesW := EstimateTextWidth(FormatSendBytesText(lang, send), 11, 7)
	bottomW := 96 + 8 + bytesW
	infoW := max(196, max(topW, bottomW))

	// outer padding(12) + badge(30) + gap(9) + infoW + padRight(4) + gap(6) + close(30) + font margin(16)
	return clampPillWidth(infoW + 107)
}

func clampPillWidth(w int) int {
	if w < 180 {
		return 180
	}
	if w > 640 {
		return 640
	}
	return w
}

// EstimatePillWidth estimates a conservative capsule width in DIPs for the
// active state (Action Cue, Receive Progress, Send Progress, or the wider of
// the two while morphing so the native window does not jump during the width
// animation).
func EstimatePillWidth(state PillState) int {
	hasAction := state.Slot != nil && len(state.Slot.Actions) > 0
	if hasAction && state.PrevRecv != nil && state.MorphT < 1 {
		return max(
			EstimateReceivePillWidth(state.Language, state.PrevRecv),
			EstimateActionPillWidth(state.Slot, state.Shortcut),
		)
	}
	if hasAction {
		return EstimateActionPillWidth(state.Slot, state.Shortcut)
	}
	if state.Receive != nil {
		return EstimateReceivePillWidth(state.Language, state.Receive)
	}
	if state.Send != nil {
		return EstimateSendPillWidth(state.Language, state.Send)
	}
	return 180
}
