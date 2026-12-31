package dropui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// The edge is a navigation target only. Leaving, dropping, rebuilding the
// page or closing the window cancels the dwell on the UI thread.
func pageEdge(direction float32, accent s.Color, turnPage func()) {
	const dwell = 500 * time.Millisecond
	const width = 22
	x := float32(-16)
	if direction > 0 {
		x = stageWidth + 16 - width
	}
	c := ui.Current()
	edge := ui.Box().AccessHidden(true).Style(s.Position(s.Absolute), s.Left(x), s.Top(0), s.Width(width), s.Height(stageHeight))
	var cancel func()
	var start time.Time
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	edge.OnDataDragOver(func(_ transfer.Offer, on bool) {
		stop()
		if on {
			start = c.Now()
			cancel = c.After(dwell, func() { cancel = nil; turnPage() })
		}
		edge.Repaint()
	}).OnDataDrop(Destination(), func(transfer.Drop) {})
	edge.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		color := accent.Alpha(.58)
		if cancel != nil {
			color = accent
			p.Fill(ui.Rect{X: r.X + 2, Y: cy - 40, W: r.W - 4, H: 80}, accent.Alpha(.14), 9)
			if !p.ReduceMotion() {
				progress := min(1, max(0, float32(p.Now().Sub(start))/float32(dwell)))
				h := 72 * progress
				p.Fill(ui.Rect{X: r.X + width/2 + direction*8 - 1.5, Y: cy - h/2, W: 3, H: h}, accent, 1.5)
				p.RepaintNext()
			}
		}
		var arrow ui.Path
		arrow.MoveTo(cx-direction*2, cy-5).LineTo(cx+direction*2, cy).LineTo(cx-direction*2, cy+5)
		p.StrokePath(arrow.Cap(ui.RoundCap), 2, color)
	})
}
