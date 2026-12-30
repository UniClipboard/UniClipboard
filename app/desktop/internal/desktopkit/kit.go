// Package desktopkit composes application controls from the native BoardUI library.
package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// Kit carries the application color scheme. Mutable state belongs to callers.
type Kit struct {
	Dark       bool
	Colors     *boardui.ColorTheme
	pressedBar *ui.Signal[*ui.ScrollState]
	listBar    *scrollIndicator
	workspace  *ui.Signal[WorkspaceMetrics]
}

func For(dark bool) Kit           { return Kit{Dark: dark} }
func (k Kit) native() boardui.Kit { return boardui.Kit{Dark: k.Dark, Colors: k.Colors} }

// ShellChrome returns the unified main-window chrome dimensions.
func (k Kit) ShellChrome() ShellChrome {
	return DefaultShellChrome()
}

// ControlInk keeps secondary labels legible on raised and hovered surfaces.
func (k Kit) ControlInk() s.Color {
	ink := k.Color("text-secondary")
	if k.Dark {
		return ink.MixOklab(k.Color("text-primary"), .35)
	}
	return ink
}

// Color accepts only canonical BoardUI token names.
func (k Kit) Color(name string) s.Color { return k.native().Color(name) }
func (k Kit) Theme() *ui.Theme          { return k.native().Theme() }
func (k Kit) Apply() {
	if err := boardui.LoadFonts(); err != nil {
		panic(err)
	}
	k.native().Apply()
}
func (k Kit) ControlRadius() float32 { return boardui.Geometry("input", "medium").Radius }
