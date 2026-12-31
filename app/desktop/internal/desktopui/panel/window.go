package panel

import (
	"math"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

const (
	qpPanelWidth             = 380
	qpPanelHeight            = 366
	qpSatellitePreviewWidth  = 400
	qpSatelliteMenuWidth     = 380
	qpSatelliteImageHeight   = 310
	qpSatelliteDefaultHeight = 240
	qpSatelliteMinHeight     = 104
	qpSatelliteMaxHeight     = 480
	qpSatelliteBorder        = 1
	qpSatelliteMenuPad       = 12
	qpSatelliteMenuListPad   = 6
	qpSatelliteMenuRowHeight = 30
	qpSatelliteMenuSepHeight = 9
	qpSatelliteMenuRowGap    = 2
	qpSatelliteHeaderPadTop  = 12
	qpSatelliteHeaderPadSide = 16
	qpSatelliteHeaderPadBot  = 8
	qpSatelliteBodyPadTop    = 4
	qpSatelliteBodyPadSide   = 16
	qpSatelliteBodyPadBot    = 16
	qpSatelliteBodyGap       = 8
	qpSatelliteFileIconSize  = 24
	qpSatelliteFileRowGap    = 8
	qpSearchRowHeight        = 48
	qpSuggestFlyoutWidth     = 248
	qpSuggestHeaderHeight    = 22
	qpSuggestRowHeight       = 30
	qpSuggestRowGap          = 1
	qpSuggestPad             = 6
	qpSuggestMoreHeight      = 22
	qpSuggestMaxVisible      = 5
	qpSuggestGap             = 8
)

type qpSatelliteSizeKey struct {
	windowZoom      int
	textZoom        int
	language        string
	stableSatellite bool
	menu            string
	menuReturn      string
	actionRows      int
	actionSeps      int
	multi           bool
	multiCount      int
	multiCanMerge   bool
	multiReason     string
	entryID         string
	entryKind       panelmodel.Kind
	entryAge        string
	entrySrc        string
	entryAppName    string
	entryHasAppIcon bool
	entryTitle      string
	entryText       string
	entryTags       string
	hasImage        bool
	smartKind       string
	smartRev        uint64
	smartHasQR      bool
	smartHasOG      bool
}

func (p *View) satelliteSizeKey() qpSatelliteSizeKey {
	key := qpSatelliteSizeKey{
		windowZoom:      p.windowZoom,
		textZoom:        p.textZoom,
		language:        p.live.binding.Browse.CurrentLanguage(),
		stableSatellite: p.stableSatellite,
		menu:            p.menu,
	}
	if p.menu != "" {
		key.menuReturn = p.menuReturn
		actions := p.actions()
		key.actionRows = len(actions)
		for _, act := range actions {
			if act.separatorBefore {
				key.actionSeps++
			}
		}
		return key
	}
	if p.inMultiSelect() {
		key.multi = true
		items := p.multiSelectedEntries()
		key.multiCount = len(items)
		if len(items) > 0 {
			key.multiCanMerge, key.multiReason = p.mergeEligibility()
		}
		return key
	}
	if e := p.previewEntry(); e != nil {
		key.entryID = e.id
		key.entryKind = e.kind
		key.entryAge = e.age
		key.entrySrc = e.source
		key.entryAppName = e.sourceAppName
		key.entryHasAppIcon = e.sourceAppIcon != nil
		key.entryTitle = e.title
		key.entryText = e.text
		key.entryTags = p.quickEntryTagsKey(*e)
		key.hasImage = p.quickHasImagePreview(*e)
		if v, ok := p.quickEntry(e.id); ok {
			key.smartKind = v.SmartPreviewKind()
			key.smartRev = v.PreviewRevision
			key.smartHasQR = v.QRPreview != ""
			key.smartHasOG = v.LinkPreview != nil && v.LinkPreview.Thumbnail != nil && v.LinkPreview.Thumbnail.Bitmap != nil
		}
	}
	return key
}

func (p *View) SatelliteSize() (width, height int) {
	scale := desktopkit.ZoomScale(p.windowZoom)
	minHeight := max(1, int(math.Ceil(float64(qpSatelliteMinHeight*scale))))
	maxHeight := max(minHeight, int(math.Ceil(float64(qpSatelliteMaxHeight*scale))))

	if p.menu == "" && p.stableSatellite {
		width = max(1, int(math.Round(float64(qpSatellitePreviewWidth*scale))))
		if p.inMultiSelect() {
			return width, maxHeight
		}
		height = max(minHeight, min(maxHeight, int(math.Round(float64(qpPanelHeight*scale)))))
		return width, height
	}

	key := p.satelliteSizeKey()
	if p.measureText == nil && p.satelliteMeasuredOK && p.satelliteMeasuredKey == key {
		return p.satelliteMeasuredW, p.satelliteMeasuredH
	}

	measure := func() {
		width, height = p.computeSatelliteSize(scale, minHeight, maxHeight)
		if p.measureText != nil {
			p.satelliteMeasuredKey = key
			p.satelliteMeasuredW = width
			p.satelliteMeasuredH = height
			p.satelliteMeasuredOK = true
		}
	}
	// Measure before showing the Windows flyout. Animating from an estimated
	// height leaves a strip of bare Acrylic while DWM resizes the surface.
	if m := p.panelMount; runtime.GOOS == "windows" && m != nil && m.window != nil && p.measureText == nil {
		p.withPanelTextMeasure(m.context, measure)
	} else {
		measure()
	}
	return width, height
}

func (p *View) computeSatelliteSize(scale float32, minHeight, maxHeight int) (width, height int) {
	textScale := desktopkit.ZoomScale(p.textZoom)

	if p.menu != "" {
		return p.menuSize(scale, textScale, minHeight, maxHeight)
	}

	width = max(1, int(math.Round(float64(qpSatellitePreviewWidth*scale))))
	if p.inMultiSelect() {
		return width, p.multiSatelliteHeight(width, textScale, minHeight, maxHeight)
	}
	e := p.previewEntry()
	if e == nil {
		height = max(minHeight, min(maxHeight, int(math.Round(float64(qpSatelliteDefaultHeight*scale)))))
		return width, height
	}
	if p.quickHasImagePreview(*e) {
		targetH := float64(qpSatelliteImageHeight * scale)
		if v, ok := p.quickEntry(e.id); ok && v.QRPreview != "" {
			targetH = float64(qpSatelliteMaxHeight * scale)
		} else {
			tagW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteBodyPadSide)
			targetH += float64(p.measureSatelliteTagsHeight(*e, tagW))
		}
		height = max(minHeight, min(maxHeight, int(math.Round(targetH))))
		return width, height
	}

	headerW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteHeaderPadSide)
	var headerH float32
	if e.sourceAppName != "" {
		appHeaderText := e.sourceAppName + " · " + p.tr(qpKindLabel(e.kind)) + " · " + e.age + " · " + e.source
		textH := p.measureTextHeight(max(float32(1), headerW-22), appHeaderText, "", 11.5*textScale, 600, float32(maxHeight))
		headerH = max(float32(16), textH) + qpSatelliteHeaderPadTop + qpSatelliteHeaderPadBot
	} else {
		title := p.tr(qpKindLabel(e.kind)) + " · " + e.age + p.tr(" · 来自 ") + e.source
		headerH = p.measureTextHeight(headerW, title, "", 11*textScale, 0, float32(maxHeight)) + qpSatelliteHeaderPadTop + qpSatelliteHeaderPadBot
	}

	bodyW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteBodyPadSide)
	bodyPad := float32(qpSatelliteBodyPadTop + qpSatelliteBodyPadBot)
	var bodyH float32
	if v, ok := p.quickEntry(e.id); ok && v.SmartPreviewKind() != "" {
		bodyH = p.smartPreviewBodyHeight(v, bodyW, float32(maxHeight))
	} else {
		switch e.kind {
		case panelmodel.RichText:

			bodyH = p.measureTextHeight(bodyW, e.text, "", 14*textScale, 0, float32(maxHeight))

		case panelmodel.Link:
			titleH := p.measureTextHeight(bodyW, e.title, "", 14*textScale, 700, float32(maxHeight))
			textH := p.measureTextHeight(bodyW, e.text, "", 12*textScale, 0, float32(maxHeight))
			bodyH = titleH + qpSatelliteBodyGap + textH
		case panelmodel.File:
			files := strings.Split(e.text, "\n")
			fileW := max(float32(1), bodyW-qpSatelliteFileIconSize-qpSatelliteFileRowGap)
			for i, file := range files {
				if i > 0 {
					bodyH += qpSatelliteBodyGap
				}
				rowH := max(float32(qpSatelliteFileIconSize), p.measureTextHeight(fileW, file, "", 13*textScale, 0, float32(maxHeight)))
				bodyH += rowH
				if bodyH >= float32(maxHeight) {
					break
				}
			}
		default:
			font, size := "", 14*textScale
			if e.kind == panelmodel.Code {
				font, size = "monospace", 12*textScale
			}
			bodyH = p.measureTextHeight(bodyW, e.text, font, size, 0, float32(maxHeight))
		}
	}

	tagsH := p.measureSatelliteTagsHeight(*e, bodyW)
	total := float32(2*qpSatelliteBorder) + headerH + bodyPad + bodyH + tagsH
	height = max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
	return width, height
}

func (p *View) menuSize(scale, textScale float32, minHeight, maxHeight int) (width, height int) {
	width = max(1, int(math.Round(float64(qpSatelliteMenuWidth*scale))))
	title := p.menuTitle()
	headerW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteMenuPad)
	headerH := p.measureTextHeight(headerW, title, "", 11*textScale, 0, float32(maxHeight)) + 2*qpSatelliteMenuPad
	footerH := p.measureTextHeight(headerW, p.navigationHints(false), "", 11*textScale, 0, float32(maxHeight)) + 20
	actions := p.actions()
	rows := len(actions)
	seps := 0
	for _, act := range actions {
		if act.separatorBefore {
			seps++
		}
	}
	items := rows + seps
	listH := float32(2*qpSatelliteMenuListPad + rows*qpSatelliteMenuRowHeight + seps*qpSatelliteMenuSepHeight + max(0, items-1)*qpSatelliteMenuRowGap)
	total := float32(2*qpSatelliteBorder) + headerH + listH + footerH
	height = max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
	return width, height
}

func (p *View) multiSatelliteHeight(width int, textScale float32, minHeight, maxHeight int) int {
	headerH := max(float32(38), 20*textScale+18)
	items := p.multiSelectedEntries()
	actionAreaW := max(float32(1), float32(width)-2*qpSatelliteBorder-22)
	actionRows := p.multiFooterActionRows(actionAreaW, len(items), textScale)
	topHeight := float32(20)
	if keycap.Mac {
		topHeight = nativekey.CapHeight + 8
	}
	actionBarH := float32(16) + max(topHeight, 18*textScale) + 6 + 28 + float32(max(0, actionRows-1))*34
	if len(items) == 0 {
		total := float32(2*qpSatelliteBorder) + headerH + 172 + actionBarH
		return max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
	}
	rowH := max(float32(32), 20*textScale+12)
	queueH := float32(20) + float32(len(items))*rowH + float32(max(0, len(items)-1))*4

	chipAreaW := max(float32(1), float32(width)-2*qpSatelliteBorder-28)
	sepRows := p.measureSeparatorChipRows(chipAreaW, textScale)
	chipRowH := max(float32(24), 24*textScale)
	chipsH := float32(sepRows)*chipRowH + float32(max(0, sepRows-1))*4
	boxH := mergePreviewHeight(textScale)
	if canMerge, reason := p.mergeEligibility(); !canMerge {
		bodyW := max(float32(1), float32(width)-2*qpSatelliteBorder-28-22)
		boxH = p.measureTextHeight(bodyW, p.tr(reason), "", 12*textScale, 0, float32(maxHeight)) + 18
	}
	footerH := float32(23) + max(float32(18), 18*textScale) + 7 + chipsH + 7 + boxH + actionBarH
	total := float32(2*qpSatelliteBorder) + headerH + queueH + footerH
	return max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
}

func (p *View) measureSeparatorChipRows(maxWidth, textScale float32) int {
	rows := 1
	lineW := float32(0)
	for _, sep := range qpMergeSeparators {
		chipW := p.measureSingleLineWidth(p.tr(sep.label), 11*textScale) + 16
		if lineW > 0 && lineW+4+chipW > maxWidth {
			rows++
			lineW = chipW
		} else {
			if lineW > 0 {
				lineW += 4
			}
			lineW += chipW
		}
	}
	return rows
}

func (p *View) measureTextHeight(width float32, text, font string, size float32, weight int, maxHeight float32) float32 {
	if text == "" {
		return 0
	}
	const maxMeasureLines = 80
	const maxMeasureRunes = 12000
	sample, overflow := truncateForMeasure(text, maxMeasureLines, maxMeasureRunes)
	if overflow {
		return maxHeight
	}
	if p.measureText != nil {
		if _, h := p.measureText(width, ui.Span{Text: sample, Style: style.Of(style.Font(font), style.FontSize(size), style.FontWeight(style.Weight(weight)))}); h > 0 {
			return h
		}
	}
	return estimateWrappedTextHeight(width, sample, size)
}

func truncateForMeasure(s string, maxLines, maxRunes int) (string, bool) {
	lines, runes := 0, 0
	for i, r := range s {
		if runes >= maxRunes {
			return s[:i], true
		}
		if r == '\n' {
			lines++
			if lines >= maxLines {
				return s[:i], true
			}
		}
		runes++
	}
	return s, false
}

func estimateWrappedTextHeight(width float32, text string, size float32) float32 {
	if size <= 0 {
		size = 14
	}
	if width <= 0 {
		width = 1
	}
	lines := 0
	for _, para := range strings.Split(text, "\n") {
		if para == "" {
			lines++
			continue
		}
		var paraW float32
		for _, r := range para {
			switch {
			case r >= 0x1100 && (unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) || (r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F)):
				paraW += size
			default:
				paraW += size * 0.6
			}
		}
		wrapped := int(math.Ceil(float64(paraW / width)))
		lines += max(1, wrapped)
	}
	return float32(max(1, lines)) * size * 1.45
}

func (p *View) clampedAnchor(rect, viewport ui.Rect) ui.Rect {
	if rect.H <= 0 {
		return ui.Rect{}
	}
	if viewport.H > 0 {
		h := min(rect.H, viewport.H)
		y := max(viewport.Y, min(rect.Y, viewport.Y+viewport.H-h))
		rect.Y = y
		rect.H = h
	}
	return rect
}

func (p *View) satelliteAnchorBounds(panelWidth, panelHeight int) mygo.Rectangle {
	if p.stableSatellite || (p.menu == "" && p.inMultiSelect()) {
		return mygo.Rectangle{X: 0, Y: 0, Width: panelWidth, Height: max(1, panelHeight)}
	}
	anchor := p.anchor
	if anchor.H <= 0 {
		y := float32(54)
		if p.bottomUp {
			scale := desktopkit.ZoomScale(p.windowZoom)
			searchH := float32(qpSearchRowHeight) * scale
			y = max(0, float32(panelHeight)-searchH-36)
		}
		anchor = ui.Rect{Y: y, W: float32(panelWidth), H: 30}
	}
	if p.listViewport.H > 0 {
		anchor = p.clampedAnchor(anchor, p.listViewport)
	}
	h := max(1, min(int(math.Round(float64(anchor.H))), max(1, panelHeight)))
	maxY := max(0, panelHeight-h)
	y := max(0, min(int(math.Round(float64(anchor.Y))), maxY))
	return mygo.Rectangle{X: 0, Y: y, Width: panelWidth, Height: h}
}

func (p *View) satellitePlacement() mygo.Placement {
	if p.stableSatellite || (p.menu == "" && p.inMultiSelect()) {
		if p.bottomUp {
			return mygo.PlacementRightEnd
		}
		return mygo.PlacementRightStart
	}
	return mygo.PlacementRight
}

func (p *View) suggestionFlyoutSize() (width, height int) {
	if p.menu != "" {
		return 0, 0
	}
	count := len(p.Suggestions())
	if count == 0 {
		return 0, 0
	}
	scale := desktopkit.ZoomScale(p.windowZoom)
	textScale := desktopkit.ZoomScale(p.textZoom)
	width = max(1, int(math.Round(float64(qpSuggestFlyoutWidth*scale))))
	visible := min(count, qpSuggestMaxVisible)
	rowH := float32(qpSuggestRowHeight) * max(float32(1), textScale)
	headerH := float32(qpSuggestHeaderHeight) * max(float32(1), textScale)
	rowsH := float32(visible)*rowH + float32(max(0, visible-1)*qpSuggestRowGap)
	moreH := float32(0)
	if count > qpSuggestMaxVisible {
		moreH = float32(qpSuggestMoreHeight) * max(float32(1), textScale)
	}
	// Outer border + padding + header + optional overflow note + visible rows + column gaps.
	gapCount := 1
	if moreH > 0 {
		gapCount = 2
	}
	total := float32(2*qpSatelliteBorder+2*qpSuggestPad) + headerH + moreH + rowsH + float32(gapCount*qpSuggestRowGap)
	height = max(1, int(math.Ceil(float64(total))))
	return width, height
}

func (p *View) measureSingleLineWidth(text string, size float32) float32 {
	if text == "" {
		return 0
	}
	if size <= 0 {
		size = 15
	}
	if p.measureText != nil {
		if w, _ := p.measureText(10000, ui.Span{Text: text, Style: style.FontSize(size)}); w > 0 {
			return w
		}
	}
	var w float32
	for _, r := range text {
		switch {
		case r >= 0x1100 && (unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) || (r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F)):
			w += size
		default:
			w += size * 0.6
		}
	}
	return w
}

func (p *View) suggestionAnchorBounds(panelWidth, flyoutWidth int) mygo.Rectangle {
	scale := desktopkit.ZoomScale(p.windowZoom)
	baseX := float32(37) * scale
	if p.searchInputBounds.W > 0 {
		baseX = p.searchInputBounds.X
	}
	var prefixOffset float32
	if w, ok := p.search().Active(); ok && w.Start > 0 {
		runes := []rune(p.search().Buffer)
		if w.Start <= len(runes) {
			prefixOffset = p.measureSingleLineWidth(string(runes[:w.Start]), 15*desktopkit.ZoomScale(p.textZoom))
		}
	}
	// Nudge slightly left so the compact flyout aligns cleanly over the active prefix character.
	x := int(math.Round(float64(baseX+prefixOffset))) - 8
	maxX := max(0, panelWidth-flyoutWidth)
	x = max(0, min(x, maxX))
	searchH := max(1, int(math.Round(float64(qpSearchRowHeight*scale))))
	y := 0
	if p.bottomUp {
		if p.searchInputBounds.H > 0 {
			y = max(0, int(math.Round(float64(p.searchInputBounds.Y-(float32(searchH)-p.searchInputBounds.H)/2))))
		} else {
			panelH := int(qpPanelHeight * scale)
			y = max(0, panelH-searchH)
		}
	}
	return mygo.Rectangle{X: x, Y: y, Width: flyoutWidth, Height: searchH}
}

func suggestionFlyoutPlacedBelow(parentContent, anchor, flyoutBounds mygo.Rectangle) bool {
	if flyoutBounds.Height <= 0 || anchor.Height <= 0 {
		return false
	}
	return flyoutBounds.Y >= parentContent.Y+anchor.Y+anchor.Height
}

type qpFlyoutHandle interface {
	SetAnchor(mygo.Rectangle)
	Size() (int, int)
	SetSize(int, int)
	Invalidate()
	ShowInactive()
	Hide()
	Destroy()
}

// mygo places flyouts in physical pixels at the parent's DPI. When that
// changes, WM_DPICHANGED can scale the result a second time. Reapply the
// requested DIPs once at the new DPI, letting mygo clamp to the work area.
func restoreWindowsFlyoutSize(f qpFlyoutHandle, width, height int) {
	if runtime.GOOS != "windows" {
		return
	}
	if w, h := f.Size(); w != width || h != height {
		f.SetSize(width, height)
	}
}

type qpSatelliteHost struct {
	flyout                     qpFlyoutHandle
	placement                  mygo.Placement
	anchor                     mygo.Rectangle
	width                      int
	height                     int
	visible                    bool
	preview                    bool
	heightMotion, anchorMotion *ui.Animated
	previewOrigin              *ui.Signal[int]
}

func (h *qpSatelliteHost) restoreVisibleSize() {
	if h.visible {
		// During animation these are the current frame's dimensions.
		restoreWindowsFlyoutSize(h.flyout, h.width, h.height)
	}
}

// The panel keeps the measured target for layout. Only the native flyout
// follows intermediate heights, so a frame never triggers remeasurement.
func (h *qpSatelliteHost) bindPreviewMotion(p *View) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return
	}
	p.previewLayoutHeight = ui.NewSignal(float32(p.satelliteHeight))
	// Start at zero velocity so a large height change does not lurch
	// forward on the first frame.
	curve := ui.Animation{Duration: desktopkit.DetailSwitchDuration, Ease: ui.CubicBezier(.32, 0, .4, 1)}
	h.heightMotion = ui.NewAnimated(float32(h.height), curve)
	h.anchorMotion = ui.NewAnimated(float32(h.anchor.Y), curve)
	if runtime.GOOS == "darwin" {
		h.previewOrigin = ui.NewSignal(0)
		return
	}
	ui.Watch(h.anchorMotion.Get, func(value, _ float32) {
		y := int(math.Round(float64(value)))
		if h.visible && h.preview && y != h.anchor.Y {
			h.anchor.Y = y
			h.flyout.SetAnchor(h.anchor)
		}
	})
	ui.Watch(h.heightMotion.Get, func(value, _ float32) {
		height := int(math.Round(float64(value)))
		if h.visible && h.preview && height != h.height {
			h.height = height
			h.flyout.SetSize(h.width, height)
		}
	})
}

func (h *qpSatelliteHost) previewBounds(preview bool, bounds mygo.Rectangle, width, height int) (mygo.Rectangle, int) {
	animate := h.visible && h.preview && preview && width == h.width
	h.preview = preview
	if h.heightMotion == nil {
		return bounds, height
	}
	if !animate {
		h.heightMotion.Jump(float32(height))
		h.anchorMotion.Jump(float32(bounds.Y))
		return bounds, height
	}
	if h.heightMotion.Target() != float32(height) {
		h.heightMotion.Set(float32(height))
	}
	if h.anchorMotion.Target() != float32(bounds.Y) {
		h.anchorMotion.Set(float32(bounds.Y))
	}
	if h.previewOrigin != nil {
		return bounds, height
	}
	bounds.Y = h.anchor.Y
	return bounds, h.height
}

// AppKit can stretch the previously presented Metal drawable during a
// sequence of native resizes. Keep one transparent surface covering the
// possible row positions and animate the clipped card inside it instead.
func (h *qpSatelliteHost) renderContent(p *View, win *mygo.Window) {
	if h.previewOrigin == nil {
		p.renderSatellite(win)
		return
	}
	c := ui.Current()
	c.Root().Style(style.Background(style.Transparent))
	height := func() float32 {
		return min(c.Size().Get().Height, h.heightMotion.Get())
	}
	top := func() float32 {
		limit := c.Size().Get().Height - height()
		y := float32(h.previewOrigin.Get()) + h.anchorMotion.Get() - height()/2
		return min(limit, max(0, float32(math.Round(float64(y)))))
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(height), style.Position(style.Absolute), style.Top(top)).Children(func() {
			p.renderSatellite(win)
		})
	})
}

func (h *qpSatelliteHost) hide() {
	if !h.visible {
		return
	}
	h.visible = false
	if h.heightMotion != nil {
		h.heightMotion.Stop()
		h.anchorMotion.Stop()
	}
	if h.flyout != nil {
		h.flyout.Hide()
	}
}

func (h *qpSatelliteHost) sync(
	placement mygo.Placement,
	bounds mygo.Rectangle,
	width, height int,
	coalesceHide bool,
	create func(mygo.Placement, mygo.Rectangle, int, int) qpFlyoutHandle,
) {
	if h.flyout != nil && h.placement != placement {
		h.flyout.Destroy()
		h.flyout = nil
		h.visible = false
	}
	if h.flyout == nil {
		h.placement = placement
		h.anchor = bounds
		h.width, h.height = width, height
		h.flyout = create(placement, bounds, width, height)
	} else {
		anchorChanged := bounds != h.anchor
		sizeChanged := width != h.width || height != h.height
		if h.visible && anchorChanged && sizeChanged && coalesceHide {
			// On Wayland, GTK3 xdg_popup unmaps and remaps on each PlaceFlyout call.
			// Hide once before applying both anchor and size to avoid a double remap.
			h.flyout.Hide()
			h.visible = false
		}
		if anchorChanged {
			h.anchor = bounds
			h.flyout.SetAnchor(bounds)
		}
		if sizeChanged {
			h.width, h.height = width, height
			h.flyout.SetSize(width, height)
		}
	}
	if !h.visible {
		restoreWindowsFlyoutSize(h.flyout, width, height)
	}
	h.flyout.Invalidate()
	if !h.visible {
		h.visible = true
		h.flyout.ShowInactive()
	}
}

func (p *View) bindSuggestions(history *mygo.Window) (hide, refresh func()) {
	var suggestFlyout *mygo.Window
	var suggestAnchor mygo.Rectangle
	var suggestHeight int
	suggestVisible := false
	hideSuggestFlyout := func() {
		if suggestVisible {
			suggestVisible = false
			p.suggestBelow = false
			suggestFlyout.Hide()
		}
	}
	refreshSuggestionDirection := func() {
		if !suggestVisible {
			return
		}
		below := suggestionFlyoutPlacedBelow(history.ContentBounds(), suggestAnchor, suggestFlyout.Bounds())
		if below != p.suggestBelow {
			p.suggestBelow = below
			p.postPanelUpdate()
		}
	}
	p.syncSuggestions = func(anchor mygo.Rectangle, height int) {
		if height == 0 {
			hideSuggestFlyout()
			return
		}
		anchorChanged := anchor != suggestAnchor
		sizeChanged := anchor.Width != suggestAnchor.Width || height != suggestHeight
		suggestAnchor, suggestHeight = anchor, height
		if suggestFlyout == nil {
			suggestFlyout = windowchrome.NewPanelFlyout(mygo.FlyoutOptions{
				Parent: history, Width: anchor.Width, Height: height, Hidden: true, Focusable: false,
				Placement: mygo.PlacementTopStart, Gap: qpSuggestGap, Shadow: true,
				Anchor: anchor, Content: ui.View(func() { p.renderSuggestions(suggestFlyout) }),
			})
			suggestFlyout.OnMove(refreshSuggestionDirection)
		} else {
			if suggestVisible && anchorChanged && sizeChanged && p.stableSatellite {
				suggestFlyout.Hide()
				suggestVisible = false
			}
			if anchorChanged {
				suggestFlyout.SetAnchor(anchor)
			}
			if sizeChanged {
				suggestFlyout.SetSize(anchor.Width, height)
			}
		}
		if !suggestVisible {
			restoreWindowsFlyoutSize(suggestFlyout, anchor.Width, height)
			suggestVisible = true
			suggestFlyout.ShowInactive()
			refreshSuggestionDirection()
		} else if anchorChanged || sizeChanged {
			refreshSuggestionDirection()
		}
	}

	return hideSuggestFlyout, func() {
		if suggestVisible {
			restoreWindowsFlyoutSize(suggestFlyout, suggestAnchor.Width, suggestHeight)
		}
		refreshSuggestionDirection()
	}
}

func openQuickWindow(p *View, pos *mygo.Point, closed func()) *mygo.Window {
	p.quit = mygo.App.Quit
	p.stableSatellite = display.Detect(runtime.GOOS) == display.Wayland
	p.satelliteMeasuredOK = false

	title := "unic · 快捷面板"

	windowZoom := p.windowZoom
	scale := desktopkit.ZoomScale(windowZoom)
	var history *mygo.Window
	var satelliteHost qpSatelliteHost
	opts := mygo.WindowOptions{
		Title: title, Width: int(qpPanelWidth * scale), Height: int(qpPanelHeight * scale), UseContentSize: true,
		DisableResize: true, AlwaysOnTop: true, DisableFocus: p.keepFocus, Hidden: p.keepFocus,
		Content: ui.View(func() {
			satelliteHost.bindPreviewMotion(p)
			p.renderPanel(history)
		}),
	}
	if pos != nil {
		opts.Hidden = true
		if pos.X != 0 || pos.Y != 0 {
			opts.X, opts.Y = pos.X, pos.Y
		}
	}
	history = windowchrome.NewPanelWindow(opts, desktopkit.ClipboardPanel)
	if pos != nil && pos.X == 0 && pos.Y == 0 {
		history.SetPosition(0, 0)
	}
	hideSatellite := func() {
		p.satelliteWidth, p.satelliteHeight = 0, 0
		p.satelliteAnchor = mygo.Rectangle{}
		satelliteHost.hide()
	}
	hideSuggestFlyout, refreshSuggestions := p.bindSuggestions(history)
	p.onUpdate = func() {
		if !p.visible {
			hideSuggestFlyout()
			hideSatellite()
			history.Hide()
			return
		}
		scale := desktopkit.ZoomScale(p.windowZoom)
		panelWidth := int(qpPanelWidth * scale)
		panelHeight := int(qpPanelHeight * scale)
		if p.windowZoom != windowZoom {
			windowZoom = p.windowZoom
			history.SetContentSize(panelWidth, panelHeight)
		}
		if !p.search().Open || p.menu != "" {
			hideSuggestFlyout()
		}
		if p.menu == "" && !p.inMultiSelect() && p.previewEntry() == nil {
			hideSatellite()
			return
		}
		width, height := p.SatelliteSize()
		p.satelliteWidth, p.satelliteHeight = width, height
		// Use the full parent width so the satellite follows a row vertically
		// within the visible panel bounds and never overlaps horizontally.
		bounds := p.satelliteAnchorBounds(panelWidth, panelHeight)
		p.satelliteAnchor = bounds
		placement := p.satellitePlacement()
		preview := p.menu == "" && !p.inMultiSelect()
		if preview && p.previewLayoutHeight != nil {
			p.previewLayoutHeight.Set(float32(height))
		}
		bounds, height = satelliteHost.previewBounds(preview, bounds, width, height)
		if preview && satelliteHost.previewOrigin != nil {
			height = panelHeight + int(math.Ceil(float64(qpSatelliteMaxHeight*scale)))
			bounds.Y, bounds.Height = 0, panelHeight
		}
		satelliteHost.sync(placement, bounds, width, height, p.stableSatellite, func(pl mygo.Placement, b mygo.Rectangle, w, h int) qpFlyoutHandle {
			var flyout *mygo.Window
			flyout = windowchrome.NewPanelFlyout(mygo.FlyoutOptions{
				Parent: history, Width: w, Height: h, Hidden: true, Focusable: false,
				Placement: pl, Gap: 8, Shadow: true,
				Anchor: b, Content: ui.View(func() { satelliteHost.renderContent(p, flyout) }),
			})
			return flyout
		})
		if preview && satelliteHost.previewOrigin != nil {
			flyout := satelliteHost.flyout.(*mygo.Window)
			satelliteHost.previewOrigin.Set(history.ContentBounds().Y - flyout.ContentBounds().Y + p.satelliteAnchor.Height/2)
		}
	}
	// A closed window can keep its listeners. Clear both callbacks that own
	// the satellite animations and their last scene when the panel closes.
	history.OnMove(p.syncNativeWindow)
	// mygo places child flyouts before it delivers these parent notifications.
	refreshFlyouts := func() {
		satelliteHost.restoreVisibleSize()
		refreshSuggestions()
	}
	onPlacement := func() {
		if refreshFlyouts != nil {
			refreshFlyouts()
		}
	}
	history.OnMove(onPlacement)
	history.OnResize(onPlacement)
	p.nativeFocused = history.IsFocused
	ignoreBlurUntil := time.Now().Add(300 * time.Millisecond)
	history.OnBlur(func() {
		p.handleNativeBlur(p.panelNow(), ignoreBlurUntil)
	})
	detachBackdrop := windowchrome.AttachWaylandLayerDismissBackdrop(history, func() {
		p.dismissBlur()
	})

	history.OnClosed(func() {
		refreshFlyouts = nil
		detachBackdrop()
		p.detachWindow()
		if closed != nil {
			closed()
		}
	})
	return history
}

func (p *View) detachWindow() {
	p.onUpdate = nil
	p.previewLayoutHeight = nil
	p.syncSuggestions = nil
	p.satelliteMeasuredOK = false
	p.nativeFocused = nil
}
