package setupui

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"sync"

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

// RenderAccessibilityGuide renders the 1:1 BoardUI floating companion HUD
// matching prototype/setup-accessibility-guide.html.
func RenderAccessibilityGuide(c *ui.Context, m GuideModel, a GuideActions) {
	k := desktopkit.Kit{Dark: c.Theme().Dark, Colors: m.Colors}
	p := paletteFor(k)
	tr := func(s string) string { return i18n.Translate(m.Language, s) }

	hudBg := ui.RGBA(255, 255, 255, .94)
	hudBorder := ui.RGBA(17, 17, 22, .11)
	if k.Dark {
		hudBg = ui.RGBA(28, 29, 36, .94)
		hudBorder = ui.RGBA(255, 255, 255, .13)
	}

	k.UiRoot(c, func() {
		ui.Column(c.Key("guide-hud")).Fill().Radius(16).Clip().
			Background(hudBg).Border(1, hudBorder).Children(func() {
			renderGuideHeader(c, k, p, m.Granted, a.Close, tr)
			ui.Box(c).FillWidth().Height(1).Background(p.sep).Shrink(0)
			if m.Granted {
				renderGuideGrantedBody(c, k, p, a.Return, tr)
				return
			}
			renderGuideDragBody(c, k, p, m, a, tr)
			ui.Box(c).FillWidth().Height(1).Background(p.sep).Shrink(0)
			renderGuideFooter(c, k, p, a.Skip, tr)
		})
	})
}

func renderGuideHeader(c *ui.Context, k desktopkit.Kit, p setupColors, granted bool, onClose func(), tr func(string) string) {
	ui.Row(c.Key("guide-header")).FillWidth().Padding(11, 14, 10).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("guide-brand")).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			brandLogo(c.Key("guide-mini-logo"), k, 18, 4.5, false)
			k.Text(c, "Unic", desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
				FontSize(12).SingleLine()
		})
		ui.Row(c.Key("guide-head-right")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if granted {
				statusPill(c.Key("guide-status"), k, p, pillPositive, tr("已开启"), true)
			} else {
				statusPill(c.Key("guide-status"), k, p, pillWarning, tr("待开启"), true)
			}
			closeBtn := ui.ButtonBase(c.Key("guide-close")).Label(tr("关闭")).
				Size(22, 22).Radius(6).Center()
			if closeBtn.Hovered() {
				closeBtn.Background(p.inset)
			}
			closeBtn.Children(func() {
				k.Icon(c, desktopkit.IconDismiss, 12).TextColor(p.textMuted)
			})
			if closeBtn.Clicked() && onClose != nil {
				onClose()
			}
		})
	})
}

func renderGuideGrantedBody(c *ui.Context, k desktopkit.Kit, p setupColors, onReturn func(), tr func(string) string) {
	ui.Column(c.Key("guide-success")).Grow(1).FillWidth().Padding(18, 16, 16).
		AlignItems(ui.Center).Justify(ui.Center).Gap(0).Children(func() {
		ui.Box(c.Key("guide-ok-badge")).Size(58, 58).Radius(16).Center().
			Background(p.okBg).Border(1.5, p.okEdge).Children(func() {
			k.Icon(c, desktopkit.IconCheck, 26).TextColor(p.okDot)
		})
		k.Text(c.Key("guide-ok-title"), tr("已开启"), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).
			FontSize(15).Margin(12, 0, 4)
		k.Text(c.Key("guide-ok-sub"), tr("正在返回 Unic…"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			FontSize(12).TextColor(p.textSub).Margin(0, 0, 14)
		retBtn := k.Button(c.Key("guide-return"), tr("返回 Unic"), desktopkit.ButtonProps{
			Variant: desktopkit.Primary,
			Size:    desktopkit.SizeSmall,
		}).FillWidth().Height(34).Radius(9).Justify(ui.Center)
		if retBtn.Clicked() && onReturn != nil {
			onReturn()
		}
	})
}

func renderGuideDragBody(c *ui.Context, k desktopkit.Kit, p setupColors, m GuideModel, a GuideActions, tr func(string) string) {
	titleText := tr("拖入左侧列表")
	hintText := tr("按住拖进左侧")
	pointLeft := true
	if m.DockSide == GuideDockLeft {
		titleText = tr("拖入右侧列表")
		hintText = tr("按住拖进右侧")
		pointLeft = false
	}

	ui.Column(c.Key("guide-drag-body")).Grow(1).FillWidth().Padding(14, 16, 12).
		AlignItems(ui.Center).Justify(ui.Center).Gap(0).Children(func() {
		k.Text(c.Key("guide-title"), titleText, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).
			FontSize(14.5).TextAlign(ui.Center)
		renderGuideDragWell(c, k, p, m, a, hintText, pointLeft, tr)
		k.Text(c.Key("guide-desc"), tr("松手后验证密码或触控 ID 即可"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			FontSize(11.5).TextColor(p.textSub).TextAlign(ui.Center).Margin(11, 0, 0)
	})
}

func renderGuideDragWell(c *ui.Context, k desktopkit.Kit, p setupColors, m GuideModel, a GuideActions, hintText string, pointLeft bool, tr func(string) string) {
	wellBg := p.cardSubtle
	wellEdge := p.accentEdge
	if m.Dragging {
		wellBg = p.accentSoft
		wellEdge = k.Color("accent-500")
	}
	well := ui.Column(c.Key("guide-drag-well")).FillWidth().Margin(12, 0, 0).
		Padding(16, 12, 14).Radius(13).AlignItems(ui.Center).Gap(10).Background(wellBg)
	well.Draw(func(pt *ui.Painter, rc ui.Rect) {
		glow := k.Color("accent-500").Alpha(.11)
		pt.FillRadialGradient(rc, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .42},
			Radius: max(rc.W, rc.H) * .70,
			Stops:  []ui.GradientStop{{Color: glow, At: 0}, {Color: ui.Transparent, At: 1}},
		}, 13)
		drawDashedRoundedRect(pt, rc, 13, 1.5, wellEdge)
	})
	well.Children(func() {
		renderGuideDraggableTile(c, k, m, a, tr)
		renderGuideDirectionHint(c, k, p, hintText, pointLeft)
	})
}

func renderGuideDraggableTile(c *ui.Context, k desktopkit.Kit, m GuideModel, a GuideActions, tr func(string) string) {
	tile := brandLogo(c.Key("guide-drag-tile"), k, 72, 17, true).
		Label(tr("按住拖入系统设置")).
		Cursor(ui.CursorGrab)
	if m.Dragging {
		tile.Opacity(.38)
	}
	if m.AppPath == "" {
		return
	}
	tile.DragDataFrom(func() transfer.Data {
		if a.DragStart != nil {
			a.DragStart()
		}
		data, err := transfer.FileData(m.AppPath)
		if err != nil {
			return transfer.Data{}
		}
		return data
	}, transfer.DragOptions{
		Operations: transfer.Copy,
		Preview:    cachedDragPreview(),
		Hotspot:    image.Pt(33, 33),
		Done:       a.DragDone,
	})
}

func renderGuideDirectionHint(c *ui.Context, k desktopkit.Kit, p setupColors, hintText string, pointLeft bool) {
	icon := desktopkit.IconBack
	if !pointLeft {
		icon = desktopkit.IconChevronRight
	}
	ui.Row(c.Key("guide-dir-hint")).Gap(5).AlignItems(ui.Center).Children(func() {
		if pointLeft {
			k.Icon(c, icon, 14).TextColor(p.accentInk)
		}
		k.Text(c.Key("guide-hint-label"), hintText, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
			FontSize(11.5).TextColor(p.accentInk).NoWrap()
		if !pointLeft {
			k.Icon(c, icon, 14).TextColor(p.accentInk)
		}
	})
}

func renderGuideFooter(c *ui.Context, k desktopkit.Kit, p setupColors, onSkip func(), tr func(string) string) {
	ui.Row(c.Key("guide-footer")).FillWidth().Padding(9, 14).AlignItems(ui.Center).Children(func() {
		k.Text(c, tr("也可点左下角 + 添加"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
			FontSize(11).TextColor(p.textMuted).Grow(1).MinWidth(0).SingleLine()
		skipBtn := k.Button(c.Key("guide-skip"), tr("跳过"), desktopkit.ButtonProps{
			Variant: desktopkit.Link,
			Size:    desktopkit.SizeSmall,
		})
		if skipBtn.Clicked() && onSkip != nil {
			onSkip()
		}
	})
}
