package setupui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const welcomeGridStep float32 = 13

const welcomePageCount = 7

// Official Unic pixel cat head (15×11), matched 1:1 to preparing_view.go.
var welcomeCatHead = []string{
	"..11.......11..",
	"..111.....111..",
	"..1111...1111..",
	"..11H11111H11..",
	"..11111111111..",
	".1111111111111.",
	"..111E111E111..",
	"11111E111E11111",
	"..1111MMM1111..",
	".111111M111111.",
	"...111111111...",
}

// Bold 2-dot-stroke pixel "Unic" wordmark (29×10), matched 1:1 to preparing_view.go.
var welcomeWordmark = []string{
	"WW...WW...........II.........",
	"WW...WW...........II.........",
	"WW...WW......................",
	"WW...WW..WW.WWW...WW...WWWWW.",
	"WW...WW..WWWWWWW..WW..WWWWWWW",
	"WW...WW..WW...WW..WW..WW.....",
	"WW...WW..WW...WW..WW..WW.....",
	"WW...WW..WW...WW..WW..WW.....",
	"WWWWWWW..WW...WW..WW..WWWWWWW",
	".WWWWW...WW...WW..WW...WWWWW.",
}

type welcomeRGB struct {
	r, g, b uint8
}

func (c welcomeRGB) rgba(alpha float32) s.Color {
	if alpha < 0 {
		alpha = 0
	} else if alpha > 1 {
		alpha = 1
	}
	return s.RGBA(c.r, c.g, c.b, alpha)
}

type welcomePixelPalette struct {
	bg        s.Color
	glass     s.Color
	glassHi   s.Color
	border    s.Color
	borderHi  s.Color
	base      welcomeRGB
	accent    welcomeRGB
	cyan      welcomeRGB
	ok        welcomeRGB
	purple    welcomeRGB
	warn      welcomeRGB
	catFg     welcomeRGB
	baseAlpha float64
}

func welcomePalette(dark bool) welcomePixelPalette {
	if dark {
		return welcomePixelPalette{
			bg:        s.RGB(16, 17, 22),
			glass:     s.RGBA(20, 21, 28, 0.78),
			glassHi:   s.RGBA(25, 27, 36, 0.92),
			border:    s.RGBA(255, 255, 255, 0.095),
			borderHi:  s.RGBA(255, 255, 255, 0.17),
			base:      welcomeRGB{255, 255, 255},
			accent:    welcomeRGB{59, 147, 255},
			cyan:      welcomeRGB{56, 189, 248},
			ok:        welcomeRGB{52, 211, 153},
			purple:    welcomeRGB{167, 139, 250},
			warn:      welcomeRGB{245, 158, 11},
			catFg:     welcomeRGB{241, 245, 249},
			baseAlpha: 0.062,
		}
	}
	return welcomePixelPalette{
		bg:        s.RGB(246, 247, 250),
		glass:     s.RGBA(255, 255, 255, 0.78),
		glassHi:   s.RGBA(255, 255, 255, 0.94),
		border:    s.RGBA(15, 23, 42, 0.09),
		borderHi:  s.RGBA(15, 23, 42, 0.17),
		base:      welcomeRGB{15, 23, 42},
		accent:    welcomeRGB{43, 127, 255},
		cyan:      welcomeRGB{14, 165, 233},
		ok:        welcomeRGB{22, 163, 74},
		purple:    welcomeRGB{124, 58, 237},
		warn:      welcomeRGB{217, 119, 6},
		catFg:     welcomeRGB{30, 41, 59},
		baseAlpha: 0.072,
	}
}

func (pal welcomePixelPalette) colorForPage(page int) welcomeRGB {
	switch page {
	case 2, 4:
		return pal.cyan
	case 5:
		return pal.purple
	case 6:
		return pal.ok
	default:
		return pal.accent
	}
}

func easeOutCubic(t float64) float64 {
	t = clamp01(t)
	inv := 1 - t
	return 1 - inv*inv*inv
}

func easeInOutCubic(t float64) float64 {
	t = clamp01(t)
	if t < 0.5 {
		return 4 * t * t * t
	}
	inv := -2*t + 2
	return 1 - (inv*inv*inv)/2
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func lerp64(a, b, t float64) float64 {
	return a + (b-a)*t
}

func quadBezier(p0, p1, p2, t float64) float64 {
	u := 1 - t
	return u*u*p0 + 2*u*t*p1 + t*t*p2
}

type matrixFrameEnv struct {
	cols, rows int
	ox, oy     float32
	elapsed    float64
	rippleAge  float64
	rcx, rcy   float64
	rippleRGB  welcomeRGB
	isWanWall  bool
	cursorCol  float64
	cursorRow  float64
	pointer    ui.Point
	hovered    bool
	page       int
	st         *welcomeTourState
	pal        welcomePixelPalette
}

func (e *matrixFrameEnv) evalCell(row, col int) (welcomeRGB, float64, float32) {
	wave := 0.5 + 0.5*math.Sin(float64(col)*0.14+float64(row)*0.10-e.elapsed*1.05)
	rgb := e.pal.base
	alpha := e.pal.baseAlpha
	if wave > 0.78 {
		alpha += (wave - 0.78) * 0.20
	}
	sz := float32(2.8)

	if e.rippleAge >= 0 && e.rippleAge < 1.1 {
		dist := math.Hypot(float64(col)-e.rcx, float64(row)-e.rcy)
		if ring := math.Abs(dist - e.rippleAge*46); ring < 4.0 {
			strength := (1 - ring/4.0) * (1 - e.rippleAge/1.1)
			rgb = e.rippleRGB
			alpha = max(alpha, 0.14+strength*0.56)
			sz = max(sz, float32(3.0+strength*2.2))
		}
	}

	rgb, alpha, sz = e.applyPageField(row, col, rgb, alpha, sz)

	if e.hovered && e.page != 4 {
		dp := math.Hypot(
			float64(e.ox+float32(col)*welcomeGridStep-e.pointer.X),
			float64(e.oy+float32(row)*welcomeGridStep-e.pointer.Y),
		)
		if dp < 56 {
			k := 1 - dp/56
			rgb = e.rippleRGB
			alpha = max(alpha, 0.12+k*0.22)
			sz = max(sz, float32(3.0+k*1.1))
		}
	}
	return rgb, alpha, sz
}

func (e *matrixFrameEnv) applyPageField(row, col int, rgb welcomeRGB, alpha float64, sz float32) (welcomeRGB, float64, float32) {
	switch {
	case e.isWanWall:
		if dWall := math.Abs(float64(col) - float64(e.cols)*0.5); dWall < 2.2 {
			pulse := 0.5 + 0.5*math.Sin(float64(row)*0.45-e.elapsed*5.0)
			if pulse > 0.5 {
				rgb = e.pal.accent
			} else {
				rgb = e.pal.cyan
			}
			alpha = max(alpha, (1-dWall/2.2)*(0.26+pulse*0.42))
			sz = max(sz, 4.2)
		}
	case e.page == 4:
		if dc := math.Hypot(float64(col)-e.cursorCol, float64(row)-e.cursorRow); dc < 6.0 {
			k := 1 - dc/6.0
			rgb = e.pal.cyan
			alpha = max(alpha, 0.12+k*0.46)
			sz = max(sz, float32(3.0+k*2.1))
		}
	case e.page == 5:
		// Glowing aura around the Personalized Clipboard docking port on the left-center.
		dockCol := float64(e.cols) * 0.36
		dockRow := float64(e.rows) * 0.56
		if dDock := math.Hypot(float64(col)-dockCol, float64(row)-dockRow); dDock < 7.5 {
			k := 1 - dDock/7.5
			rgb = e.pal.purple
			alpha = max(alpha, 0.10+k*0.34)
			sz = max(sz, float32(3.0+k*1.8))
		}
	case e.page == 6:
		// Dual-layer full-bleed pixel telemetry horizon (Memory emerald bed + CPU cyan crest)
		// plus a glowing vertical Local-Shield wall on the left-center where 1Password is blocked.
		memAmp := 0.14 + 0.03*math.Sin(float64(col)*0.09-e.elapsed*1.2)
		cpuAmp := memAmp + 0.05 + 0.04*math.Sin(float64(col)*0.22-e.elapsed*2.8) + 0.02*math.Cos(float64(col)*0.41+e.elapsed*2.0)
		memRows := int(math.Round(memAmp * float64(e.rows)))
		cpuRows := int(math.Round(cpuAmp * float64(e.rows)))
		fromBottom := e.rows - 1 - row
		switch {
		case fromBottom == cpuRows && fromBottom >= 3:
			rgb, alpha, sz = e.pal.cyan, 0.92, 4.8
		case fromBottom == memRows && fromBottom >= 2:
			rgb, alpha, sz = e.pal.ok, 0.85, 4.4
		case fromBottom < memRows && fromBottom >= 1:
			rgb = e.pal.ok
			alpha = 0.09 + (float64(fromBottom)/float64(max(1, memRows)))*0.20
			sz = 3.4
		}
		// Vertical Local-Shield laser wall at x=36% between y=46%..64%.
		wallCol := float64(e.cols) * 0.36
		rowFrac := float64(row) / float64(max(1, e.rows))
		if dWall := math.Abs(float64(col) - wallCol); dWall < 1.6 && rowFrac > 0.46 && rowFrac < 0.64 {
			pulse := 0.5 + 0.5*math.Sin(float64(row)*0.7-e.elapsed*6.0)
			rgb = e.pal.ok
			alpha = max(alpha, (1-dWall/1.6)*(0.35+pulse*0.45))
			sz = max(sz, 4.5)
		}
	}
	return rgb, alpha, sz
}

// drawWelcomeMatrix paints the full-bleed 13 DIP pixel field shared with preparing_view.go,
// reacting live to page transitions, encryption barrier, stack cursor wake, laser curtain,
// and the bottom live oscilloscope horizon.
func drawWelcomeMatrix(p *ui.Painter, r ui.Rect, st *welcomeTourState, pal welcomePixelPalette, pointer ui.Point, hovered bool) {
	p.Fill(r, pal.bg, 0)
	if r.W <= 0 || r.H <= 0 {
		return
	}

	reduced := p.Preferences().ReduceMotion
	now := p.Now()
	elapsed := 1.2
	if !reduced && !st.originAt.IsZero() {
		elapsed = now.Sub(st.originAt).Seconds()
	}

	cols := int(math.Ceil(float64(r.W) / float64(welcomeGridStep)))
	rows := int(math.Ceil(float64(r.H) / float64(welcomeGridStep)))
	ox := r.X + (r.W-float32(cols)*welcomeGridStep)*0.5
	oy := r.Y + (r.H-float32(rows)*welcomeGridStep)*0.5

	rippleAge := 99.0
	if !reduced && !st.rippleAt.IsZero() {
		rippleAge = now.Sub(st.rippleAt).Seconds()
	}
	stackCursorX, stackCursorY := st.stackCursorPos(r, now, reduced)
	env := matrixFrameEnv{
		cols:      cols,
		rows:      rows,
		ox:        ox,
		oy:        oy,
		elapsed:   elapsed,
		rippleAge: rippleAge,
		rcx:       float64(st.rippleOrigin.X) * float64(cols),
		rcy:       float64(st.rippleOrigin.Y) * float64(rows),
		rippleRGB: pal.colorForPage(st.page),
		isWanWall: st.page == 1 && st.syncTime(now, reduced) >= 4.2,
		cursorCol: float64(stackCursorX-r.X) / float64(welcomeGridStep),
		cursorRow: float64(stackCursorY-r.Y) / float64(welcomeGridStep),
		pointer:   pointer,
		hovered:   hovered,
		page:      st.page,
		st:        st,
		pal:       pal,
	}

	for row := range rows {
		for col := range cols {
			rgb, alpha, sz := env.evalCell(row, col)
			px := ox + float32(col)*welcomeGridStep + (welcomeGridStep-sz)*0.5
			py := oy + float32(row)*welcomeGridStep + (welcomeGridStep-sz)*0.5
			p.Fill(ui.Rect{X: px, Y: py, W: sz, H: sz}, rgb.rgba(float32(alpha)), 0.8)
		}
	}
}

// drawWelcomeFX renders the crisp 60fps canvas animation layer for the active page.
func drawWelcomeFX(p *ui.Painter, r ui.Rect, st *welcomeTourState, pal welcomePixelPalette) {
	now := p.Now()
	reduced := p.Preferences().ReduceMotion
	switch st.page {
	case 0:
		drawHeroCatLockup(p, r, now, reduced, pal, true)
	case 1:
		drawSyncCometFX(p, r, st.syncTime(now, reduced), pal)
	case 2:
		drawSixConstellationFX(p, r, st, now, reduced, pal)
	case 4:
		drawStackCursorFX(p, r, st, now, reduced, pal)
	case 5:
		drawPluginMarketplaceFX(p, r, st, now, reduced, pal)
	case 6:
		drawPrivacyTraceFX(p, r, st.privacyTime(now, reduced), pal)
	}
}

func drawHeroCatLockup(p *ui.Painter, r ui.Rect, now time.Time, reduced bool, pal welcomePixelPalette, ready bool) {
	step := float32(11.4)
	if r.W < 640 {
		step = 6.2
	} else if r.W < 920 {
		step = 8.8
	}
	cell := step * 0.78
	totalCols := float32(15 + 3 + 29)
	totalW := totalCols * step
	totalH := float32(11) * step
	ox := r.X + (r.W-totalW)*0.5
	oy := r.Y + r.H*0.42 - totalH*0.5

	ledRGB := pal.ok
	if !ready {
		ledRGB = pal.warn
	}
	blink := false
	breath := float32(1)
	if !reduced {
		sec := float64(now.UnixMilli()%3800) / 1000.0
		blink = sec > 3.62
		breath = float32(0.62 + 0.38*math.Sin(float64(now.UnixMilli())*0.004))
	}

	for rowIdx, row := range welcomeCatHead {
		for colIdx := range len(row) {
			ch := row[colIdx]
			if ch != '1' && (!blink || ch != 'E' || rowIdx != 6) {
				continue
			}
			p.Fill(ui.Rect{
				X: ox + float32(colIdx)*step,
				Y: oy + float32(rowIdx)*step,
				W: cell,
				H: cell,
			}, pal.catFg.rgba(0.96), 1)
		}
	}

	wx := ox + 18*step
	wy := oy + step
	for rowIdx, row := range welcomeWordmark {
		for colIdx := range len(row) {
			switch row[colIdx] {
			case 'W':
				p.Fill(ui.Rect{
					X: wx + float32(colIdx)*step,
					Y: wy + float32(rowIdx)*step,
					W: cell,
					H: cell,
				}, pal.catFg.rgba(0.96), 1)
			case 'I':
				p.Fill(ui.Rect{
					X: wx + float32(colIdx)*step,
					Y: wy + float32(rowIdx)*step,
					W: cell,
					H: cell,
				}, ledRGB.rgba(breath), 1)
			}
		}
	}
}

func drawSyncCometFX(p *ui.Painter, r ui.Rect, t float64, pal welcomePixelPalette) {
	x1 := float64(r.X + 340)
	y1 := float64(r.Y + r.H - 162)
	x2 := float64(r.X + r.W - 340)
	y2 := float64(r.Y + 218)
	if r.W < 820 {
		x1 = float64(r.X + 180)
		x2 = float64(r.X + r.W - 180)
	}
	cx := float64(r.X + r.W*0.5)
	cy := float64(r.Y + r.H*0.5 - 12)
	if t >= 4.2 {
		cy -= 86
	}

	// True anti-aliased dashed quadratic Bezier rail.
	var rail ui.Path
	rail.MoveTo(float32(x1), float32(y1)).QuadTo(float32(cx), float32(cy), float32(x2), float32(y2)).Dash(0, 6, 7)
	p.StrokePath(&rail, 2.0, pal.base.rgba(0.18))

	// LAN emerald pixel comet.
	if t >= 1.5 && t < 4.2 {
		prog := clamp01((t - 1.5) / 1.15)
		if prog < 1 {
			ep := easeInOutCubic(prog)
			for i := range 12 {
				tp := clamp01(ep - float64(i)*0.024)
				bx := float32(quadBezier(x1, cx, x2, tp))
				by := float32(quadBezier(y1, cy, y2, tp))
				sz := float32(max(3.5, 11.5-float64(i)*0.68))
				p.Fill(ui.Rect{X: bx - sz*0.5, Y: by - sz*0.5, W: sz, H: sz}, pal.ok.rgba(float32(1-float64(i)*0.08)), 1.5)
			}
		}
	}

	// Cross-network E2EE cyan/blue pixel swarm across the center encryption barrier.
	if t >= 4.4 {
		prog := clamp01((t - 4.4) / 1.5)
		if prog < 1 {
			ep := easeInOutCubic(prog)
			wallProx := max(0.0, 1-math.Abs(ep-0.5)*4)
			for i := range 14 {
				tp := clamp01(ep - float64(i)*0.022)
				bx := float32(quadBezier(x1, cx, x2, tp))
				by := float32(quadBezier(y1, cy, y2, tp) + math.Sin(float64(i)*2.1+t*14)*wallProx*16)
				sz := float32(max(3.5, 11.0-float64(i)*0.52))
				col := pal.accent
				if i%2 == 1 {
					col = pal.cyan
				}
				p.Fill(ui.Rect{X: bx - sz*0.5, Y: by - sz*0.5, W: sz, H: sz}, col.rgba(float32(1-float64(i)*0.068)), 1.5)
			}
		}
	}
}

var sixOrbitCoords = [6][2]float32{
	{0.17, 0.50},
	{0.36, 0.74},
	{0.64, 0.74},
	{0.83, 0.50},
	{0.75, 0.24},
	{0.50, 0.19},
}

func drawSixConstellationFX(p *ui.Painter, r ui.Rect, st *welcomeTourState, now time.Time, reduced bool, pal welcomePixelPalette) {
	wt := st.sixWaveTime(now, reduced)
	hx := r.X + r.W*0.5
	hy := r.Y + r.H*0.47
	pIn := clamp01(wt / 0.65)
	pOut := clamp01((wt - 0.65) / 0.85)

	// Continuous crisp spokes + traveling pixel packets.
	for idx, coord := range sixOrbitCoords {
		sx := r.X + coord[0]*r.W
		sy := r.Y + coord[1]*r.H
		isSender := idx == st.sixSender

		spokeCol := pal.base.rgba(0.12)
		spokeW := float32(1.2)
		if isSender {
			spokeCol = pal.accent.rgba(0.65)
			spokeW = 2.0
		} else if pOut > 0.85 {
			spokeCol = pal.ok.rgba(0.45)
			spokeW = 1.4
		}
		p.StrokePolyline([][2]float32{{sx, sy}, {hx, hy}}, spokeW, spokeCol)

		if isSender && pIn < 1 {
			ep := easeOutCubic(pIn)
			for k := range 6 {
				tk := clamp01(ep - float64(k)*0.045)
				px := float32(lerp64(float64(sx), float64(hx), tk))
				py := float32(lerp64(float64(sy), float64(hy), tk))
				sz := float32(7.5 - float64(k)*0.9)
				p.Fill(ui.Rect{X: px - sz*0.5, Y: py - sz*0.5, W: sz, H: sz}, pal.accent.rgba(float32(1-float64(k)*0.15)), 1)
			}
		}
		if !isSender && pOut > 0 && pOut < 1 {
			ep := easeOutCubic(pOut)
			for k := range 6 {
				tk := clamp01(ep - float64(k)*0.045)
				px := float32(lerp64(float64(hx), float64(sx), tk))
				py := float32(lerp64(float64(hy), float64(sy), tk))
				sz := float32(7.0 - float64(k)*0.85)
				p.Fill(ui.Rect{X: px - sz*0.5, Y: py - sz*0.5, W: sz, H: sz}, pal.ok.rgba(float32(1-float64(k)*0.15)), 1)
			}
		}
	}

	// Center mini pixel-cat hub (scaled proportionally for 1100×720).
	hubR := float32(36)
	catStep := float32(2.6)
	if r.W < 820 {
		hubR = 28
		catStep = 2.0
	}
	if wt > 0.55 && wt < 0.95 {
		hubR += 4
	}
	hubRect := ui.Rect{X: hx - hubR, Y: hy - hubR, W: hubR * 2, H: hubR * 2}
	p.Fill(hubRect, pal.glassHi, 16)
	p.Border(hubRect, pal.accent.rgba(0.70), 1.8, 16)
	catW := 15 * catStep
	catH := 11 * catStep
	for rowIdx, row := range welcomeCatHead {
		for colIdx := range len(row) {
			if row[colIdx] == '1' {
				p.Fill(ui.Rect{
					X: hx - catW*0.5 + float32(colIdx)*catStep,
					Y: hy - catH*0.5 + float32(rowIdx)*catStep,
					W: catStep * 0.78,
					H: catStep * 0.78,
				}, pal.catFg.rgba(0.95), 0.5)
			}
		}
	}
}

func drawStackCursorFX(p *ui.Painter, r ui.Rect, st *welcomeTourState, now time.Time, reduced bool, pal welcomePixelPalette) {
	t := st.stackTime(now, reduced)
	cx, cy := st.stackCursorPos(r, now, reduced)
	stackX := cx + 110
	if cx > r.X+r.W*0.58 {
		stackX = cx - 120
	}
	stackY := cy + 40

	// Crisp vector pointer cursor leading the floating 3D card stack!
	var ptr ui.Path
	ptr.MoveTo(cx, cy).
		LineTo(cx+13, cy+10).
		LineTo(cx+7.5, cy+11.2).
		LineTo(cx+10.5, cy+18).
		LineTo(cx+7.8, cy+19.2).
		LineTo(cx+4.8, cy+12.4).
		LineTo(cx, cy+16.5).
		Close()
	p.FillPath(&ptr, pal.catFg.rgba(0.98))
	p.StrokePath(&ptr, 1.3, pal.cyan.rgba(0.85))

	// Click ripple at cursor tip on every Copy (⌘C) and Paste (⌘V)!
	for _, ct := range [6]float64{0.35, 1.25, 2.15, 5.95, 6.95, 7.95} {
		if t < ct || t >= ct+0.48 {
			continue
		}
		u := (t - ct) / 0.48
		rad := float32(6 + u*22)
		col := pal.accent
		if ct > 5.0 {
			col = pal.ok
		}
		p.Border(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, col.rgba(float32((1-u)*0.85)), 1.6, rad)
	}

	// Expanding cyan ripple ring centered on the floating stack on each Shift+Right keypress.
	for _, kt := range [2]float64{3.55, 4.65} {
		if t >= kt && t < kt+0.75 {
			u := (t - kt) / 0.75
			rad := float32(28 + u*72)
			p.Border(ui.Rect{X: stackX - rad, Y: stackY - rad, W: rad * 2, H: rad * 2}, pal.cyan.rgba(float32((1-u)*0.80)), 1.8, rad)
		}
	}
}

var pluginMarketCoords = [4][2]float32{
	{0.66, 0.25},
	{0.86, 0.35},
	{0.68, 0.57},
	{0.86, 0.67},
}

func (pal welcomePixelPalette) pluginColor(idx int) welcomeRGB {
	switch idx {
	case 1:
		return pal.cyan
	case 2:
		return pal.accent
	case 3:
		return pal.ok
	default:
		return pal.purple
	}
}

// drawPluginMarketplaceFX draws curved magnetic conduits from the 4 floating Marketplace plugins
// into the Personalized Clipboard docking port, firing a luminous comet and docking shockwave.
func drawPluginMarketplaceFX(p *ui.Painter, r ui.Rect, st *welcomeTourState, now time.Time, reduced bool, pal welcomePixelPalette) {
	pt := st.pluginTime(now, reduced)
	dockX := r.X + r.W*0.41
	dockY := r.Y + r.H*0.56

	for idx, coord := range pluginMarketCoords {
		sx := r.X + coord[0]*r.W
		sy := r.Y + coord[1]*r.H
		cx := (sx+dockX)*0.5 - 12
		cy := (sy+dockY)*0.5 - 32
		active := idx == st.pluginIdx
		col := pal.pluginColor(idx)

		var tether ui.Path
		tether.MoveTo(sx, sy).QuadTo(cx, cy, dockX, dockY)
		if active {
			p.StrokePath(&tether, 2.2, col.rgba(0.68))
		} else {
			tether.Dash(0, 4, 6)
			p.StrokePath(&tether, 1.2, pal.base.rgba(0.14))
		}

		// Traveling magnetic energy comet from Marketplace satellite -> Clipboard dock.
		if active && pt < 1.15 {
			u := easeInOutCubic(clamp01(pt / 1.05))
			for k := range 7 {
				tk := clamp01(u - float64(k)*0.04)
				bx := float32(quadBezier(float64(sx), float64(cx), float64(dockX), tk))
				by := float32(quadBezier(float64(sy), float64(cy), float64(dockY), tk))
				sz := float32(8.5 - float64(k)*0.9)
				p.Fill(ui.Rect{X: bx - sz*0.5, Y: by - sz*0.5, W: sz, H: sz}, col.rgba(float32(1-float64(k)*0.13)), 1.5)
			}
		}
	}

	// Expanding shockwave ring at the Clipboard docking port on arrival.
	activeCol := pal.pluginColor(st.pluginIdx)
	p.Fill(ui.Rect{X: dockX - 5, Y: dockY - 5, W: 10, H: 10}, activeCol.rgba(0.95), 5)
	if pt >= 0.95 && pt < 1.75 {
		u := (pt - 0.95) / 0.80
		rad := float32(8 + u*34)
		p.Border(ui.Rect{X: dockX - rad, Y: dockY - rad, W: rad * 2, H: rad * 2}, activeCol.rgba(float32((1-u)*0.85)), 1.8, rad)
	}
}

// drawPrivacyTraceFX draws a borderless full-bleed X-Ray provenance trace:
//   - Upper luminous beam: VS Code (Copy) -> Dedup merge (incoming oblique pulse + ripple) -> E2EE Sync -> Terminal (Paste)
//   - Lower interception beam: 1Password pulse physically bounces off the vertical emerald Local-Shield wall into sparks!
func drawPrivacyTraceFX(p *ui.Painter, r ui.Rect, t float64, pal welcomePixelPalette) {
	yMain := r.Y + r.H*0.37
	yLocal := r.Y + r.H*0.56
	xs := [4]float32{
		r.X + r.W*0.10,
		r.X + r.W*0.36,
		r.X + r.W*0.64,
		r.X + r.W*0.90,
	}

	// Full-width subtle baseline rail.
	p.StrokePolyline([][2]float32{{xs[0], yMain}, {xs[3], yMain}}, 1.5, pal.base.rgba(0.14))

	// Animated luminous progress beam across Copy -> Dedup -> Sync -> Paste (0..4.2s).
	beamProg := easeInOutCubic(clamp01(t / 4.0))
	headX := float32(lerp64(float64(xs[0]), float64(xs[3]), beamProg))
	p.StrokePolyline([][2]float32{{xs[0], yMain}, {headX, yMain}}, 2.4, pal.accent.rgba(0.75))
	if beamProg > 0.02 && beamProg < 0.99 {
		for k := range 7 {
			px := headX - float32(k)*7
			if px < xs[0] {
				break
			}
			sz := float32(8.5 - float64(k)*0.9)
			p.Fill(ui.Rect{X: px - sz*0.5, Y: yMain - sz*0.5, W: sz, H: sz}, pal.cyan.rgba(float32(1-float64(k)*0.13)), 1)
		}
	}

	// Oblique duplicate-copy merge stream dropping into the Dedup node (t = 1.0..1.9s).
	dupTopX, dupTopY := xs[1]-44, yMain-58
	var dupPath ui.Path
	dupPath.MoveTo(dupTopX, dupTopY).QuadTo(xs[1]-10, yMain-42, xs[1], yMain).Dash(0, 4, 4)
	p.StrokePath(&dupPath, 1.4, pal.accent.rgba(0.32))
	if t >= 0.95 && t < 1.85 {
		u := easeInOutCubic((t - 0.95) / 0.90)
		dx := float32(quadBezier(float64(dupTopX), float64(xs[1]-10), float64(xs[1]), u))
		dy := float32(quadBezier(float64(dupTopY), float64(yMain-42), float64(yMain), u))
		p.Fill(ui.Rect{X: dx - 4, Y: dy - 4, W: 8, H: 8}, pal.accent.rgba(0.95), 1.5)
	}
	// Expanding pixel ripple when dedup fuses!
	if t >= 1.75 && t < 2.55 {
		u := (t - 1.75) / 0.80
		rad := float32(8 + u*26)
		p.Border(ui.Rect{X: xs[1] - rad, Y: yMain - rad, W: rad * 2, H: rad * 2}, pal.accent.rgba(float32((1-u)*0.85)), 1.6, rad)
	}

	// 4 glowing anchor nodes along the X-Ray rail (scaled for 1100×720).
	nodeCols := [4]welcomeRGB{pal.accent, pal.accent, pal.cyan, pal.ok}
	nodeTimes := [4]float64{0.0, 1.35, 2.65, 3.85}
	for i := range 4 {
		lit := t >= nodeTimes[i]
		col := nodeCols[i]
		outer := float32(12)
		if lit {
			p.Fill(ui.Rect{X: xs[i] - outer, Y: yMain - outer, W: outer * 2, H: outer * 2}, col.rgba(0.20), outer)
			p.Border(ui.Rect{X: xs[i] - outer, Y: yMain - outer, W: outer * 2, H: outer * 2}, col.rgba(0.88), 1.8, outer)
			p.Fill(ui.Rect{X: xs[i] - 4.5, Y: yMain - 4.5, W: 9, H: 9}, col.rgba(1), 2)
		} else {
			p.Fill(ui.Rect{X: xs[i] - 5, Y: yMain - 5, W: 10, H: 10}, pal.base.rgba(0.25), 2.5)
		}
	}

	// Lower sensitive track: 1Password pulse flies right -> hits emerald Local-Shield wall -> bounces into sparks!
	wallX := xs[1]
	p.StrokePolyline([][2]float32{{xs[0], yLocal}, {wallX, yLocal}}, 2.0, pal.ok.rgba(0.40))
	p.Fill(ui.Rect{X: xs[0] - 5, Y: yLocal - 5, W: 10, H: 10}, pal.ok.rgba(0.95), 2.5)
	// Crisp vertical emerald shield bar.
	p.Fill(ui.Rect{X: wallX - 3, Y: yLocal - 34, W: 6, H: 68}, pal.ok.rgba(0.92), 3)

	// Sensitive pulse cycle (repeats smoothly).
	st := math.Mod(t+1.2, 3.1)
	switch {
	case st < 1.1:
		u := easeInOutCubic(st / 1.1)
		px := float32(lerp64(float64(xs[0]), float64(wallX-6), u))
		p.Fill(ui.Rect{X: px - 4, Y: yLocal - 4, W: 8, H: 8}, pal.ok.rgba(0.95), 1.5)
	case st < 1.75:
		// Impact bounce + emerald pixel sparks!
		u := (st - 1.1) / 0.65
		for k := range 5 {
			ang := math.Pi + (float64(k)-2.0)*0.48
			dist := u * 34
			sx := wallX - 4 + float32(math.Cos(ang)*dist)
			sy := yLocal + float32(math.Sin(ang)*dist)
			sz := float32(5.5 * (1 - u*0.6))
			p.Fill(ui.Rect{X: sx - sz*0.5, Y: sy - sz*0.5, W: sz, H: sz}, pal.ok.rgba(float32(1-u)), 1)
		}
	}
}
