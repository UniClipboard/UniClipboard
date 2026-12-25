package cuehelper

// Palette holds the exact Light/Dark Action Cue design tokens from
// prototype/cue.html and prototype/cue-receive-progress.html so all floating
// Cue pills (Action Cue, Receive Progress, Floating Stack Cue) share a single
// source of truth.
type Palette[C any] struct {
	CueBg           C
	CueBorder       C
	CueHighlight    C
	ShadowFar       C
	ShadowFarY      float32
	ShadowFarBlur   float32
	ShadowNear      C
	ShadowNearY     float32
	ShadowNearBlur  float32
	Border          C
	BorderStrong    C
	TextPrimary     C
	TextSecondary   C
	SubtleHover     C
	Accent500       C
	Accent600       C
	AccentSoft      C
	AccentWashStart C
	AccentWashEnd   C
	TrackBg         C
	OkBg            C
	OkFg            C
	OkWash          C
	ErrBg           C
	ErrFg           C
	KeycapBg        C
	KeycapBorder    C
}

// PaletteFor returns the exact Light/Dark Action Cue design tokens mirroring
// prototype/cue.html and prototype/cue-receive-progress.html.
func PaletteFor[C any](dark bool, rgba func(uint8, uint8, uint8, float32) C) Palette[C] {
	keycapBg := rgba(255, 255, 255, 0.20)
	keycapBorder := rgba(255, 255, 255, 0.26)
	if dark {
		return Palette[C]{
			CueBg:           rgba(30, 30, 35, 0.88),
			CueBorder:       rgba(255, 255, 255, 0.11),
			CueHighlight:    rgba(255, 255, 255, 0.07),
			ShadowFar:       rgba(0, 0, 0, 0.60),
			ShadowFarY:      16,
			ShadowFarBlur:   40,
			ShadowNear:      rgba(0, 0, 0, 0.36),
			ShadowNearY:     2,
			ShadowNearBlur:  8,
			Border:          rgba(255, 255, 255, 0.08),
			BorderStrong:    rgba(255, 255, 255, 0.14),
			TextPrimary:     rgba(244, 244, 246, 1),
			TextSecondary:   rgba(155, 155, 166, 1),
			SubtleHover:     rgba(48, 48, 55, 1),
			Accent500:       rgba(43, 127, 255, 1),
			Accent600:       rgba(31, 116, 245, 1),
			AccentSoft:      rgba(51, 146, 255, 0.16),
			AccentWashStart: rgba(51, 146, 255, 0.05),
			AccentWashEnd:   rgba(51, 146, 255, 0.14),
			TrackBg:         rgba(255, 255, 255, 0.12),
			OkBg:            rgba(52, 211, 153, 0.16),
			OkFg:            rgba(52, 211, 153, 1),
			OkWash:          rgba(52, 211, 153, 0.12),
			ErrBg:           rgba(248, 113, 113, 0.16),
			ErrFg:           rgba(248, 113, 113, 1),
			KeycapBg:        keycapBg,
			KeycapBorder:    keycapBorder,
		}
	}
	return Palette[C]{
		CueBg:           rgba(255, 255, 255, 0.90),
		CueBorder:       rgba(10, 10, 14, 0.10),
		CueHighlight:    rgba(255, 255, 255, 0.95),
		ShadowFar:       rgba(0, 0, 0, 0.11),
		ShadowFarY:      12,
		ShadowFarBlur:   32,
		ShadowNear:      rgba(0, 0, 0, 0.06),
		ShadowNearY:     2,
		ShadowNearBlur:  6,
		Border:          rgba(10, 10, 14, 0.08),
		BorderStrong:    rgba(10, 10, 14, 0.14),
		TextPrimary:     rgba(17, 17, 21, 1),
		TextSecondary:   rgba(98, 98, 110, 1),
		SubtleHover:     rgba(233, 233, 239, 1),
		Accent500:       rgba(43, 127, 255, 1),
		Accent600:       rgba(21, 93, 252, 1),
		AccentSoft:      rgba(43, 127, 255, 0.12),
		AccentWashStart: rgba(43, 127, 255, 0.04),
		AccentWashEnd:   rgba(43, 127, 255, 0.11),
		TrackBg:         rgba(10, 10, 14, 0.09),
		OkBg:            rgba(22, 163, 74, 0.13),
		OkFg:            rgba(21, 128, 61, 1),
		OkWash:          rgba(22, 163, 74, 0.10),
		ErrBg:           rgba(220, 38, 38, 0.12),
		ErrFg:           rgba(220, 38, 38, 1),
		KeycapBg:        keycapBg,
		KeycapBorder:    keycapBorder,
	}
}
