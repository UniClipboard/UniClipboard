package desktopui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	colorful "github.com/lucasb-eyer/go-colorful"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

type previewCardPalette struct {
	cardBg      style.Color
	footerBg    style.Color
	insetBg     style.Color
	border      style.Color
	interactive bool
	keepFocus   bool
	onCopyText  func(text, successMsg string)
	onOpenURL   func(raw string) error
}

func (pal previewCardPalette) copy(d *viewState, text, successMsg string) {
	if pal.onCopyText != nil {
		pal.onCopyText(text, successMsg)
		return
	}
	d.copyPreviewText(text, successMsg)
}

func (pal previewCardPalette) openURL(d *viewState, raw string) {
	if pal.onOpenURL != nil {
		_ = pal.onOpenURL(raw)
		return
	}
	if err := d.openExternalURL(raw); err != nil {
		d.toastError(d.tr("无法打开链接。"))
	}
}

func (pal previewCardPalette) button(el ui.Element) ui.Element {
	if pal.keepFocus {
		return el.KeepFocus()
	}
	return el
}

func (v entry) smartPreviewKind() string {
	switch {
	case v.verificationCode != "":
		return "otp"
	case v.colorPreview != nil:
		return "color"
	case v.jsonPreview != nil:
		return "json"
	case v.linkPreview != nil:
		return "link"
	case v.videoPreview != nil:
		return "video"
	case v.archivePreview != nil:
		return "archive"
	case v.tablePreview != nil:
		return "table"
	default:
		return ""
	}
}

func detailPreviewPalette(k desktopkit.Kit, drawer, interactive bool) previewCardPalette {
	if drawer {
		return previewCardPalette{
			cardBg:      k.DrawerInnerSurface(),
			footerBg:    k.CardSurface(),
			insetBg:     k.CardSurface(),
			border:      k.Color("separator-border"),
			interactive: interactive,
		}
	}
	return previewCardPalette{
		cardBg:      k.SubtleCardSurface(),
		footerBg:    k.WorkspaceSurface(),
		insetBg:     k.WorkspaceSurface(),
		border:      k.Color("separator-border"),
		interactive: interactive,
	}
}

func (d *viewState) copyPreviewText(text, successMsg string) {
	if text == "" {
		return
	}
	if d.copyText != nil {
		if err := d.copyText(text); err != nil {
			d.toastError(d.tr("复制失败"))
			return
		}
	} else {
		mygo.Clipboard.WriteText(text)
	}
	if successMsg != "" {
		d.toastSuccess(successMsg)
	}
}

func (v *entry) canLoadPreviews(it api.HistoryItem) bool {
	if canLoadLinkPreview(it) || v.verificationCandidate.End != 0 {
		return true
	}
	if it.Kind == "files" {
		return true
	}
	if it.Kind == "image" {
		return v.picture != nil && it.TotalBytes <= builtinpreview.MaxQRImageBytes
	}
	if it.Kind != "text" || v.rich != nil || len(v.text) > 32<<10 {
		return false
	}
	raw := strings.TrimSpace(v.text)
	return len(raw) != 0 && (strings.ContainsRune("#[{", rune(raw[0])) ||
		(len(raw) >= 4 && strings.EqualFold(raw[:4], "rgb(")))
}

func (v *entry) refreshPreviews(ctx context.Context, client *api.Client, it api.HistoryItem, edge int) {
	v.previewRevision = it.Revision
	v.linkPreview, v.verificationCode = nil, ""
	v.colorPreview, v.jsonPreview, v.qrPreview = nil, nil, ""
	v.videoPreview, v.archivePreview, v.tablePreview = nil, nil, nil
	codeRange := v.verificationCandidate
	if client == nil || !v.canLoadPreviews(it) {
		return
	}
	anns, err := client.HistoryAnnotations(ctx, it.ID)
	if err != nil {
		return
	}
	if canLoadLinkPreview(it) {
		v.linkPreview = loadLinkPreview(ctx, client, it.ID, edge, anns)
	}
	for _, ann := range anns {
		if len(ann.Assets) != 0 {
			continue
		}
		switch ann.Type {
		case builtinpreview.VerificationCodeAnnotation:
			if codeRange.End == 0 || v.verificationCode != "" {
				continue
			}
			var stored builtinpreview.VerificationCodeRange
			if err := json.Unmarshal(ann.Payload, &stored); err == nil && stored == codeRange {
				v.verificationCode = v.text[stored.Start:stored.End]
			}
		case builtinpreview.ColorAnnotation:
			if it.Kind != "text" || v.rich != nil || v.colorPreview != nil {
				continue
			}
			var stored builtinpreview.RGBColor
			if color, ok := builtinpreview.ParseColor(v.text); ok && json.Unmarshal(ann.Payload, &stored) == nil && stored == color {
				v.colorPreview = &color
			}
		case builtinpreview.JSONAnnotation:
			if it.Kind != "text" || v.rich != nil || v.jsonPreview != nil {
				continue
			}
			var stored builtinpreview.JSONSummary
			if summary, ok := builtinpreview.ReadJSONPreview(v.text, nil); ok && json.Unmarshal(ann.Payload, &stored) == nil && stored == summary {
				v.jsonPreview = &summary
			}
		case builtinpreview.QRAnnotation:
			if it.Kind != "image" || v.qrPreview != "" {
				continue
			}
			var decoded string
			if json.Unmarshal(ann.Payload, &decoded) == nil && builtinpreview.ValidQRText(decoded) {
				v.qrPreview = decoded
			}
		case builtinpreview.VideoAnnotation:
			if it.Kind != "files" || v.videoPreview != nil {
				continue
			}
			var vp builtinpreview.VideoPreview
			if json.Unmarshal(ann.Payload, &vp) == nil && vp.Valid() {
				v.videoPreview = &vp
			}
		case builtinpreview.ArchiveAnnotation:
			if it.Kind != "files" || v.archivePreview != nil {
				continue
			}
			if ap, ok := builtinpreview.ParseArchivePreview(ann.Payload); ok {
				v.archivePreview = &ap
			}
		case builtinpreview.TableAnnotation:
			if it.Kind != "files" || v.tablePreview != nil {
				continue
			}
			if tp, ok := builtinpreview.ParseTablePreview(ann.Payload); ok {
				v.tablePreview = &tp
			}
		}
	}
}

func displayColor(c builtinpreview.RGBColor) style.Color { return style.RGB(c[0], c[1], c[2]) }

func colorLuminance(c builtinpreview.RGBColor) float64 {
	linear := func(ch uint8) float64 {
		v := float64(ch) / 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c[0]) + 0.7152*linear(c[1]) + 0.0722*linear(c[2])
}

func (d *viewState) renderColorPreview(k desktopkit.Kit, v entry, color builtinpreview.RGBColor, pal previewCardPalette) {
	h, s, l := (colorful.Color{
		R: float64(color[0]) / 255,
		G: float64(color[1]) / 255,
		B: float64(color[2]) / 255,
	}).Hsl()
	lightSwatch := colorLuminance(color) > 0.42
	swatchInk := style.RGB(255, 255, 255)
	swatchPillBg := style.RGBA(255, 255, 255, .18)
	swatchPillBorder := style.RGBA(255, 255, 255, .24)
	toneLabel := d.tr("深色")
	if lightSwatch {
		swatchInk = style.RGB(20, 20, 24)
		swatchPillBg = style.RGBA(0, 0, 0, .08)
		swatchPillBorder = style.RGBA(0, 0, 0, .14)
		toneLabel = d.tr("浅色")
	}

	hexVal := color.Hex()
	rgbVal := fmt.Sprintf("rgb(%d, %d, %d)", color[0], color[1], color[2])
	hslDisplay := fmt.Sprintf("hsl(%.0f°, %.0f%%, %.0f%%)", h, s*100, l*100)
	hslCopy := fmt.Sprintf("hsl(%.0f, %.0f%%, %.0f%%)", h, s*100, l*100)
	rawBadge := d.tr("颜色")
	if raw := strings.TrimSpace(v.text); raw != "" && !strings.EqualFold(raw, hexVal) {
		rawBadge = raw
	}

	ui.Column().Key("color-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		// Full-bleed hero swatch with contrast-aware overlay.
		ui.Column().Key("swatch").Style(style.Width(style.Fill), style.Height(124), style.Padding(12, 14), style.Background(displayColor(color)), style.BorderColor(pal.border), style.BorderWidth(0, 0, 1, 0)).
			Label(hexVal).Children(func() {
			ui.Row().Key("swatch-top").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Row().Key("badge").Style(style.Padding(3, 8), style.Radius(999), style.Background(swatchPillBg), style.BorderWidth(1), style.BorderColor(swatchPillBorder)).Children(func() {
					ui.Text(rawBadge).Key("badge-text").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(swatchInk), style.SingleLine(true))
				})
				ui.Spacer()
				ui.Text(toneLabel).Key("tone").Style(style.FontSize(11), style.FontWeight(500), style.TextColor(swatchInk.Alpha(.82)), style.SingleLine(true))
			})
			ui.Spacer()
			ui.Text(hexVal).Key("hero-hex").Style(style.FontSize(22), style.FontWeight(700), style.Font("monospace"), style.TextColor(swatchInk), style.SingleLine(true))
		})

		// Structured color format rows with one-click copy.
		rows := []struct {
			name    string
			display string
			copyVal string
		}{
			{name: "HEX", display: hexVal, copyVal: hexVal},
			{name: "RGB", display: rgbVal, copyVal: rgbVal},
			{name: "HSL", display: hslDisplay, copyVal: hslCopy},
		}
		ui.Column().Key("formats").Style(style.Background(pal.footerBg)).Children(func() {
			for i, row := range rows {
				r := ui.Row().Key(row.name).Style(style.Padding(8, 12, 8, 14), style.Gap(10), style.Align(style.Center))
				if i > 0 {
					r.Style(style.BorderWidth(1, 0, 0, 0)).Style(style.BorderColor(pal.border))
				}
				r.Children(func() {
					ui.Text(row.name).Key("lbl").Style(style.Width(36), style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
					k.Text(row.display, desktopkit.TextProps{
						Role: desktopkit.RoleCallout, Monospace: true,
					}).Key("val").Selectable().Style(style.Grow(1)).Style(style.MinWidth(0))
					copyLabel := fmt.Sprintf(d.tr("复制 %s"), row.name)
					pal.button(k.Button("", desktopkit.ButtonProps{
						Variant:  desktopkit.Subtle,
						Size:     desktopkit.SizeSmall,
						Icon:     desktopkit.IconCopy,
						Label:    copyLabel,
						Tooltip:  copyLabel,
						Disabled: !pal.interactive,
					}).Key("copy")).OnClick(func() {
						pal.copy(d, row.copyVal, fmt.Sprintf(d.tr("已复制 %s"), row.name))
					})
				})
			}
		})
	})
}

type jsonDetailState struct {
	id      string
	nodes   []jsonDetailNode
	rawOpen *ui.Signal[bool]
}

type jsonValueKind uint8

const (
	jsonKindString jsonValueKind = iota
	jsonKindNumber
	jsonKindBool
	jsonKindNull
	jsonKindObject
	jsonKindArray
	jsonKindEllipsis
)

type jsonDetailNode struct {
	key        string
	inArray    bool
	kind       jsonValueKind
	value      string
	childCount int
	label      string
	children   []jsonDetailNode
	open       bool
}

func jsonDetailNodes(text string, depth int, budget *int) []jsonDetailNode {
	var nodes []jsonDetailNode
	summary, ok := builtinpreview.ReadJSONPreview(text, func(key string, raw jsontext.Value) {
		if *budget == 0 || depth == 16 {
			return
		}
		*budget = *budget - 1
		label := strconv.Quote(key) + ": "
		node := jsonDetailNode{
			key:   key,
			value: shortText(string(raw), 160),
			label: label + shortText(string(raw), 160),
		}
		switch raw.Kind() {
		case jsontext.Kind('{'):
			node.kind = jsonKindObject
			node.label = label + "{…}"
			node.value = ""
			if childSummary, ok := builtinpreview.ReadJSONPreview(string(raw), nil); ok {
				node.childCount = childSummary.Count
			}
			node.children = jsonDetailNodes(string(raw), depth+1, budget)
		case jsontext.Kind('['):
			node.kind = jsonKindArray
			node.label = label + "[…]"
			node.value = ""
			if childSummary, ok := builtinpreview.ReadJSONPreview(string(raw), nil); ok {
				node.childCount = childSummary.Count
			}
			node.children = jsonDetailNodes(string(raw), depth+1, budget)
		case jsontext.Kind('"'):
			node.kind = jsonKindString
		case jsontext.Kind('0'):
			node.kind = jsonKindNumber
		case jsontext.Kind('t'), jsontext.Kind('f'):
			node.kind = jsonKindBool
		default:
			node.kind = jsonKindNull
		}
		nodes = append(nodes, node)
	})
	if ok && summary.Kind == "array" {
		for i := range nodes {
			nodes[i].inArray = true
		}
	}
	if ok && len(nodes) < summary.Count {
		nodes = append(nodes, jsonDetailNode{kind: jsonKindEllipsis, label: "…"})
	}
	return nodes
}

func prettyJSONText(raw string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(strings.TrimSpace(raw)), "", "  "); err != nil {
		return raw
	}
	return out.String()
}

func (d *viewState) jsonPreviewTitle(summary builtinpreview.JSONSummary) string {
	if summary.Kind == "array" {
		return fmt.Sprintf(d.tr("JSON 数组 · %d 项"), summary.Count)
	}
	return fmt.Sprintf(d.tr("JSON 对象 · %d 个字段"), summary.Count)
}

func (d *viewState) renderJSONPreview(k desktopkit.Kit, v entry, pal previewCardPalette) {
	state := &d.jsonDetail
	if state.id != v.id {
		budget := 256
		*state = jsonDetailState{id: v.id, rawOpen: ui.NewSignal(false), nodes: jsonDetailNodes(v.text, 0, &budget)}
	}
	badgeBg, badgeFg := k.TagTint("purple")
	ui.Column().Key("json-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		// Header bar with type summary and formatted-copy action.
		ui.Row().Key("header").Style(style.Padding(10, 12, 10, 14), style.Gap(8), style.Align(style.Center), style.BorderColor(pal.border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Key("icon").Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				k.Icon(desktopkit.IconCode, 12).Style(style.TextColor(badgeFg))
			})
			k.Text(d.jsonPreviewTitle(*v.jsonPreview), desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true,
			}).Key("summary").Style(style.Grow(1)).Style(style.MinWidth(0))
			pal.button(k.Button(d.tr("格式化复制"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-pretty")).OnClick(func() {
				pal.copy(d, prettyJSONText(v.text), d.tr("已复制格式化 JSON"))
			})
		})

		// Scrollable syntax-colored tree view.
		k.Scroll().Key("tree-scroll").Style(style.MaxHeight(340)).Children(func() {
			ui.Column().Key("tree-pad").Style(style.Padding(10, 12)).Children(func() {
				renderJSONNodes(k, state.nodes, pal.border, pal.keepFocus)
			})
		})

		// Collapsible original JSON footer.
		ui.Column().Key("raw-footer").Style(style.Padding(9, 14), style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			k.Disclosure(d.tr("JSON 原文"), state.rawOpen, func() {
				ui.Box().Key("raw-box").Style(style.Padding(10, 12), style.Radius(8), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.border)).Children(func() {
					k.Text(v.text, desktopkit.TextProps{
						Role: desktopkit.RoleCallout, Monospace: true,
					}).Key("text").Selectable()
				})
			}).Key("original")
		})
	})
}

func jsonValueColor(k desktopkit.Kit, kind jsonValueKind) style.Color {
	switch kind {
	case jsonKindString:
		return k.Color("status-lime-text")
	case jsonKindNumber:
		return k.Color("status-blue-text")
	case jsonKindBool:
		return k.Color("status-orange-text")
	default:
		return k.Color("text-tertiary")
	}
}

func renderJSONKey(k desktopkit.Kit, node jsonDetailNode) {
	if node.inArray {
		ui.Text("["+node.key+"]").Key("idx").Style(style.FontSize(12), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
		return
	}
	ui.Text(strconv.Quote(node.key)).Key("k").Style(style.FontSize(12), style.FontWeight(600), style.Font("monospace"), style.TextColor(k.Color("status-purple-text")), style.SingleLine(true), style.NoShrink(true))
	ui.Text(":").Key("colon").Style(style.FontSize(12), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
}

func renderJSONNodes(k desktopkit.Kit, nodes []jsonDetailNode, border style.Color, keepFocus bool) {
	ui.Column().Style(style.Gap(2)).Children(func() {
		for i := range nodes {
			node := &nodes[i]
			if node.kind == jsonKindEllipsis {
				ui.Text("…").Key(i).Style(style.Padding(2, 6, 2, 20), style.FontSize(12), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")))
				continue
			}
			if len(node.children) == 0 && node.kind != jsonKindObject && node.kind != jsonKindArray {
				ui.Row().Key(i).Style(style.Padding(3, 6, 3, 20), style.Gap(5), style.Align(style.Start)).Children(func() {
					renderJSONKey(k, *node)
					ui.Text(node.value).Key("val").Style(style.FontSize(12), style.Font("monospace"), style.TextColor(jsonValueColor(k, node.kind)), style.Grow(1), style.MinWidth(0)).Selectable()
				})
				continue
			}

			// Container row (object or array).
			countText := fmt.Sprintf("{%d}", node.childCount)
			if node.kind == jsonKindArray {
				countText = fmt.Sprintf("[%d]", node.childCount)
			}
			if len(node.children) == 0 {
				ui.Row().Key(i).Style(style.Padding(3, 6, 3, 20), style.Gap(6), style.Align(style.Center)).Children(func() {
					renderJSONKey(k, *node)
					ui.Box().Key("empty").Style(style.Padding(1, 5), style.Radius(4), style.Background(k.Color("background-tertiary-default"))).Children(func() {
						ui.Text(countText).Key("cnt").Style(style.FontSize(11), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
					})
				})
				continue
			}

			ui.Column().Key(i).Style(style.Gap(1)).Children(func() {
				open := ui.NewSignal(node.open)
				btn := ui.ButtonBase().Key("hd").Label(node.label).Expanded(open).
					Style(style.Padding(4, 6), style.Radius(6), style.Gap(5), style.Align(style.Center), style.Justify(style.Start), style.Width(style.Fill))
				if keepFocus {
					btn.KeepFocus()
				}
				btn.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
				btn.Children(func() {
					ui.DynamicOn(open.Get, func(expanded bool) {
						chev := desktopkit.IconChevronRight
						if expanded {
							chev = desktopkit.IconChevronDown
						}
						k.Icon(chev, 11).Key("chev").Style(style.TextColor(k.Color("text-tertiary")), style.NoShrink(true))
					})
					renderJSONKey(k, *node)
					ui.Box().Key("badge").Style(style.Padding(1, 5), style.Radius(4), style.Background(k.Color("background-tertiary-default")), style.NoShrink(true)).Children(func() {
						ui.Text(countText).Key("cnt").Style(style.FontSize(11), style.Font("monospace"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
					})
				})
				btn.OnClick(func() {
					node.open = !open.Peek()
					open.Set(node.open)
				})
				ui.Show(open.Get, func() {
					ui.Column().Key("nested").Style(style.Margin(1, 0, 3, 10), style.Padding(0, 0, 0, 10), style.BorderColor(border), style.BorderWidth(0, 0, 0, 1)).Children(func() {
						renderJSONNodes(k, node.children, border, keepFocus)
					})
				})
			})
		}
	})
}

func qrLink(text string) *url.URL {
	u, err := url.Parse(validHTTPURL(text))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return nil
	}
	return u
}

func (d *viewState) qrPreviewTitle(text string) string {
	if link := qrLink(text); link != nil {
		return d.tr("二维码链接") + " · " + link.Hostname()
	}
	return d.tr("二维码文本")
}

func (d *viewState) renderQRPreview(k desktopkit.Kit, text string, pal previewCardPalette) {
	link := qrLink(text)
	iconName := desktopkit.IconText
	badgeBg, badgeFg := k.TagTint("purple")
	headerTitle := d.tr("二维码文本")
	hostLabel := ""
	textColor := k.Color("text-primary")
	if link != nil {
		iconName = desktopkit.IconLink
		badgeBg, badgeFg = k.TagTint("blue")
		headerTitle = d.tr("二维码链接")
		hostLabel = link.Hostname()
		textColor = k.Color("accent-500")
	}

	ui.Column().Key("qr-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		// Header row with kind icon and optional host domain.
		ui.Row().Key("header").Style(style.Padding(10, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Key("icon").Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				k.Icon(iconName, 12).Style(style.TextColor(badgeFg))
			})
			k.Text(headerTitle, desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true,
			}).Key("title").Style(style.Shrink(0))
			if hostLabel != "" {
				k.Text("· "+hostLabel, desktopkit.TextProps{
					Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true,
				}).Key("host").Style(style.Grow(1)).Style(style.MinWidth(0))
			}
		})

		// Recessed decoded payload box.
		ui.Box().Key("body").Style(style.Padding(0, 14, 12, 14)).Children(func() {
			ui.Box().Key("payload-box").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.border)).Children(func() {
				ui.Text(text).Key("text").Style(style.FontSize(12.5), style.Font("monospace"), style.TextColor(textColor)).Selectable()
			})
		})

		// Footer action bar: Open Link (if URL) + Copy Decoded Content.
		ui.Row().Key("actions").Style(style.Padding(9, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			if link != nil {
				pal.button(k.Button(d.tr("打开链接"), desktopkit.ButtonProps{
					Variant:  desktopkit.Primary,
					Size:     desktopkit.SizeSmall,
					Icon:     desktopkit.IconGlobe,
					Disabled: !pal.interactive,
				}).Key("open")).OnClick(func() {
					pal.openURL(d, link.String())
				})
			}
			pal.button(k.Button(d.tr("复制内容"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-qr")).OnClick(func() {
				pal.copy(d, text, d.tr("已复制二维码内容"))
			})
		})
	})
}

func (d *viewState) renderVerificationCode(k desktopkit.Kit, v entry, highlights []string, pal previewCardPalette) {
	badgeBg, badgeFg := k.TagTint("blue")
	ui.Column().Key("verification-code").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		// Header row: shield icon + label + digit count.
		ui.Row().Key("header").Style(style.Padding(10, 14, 0, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Key("icon").Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				k.Icon(desktopkit.IconShield, 12).Style(style.TextColor(badgeFg))
			})
			k.Text(d.tr("验证码"), desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true,
			}).Key("label")
			ui.Spacer()
			k.Text(fmt.Sprintf(d.tr("%d 位"), len(v.verificationCode)), desktopkit.TextProps{
				Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary,
			}).Key("digits")
		})

		// Hero code stage with prominent monospace digits and one-click Copy Code CTA.
		ui.Row().Key("hero").Style(style.Padding(12, 14, 14, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Box().Key("code-stage").Style(style.Grow(1), style.MinWidth(0), style.Padding(10, 14), style.Radius(9), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.border)).Children(func() {
				k.HighlightedText(v.verificationCode, highlights, desktopkit.HighlightTextProps{
					FontSize: 26, FontWeight: 700, Monospace: true, SingleLine: true,
				}).Key("code")
			})
			pal.button(k.Button(d.tr("复制验证码"), desktopkit.ButtonProps{
				Variant:  desktopkit.Primary,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-code")).OnClick(func() {
				pal.copy(d, v.verificationCode, d.tr("已复制验证码"))
			})
		})

		// Integrated original message footer when the clipboard entry contains surrounding text.
		if trimmed := strings.TrimSpace(v.text); trimmed != "" && trimmed != v.verificationCode {
			ui.Column().Key("original").Style(style.Padding(10, 14, 12, 14), style.Gap(4), style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				k.Text(d.tr("原文"), desktopkit.TextProps{
					Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary,
				}).Key("orig-label")
				k.HighlightedText(v.text, highlights, desktopkit.HighlightTextProps{
					FontSize:  12.5,
					TextColor: k.Color("text-secondary"),
				}).Key("orig-text")
			})
		}
	})
}

func (d *viewState) videoPreviewSpecLine(vp builtinpreview.VideoPreview) string {
	var parts []string
	if tier := vp.ResolutionTier(); tier != "" {
		parts = append(parts, tier)
	}
	if vp.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%dfps", vp.FPS))
	}
	if vp.VideoCodec != "" {
		parts = append(parts, vp.VideoCodec)
	}
	if vp.HasAudio != nil && !*vp.HasAudio {
		parts = append(parts, d.tr("无音轨"))
	} else if vp.AudioCodec != "" {
		parts = append(parts, vp.AudioCodec)
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) videoPreviewExcerpt(vp builtinpreview.VideoPreview) string {
	var parts []string
	if vp.Container != "" {
		parts = append(parts, vp.Container)
	}
	if dur := vp.FormatDuration(); dur != "" {
		parts = append(parts, dur)
	}
	if spec := d.videoPreviewSpecLine(vp); spec != "" {
		parts = append(parts, spec)
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) videoPreviewCopySummary(v entry, vp builtinpreview.VideoPreview) string {
	name := vp.Filename
	if name == "" {
		name = d.entryTitle(v)
	}
	var parts []string
	if vp.Container != "" {
		parts = append(parts, vp.Container)
	}
	if dur := vp.FormatDuration(); dur != "" {
		parts = append(parts, dur)
	}
	if vp.Width > 0 && vp.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", vp.Width, vp.Height))
	}
	if vp.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%dfps", vp.FPS))
	}
	if vp.VideoCodec != "" {
		parts = append(parts, vp.VideoCodec)
	}
	if vp.HasAudio != nil && !*vp.HasAudio {
		parts = append(parts, d.tr("无音轨"))
	} else if vp.AudioCodec != "" {
		parts = append(parts, vp.AudioCodec)
	}
	if br := vp.FormatBitrate(); br != "" {
		parts = append(parts, br)
	}
	if len(parts) == 0 {
		return name
	}
	return fmt.Sprintf("%s (%s)", name, strings.Join(parts, " · "))
}

// renderVideoPreview renders the Lite video container metadata card for both the
// split detail pane and the grid floating drawer. It intentionally displays only
// video-specific technical attributes so it never duplicates the 3-column facts
// strip (kind, size, source device) below.
func (d *viewState) renderVideoPreview(k desktopkit.Kit, v entry, vp builtinpreview.VideoPreview, pal previewCardPalette, drawer bool) {
	displayName := vp.Filename
	if displayName == "" {
		displayName = d.entryTitle(v)
	}
	ui.Column().Key("video-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		d.renderVideoPreviewHero(k, vp, pal, displayName)
		renderVideoPreviewFiles(k, v.text, pal)
		d.renderVideoPreviewSpecs(k, vp, pal, drawer)
		// Footer action bar: one-click copy of formatted video metadata.
		ui.Row().Key("footer").Style(style.Padding(8, 12, 8, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Spacer()
			pal.button(k.Button(d.tr("复制视频信息"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-meta")).OnClick(func() {
				pal.copy(d, d.videoPreviewCopySummary(v, vp), d.tr("已复制视频信息"))
			})
		})
	})
}

func (d *viewState) renderVideoPreviewHero(k desktopkit.Kit, vp builtinpreview.VideoPreview, pal previewCardPalette, displayName string) {
	purpleBg, purpleFg := k.TagTint("purple")
	dur, ratioLabel := vp.FormatDuration(), vp.AspectLabel()
	// Hero row: aspect silhouette badge + filename + semantic pills + tabular duration.
	ui.Row().Key("hero").Style(style.Padding(14, 15), style.Gap(13), style.Align(style.Center)).Children(func() {
		ui.Column().Key("aspect-frame").Style(style.Width(64), style.Height(48), style.Radius(9), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.border), style.Justify(style.Center), style.Align(style.Center), style.Gap(2), style.NoShrink(true)).AccessHidden(true).Children(func() {
			fw, fh := float32(40), float32(24)
			if vp.Portrait() {
				fw, fh = 19, 30
			}
			ui.Box().Key("silhouette").Style(style.Width(fw), style.Height(fh), style.Radius(4), style.Background(purpleBg), style.BorderWidth(1.2), style.BorderColor(purpleFg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Box().Key("play").Style(style.Width(10), style.Height(10)).Draw(func(pt *ui.Painter, r ui.Rect) {
					var path ui.Path
					path.MoveTo(r.X+2.5, r.Y+1.5)
					path.LineTo(r.X+8.5, r.Y+5)
					path.LineTo(r.X+2.5, r.Y+8.5)
					path.Close()
					pt.FillPath(&path, purpleFg)
				})
			})
			ui.Text(ratioLabel).Key("ratio").Style(style.FontSize(8.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})

		ui.Column().Key("main").Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			ui.Row().Key("title-row").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Text(displayName, desktopkit.TextProps{
					Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true,
				}).Key("name").Style(style.Grow(1)).Style(style.MinWidth(0))
				if dur != "" {
					ui.Box().Key("dur-box").Style(style.Padding(3, 8), style.Radius(7), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
						ui.Text(dur).Key("dur").Style(style.FontSize(13.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					})
				}
			})
			d.renderVideoPreviewBadges(k, vp, purpleBg, purpleFg)
		})
	})
}

func (d *viewState) renderVideoPreviewBadges(k desktopkit.Kit, vp builtinpreview.VideoPreview, purpleBg, purpleFg style.Color) {
	blueBg, blueFg := k.TagTint("blue")
	tier := vp.ResolutionTier()
	ui.Row().Key("pills").Style(style.Gap(5), style.Align(style.Center)).Children(func() {
		pill := func(key, text string, bg, fg style.Color) {
			ui.Box().Key(key).Style(style.Padding(2, 6), style.Radius(4.5), style.Background(bg), style.NoShrink(true)).Children(func() {
				ui.Text(text).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
			})
		}
		pill("cont", vp.Container, purpleBg, purpleFg)
		if tier != "" {
			label := tier
			if vp.FPS > 0 {
				label += fmt.Sprintf(" · %dfps", vp.FPS)
			}
			pill("res", label, k.Color("background-tertiary-default"), k.Color("text-secondary"))
		}
		if vp.Portrait() {
			pill("portrait", d.tr("竖屏"), blueBg, blueFg)
		}
		if vp.HasAudio != nil && !*vp.HasAudio {
			pill("muted", d.tr("无音轨"), k.Color("background-tertiary-default"), k.Color("text-secondary"))
		}
		if vp.FileCount > 1 {
			pill("multi", fmt.Sprintf(d.tr("%d 个文件"), vp.FileCount), k.Color("background-tertiary-default"), k.Color("text-secondary"))
		}
	})
}

func renderVideoPreviewFiles(k desktopkit.Kit, text string, pal previewCardPalette) {
	purpleBg, purpleFg := k.TagTint("purple")
	// Multi-file breakdown when the clip carries multiple files alongside the video.
	if lines := nonEmptyTrimmedLines(text); len(lines) > 1 {
		ui.Column().Key("files").Style(style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			limit := min(len(lines), 6)
			for i := range limit {
				row := ui.Row().Key(i).Style(style.Padding(7, 14), style.Gap(8), style.Align(style.Center))
				if i > 0 {
					row.Style(style.BorderWidth(1, 0, 0, 0)).Style(style.BorderColor(pal.border))
				}
				name := lines[i]
				row.Children(func() {
					if builtinpreview.IsVideoFilename(name) {
						ui.Box().Key("ext").Style(style.Padding(1, 5), style.Radius(4), style.Background(purpleBg), style.NoShrink(true)).Children(func() {
							ui.Text(builtinpreview.VideoContainerFromName(name)).Style(style.FontSize(9.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(purpleFg), style.SingleLine(true))
						})
					} else {
						k.Icon(desktopkit.IconFile, 13).Key("ico").Style(style.TextColor(k.Color("text-tertiary"))).Style(style.Shrink(0))
					}
					k.Text(name, desktopkit.TextProps{
						Role: desktopkit.RoleCaption, Truncate: true,
					}).Key("fn").Style(style.Grow(1)).Style(style.MinWidth(0))
				})
			}
		})
	}
}

func (d *viewState) renderVideoPreviewSpecs(k desktopkit.Kit, vp builtinpreview.VideoPreview, pal previewCardPalette, drawer bool) {
	dimVal := "—"
	if vp.Width > 0 && vp.Height > 0 {
		dimVal = fmt.Sprintf("%d × %d", vp.Width, vp.Height)
		if vp.FPS > 0 {
			dimVal += fmt.Sprintf(" · %d fps", vp.FPS)
		}
	} else if vp.FPS > 0 {
		dimVal = fmt.Sprintf("%d fps", vp.FPS)
	}
	vCodec := vp.VideoCodec
	if vCodec == "" {
		vCodec = "—"
	}
	aCodec := vp.AudioCodec
	if vp.HasAudio != nil && !*vp.HasAudio {
		aCodec = d.tr("无音轨")
	} else if aCodec == "" {
		aCodec = "—"
	}
	bitrate := vp.FormatBitrate()
	if bitrate == "" {
		bitrate = "—"
	}

	// Video-specific technical spec strip (4 columns in detail, 2x2 in drawer).
	type specItem struct {
		key, label, val string
		weight          float32
	}
	specs := []specItem{
		{key: "dim", label: d.tr("分辨率 / 帧率"), val: dimVal, weight: 1.75},
		{key: "vcodec", label: d.tr("视频编码"), val: vCodec, weight: 1},
		{key: "acodec", label: d.tr("音频轨道"), val: aCodec, weight: 1},
		{key: "bitrate", label: d.tr("码率"), val: bitrate, weight: 1.15},
	}
	renderSpecCell := func(it specItem, rightBorder bool, grow float32) {
		cell := ui.Column().Key(it.key).Style(style.Grow(grow), style.Basis(0), style.MinWidth(0), style.Padding(9, 12), style.Gap(2))
		if rightBorder {
			cell.Style(style.BorderWidth(0, 1, 0, 0)).Style(style.BorderColor(pal.border))
		}
		cell.Children(func() {
			ui.Text(it.label).Key("k").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Text(it.val).Key("v").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		})
	}
	if drawer {
		ui.Column().Key("specs").Style(style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Key("r0").Style(style.Align(style.Stretch)).Children(func() {
				renderSpecCell(specs[0], true, 1)
				renderSpecCell(specs[1], false, 1)
			})
			ui.Row().Key("r1").Style(style.Align(style.Stretch), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				renderSpecCell(specs[2], true, 1)
				renderSpecCell(specs[3], false, 1)
			})
		})
	} else {
		ui.Row().Key("specs").Style(style.Background(pal.footerBg), style.BorderColor(pal.border), style.Align(style.Stretch), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			for i, it := range specs {
				renderSpecCell(it, i < len(specs)-1, it.weight)
			}
		})
	}
}

func nonEmptyTrimmedLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (d *viewState) archivePreviewExcerpt(ap builtinpreview.ArchivePreview) string {
	var parts []string
	if ap.Format != "" {
		parts = append(parts, ap.Format)
	}
	if ap.TotalFiles > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", ap.TotalFiles, d.tr("个文件")))
	}
	if ap.TotalDirs > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", ap.TotalDirs, d.tr("个文件夹")))
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) archivePreviewSummary(ap builtinpreview.ArchivePreview) string {
	var summary []string
	if ap.TotalFiles > 0 {
		summary = append(summary, fmt.Sprintf("%d %s", ap.TotalFiles, d.tr("个文件")))
	}
	if ap.TotalDirs > 0 {
		summary = append(summary, fmt.Sprintf("%d %s", ap.TotalDirs, d.tr("个文件夹")))
	}
	if ap.UncompressedBytes > 0 {
		summary = append(summary, fmt.Sprintf("%s %s", d.tr("解压后"), humanBytes(ap.UncompressedBytes)))
	}
	return strings.Join(summary, " · ")
}

func (d *viewState) renderArchiveEntries(k desktopkit.Kit, entries []builtinpreview.ArchiveEntry, pal previewCardPalette) {
	if len(entries) == 0 {
		return
	}
	ui.Column().Key("entries").Style(style.Padding(8, 12), style.Gap(3), style.Background(pal.insetBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		limit := min(len(entries), 12)
		for i := range limit {
			d.renderArchiveEntryRow(k, entries[i])
		}
	})
}

func (d *viewState) renderArchiveEntryRow(k desktopkit.Kit, ent builtinpreview.ArchiveEntry) {
	ui.Row().Style(style.Padding(4, 6), style.Gap(8), style.Align(style.Center)).Children(func() {
		icon := desktopkit.IconFile
		label := ent.Name
		if ent.IsDir {
			icon = desktopkit.IconFolder
			label += "/"
		}
		k.Icon(icon, 14).Key("ic")
		ui.Text(label).Key("nm").Style(style.FontSize(12), style.Font("monospace"), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		if meta := d.archiveEntryMeta(ent); meta != "" {
			ui.Text(meta).Key("sz").Style(style.FontSize(11), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
		}
	})
}

func (d *viewState) archiveEntryMeta(ent builtinpreview.ArchiveEntry) string {
	if ent.IsDir && ent.ChildCount > 0 {
		return fmt.Sprintf("%d %s", ent.ChildCount, d.tr("项"))
	}
	if ent.Size > 0 {
		return humanBytes(ent.Size)
	}
	return ""
}

func (d *viewState) renderArchivePreview(k desktopkit.Kit, v entry, ap builtinpreview.ArchivePreview, pal previewCardPalette) {
	orangeBg, orangeFg := k.TagTint("orange")
	displayName := cmp.Or(ap.Filename, d.entryTitle(v))
	summary := d.archivePreviewSummary(ap)

	ui.Column().Key("archive-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		ui.Row().Key("hero").Style(style.Padding(14, 15), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Box().Key("badge").Style(style.Width(42), style.Height(42), style.Radius(10), style.Background(orangeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				ui.Text(ap.Format).Key("fmt").Style(style.FontSize(10), style.FontWeight(700), style.Font("monospace"), style.TextColor(orangeFg), style.SingleLine(true))
			})
			ui.Column().Key("main").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				k.Text(displayName, desktopkit.TextProps{
					Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true,
				}).Key("name")
				if summary != "" {
					ui.Text(summary).Key("sub").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
				}
			})
		})

		d.renderArchiveEntries(k, ap.Entries, pal)

		ui.Row().Key("footer").Style(style.Padding(8, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			shown := min(len(ap.Entries), 12)
			footText := fmt.Sprintf(d.tr("第一层共 %d 项"), len(ap.Entries))
			if ap.Truncated || len(ap.Entries) > shown {
				footText = fmt.Sprintf(d.tr("仅显示第一层前 %d 项"), shown)
			}
			ui.Text(footText).Key("foot-info").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Spacer()
			ui.Text(ap.Format).Key("foot-fmt").Style(style.FontSize(11), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
	})
}

func (d *viewState) tablePreviewExcerpt(tp builtinpreview.TablePreview) string {
	var parts []string
	if tp.Format != "" {
		parts = append(parts, tp.Format)
	}
	if tp.TotalCols > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", tp.TotalCols, d.tr("列")))
	}
	if tp.TotalRows > 0 {
		prefix := ""
		if tp.EstimatedRows {
			prefix = "~"
		}
		parts = append(parts, fmt.Sprintf("%s%d %s", prefix, tp.TotalRows, d.tr("行")))
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) tablePreviewSubtitle(tp builtinpreview.TablePreview) string {
	var sub []string
	if tp.ActiveSheet != "" {
		sub = append(sub, tp.ActiveSheet)
	}
	if len(tp.Sheets) > 1 {
		sub = append(sub, fmt.Sprintf(d.tr("共 %d 个工作表"), len(tp.Sheets)))
	}
	if tp.TotalCols > 0 {
		prefix := ""
		if tp.EstimatedRows {
			prefix = "~"
		}
		sub = append(sub, fmt.Sprintf("%s%d %s × %d %s", prefix, tp.TotalRows, d.tr("行"), tp.TotalCols, d.tr("列")))
	}
	return strings.Join(sub, " · ")
}

func (d *viewState) renderTableGrid(k desktopkit.Kit, tp builtinpreview.TablePreview, cols int, pal previewCardPalette) {
	if cols <= 0 {
		return
	}
	ui.Column().Key("grid").Style(style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Key("hdr").Style(style.Padding(7, 12), style.Gap(8), style.Background(pal.footerBg)).Children(func() {
			for col := range cols {
				ui.Text(tp.Headers[col]).Key(fmt.Sprint("h", col)).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-secondary")), style.SingleLine(true), style.Grow(1), style.Basis(0), style.MinWidth(0))
			}
		})
		rowLimit := min(len(tp.Rows), 5)
		for r := range rowLimit {
			renderTableDataRow(k, tp.Rows[r], cols, pal.border)
		}
	})
}

func renderTableDataRow(k desktopkit.Kit, row []string, cols int, border style.Color) {
	ui.Row().Style(style.Padding(6, 12), style.Gap(8), style.BorderColor(border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		for col := range cols {
			val := ""
			if col < len(row) {
				val = row[col]
			}
			ui.Text(val).Key(fmt.Sprint("c", col)).Style(style.FontSize(11.5), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.Grow(1), style.Basis(0), style.MinWidth(0))
		}
	})
}

func (d *viewState) renderTablePreview(k desktopkit.Kit, v entry, tp builtinpreview.TablePreview, pal previewCardPalette) {
	greenBg, greenFg := k.TagTint("green")
	displayName := cmp.Or(tp.Filename, d.entryTitle(v))
	subtitle := d.tablePreviewSubtitle(tp)
	cols := min(len(tp.Headers), 4)

	ui.Column().Key("table-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
		ui.Row().Key("hero").Style(style.Padding(14, 15), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Box().Key("badge").Style(style.Width(42), style.Height(42), style.Radius(10), style.Background(greenBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				ui.Text(tp.Format).Key("fmt").Style(style.FontSize(10), style.FontWeight(700), style.Font("monospace"), style.TextColor(greenFg), style.SingleLine(true))
			})
			ui.Column().Key("main").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				k.Text(displayName, desktopkit.TextProps{
					Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true,
				}).Key("name")
				if subtitle != "" {
					ui.Text(subtitle).Key("sub").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
				}
			})
		})

		if cols > 0 {
			d.renderTableGrid(k, tp, cols, pal)
		} else if len(tp.Sheets) > 0 {
			renderTableSheetsOverview(k, tp.Sheets, pal)
		}

		ui.Row().Key("footer").Style(style.Padding(8, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.footerBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			foot := fmt.Sprintf(d.tr("已预览前 %d 行"), len(tp.Rows))
			if cols == 0 && len(tp.Sheets) > 0 {
				foot = fmt.Sprintf(d.tr("共 %d 个工作表"), len(tp.Sheets))
			} else if tp.TotalCols > cols {
				foot += fmt.Sprintf(d.tr(" · 仅显示前 %d/%d 列"), cols, tp.TotalCols)
			}
			ui.Text(foot).Key("foot-info").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Spacer()
			right := tp.Format
			if tp.Delimiter != "" {
				right += " · " + tp.Delimiter
			}
			ui.Text(right).Key("foot-fmt").Style(style.FontSize(11), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
	})
}

func renderTableSheetsOverview(k desktopkit.Kit, sheets []string, pal previewCardPalette) {
	ui.Row().Key("sheets").Style(style.Padding(10, 14), style.Gap(6), style.Align(style.Center), style.Background(pal.insetBg), style.BorderColor(pal.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		limit := min(len(sheets), 6)
		for i := range limit {
			ui.Box().Key(fmt.Sprint("sh", i)).Style(style.Padding(3, 8), style.Radius(6), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(pal.border), style.NoShrink(true)).Children(func() {
				ui.Text(sheets[i]).Key("nm").Style(style.FontSize(11), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
		}
	})
}
