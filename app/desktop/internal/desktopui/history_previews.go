package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	colorful "github.com/lucasb-eyer/go-colorful"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

type previewCardPalette struct {
	cardBg      ui.Color
	footerBg    ui.Color
	insetBg     ui.Color
	border      ui.Color
	interactive bool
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
		}
	}
}

func displayColor(c builtinpreview.RGBColor) ui.Color { return ui.RGB(c[0], c[1], c[2]) }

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

func (d *viewState) renderColorPreview(c *ui.Context, k desktopkit.Kit, v entry, color builtinpreview.RGBColor, pal previewCardPalette) {
	h, s, l := (colorful.Color{
		R: float64(color[0]) / 255,
		G: float64(color[1]) / 255,
		B: float64(color[2]) / 255,
	}).Hsl()
	lightSwatch := colorLuminance(color) > 0.42
	swatchInk := ui.RGB(255, 255, 255)
	swatchPillBg := ui.RGBA(255, 255, 255, .18)
	swatchPillBorder := ui.RGBA(255, 255, 255, .24)
	toneLabel := d.tr("深色")
	if lightSwatch {
		swatchInk = ui.RGB(20, 20, 24)
		swatchPillBg = ui.RGBA(0, 0, 0, .08)
		swatchPillBorder = ui.RGBA(0, 0, 0, .14)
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

	ui.Column(c.Key("color-preview")).Radius(12).Clip().
		Background(pal.cardBg).Border(1, pal.border).Shrink(0).Children(func() {
		// Full-bleed hero swatch with contrast-aware overlay.
		ui.Column(c.Key("swatch")).FillWidth().Height(124).Padding(12, 14).
			Background(displayColor(color)).BorderWidth(0, 0, 1, 0).BorderColor(pal.border).
			Label(hexVal).Children(func() {
			ui.Row(c.Key("swatch-top")).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Row(c.Key("badge")).Padding(3, 8).Radius(999).
					Background(swatchPillBg).Border(1, swatchPillBorder).Children(func() {
					ui.Text(c.Key("badge-text"), rawBadge).FontSize(11).FontWeight(600).
						TextColor(swatchInk).SingleLine()
				})
				ui.Spacer(c)
				ui.Text(c.Key("tone"), toneLabel).FontSize(11).FontWeight(500).
					TextColor(swatchInk.Alpha(.82)).SingleLine()
			})
			ui.Spacer(c)
			ui.Text(c.Key("hero-hex"), hexVal).FontSize(22).FontWeight(700).Font("monospace").
				TextColor(swatchInk).SingleLine()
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
		ui.Column(c.Key("formats")).Background(pal.footerBg).Children(func() {
			for i, row := range rows {
				r := ui.Row(c.Key(row.name)).Padding(8, 12, 8, 14).Gap(10).AlignItems(ui.Center)
				if i > 0 {
					r.BorderWidth(1, 0, 0, 0).BorderColor(pal.border)
				}
				r.Children(func() {
					ui.Text(c.Key("lbl"), row.name).Width(36).FontSize(11).FontWeight(600).
						TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
					k.Text(c.Key("val"), row.display, desktopkit.TextProps{
						Role: desktopkit.RoleCallout, Monospace: true,
					}).Selectable().Grow(1).MinWidth(0)
					copyLabel := fmt.Sprintf(d.tr("复制 %s"), row.name)
					if k.Button(c.Key("copy"), "", desktopkit.ButtonProps{
						Variant:  desktopkit.Subtle,
						Size:     desktopkit.SizeSmall,
						Icon:     desktopkit.IconCopy,
						Label:    copyLabel,
						Tooltip:  copyLabel,
						Disabled: !pal.interactive,
					}).Clicked() {
						d.copyPreviewText(row.copyVal, fmt.Sprintf(d.tr("已复制 %s"), row.name))
					}
				})
			}
		})
	})
}

type jsonDetailState struct {
	id      string
	nodes   []jsonDetailNode
	rawOpen bool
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

func (d *viewState) renderJSONPreview(c *ui.Context, k desktopkit.Kit, v entry, pal previewCardPalette) {
	state := &d.jsonDetail
	if state.id != v.id {
		budget := 256
		*state = jsonDetailState{id: v.id, nodes: jsonDetailNodes(v.text, 0, &budget)}
	}
	badgeBg, badgeFg := k.TagTint("purple")
	ui.Column(c.Key("json-preview")).Radius(12).Clip().
		Background(pal.cardBg).Border(1, pal.border).Shrink(0).Children(func() {
		// Header bar with type summary and formatted-copy action.
		ui.Row(c.Key("header")).Padding(10, 12, 10, 14).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.border).Children(func() {
			ui.Box(c.Key("icon")).Size(22, 22).Radius(6).Background(badgeBg).Center().Shrink(0).Children(func() {
				k.Icon(c, desktopkit.IconCode, 12).TextColor(badgeFg)
			})
			k.Text(c.Key("summary"), d.jsonPreviewTitle(*v.jsonPreview), desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true,
			}).Grow(1).MinWidth(0)
			if k.Button(c.Key("copy-pretty"), d.tr("格式化复制"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Clicked() {
				d.copyPreviewText(prettyJSONText(v.text), d.tr("已复制格式化 JSON"))
			}
		})

		// Scrollable syntax-colored tree view.
		k.Scroll(c.Key("tree-scroll")).MaxHeight(340).Children(func() {
			ui.Column(c.Key("tree-pad")).Padding(10, 12).Children(func() {
				renderJSONNodes(c.Key("fields"), k, state.nodes, pal.border)
			})
		})

		// Collapsible original JSON footer.
		ui.Column(c.Key("raw-footer")).Padding(9, 14).Background(pal.footerBg).
			BorderWidth(1, 0, 0, 0).BorderColor(pal.border).Children(func() {
			k.Disclosure(c.Key("original"), d.tr("JSON 原文"), &state.rawOpen, func() {
				ui.Box(c.Key("raw-box")).Padding(10, 12).Radius(8).
					Background(pal.insetBg).Border(1, pal.border).Children(func() {
					k.Text(c.Key("text"), v.text, desktopkit.TextProps{
						Role: desktopkit.RoleCallout, Monospace: true,
					}).Selectable()
				})
			})
		})
	})
}

func jsonValueColor(k desktopkit.Kit, kind jsonValueKind) ui.Color {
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

func renderJSONKey(c *ui.Context, k desktopkit.Kit, node jsonDetailNode) {
	if node.inArray {
		ui.Text(c.Key("idx"), "["+node.key+"]").FontSize(12).Font("monospace").
			TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
		return
	}
	ui.Text(c.Key("k"), strconv.Quote(node.key)).FontSize(12).FontWeight(600).Font("monospace").
		TextColor(k.Color("status-purple-text")).SingleLine().Shrink(0)
	ui.Text(c.Key("colon"), ":").FontSize(12).Font("monospace").
		TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
}

func renderJSONNodes(c *ui.Context, k desktopkit.Kit, nodes []jsonDetailNode, border ui.Color) {
	ui.Column(c).Gap(2).Children(func() {
		for i := range nodes {
			node := &nodes[i]
			if node.kind == jsonKindEllipsis {
				ui.Text(c.Key(i), "…").Padding(2, 6, 2, 20).FontSize(12).Font("monospace").
					TextColor(k.Color("text-tertiary"))
				continue
			}
			if len(node.children) == 0 && node.kind != jsonKindObject && node.kind != jsonKindArray {
				ui.Row(c.Key(i)).Padding(3, 6, 3, 20).Gap(5).AlignItems(ui.Start).Children(func() {
					renderJSONKey(c.Key("key"), k, *node)
					ui.Text(c.Key("val"), node.value).FontSize(12).Font("monospace").
						TextColor(jsonValueColor(k, node.kind)).Selectable().Grow(1).MinWidth(0)
				})
				continue
			}

			// Container row (object or array).
			countText := fmt.Sprintf("{%d}", node.childCount)
			if node.kind == jsonKindArray {
				countText = fmt.Sprintf("[%d]", node.childCount)
			}
			if len(node.children) == 0 {
				ui.Row(c.Key(i)).Padding(3, 6, 3, 20).Gap(6).AlignItems(ui.Center).Children(func() {
					renderJSONKey(c.Key("key"), k, *node)
					ui.Box(c.Key("empty")).Padding(1, 5).Radius(4).
						Background(k.Color("background-tertiary-default")).Children(func() {
						ui.Text(c.Key("cnt"), countText).FontSize(11).Font("monospace").
							TextColor(k.Color("text-tertiary")).SingleLine()
					})
				})
				continue
			}

			ui.Column(c.Key(i)).Gap(1).Children(func() {
				btn := ui.ButtonBase(c.Key("hd")).Label(node.label).Expanded(node.open).
					Padding(4, 6).Radius(6).Gap(5).AlignItems(ui.Center).Justify(ui.Start).FillWidth()
				if btn.Hovered() {
					btn.Background(k.Color("background-secondary-hover"))
				}
				btn.Children(func() {
					chev := desktopkit.IconChevronRight
					if node.open {
						chev = desktopkit.IconChevronDown
					}
					k.Icon(c.Key("chev"), chev, 11).TextColor(k.Color("text-tertiary")).Shrink(0)
					renderJSONKey(c.Key("key"), k, *node)
					ui.Box(c.Key("badge")).Padding(1, 5).Radius(4).
						Background(k.Color("background-tertiary-default")).Shrink(0).Children(func() {
						ui.Text(c.Key("cnt"), countText).FontSize(11).Font("monospace").
							TextColor(k.Color("text-secondary")).SingleLine()
					})
				})
				if btn.Clicked() {
					node.open = !node.open
				}
				if node.open {
					ui.Column(c.Key("nested")).Margin(1, 0, 3, 10).Padding(0, 0, 0, 10).
						BorderWidth(0, 0, 0, 1).BorderColor(border).Children(func() {
						renderJSONNodes(c.Key("fields"), k, node.children, border)
					})
				}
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

func (d *viewState) renderQRPreview(c *ui.Context, k desktopkit.Kit, text string, pal previewCardPalette) {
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

	ui.Column(c.Key("qr-preview")).Radius(12).Clip().
		Background(pal.cardBg).Border(1, pal.border).Shrink(0).Children(func() {
		// Header row with kind icon and optional host domain.
		ui.Row(c.Key("header")).Padding(10, 14).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("icon")).Size(22, 22).Radius(6).Background(badgeBg).Center().Shrink(0).Children(func() {
				k.Icon(c, iconName, 12).TextColor(badgeFg)
			})
			k.Text(c.Key("title"), headerTitle, desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true,
			}).Shrink(0)
			if hostLabel != "" {
				k.Text(c.Key("host"), "· "+hostLabel, desktopkit.TextProps{
					Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true,
				}).Grow(1).MinWidth(0)
			}
		})

		// Recessed decoded payload box.
		ui.Box(c.Key("body")).Padding(0, 14, 12, 14).Children(func() {
			ui.Box(c.Key("payload-box")).FillWidth().Padding(10, 12).Radius(8).
				Background(pal.insetBg).Border(1, pal.border).Children(func() {
				ui.Text(c.Key("text"), text).FontSize(12.5).Font("monospace").
					TextColor(textColor).Selectable()
			})
		})

		// Footer action bar: Open Link (if URL) + Copy Decoded Content.
		ui.Row(c.Key("actions")).Padding(9, 14).Gap(8).AlignItems(ui.Center).
			Background(pal.footerBg).BorderWidth(1, 0, 0, 0).BorderColor(pal.border).Children(func() {
			if link != nil {
				if k.Button(c.Key("open"), d.tr("打开链接"), desktopkit.ButtonProps{
					Variant:  desktopkit.Primary,
					Size:     desktopkit.SizeSmall,
					Icon:     desktopkit.IconGlobe,
					Disabled: !pal.interactive,
				}).Clicked() {
					if err := d.openExternalURL(link.String()); err != nil {
						d.toastError(d.tr("无法打开链接。"))
					}
				}
			}
			if k.Button(c.Key("copy-qr"), d.tr("复制内容"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Clicked() {
				d.copyPreviewText(text, d.tr("已复制二维码内容"))
			}
		})
	})
}

func (d *viewState) renderVerificationCode(c *ui.Context, k desktopkit.Kit, v entry, highlights []string, pal previewCardPalette) {
	badgeBg, badgeFg := k.TagTint("blue")
	ui.Column(c.Key("verification-code")).Radius(12).Clip().
		Background(pal.cardBg).Border(1, pal.border).Shrink(0).Children(func() {
		// Header row: shield icon + label + digit count.
		ui.Row(c.Key("header")).Padding(10, 14, 0, 14).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("icon")).Size(22, 22).Radius(6).Background(badgeBg).Center().Shrink(0).Children(func() {
				k.Icon(c, desktopkit.IconShield, 12).TextColor(badgeFg)
			})
			k.Text(c.Key("label"), d.tr("验证码"), desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true,
			})
			ui.Spacer(c)
			k.Text(c.Key("digits"), fmt.Sprintf(d.tr("%d 位"), len(v.verificationCode)), desktopkit.TextProps{
				Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary,
			})
		})

		// Hero code stage with prominent monospace digits and one-click Copy Code CTA.
		ui.Row(c.Key("hero")).Padding(12, 14, 14, 14).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("code-stage")).Grow(1).MinWidth(0).Padding(10, 14).Radius(9).
				Background(pal.insetBg).Border(1, pal.border).Children(func() {
				k.HighlightedText(c.Key("code"), v.verificationCode, highlights, desktopkit.HighlightTextProps{
					FontSize: 26, FontWeight: 700, Monospace: true, SingleLine: true,
				})
			})
			if k.Button(c.Key("copy-code"), d.tr("复制验证码"), desktopkit.ButtonProps{
				Variant:  desktopkit.Primary,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Clicked() {
				d.copyPreviewText(v.verificationCode, d.tr("已复制验证码"))
			}
		})

		// Integrated original message footer when the clipboard entry contains surrounding text.
		if trimmed := strings.TrimSpace(v.text); trimmed != "" && trimmed != v.verificationCode {
			ui.Column(c.Key("original")).Padding(10, 14, 12, 14).Gap(4).
				Background(pal.footerBg).BorderWidth(1, 0, 0, 0).BorderColor(pal.border).Children(func() {
				k.Text(c.Key("orig-label"), d.tr("原文"), desktopkit.TextProps{
					Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary,
				})
				k.HighlightedText(c.Key("orig-text"), v.text, highlights, desktopkit.HighlightTextProps{
					FontSize:  12.5,
					TextColor: k.Color("text-secondary"),
				})
			})
		}
	})
}
