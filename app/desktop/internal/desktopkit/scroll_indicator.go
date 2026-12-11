package desktopkit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Scroll is the Kit's shared vertical scroll container. Desktop pages use
// this constructor, so visibility policy is owned here rather than by pages.
// Layout and native wheel, thumb, keyboard and accessibility behavior remain mygo's.
func (k Kit) Scroll() ui.Element {
	return scrollingIndicator(ui.ScrollView())
}

// scrollingIndicator keeps mygo's native scroll geometry and thumb input.
// Hover alone never shows it. Attach before Children or List.Rows so normal
// containers, nested previews and virtual lists share the same behavior.
func scrollingIndicator(container ui.Element) ui.Element {
	return scrollingIndicatorWithState(container, ui.NewScrollState())
}

func scrollingIndicatorWithState(container ui.Element, state *ui.ScrollState) ui.Element {
	c := ui.Current()
	container.TrackScroll(state).Scrollbars(false)
	type offset struct{ x, y float32 }
	var hide func()
	ui.OnCleanup(func() {
		if hide != nil {
			hide()
		}
	})
	ui.Watch(func() offset { return offset{state.X(), state.Y()} }, func(current, previous offset) {
		if current == previous {
			return
		}
		if hide != nil {
			hide()
		}
		container.Scrollbars(true).KeepScrollbars(true)
		hide = c.After(600*time.Millisecond, func() {
			container.Scrollbars(false).KeepScrollbars(false)
			hide = nil
		})
	})
	return container
}
