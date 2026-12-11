package setupui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func renderAccessibility(k desktopkit.Kit, read func() Model, a Actions, tr func(string) string, compact bool, topBand float32) {
	p := paletteFor(k)
	action := func(topBand float32) {
		type state struct{ granted, dismissed, entering bool }
		ui.DynamicOn(func() state {
			m := read()
			return state{m.AccessibilityGranted, m.AccessibilityDismissed, m.Entering}
		}, func(v state) {
			renderAccessibilityAction(k, p, Model{
				AccessibilityGranted: v.granted, AccessibilityDismissed: v.dismissed, Entering: v.entering,
			}, a, tr, compact, topBand)
		})
	}
	if compact {

		ui.Column().Key("a11y-compact").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.workspace)).Children(func() {
			renderAccessibilityStage(k, p, tr, true, topBand)

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.sep), s.NoShrink(true))
			action(0)
		})
		return
	}

	ui.Row().Key("a11y-split").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(p.workspace)).Children(func() {
		renderAccessibilityStage(k, p, tr, false, topBand)

		ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(p.sep), s.NoShrink(true))
		action(topBand)
	})
}

func renderAccessibilityStage(k desktopkit.Kit, p setupColors, tr func(string) string, compact bool, topBand float32) {
	panel := ui.Column().Key("a11y-visual").Style(s.MinWidth(0), s.MinHeight(0), s.Overflow(s.Clip))
	if compact {
		h := float32(168)
		if topBand > 0 {
			h = 156 + topBand
		}

		panel.Style(s.Width(s.Fill), s.Height(h), s.Padding(0, 24, 10), s.Gap(6))
	} else {

		panel.Style(s.Width(332), s.Height(s.Fill), s.Shrink(0), s.Padding(0, 24, 22), s.Gap(10))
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
		drag := ui.Row().Key("a11y-stage-drag").Style(s.Width(s.Fill), s.Height(dragH), s.NoShrink(true))
		if topBand > 0 {
			drag.DragWindow()
		}

		ui.Column().Key("a11y-stage-center").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Justify(s.Center), s.Gap(10)).Children(func() {
			renderAccessibilityPreviewCard(k, p, tr, compact)
			if !compact {
				renderAccessibilitySummaryRow(k, p, tr)
			}
		})

		if !compact {

			k.Text(tr("将自动打开系统设置，拖入 Unic 图标即可"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("a11y-stage-caption").
				Style(s.FontSize(11.5)).Style(s.TextColor(p.textSub)).Style(s.TextAlign(s.Center)).Style(s.Width(s.Fill))
		}
	})
}

func paintAccessibilityBackdrop(panel ui.Element, k desktopkit.Kit) {
	panel.Draw(func(pt *ui.Painter, rc ui.Rect) {
		from, to := s.RGB(246, 247, 250), s.RGB(239, 241, 246)
		if k.Dark {
			from, to = s.RGB(23, 24, 30), s.RGB(16, 17, 22)
		}
		pt.FillGradient(rc, ui.LinearGradient{From: from, To: to, Angle: 155, Oklab: true}, 0)
		glow := k.Color("accent-500").Alpha(.11)
		if k.Dark {
			glow = k.Color("accent-500").Alpha(.16)
		}
		pt.FillRadialGradient(rc, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .42},
			Radius: max(rc.W, rc.H) * .62,
			Stops:  []ui.GradientStop{{Color: glow, At: 0}, {Color: s.Transparent, At: 1}},
		}, 0)
		dotCol := s.RGBA(140, 146, 165, .25)
		if k.Dark {
			dotCol = s.RGBA(255, 255, 255, .09)
		}
		for y := rc.Y + 14; y < rc.Y+rc.H; y += 20 {
			for x := rc.X + 14; x < rc.X+rc.W; x += 20 {
				pt.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, dotCol, 1)
			}
		}
	})
}

func renderAccessibilityPreviewCard(k desktopkit.Kit, p setupColors, tr func(string) string, compact bool) {

	card := ui.Column().Key("a11y-preview-card").Style(s.Width(s.Fill), s.Padding(14), s.Radius(12), s.Gap(12), s.Background(p.card), s.BorderWidth(1), s.BorderColor(p.accentEdge))
	card.Draw(func(pt *ui.Painter, rc ui.Rect) {
		pt.Shadow(rc, 12, 0, 8, 22, 0, p.shadowFloat)
	})
	card.Children(func() {
		ui.Row().Key("a11y-preview-head").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			k.Icon(desktopkit.IconKeyboard, 14).Style(s.TextColor(p.accentInk))
			k.Text(tr("一步完成开启"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				Style(s.FontSize(12)).Style(s.Grow(1)).Style(s.MinWidth(0)).Style(s.SingleLine(true))

			ui.Box().Key("a11y-kbd").Style(s.Padding(2, 6), s.Radius(5), s.Background(p.inset), s.BorderWidth(1), s.BorderColor(p.cardBorder), s.NoShrink(true)).Children(func() {
				k.Text("⌘⌃V", desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true, Emphasized: true}).
					Style(s.FontSize(10.5)).Style(s.TextColor(p.textSub))
			})
		})

		dropH, miniLogo := float32(62), float32(46)
		if compact {
			dropH, miniLogo = 46, 38
		}

		ui.Row().Key("a11y-mini-drag").Style(s.Width(s.Fill), s.Padding(10), s.Radius(10), s.Gap(10), s.Align(s.Center), s.Background(p.cardSubtle), s.BorderWidth(1), s.BorderColor(p.cardBorder)).Children(func() {

			dropBox := ui.Column().Key("a11y-mini-drop").Style(s.Grow(1), s.MinWidth(0), s.Height(dropH), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Gap(2), s.Background(p.inset))
			dropBox.Draw(func(pt *ui.Painter, rc ui.Rect) {
				drawDashedRoundedRect(pt, rc, 7, 1.5, p.accentEdge)
			})
			dropBox.Children(func() {
				k.Text(tr("辅助功能"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
					Style(s.FontSize(11)).Style(s.TextColor(p.accentInk)).Style(s.NoWrap(true))
				k.Text(tr("拖到这里"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
					Style(s.FontSize(10)).Style(s.TextColor(p.accentInk.Alpha(.78))).Style(s.NoWrap(true))
			})

			ui.Box().Key("a11y-mini-arrow").Style(s.Width(20), s.Height(20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				k.Icon(desktopkit.IconBack, 16).Style(s.TextColor(k.Color("accent-500")))
			})

			brandLogo(k, miniLogo, 10, true)
		})
	})
}

func renderAccessibilitySummaryRow(k desktopkit.Kit, p setupColors, tr func(string) string) {

	ui.Row().Key("a11y-summary-row").Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(10), s.Gap(9), s.Align(s.Center), s.Background(p.card), s.BorderWidth(1), s.BorderColor(p.cardBorder)).Children(func() {

		iconTile(k, 26, 7, p.okBg, p.okFg, desktopkit.IconCheck, 13)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			k.Text(tr("选中历史，直接粘贴"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				Style(s.FontSize(12)).Style(s.SingleLine(true))
			k.Text(tr("无需再手动按 ⌘V"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
				Style(s.FontSize(10.8)).Style(s.TextColor(p.textMuted)).Style(s.SingleLine(true))
		})
	})
}

func renderAccessibilityAction(k desktopkit.Kit, p setupColors, m Model, a Actions, tr func(string) string, compact bool, topBand float32) {
	col := ui.Column().Key("a11y-action").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Justify(s.SpaceBetween))
	if compact {

		col.Style(s.Width(s.Fill), s.Padding(14, 28, 16), s.Gap(10))
	} else {

		col.Style(s.Height(s.Fill), s.Padding(28, 36, 26), s.Gap(14))
	}

	col.Children(func() {
		if !compact && topBand > 0 {
			ui.Box().Key("a11y-action-drag").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(topBand)).DragWindow()
		}

		ui.Column().Key("a11y-action-top").Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
			renderAccessibilityCrumbs(k, p, m.AccessibilityGranted, compact, tr)
			renderAccessibilityHeader(k, p, m.AccessibilityGranted, m.AccessibilityDismissed, compact, tr)
			renderAccessibilityBody(k, p, m.AccessibilityGranted, compact, tr)
		})

		ui.Row().Key("a11y-cta-row").Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			if m.AccessibilityGranted {
				actionButton(k, "a11y-enter", tr("开始使用"), desktopkit.Primary, desktopkit.SizeLarge, m.Entering, m.Entering, a.Enter)
			} else {
				openLabel := tr("去开启")
				if m.AccessibilityDismissed {
					openLabel = tr("重新开启")
				}
				actionButton(k, "a11y-open", openLabel, desktopkit.Primary, desktopkit.SizeLarge, m.Entering, false, a.StartAccessibilityGuide)
				actionButton(k, "a11y-skip", tr("以后再说"), desktopkit.Link, desktopkit.SizeMedium, m.Entering, m.Entering, a.SkipAccessibility)
			}
			if m.Entering {

				k.Text(tr("正在启动应用…"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("a11y-starting").Style(s.FontSize(12)).Style(s.TextColor(p.textSub))
			}
		})
	})
}

func renderAccessibilityHeader(k desktopkit.Kit, p setupColors, granted, dismissed, compact bool, tr func(string) string) {
	logoSize, brandGapBottom := float32(42), float32(14)
	headSize, subMarginBottom := float32(24), float32(20)
	if compact {
		logoSize, brandGapBottom = 32, 8
		headSize, subMarginBottom = 20, 12
	}

	ui.Row().Key("a11y-brand-row").Style(s.Gap(10), s.Align(s.Center)).Style(s.Margin(0, 0, brandGapBottom)).Children(func() {

		brandLogo(k, logoSize, 9, true)
		switch {
		case granted:

			statusPill(k, p, pillPositive, tr("已开启"), true)
		case dismissed:

			statusPill(k, p, pillWarning, tr("未开启"), true)
		default:

			statusPill(k, p, pillNeutral, tr("可选"), false)
		}
	})

	headingText := tr("开启自动粘贴")
	subText := tr("开启辅助功能后，选中剪贴板记录即可直接粘贴。")
	if granted {
		headingText = tr("已准备就绪")
		subText = tr("现在按 ⌘⌃V，选中历史记录即可直接粘贴。")
	}

	k.Text(headingText, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("a11y-heading").
		Style(s.FontSize(headSize)).Style(s.LetterSpacing(-0.3))
	k.Text(subText, desktopkit.TextProps{}).Key("a11y-sub").
		Style(s.FontSize(13)).Style(s.TextColor(p.textSub)).Style(s.Margin(6, 0, subMarginBottom))
}

func renderAccessibilityBody(k desktopkit.Kit, p setupColors, granted, compact bool, tr func(string) string) {
	if granted {

		ui.Row().Key("a11y-granted-card").Style(s.Width(s.Fill), s.Padding(13, 14), s.Radius(11), s.Gap(12), s.Align(s.Center), s.Background(p.okBg), s.BorderWidth(1), s.BorderColor(p.okEdge)).Children(func() {

			iconTile(k, 34, 9, p.okDot, k.Color("text-white"), desktopkit.IconCheck, 17)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				k.Text(tr("辅助功能已开启"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
					Style(s.FontSize(13)).Style(s.TextColor(p.okFg))
				k.Text(tr("按 ⌘⌃V 选中历史记录即可直接粘贴。"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
					Style(s.FontSize(11.8)).Style(s.TextColor(p.okFg.Alpha(.88)))
			})
		})
		return
	}

	benGap, benMarginBottom := float32(10), float32(18)
	if compact {
		benGap, benMarginBottom = 7, 10
	}

	ui.Column().Key("a11y-benefits").Style(s.Width(s.Fill), s.Gap(benGap)).Style(s.Margin(0, 0, benMarginBottom)).Children(func() {

		renderBenefitItem(k, p, compact, desktopkit.IconCopy, tr("一键直接粘贴"), tr("按 ⌘⌃V 选中内容，直接上屏"))

		renderBenefitItem(k, p, compact, desktopkit.IconSend, tr("拖入图标即开启"), tr("跟随系统设置浮窗引导，不用翻找目录"))
	})

	ui.Row().Key("a11y-privacy").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		k.Icon(desktopkit.IconLock, 13).Style(s.TextColor(p.textMuted))
		k.Text(tr("仅用于自动粘贴，不读取屏幕内容。"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			Style(s.FontSize(11.5)).Style(s.TextColor(p.textMuted))
	})
}

func renderAccessibilityCrumbs(k desktopkit.Kit, p setupColors, granted, compact bool, tr func(string) string) {
	marginBottom := float32(18)
	if compact {
		marginBottom = 10
	}

	ui.Row().Key("a11y-crumbs").Style(s.Gap(6), s.Align(s.Center)).Style(s.Margin(0, 0, marginBottom)).Children(func() {

		crumbItem(k, p, tr("欢迎"), "done")
		k.Text("/", desktopkit.TextProps{Role: desktopkit.RoleCaption}).Style(s.FontSize(11)).Style(s.TextColor(p.textMuted))
		if granted {

			crumbItem(k, p, tr("辅助功能"), "done")
		} else {

			crumbItem(k, p, tr("辅助功能"), "active")
		}
		k.Text("/", desktopkit.TextProps{Role: desktopkit.RoleCaption}).Style(s.FontSize(11)).Style(s.TextColor(p.textMuted))
		if granted {

			crumbItem(k, p, tr("完成"), "active")
		} else {

			crumbItem(k, p, tr("完成"), "pending")
		}
	})
}

func crumbItem(k desktopkit.Kit, p setupColors, label, state string) {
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
	ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {

		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotCol), s.NoShrink(true)).AccessHidden(true)
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: emph}).
			Style(s.FontSize(11)).Style(s.TextColor(ink)).Style(s.NoWrap(true))
	})
}

func renderBenefitItem(k desktopkit.Kit, p setupColors, compact bool, icon desktopkit.IconName, title, desc string) {
	padV, padH := float32(11), float32(13)
	if compact {
		padV, padH = 8, 11
	}

	ui.Row().Style(s.Width(s.Fill), s.Padding(padV, padH), s.Radius(10), s.Gap(11), s.Align(s.Center), s.Background(p.cardSubtle), s.BorderWidth(1), s.BorderColor(p.cardBorder)).Children(func() {

		iconTile(k, 28, 7, p.accentSoft, p.accentInk, icon, 14)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				Style(s.FontSize(13)).Style(s.SingleLine(true))
			k.Text(desc, desktopkit.TextProps{Role: desktopkit.RoleCaption}).
				Style(s.FontSize(12)).Style(s.TextColor(p.textSub)).Style(s.SingleLine(true))
		})
	})
}

// drawDashedRoundedRect paints a clean dashed border using short line segments
// along all four sides, matching the prototype's dashed drop-target well.
func drawDashedRoundedRect(pt *ui.Painter, rc ui.Rect, radius, stroke float32, col s.Color) {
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
