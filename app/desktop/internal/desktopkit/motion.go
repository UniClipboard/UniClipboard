package desktopkit

import (
	"time"

	s "github.com/egoist/mygo/style"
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

// snappyMorphGeometry transitions layout and rounds the corners on the same
// spring. mygo treats radius transitions as nonspatial, so the radius uses a
// scalar animation to follow reduced-motion preferences with the size.
func snappyMorphGeometry(radius func() float32) s.Attr {
	rounded := ui.AnimateTo(radius, SnappySpring)
	return s.Of(s.Radius(rounded.Get), ui.Animate(&ui.Transition{Animation: SnappySpring, Size: true}))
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
	easeStandard    = ui.CubicBezier(.4, 0, .2, 1)
	easeEnter       = ui.CubicBezier(.2, 0, 0, 1)
	easeSearchWidth = easeEnter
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
	// pickerTraySpring uses SwiftUI-style period/bounce with default 0.001
	// precision so normalized Opacity/Scale and DIP offsets settle cleanly.
	pickerTraySpring = ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 260 * time.Millisecond,
			Bounce:   0.08,
		},
	}
)

// snappyMorphTransition crossfades the content inside the morphing background.
func snappyMorphTransition() s.Attr {
	pose := s.Of(s.Opacity(0), s.Scale(.96))
	return s.Of(s.Enter(pose), s.Exit(pose), ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: SnappyFadeDuration, Ease: snappyFadeEase},
		Opacity:   true, Pose: true,
	}))
}

// snappyPickerTrayTransition unfolds a picker tray upward from the anchored
// bottom ActionDock pill and tucks it cleanly back down on dismiss.
func snappyPickerTrayTransition() s.Attr {
	enterPose := s.Of(
		s.Opacity(0),
		s.Pose(s.Transform{Y: 12, Scale: 0.94, OriginX: s.Frac(0.5), OriginY: s.Frac(1.0)}),
	)
	exitPose := s.Of(
		s.Opacity(0),
		s.Pose(s.Transform{Y: 10, Scale: 0.96, OriginX: s.Frac(0.5), OriginY: s.Frac(1.0)}),
	)
	return s.Of(
		s.Enter(enterPose),
		s.Exit(exitPose),
		ui.Animate(&ui.Transition{
			Animation:    pickerTraySpring,
			Opacity:      true,
			Pose:         true,
			ExitDuration: 140 * time.Millisecond,
			ExitEase:     easeOverlayOut,
		}),
	)
}

func snappyPressScale(el ui.Element) {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return
	}
	el.Style(s.Pressed(s.Scale(.96)), ui.Animate(&ui.Transition{Animation: snappyPressAnim, Pose: true}))
}

func snappyErrorShake(sequence func() int) *ui.Animated {
	offset := ui.NewAnimated(0, snappyShakeSpring)
	last := ui.Untrack(sequence)
	ui.Watch(sequence, func(next, _ int) {
		if next == last {
			return
		}
		last = next
		if ui.Current().Preferences().ReduceMotion {
			return
		}
		offset.Jump(6)
		offset.Set(0)
	})
	return offset
}

// DetailSwitchProgress animates nonempty item switches while keeping the
// host mounted. Initial selection and clearing a selection are immediate.
func DetailSwitchProgress(active func() string) *ui.Animated {
	progress := ui.NewAnimated(1, ui.Animation{Duration: DetailSwitchDuration, Ease: snappyFadeEase})
	ui.Watch(active, func(next, previous string) {
		if next == "" || previous == "" || ui.Current().Preferences().ReduceMotion {
			progress.Jump(1)
			return
		}
		progress.Jump(0)
		progress.Set(1)
	})
	return progress
}

// ApplyDetailSwitchMotion slides and fades in detail content.
func ApplyDetailSwitchMotion(target ui.Element, p *ui.Animated) {
	target.Style(s.X(func() float32 { return DetailSwitchSlideDistance * (1 - p.Get()) }),
		s.Opacity(func() float32 { return DetailSwitchMinOpacity + (1-DetailSwitchMinOpacity)*p.Get() }))
}

// ApplyDetailFadeMotion crossfades a full-bleed inspector without moving it.
func ApplyDetailFadeMotion(target ui.Element, p *ui.Animated) {
	target.Style(s.Opacity(func() float32 { return DetailFadeMinOpacity + (1-DetailFadeMinOpacity)*p.Get() }))
}

// ApplyStaleDimming fades while the next detail is loading, including
// when the desktop requests less spatial motion.
func ApplyStaleDimming(host ui.Element, stale func() bool) {
	host.Style(s.Opacity(func() float32 {
		if stale() {
			return DetailStaleOpacity
		}
		return 1
	}), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{
		Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true,
	}}))
}

// Desktop motion timings. Keep independent layers concurrent and paint-only.
const (
	motionPress      = 60 * time.Millisecond
	motionReveal     = 80 * time.Millisecond
	motionToolbar    = 100 * time.Millisecond
	motionSidebar    = 120 * time.Millisecond
	motionNavigation = 160 * time.Millisecond
	quickCopyDwell   = 120 * time.Millisecond
)

func motion(duration time.Duration) ui.Animation {
	return ui.Animation{Duration: duration, Ease: easeEnter}
}

// NewRailPosition belongs to the window, outside the replaceable workspace.
// A negative position means no top item was previously selected.
func NewRailPosition() *ui.Animated {
	return ui.NewAnimated(-1, ui.Animation{Duration: motionNavigation, Ease: ui.CubicBezier(.3, 0, .1, 1)})
}

func enterProgress(duration time.Duration) *ui.Animated {
	progress := ui.NewAnimated(0, motion(duration))
	progress.Set(1)
	return progress
}

// Mount only the destination. Keep some ink on screen from the first frame
// so fast repeated navigation never produces a blank workspace.
func (l *splitLayout) startEntry() {
	if !l.props.EnterWorkspace || l.context.Preferences().ReduceMotion {
		return
	}
	l.heading = enterProgress(motionToolbar)
	l.sidebar = enterProgress(motionSidebar)
	l.panes = enterProgress(motionNavigation)
}

func entryOpacity(progress *ui.Animated) float32 {
	if progress == nil {
		return 1
	}
	return .35 + .65*progress.Get()
}

func fadeEntry(el ui.Element, progress *ui.Animated) ui.Element {
	if progress != nil {
		el.Style(ui.LiveOpacity(func() float32 { return entryOpacity(progress) }))
	}
	return el
}

func (l *splitLayout) enterPanes(el ui.Element) ui.Element {
	if l.panes != nil {
		el.Style(ui.LivePose(func() s.Transform { return s.Transform{Y: 4 * (1 - l.panes.Get())} }))
	}
	return fadeEntry(el, l.panes)
}
