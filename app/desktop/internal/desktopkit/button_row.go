package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// ButtonRow lays out buttons inside page content with a gap, wrapping when narrow: centred on
)

// ButtonRow lays out a centered row of wrapping buttons.
func (k Kit) ButtonRow(body func()) ui.Element {
	return ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(body)
}

// RemoveButton is a named close control for a tag or search token.
func (k Kit) RemoveButton(label string) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).
		Style(s.Width(20), s.Height(20), s.Radius(4), s.Justify(s.Center), s.Align(s.Center),
			s.Opacity(.7), s.Hover(s.Opacity(1))).
		Children(func() { k.glyph("close", 10) })
}
