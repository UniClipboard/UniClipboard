package setupui

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

type journeyStepState int

const (
	stepPending journeyStepState = iota
	stepCurrent
	stepDone
	stepWarning
	stepError
)

type journeyStep struct {
	name  string
	state journeyStepState
}

type migVisualState struct {
	originAt time.Time
	stageAt  time.Time
	lastStg  string
}

func renderMigration(k desktopkit.Kit, read func() Model, fields *Fields, a Actions, tr func(string) string, compact bool, topBand float32, st *migVisualState) {
	c := ui.Current()
	p := paletteFor(k)
	pal := welcomePalette(k.Dark)

	root := ui.Box().Key("mig-pixel-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip))
	var pointer ui.Point
	var hovered bool
	root.OnPointerMove(func(x, y float32) {
		pointer, hovered = ui.Point{X: x, Y: y}, true
		root.Repaint()
	}).OnHover(func(in bool) {
		hovered = in
		root.Repaint()
	})
	stage := func() string { return read().Stage }
	ui.Watch(stage, func(next, _ string) {
		now := c.Now()
		if st.originAt.IsZero() {
			st.originAt = now
		}
		if st.lastStg != next {
			st.lastStg, st.stageAt = next, now
		}
		root.Repaint()
	})
	root.Draw(func(pt *ui.Painter, rc ui.Rect) {
		m := read()
		drawMigrationMatrix(pt, rc, st, m, pal, pointer, hovered)
		if !pt.Preferences().ReduceMotion {
			switch m.Stage {
			case "credentials", "import", "verify", "stopping":
				pt.RepaintNext()
			}
		}
	})

	root.Children(func() {
		dragH := max(topBand, float32(40))
		drag := ui.Row().Key("mig-top-band").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(dragH))
		if topBand > 0 {
			drag.DragWindow()
		}

		topPad := max(topBand+12, float32(48))
		type presentation struct {
			stage, source, message string
			detecting, entering    bool
			report                 desktopmodel.MigrationReport
			stopStage              string
		}
		ui.DynamicOn(func() presentation {
			m := read()
			stopStage := ""
			if m.Stage == "stopping" {
				stopStage = m.Progress.Stage
			}
			return presentation{m.Stage, m.Source, m.Error, m.Detecting, m.Entering, m.Report, stopStage}
		}, func(v presentation) {
			m := Model{
				Stage: v.stage, Source: v.source, Error: v.message, Detecting: v.detecting, Entering: v.entering,
				Report: v.report, Progress: desktopmodel.MigrationProgress{Stage: v.stopStage},
			}
			steps := journeyStepsFor(m, tr)
			if compact {
				renderMigrationCompact(k, p, pal, m, fields, a, steps, tr, topPad, read)
			} else {
				renderMigrationSplit(k, p, pal, m, fields, a, steps, tr, topPad, read)
			}
		})
	})
}

func renderMigrationSplit(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, steps []journeyStep, tr func(string) string, topPad float32, read func() Model) {
	ui.Row().Key("mig-split").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		renderMigLeftRail(k, p, pal, m, steps, tr, topPad)

		ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(pal.border), style.NoShrink(true)).AccessHidden(true)
		renderMigStatusPane(k, p, pal, m, fields, a, tr, false, topPad, read)
	})
}

func renderMigrationCompact(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, steps []journeyStep, tr func(string) string, topPad float32, read func() Model) {
	ui.Column().Key("mig-compact").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		renderMigCompactRail(p, pal, m, steps, topPad)

		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.border), style.NoShrink(true)).AccessHidden(true)
		renderMigStatusPane(k, p, pal, m, fields, a, tr, true, 16, read)
	})
}

func renderMigLeftRail(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, steps []journeyStep, tr func(string) string, topPad float32) {
	accent := migrationAccent(m, pal)
	railBg := pal.glass

	ui.Column().Key("mig-left-rail").Style(style.Width(272), style.Height(style.Fill), style.NoShrink(true), style.Padding(topPad, 24, 24, 24), style.Background(railBg), style.Gap(24)).Children(func() {
		// Sidebar title header.
		ui.Column().Key("mig-rail-head").Style(style.Gap(8)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(7)).Children(func() {

				ui.Box().Style(style.Width(5), style.Height(13), style.Radius(1), style.Background(accent.rgba(1))).AccessHidden(true)

				ui.Text("V1 → V2 · MIGRATION").Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(accent.rgba(0.95)))
			})

			k.Text(tr("从 v1 迁移历史"), desktopkit.TextProps{Role: desktopkit.RoleTitle}).Key("mig-rail-title").
				Style(style.FontSize(20)).Style(style.TextColor(k.Color("text-primary")))
		})

		// Vertical step list with pixel connector lines.
		ui.Column().Key("mig-rail-steps").Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
			for i, s := range steps {
				renderMigRailStep(p, pal, accent, s, i, i == len(steps)-1, tr)
			}
		})

		ui.Spacer()

		// Subtle offline safety footer in rail.

		ui.Row().Key("mig-rail-note").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.glassHi), style.BorderWidth(1), style.BorderColor(pal.border), style.Align(style.Center), style.Gap(8)).Children(func() {

			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(1.5), style.Background(pal.ok.rgba(0.90))).AccessHidden(true)

			ui.Text(tr("迁移期间不会捕获剪贴板，也不会同步")).Style(style.FontSize(11), style.TextColor(p.textMuted))
		})
	})
}

func renderMigRailStep(p setupColors, pal welcomePixelPalette, accent welcomeRGB, s journeyStep, idx int, last bool, tr func(string) string) {
	badgeBg, badgeBdr, badgeFg, titleFg, statusLabel := migStepAppearance(p, pal, accent, s.state, idx, tr)
	rowBg := style.RGBA(0, 0, 0, 0)
	rowBdr := style.RGBA(0, 0, 0, 0)
	if s.state == stepCurrent || s.state == stepWarning || s.state == stepError {
		rowBg = pal.glassHi
		rowBdr = badgeBdr
	}

	ui.Column().Key(fmt.Sprintf("rail-step-%d", idx)).Style(style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(9), style.Background(rowBg), style.BorderWidth(1), style.BorderColor(rowBdr), style.Align(style.Center), style.Gap(12)).Children(func() {

			ui.Box().Style(style.Width(24), style.Height(24), style.Radius(6), style.Background(badgeBg), style.BorderWidth(1), style.BorderColor(badgeBdr), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {

				ui.Text(migStepGlyph(s.state, idx)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(badgeFg)).AccessHidden(true)
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {

				ui.Text(s.name).Style(style.FontSize(13), style.TextColor(titleFg), style.SingleLine(true))

				ui.Text(statusLabel).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(badgeFg), style.SingleLine(true))
			})
		})
		if !last {
			lineCol := pal.border
			if s.state == stepDone {
				lineCol = pal.ok.rgba(0.55)
			}
			ui.Row().Style(style.Height(14), style.Padding(0, 0, 0, 23)).Children(func() {

				ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Background(lineCol)).AccessHidden(true)
			})
		}
	})
}

func renderMigCompactRail(p setupColors, pal welcomePixelPalette, m Model, steps []journeyStep, topPad float32) {
	accent := migrationAccent(m, pal)

	ui.Row().Key("mig-compact-rail").Style(style.Width(style.Fill), style.Padding(topPad, 18, 12, 18), style.Background(pal.glass), style.Gap(6), style.Align(style.Center)).Children(func() {
		for i, s := range steps {
			bg, bdr, fg := pal.glassHi, pal.border, p.textMuted
			switch s.state {
			case stepCurrent:
				bg, bdr, fg = accent.rgba(0.16), accent.rgba(0.45), accent.rgba(1)
			case stepDone:
				bg, bdr, fg = pal.ok.rgba(0.14), pal.ok.rgba(0.40), pal.ok.rgba(0.95)
			case stepWarning:
				bg, bdr, fg = pal.warn.rgba(0.16), pal.warn.rgba(0.45), pal.warn.rgba(0.98)
			case stepError:
				bg, bdr, fg = p.errBg, p.errEdge, p.errFg
			}

			ui.Row().Key(fmt.Sprintf("cstep-%d", i)).Style(style.Grow(1), style.Height(28), style.Padding(0, 8, 0, 8), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(bdr), style.Align(style.Center), style.Justify(style.Center), style.Gap(5)).Children(func() {

				ui.Box().Style(style.Width(5), style.Height(5), style.Radius(1), style.Background(fg)).AccessHidden(true)

				ui.Text(s.name).Style(style.FontSize(11), style.TextColor(fg), style.SingleLine(true))
			})
		}
	})
}

func migStepGlyph(state journeyStepState, idx int) string {
	switch state {
	case stepDone:
		return "✓"
	case stepWarning, stepError:
		return "!"
	default:
		return fmt.Sprintf("0%d", idx+1)
	}
}

func migStepAppearance(p setupColors, pal welcomePixelPalette, accent welcomeRGB, state journeyStepState, _ int, tr func(string) string) (bg, bdr, fg, titleFg style.Color, status string) {
	switch state {
	case stepDone:
		return pal.ok.rgba(0.16), pal.ok.rgba(0.42), pal.ok.rgba(0.95), pal.catFg.rgba(0.90), tr("已完成")
	case stepCurrent:
		return accent.rgba(0.18), accent.rgba(0.50), accent.rgba(1), pal.catFg.rgba(0.98), tr("进行中")
	case stepWarning:
		return pal.warn.rgba(0.18), pal.warn.rgba(0.50), pal.warn.rgba(0.98), pal.catFg.rgba(0.96), tr("需要处理")
	case stepError:
		return p.errBg, p.errEdge, p.errFg, pal.catFg.rgba(0.96), tr("需要处理")
	default:
		return pal.glass, pal.border, p.textMuted, p.textMuted, tr("待开始")
	}
}

func renderMigStatusPane(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, tr func(string) string, compact bool, topPad float32, read func() Model) {
	padX, padBot := float32(44), float32(28)
	if compact {
		padX, padBot = 20, 20
	}
	accent := migrationAccent(m, pal)
	title := migrationStatusTitle(m, tr)

	ui.Column().Key("mig-status-pane").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Padding(topPad, padX, padBot, padX), style.Gap(20)).Children(func() {
		// Current status header.
		ui.Column().Key("mig-status-head").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {

				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(1.5), style.Background(accent.rgba(1))).AccessHidden(true)

				ui.Text(migrationStageBadge(m.Stage)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(accent.rgba(0.95)))
			})

			k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleTitle}).Key("mig-status-title").
				Style(style.FontSize(26)).Style(style.TextColor(k.Color("text-primary")))
		})

		// Current status body.
		ui.Column().Key("mig-status-body").Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Gap(18)).Children(func() {
			switch m.Stage {
			case "confirm", "invalid", "conflict":
				renderMigConfirmBody(k, p, pal, m, a, tr, compact)
			case "password":
				renderMigPasswordBody(k, p, pal, m, fields, a, tr)
			case "credentials", "import", "verify", "stopping":
				renderMigProgressBody(k, p, pal, m, tr, func() desktopmodel.MigrationProgress { return read().Progress })
			default:
				renderMigReportBody(k, p, pal, m, tr, compact)
			}
		})

		// Direct status action bar (no wizard pagination).

		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.border), style.NoShrink(true)).AccessHidden(true)
		ui.Row().Key("mig-action-bar").Style(style.Width(style.Fill), style.Padding(2, 0, 0, 0), style.Align(style.Center), style.Gap(10)).Children(func() {
			renderMigActionsLeft(k, p, m, a, tr)
			ui.Spacer()
			renderMigActionsRight(k, m, fields, a, tr)
		})
	})
}

func migrationStageBadge(stage string) string {
	switch stage {
	case "confirm":
		return "STATUS · READY"
	case "invalid":
		return "STATUS · INVALID_DIR"
	case "conflict":
		return "STATUS · TARGET_BUSY"
	case "credentials":
		return "STATUS · CREDENTIALS"
	case "password":
		return "STATUS · PASSPHRASE"
	case "import":
		return "STATUS · IMPORTING"
	case "verify":
		return "STATUS · VERIFYING"
	case "stopping":
		return "STATUS · STOPPING"
	case "complete":
		return "STATUS · COMPLETE"
	case "partial":
		return "STATUS · PARTIAL"
	case "cancelled":
		return "STATUS · CANCELLED"
	default:
		return "STATUS · FAILED"
	}
}

func migrationStatusTitle(m Model, tr func(string) string) string {
	switch m.Stage {
	case "confirm":
		return tr("确认目录与范围")
	case "invalid":
		return tr("目录不受支持")
	case "conflict":
		return tr("目标目录被占用")
	case "credentials":
		return tr("正在读取系统凭据")
	case "password":
		return tr("输入 v1 口令")
	case "import":
		return tr("正在导入历史")
	case "verify":
		return tr("正在重开校验")
	case "stopping":
		return tr("正在安全停止…")
	case "complete":
		return tr("迁移完成")
	case "partial":
		return tr("部分记录未完成")
	case "cancelled":
		return tr("迁移已停止")
	default:
		return tr("迁移未完成")
	}
}

func migrationAccent(m Model, pal welcomePixelPalette) welcomeRGB {
	switch m.Stage {
	case "complete":
		return pal.ok
	case "password", "stopping", "partial", "cancelled":
		return pal.warn
	case "invalid", "conflict", "failed":
		return welcomeRGB{248, 113, 113}
	case "verify":
		return pal.cyan
	default:
		return pal.accent
	}
}

type migMatrixEnv struct {
	ox, oy    float32
	cx, cy    float64
	elapsed   float64
	stageAge  float64
	accent    welcomeRGB
	streaming bool
	pointer   ui.Point
	hovered   bool
	pal       welcomePixelPalette
}

func (e *migMatrixEnv) evalCell(row, col int) (welcomeRGB, float64, float32) {
	wave := 0.5 + 0.5*math.Sin(float64(col)*0.14+float64(row)*0.10-e.elapsed*1.05)
	rgb, alpha, sz := e.pal.base, e.pal.baseAlpha, float32(2.8)
	if wave > 0.78 {
		alpha += (wave - 0.78) * 0.20
	}
	if e.stageAge >= 0 && e.stageAge < 1.0 {
		dist := math.Hypot(float64(col)-e.cx, float64(row)-e.cy)
		if ring := math.Abs(dist - e.stageAge*48); ring < 3.8 {
			k := (1 - ring/3.8) * (1 - e.stageAge/1.0)
			rgb = e.accent
			alpha = max(alpha, 0.14+k*0.50)
			sz = max(sz, float32(3.0+k*2.0))
		}
	}
	if e.streaming {
		if band := math.Abs(float64(row) - e.cy); band < 4.5 {
			if flow := 0.5 + 0.5*math.Sin(float64(col)*0.32-e.elapsed*6.2); flow > 0.62 {
				rgb = e.accent
				alpha = max(alpha, (1-band/4.5)*(flow-0.62)*0.75)
				sz = max(sz, 3.8)
			}
		}
	}
	if e.hovered {
		dp := math.Hypot(float64(e.ox+float32(col)*welcomeGridStep-e.pointer.X), float64(e.oy+float32(row)*welcomeGridStep-e.pointer.Y))
		if dp < 54 {
			k := 1 - dp/54
			rgb = e.accent
			alpha = max(alpha, 0.12+k*0.20)
			sz = max(sz, float32(3.0+k*1.0))
		}
	}
	return rgb, alpha, sz
}

func drawMigrationMatrix(p *ui.Painter, r ui.Rect, st *migVisualState, m Model, pal welcomePixelPalette, pointer ui.Point, hovered bool) {
	p.Fill(r, pal.bg, 0)
	if r.W <= 0 || r.H <= 0 {
		return
	}

	reduced := p.Preferences().ReduceMotion
	now := p.Now()
	elapsed, stageAge := 1.2, 99.0
	if !reduced && !st.originAt.IsZero() {
		elapsed = now.Sub(st.originAt).Seconds()
	}
	if !reduced && !st.stageAt.IsZero() {
		stageAge = now.Sub(st.stageAt).Seconds()
	}

	cols := int(math.Ceil(float64(r.W) / float64(welcomeGridStep)))
	rows := int(math.Ceil(float64(r.H) / float64(welcomeGridStep)))
	ox := r.X + (r.W-float32(cols)*welcomeGridStep)*0.5
	oy := r.Y + (r.H-float32(rows)*welcomeGridStep)*0.5
	env := migMatrixEnv{
		ox: ox, oy: oy, cx: float64(cols) * 0.62, cy: float64(rows) * 0.5,
		elapsed: elapsed, stageAge: stageAge, accent: migrationAccent(m, pal),
		streaming: m.Stage == "import" || m.Stage == "verify" || m.Stage == "credentials",
		pointer:   pointer, hovered: hovered, pal: pal,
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

func journeyStepsFor(m Model, tr func(string) string) []journeyStep {
	d := []journeyStep{
		{name: tr("确认目录与范围")},
		{name: tr("解锁旧数据")},
		{name: tr("导入历史")},
		{name: tr("重开校验")},
	}
	switch m.Stage {
	case "confirm":
		d[0].state = stepCurrent
	case "invalid", "conflict":
		d[0].state = stepError
	case "credentials":
		d[0].state, d[1].state = stepDone, stepCurrent
	case "password":
		d[0].state, d[1].state = stepDone, stepWarning
	case "import":
		d[0].state, d[1].state, d[2].state = stepDone, stepDone, stepCurrent
	case "verify":
		d[0].state, d[1].state, d[2].state, d[3].state = stepDone, stepDone, stepDone, stepCurrent
	case "stopping":
		d[0].state, d[1].state = stepDone, stepDone
		if m.Progress.Stage == "verify" {
			d[2].state, d[3].state = stepDone, stepWarning
		} else {
			d[2].state = stepWarning
		}
	case "complete":
		d[0].state, d[1].state, d[2].state, d[3].state = stepDone, stepDone, stepDone, stepDone
	case "partial":
		d[0].state, d[1].state, d[2].state, d[3].state = stepDone, stepDone, stepWarning, stepWarning
	case "cancelled":
		d[0].state, d[1].state, d[2].state = stepDone, stepDone, stepWarning
	case "failed":
		d[0].state, d[1].state, d[2].state = stepDone, stepDone, stepError
	}
	return d
}

func renderMigConfirmBody(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, a Actions, tr func(string) string, compact bool) {
	if m.Error != "" {

		renderMigAlert(p, tr(m.Error))
	}

	srcPath := m.Source
	if srcPath == "" {
		srcPath = tr("未选择目录")
	}

	ui.Row().Key("mig-source-strip").Style(style.Width(style.Fill), style.Padding(14, 18), style.Radius(11), style.Background(pal.glassHi), style.BorderWidth(1.2), style.BorderColor(pal.borderHi), style.Align(style.Center), style.Gap(12)).Children(func() {

		ui.Box().Style(style.Width(8), style.Height(8), style.Radius(2), style.Background(pal.accent.rgba(0.95))).AccessHidden(true)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {

			ui.Text(tr("v1 数据目录")).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.textMuted))

			ui.Text(srcPath).Key("mig-source-path").Style(style.Font("monospace"), style.FontSize(13), style.TextColor(pal.catFg.rgba(0.96)), style.SingleLine(true))
		})
		actionButton(k, "pick-dir", tr("选择其他目录"), desktopkit.Standard, desktopkit.SizeSmall, m.Detecting || m.Entering, false, a.Pick)
	})

	scopeGap := float32(22)
	if compact {
		scopeGap = 12
	}
	ui.Column().Key("mig-scope-col").Style(style.Width(style.Fill), style.Gap(scopeGap)).Children(func() {
		ui.Column().Key("scope-in").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {

			ui.Text("INCLUDE · "+tr("将导入")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.ok.rgba(0.95)))
			ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
				for _, lbl := range []string{tr("历史记录"), tr("收藏"), tr("兼容的设置")} {

					renderMigScopePill(pal, pal.ok, lbl)
				}
			})
		})
		ui.Column().Key("scope-out").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {

			ui.Text("EXCLUDE · "+tr("不迁移")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.textMuted))
			ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
				for _, lbl := range []string{tr("设备身份"), tr("其他设备需升级到 v2 后重新配对")} {

					renderMigScopePill(pal, pal.base, lbl)
				}
			})
		})
	})
}

func renderMigScopePill(pal welcomePixelPalette, col welcomeRGB, label string) {

	ui.Row().Style(style.Height(32), style.Padding(0, 12, 0, 12), style.Radius(8), style.Background(pal.glass), style.BorderWidth(1), style.BorderColor(col.rgba(0.32)), style.Align(style.Center), style.Gap(7)).Children(func() {

		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(1.5), style.Background(col.rgba(0.90))).AccessHidden(true)

		ui.Text(label).Style(style.FontSize(12.5), style.TextColor(pal.catFg.rgba(0.94)), style.NoWrap(true))
	})
}

func renderMigPasswordBody(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, tr func(string) string) {
	ui.Column().Key("mig-pass-wrap").Style(style.Width(style.Fill), style.MaxWidth(520), style.Gap(14)).Children(func() {
		if m.Error != "" {

			renderMigAlert(p, tr(m.Error))
		}

		ui.Column().Key("pass-card").Style(style.Width(style.Fill), style.Padding(18, 20), style.Radius(12), style.Background(pal.glassHi), style.BorderWidth(1.2), style.BorderColor(pal.warn.rgba(0.50)), style.Gap(12)).Children(func() {

			ui.Text("PASSPHRASE · "+tr("输入 v1 加密口令")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.warn.rgba(0.98)))

			field := k.FormField(desktopkit.FormFieldProps{
				Label:  tr("v1 口令"),
				Value:  fields.editor,
				OnEdit: func(text string) { fields.Passphrase = text },
				OnSubmit: func() {
					if fields.Passphrase != "" && !m.Entering && a.Unlock != nil {
						a.Unlock()
					}
				},
				Password:   true,
				RevealShow: tr("显示口令"),
				RevealHide: tr("隐藏口令"),
				AutoFocus:  true,
			})
			field.Element.Style(style.Width(style.Fill))
			if field.Submitted && fields.Passphrase != "" && !m.Entering && a.Unlock != nil {
				a.Unlock()
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				actionButton(k, "retry-cred", tr("重试系统凭据"), desktopkit.Link, desktopkit.SizeSmall, m.Entering, false, a.Start)
				ui.Spacer()

				if !keycap.Mac {
					ui.Text("ENTER ↵").Style(style.Font("monospace"), style.FontSize(10), style.TextColor(p.textMuted))
				}
			})
		})
	})
}

func renderMigProgressBody(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, tr func(string) string, progress func() desktopmodel.MigrationProgress) {
	accent := migrationAccent(m, pal)

	ui.Column().Key("mig-prog-center").Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(16)).Children(func() {

		ui.Text(func() string {
			p := progress()
			if p.Total > 0 {
				return fmt.Sprintf("%d / %d", p.Processed, p.Total)
			}
			return "…"
		}).Key("mig-prog-num").Style(style.Font("monospace"), style.FontSize(40), style.TextColor(accent.rgba(0.98)))

		bar := ui.Box().Key("mig-px-bar").Style(style.Width(style.Fill), style.MaxWidth(420), style.Height(18)).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
			progress := progress()
			prog := float32(0.18)
			if progress.Total > 0 {
				prog = float32(progress.Processed) / float32(progress.Total)
			} else if m.Stage == "verify" {
				prog = 0.85
			}
			pt.Fill(rc, pal.glassHi, 6)
			pt.Border(rc, pal.borderHi, 1, 6)
			const cells = 24
			gap := float32(3)
			innerW := rc.W - 10
			cellW := (innerW - gap*float32(cells-1)) / float32(cells)
			lit := max(1, int(math.Round(float64(prog)*cells)))
			for i := range cells {
				col := pal.base.rgba(0.08)
				if i < lit {
					col = accent.rgba(0.90)
					if i == lit-1 {
						col = pal.cyan.rgba(1)
					}
				}
				pt.Fill(ui.Rect{
					X: rc.X + 5 + float32(i)*(cellW+gap),
					Y: rc.Y + 4,
					W: cellW,
					H: rc.H - 8,
				}, col, 1.5)
			}
		})

		ui.Watch(progress, func(_, _ desktopmodel.MigrationProgress) { bar.Repaint() })

		k.Text(tr("迁移期间不会捕获剪贴板，也不会同步"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("offline").
			Style(style.FontSize(12.5)).Style(style.TextColor(p.textSub))
	})
}

func renderMigReportBody(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, tr func(string) string, compact bool) {
	if m.Error != "" {

		renderMigAlert(p, tr(m.Error))
	}

	numSize := float32(38)
	if compact {
		numSize = 26
	}
	ui.Row().Key("rep-metrics").Style(style.Width(style.Fill), style.MaxWidth(560), style.Align(style.End)).Children(func() {

		renderBigMetric(strconv.Itoa(m.Report.Imported), tr("已导入"), pal.ok, p.textMuted, numSize)
		ui.Spacer()

		renderBigMetric(strconv.Itoa(m.Report.Skipped), tr("已跳过"), pal.accent, p.textMuted, numSize)
		ui.Spacer()

		renderBigMetric(strconv.Itoa(m.Report.Verified), tr("已校验"), pal.cyan, p.textMuted, numSize)
	})

	type issueItem struct {
		label    string
		count    int
		critical bool
	}
	candidates := []issueItem{
		{label: "失败记录", count: m.Report.Failed, critical: true},
		{label: "缺失内容", count: m.Report.MissingParts, critical: false},
		{label: "校验失败", count: m.Report.VerificationFailed, critical: true},
		{label: "颜色导入失败", count: m.Report.ColorFailures, critical: true},
		{label: "待补回颜色", count: m.Report.ColorsMissing, critical: false},
		{label: "偏好设置导入失败", count: m.Report.PreferenceFailures, critical: true},
	}
	issues := make([]issueItem, 0, len(candidates))
	for _, it := range candidates {
		if it.count > 0 {
			issues = append(issues, it)
		}
	}

	if len(issues) > 0 {
		ui.Row().Key("issue-strip").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
			for _, it := range issues {
				bg, bdr, fg := p.warnBg, p.warnEdge, p.warnFg
				if it.critical {
					bg, bdr, fg = p.errBg, p.errEdge, p.errFg
				}

				ui.Row().Key(it.label).Style(style.Padding(6, 12), style.Radius(8), style.Gap(6), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(bdr)).Children(func() {

					ui.Text(strconv.Itoa(it.count)).Style(style.Font("monospace"), style.FontSize(13), style.TextColor(fg))

					ui.Text(tr(it.label)).Style(style.FontSize(12), style.TextColor(fg))
				})
			}
		})
	}
	_ = k
}

func renderBigMetric(value, label string, col welcomeRGB, muted style.Color, size float32) {
	ui.Column().Style(style.Gap(4)).Children(func() {

		ui.Text(value).Style(style.Font("monospace"), style.FontSize(size), style.TextColor(col.rgba(0.96)), style.NoWrap(true))
		ui.Text(label).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(muted), style.NoWrap(true))
	})
}

func renderMigAlert(p setupColors, message string) {

	ui.Row().Style(style.Width(style.Fill), style.Padding(10, 14), style.Radius(9), style.Background(p.errBg), style.BorderWidth(1), style.BorderColor(p.errEdge), style.Align(style.Center), style.Gap(8)).Role(ui.RoleAlert).Label(message).Children(func() {

		ui.Box().Style(style.Width(7), style.Height(7), style.Radius(1.5), style.Background(p.errFg)).AccessHidden(true)

		ui.Text(message).Style(style.FontSize(12.5), style.TextColor(p.errFg))
	})
}

func renderMigActionsLeft(k desktopkit.Kit, p setupColors, m Model, a Actions, tr func(string) string) {
	switch m.Stage {
	case "confirm", "invalid", "password", "conflict":
		actionButton(k, "skip", tr("暂不迁移"), desktopkit.Standard, desktopkit.SizeMedium, m.Entering, false, a.Enter)
	case "partial":
		actionButton(k, "retry", tr("重试迁移"), desktopkit.Standard, desktopkit.SizeMedium, m.Entering, false, a.Start)
	case "cancelled":
		actionButton(k, "enter", tr("不再迁移，进入应用"), desktopkit.Standard, desktopkit.SizeMedium, m.Entering, m.Entering, a.Enter)
	case "failed":
		ui.Row().Key("fail-left").Style(style.Gap(8)).Children(func() {
			actionButton(k, "pick", tr("选择其他目录"), desktopkit.Standard, desktopkit.SizeMedium, m.Entering, false, a.Pick)
			actionButton(k, "enter", tr("不再迁移，进入应用"), desktopkit.Standard, desktopkit.SizeMedium, m.Entering, m.Entering, a.Enter)
		})
	case "complete":

		k.Text(tr("不会自动应用导入内容到系统剪贴板"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("no-clip").Style(style.FontSize(11.5)).Style(style.TextColor(p.textMuted)).Style(style.SingleLine(true))
	}
}

func renderMigActionsRight(k desktopkit.Kit, m Model, fields *Fields, a Actions, tr func(string) string) {
	switch m.Stage {
	case "confirm", "invalid":
		actionButton(k, "start", tr("开始迁移"), desktopkit.Primary, desktopkit.SizeMedium, m.Stage == "invalid" || m.Detecting || m.Entering, false, a.Start)
	case "password":
		if keycap.Mac {
			ui.Text("⏎").Style(style.FontSize(13), style.TextColor(k.ControlInk()))
		}
		actionButton(k, "unlock", tr("解锁并继续"), desktopkit.Primary, desktopkit.SizeMedium, m.Entering, false, a.Unlock).
			Disabled(func() bool { return m.Entering || a.Unlock == nil || fields.editor.Get() == "" })
	case "conflict", "failed":
		actionButton(k, "retry", tr("重试"), desktopkit.Primary, desktopkit.SizeMedium, m.Entering, false, a.Start)
	case "credentials", "import", "verify", "stopping":
		label := "停止迁移"
		if m.Stage == "stopping" {
			label = "正在停止…"
		}
		actionButton(k, "stop", tr(label), desktopkit.Standard, desktopkit.SizeMedium, m.Stage == "stopping" || m.Entering, m.Stage == "stopping", a.Stop)
	case "complete":
		actionButton(k, "enter", tr("开始使用"), desktopkit.Primary, desktopkit.SizeMedium, m.Entering, m.Entering, a.Enter)
	case "partial":
		actionButton(k, "enter", tr("不再迁移，进入应用"), desktopkit.Primary, desktopkit.SizeMedium, m.Entering, m.Entering, a.Enter)
	case "cancelled":
		actionButton(k, "retry", tr("继续迁移"), desktopkit.Primary, desktopkit.SizeMedium, m.Entering, false, a.Start)
	}
}
