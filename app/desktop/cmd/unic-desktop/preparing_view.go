package main

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

// Standard density (13 DIP) square pixel matrix matching prototype/app-preparing-pixel.html.
const preparingGridStep float32 = 13

const (
	preparingGridLockup  = 3 // gap in cells between official cat head and "Unic" wordmark
	preparingProgressN   = 20
	preparingMinDuration = time.Second
)

func preparingRemaining(shownAt, now time.Time) time.Duration {
	if shownAt.IsZero() {
		return preparingMinDuration
	}
	rem := preparingMinDuration - now.Sub(shownAt)
	if rem < 0 {
		return 0
	}
	return rem
}

// Official Unic pixel cat head (15×11), matched 1:1 to app/desktop/internal/appicons/unic-logo.svg.
// Legend: '1' logo fill, 'H' inner ear cutout, 'E' 1×2 eye cutout, 'M' inverted-T nose/mouth cutout.
var preparingCatHead = []string{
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

// Bold 2-dot-stroke pixel "Unic" wordmark (29×10).
// Legend: 'W' letter dot, 'I' 2×2 live status LED dot on 'i'.
var preparingWordmark = []string{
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

type rgb3 struct {
	r, g, b uint8
}

func (c rgb3) rgba(alpha float32) s.Color {
	if alpha < 0 {
		alpha = 0
	} else if alpha > 1 {
		alpha = 1
	}
	return s.RGBA(c.r, c.g, c.b, alpha)
}

func mixRGB3(a, b rgb3, ratio float64) rgb3 {
	if ratio <= 0 {
		return a
	}
	if ratio >= 1 {
		return b
	}
	return rgb3{
		r: uint8(math.Round(float64(a.r) + (float64(b.r)-float64(a.r))*ratio)),
		g: uint8(math.Round(float64(a.g) + (float64(b.g)-float64(a.g))*ratio)),
		b: uint8(math.Round(float64(a.b) + (float64(b.b)-float64(a.b))*ratio)),
	}
}

type pixelPalette struct {
	bg        s.Color
	cutout    rgb3
	base      rgb3
	accent    rgb3
	cyan      rgb3
	catA      rgb3
	warn      rgb3
	errCol    rgb3
	trackBg   s.Color
	trackBdr  s.Color
	cellOff   s.Color
	cellHead  s.Color
	warnHead  s.Color
	baseAlpha float64
	waveScale float64
}

func preparingPalette(dark bool) pixelPalette {
	if dark {
		return pixelPalette{
			bg:        s.RGB(16, 17, 22),
			cutout:    rgb3{16, 17, 22},
			base:      rgb3{255, 255, 255},
			accent:    rgb3{59, 147, 255},
			cyan:      rgb3{56, 189, 248},
			catA:      rgb3{241, 245, 249},
			warn:      rgb3{245, 158, 11},
			errCol:    rgb3{248, 113, 113},
			trackBg:   s.RGBA(24, 25, 31, 0.80),
			trackBdr:  s.RGBA(255, 255, 255, 0.10),
			cellOff:   s.RGBA(255, 255, 255, 0.08),
			cellHead:  s.RGB(124, 196, 255),
			warnHead:  s.RGB(252, 211, 77),
			baseAlpha: 0.075,
			waveScale: 0.64,
		}
	}
	return pixelPalette{
		bg:        s.RGB(246, 247, 250),
		cutout:    rgb3{246, 247, 250},
		base:      rgb3{15, 23, 42},
		accent:    rgb3{43, 127, 255},
		cyan:      rgb3{14, 165, 233},
		catA:      rgb3{30, 41, 59},
		warn:      rgb3{217, 119, 6},
		errCol:    rgb3{220, 38, 38},
		trackBg:   s.RGBA(255, 255, 255, 0.82),
		trackBdr:  s.RGBA(15, 23, 42, 0.10),
		cellOff:   s.RGBA(15, 23, 42, 0.07),
		cellHead:  s.RGB(96, 165, 250),
		warnHead:  s.RGB(251, 191, 36),
		baseAlpha: 0.085,
		waveScale: 0.58,
	}
}

type pixelCell struct {
	rgb   rgb3
	alpha float32
	scale float32
}

type preparingViewState struct {
	originAt      time.Time
	diagBtnBounds ui.Rect
	rootBounds    ui.Rect
}

type preparingViewProps struct {
	Lang          string
	Phase         string
	Ready         bool
	Slow          bool
	ErrorMessage  string
	Starting      bool
	Exporting     bool
	StartedAt     time.Time
	ShownAt       time.Time
	ExportPulseAt time.Time
	OnRetry       func()
	OnExport      func()
	OnShare       func()
}

func (p preparingViewProps) isError() bool {
	return p.ErrorMessage != ""
}

func preparingPhaseInfo(props preparingViewProps, now time.Time) (code, desc string, progress float32) {
	if props.Slow {
		return "WAITING > 5S", "后台服务响应较慢，仍在等待连接。如长时间无响应可导出诊断日志。", 0.42
	}
	if props.Ready {
		frac := float32(1)
		if !props.ShownAt.IsZero() {
			frac = float32(now.Sub(props.ShownAt).Seconds() / preparingMinDuration.Seconds())
		}
		p := max(float32(0.84), min(float32(1), 0.72+frac*0.28))
		return "HISTORY_LOAD", "正在载入历史记录首帧…", p
	}
	elapsed := float32(0)
	if !props.StartedAt.IsZero() && now.After(props.StartedAt) {
		elapsed = float32(now.Sub(props.StartedAt).Seconds())
	}
	switch props.Phase {
	case "gui_profile":
		return "GUI_PROFILE", "正在校验本地配置与数据目录…", min(0.62, 0.40+elapsed*0.04)
	case "gui_prepare":
		return "GUI_PREPARE", "正在初始化剪贴板同步引擎…", min(0.84, 0.68+elapsed*0.04)
	case "history":
		return "HISTORY_LOAD", "正在载入历史记录首帧…", 0.94
	default:
		// Smooth asymptotic progression while waiting for tray_request.
		p := float32(0.12) + 0.24*(1-float32(math.Exp(-float64(elapsed)*0.65)))
		return "TRAY_REQUEST", "正在唤醒后台服务…", p
	}
}

func renderPreparingView(k desktopkit.Kit, st *preparingViewState, props preparingViewProps) {
	c := ui.Current()
	if st == nil {
		st = &preparingViewState{}
	}
	if st.originAt.IsZero() {
		st.originAt = time.Now()
	}

	pal := preparingPalette(k.Dark)
	root := ui.Box().Key("preparing-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))

	// Capture live pointer position on the full-screen stage for subtle magnetic hover dots.
	pointer := ui.NewSignal(ui.Point{})
	hovered := ui.NewSignal(false)
	root.OnPointerMove(func(x, y float32) { pointer.Set(ui.Point{X: x, Y: y}) }).OnHover(hovered.Set)
	size := root.Size()
	root.Draw(func(p *ui.Painter, r ui.Rect) {
		st.rootBounds = r
		drawPreparingMatrix(p, r, st, props, pal, pointer.Get(), hovered.Get())
	})

	root.Children(func() {
		// Foreground centered content column (title, description, pixel progress / retry).
		ui.Column().Key("preparing-center").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(40, 32, 32, 32), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			// Reserved space for the official pixel Cat Head + bold Unic wordmark rendered in the matrix.
			ui.Box().Key("lockup-spacer").Style(s.Width(480), s.Height(148)).AccessHidden(true)

			renderPreparingStatusBlock(k, props, pal)
		})

		// Bottom utility bar: subtle matrix telemetry (left) + Export Diagnostics button (right).
		ui.Row().Key("preparing-bottom").Style(s.Position(s.Absolute), s.Left(24), s.Right(24), s.Bottom(18), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				box := size.Get()
				cols := max(1, int(math.Ceil(float64(box.Width)/float64(preparingGridStep))))
				rows := max(1, int(math.Ceil(float64(box.Height)/float64(preparingGridStep))))
				modeTag := "60HZ"
				if c.Preferences().ReduceMotion {
					modeTag = "STATIC"
				}
				return fmt.Sprintf("MATRIX %02d×%02d · %s", cols, rows, modeTag)
			}).Key("matrix-telemetry").
				Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(k.Color("text-tertiary").Alpha(0.72))).
				AccessHidden(true)

			ui.Spacer().Key("bottom-spacer")

			if props.isError() && props.OnShare != nil {
				k.Button(i18n.Translate(props.Lang, "分享诊断报告"), desktopkit.ButtonProps{
					Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Icon: desktopkit.IconSend,
				}).Key("share-startup-report").Style(s.MarginRight(8)).OnClick(props.OnShare)
			}
			diagWrap := ui.Box().Key("diag-btn-wrap").Style(s.Radius(8))
			if props.isError() {
				diagWrap.Style(s.BorderWidth(1.5), s.BorderColor(pal.errCol.rgba(0.55))).Style(s.Background(pal.errCol.rgba(0.10)))
			}
			diagWrap.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				st.diagBtnBounds = r
			})
			diagWrap.Children(func() {
				k.Button(i18n.Translate(props.Lang, "导出诊断日志"), desktopkit.ButtonProps{
					Variant:  desktopkit.Standard,
					Size:     desktopkit.SizeSmall,
					Icon:     desktopkit.IconDownload,
					Disabled: props.Exporting,
					Busy:     props.Exporting,
				}).Key("export-startup-diagnostics").OnClick(props.OnExport)
			})
		})
	})
}

func renderPreparingStatusBlock(k desktopkit.Kit, props preparingViewProps, pal pixelPalette) {
	if props.isError() {
		k.Text(i18n.Translate(props.Lang, "无法启动应用"), desktopkit.TextProps{
			Role: desktopkit.RoleTitle,
		}).Key("err-title")
		k.Text(i18n.Translate(props.Lang, props.ErrorMessage), desktopkit.TextProps{
			Tone: desktopkit.ToneSecondary,
		}).Key("err-desc")
		ui.Box().Key("err-gap").Style(s.Height(6)).AccessHidden(true)
		k.Button(i18n.Translate(props.Lang, "重试"), desktopkit.ButtonProps{
			Variant:  desktopkit.Primary,
			Disabled: props.Starting,
		}).Key("retry-startup").OnClick(props.OnRetry)
		return
	}

	// Title row: "正在准备应用…" + crisp pixel cursor block.
	ui.Row().Key("title-row").Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		k.Text(i18n.Translate(props.Lang, "正在准备应用…"), desktopkit.TextProps{
			Role: desktopkit.RoleTitle,
		}).Key("preparing-title")
		cursorCol := pal.accent
		if props.Slow {
			cursorCol = pal.warn
		}
		ui.Box().Key("pixel-cursor").Style(s.Width(7), s.Height(14)).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
			alpha := float32(0.92)
			if p.Preferences().ReduceMotion {
				alpha = 0.70
			} else if (p.Now().UnixMilli()/450)%2 == 1 {
				alpha = 0.16
			}
			p.Fill(r, cursorCol.rgba(alpha), 1)
		})
	})

	phaseCode, phaseDesc, progress := preparingPhaseInfo(props, time.Now())
	percent := ui.NewSignal(int(math.Round(float64(progress) * 100)))
	if !ui.Current().Preferences().ReduceMotion {
		ui.OnFrame(func(frame ui.Frame) bool {
			_, _, value := preparingPhaseInfo(props, frame.Now)
			percent.Set(int(math.Round(float64(value) * 100)))
			return !props.Ready
		})
	}
	k.Text(i18n.Translate(props.Lang, phaseDesc), desktopkit.TextProps{
		Tone: desktopkit.ToneSecondary,
	}).Key("preparing-desc")

	// 20-cell pixel-segmented progress bar + monospace phase readout.
	ui.Column().Key("progress-wrap").Style(s.Width(240), s.Gap(6), s.Padding(8, 0, 0, 0)).Children(func() {
		ui.Box().Key("pixel-progress").Style(s.Width(s.Fill), s.Height(14)).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
			_, _, liveProgress := preparingPhaseInfo(props, p.Now())
			drawPixelProgressBar(p, r, liveProgress, pal, props.Slow)
		})

		ui.Row().Key("phase-row").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ledCol := pal.accent
			if props.Slow {
				ledCol = pal.warn
			}
			ui.Row().Key("phase-left").Style(s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Box().Key("phase-led").Style(s.Width(5), s.Height(5)).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, ledCol.rgba(1), 1)
				})
				ui.Text(phaseCode).Key("phase-code").Style(s.Font("monospace"), s.FontSize(11), s.TextColor(k.Color("text-tertiary")))
			})
			ui.Spacer().Key("phase-spacer")
			pct := fmt.Sprintf("%02d%%", int(math.Round(float64(progress)*100)))
			ui.Text(pct).Key("phase-pct").Style(s.Font("monospace"), s.FontSize(11), s.TextColor(k.Color("text-tertiary")))
		})
	})
}

func drawPixelProgressBar(p *ui.Painter, r ui.Rect, progress float32, pal pixelPalette, slow bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	p.Fill(r, pal.trackBg, 6)
	p.Border(r, pal.trackBdr, 6, 1)

	const pad float32 = 4
	const gap float32 = 3
	innerW := r.W - pad*2
	innerH := r.H - pad*2
	if innerW <= 0 || innerH <= 0 {
		return
	}
	cellW := (innerW - gap*float32(preparingProgressN-1)) / float32(preparingProgressN)
	litCount := int(math.Round(float64(progress) * float64(preparingProgressN)))
	litCount = max(0, min(preparingProgressN, litCount))

	litColor := pal.accent.rgba(1)
	headColor := pal.cellHead
	if slow {
		litColor = pal.warn.rgba(1)
		headColor = pal.warnHead
	}

	for i := range preparingProgressN {
		cx := r.X + pad + float32(i)*(cellW+gap)
		col := pal.cellOff
		if i < litCount {
			col = litColor
			if i == litCount-1 {
				col = headColor
			}
		}
		p.Fill(ui.Rect{X: cx, Y: r.Y + pad, W: cellW, H: innerH}, col, 1)
	}
}

func drawPreparingMatrix(p *ui.Painter, r ui.Rect, st *preparingViewState, props preparingViewProps, pal pixelPalette, pointer ui.Point, hovered bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}

	// Solid background canvas.
	p.Fill(r, pal.bg, 0)

	reduceMotion := p.Preferences().ReduceMotion
	t := 0.0
	if !reduceMotion {
		t = p.Now().Sub(st.originAt).Seconds()
	}

	step := preparingGridStep
	cols := int(math.Ceil(float64(r.W) / float64(step)))
	rows := int(math.Ceil(float64(r.H) / float64(step)))
	if cols <= 0 || rows <= 0 {
		return
	}

	offsetX := r.X + (r.W-float32(cols-1)*step)*0.5
	offsetY := r.Y + (r.H-float32(rows-1)*step)*0.5

	sceneCenterCol := cols / 2
	sceneCenterRow := int(math.Floor((float64(r.H)*0.5 - 64.0) / float64(step)))

	primaryRGB := pal.accent
	if props.isError() {
		primaryRGB = pal.errCol
	} else if props.Slow {
		primaryRGB = pal.warn
	}

	// Build foreground pixel lookup map for Cat Head + bold Unic wordmark (+ error arrow).
	scenePixels := make(map[int]pixelCell, 512)
	stampLockupPixels(scenePixels, cols, rows, sceneCenterCol, sceneCenterRow, pal, props, t, reduceMotion)
	if props.isError() {
		stampErrorArrowPixels(scenePixels, cols, rows, offsetX, offsetY, st.diagBtnBounds, pal, t, reduceMotion)
	}

	// Export diagnostics downward sweep wave (active for ~1.1s after export starts).
	exportPulse := 0.0
	if !reduceMotion && !props.ExportPulseAt.IsZero() {
		age := p.Now().Sub(props.ExportPulseAt).Seconds()
		if age >= 0 && age < 1.1 {
			exportPulse = 1.0 - age/1.1
		}
	}

	baseDotSize := max(float32(2), step*0.28)
	maxDim := float64(max(cols, rows))

	for row := range rows {
		py := offsetY + float32(row)*step
		dr := float64(row - sceneCenterRow)

		for col := range cols {
			px := offsetX + float32(col)*step

			if sp, ok := scenePixels[row*1000+col]; ok {
				drawSquareDot(p, px, py, min(step-2, baseDotSize*sp.scale), sp.rgb.rgba(sp.alpha))
				continue
			}

			dist := math.Hypot(float64(col-sceneCenterCol), dr)
			energy, secondaryMix := backgroundDotEnergy(col, row, rows, dist, maxDim, props, t, exportPulse, reduceMotion)
			energy = applyHoverBoost(energy, px, py, pointer, hovered)
			drawBackgroundDot(p, px, py, baseDotSize, energy, secondaryMix, primaryRGB, pal, props)
		}
	}

	if !reduceMotion {
		p.AnimationFrame()
	}
}

func applyHoverBoost(energy float64, px, py float32, pointer ui.Point, hovered bool) float64 {
	if !hovered {
		return energy
	}
	if md := math.Hypot(float64(px-pointer.X), float64(py-pointer.Y)); md < 96 {
		d := 1 - md/96
		return min(1, energy+d*d*0.55)
	}
	return energy
}

func drawBackgroundDot(p *ui.Painter, px, py, baseDotSize float32, energy, secondaryMix float64, primaryRGB rgb3, pal pixelPalette, props preparingViewProps) {
	if energy > 0.14 {
		colRGB := primaryRGB
		if secondaryMix > 0.35 && !props.Slow && !props.isError() {
			colRGB = pal.cyan
		}
		alpha := float32(min(0.84, pal.baseAlpha+energy*pal.waveScale))
		drawSquareDot(p, px, py, baseDotSize*float32(1+energy*0.65), colRGB.rgba(alpha))
		return
	}
	alpha := float32(pal.baseAlpha + energy*0.18)
	drawSquareDot(p, px, py, baseDotSize, pal.base.rgba(alpha))
}

func drawSquareDot(p *ui.Painter, cx, cy, sz float32, col s.Color) {
	half := sz * 0.5
	p.Fill(ui.Rect{X: cx - half, Y: cy - half, W: sz, H: sz}, col, 0)
}

func backgroundDotEnergy(col, row, rows int, dist, maxDim float64, props preparingViewProps, t, exportPulse float64, reduceMotion bool) (energy, secondaryMix float64) {
	if props.isError() {
		d := dist - 16
		faultBand := math.Exp(-(d * d) / 18)
		scan := 0.0
		if !reduceMotion {
			scan = max(0, math.Sin(t*1.4-dist*0.35)) * 0.14
		}
		energy = faultBand*0.22 + scan*0.18
	} else {
		speed := 3.8
		if props.Slow {
			speed = 2.2
		}
		wave1 := math.Sin(dist*0.36 - t*speed)
		wave2 := math.Sin(dist*0.17 - t*(speed*0.55) + 1.2)
		pulse := max(0, wave1*0.65+wave2*0.35)
		falloff := max(0.16, 1-dist/(maxDim*0.72))
		sparkle := 0.0
		if pixelHash2(col, row) > 0.94 {
			sparkle = 0.22 + 0.22*math.Sin(t*3+float64(col+row))
		}
		energy = pulse*pulse*falloff*0.68 + sparkle
		secondaryMix = max(0, math.Sin(dist*0.26-t*2.0)) * 0.4
	}

	if exportPulse > 0 {
		d := float64(row) - (1-exportPulse)*float64(rows)
		band := math.Exp(-(d * d) / 10)
		energy = min(1, energy+band*0.75)
		secondaryMix = max(secondaryMix, band)
	}
	return energy, secondaryMix
}

func rippleBoostAt(gc, gr, centerCol, centerRow int, props preparingViewProps, t float64, reduceMotion bool) float64 {
	if reduceMotion || props.isError() {
		return 0
	}
	dist := math.Hypot(float64(gc-centerCol), float64(gr-centerRow))
	speed := 3.8
	if props.Slow {
		speed = 2.2
	}
	wave1 := math.Sin(dist*0.36 - t*speed)
	wave2 := math.Sin(dist*0.17 - t*(speed*0.55) + 1.2)
	pulse := max(0, wave1*0.65+wave2*0.35)
	return pulse * pulse
}

func stampLockupPixels(dst map[int]pixelCell, cols, rows, centerCol, centerRow int, pal pixelPalette, props preparingViewProps, t float64, reduceMotion bool) {
	catW := len(preparingCatHead[0])
	catH := len(preparingCatHead)
	wordW := len(preparingWordmark[0])
	wordH := len(preparingWordmark)
	totalW := catW + preparingGridLockup + wordW
	lockupH := max(catH, wordH)

	startCol := centerCol - totalW/2
	startRow := centerRow - lockupH/2
	catStartRow := startRow + (lockupH-catH)/2
	wordStartRow := startRow + (lockupH-wordH)/2
	wordStartCol := startCol + catW + preparingGridLockup

	stampCatHeadPixels(dst, cols, rows, startCol, catStartRow, centerCol, centerRow, pal, props, t, reduceMotion)
	stampWordmarkPixels(dst, cols, rows, wordStartCol, wordStartRow, centerCol, centerRow, pal, props, t, reduceMotion)
}

func stampCatHeadPixels(dst map[int]pixelCell, cols, rows, startCol, startRow, centerCol, centerRow int, pal pixelPalette, props preparingViewProps, t float64, reduceMotion bool) {
	isBlinking := !reduceMotion && !props.isError() && math.Mod(t, 3.6) > 3.44
	catBodyRGB := pal.catA
	if props.isError() {
		catBodyRGB = pal.base
	}
	highlightRGB := pal.cyan
	if props.Slow {
		highlightRGB = pal.warn
	}

	for sr, line := range preparingCatHead {
		for sc := range len(line) {
			ch := line[sc]
			if ch == '.' {
				continue
			}
			gc, gr := startCol+sc, startRow+sr
			if gc < 0 || gc >= cols || gr < 0 || gr >= rows {
				continue
			}
			boost := rippleBoostAt(gc, gr, centerCol, centerRow, props, t, reduceMotion)
			dst[gr*1000+gc] = catHeadPixelCell(ch, sr, isBlinking, props, pal, catBodyRGB, highlightRGB, boost, t, reduceMotion)
		}
	}
}

func catHeadPixelCell(ch byte, sr int, isBlinking bool, props preparingViewProps, pal pixelPalette, catBodyRGB, highlightRGB rgb3, boost, t float64, reduceMotion bool) pixelCell {
	switch ch {
	case 'E':
		if isBlinking && sr == 6 {
			return pixelCell{rgb: catBodyRGB, alpha: 0.94, scale: 1.92}
		}
		if props.isError() {
			errPulse := float32(1.0)
			if !reduceMotion {
				errPulse = float32(0.65 + 0.35*math.Sin(t*5))
			}
			return pixelCell{rgb: pal.errCol, alpha: errPulse, scale: 1.92}
		}
		return pixelCell{rgb: pal.cutout, alpha: 0.96, scale: 1.65}
	case 'H', 'M':
		return pixelCell{rgb: pal.cutout, alpha: 0.96, scale: 1.65}
	default:
		if props.isError() {
			return pixelCell{rgb: catBodyRGB, alpha: 0.52, scale: 1.88}
		}
		rgb := mixRGB3(catBodyRGB, highlightRGB, boost*0.85)
		alpha := float32(min(1, 0.82+boost*0.18))
		return pixelCell{rgb: rgb, alpha: alpha, scale: float32(1.88 + boost*0.28)}
	}
}

func stampWordmarkPixels(dst map[int]pixelCell, cols, rows, startCol, startRow, centerCol, centerRow int, pal pixelPalette, props preparingViewProps, t float64, reduceMotion bool) {
	bodyRGB := pal.catA
	highlightRGB := pal.cyan
	primaryRGB := pal.accent
	if props.isError() {
		bodyRGB = pal.base
		primaryRGB = pal.errCol
	} else if props.Slow {
		highlightRGB = pal.warn
		primaryRGB = pal.warn
	}

	for wr, line := range preparingWordmark {
		for wc := range len(line) {
			ch := line[wc]
			if ch == '.' {
				continue
			}
			gc, gr := startCol+wc, startRow+wr
			if gc < 0 || gc >= cols || gr < 0 || gr >= rows {
				continue
			}
			boost := rippleBoostAt(gc, gr, centerCol, centerRow, props, t, reduceMotion)
			if ch == 'I' {
				ledPulse := float32(1.0)
				if !reduceMotion {
					rate := 5.2
					if props.Slow {
						rate = 2.8
					}
					ledPulse = float32(0.72 + 0.28*math.Sin(t*rate))
				}
				dst[gr*1000+gc] = pixelCell{rgb: primaryRGB, alpha: ledPulse, scale: float32(2.05 + boost*0.18)}
				continue
			}
			if props.isError() {
				dst[gr*1000+gc] = pixelCell{rgb: bodyRGB, alpha: 0.55, scale: 1.88}
				continue
			}
			rgb := mixRGB3(bodyRGB, highlightRGB, boost*0.85)
			alpha := float32(min(1, 0.82+boost*0.18))
			dst[gr*1000+gc] = pixelCell{rgb: rgb, alpha: alpha, scale: float32(1.88 + boost*0.28)}
		}
	}
}

func stampErrorArrowPixels(dst map[int]pixelCell, cols, rows int, offsetX, offsetY float32, diagBtn ui.Rect, pal pixelPalette, t float64, reduceMotion bool) {
	if diagBtn.W <= 0 || diagBtn.H <= 0 {
		return
	}
	step := preparingGridStep
	baseTipCol := int(math.Round(float64(diagBtn.X-offsetX)/float64(step))) - 2
	baseTipRow := int(math.Round(float64(diagBtn.Y-offsetY)/float64(step))) - 1

	nudge := 0
	if !reduceMotion && math.Sin(t*4.6) > 0.25 {
		nudge = 1
	}
	tipC := min(cols-2, baseTipCol+nudge)
	tipR := min(rows-2, baseTipRow+nudge)

	waveHead := 0.0
	if !reduceMotion {
		waveHead = math.Mod(t*10, 14)
	}

	put := func(c, r int, alpha, scale float32) {
		if c >= 0 && c < cols && r >= 0 && r < rows {
			dst[r*1000+c] = pixelCell{rgb: pal.errCol, alpha: alpha, scale: scale}
		}
	}

	// Trailing cascading chevrons (↘) guiding attention to the Export Diagnostics button.
	for _, offset := range []int{6, 10} {
		cc := baseTipCol - offset
		cr := baseTipRow - offset
		chevAlpha := 0.42
		if !reduceMotion {
			distFromWave := math.Abs(float64(12-offset) - waveHead)
			chevAlpha = max(0.22, 0.85-distFromWave*0.16)
		}
		chevScale := float32(1.45 + chevAlpha*0.45)
		put(cc, cr, float32(chevAlpha), chevScale)
		put(cc-1, cr, float32(chevAlpha*0.85), chevScale*0.92)
		put(cc, cr-1, float32(chevAlpha*0.85), chevScale*0.92)
	}

	// Marching 5-cell diagonal shaft.
	for k := 1; k <= 5; k++ {
		sc := tipC - k
		sr := tipR - k
		pulse := 0.80
		if !reduceMotion {
			pulse = max(0.42, 1-math.Abs(float64(10-k)-waveHead)*0.14)
		}
		put(sc, sr, float32(pulse), float32(1.78+pulse*0.2))
	}

	// Crisp ↘ pixel arrowhead.
	headAlpha := float32(0.96)
	if !reduceMotion {
		headAlpha = float32(0.82 + 0.18*math.Sin(t*6.5))
	}
	headCoords := [][2]int{
		{0, 0},
		{-1, 0}, {-2, 0}, {-3, 0},
		{0, -1}, {0, -2}, {0, -3},
		{-1, -1},
	}
	for _, pt := range headCoords {
		put(tipC+pt[0], tipR+pt[1], headAlpha, 2.02)
	}
}

func pixelHash2(x, y int) float64 {
	n := math.Sin(float64(x)*127.1+float64(y)*311.7) * 43758.5453
	return n - math.Floor(n)
}
