package desktopui

import (
	"fmt"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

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
			raw = v.Tags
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
		if p.live != nil && p.live.binding != nil {
			label = p.live.binding.read.TagLabel(id)
			color = p.live.binding.read.TagColor(id)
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

func (d *viewBinding) projectQuickSmartRow(v browse.Entry) (title, badge string, swatch *s.Color, favicon ui.ImageSource, mono bool) {
	title = d.read.EntryTitle(v)
	if lp := v.LinkPreview; lp != nil {
		if lp.Title != "" {
			title = lp.Title
		}
		favicon = lp.Favicon
	}
	if v.VerificationCode != "" {
		title = v.VerificationCode
		badge = d.read.Tr("验证码")
		mono = true
	}
	if v.ColorPreview != nil {
		title = v.ColorPreview.Hex()
		c := browse.DisplayColor(*v.ColorPreview)
		swatch = &c
		mono = true
	}
	if v.JSONPreview != nil {
		title = d.read.JSONPreviewTitle(*v.JSONPreview)
		badge = "JSON"
	}
	if v.QRPreview != "" {
		title = d.read.QRPreviewTitle(v.QRPreview)
		badge = "QR"
	}
	if v.VideoPreview != nil {
		badge = v.VideoPreview.Container
		if badge == "" {
			badge = d.read.Tr("视频")
		}
	}
	if v.ArchivePreview != nil {
		badge = v.ArchivePreview.Format
		if badge == "" {
			badge = d.read.Tr("压缩包")
		}
	}
	if v.TablePreview != nil {
		badge = v.TablePreview.Format
		if badge == "" {
			badge = d.read.Tr("表格")
		}
	}
	return title, badge, swatch, favicon, mono
}

func (p *quickPanelState) quickEntry(id string) (browse.Entry, bool) {
	if id == "" || p.live == nil || p.live.binding == nil {
		return browse.Entry{}, false
	}
	for _, v := range p.live.binding.read.Rows {
		if v.ID == id {
			return v, true
		}
	}
	return browse.Entry{}, false
}

func (p *quickPanelState) quickPreviewBodyKey(e qpEntry) qpPreviewBodyKey {
	key := qpPreviewBodyKey{id: e.id, kind: e.kind}
	if v, ok := p.quickEntry(e.id); ok {
		key.smartKind = v.SmartPreviewKind()
		key.rev = v.PreviewRevision
		key.hasOG = v.LinkPreview != nil && v.LinkPreview.Thumbnail != nil && v.LinkPreview.Thumbnail.Bitmap != nil
	}
	return key
}

func (p *quickPanelState) copySmartPreviewText(text string) {
	if text == "" {
		return
	}
	if p.live != nil && p.live.binding != nil && p.live.binding.read.CopyText != nil {
		_ = p.live.binding.read.CopyText(text)
	}
	p.input.Focus()
}

func (p *quickPanelState) openSmartPreviewURL(raw string) error {
	if p.live == nil || p.live.binding == nil {
		return nil
	}
	err := p.live.binding.read.OpenExternalURL(raw)
	if err == nil {
		if p.live.system != nil {
			p.live.system.Dismiss(false)
		}
		p.visible = false
		p.update()
	}
	return err
}

func (p *quickPanelState) quickPreviewPalette(k desktopkit.Kit) browse.Palette {
	pal := browse.DetailPalette(k, false, true)
	if k.Dark {
		// Quick Panel satellite canvas uses background-primary-default (#262626),
		// which equals dark separator-border (#262626). Step the card fill above
		// the satellite canvas, keep inset/footer recessed on WorkspaceSurface,
		// and use border-button-default (#404040) so card outlines and dividers
		// match the GUI detail pane's visual separation.
		pal.CardBg = k.Color("background-primary-default").MixOklab(k.Color("border-button-default"), .28)
		pal.FooterBg = k.WorkspaceSurface()
		pal.InsetBg = k.WorkspaceSurface()
		pal.Border = k.Color("border-button-default")
	}
	pal.KeepFocus = true
	pal.OnCopyText = func(text, _ string) {
		p.copySmartPreviewText(text)
	}
	pal.OnOpenURL = p.openSmartPreviewURL
	return pal
}

func (p *quickPanelState) renderQuickSmartPreview(k desktopkit.Kit, v browse.Entry) bool {
	if p.live == nil || p.live.binding == nil {
		return false
	}
	d := p.live.binding
	pal := p.quickPreviewPalette(k)
	highlights := d.read.RowTerms(v)
	switch v.SmartPreviewKind() {
	case "otp":
		d.read.RenderVerificationCode(k, v, highlights, pal)
		return true
	case "color":
		d.read.RenderColorPreview(k, v, *v.ColorPreview, pal)
		return true
	case "json":
		d.read.RenderJSONPreview(k, v, pal)
		return true
	case "link":
		d.read.RenderLinkPreviewCard(k, v, highlights, pal.CardBg, pal.FooterBg, pal.Border)
		return true
	case "video":
		d.read.RenderVideoPreview(k, v, *v.VideoPreview, pal, true)
		return true
	case "archive":
		d.read.RenderArchivePreview(k, v, *v.ArchivePreview, pal)
		return true
	case "table":
		d.read.RenderTablePreview(k, v, *v.TablePreview, pal)
		return true
	default:
		return false
	}
}

func (p *quickPanelState) renderQuickImageQR(k desktopkit.Kit, e qpEntry) {
	ui.DynamicOn(func() string {
		p.observePanel()
		if v, ok := p.quickEntry(e.id); ok {
			return v.QRPreview
		}
		return ""
	}, func(qr string) {
		if qr == "" || p.live == nil || p.live.binding == nil {
			return
		}
		pal := p.quickPreviewPalette(k)
		ui.Box().Key("qp-qr-wrap").Style(s.Width(s.Fill), s.Padding(8, 10, 10, 10), s.NoShrink(true)).Children(func() {
			p.live.binding.read.RenderQRPreview(k, qr, pal)
		})
	})
}

// Match renderLinkPreviewCover's intrinsic height before the window height cap.
// The publisher, editorial stack and URL strip cannot shrink into the artwork gap.
func (p *quickPanelState) linkCoverHeight(lp *browse.Link, displayURL string, bodyW, maxHeight float32) float32 {
	innerW := max(1, bodyW-2-2*14)
	h := float32(2 + 72 + 10 + 12) // card borders, artwork gap and editorial padding
	if lp.SiteName != "" || lp.Favicon != nil || displayURL != "" {
		h += 12 + 2*(4+1) + max(14, p.measureTextHeight(innerW, "Ag", "", 11.5, 600, maxHeight))
	}
	if lp.Title != "" {
		h += p.measureTextHeight(innerW, lp.Title, "", 15, 600, maxHeight)
	}
	if desc := browse.ShortText(lp.Description, 180); desc != "" {
		if lp.Title != "" {
			h += 5
		}
		h += p.measureTextHeight(innerW, desc, "", 12, 0, maxHeight)
	}
	if displayURL != "" {
		h += 1 + 2*9 + max(11.5, p.measureTextHeight(max(1, innerW-11.5-7), displayURL, "monospace", 11, 0, maxHeight))
	}
	return max(276, h)
}

func (p *quickPanelState) smartPreviewBodyHeight(v browse.Entry, bodyW, maxHeight float32) float32 {
	switch v.SmartPreviewKind() {
	case "color":
		// 124px hero swatch + 3 format rows (HEX/RGB/HSL) + borders.
		return 252
	case "otp":
		h := float32(118)
		if trimmed := strings.TrimSpace(v.Text); trimmed != "" && trimmed != v.VerificationCode {
			textH := p.measureTextHeight(max(1, bodyW-28), v.Text, "", 12.5, 0, maxHeight)
			h += 42 + textH
		}
		return h
	case "json":
		budget := 32
		nodes := browse.JSONDetailNodes(v.Text, 0, &budget)
		treeH := min(float32(340), float32(20+max(1, len(nodes))*26))
		return 44 + treeH + 42
	case "link":
		lp := v.LinkPreview
		displayURL := strings.TrimSpace(v.Text)
		if displayURL == "" {
			displayURL = lp.Canonical
		}
		if lp.Thumbnail != nil && lp.Thumbnail.Bitmap != nil {
			return p.linkCoverHeight(lp, displayURL, bodyW, maxHeight)
		}
		innerW := max(1, bodyW-28)
		h := float32(46) // padding + host row
		if lp.Title != "" {
			h += p.measureTextHeight(innerW, lp.Title, "", 14.5, 600, maxHeight) + 6
		}
		if lp.Description != "" {
			h += p.measureTextHeight(innerW, browse.ShortText(lp.Description, 180), "", 12, 0, maxHeight) + 6
		}
		if displayURL != "" {
			h += 22 + p.measureTextHeight(max(1, innerW-18), displayURL, "monospace", 11, 0, maxHeight)
		}
		return h
	case "video":
		h := float32(78 + 102 + 42) // hero + 2x2 specs + footer
		if lines := browse.NonEmptyTrimmedLines(v.Text); len(lines) > 1 {
			h += float32(min(len(lines), 6)) * 31
		}
		return h
	case "archive":
		ap := v.ArchivePreview
		rows := min(len(ap.Entries), 12)
		h := float32(72 + 34)
		if rows > 0 {
			h += 16 + float32(rows)*26
		}
		return h
	case "table":
		tp := v.TablePreview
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
	available := !p.live.binding.busy && (p.live.system == nil || !p.live.system.IsBusy())
	var out []qpAction
	switch {
	case v.VerificationCode != "":
		out = append(out, qpAction{id: "smart_copy_otp", label: "复制验证码", enabled: available})
	case v.ColorPreview != nil:
		out = append(out,
			qpAction{id: "smart_copy_hex", label: fmt.Sprintf(p.tr("复制 %s"), "HEX"), enabled: available},
			qpAction{id: "smart_copy_rgb", label: fmt.Sprintf(p.tr("复制 %s"), "RGB"), enabled: available},
		)
	case v.JSONPreview != nil:
		out = append(out, qpAction{id: "smart_copy_json", label: "格式化复制", enabled: available})
	case v.VideoPreview != nil:
		out = append(out, qpAction{id: "smart_copy_video", label: "复制视频信息", enabled: available})
	}
	if v.QRPreview != "" {
		if browse.QRLink(v.QRPreview) != nil {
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
		if v.VerificationCode != "" {
			p.copySmartPreviewText(v.VerificationCode)
		}
	case "smart_copy_hex":
		if v.ColorPreview != nil {
			p.copySmartPreviewText(v.ColorPreview.Hex())
		}
	case "smart_copy_rgb":
		if v.ColorPreview != nil {
			c := *v.ColorPreview
			p.copySmartPreviewText(fmt.Sprintf("rgb(%d, %d, %d)", c[0], c[1], c[2]))
		}
	case "smart_copy_json":
		if v.JSONPreview != nil {
			p.copySmartPreviewText(browse.PrettyJSONText(v.Text))
		}
	case "smart_copy_video":
		if v.VideoPreview != nil {
			p.copySmartPreviewText(p.live.binding.read.VideoPreviewCopySummary(v, *v.VideoPreview))
		}
	case "smart_copy_qr":
		if v.QRPreview != "" {
			p.copySmartPreviewText(v.QRPreview)
		}
	case "smart_open_qr":
		if link := browse.QRLink(v.QRPreview); link != nil {
			_ = p.openSmartPreviewURL(link.String())
		}
	default:
		return false
	}
	p.closeMenu()
	p.update()
	return true
}
