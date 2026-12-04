package desktopkit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// SnappySpring is the shared physical spring used for crisp, responsive size
// and layout morphs (e.g. ActionDock 1D/2D capsule expansion and collapse).
// Using mygo's physical spring preserves momentum across mid-flight target
// changes and automatically jumps to target when Preferences.ReduceMotion is on.
var SnappySpring = ui.Animation{
	Spring: ui.SpringOptions{
		Mass:      0.9,
		Stiffness: 460,
		Damping:   34,
		Precision: 0.25,
	},
}

// SnappyFadeDuration is the standard crossfade duration paired with SnappySpring
// layout morphs.
const SnappyFadeDuration = 200 * time.Millisecond

const (
	// DetailSwitchDuration is the shared duration for master-detail content switches.
	DetailSwitchDuration = 180 * time.Millisecond
	// DetailSwitchSlideDistance is the horizontal entrance offset (in DIPs) for detail switches.
	DetailSwitchSlideDistance float32 = 14
	// DetailSwitchMinOpacity is the starting opacity for detail switches.
	DetailSwitchMinOpacity float32 = 0.45
	// DetailFadeMinOpacity is the starting opacity for stationary (no-translate) detail crossfades.
	DetailFadeMinOpacity float32 = 0.72
	// DetailStaleOpacity is the dimmed opacity while a detail pane is refreshing stale content.
	DetailStaleOpacity float32 = 0.78
)

var (
	snappyFadeEase  = ui.CubicBezier(.22, 1, .36, 1)
	easeDrawerSlide = ui.CubicBezier(.32, .72, 0, 1)
	easeOverlayIn   = ui.CubicBezier(.2, .9, .2, 1)
	easeOverlayOut  = ui.CubicBezier(.4, 0, 1, 1)
	easePopoverOut  = ui.CubicBezier(0, 0, .2, 1)
	easeSegmented   = ui.CubicBezier(.25, .1, .25, 1)
	easeStandard    = ui.CubicBezier(.4, 0, .2, 1)
	easeSearchWidth = ui.CubicBezier(.2, 0, 0, 1)
	snappyPressAnim = ui.Animation{
		Duration: 110 * time.Millisecond,
		Ease:     ui.EaseOut,
	}
	snappyShakeSpring = ui.Animation{
		Spring: ui.SpringOptions{
			Mass:      0.8,
			Stiffness: 780,
			Damping:   22,
			Precision: 0.1,
		},
	}
)

// MorphBox describes a 2D container's animated geometry (width, height, radius).
type MorphBox struct {
	Width  float32
	Height float32
	Radius float32
}

// SnappyMorphBox smoothly animates a container's Width, Height and Radius using
// SnappySpring. On the first frame (when initialized is false) or when
// reduceMotion is true, it jumps directly to target without animating.
func SnappyMorphBox(el ui.Element, keyPrefix string, target MorphBox, reduceMotion bool) MorphBox {
	init := ui.Local(el, keyPrefix+".init", func() bool { return false })
	wKey := keyPrefix + ".w"
	hKey := keyPrefix + ".h"
	rKey := keyPrefix + ".r"
	if !*init || reduceMotion {
		*init = true
		el.Jump(wKey, target.Width)
		el.Jump(hKey, target.Height)
		el.Jump(rKey, target.Radius)
		return target
	}
	return MorphBox{
		Width:  el.AnimateTo(wKey, target.Width, SnappySpring),
		Height: el.AnimateTo(hKey, target.Height, SnappySpring),
		Radius: el.AnimateTo(rKey, target.Radius, SnappySpring),
	}
}

// seedSnappyMorphBox jumps the morph spring channels to from and marks them initialized
// so the next SnappyMorphBox call animates smoothly from that exact geometry.
func seedSnappyMorphBox(el ui.Element, keyPrefix string, from MorphBox) {
	init := ui.Local(el, keyPrefix+".init", func() bool { return false })
	*init = true
	el.Jump(keyPrefix+".w", from.Width)
	el.Jump(keyPrefix+".h", from.Height)
	el.Jump(keyPrefix+".r", from.Radius)
}

// SnappyMorphTransition returns a reusable scale+opacity crossfade transition for
// content swapping inside a morphing container. Under reduceMotion it falls
// back to an instant swap with no spatial transform.
func SnappyMorphTransition(reduceMotion bool) ui.ElementTransition {
	if reduceMotion {
		return ui.ElementTransition{}
	}
	return ui.ElementTransition{
		Duration: SnappyFadeDuration,
		Ease:     snappyFadeEase,
		Enter:    &ui.Motion{Opacity: 0, Scale: .96},
		Exit:     &ui.Motion{Opacity: 0, Scale: .96},
	}
}

// SnappyPressScale applies a tactile spring-like press scale to interactive
// buttons while honoring reduceMotion.
func SnappyPressScale(el ui.Element, pressed, reduceMotion bool) {
	if reduceMotion {
		return
	}
	scale := float32(1)
	if pressed {
		scale = .96
	}
	el.AnimatePose(ui.Pose{Scale: scale}, snappyPressAnim)
}

type errorShakeState struct {
	seq    int
	active bool
}

// SnappyErrorShake returns a dampened horizontal offset (in DIPs) triggered
// whenever seq increments. Under reduceMotion it always returns 0.
func SnappyErrorShake(el ui.Element, key string, seq int, reduceMotion bool) float32 {
	st := ui.Local(el, key+".state", func() errorShakeState { return errorShakeState{seq: seq} })
	if reduceMotion {
		st.seq = seq
		st.active = false
		return 0
	}
	if seq != st.seq {
		st.seq = seq
		st.active = true
		el.Jump(key+".x", 6)
	}
	if !st.active {
		return 0
	}
	x := el.AnimateTo(key+".x", 0, snappyShakeSpring)
	if x == 0 {
		st.active = false
	}
	return x
}

type detailSwitchState struct {
	initialized bool
	lastKey     string
}

// DetailSwitchProgress tracks a master-detail item switch on host (a stable
// outer container) and returns the entrance progress in [0, 1].
// On first render, when activeKey or the previous key is empty, or when
// reduceMotion is true, it returns 1 immediately without animating.
func DetailSwitchProgress(host ui.Element, keyPrefix, activeKey string, reduceMotion bool) float32 {
	st := ui.Local(host, keyPrefix+".state", func() detailSwitchState { return detailSwitchState{} })
	pKey := keyPrefix + ".p"
	if !st.initialized {
		host.Jump(pKey, 1)
		st.initialized = true
		st.lastKey = activeKey
	} else if activeKey != st.lastKey {
		if st.lastKey != "" && activeKey != "" && !reduceMotion {
			host.Jump(pKey, 0)
		} else {
			host.Jump(pKey, 1)
		}
		st.lastKey = activeKey
	}
	if reduceMotion {
		host.Jump(pKey, 1)
		return 1
	}
	return host.AnimateTo(pKey, 1, ui.Animation{Duration: DetailSwitchDuration, Ease: snappyFadeEase})
}

// ApplyDetailSwitchMotion applies the shared master-detail horizontal slide and
// fade-in transform for progress p returned by DetailSwitchProgress onto target.
func ApplyDetailSwitchMotion(target ui.Element, p float32) {
	if p < 0.999 {
		target.Translate(DetailSwitchSlideDistance*(1-p), 0).
			Opacity(DetailSwitchMinOpacity + (1-DetailSwitchMinOpacity)*p)
	}
}

// ApplyDetailFadeMotion applies a stationary opacity fade-in (no spatial shift)
// for progress p returned by DetailSwitchProgress. Use this for full-bleed
// master-detail inspectors where horizontal translation would open a gap along
// the split divider.
func ApplyDetailFadeMotion(target ui.Element, p float32) {
	if p < 0.999 {
		target.Opacity(DetailFadeMinOpacity + (1-DetailFadeMinOpacity)*p)
	}
}

// ApplyStaleDimming smoothly dims host to DetailStaleOpacity while stale is true.
// It uses NonMotion so pending refresh feedback still appears under ReduceMotion.
func ApplyStaleDimming(host ui.Element, keyPrefix string, stale bool) {
	target := float32(1)
	if stale {
		target = DetailStaleOpacity
	}
	a := host.AnimateTo(keyPrefix+".stale", target, ui.Animation{
		Duration:  140 * time.Millisecond,
		Ease:      ui.EaseOut,
		NonMotion: true,
	})
	if a < 0.999 {
		host.Opacity(a)
	}
}
