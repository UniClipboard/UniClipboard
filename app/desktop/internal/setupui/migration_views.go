package setupui

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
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

func renderMigration(c *ui.Context, k desktopkit.Kit, m Model, fields *Fields, a Actions, tr func(string) string, compact bool, topBand float32) {
	p := paletteFor(k)
	pal := welcomePalette(k.Dark)
	now := time.Now()
	reduced := c.Preferences().ReduceMotion
	steps := journeyStepsFor(m, tr)

	root := ui.Box(c.Key("mig-pixel-root")).Fill().Clip()
	st := ui.Local(root, "setupui.migVisual", func() migVisualState {
		return migVisualState{originAt: now, stageAt: now, lastStg: m.Stage}
	})
	if st.originAt.IsZero() {
		st.originAt = now
		st.stageAt = now
	}
	if st.lastStg != m.Stage {
		st.lastStg = m.Stage
		st.stageAt = now
	}

	if !reduced && (m.Stage == "credentials" || m.Stage == "import" || m.Stage == "verify" || m.Stage == "stopping") {
		c.After(33 * time.Millisecond)
	}

	px, py, hovered := root.PointerPosition()
	pointer := ui.Point{X: px, Y: py}

	root.Draw(func(pt *ui.Painter, rc ui.Rect) {
		drawMigrationMatrix(pt, rc, st, m, pal, pointer, hovered)
	})

	root.Children(func() {
		dragH := max(topBand, float32(40))
		drag := ui.Row(c.Key("mig-top-band")).Absolute().Top(0).Left(0).Right(0).Height(dragH)
		if topBand > 0 {
			drag.DragWindow()
		}

		topPad := max(topBand+12, float32(48))
		if compact {
			renderMigrationCompact(c, k, p, pal, m, fields, a, steps, tr, topPad)
			return
		}
		renderMigrationSplit(c, k, p, pal, m, fields, a, steps, tr, topPad)
	})
}

func renderMigrationSplit(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, steps []journeyStep, tr func(string) string, topPad float32) {
	ui.Row(c.Key("mig-split")).Fill().Children(func() {
		renderMigLeftRail(c, k, p, pal, m, steps, tr, topPad)
		ui.Box(c).Width(1).FillHeight().Background(pal.border).Shrink(0).AccessHidden(true)
		renderMigStatusPane(c, k, p, pal, m, fields, a, tr, false, topPad)
	})
}

func renderMigrationCompact(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, steps []journeyStep, tr func(string) string, topPad float32) {
	ui.Column(c.Key("mig-compact")).Fill().Children(func() {
		renderMigCompactRail(c, p, pal, m, steps, topPad)
		ui.Box(c).FillWidth().Height(1).Background(pal.border).Shrink(0).AccessHidden(true)
		renderMigStatusPane(c, k, p, pal, m, fields, a, tr, true, 16)
	})
}

func renderMigLeftRail(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, steps []journeyStep, tr func(string) string, topPad float32) {
	accent := migrationAccent(m, pal)
	railBg := pal.glass
	ui.Column(c.Key("mig-left-rail")).Width(272).FillHeight().Shrink(0).
		Padding(topPad, 24, 24, 24).Background(railBg).Gap(24).Children(func() {
		// Sidebar title header.
		ui.Column(c.Key("mig-rail-head")).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Box(c).Width(5).Height(13).Radius(1).Background(accent.rgba(1)).AccessHidden(true)
				ui.Text(c, "V1 → V2 · MIGRATION").Font("monospace").FontSize(10.5).TextColor(accent.rgba(0.95))
			})
			k.Text(c.Key("mig-rail-title"), tr("从 v1 迁移历史"), desktopkit.TextProps{Role: desktopkit.RoleTitle}).
				FontSize(20).TextColor(k.Color("text-primary"))
		})

		// Vertical step list with pixel connector lines.
		ui.Column(c.Key("mig-rail-steps")).FillWidth().Gap(0).Children(func() {
			for i, s := range steps {
				renderMigRailStep(c, p, pal, accent, s, i, i == len(steps)-1, tr)
			}
		})

		ui.Spacer(c)

		// Subtle offline safety footer in rail.
		ui.Row(c.Key("mig-rail-note")).FillWidth().Padding(10, 12).Radius(8).
			Background(pal.glassHi).Border(1, pal.border).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Box(c).Size(6, 6).Radius(1.5).Background(pal.ok.rgba(0.90)).AccessHidden(true)
			ui.Text(c, tr("迁移期间不会捕获剪贴板，也不会同步")).FontSize(11).TextColor(p.textMuted)
		})
	})
}

func renderMigRailStep(c *ui.Context, p setupColors, pal welcomePixelPalette, accent welcomeRGB, s journeyStep, idx int, last bool, tr func(string) string) {
	badgeBg, badgeBdr, badgeFg, titleFg, statusLabel := migStepAppearance(p, pal, accent, s.state, idx, tr)
	rowBg := ui.RGBA(0, 0, 0, 0)
	rowBdr := ui.RGBA(0, 0, 0, 0)
	if s.state == stepCurrent || s.state == stepWarning || s.state == stepError {
		rowBg = pal.glassHi
		rowBdr = badgeBdr
	}

	ui.Column(c.Key(fmt.Sprintf("rail-step-%d", idx))).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Padding(10, 12).Radius(9).Background(rowBg).Border(1, rowBdr).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Box(c).Size(24, 24).Radius(6).Background(badgeBg).Border(1, badgeBdr).Center().Shrink(0).Children(func() {
				ui.Text(c, migStepGlyph(s.state, idx)).Font("monospace").FontSize(10.5).TextColor(badgeFg).AccessHidden(true)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, s.name).FontSize(13).TextColor(titleFg).SingleLine()
				ui.Text(c, statusLabel).Font("monospace").FontSize(10).TextColor(badgeFg).SingleLine()
			})
		})
		if !last {
			lineCol := pal.border
			if s.state == stepDone {
				lineCol = pal.ok.rgba(0.55)
			}
			ui.Row(c).Height(14).Padding(0, 0, 0, 23).Children(func() {
				ui.Box(c).Width(2).FillHeight().Background(lineCol).AccessHidden(true)
			})
		}
	})
}

func renderMigCompactRail(c *ui.Context, p setupColors, pal welcomePixelPalette, m Model, steps []journeyStep, topPad float32) {
	accent := migrationAccent(m, pal)
	ui.Row(c.Key("mig-compact-rail")).FillWidth().Padding(topPad, 18, 12, 18).
		Background(pal.glass).Gap(6).AlignItems(ui.Center).Children(func() {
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
			ui.Row(c.Key(fmt.Sprintf("cstep-%d", i))).Grow(1).Height(28).PaddingX(8).Radius(6).
				Background(bg).Border(1, bdr).AlignItems(ui.Center).Justify(ui.Center).Gap(5).Children(func() {
				ui.Box(c).Size(5, 5).Radius(1).Background(fg).AccessHidden(true)
				ui.Text(c, s.name).FontSize(11).TextColor(fg).SingleLine()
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

func migStepAppearance(p setupColors, pal welcomePixelPalette, accent welcomeRGB, state journeyStepState, _ int, tr func(string) string) (bg, bdr, fg, titleFg ui.Color, status string) {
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

func renderMigStatusPane(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, tr func(string) string, compact bool, topPad float32) {
	padX, padBot := float32(44), float32(28)
	if compact {
		padX, padBot = 20, 20
	}
	accent := migrationAccent(m, pal)
	title := migrationStatusTitle(m, tr)

	ui.Column(c.Key("mig-status-pane")).Grow(1).MinWidth(0).FillHeight().
		Padding(topPad, padX, padBot, padX).Gap(20).Children(func() {
		// Current status header.
		ui.Column(c.Key("mig-status-head")).FillWidth().Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Box(c).Size(6, 6).Radius(1.5).Background(accent.rgba(1)).AccessHidden(true)
				ui.Text(c, migrationStageBadge(m.Stage)).Font("monospace").FontSize(10.5).TextColor(accent.rgba(0.95))
			})
			k.Text(c.Key("mig-status-title"), title, desktopkit.TextProps{Role: desktopkit.RoleTitle}).
				FontSize(26).TextColor(k.Color("text-primary"))
		})

		// Current status body.
		ui.Column(c.Key("mig-status-body")).Grow(1).FillWidth().Justify(ui.Center).Gap(18).Children(func() {
			switch m.Stage {
			case "confirm", "invalid", "conflict":
				renderMigConfirmBody(c, k, p, pal, m, a, tr, compact)
			case "password":
				renderMigPasswordBody(c, k, p, pal, m, fields, a, tr)
			case "credentials", "import", "verify", "stopping":
				renderMigProgressBody(c, k, p, pal, m, tr)
			default:
				renderMigReportBody(c, k, p, pal, m, tr, compact)
			}
		})

		// Direct status action bar (no wizard pagination).
		ui.Box(c).FillWidth().Height(1).Background(pal.border).Shrink(0).AccessHidden(true)
		ui.Row(c.Key("mig-action-bar")).FillWidth().Padding(2, 0, 0, 0).AlignItems(ui.Center).Gap(10).Children(func() {
			renderMigActionsLeft(c, k, p, m, a, tr)
			ui.Spacer(c)
			renderMigActionsRight(c, k, m, fields, a, tr)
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

func renderMigConfirmBody(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, a Actions, tr func(string) string, compact bool) {
	if m.Error != "" {
		renderMigAlert(c.Key("mig-err"), p, tr(m.Error))
	}

	srcPath := m.Source
	if srcPath == "" {
		srcPath = tr("未选择目录")
	}
	ui.Row(c.Key("mig-source-strip")).FillWidth().Padding(14, 18).Radius(11).
		Background(pal.glassHi).Border(1.2, pal.borderHi).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Box(c).Size(8, 8).Radius(2).Background(pal.accent.rgba(0.95)).AccessHidden(true)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, tr("v1 数据目录")).Font("monospace").FontSize(10.5).TextColor(p.textMuted)
			ui.Text(c.Key("mig-source-path"), srcPath).Font("monospace").FontSize(13).TextColor(pal.catFg.rgba(0.96)).SingleLine()
		})
		actionButton(c, k, "pick-dir", tr("选择其他目录"), desktopkit.Standard, desktopkit.SizeSmall, "", m.Detecting || m.Entering, false, a.Pick)
	})

	scopeGap := float32(22)
	if compact {
		scopeGap = 12
	}
	ui.Column(c.Key("mig-scope-col")).FillWidth().Gap(scopeGap).Children(func() {
		ui.Column(c.Key("scope-in")).FillWidth().Gap(10).Children(func() {
			ui.Text(c, "INCLUDE · "+tr("将导入")).Font("monospace").FontSize(11).TextColor(pal.ok.rgba(0.95))
			ui.Row(c).Wrap().Gap(8).Children(func() {
				for _, lbl := range []string{tr("历史记录"), tr("收藏"), tr("兼容的设置")} {
					renderMigScopePill(c.Key("in-"+lbl), pal, pal.ok, lbl)
				}
			})
		})
		ui.Column(c.Key("scope-out")).FillWidth().Gap(10).Children(func() {
			ui.Text(c, "EXCLUDE · "+tr("不迁移")).Font("monospace").FontSize(11).TextColor(p.textMuted)
			ui.Row(c).Wrap().Gap(8).Children(func() {
				for _, lbl := range []string{tr("设备身份"), tr("其他设备需升级到 v2 后重新配对")} {
					renderMigScopePill(c.Key("out-"+lbl), pal, pal.base, lbl)
				}
			})
		})
	})
}

func renderMigScopePill(c *ui.Context, pal welcomePixelPalette, col welcomeRGB, label string) {
	ui.Row(c).Height(32).PaddingX(12).Radius(8).Background(pal.glass).Border(1, col.rgba(0.32)).AlignItems(ui.Center).Gap(7).Children(func() {
		ui.Box(c).Size(6, 6).Radius(1.5).Background(col.rgba(0.90)).AccessHidden(true)
		ui.Text(c, label).FontSize(12.5).TextColor(pal.catFg.rgba(0.94)).NoWrap()
	})
}

func renderMigPasswordBody(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, fields *Fields, a Actions, tr func(string) string) {
	ui.Column(c.Key("mig-pass-wrap")).FillWidth().MaxWidth(520).Gap(14).Children(func() {
		if m.Error != "" {
			renderMigAlert(c.Key("pass-err"), p, tr(m.Error))
		}
		ui.Column(c.Key("pass-card")).FillWidth().Padding(18, 20).Radius(12).
			Background(pal.glassHi).Border(1.2, pal.warn.rgba(0.50)).Gap(12).Children(func() {
			ui.Text(c, "PASSPHRASE · "+tr("输入 v1 加密口令")).Font("monospace").FontSize(11).TextColor(pal.warn.rgba(0.98))
			field := k.FormField(c.Key("passphrase"), desktopkit.FormFieldProps{
				Label:      tr("v1 口令"),
				Value:      &fields.Passphrase,
				Password:   true,
				RevealShow: tr("显示口令"),
				RevealHide: tr("隐藏口令"),
				AutoFocus:  true,
			})
			field.Element.FillWidth()
			if field.Submitted && fields.Passphrase != "" && !m.Entering && a.Unlock != nil {
				a.Unlock()
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				actionButton(c, k, "retry-cred", tr("重试系统凭据"), desktopkit.Link, desktopkit.SizeSmall, "", m.Entering, false, a.Start)
				ui.Spacer(c)
				ui.Text(c, "ENTER ↵").Font("monospace").FontSize(10).TextColor(p.textMuted)
			})
		})
	})
}

func renderMigProgressBody(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, tr func(string) string) {
	accent := migrationAccent(m, pal)
	prog := float32(0.18)
	countText := "…"
	if m.Progress.Total > 0 {
		prog = float32(m.Progress.Processed) / float32(m.Progress.Total)
		countText = fmt.Sprintf("%d / %d", m.Progress.Processed, m.Progress.Total)
	} else if m.Stage == "verify" {
		prog = 0.85
	}

	ui.Column(c.Key("mig-prog-center")).FillWidth().AlignItems(ui.Start).Gap(16).Children(func() {
		ui.Text(c.Key("mig-prog-num"), countText).Font("monospace").FontSize(40).TextColor(accent.rgba(0.98))

		ui.Box(c.Key("mig-px-bar")).FillWidth().MaxWidth(420).Height(18).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
			pt.Fill(rc, pal.glassHi, 6)
			pt.Stroke(rc, pal.borderHi, 6, 1)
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

		k.Text(c.Key("offline"), tr("迁移期间不会捕获剪贴板，也不会同步"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			FontSize(12.5).TextColor(p.textSub)
	})
}

func renderMigReportBody(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, tr func(string) string, compact bool) {
	if m.Error != "" {
		renderMigAlert(c.Key("rep-err"), p, tr(m.Error))
	}

	numSize := float32(38)
	if compact {
		numSize = 26
	}
	ui.Row(c.Key("rep-metrics")).FillWidth().MaxWidth(560).AlignItems(ui.End).Children(func() {
		renderBigMetric(c.Key("rep-imp"), strconv.Itoa(m.Report.Imported), tr("已导入"), pal.ok, p.textMuted, numSize)
		ui.Spacer(c)
		renderBigMetric(c.Key("rep-skip"), strconv.Itoa(m.Report.Skipped), tr("已跳过"), pal.accent, p.textMuted, numSize)
		ui.Spacer(c)
		renderBigMetric(c.Key("rep-ver"), strconv.Itoa(m.Report.Verified), tr("已校验"), pal.cyan, p.textMuted, numSize)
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
		ui.Row(c.Key("issue-strip")).FillWidth().Wrap().Gap(8).Children(func() {
			for _, it := range issues {
				bg, bdr, fg := p.warnBg, p.warnEdge, p.warnFg
				if it.critical {
					bg, bdr, fg = p.errBg, p.errEdge, p.errFg
				}
				ui.Row(c.Key(it.label)).Padding(6, 12).Radius(8).Gap(6).AlignItems(ui.Center).
					Background(bg).Border(1, bdr).Children(func() {
					ui.Text(c, strconv.Itoa(it.count)).Font("monospace").FontSize(13).TextColor(fg)
					ui.Text(c, tr(it.label)).FontSize(12).TextColor(fg)
				})
			}
		})
	}
	_ = k
}

func renderBigMetric(c *ui.Context, value, label string, col welcomeRGB, muted ui.Color, size float32) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, value).Font("monospace").FontSize(size).TextColor(col.rgba(0.96)).NoWrap()
		ui.Text(c, label).Font("monospace").FontSize(11.5).TextColor(muted).NoWrap()
	})
}

func renderMigAlert(c *ui.Context, p setupColors, message string) {
	ui.Row(c).FillWidth().Padding(10, 14).Radius(9).Background(p.errBg).Border(1, p.errEdge).
		AlignItems(ui.Center).Gap(8).Role(ui.RoleAlert).Label(message).Children(func() {
		ui.Box(c).Size(7, 7).Radius(1.5).Background(p.errFg).AccessHidden(true)
		ui.Text(c, message).FontSize(12.5).TextColor(p.errFg)
	})
}

func renderMigActionsLeft(c *ui.Context, k desktopkit.Kit, p setupColors, m Model, a Actions, tr func(string) string) {
	switch m.Stage {
	case "confirm", "invalid", "password", "conflict":
		actionButton(c, k, "skip", tr("暂不迁移"), desktopkit.Standard, desktopkit.SizeMedium, "", m.Entering, false, a.Enter)
	case "partial":
		actionButton(c, k, "retry", tr("重试迁移"), desktopkit.Standard, desktopkit.SizeMedium, "", m.Entering, false, a.Start)
	case "cancelled":
		actionButton(c, k, "enter", tr("不再迁移，进入应用"), desktopkit.Standard, desktopkit.SizeMedium, "", m.Entering, m.Entering, a.Enter)
	case "failed":
		ui.Row(c.Key("fail-left")).Gap(8).Children(func() {
			actionButton(c, k, "pick", tr("选择其他目录"), desktopkit.Standard, desktopkit.SizeMedium, "", m.Entering, false, a.Pick)
			actionButton(c, k, "enter", tr("不再迁移，进入应用"), desktopkit.Standard, desktopkit.SizeMedium, "", m.Entering, m.Entering, a.Enter)
		})
	case "complete":
		k.Text(c.Key("no-clip"), tr("不会自动应用导入内容到系统剪贴板"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).FontSize(11.5).TextColor(p.textMuted).SingleLine()
	}
}

func renderMigActionsRight(c *ui.Context, k desktopkit.Kit, m Model, fields *Fields, a Actions, tr func(string) string) {
	switch m.Stage {
	case "confirm", "invalid":
		actionButton(c, k, "start", tr("开始迁移"), desktopkit.Primary, desktopkit.SizeMedium, "", m.Stage == "invalid" || m.Detecting || m.Entering, false, a.Start)
	case "password":
		actionButton(c, k, "unlock", tr("解锁并继续"), desktopkit.Primary, desktopkit.SizeMedium, "", fields.Passphrase == "" || m.Entering, false, a.Unlock)
	case "conflict", "failed":
		actionButton(c, k, "retry", tr("重试"), desktopkit.Primary, desktopkit.SizeMedium, "", m.Entering, false, a.Start)
	case "credentials", "import", "verify", "stopping":
		label := "停止迁移"
		if m.Stage == "stopping" {
			label = "正在停止…"
		}
		actionButton(c, k, "stop", tr(label), desktopkit.Standard, desktopkit.SizeMedium, "", m.Stage == "stopping" || m.Entering, m.Stage == "stopping", a.Stop)
	case "complete":
		actionButton(c, k, "enter", tr("开始使用"), desktopkit.Primary, desktopkit.SizeMedium, "", m.Entering, m.Entering, a.Enter)
	case "partial":
		actionButton(c, k, "enter", tr("不再迁移，进入应用"), desktopkit.Primary, desktopkit.SizeMedium, "", m.Entering, m.Entering, a.Enter)
	case "cancelled":
		actionButton(c, k, "retry", tr("继续迁移"), desktopkit.Primary, desktopkit.SizeMedium, "", m.Entering, false, a.Start)
	}
}
