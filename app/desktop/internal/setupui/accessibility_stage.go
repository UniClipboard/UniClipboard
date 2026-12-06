package setupui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func renderAccessibility(c *ui.Context, k desktopkit.Kit, m Model, a Actions, tr func(string) string, compact bool, topBand float32) {
	p := paletteFor(k)
	if compact {
		ui.Column(c.Key("a11y-compact")).Fill().Background(p.workspace).Children(func() {
			renderAccessibilityStage(c, k, p, tr, true, topBand)
			ui.Box(c).FillWidth().Height(1).Background(p.sep).Shrink(0)
			renderAccessibilityAction(c, k, p, m, a, tr, true, 0)
		})
		return
	}
	ui.Row(c.Key("a11y-split")).Fill().AlignItems(ui.Stretch).Background(p.workspace).Children(func() {
		renderAccessibilityStage(c, k, p, tr, false, topBand)
		ui.Box(c).Width(1).FillHeight().Background(p.sep).Shrink(0)
		renderAccessibilityAction(c, k, p, m, a, tr, false, topBand)
	})
}

func renderAccessibilityStage(c *ui.Context, k desktopkit.Kit, p setupColors, tr func(string) string, compact bool, topBand float32) {
	panel := ui.Column(c.Key("a11y-visual")).MinWidth(0).MinHeight(0).Clip()
	if compact {
		h := float32(168)
		if topBand > 0 {
			h = 156 + topBand
		}
		panel.FillWidth().Height(h).Padding(0, 24, 10).Gap(6)
	} else {
		panel.Width(332).FillHeight().Shrink(0).Padding(0, 24, 22).Gap(10)
	}
	paintAccessibilityBackdrop(panel, k)

	panel.Children(func() {
		dragH := topBand
		if dragH <= 0 {
			if compact {
				dragH = 14
			} else {
				dragH = 26
			}
		}
		drag := ui.Row(c.Key("a11y-stage-drag")).FillWidth().Height(dragH).Shrink(0)
		if topBand > 0 {
			drag.DragWindow()
		}

		ui.Column(c.Key("a11y-stage-center")).Grow(1).FillWidth().MinHeight(0).Justify(ui.Center).Gap(10).Children(func() {
			renderAccessibilityPreviewCard(c, k, p, tr, compact)
			if !compact {
				renderAccessibilitySummaryRow(c, k, p, tr)
			}
		})

		if !compact {
			k.Text(c.Key("a11y-stage-caption"), tr("将自动打开系统设置，拖入 Unic 图标即可"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
				FontSize(11.5).TextColor(p.textSub).TextAlign(ui.Center).FillWidth()
		}
	})
}

func paintAccessibilityBackdrop(panel ui.Element, k desktopkit.Kit) {
	panel.Draw(func(pt *ui.Painter, rc ui.Rect) {
		from, to := ui.RGB(246, 247, 250), ui.RGB(239, 241, 246)
		if k.Dark {
			from, to = ui.RGB(23, 24, 30), ui.RGB(16, 17, 22)
		}
		pt.FillGradient(rc, ui.LinearGradient{From: from, To: to, Angle: 155, Oklab: true}, 0)
		glow := k.Color("accent-500").Alpha(.11)
		if k.Dark {
			glow = k.Color("accent-500").Alpha(.16)
		}
		pt.FillRadialGradient(rc, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .42},
			Radius: max(rc.W, rc.H) * .62,
			Stops:  []ui.GradientStop{{Color: glow, At: 0}, {Color: ui.Transparent, At: 1}},
		}, 0)
		dotCol := ui.RGBA(140, 146, 165, .25)
		if k.Dark {
			dotCol = ui.RGBA(255, 255, 255, .09)
		}
		for y := rc.Y + 14; y < rc.Y+rc.H; y += 20 {
			for x := rc.X + 14; x < rc.X+rc.W; x += 20 {
				pt.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, dotCol, 1)
			}
		}
	})
}

func renderAccessibilityPreviewCard(c *ui.Context, k desktopkit.Kit, p setupColors, tr func(string) string, compact bool) {
	card := ui.Column(c.Key("a11y-preview-card")).FillWidth().Padding(14).Radius(12).Gap(12).
		Background(p.card).Border(1, p.accentEdge)
	card.Draw(func(pt *ui.Painter, rc ui.Rect) {
		pt.Shadow(rc, 12, 0, 8, 22, 0, p.shadowFloat)
	})
	card.Children(func() {
		ui.Row(c.Key("a11y-preview-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			k.Icon(c, desktopkit.IconKeyboard, 14).TextColor(p.accentInk)
			k.Text(c, tr("一步完成开启"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				FontSize(12).Grow(1).MinWidth(0).SingleLine()
			ui.Box(c.Key("a11y-kbd")).Padding(2, 6).Radius(5).Background(p.inset).Border(1, p.cardBorder).Shrink(0).Children(func() {
				k.Text(c, "⌘⌃V", desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true, Emphasized: true}).
					FontSize(10.5).TextColor(p.textSub)
			})
		})

		dropH, miniLogo := float32(62), float32(46)
		if compact {
			dropH, miniLogo = 46, 38
		}
		ui.Row(c.Key("a11y-mini-drag")).FillWidth().Padding(10).Radius(10).Gap(10).AlignItems(ui.Center).
			Background(p.cardSubtle).Border(1, p.cardBorder).Children(func() {
			dropBox := ui.Column(c.Key("a11y-mini-drop")).Grow(1).MinWidth(0).Height(dropH).Radius(7).Center().Gap(2).
				Background(p.inset)
			dropBox.Draw(func(pt *ui.Painter, rc ui.Rect) {
				drawDashedRoundedRect(pt, rc, 7, 1.5, p.accentEdge)
			})
			dropBox.Children(func() {
				k.Text(c, tr("辅助功能"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
					FontSize(11).TextColor(p.accentInk).NoWrap()
				k.Text(c, tr("拖到这里"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
					FontSize(10).TextColor(p.accentInk.Alpha(.78)).NoWrap()
			})

			ui.Box(c.Key("a11y-mini-arrow")).Size(20, 20).Center().Shrink(0).Children(func() {
				k.Icon(c, desktopkit.IconBack, 16).TextColor(k.Color("accent-500"))
			})

			brandLogo(c.Key("a11y-mini-logo"), k, miniLogo, 10, true)
		})
	})
}

func renderAccessibilitySummaryRow(c *ui.Context, k desktopkit.Kit, p setupColors, tr func(string) string) {
	ui.Row(c.Key("a11y-summary-row")).FillWidth().Padding(10, 12).Radius(10).Gap(9).AlignItems(ui.Center).
		Background(p.card).Border(1, p.cardBorder).Children(func() {
		iconTile(c.Key("a11y-ok-ic"), k, 26, 7, p.okBg, p.okFg, desktopkit.IconCheck, 13)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			k.Text(c, tr("选中历史，直接粘贴"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				FontSize(12).SingleLine()
			k.Text(c, tr("无需再手动按 ⌘V"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
				FontSize(10.8).TextColor(p.textMuted).SingleLine()
		})
	})
}

func renderAccessibilityAction(c *ui.Context, k desktopkit.Kit, p setupColors, m Model, a Actions, tr func(string) string, compact bool, topBand float32) {
	col := ui.Column(c.Key("a11y-action")).Grow(1).MinWidth(0).MinHeight(0).Justify(ui.SpaceBetween)
	if compact {
		col.FillWidth().Padding(14, 28, 16).Gap(10)
	} else {
		col.FillHeight().Padding(28, 36, 26).Gap(14)
	}

	col.Children(func() {
		if !compact && topBand > 0 {
			ui.Box(c.Key("a11y-action-drag")).Absolute().Top(0).Left(0).Right(0).Height(topBand).DragWindow()
		}

		ui.Column(c.Key("a11y-action-top")).FillWidth().Gap(0).Children(func() {
			renderAccessibilityCrumbs(c, k, p, m.AccessibilityGranted, compact, tr)
			renderAccessibilityHeader(c, k, p, m.AccessibilityGranted, m.AccessibilityDismissed, compact, tr)
			renderAccessibilityBody(c, k, p, m.AccessibilityGranted, compact, tr)
		})

		ui.Row(c.Key("a11y-cta-row")).Gap(10).AlignItems(ui.Center).Children(func() {
			if m.AccessibilityGranted {
				actionButton(c, k, "a11y-enter", tr("开始使用"), desktopkit.Primary, desktopkit.SizeLarge, "", m.Entering, m.Entering, a.Enter)
			} else {
				openLabel := tr("去开启")
				if m.AccessibilityDismissed {
					openLabel = tr("重新开启")
				}
				actionButton(c, k, "a11y-open", openLabel, desktopkit.Primary, desktopkit.SizeLarge, "", m.Entering, false, a.StartAccessibilityGuide)
				actionButton(c, k, "a11y-skip", tr("以后再说"), desktopkit.Link, desktopkit.SizeMedium, "", m.Entering, m.Entering, a.SkipAccessibility)
			}
			if m.Entering {
				k.Text(c.Key("a11y-starting"), tr("正在启动应用…"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).FontSize(12).TextColor(p.textSub)
			}
		})
	})
}

func renderAccessibilityHeader(c *ui.Context, k desktopkit.Kit, p setupColors, granted, dismissed, compact bool, tr func(string) string) {
	logoSize, brandGapBottom := float32(42), float32(14)
	headSize, subMarginBottom := float32(24), float32(20)
	if compact {
		logoSize, brandGapBottom = 32, 8
		headSize, subMarginBottom = 20, 12
	}
	ui.Row(c.Key("a11y-brand-row")).Gap(10).AlignItems(ui.Center).Margin(0, 0, brandGapBottom).Children(func() {
		brandLogo(c.Key("a11y-logo"), k, logoSize, 9, true)
		switch {
		case granted:
			statusPill(c.Key("a11y-pill"), k, p, pillPositive, tr("已开启"), true)
		case dismissed:
			statusPill(c.Key("a11y-pill"), k, p, pillWarning, tr("未开启"), true)
		default:
			statusPill(c.Key("a11y-pill"), k, p, pillNeutral, tr("可选"), false)
		}
	})

	headingText := tr("开启自动粘贴")
	subText := tr("开启辅助功能后，选中剪贴板记录即可直接粘贴。")
	if granted {
		headingText = tr("已准备就绪")
		subText = tr("现在按 ⌘⌃V，选中历史记录即可直接粘贴。")
	}
	k.Text(c.Key("a11y-heading"), headingText, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).
		FontSize(headSize).LetterSpacing(-0.3)
	k.Text(c.Key("a11y-sub"), subText, desktopkit.TextProps{}).
		FontSize(13).TextColor(p.textSub).Margin(6, 0, subMarginBottom)
}

func renderAccessibilityBody(c *ui.Context, k desktopkit.Kit, p setupColors, granted, compact bool, tr func(string) string) {
	if granted {
		ui.Row(c.Key("a11y-granted-card")).FillWidth().Padding(13, 14).Radius(11).Gap(12).AlignItems(ui.Center).
			Background(p.okBg).Border(1, p.okEdge).Children(func() {
			iconTile(c.Key("a11y-granted-ic"), k, 34, 9, p.okDot, k.Color("text-white"), desktopkit.IconCheck, 17)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				k.Text(c, tr("辅助功能已开启"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
					FontSize(13).TextColor(p.okFg)
				k.Text(c, tr("按 ⌘⌃V 选中历史记录即可直接粘贴。"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
					FontSize(11.8).TextColor(p.okFg.Alpha(.88))
			})
		})
		return
	}

	benGap, benMarginBottom := float32(10), float32(18)
	if compact {
		benGap, benMarginBottom = 7, 10
	}
	ui.Column(c.Key("a11y-benefits")).FillWidth().Gap(benGap).Margin(0, 0, benMarginBottom).Children(func() {
		renderBenefitItem(c.Key("b-paste"), k, p, compact, desktopkit.IconCopy, tr("一键直接粘贴"), tr("按 ⌘⌃V 选中内容，直接上屏"))
		renderBenefitItem(c.Key("b-drag"), k, p, compact, desktopkit.IconSend, tr("拖入图标即开启"), tr("跟随系统设置浮窗引导，不用翻找目录"))
	})

	ui.Row(c.Key("a11y-privacy")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		k.Icon(c, desktopkit.IconLock, 13).TextColor(p.textMuted)
		k.Text(c, tr("仅用于自动粘贴，不读取屏幕内容。"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			FontSize(11.5).TextColor(p.textMuted)
	})
}

func renderAccessibilityCrumbs(c *ui.Context, k desktopkit.Kit, p setupColors, granted, compact bool, tr func(string) string) {
	marginBottom := float32(18)
	if compact {
		marginBottom = 10
	}
	ui.Row(c.Key("a11y-crumbs")).Gap(6).AlignItems(ui.Center).Margin(0, 0, marginBottom).Children(func() {
		crumbItem(c.Key("c-welcome"), k, p, tr("欢迎"), "done")
		k.Text(c, "/", desktopkit.TextProps{Role: desktopkit.RoleCaption}).FontSize(11).TextColor(p.textMuted)
		if granted {
			crumbItem(c.Key("c-perm"), k, p, tr("辅助功能"), "done")
		} else {
			crumbItem(c.Key("c-perm"), k, p, tr("辅助功能"), "active")
		}
		k.Text(c, "/", desktopkit.TextProps{Role: desktopkit.RoleCaption}).FontSize(11).TextColor(p.textMuted)
		if granted {
			crumbItem(c.Key("c-done"), k, p, tr("完成"), "active")
		} else {
			crumbItem(c.Key("c-done"), k, p, tr("完成"), "pending")
		}
	})
}

func crumbItem(c *ui.Context, k desktopkit.Kit, p setupColors, label, state string) {
	dotCol := p.cardBorder
	ink := p.textMuted
	emph := false
	switch state {
	case "done":
		dotCol = p.okDot
	case "active":
		dotCol = k.Color("accent-500")
		ink = k.Color("text-primary")
		emph = true
	}
	ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dotCol).Shrink(0).AccessHidden(true)
		k.Text(c, label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: emph}).
			FontSize(11).TextColor(ink).NoWrap()
	})
}

func renderBenefitItem(c *ui.Context, k desktopkit.Kit, p setupColors, compact bool, icon desktopkit.IconName, title, desc string) {
	padV, padH := float32(11), float32(13)
	if compact {
		padV, padH = 8, 11
	}
	ui.Row(c).FillWidth().Padding(padV, padH).Radius(10).Gap(11).AlignItems(ui.Center).
		Background(p.cardSubtle).Border(1, p.cardBorder).Children(func() {
		iconTile(c.Key("ic"), k, 28, 7, p.accentSoft, p.accentInk, icon, 14)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			k.Text(c, title, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				FontSize(13).SingleLine()
			k.Text(c, desc, desktopkit.TextProps{Role: desktopkit.RoleCaption}).
				FontSize(12).TextColor(p.textSub).SingleLine()
		})
	})
}

// drawDashedRoundedRect paints a clean dashed border using short line segments
// along all four sides, matching the prototype's dashed drop-target well.
func drawDashedRoundedRect(pt *ui.Painter, rc ui.Rect, radius, stroke float32, col ui.Color) {
	const dashLen float32 = 5
	const gapLen float32 = 4
	step := dashLen + gapLen
	inset := stroke / 2
	x0, y0 := rc.X+inset, rc.Y+inset
	x1, y1 := rc.X+rc.W-inset, rc.Y+rc.H-inset
	r := min(radius, min(rc.W, rc.H)/2)

	for x := x0 + r; x < x1-r; x += step {
		end := min(x+dashLen, x1-r)
		pt.Line(x, y0, end, y0, stroke, col)
		pt.Line(x, y1, end, y1, stroke, col)
	}
	for y := y0 + r; y < y1-r; y += step {
		end := min(y+dashLen, y1-r)
		pt.Line(x0, y, x0, end, stroke, col)
		pt.Line(x1, y, x1, end, stroke, col)
	}
}
