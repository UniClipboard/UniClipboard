package desktopui

import (
	"fmt"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
)

func (p *quickPanelState) imagePreview(k desktopkit.Kit, a qpPalette, e qpEntry) {
	if p.imageID != e.id {
		p.imageID = e.id
		p.actualSize = false
		p.imagePan = ui.Point{}
		p.imageDragging = false
	}
	img := ui.NewMemo(func() browse.Preview {
		p.observePanel()
		return p.quickImage(e)
	})
	stage := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip), s.Background(a.muted)).Label(e.title)
	hovered := ui.NewSignal(false)
	stage.OnHover(hovered.Set)
	actualSize := func() bool {
		p.observePanel()
		return p.actualSize && img.Get().ShowsOriginalSize()
	}
	toggle := func() {
		p.actualSize = !p.actualSize
		p.imagePan = ui.Point{}
		p.imageDragging = false
		p.update()
	}
	stage.OnPointer(func(ev ui.PointerEvent) {
		p.handleImagePreviewPointer(ev, img.Peek(), stage, e, toggle)
	})
	stage.Children(func() {
		opacity := ui.AnimateTo(func() float32 {
			if hovered.Get() {
				return 1
			}
			return 0
		}, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true})
		ui.DynamicOn(img.Get, func(current browse.Preview) {
			p.renderImagePreviewStage(k, a, e, current, actualSize, toggle, opacity.Get)
		})
	})
	if e.kind == panelmodel.File {
		if caption := qpSingleFileName(e); caption != "" {
			ui.Row().Key("img-file-caption").Style(s.Height(30), s.NoShrink(true), s.Padding(0, 12), s.Gap(6), s.BorderColor(a.border), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				k.Icon(desktopkit.IconFile, 13).Style(s.TextColor(a.quiet))
				ui.Text(caption).Style(s.FontSize(p.scaledPanelText(11.5)), s.TextColor(a.quiet), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
		}
	}
	p.renderQuickImageQR(k, e)
	p.renderSatelliteTags(k, a, e)
}

func (p *quickPanelState) handleImagePreviewPointer(ev ui.PointerEvent, current browse.Preview, stage ui.Element, e qpEntry, toggle func()) {
	if current.Source == nil || ev.Button != 0 {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Clicks == 2 && current.ShowsOriginalSize() {
			toggle()
			return
		}
		if p.actualSize {
			p.imageDragging = true
			p.imageDragStart = ev.Window
			p.imagePanStart = p.imagePan
		}
	case ui.PointerMove:
		if p.imageDragging {
			width, height := p.quickImageSize(e)
			bounds := stage.Bounds()
			maxX, maxY := max(0, (width-bounds.W)/2), max(0, (height-bounds.H)/2)
			p.imagePan = ui.Point{
				X: max(-maxX, min(maxX, p.imagePanStart.X+ev.Window.X-p.imageDragStart.X)),
				Y: max(-maxY, min(maxY, p.imagePanStart.Y+ev.Window.Y-p.imageDragStart.Y)),
			}
			p.update()
		}
	case ui.PointerRelease, ui.PointerCancel:
		p.imageDragging = false
	}
}

func (p *quickPanelState) renderImagePreviewMetadata(k desktopkit.Kit, a qpPalette, e qpEntry, current browse.Preview, width, height float32, opacity func() float32) {
	format := "PNG"
	if e.kind == panelmodel.File {
		if ext := qpFileExtensionBadge(e); ext != "" {
			format = ext
		}
	} else if current.MediaType() != "" {
		format = strings.ToUpper(strings.TrimPrefix(current.MediaType(), "image/"))
	}
	meta := fmt.Sprintf(p.tr("%.0f × %.0f · PNG · 来自 %s"), width, height, e.source)
	if format != "PNG" {
		meta = strings.Replace(meta, " · PNG · ", " · "+format+" · ", 1)
	}
	ui.Row().Style(s.Position(s.Absolute), s.Top(12), s.Left(12), s.Padding(5, 8), s.Radius(6), s.Gap(5), s.Align(s.Center), s.Background(a.background), s.Opacity(opacity)).Children(func() {
		if e.sourceAppName != "" {
			if e.sourceAppIcon != nil {
				ui.Image(func() ui.ImageSource { return e.sourceAppIcon }).Fit(ui.Contain).Key("img-prev-app-ico").Style(s.Width(14), s.Height(14), s.Radius(3.5), s.NoShrink(true)).AccessHidden(true)
			} else {
				k.Icon(desktopkit.IconPackage, 11).Style(s.TextColor(a.quiet))
			}
			ui.Text(e.sourceAppName+" ·").Key("img-prev-app-name").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(a.foreground), s.SingleLine(true))
		}
		ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.quiet))
	})
}

func (p *quickPanelState) renderImagePreviewStage(k desktopkit.Kit, a qpPalette, e qpEntry, current browse.Preview, actualSize func() bool, toggle func(), opacity func() float32) {
	if current.Source == nil {
		if e.previewError != "" {
			p.telemetry.onPreviewReady(e.id)
			ui.Text(p.tr(e.previewError)).Style(s.FontSize(12), s.TextColor(a.quiet), s.Padding(14))
		} else {
			k.ShimmerBox(0).Key("img-preview-skel").Style(s.Width(s.Fill), s.Height(s.Fill))
		}
		return
	}
	p.telemetry.onPreviewReady(e.id)
	width, height := p.quickImageSize(e)
	ui.Show(actualSize, func() {
		current.Element().Style(s.Width(width), s.Height(height), s.Position(s.Absolute), s.Left(s.Percent(50)), s.Top(s.Percent(50)), s.Margin(func() s.Edges {
			p.observePanel()
			return s.Edges{Top: -height/2 + p.imagePan.Y, Left: -width/2 + p.imagePan.X}
		}))
	}, func() {
		current.Element().Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill)).Label(e.title)
	})

	p.renderImagePreviewMetadata(k, a, e, current, width, height, opacity)
	if current.ShowsOriginalSize() {
		label := func() string {
			if actualSize() {
				return p.tr("完整显示")
			}
			return p.tr("原始尺寸")
		}
		ui.ButtonBase().Key("zoom").Label(label).Disabled(func() bool { return opacity() <= 0 }).KeepFocus().
			Style(s.Position(s.Absolute), s.Right(12), s.Bottom(12), s.Height(28), s.Padding(0, 10), s.Radius(6), s.Background(a.background), s.Opacity(opacity)).
			Children(func() { ui.Text(label).Style(s.FontSize(12)) }).OnClick(toggle)
	}
}
