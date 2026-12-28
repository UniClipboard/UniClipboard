// Package frame holds the retained layout shared by the shell and its pages.
package frame

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Workspace describes one page in the window's single split view.
type Workspace struct {
	Props   desktopkit.SplitViewProps
	Body    func()
	Overlay func()
}

// Revision wakes only controls that subscribe to this page.
type Revision struct{ change *ui.Signal[uint64] }

func (s *Revision) Signal() *ui.Signal[uint64] {
	if s.change == nil {
		s.change = ui.NewSignal(uint64(0))
	}
	return s.change
}

func (s *Revision) Publish() {
	if s.change != nil {
		s.change.Set(s.change.Peek() + 1)
	}
}

// Layout contains the dimensions used by the split view and its toolbar.
// The sidebar can change while the page stays mounted.
type Layout struct {
	Scale, LeadingWidth, TrailingWidth      float32
	Leading, Trailing, Compact, UltraNarrow bool
	SidebarHidden                           func() bool
}

// RefreshButton reserves the same toolbar space during a refresh.
func (layout Layout) RefreshButton(k desktopkit.Kit, revision *Revision, key, label string, state func() (bool, bool), refresh func()) {
	c := ui.Current()
	left, right := layout.LeadingWidth, layout.TrailingWidth
	if left <= 0 && layout.Leading {
		left = 144
	}
	if right <= 0 && layout.Trailing {
		right = 144
	}
	type presentation struct{ busy, disabled, compact bool }
	ui.DynamicOn(func() presentation {
		revision.Signal().Get()
		busy, disabled := state()
		return presentation{busy, disabled, desktopkit.ToolbarLayoutWithHost(c, layout.Scale, 0, left, right).Compact}
	}, func(p presentation) {
		text := label
		if p.compact {
			text = ""
		}
		k.ToolbarQuietButton(text, desktopkit.ToolbarQuietButtonProps{Icon: desktopkit.IconRetry, Label: label, Busy: p.busy, Disabled: p.disabled}).Key(key).OnClick(refresh)
	})
}
