package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PaneKind is the role of a column of the content region below the toolbar band.
type PaneKind int

const (
	// PaneList is the browsing column beside a detail (the history list).
	PaneList PaneKind = iota
	// PaneDetail fills the remaining width.
	PaneDetail
	// PaneMain is a browsing column that fills the width by itself.
	PaneMain
)

type PaneProps struct {
	Kind  PaneKind
	Label string
	// DetailOpen is the same reader given to SplitViewProps.DetailOpen.
	// A narrow window builds only the list or the detail, according to this value.
	DetailOpen func() bool
	// ContentScale is the viewport zoom used when testing the single-pane breakpoint.
	ContentScale float32
}

// Pane is one column of the SplitView content region.
func (k Kit) Pane(p PaneProps, body func()) ui.Element {
	size := ui.Current().Size()
	t := k.layTok()
	single := func() bool {
		if p.DetailOpen == nil {
			return false
		}
		w := size.Get().Width
		if p.ContentScale > 0 {
			w /= p.ContentScale
		}
		return w < SinglePaneWidth
	}
	hide := func() bool { return p.Kind != PaneMain && single() && (p.Kind == PaneDetail) != p.DetailOpen() }
	pane := ui.Column().Role(ui.RoleRegion).Label(p.Label).
		Style(s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch)).Hidden(hide)
	switch p.Kind {
	case PaneList:
		pane.Style(s.Background(t.View), s.Shadow(s.BoxShadow{X: -1, Color: t.Border, Inset: true}), s.Padding(6, 0, 0),
			s.Dynamic(func() s.Attr {
				if single() {
					return s.Grow(1)
				}
				return s.Of(s.Basis(356), s.Grow(0), s.Shrink(1), s.MinWidth(300))
			}))
	case PaneDetail:
		pane.Style(s.Background(t.Detail), s.Padding(8, 0, 0), s.Grow(1),
			s.Dynamic(func() s.Attr {
				if single() {
					return s.Of()
				}
				return s.Of(s.Basis(340), s.Shrink(1), s.MinWidth(300))
			}))
	default:
		pane.Style(s.Grow(1), s.Padding(6, 0, 0))
	}
	if body != nil {
		pane.Children(func() { ui.Show(func() bool { return !hide() }, body) })
	}
	return pane
}
