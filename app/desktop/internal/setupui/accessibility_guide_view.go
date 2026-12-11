package setupui

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

const (
	guidePanelWidth  = 274
	guidePanelHeight = 316
	guidePanelGap    = 14
)

// GuideDockSide indicates which side of System Settings the floating guide
// window is docked on.
type GuideDockSide string

const (
	GuideDockRight GuideDockSide = "right"
	GuideDockLeft  GuideDockSide = "left"
)

// GuideRect represents screen-space window bounds in DIPs (top-left origin).
type GuideRect struct {
	X, Y, W, H int
}

// GuidePlacement describes the computed floating guide window position and dock side.
type GuidePlacement struct {
	X, Y     int
	DockSide GuideDockSide
}

// computeGuidePlacement docks the floating guide beside the System Settings
// window (14px to the right by default, automatically flipping to the left
// when right-side screen space is insufficient), vertically centered and
// clamped within workArea.
func computeGuidePlacement(settings, workArea GuideRect, hudW, hudH int) GuidePlacement {
	const edgeMargin = 10
	spaceRight := (workArea.X + workArea.W) - (settings.X + settings.W + guidePanelGap)
	spaceLeft := (settings.X - guidePanelGap) - workArea.X

	var side GuideDockSide
	var x int
	if spaceRight >= hudW+edgeMargin || spaceRight >= spaceLeft {
		side = GuideDockRight
		x = min(workArea.X+workArea.W-hudW-edgeMargin, settings.X+settings.W+guidePanelGap)
	} else {
		side = GuideDockLeft
		x = max(workArea.X+edgeMargin, settings.X-hudW-guidePanelGap)
	}

	y := settings.Y + (settings.H-hudH)/2
	maxY := workArea.Y + workArea.H - hudH - edgeMargin
	if y > maxY {
		y = maxY
	}
	if y < workArea.Y+edgeMargin {
		y = workArea.Y + edgeMargin
	}
	return GuidePlacement{X: x, Y: y, DockSide: side}
}

// GuideModel holds the render state for the floating accessibility companion HUD.
type GuideModel struct {
	Colors   *boardui.ColorTheme
	Language string
	DockSide GuideDockSide
	AppPath  string
	Granted  bool
	Dragging bool
}

// GuideActions wires user interactions on the floating guide HUD.
type GuideActions struct {
	Close     func()
	Skip      func()
	Return    func()
	DragStart func()
	DragDone  func(transfer.Result)
}

var cachedDragPreview = sync.OnceValue(func() image.Image {
	src, err := png.Decode(bytes.NewReader(appicons.MacPNG))
	if err != nil {
		return nil
	}
	return scaleRGBA(src, 66, 66)
})

func scaleRGBA(src image.Image, w, h int) *image.RGBA {
	sb := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if sb.Dx() == w && sb.Dy() == h {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)
		return dst
	}
	for y := range h {
		sy := sb.Min.Y + y*sb.Dy()/h
		for x := range w {
			sx := sb.Min.X + x*sb.Dx()/w
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// RenderAccessibilityGuide renders the BoardUI floating companion HUD.
func RenderAccessibilityGuide(model GuideModel, actions GuideActions) {
	renderAccessibilityGuide(func() GuideModel { return model }, actions)
}

func renderAccessibilityGuide(read func() GuideModel, actions GuideActions) {
	c := ui.Current()
	model := ui.Untrack(read)
	granted := ui.NewMemo(func() bool { return read().Granted })
	dragging := ui.NewMemo(func() bool { return read().Dragging })
	pointLeft := ui.NewMemo(func() bool { return read().DockSide != GuideDockLeft })
	tr := func(text string) string { return i18n.Translate(model.Language, text) }

	ui.DynamicOn(func() bool { return c.Theme().Dark }, func(dark bool) {
		k := desktopkit.Kit{Dark: dark, Colors: model.Colors}
		p := paletteFor(k)
		hudBg := style.RGBA(255, 255, 255, .94)
		hudBorder := style.RGBA(17, 17, 22, .11)
		if dark {
			hudBg = style.RGBA(28, 29, 36, .94)
			hudBorder = style.RGBA(255, 255, 255, .13)
		}
		separator := style.Of(style.Width(style.Fill), style.Height(1), style.Background(p.sep), style.NoShrink(true))

		k.UiRoot(func() {
			ui.Column().Key("guide-hud").Style(
				style.Width(style.Fill), style.Height(style.Fill), style.Radius(16),
				style.Overflow(style.Clip), style.Background(hudBg), style.BorderWidth(1), style.BorderColor(hudBorder),
			).Children(func() {
				renderGuideHeader(k, p, granted, actions.Close, tr)
				ui.Box().Style(separator)
				ui.Show(granted, func() {
					renderGuideGrantedBody(k, p, actions.Return, tr)
				}, func() {
					renderGuideDragBody(k, p, model.AppPath, dragging, pointLeft, actions, tr)
					ui.Box().Style(separator)
					renderGuideFooter(k, p, actions.Skip, tr)
				})
			})
		})
	})
}

func renderGuideHeader(k desktopkit.Kit, p setupColors, granted *ui.Memo[bool], onClose func(), tr func(string) string) {
	ui.Row().Key("guide-header").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(11, 14, 10)).Children(func() {
		ui.Row().Key("guide-brand").Style(style.Gap(7), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			brandLogo(k, 18, 4.5, false)
			k.Text("Unic", desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				Style(style.FontSize(12), style.NoWrap(true))
		})
		ui.Row().Key("guide-head-right").Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Show(granted, func() {
				statusPill(k, p, pillPositive, tr("已开启"), true)
			}, func() {
				statusPill(k, p, pillWarning, tr("待开启"), true)
			})
			closeBtn := ui.ButtonBase().Key("guide-close").Label(tr("关闭")).Style(
				style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center),
				style.Justify(style.Center), style.Hover(style.Background(p.inset)),
			).Children(func() {
				k.Icon(desktopkit.IconDismiss, 12).Style(style.TextColor(p.textMuted))
			})
			if onClose != nil {
				closeBtn.OnClick(onClose)
			}
		})
	})
}

func renderGuideGrantedBody(k desktopkit.Kit, p setupColors, onReturn func(), tr func(string) string) {
	ui.Column().Key("guide-success").Style(
		style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(18, 16, 16),
	).Children(func() {
		ui.Box().Key("guide-ok-badge").Style(
			style.Width(58), style.Height(58), style.Radius(16), style.Align(style.Center), style.Justify(style.Center),
			style.Background(p.okBg), style.BorderWidth(1.5), style.BorderColor(p.okEdge),
		).Children(func() {
			k.Icon(desktopkit.IconCheck, 26).Style(style.TextColor(p.okDot))
		})
		k.Text(tr("已开启"), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("guide-ok-title").
			Style(style.FontSize(15), style.Margin(12, 0, 4))
		k.Text(tr("正在返回 Unic…"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("guide-ok-sub").
			Style(style.FontSize(12), style.TextColor(p.textSub), style.Margin(0, 0, 14))
		retBtn := k.Button(tr("返回 Unic"), desktopkit.ButtonProps{
			Variant: desktopkit.Primary,
			Size:    desktopkit.SizeSmall,
		}).Key("guide-return").Style(style.Width(style.Fill), style.Height(34), style.Radius(9), style.Justify(style.Center))
		if onReturn != nil {
			retBtn.OnClick(onReturn)
		}
	})
}

func renderGuideDragBody(k desktopkit.Kit, p setupColors, appPath string, dragging, pointLeft *ui.Memo[bool], actions GuideActions, tr func(string) string) {
	ui.Column().Key("guide-drag-body").Style(
		style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(14, 16, 12),
	).Children(func() {
		title := func(label string) func() {
			return func() {
				k.Text(tr(label), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).
					Key("guide-title").Style(style.FontSize(14.5), style.TextAlign(style.Center))
			}
		}
		ui.Show(pointLeft, title("拖入左侧列表"), title("拖入右侧列表"))
		renderGuideDragWell(k, p, appPath, dragging, pointLeft, actions, tr)
		k.Text(tr("松手后验证密码或触控 ID 即可"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("guide-desc").
			Style(style.FontSize(11.5), style.TextColor(p.textSub), style.TextAlign(style.Center), style.Margin(11, 0, 0))
	})
}

func renderGuideDragWell(k desktopkit.Kit, p setupColors, appPath string, dragging, pointLeft *ui.Memo[bool], actions GuideActions, tr func(string) string) {
	well := ui.Column().Key("guide-drag-well").Style(
		style.Width(style.Fill), style.Radius(13), style.Align(style.Center), style.Gap(10),
		style.Background(p.cardSubtle), style.When(dragging.Get, style.Background(p.accentSoft)),
		style.Margin(12, 0, 0), style.Padding(16, 12, 14),
	)
	accent := k.Color("accent-500")
	well.Draw(func(pt *ui.Painter, rc ui.Rect) {
		glow := accent.Alpha(.11)
		pt.FillRadialGradient(rc, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .42},
			Radius: max(rc.W, rc.H) * .70,
			Stops:  []ui.GradientStop{{Color: glow, At: 0}, {Color: style.Transparent, At: 1}},
		}, 13)
		wellEdge := p.accentEdge
		if dragging.Peek() {
			wellEdge = accent
		}
		drawDashedRoundedRect(pt, rc, 13, 1.5, wellEdge)
	})
	ui.Watch(dragging.Get, func(_, _ bool) { well.Repaint() })
	well.Children(func() {
		renderGuideDraggableTile(k, appPath, dragging, actions, tr)
		ui.Show(pointLeft, func() {
			renderGuideDirectionHint(k, p, tr("按住拖进左侧"), true)
		}, func() {
			renderGuideDirectionHint(k, p, tr("按住拖进右侧"), false)
		})
	})
}

func renderGuideDraggableTile(k desktopkit.Kit, appPath string, dragging *ui.Memo[bool], actions GuideActions, tr func(string) string) {
	tile := brandLogo(k, 72, 17, true).Key("guide-drag-tile").Label(tr("按住拖入系统设置")).
		Style(style.Cursor(style.CursorGrab), style.When(dragging.Get, style.Opacity(.38)))
	if appPath == "" {
		return
	}
	tile.DragDataFrom(func() transfer.Data {
		data, err := transfer.FileData(appPath)
		if err != nil {
			return transfer.Data{}
		}
		if actions.DragStart != nil {
			actions.DragStart()
		}
		return data
	}, transfer.DragOptions{
		Operations: transfer.Copy,
		Preview:    cachedDragPreview(),
		Hotspot:    image.Pt(33, 33),
		Done:       actions.DragDone,
	})
}

func renderGuideDirectionHint(k desktopkit.Kit, p setupColors, hintText string, pointLeft bool) {
	ui.Row().Key("guide-dir-hint").Style(style.Gap(5), style.Align(style.Center)).Children(func() {
		if pointLeft {
			k.Icon(desktopkit.IconBack, 14).Style(style.TextColor(p.accentInk))
		}
		k.Text(hintText, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("guide-hint-label").
			Style(style.FontSize(11.5), style.TextColor(p.accentInk), style.NoWrap(true))
		if !pointLeft {
			k.Icon(desktopkit.IconChevronRight, 14).Style(style.TextColor(p.accentInk))
		}
	})
}

func renderGuideFooter(k desktopkit.Kit, p setupColors, onSkip func(), tr func(string) string) {
	ui.Row().Key("guide-footer").Style(style.Width(style.Fill), style.Padding(9, 14), style.Align(style.Center)).Children(func() {
		k.Text(tr("也可点左下角 + 添加"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			Style(style.FontSize(11), style.TextColor(p.textMuted), style.Grow(1), style.MinWidth(0), style.NoWrap(true))
		skipBtn := k.Button(tr("跳过"), desktopkit.ButtonProps{
			Variant: desktopkit.Link,
			Size:    desktopkit.SizeSmall,
		}).Key("guide-skip")
		if onSkip != nil {
			skipBtn.OnClick(onSkip)
		}
	})
}
