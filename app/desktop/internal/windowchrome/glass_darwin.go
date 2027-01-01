package windowchrome

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// Older systems would otherwise substitute mygo's popover material.
func hasLiquidGlass() bool { return objc.GetClass("NSGlassEffectView") != 0 }

// mygo installs its glass directly below the drawing surface. Only change
// that view, leaving hit testing and drag delivery with the existing surface.
func enableDropGlassInteraction(win *mygo.Window) {
	mygo.RunOnMain(func() {
		sel := objc.RegisterName
		set := sel("setEffectIsInteractive:")
		content := objc.ID(win.NativeHandle()).Send(sel("contentView"))
		views := content.Send(sel("subviews"))
		for i, count := 0, int(views.Send(sel("count"))); i < count; i++ {
			view := views.Send(sel("objectAtIndex:"), i)
			if view.Send(sel("isKindOfClass:"), objc.GetClass("NSGlassEffectView")) == 0 {
				continue
			}
			if view.Send(sel("respondsToSelector:"), set) != 0 {
				view.Send(set, true)
			}
			return
		}
	})
}
