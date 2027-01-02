package settings

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/dropui"
)

func (d *Page) dropPreview(k desktopkit.Kit, strength string) {
	c := ui.Current()
	const still = 2.04 // File approaching the phone, with both targets visible.
	phase := ui.NewSignal(still)
	ui.Watch(func() bool { return !c.Preferences().ReduceMotion && d.host.Active() }, func(play, _ bool) {
		if !play {
			phase.Set(still)
			return
		}
		start := c.Now()
		var cancel func()
		var tick func()
		tick = func() {
			phase.Set(math.Mod(c.Now().Sub(start).Seconds(), dropui.PreviewSeconds))
			cancel = c.After(time.Second/30, tick)
		}
		tick()
		ui.OnCleanup(func() { cancel() })
	})
	dropui.Preview(k, strength, phase.Get)
}
