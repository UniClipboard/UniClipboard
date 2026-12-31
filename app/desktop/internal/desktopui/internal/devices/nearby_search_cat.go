package devices

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Draw only the search illustration at ten frames per second. The session
// clock keeps the walk continuous when a service update rebuilds the sheet.
func nearbySearchCat(start time.Time, dark bool) {
	const tick = 100 * time.Millisecond
	ui.Box().Key("search-cat").AccessHidden(true).Style(style.Width(240), style.Height(72)).Draw(func(p *ui.Painter, r ui.Rect) {
		frame := 20
		if !p.ReduceMotion() {
			elapsed := max(p.Now().Sub(start), 0)
			frame = int(elapsed / tick)
			p.RepaintAfter(tick - elapsed%tick)
		}
		// Mirror each return trip so the cat turns around where it stopped.
		draw := func(x, y, w, h int, ink byte) {
			if frame/50%2 != 0 {
				x = 80 - x - w
			}
			c := desktopkit.CatInk(ink)
			if !dark && ink == 'w' {
				c = desktopkit.CatInk('q')
			}
			p.Fill(ui.Rect{X: r.X + float32(3*x), Y: r.Y + float32(3*y), W: float32(3 * w), H: float32(3 * h)}, style.RGB(c.R, c.G, c.B), 0)
		}
		drawNearbySearch(draw, frame%50)
	})
}

type searchPixel func(x, y, w, h int, ink byte)

// Adjacent pixels of one color share a single paint command.
func (draw searchPixel) sprite(x, y int, rows ...string) {
	for dy, row := range rows {
		for i := 0; i < len(row); {
			end := i + 1
			for end < len(row) && row[end] == row[i] {
				end++
			}
			if row[i] != '.' {
				draw(x+i, y+dy, end-i, 1, row[i])
			}
			i = end
		}
	}
}

func drawNearbySearch(draw searchPixel, frame int) {
	// Pause to sniff, follow the scent, then dip down to the open can.
	x := 24 + min(32, max(0, frame-12)*2)
	walking := frame > 12 && frame < 28
	bob, stride := 0, 0
	if walking {
		bob = frame % 2
		stride = [4]int{-1, 0, 1, 0}[frame%4]
	}
	for _, dx := range []int{-6, 2} {
		draw(x+dx-stride, 19, 3, 3, 'd')
		draw(x+dx+stride+1, 19-bob, 3, 3, 'c')
		draw(x+dx+stride+1, 21-bob, 3, 1, 'w')
	}
	if frame/3%2 == 0 {
		draw.sprite(x-14, 8-bob, ".www", "wwcc", "cc..", "dd..", "cc..", "ccc.", ".ddc", "..cc", "...ccc")
	} else {
		draw.sprite(x-15, 9-bob, "ww.", "ww.", "cc.", "dd.", "ccc", ".ccc", "..ddcc", "....ccc")
	}
	draw.sprite(x-8, 13-bob,
		"..ccccccccccc",
		".ccddccddccccc",
		"cccddccddcccccc",
		"ccccccccccccccc",
		"ccccccccccccccc",
		"dccccccccccwwww",
		".dccccwwwwwwww.",
		"..ddwwwwwwwww..")
	dip := 0
	if frame >= 29 && frame < 40 {
		dip = 2 + frame/2%2
	}
	y := 6 - bob + dip
	draw.sprite(x-1, y,
		"cc.......cc.",
		"cpc.....cpc.",
		"cppccdccppc.",
		"cccccdccccc.",
		"cccccccccccc",
		"dccccccccccc",
		"cccccccwwwww",
		"dcccppwwwwww",
		".cccccwwwww.",
		"..bbbbbbbb..",
		".bb.....yy..")
	if frame == 4 || frame >= 31 && frame < 44 {
		draw(x+5, y+5, 2, 1, 'i')
		draw(x+9, y+5, 2, 1, 'i')
	} else {
		draw(x+6, y+4, 1, 2, 'i')
		draw(x+10, y+4, 1, 2, 'i')
	}
	draw(x+8, y+6, 1, 1, 'i')
	if frame < 8 {
		draw.sprite(x+12, 2+frame/4, ".yyy.", "y...y", "...yy", "..yy.", ".....", "..y..")
	}
	if frame >= 7 && frame < 47 {
		drawNearbyCan(draw, frame, x+11)
	}
	if frame >= 38 && frame < 48 {
		draw.sprite(x+12, 4-(frame-38)/3, ".rr.rr.", "rrrrrrr", "rrrrrrr", ".rrrrr.", "..rrr..", "...r...")
	}
}

func drawNearbyCan(draw searchPixel, frame, nose int) {
	draw.sprite(67, 11,
		"........ss.",
		".......ss..",
		"...nnnn....",
		".scccccccs.",
		"sssssssssss",
		"trrrrrrrrrt",
		"trwrrwwwrrt",
		"trrwwwwwwrt",
		"trwrrwwwrrt",
		"trrrrrrrrrt",
		".sssssssss.")
	if frame < 30 {
		for i := range 3 {
			step := (frame + i*5) % 15
			if x := 69 - step*2; x > nose {
				draw(x, 10-step/3+(step/2)%2, 2, 1, 't')
			}
		}
	}
}
