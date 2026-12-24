package desktopui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/plugin"
)

const (
	qpSatelliteTagPadY    = 8
	qpSatelliteTagGap     = 6
	qpSatelliteTagHeight  = 22
	qpSatelliteTagPadX    = 20
	qpSatelliteTagFontSz  = 12
	qpSatelliteTagBorderT = 1
)

type qpSatelliteTag struct {
	id    string
	label string
	color desktopkit.TagColor
}

func (p *quickPanelState) quickEntryTags(e qpEntry) []qpSatelliteTag {
	raw := e.tags
	if len(raw) == 0 {
		if v, ok := p.quickEntry(e.id); ok {
			raw = v.tags
		}
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]qpSatelliteTag, 0, len(raw))
	for _, id := range raw {
		if strings.TrimSpace(id) == "" || id == plugin.TagFavorite {
			continue
		}
		label := id
		color := desktopkit.TagColor("gray")
		if p.live != nil && p.live.history != nil {
			label = p.live.history.tagLabel(id)
			color = p.live.history.tagColor(id)
		}
		out = append(out, qpSatelliteTag{id: id, label: "#" + label, color: color})
	}
	return out
}

func (p *quickPanelState) quickEntryTagsKey(e qpEntry) string {
	tags := p.quickEntryTags(e)
	if len(tags) == 0 {
		return ""
	}
	var b strings.Builder
	for i, tag := range tags {
		if i > 0 {
			b.WriteByte(0)
		}
		b.WriteString(tag.id)
		b.WriteByte(':')
		b.WriteString(tag.label)
		b.WriteByte(':')
		b.WriteString(string(tag.color))
	}
	return b.String()
}

func (p *quickPanelState) measureSatelliteTagsHeight(e qpEntry, maxWidth float32) float32 {
	tags := p.quickEntryTags(e)
	if len(tags) == 0 {
		return 0
	}
	rows := 1
	lineW := float32(0)
	for _, tag := range tags {
		chipW := p.measureSingleLineWidth(tag.label, qpSatelliteTagFontSz) + qpSatelliteTagPadX
		if lineW > 0 && lineW+qpSatelliteTagGap+chipW > maxWidth {
			rows++
			lineW = chipW
		} else {
			if lineW > 0 {
				lineW += qpSatelliteTagGap
			}
			lineW += chipW
		}
	}
	return float32(qpSatelliteTagBorderT + 2*qpSatelliteTagPadY + rows*qpSatelliteTagHeight + max(0, rows-1)*qpSatelliteTagGap)
}

func (p *quickPanelState) renderSatelliteTags(k desktopkit.Kit, a qpPalette, e qpEntry) {
	ui.DynamicOn(func() string {
		p.observePanel()
		cur := e
		if pe := p.previewEntry(); pe != nil && pe.id == e.id {
			cur = *pe
		}
		return p.quickEntryTagsKey(cur)
	}, func(key string) {
		if key == "" {
			return
		}
		cur := e
		if pe := p.previewEntry(); pe != nil && pe.id == e.id {
			cur = *pe
		}
		tags := p.quickEntryTags(cur)
		if len(tags) == 0 {
			return
		}
		borderCol := a.border
		if k.Dark {
			borderCol = k.Color("border-button-default")
		}
		ui.Row().Key("sat-tags").Style(
			s.Width(s.Fill),
			s.Padding(qpSatelliteTagPadY, qpSatelliteBodyPadSide),
			s.Gap(qpSatelliteTagGap),
			s.Wrap(true),
			s.Align(s.Center),
			s.NoShrink(true),
			s.BorderColor(borderCol),
			s.BorderWidth(qpSatelliteTagBorderT, 0, 0, 0),
		).Children(func() {
			for _, tag := range tags {
				k.Tag(tag.label, desktopkit.TagProps{Color: tag.color}).Key("sat-tag:" + tag.id)
			}
		})
	})
}

type qpPreviewBodyKey struct {
	id        string
	kind      panelmodel.Kind
	smartKind string
	rev       uint64
	hasOG     bool
}

func (d *historyView) projectQuickSmartRow(v entry) (title, badge string, swatch *s.Color, favicon ui.ImageSource, mono bool) {
	title = d.entryTitle(v)
	if lp := v.linkPreview; lp != nil {
		if lp.title != "" {
			title = lp.title
		}
		favicon = lp.favicon
	}
	if v.verificationCode != "" {
		title = v.verificationCode
		badge = d.tr("验证码")
		mono = true
	}
	if v.colorPreview != nil {
		title = v.colorPreview.Hex()
		c := displayColor(*v.colorPreview)
		swatch = &c
		mono = true
	}
	if v.jsonPreview != nil {
		title = d.jsonPreviewTitle(*v.jsonPreview)
		badge = "JSON"
	}
	if v.qrPreview != "" {
		title = d.qrPreviewTitle(v.qrPreview)
		badge = "QR"
	}
	if v.videoPreview != nil {
		badge = v.videoPreview.Container
		if badge == "" {
			badge = d.tr("视频")
		}
	}
	if v.archivePreview != nil {
		badge = v.archivePreview.Format
		if badge == "" {
			badge = d.tr("压缩包")
		}
	}
	if v.tablePreview != nil {
		badge = v.tablePreview.Format
		if badge == "" {
			badge = d.tr("表格")
		}
	}
	return title, badge, swatch, favicon, mono
}

func (p *quickPanelState) quickEntry(id string) (entry, bool) {
	if id == "" || p.live == nil || p.live.history == nil {
		return entry{}, false
	}
	for _, v := range p.live.history.entries {
		if v.id == id {
			return v, true
		}
	}
	return entry{}, false
}

func (p *quickPanelState) quickPreviewBodyKey(e qpEntry) qpPreviewBodyKey {
	key := qpPreviewBodyKey{id: e.id, kind: e.kind}
	if v, ok := p.quickEntry(e.id); ok {
		key.smartKind = v.smartPreviewKind()
		key.rev = v.previewRevision
		key.hasOG = v.linkPreview != nil && v.linkPreview.thumbnail != nil && v.linkPreview.thumbnail.bitmap != nil
	}
	return key
}

func (p *quickPanelState) copySmartPreviewText(text string) {
	if text == "" {
		return
	}
	if p.live != nil && p.live.history != nil && p.live.history.copyText != nil {
		_ = p.live.history.copyText(text)
	} else {
		mygo.Clipboard.WriteText(text)
	}
	p.input.Focus()
}

func (p *quickPanelState) openSmartPreviewURL(raw string) error {
	if p.live == nil || p.live.history == nil {
		return nil
	}
	err := p.live.history.openExternalURL(raw)
	if err == nil {
		if p.live.system != nil {
			p.live.system.Dismiss(false)
		}
		p.visible = false
		p.update()
	}
	return err
}

func (p *quickPanelState) quickPreviewPalette(k desktopkit.Kit) previewCardPalette {
	pal := detailPreviewPalette(k, false, true)
	if k.Dark {
		// Quick Panel satellite canvas uses background-primary-default (#262626),
		// which equals dark separator-border (#262626). Step the card fill above
		// the satellite canvas, keep inset/footer recessed on WorkspaceSurface,
		// and use border-button-default (#404040) so card outlines and dividers
		// match the GUI detail pane's visual separation.
		pal.cardBg = k.Color("background-primary-default").MixOklab(k.Color("border-button-default"), .28)
		pal.footerBg = k.WorkspaceSurface()
		pal.insetBg = k.WorkspaceSurface()
		pal.border = k.Color("border-button-default")
	}
	pal.keepFocus = true
	pal.onCopyText = func(text, _ string) {
		p.copySmartPreviewText(text)
	}
	pal.onOpenURL = p.openSmartPreviewURL
	return pal
}

func (p *quickPanelState) renderQuickSmartPreview(k desktopkit.Kit, v entry) bool {
	if p.live == nil || p.live.history == nil {
		return false
	}
	d := p.live.history
	pal := p.quickPreviewPalette(k)
	highlights := d.historyHighlightTerms(v)
	switch v.smartPreviewKind() {
	case "otp":
		d.renderVerificationCode(k, v, highlights, pal)
		return true
	case "color":
		d.renderColorPreview(k, v, *v.colorPreview, pal)
		return true
	case "json":
		d.renderJSONPreview(k, v, pal)
		return true
	case "link":
		d.renderLinkPreviewCard(k, v, highlights, pal.cardBg, pal.footerBg, pal.border)
		return true
	case "video":
		d.renderVideoPreview(k, v, *v.videoPreview, pal, true)
		return true
	case "archive":
		d.renderArchivePreview(k, v, *v.archivePreview, pal)
		return true
	case "table":
		d.renderTablePreview(k, v, *v.tablePreview, pal)
		return true
	default:
		return false
	}
}

func (p *quickPanelState) renderQuickImageQR(k desktopkit.Kit, e qpEntry) {
	ui.DynamicOn(func() string {
		p.observePanel()
		if v, ok := p.quickEntry(e.id); ok {
			return v.qrPreview
		}
		return ""
	}, func(qr string) {
		if qr == "" || p.live == nil || p.live.history == nil {
			return
		}
		pal := p.quickPreviewPalette(k)
		ui.Box().Key("qp-qr-wrap").Style(s.Width(s.Fill), s.Padding(8, 10, 10, 10), s.NoShrink(true)).Children(func() {
			p.live.history.renderQRPreview(k, qr, pal)
		})
	})
}

// Match renderLinkPreviewCover's intrinsic height before the window height cap.
// The publisher, editorial stack and URL strip cannot shrink into the artwork gap.
func (p *quickPanelState) linkCoverHeight(lp *linkPreviewInfo, displayURL string, bodyW, maxHeight float32) float32 {
	innerW := max(1, bodyW-2-2*14)
	h := float32(2 + 72 + 10 + 12) // card borders, artwork gap and editorial padding
	if lp.siteName != "" || lp.favicon != nil || displayURL != "" {
		h += 12 + 2*(4+1) + max(14, p.measureTextHeight(innerW, "Ag", "", 11.5, 600, maxHeight))
	}
	if lp.title != "" {
		h += p.measureTextHeight(innerW, lp.title, "", 15, 600, maxHeight)
	}
	if desc := shortText(lp.description, 180); desc != "" {
		if lp.title != "" {
			h += 5
		}
		h += p.measureTextHeight(innerW, desc, "", 12, 0, maxHeight)
	}
	if displayURL != "" {
		h += 1 + 2*9 + max(11.5, p.measureTextHeight(max(1, innerW-11.5-7), displayURL, "monospace", 11, 0, maxHeight))
	}
	return max(276, h)
}

func (p *quickPanelState) smartPreviewBodyHeight(v entry, bodyW, maxHeight float32) float32 {
	switch v.smartPreviewKind() {
	case "color":
		// 124px hero swatch + 3 format rows (HEX/RGB/HSL) + borders.
		return 252
	case "otp":
		h := float32(118)
		if trimmed := strings.TrimSpace(v.text); trimmed != "" && trimmed != v.verificationCode {
			textH := p.measureTextHeight(max(1, bodyW-28), v.text, "", 12.5, 0, maxHeight)
			h += 42 + textH
		}
		return h
	case "json":
		budget := 32
		nodes := jsonDetailNodes(v.text, 0, &budget)
		treeH := min(float32(340), float32(20+max(1, len(nodes))*26))
		return 44 + treeH + 42
	case "link":
		lp := v.linkPreview
		displayURL := strings.TrimSpace(v.text)
		if displayURL == "" {
			displayURL = lp.canonical
		}
		if lp.thumbnail != nil && lp.thumbnail.bitmap != nil {
			return p.linkCoverHeight(lp, displayURL, bodyW, maxHeight)
		}
		innerW := max(1, bodyW-28)
		h := float32(46) // padding + host row
		if lp.title != "" {
			h += p.measureTextHeight(innerW, lp.title, "", 14.5, 600, maxHeight) + 6
		}
		if lp.description != "" {
			h += p.measureTextHeight(innerW, shortText(lp.description, 180), "", 12, 0, maxHeight) + 6
		}
		if displayURL != "" {
			h += 22 + p.measureTextHeight(max(1, innerW-18), displayURL, "monospace", 11, 0, maxHeight)
		}
		return h
	case "video":
		h := float32(78 + 102 + 42) // hero + 2x2 specs + footer
		if lines := nonEmptyTrimmedLines(v.text); len(lines) > 1 {
			h += float32(min(len(lines), 6)) * 31
		}
		return h
	case "archive":
		ap := v.archivePreview
		rows := min(len(ap.Entries), 12)
		h := float32(72 + 34)
		if rows > 0 {
			h += 16 + float32(rows)*26
		}
		return h
	case "table":
		tp := v.tablePreview
		h := float32(72 + 34)
		if len(tp.Headers) > 0 {
			h += 30 + float32(min(len(tp.Rows), 5))*28
		} else if len(tp.Sheets) > 0 {
			h += 46
		}
		return h
	default:
		return 0
	}
}

func (p *quickPanelState) quickSmartPreviewActions(e *qpEntry) []qpAction {
	if e == nil {
		return nil
	}
	v, ok := p.quickEntry(e.id)
	if !ok {
		return nil
	}
	available := !p.live.history.live.busy && (p.live.system == nil || !p.live.system.Busy)
	var out []qpAction
	switch {
	case v.verificationCode != "":
		out = append(out, qpAction{id: "smart_copy_otp", label: "复制验证码", enabled: available})
	case v.colorPreview != nil:
		out = append(out,
			qpAction{id: "smart_copy_hex", label: fmt.Sprintf(p.tr("复制 %s"), "HEX"), enabled: available},
			qpAction{id: "smart_copy_rgb", label: fmt.Sprintf(p.tr("复制 %s"), "RGB"), enabled: available},
		)
	case v.jsonPreview != nil:
		out = append(out, qpAction{id: "smart_copy_json", label: "格式化复制", enabled: available})
	case v.videoPreview != nil:
		out = append(out, qpAction{id: "smart_copy_video", label: "复制视频信息", enabled: available})
	}
	if v.qrPreview != "" {
		if qrLink(v.qrPreview) != nil {
			out = append(out, qpAction{id: "smart_open_qr", label: "打开链接", enabled: available})
		}
		out = append(out, qpAction{id: "smart_copy_qr", label: "复制内容", enabled: available})
	}
	return out
}

func (p *quickPanelState) runSmartPreviewAction(id string) bool {
	e := p.active()
	if e == nil {
		return false
	}
	v, ok := p.quickEntry(e.id)
	if !ok {
		return false
	}
	switch id {
	case "smart_copy_otp":
		if v.verificationCode != "" {
			p.copySmartPreviewText(v.verificationCode)
		}
	case "smart_copy_hex":
		if v.colorPreview != nil {
			p.copySmartPreviewText(v.colorPreview.Hex())
		}
	case "smart_copy_rgb":
		if v.colorPreview != nil {
			c := *v.colorPreview
			p.copySmartPreviewText(fmt.Sprintf("rgb(%d, %d, %d)", c[0], c[1], c[2]))
		}
	case "smart_copy_json":
		if v.jsonPreview != nil {
			p.copySmartPreviewText(prettyJSONText(v.text))
		}
	case "smart_copy_video":
		if v.videoPreview != nil {
			p.copySmartPreviewText(p.live.history.videoPreviewCopySummary(v, *v.videoPreview))
		}
	case "smart_copy_qr":
		if v.qrPreview != "" {
			p.copySmartPreviewText(v.qrPreview)
		}
	case "smart_open_qr":
		if link := qrLink(v.qrPreview); link != nil {
			_ = p.openSmartPreviewURL(link.String())
		}
	default:
		return false
	}
	p.closeMenu()
	p.update()
	return true
}
