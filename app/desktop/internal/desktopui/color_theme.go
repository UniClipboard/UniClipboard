package desktopui

import "github.com/uniclipboard/unic/app/desktop/boardui"

// SetColorTheme selects code-defined colors without replacing caller state.
// Call on the view thread and invalidate the host window to paint the change.
// A nil theme restores the source presentation. Independent role processes
// must receive the same code-defined theme from their own host entry.
func (s *Desktop) SetColorTheme(theme *boardui.ColorTheme) {
	s.d.colors = theme
}
