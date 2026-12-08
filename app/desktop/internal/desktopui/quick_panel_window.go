package desktopui

import (
	"math"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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

func (p *quickPanelState) satelliteSize() (width, height int) {
	scale := zoomScale(p.windowZoom)
	textScale := zoomScale(p.textZoom)
	minHeight := max(1, int(math.Ceil(float64(qpSatelliteMinHeight*scale))))
	maxHeight := max(minHeight, int(math.Ceil(float64(qpSatelliteMaxHeight*scale))))

	if p.menu != "" {
		width = max(1, int(math.Round(float64(qpSatelliteMenuWidth*scale))))
		title := p.tr("操作")
		if p.menu == "devices" {
			title = p.tr("发送到")
		}
		headerW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteMenuPad)
		headerH := p.measureTextHeight(headerW, title, "", 11*textScale, 0, float32(maxHeight)) + 2*qpSatelliteMenuPad
		footerH := p.measureTextHeight(headerW, p.tr("↑↓ 选择 · ⏎ 执行 · esc 返回"), "", 11*textScale, 0, float32(maxHeight)) + 20
		rows := len(p.actions())
		listH := float32(2*qpSatelliteMenuListPad + rows*qpSatelliteMenuRowHeight + max(0, rows-1)*qpSatelliteMenuRowGap)
		total := float32(2*qpSatelliteBorder) + headerH + listH + footerH
		height = max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
		return width, height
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
		height = max(minHeight, min(maxHeight, int(math.Round(float64(qpSatelliteImageHeight*scale)))))
		return width, height
	}

	title := p.tr(e.kind) + " · " + e.age + p.tr(" · 来自 ") + e.source
	headerW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteHeaderPadSide)
	headerH := p.measureTextHeight(headerW, title, "", 11*textScale, 0, float32(maxHeight)) + qpSatelliteHeaderPadTop + qpSatelliteHeaderPadBot

	bodyW := max(float32(1), float32(width)-2*qpSatelliteBorder-2*qpSatelliteBodyPadSide)
	bodyPad := float32(qpSatelliteBodyPadTop + qpSatelliteBodyPadBot)
	var bodyH float32
	switch e.kind {
	case "富文本":
		if p.live != nil {
			bodyH = p.measureTextHeight(bodyW, e.text, "", 14*textScale, 0, float32(maxHeight))
		} else {
			bodyH = 200
		}
	case "链接":
		titleH := p.measureTextHeight(bodyW, e.title, "", 14*textScale, 700, float32(maxHeight))
		textH := p.measureTextHeight(bodyW, e.text, "", 12*textScale, 0, float32(maxHeight))
		bodyH = titleH + qpSatelliteBodyGap + textH
	case "文件":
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
		if e.kind == "代码" {
			font, size = "monospace", 12*textScale
		}
		bodyH = p.measureTextHeight(bodyW, e.text, font, size, 0, float32(maxHeight))
	}

	total := float32(2*qpSatelliteBorder) + headerH + bodyPad + bodyH
	height = max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
	return width, height
}

func (p *quickPanelState) multiSatelliteHeight(width int, textScale float32, minHeight, maxHeight int) int {
	headerH := max(float32(38), 20*textScale+18)
	items := p.multiSelectedEntries()
	actionAreaW := max(float32(1), float32(width)-2*qpSatelliteBorder-22)
	actionRows := p.multiFooterActionRows(actionAreaW, len(items), textScale)
	actionBarH := float32(16) + max(float32(20), 18*textScale) + 6 + 28 + float32(max(0, actionRows-1))*34
	if len(items) == 0 {
		total := float32(2*qpSatelliteBorder) + headerH + 172 + actionBarH
		return max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
	}
	rowH := max(float32(32), 20*textScale+12)
	queueH := float32(20) + float32(len(items))*rowH + float32(max(0, len(items)-1))*4

	bodyW := max(float32(1), float32(width)-2*qpSatelliteBorder-28-22)
	chipAreaW := max(float32(1), float32(width)-2*qpSatelliteBorder-28)
	sepRows := p.measureSeparatorChipRows(chipAreaW, textScale)
	chipRowH := max(float32(24), 24*textScale)
	chipsH := float32(sepRows)*chipRowH + float32(max(0, sepRows-1))*4
	var boxContentH float32
	if canMerge, reason := p.mergeEligibility(); canMerge {
		maxPreviewH := 4 * max(float32(17), 12*textScale*1.45)
		boxContentH = min(maxPreviewH, p.measureTextHeight(bodyW, p.mergedPreviewText(), "", 12*textScale, 0, maxPreviewH))
	} else {
		boxContentH = p.measureTextHeight(bodyW, p.tr(reason), "", 12*textScale, 0, float32(maxHeight))
	}
	footerH := float32(23) + max(float32(18), 18*textScale) + 7 + chipsH + 7 + boxContentH + 18 + actionBarH
	total := float32(2*qpSatelliteBorder) + headerH + queueH + footerH
	return max(minHeight, min(maxHeight, int(math.Ceil(float64(total)))))
}

func (p *quickPanelState) measureSeparatorChipRows(maxWidth, textScale float32) int {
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

func (p *quickPanelState) measureTextHeight(width float32, text, font string, size float32, weight int, maxHeight float32) float32 {
	if text == "" {
		return 0
	}
	const maxMeasureLines = 80
	const maxMeasureRunes = 12000
	sample, lineOverflow := truncateForMeasure(text, maxMeasureLines, maxMeasureRunes)
	if lineOverflow {
		return maxHeight
	}
	if p.measureText != nil {
		if _, h := p.measureText(width, ui.Span{Text: sample, Font: font, Size: size, Weight: weight}); h > 0 {
			return h
		}
	}
	return estimateWrappedTextHeight(width, sample, size)
}

func truncateForMeasure(s string, maxLines, maxRunes int) (string, bool) {
	lines, runes := 0, 0
	for i, r := range s {
		if r == '\n' {
			lines++
			if lines >= maxLines {
				return s[:i], true
			}
		}
		runes++
		if runes >= maxRunes {
			return s[:i], false
		}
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

func (p *quickPanelState) clampedAnchor(rect, viewport ui.Rect) ui.Rect {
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

func (p *quickPanelState) satelliteAnchorBounds(panelWidth, panelHeight int) mygo.Rectangle {
	if p.menu == "" && p.inMultiSelect() {
		return mygo.Rectangle{X: 0, Y: 0, Width: panelWidth, Height: max(1, panelHeight)}
	}
	anchor := p.anchor
	if anchor.H <= 0 {
		anchor = ui.Rect{Y: 54, W: float32(panelWidth), H: 30}
	}
	if p.listViewport.H > 0 {
		anchor = p.clampedAnchor(anchor, p.listViewport)
	}
	h := max(1, min(int(math.Round(float64(anchor.H))), max(1, panelHeight)))
	maxY := max(0, panelHeight-h)
	y := max(0, min(int(math.Round(float64(anchor.Y))), maxY))
	return mygo.Rectangle{X: 0, Y: y, Width: panelWidth, Height: h}
}

func (p *quickPanelState) satellitePlacement() mygo.Placement {
	if p.menu == "" && p.inMultiSelect() {
		return mygo.PlacementRightStart
	}
	return mygo.PlacementRight
}

func (p *quickPanelState) suggestionFlyoutSize() (width, height int) {
	if p.menu != "" {
		return 0, 0
	}
	count := len(p.suggestions())
	if count == 0 {
		return 0, 0
	}
	scale := zoomScale(p.windowZoom)
	textScale := zoomScale(p.textZoom)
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

func (p *quickPanelState) measureSingleLineWidth(text string, size float32) float32 {
	if text == "" {
		return 0
	}
	if size <= 0 {
		size = 15
	}
	if p.measureText != nil {
		if w, _ := p.measureText(10000, ui.Span{Text: text, Size: size}); w > 0 {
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

func (p *quickPanelState) suggestionAnchorBounds(panelWidth, flyoutWidth int) mygo.Rectangle {
	scale := zoomScale(p.windowZoom)
	baseX := float32(37) * scale
	if p.searchInputBounds.W > 0 {
		baseX = p.searchInputBounds.X
	}
	var prefixOffset float32
	if w, ok := p.activePrefixWord(); ok && w.start > 0 {
		runes := []rune(p.query)
		if w.start <= len(runes) {
			prefixOffset = p.measureSingleLineWidth(string(runes[:w.start]), 15*zoomScale(p.textZoom))
		}
	}
	// Nudge slightly left so the compact flyout aligns cleanly over the active prefix character.
	x := int(math.Round(float64(baseX+prefixOffset))) - 8
	maxX := max(0, panelWidth-flyoutWidth)
	x = max(0, min(x, maxX))
	searchH := max(1, int(math.Round(float64(qpSearchRowHeight*scale))))
	return mygo.Rectangle{X: x, Y: 0, Width: flyoutWidth, Height: searchH}
}

func suggestionFlyoutPlacedBelow(parentContent, anchor, flyoutBounds mygo.Rectangle) bool {
	if flyoutBounds.Height <= 0 || anchor.Height <= 0 {
		return false
	}
	return flyoutBounds.Y >= parentContent.Y+anchor.Y+anchor.Height
}

func openQuickWindow(p *quickPanelState, pos *mygo.Point, closed func()) *mygo.Window {
	p.quit = mygo.App.Quit

	title := "unic · 快捷面板演示"
	if p.live != nil {
		title = "unic · 快捷面板"
	}
	windowZoom := p.windowZoom
	scale := zoomScale(windowZoom)
	var history *mygo.Window
	opts := mygo.WindowOptions{
		Title: title, Width: int(qpPanelWidth * scale), Height: int(qpPanelHeight * scale), UseContentSize: true,
		DisableResize: true, AlwaysOnTop: true,
		Panel:   (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && p.live != nil,
		Content: ui.View(func(c *ui.Context) { p.renderPanel(c, history) }),
	}
	if pos != nil {
		opts.Hidden = true
		if pos.X != 0 || pos.Y != 0 {
			opts.X, opts.Y = pos.X, pos.Y
		}
	}
	history = windowchrome.NewFramelessWindow(opts)
	if pos != nil && pos.X == 0 && pos.Y == 0 {
		history.SetPosition(0, 0)
	}
	var satellite *mygo.Window
	var satellitePlacement mygo.Placement
	var suggestFlyout *mygo.Window
	var suggestAnchor mygo.Rectangle
	var suggestHeight int
	var suggestVersion uint64
	suggestVisible := false
	hideSatellite := func() {
		p.satelliteWidth, p.satelliteHeight = 0, 0
		p.satelliteAnchor = mygo.Rectangle{}
		if satellite != nil {
			satellite.Hide()
		}
	}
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
			suggestFlyout.Invalidate()
		}
	}
	p.syncSuggestions = func(anchor mygo.Rectangle, height int) {
		if height == 0 {
			hideSuggestFlyout()
			return
		}
		anchorChanged := anchor != suggestAnchor
		sizeChanged := anchor.Width != suggestAnchor.Width || height != suggestHeight
		contentChanged := suggestVersion != p.suggestionCache.version
		suggestAnchor, suggestHeight, suggestVersion = anchor, height, p.suggestionCache.version
		if suggestFlyout == nil {
			suggestFlyout = windowchrome.NewFlyout(mygo.FlyoutOptions{
				Parent: history, Width: anchor.Width, Height: height, Hidden: true, Focusable: false,
				Placement: mygo.PlacementTopStart, Gap: qpSuggestGap, Shadow: true,
				Anchor: anchor, Content: ui.View(func(c *ui.Context) { p.renderSuggestions(c, suggestFlyout) }),
			})
			suggestFlyout.OnMove(refreshSuggestionDirection)
		} else {
			if anchorChanged {
				suggestFlyout.SetAnchor(anchor)
			}
			if sizeChanged {
				suggestFlyout.SetSize(anchor.Width, height)
			}
		}
		if contentChanged || !suggestVisible {
			suggestFlyout.Invalidate()
		}
		if !suggestVisible {
			suggestVisible = true
			suggestFlyout.ShowInactive()
			refreshSuggestionDirection()
		} else if anchorChanged || sizeChanged {
			refreshSuggestionDirection()
		}
	}
	syncWindow := func() {
		if !p.visible {
			hideSuggestFlyout()
			hideSatellite()
			history.Hide()
			return
		}
		scale := zoomScale(p.windowZoom)
		panelWidth := int(qpPanelWidth * scale)
		panelHeight := int(qpPanelHeight * scale)
		if p.windowZoom != windowZoom {
			windowZoom = p.windowZoom
			history.SetContentSize(panelWidth, panelHeight)
		}
		if !p.suggestOpen || p.menu != "" {
			hideSuggestFlyout()
		}
		if p.menu == "" && !p.inMultiSelect() && p.previewEntry() == nil {
			hideSatellite()
			return
		}
		width, height := p.satelliteSize()
		p.satelliteWidth, p.satelliteHeight = width, height
		// Use the full parent width so the satellite follows a row vertically
		// within the visible panel bounds and never overlaps horizontally.
		bounds := p.satelliteAnchorBounds(panelWidth, panelHeight)
		p.satelliteAnchor = bounds
		placement := p.satellitePlacement()
		if satellite != nil && satellitePlacement != placement {
			satellite.Destroy()
			satellite = nil
		}
		if satellite == nil {
			satellitePlacement = placement
			satellite = windowchrome.NewFlyout(mygo.FlyoutOptions{
				Parent: history, Width: width, Height: height, Hidden: true, Focusable: false,
				Placement: placement, Gap: 8, Shadow: true,
				Anchor: bounds, Content: ui.View(func(c *ui.Context) { p.renderSatellite(c, satellite) }),
			})
		} else {
			satellite.SetAnchor(bounds)
			satellite.SetSize(width, height)
		}
		satellite.Invalidate()
		satellite.ShowInactive()
	}
	p.onUpdate = syncWindow
	history.OnMove(syncWindow)
	// mygo places child flyouts before it delivers these parent notifications.
	history.OnMove(refreshSuggestionDirection)
	history.OnResize(refreshSuggestionDirection)
	p.nativeFocused = history.IsFocused
	ignoreBlurUntil := time.Now().Add(300 * time.Millisecond)
	history.OnBlur(func() {
		p.blurDue = time.Now().Add(100 * time.Millisecond)
		if p.blurDue.Before(ignoreBlurUntil) {
			p.blurDue = ignoreBlurUntil
		}
		history.Invalidate()
	})
	offActivate := func() {}
	if p.live == nil {
		offActivate = mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !hasVisibleWindows {
				p.visible = true
				p.expanded = false
				p.menu = ""
				p.applySearch()
				history.Show()
				history.Invalidate()
			}
		})
	}

	history.OnClosed(func() {
		offActivate()
		p.onUpdate = nil
		p.panelInvalidate = nil
		p.satelliteInvalidate = nil
		p.suggestInvalidate = nil
		p.syncSuggestions = nil
		p.suggestionCache = qpSuggestionCache{}
		p.nativeFocused = nil
		if closed != nil {
			closed()
		}
	})
	return history
}
