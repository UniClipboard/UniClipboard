package desktopkit

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Scroll is the Kit's shared vertical scroll container. Desktop pages use
// this constructor, so visibility policy is owned here rather than by pages.
// Layout and native wheel, thumb, keyboard and accessibility behavior remain mygo's.
func (k Kit) Scroll() ui.Element {
	return k.scrollingIndicatorWithState(ui.ScrollView(), ui.NewScrollState())
}

// WithListScrollbar lets the surrounding pane own the indicator. Rebuilding
// the rows at the same offset preserves the animation and its idle deadline.
func (k Kit) WithListScrollbar(list *ListState) Kit {
	list.init()
	k.listBar = k.watchScrollbar(list.scroll)
	return k
}

// WithScrollbarInput observes releases across panes, even if the pointer
// leaves the scroll container. mygo handles thumb presses before OnPress.
func (k Kit) WithScrollbarInput(window ui.Element) Kit {
	pressed := ui.NewSignal[*ui.ScrollState](nil)
	k.pressedBar = pressed
	window.ObserveInput(func(ev ui.InputEvent) {
		if ev.Button == 0 && (ev.Kind == ui.InputPointerUp || ev.Kind == ui.InputPointerDown) {
			pressed.Set(nil)
		}
	})
	// An outside release may have no hit target. mygo only delivers
	// OnPointerMove when no button is held.
	window.OnPointerMove(func(_, _ float32) {
		if pressed.Peek() != nil {
			pressed.Set(nil)
		}
	})
	ui.Watch(ui.Current().WindowActive().Get, func(active, _ bool) {
		if !active {
			pressed.Set(nil)
		}
	})
	return k
}

// ScrollbarPressed tracks the list's scrollbar independently of row presses.
func (k Kit) ScrollbarPressed(list *ListState) bool {
	list.init()
	return k.barHeld(list.scroll)
}

func (k Kit) barHeld(state *ui.ScrollState) bool {
	return k.pressedBar != nil && k.pressedBar.Get() == state
}

const (
	scrollbarTrackWidth = 12
	indicatorHidden     = 0
	indicatorScrolling  = 1
	indicatorExpanded   = 2
)

type scrollIndicator struct {
	state *ui.ScrollState
	near  *ui.Signal[bool]
	level *ui.Animated
	hide  func()
}

func (k Kit) scrollbarPointer(container ui.Element, bar *scrollIndicator) {
	const revealDistance = 16
	c := ui.Current()
	state, near := bar.state, bar.near
	atEdge := func(x, y, margin float32) bool {
		box := container.LayoutBounds()
		trailing := box.W - x
		if c.Direction() == ui.RightToLeft {
			trailing = x
		}
		return (state.MaxY() > 0 && trailing <= margin) || (state.MaxX() > 0 && box.H-y <= margin)
	}
	container.OnPointerMove(func(x, y float32) {
		if k.pressedBar != nil && k.pressedBar.Peek() != nil {
			k.pressedBar.Set(nil)
		}
		near.Set(atEdge(x, y, revealDistance))
	}).OnHover(func(in bool) {
		if !in {
			near.Set(false)
		}
	})
	if k.pressedBar != nil {
		container.ObserveInput(func(ev ui.InputEvent) {
			if ev.Button != 0 {
				return
			}
			switch ev.Kind {
			case ui.InputPointerDown:
				if (near.Peek() || bar.hide != nil) && atEdge(ev.X, ev.Y, scrollbarTrackWidth) {
					k.pressedBar.Set(state)
					near.Set(false)
				}
			case ui.InputPointerUp:
				near.Set(!ev.Canceled && atEdge(ev.X, ev.Y, revealDistance))
			}
		})
	}
}

func (k Kit) scrollingIndicatorWithState(container ui.Element, state *ui.ScrollState) ui.Element {
	container.TrackScroll(state).Scrollbars(false)
	bar := k.listBar
	if bar == nil || bar.state != state {
		bar = k.watchScrollbar(state)
	}
	k.scrollbarPointer(container, bar)
	k.styleScrollbar(container, state, bar.level)
	return container
}

func (k Kit) watchScrollbar(state *ui.ScrollState) *scrollIndicator {
	c := ui.Current()
	bar := &scrollIndicator{
		state: state,
		near:  ui.NewSignal(false),
		level: ui.NewAnimated(indicatorHidden, snappyPressAnim),
	}
	ui.OnCleanup(func() {
		if k.pressedBar != nil && k.pressedBar.Peek() == state {
			k.pressedBar.Set(nil)
		}
		if bar.hide != nil {
			bar.hide()
		}
	})
	// Only subscribe to offsets while the pointer is away. A held thumb
	// must not restart the idle timer or request an animation per scroll event.
	type activity struct {
		x, y       float32
		near, held bool
	}
	ui.Watch(func() activity {
		if k.barHeld(state) {
			return activity{held: true}
		}
		if bar.near.Get() {
			return activity{near: true}
		}
		return activity{x: state.X(), y: state.Y()}
	}, func(now, prev activity) {
		if now == prev {
			return
		}
		if bar.hide != nil {
			bar.hide()
			bar.hide = nil
		}
		switch {
		case now.held:
			bar.level.Jump(indicatorExpanded)
		case now.near:
			bar.level.Set(indicatorExpanded)
		default:
			if bar.level.Target() != indicatorScrolling {
				bar.level.Set(indicatorScrolling)
			}
			bar.hide = c.After(600*time.Millisecond, func() {
				bar.hide = nil
				bar.level.Set(indicatorHidden)
			})
		}
	})
	return bar
}

func (k Kit) styleScrollbar(container ui.Element, state *ui.ScrollState, level *ui.Animated) {
	ink := k.Color("text-primary")
	visible := false
	ui.Effect(func() {
		v := level.Get()
		held := k.barHeld(state)
		show := v != indicatorHidden || !level.Settled() || held
		if visible != show {
			visible = show
			container.Scrollbars(show).KeepScrollbars(show)
		}
		if !show {
			return
		}
		growth := max(v-indicatorScrolling, 0)
		bar := ui.ScrollbarStyle{
			TrackWidth: scrollbarTrackWidth, ThumbWidth: 4 + 2*growth, MinLength: 32,
			Thumb:  ink.Alpha(.22*min(v, 1) + .16*growth),
			Active: ink.Alpha(.53),
		}
		var inset style.Edges
		if held {
			// mygo grows a dragged thumb by 2 DIP toward the content.
			// Offset that growth outside the clip so the same 12 DIP remain
			// hittable and the painted thumb stays centered at 6 DIP.
			bar.TrackWidth += 2
			bar.ThumbWidth = 4
			if state.MaxY() > 0 {
				inset.Right = -2
			}
			if state.MaxX() > 0 {
				inset.Bottom = -2
			}
		}
		container.ScrollbarInsets(inset.Logical()).ScrollbarStyle(bar)
	})
}
