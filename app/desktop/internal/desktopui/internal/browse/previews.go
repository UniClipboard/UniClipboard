package browse

import (
	"bytes"
	"cmp"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	colorful "github.com/lucasb-eyer/go-colorful"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func (d *View) OpenExternalURL(raw string) error {
	target := history.HTTPURL(raw)
	if target == "" {
		return errors.New("only http and https URLs are supported")
	}
	if d.OpenURL != nil {
		return d.OpenURL(target)
	}
	return errors.New("URL opener unavailable")
}

type Palette struct {
	CardBg      style.Color
	FooterBg    style.Color
	InsetBg     style.Color
	Border      style.Color
	interactive bool
	KeepFocus   bool
	OnCopyText  func(text, successMsg string)
	OnOpenURL   func(raw string) error
}

func (pal Palette) copy(d *View, text, successMsg string) {
	if pal.OnCopyText != nil {
		pal.OnCopyText(text, successMsg)
		return
	}
	d.CopyPreviewText(text, successMsg)
}

func (pal Palette) openURL(d *View, raw string) {
	if pal.OnOpenURL != nil {
		_ = pal.OnOpenURL(raw)
		return
	}
	if err := d.OpenExternalURL(raw); err != nil {
		d.Toasts.Error(d.Tr("无法打开链接。"))
	}
}

func (pal Palette) button(el ui.Element) ui.Element {
	if pal.KeepFocus {
		return el.KeepFocus()
	}
	return el
}

func (v Entry) SmartPreviewKind() string {
	switch {
	case v.VerificationCode != "":
		return "otp"
	case v.ColorPreview != nil:
		return "color"
	case v.JSONPreview != nil:
		return "json"
	case v.LinkPreview != nil:
		return "link"
	case v.VideoPreview != nil:
		return "video"
	case v.ArchivePreview != nil:
		return "archive"
	case v.TablePreview != nil:
		return "table"
	default:
		return ""
	}
}

func DetailPalette(k desktopkit.Kit, drawer, interactive bool) Palette {
	if drawer {
		return Palette{
			CardBg:      k.DrawerInnerSurface(),
			FooterBg:    k.CardSurface(),
			InsetBg:     k.CardSurface(),
			Border:      k.Color("separator-border"),
			interactive: interactive,
		}
	}
	return Palette{
		CardBg:      k.SubtleCardSurface(),
		FooterBg:    k.WorkspaceSurface(),
		InsetBg:     k.WorkspaceSurface(),
		Border:      k.Color("separator-border"),
		interactive: interactive,
	}
}

func (d *View) CopyPreviewText(text, successMsg string) {
	if text == "" {
		return
	}
	if d.CopyText == nil || d.CopyText(text) != nil {
		d.Toasts.Error(d.Tr("复制失败"))
		return
	}
	if successMsg != "" {
		d.Toasts.Success(successMsg)
	}
}

func DisplayColor(c builtinpreview.RGBColor) style.Color { return style.RGB(c[0], c[1], c[2]) }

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

func (d *View) RenderColorPreview(k desktopkit.Kit, v Entry, color builtinpreview.RGBColor, pal Palette) {
	h, s, l := (colorful.Color{
		R: float64(color[0]) / 255,
		G: float64(color[1]) / 255,
		B: float64(color[2]) / 255,
	}).Hsl()
	lightSwatch := colorLuminance(color) > 0.42
	swatchInk := style.RGB(255, 255, 255)
	swatchPillBg := style.RGBA(255, 255, 255, .18)
	swatchPillBorder := style.RGBA(255, 255, 255, .24)
	toneLabel := d.Tr("深色")
	if lightSwatch {
		swatchInk = style.RGB(20, 20, 24)
		swatchPillBg = style.RGBA(0, 0, 0, .08)
		swatchPillBorder = style.RGBA(0, 0, 0, .14)
		toneLabel = d.Tr("浅色")
	}

	hexVal := color.Hex()
	rgbVal := fmt.Sprintf("rgb(%d, %d, %d)", color[0], color[1], color[2])
	hslDisplay := fmt.Sprintf("hsl(%.0f°, %.0f%%, %.0f%%)", h, s*100, l*100)
	hslCopy := fmt.Sprintf("hsl(%.0f, %.0f%%, %.0f%%)", h, s*100, l*100)
	rawBadge := d.Tr("颜色")
	if raw := strings.TrimSpace(v.Text); raw != "" && !strings.EqualFold(raw, hexVal) {
		rawBadge = raw
	}

	ui.Column().Key("color-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
		// Full-bleed hero swatch with contrast-aware overlay.
		ui.Column().Key("swatch").Style(style.Width(style.Fill), style.Height(124), style.Padding(12, 14), style.Background(DisplayColor(color)), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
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
		ui.Column().Key("formats").Style(style.Background(pal.FooterBg)).Children(func() {
			for i, row := range rows {
				r := ui.Row().Key(row.name).Style(style.Padding(8, 12, 8, 14), style.Gap(10), style.Align(style.Center))
				if i > 0 {
					r.Style(style.BorderWidth(1, 0, 0, 0)).Style(style.BorderColor(pal.Border))
				}
				r.Children(func() {
					ui.Text(row.name).Key("lbl").Style(style.Width(36), style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
					k.Text(row.display, desktopkit.TextProps{
						Role: desktopkit.RoleCallout, Monospace: true,
					}).Key("val").Selectable().Style(style.Grow(1)).Style(style.MinWidth(0))
					copyLabel := fmt.Sprintf(d.Tr("复制 %s"), row.name)
					pal.button(k.Button("", desktopkit.ButtonProps{
						Variant:  desktopkit.Subtle,
						Size:     desktopkit.SizeSmall,
						Icon:     desktopkit.IconCopy,
						Label:    copyLabel,
						Tooltip:  copyLabel,
						Disabled: !pal.interactive,
					}).Key("copy")).OnClick(func() {
						pal.copy(d, row.copyVal, fmt.Sprintf(d.Tr("已复制 %s"), row.name))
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

func JSONDetailNodes(text string, depth int, budget *int) []jsonDetailNode {
	var nodes []jsonDetailNode
	summary, ok := builtinpreview.ReadJSONPreview(text, func(key string, raw jsontext.Value) {
		if *budget == 0 || depth == 16 {
			return
		}
		*budget--
		label := strconv.Quote(key) + ": "
		node := jsonDetailNode{
			key:   key,
			value: ShortText(string(raw), 160),
			label: label + ShortText(string(raw), 160),
		}
		switch raw.Kind() {
		case jsontext.Kind('{'):
			node.kind = jsonKindObject
			node.label = label + "{…}"
			node.value = ""
			if childSummary, ok := builtinpreview.ReadJSONPreview(string(raw), nil); ok {
				node.childCount = childSummary.Count
			}
			node.children = JSONDetailNodes(string(raw), depth+1, budget)
		case jsontext.Kind('['):
			node.kind = jsonKindArray
			node.label = label + "[…]"
			node.value = ""
			if childSummary, ok := builtinpreview.ReadJSONPreview(string(raw), nil); ok {
				node.childCount = childSummary.Count
			}
			node.children = JSONDetailNodes(string(raw), depth+1, budget)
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

func PrettyJSONText(raw string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(strings.TrimSpace(raw)), "", "  "); err != nil {
		return raw
	}
	return out.String()
}

func (d *View) JSONPreviewTitle(summary builtinpreview.JSONSummary) string {
	if summary.Kind == "array" {
		return fmt.Sprintf(d.Tr("JSON 数组 · %d 项"), summary.Count)
	}
	return fmt.Sprintf(d.Tr("JSON 对象 · %d 个字段"), summary.Count)
}

func (d *View) RenderJSONPreview(k desktopkit.Kit, v Entry, pal Palette) {
	state := &d.jsonDetail
	if state.id != v.ID {
		budget := 256
		*state = jsonDetailState{id: v.ID, rawOpen: ui.NewSignal(false), nodes: JSONDetailNodes(v.Text, 0, &budget)}
	}
	badgeBg, badgeFg := k.TagTint("purple")
	ui.Column().Key("json-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
		// Header bar with type summary and formatted-copy action.
		ui.Row().Key("header").Style(style.Padding(10, 12, 10, 14), style.Gap(8), style.Align(style.Center), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Key("icon").Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				k.Icon(desktopkit.IconCode, 12).Style(style.TextColor(badgeFg))
			})
			k.Text(d.JSONPreviewTitle(*v.JSONPreview), desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true,
			}).Key("summary").Style(style.Grow(1)).Style(style.MinWidth(0))
			pal.button(k.Button(d.Tr("格式化复制"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-pretty")).OnClick(func() {
				pal.copy(d, PrettyJSONText(v.Text), d.Tr("已复制格式化 JSON"))
			})
		})

		// Scrollable syntax-colored tree view.
		k.Scroll().Key("tree-scroll").Style(style.MaxHeight(340)).Children(func() {
			ui.Column().Key("tree-pad").Style(style.Padding(10, 12)).Children(func() {
				renderJSONNodes(k, state.nodes, pal.Border, pal.KeepFocus)
			})
		})

		// Collapsible original JSON footer.
		ui.Column().Key("raw-footer").Style(style.Padding(9, 14), style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			k.Disclosure(d.Tr("JSON 原文"), state.rawOpen, func() {
				ui.Box().Key("raw-box").Style(style.Padding(10, 12), style.Radius(8), style.Background(pal.InsetBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					k.Text(v.Text, desktopkit.TextProps{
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

func QRLink(text string) *url.URL {
	u, err := url.Parse(history.HTTPURL(text))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return nil
	}
	return u
}

func (d *View) QRPreviewTitle(text string) string {
	if link := QRLink(text); link != nil {
		return d.Tr("二维码链接") + " · " + link.Hostname()
	}
	return d.Tr("二维码文本")
}

func (d *View) RenderQRPreview(k desktopkit.Kit, text string, pal Palette) {
	link := QRLink(text)
	iconName := desktopkit.IconText
	badgeBg, badgeFg := k.TagTint("purple")
	headerTitle := d.Tr("二维码文本")
	hostLabel := ""
	textColor := k.Color("text-primary")
	if link != nil {
		iconName = desktopkit.IconLink
		badgeBg, badgeFg = k.TagTint("blue")
		headerTitle = d.Tr("二维码链接")
		hostLabel = link.Hostname()
		textColor = k.Color("accent-500")
	}

	ui.Column().Key("qr-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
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
			ui.Box().Key("payload-box").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.InsetBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text(text).Key("text").Style(style.FontSize(12.5), style.Font("monospace"), style.TextColor(textColor)).Selectable()
			})
		})

		// Footer action bar: Open Link (if URL) + Copy Decoded Content.
		ui.Row().Key("actions").Style(style.Padding(9, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			if link != nil {
				pal.button(k.Button(d.Tr("打开链接"), desktopkit.ButtonProps{
					Variant:  desktopkit.Primary,
					Size:     desktopkit.SizeSmall,
					Icon:     desktopkit.IconGlobe,
					Disabled: !pal.interactive,
				}).Key("open")).OnClick(func() {
					pal.openURL(d, link.String())
				})
			}
			pal.button(k.Button(d.Tr("复制内容"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-qr")).OnClick(func() {
				pal.copy(d, text, d.Tr("已复制二维码内容"))
			})
		})
	})
}

func (d *View) RenderVerificationCode(k desktopkit.Kit, v Entry, highlights []string, pal Palette) {
	badgeBg, badgeFg := k.TagTint("blue")
	ui.Column().Key("verification-code").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
		// Header row: shield icon + label + digit count.
		ui.Row().Key("header").Style(style.Padding(10, 14, 0, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Key("icon").Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				k.Icon(desktopkit.IconShield, 12).Style(style.TextColor(badgeFg))
			})
			k.Text(d.Tr("验证码"), desktopkit.TextProps{
				Role: desktopkit.RoleCallout, Emphasized: true,
			}).Key("label")
			ui.Spacer()
			k.Text(fmt.Sprintf(d.Tr("%d 位"), len(v.VerificationCode)), desktopkit.TextProps{
				Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary,
			}).Key("digits")
		})

		// Hero code stage with prominent monospace digits and one-click Copy Code CTA.
		ui.Row().Key("hero").Style(style.Padding(12, 14, 14, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Box().Key("code-stage").Style(style.Grow(1), style.MinWidth(0), style.Padding(10, 14), style.Radius(9), style.Background(pal.InsetBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				k.HighlightedText(v.VerificationCode, highlights, desktopkit.HighlightTextProps{
					FontSize: 26, FontWeight: 700, Monospace: true, SingleLine: true,
				}).Key("code")
			})
			pal.button(k.Button(d.Tr("复制验证码"), desktopkit.ButtonProps{
				Variant:  desktopkit.Primary,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-code")).OnClick(func() {
				pal.copy(d, v.VerificationCode, d.Tr("已复制验证码"))
			})
		})

		// Integrated original message footer when the clipboard entry contains surrounding text.
		if trimmed := strings.TrimSpace(v.Text); trimmed != "" && trimmed != v.VerificationCode {
			ui.Column().Key("original").Style(style.Padding(10, 14, 12, 14), style.Gap(4), style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				k.Text(d.Tr("原文"), desktopkit.TextProps{
					Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary,
				}).Key("orig-label")
				k.HighlightedText(v.Text, highlights, desktopkit.HighlightTextProps{
					FontSize:  12.5,
					TextColor: k.Color("text-secondary"),
				}).Key("orig-text")
			})
		}
	})
}

func (d *View) VideoPreviewCopySummary(v Entry, vp builtinpreview.VideoPreview) string {
	name := vp.Filename
	if name == "" {
		name = d.EntryTitle(v)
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
		parts = append(parts, d.Tr("无音轨"))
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
func (d *View) RenderVideoPreview(k desktopkit.Kit, v Entry, vp builtinpreview.VideoPreview, pal Palette, drawer bool) {
	displayName := vp.Filename
	if displayName == "" {
		displayName = d.EntryTitle(v)
	}
	ui.Column().Key("video-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
		d.renderVideoPreviewHero(k, vp, pal, displayName)
		renderVideoPreviewFiles(k, v.Text, pal)
		d.renderVideoPreviewSpecs(k, vp, pal, drawer)
		// Footer action bar: one-click copy of formatted video metadata.
		ui.Row().Key("footer").Style(style.Padding(8, 12, 8, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Spacer()
			pal.button(k.Button(d.Tr("复制视频信息"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconCopy,
				Disabled: !pal.interactive,
			}).Key("copy-meta")).OnClick(func() {
				pal.copy(d, d.VideoPreviewCopySummary(v, vp), d.Tr("已复制视频信息"))
			})
		})
	})
}

func (d *View) renderVideoPreviewHero(k desktopkit.Kit, vp builtinpreview.VideoPreview, pal Palette, displayName string) {
	purpleBg, purpleFg := k.TagTint("purple")
	dur, ratioLabel := vp.FormatDuration(), vp.AspectLabel()
	// Hero row: aspect silhouette badge + filename + semantic pills + tabular duration.
	ui.Row().Key("hero").Style(style.Padding(14, 15), style.Gap(13), style.Align(style.Center)).Children(func() {
		ui.Column().Key("aspect-frame").Style(style.Width(64), style.Height(48), style.Radius(9), style.Background(pal.InsetBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Justify(style.Center), style.Align(style.Center), style.Gap(2), style.NoShrink(true)).AccessHidden(true).Children(func() {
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
					ui.Box().Key("dur-box").Style(style.Padding(3, 8), style.Radius(7), style.Background(pal.InsetBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
						ui.Text(dur).Key("dur").Style(style.FontSize(13.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					})
				}
			})
			d.renderVideoPreviewBadges(k, vp, purpleBg, purpleFg)
		})
	})
}

func (d *View) renderVideoPreviewBadges(k desktopkit.Kit, vp builtinpreview.VideoPreview, purpleBg, purpleFg style.Color) {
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
			pill("portrait", d.Tr("竖屏"), blueBg, blueFg)
		}
		if vp.HasAudio != nil && !*vp.HasAudio {
			pill("muted", d.Tr("无音轨"), k.Color("background-tertiary-default"), k.Color("text-secondary"))
		}
		if vp.FileCount > 1 {
			pill("multi", fmt.Sprintf(d.Tr("%d 个文件"), vp.FileCount), k.Color("background-tertiary-default"), k.Color("text-secondary"))
		}
	})
}

func renderVideoPreviewFiles(k desktopkit.Kit, text string, pal Palette) {
	purpleBg, purpleFg := k.TagTint("purple")
	// Multi-file breakdown when the clip carries multiple files alongside the video.
	if lines := NonEmptyTrimmedLines(text); len(lines) > 1 {
		ui.Column().Key("files").Style(style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			limit := min(len(lines), 6)
			for i := range limit {
				row := ui.Row().Key(i).Style(style.Padding(7, 14), style.Gap(8), style.Align(style.Center))
				if i > 0 {
					row.Style(style.BorderWidth(1, 0, 0, 0)).Style(style.BorderColor(pal.Border))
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

func (d *View) renderVideoPreviewSpecs(k desktopkit.Kit, vp builtinpreview.VideoPreview, pal Palette, drawer bool) {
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
		aCodec = d.Tr("无音轨")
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
		{key: "dim", label: d.Tr("分辨率 / 帧率"), val: dimVal, weight: 1.75},
		{key: "vcodec", label: d.Tr("视频编码"), val: vCodec, weight: 1},
		{key: "acodec", label: d.Tr("音频轨道"), val: aCodec, weight: 1},
		{key: "bitrate", label: d.Tr("码率"), val: bitrate, weight: 1.15},
	}
	renderSpecCell := func(it specItem, rightBorder bool, grow float32) {
		cell := ui.Column().Key(it.key).Style(style.Grow(grow), style.Basis(0), style.MinWidth(0), style.Padding(9, 12), style.Gap(2))
		if rightBorder {
			cell.Style(style.BorderWidth(0, 1, 0, 0)).Style(style.BorderColor(pal.Border))
		}
		cell.Children(func() {
			ui.Text(it.label).Key("k").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Text(it.val).Key("v").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		})
	}
	if drawer {
		ui.Column().Key("specs").Style(style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Key("r0").Style(style.Align(style.Stretch)).Children(func() {
				renderSpecCell(specs[0], true, 1)
				renderSpecCell(specs[1], false, 1)
			})
			ui.Row().Key("r1").Style(style.Align(style.Stretch), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				renderSpecCell(specs[2], true, 1)
				renderSpecCell(specs[3], false, 1)
			})
		})
	} else {
		ui.Row().Key("specs").Style(style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.Align(style.Stretch), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			for i, it := range specs {
				renderSpecCell(it, i < len(specs)-1, it.weight)
			}
		})
	}
}

func NonEmptyTrimmedLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (d *View) archivePreviewSummary(ap builtinpreview.ArchivePreview) string {
	var summary []string
	if ap.TotalFiles > 0 {
		summary = append(summary, fmt.Sprintf("%d %s", ap.TotalFiles, d.Tr("个文件")))
	}
	if ap.TotalDirs > 0 {
		summary = append(summary, fmt.Sprintf("%d %s", ap.TotalDirs, d.Tr("个文件夹")))
	}
	if ap.UncompressedBytes > 0 {
		summary = append(summary, fmt.Sprintf("%s %s", d.Tr("解压后"), desktopkit.FormatBytes(ap.UncompressedBytes)))
	}
	return strings.Join(summary, " · ")
}

func (d *View) renderArchiveEntries(k desktopkit.Kit, entries []builtinpreview.ArchiveEntry, pal Palette) {
	if len(entries) == 0 {
		return
	}
	ui.Column().Key("entries").Style(style.Padding(8, 12), style.Gap(3), style.Background(pal.InsetBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		limit := min(len(entries), 12)
		for i := range limit {
			d.renderArchiveEntryRow(k, entries[i])
		}
	})
}

func (d *View) renderArchiveEntryRow(k desktopkit.Kit, ent builtinpreview.ArchiveEntry) {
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

func (d *View) archiveEntryMeta(ent builtinpreview.ArchiveEntry) string {
	if ent.IsDir && ent.ChildCount > 0 {
		return fmt.Sprintf("%d %s", ent.ChildCount, d.Tr("项"))
	}
	if ent.Size > 0 {
		return desktopkit.FormatBytes(ent.Size)
	}
	return ""
}

func (d *View) RenderArchivePreview(k desktopkit.Kit, v Entry, ap builtinpreview.ArchivePreview, pal Palette) {
	orangeBg, orangeFg := k.TagTint("orange")
	displayName := cmp.Or(ap.Filename, d.EntryTitle(v))
	summary := d.archivePreviewSummary(ap)

	ui.Column().Key("archive-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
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

		ui.Row().Key("footer").Style(style.Padding(8, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			shown := min(len(ap.Entries), 12)
			footText := fmt.Sprintf(d.Tr("第一层共 %d 项"), len(ap.Entries))
			if ap.Truncated || len(ap.Entries) > shown {
				footText = fmt.Sprintf(d.Tr("仅显示第一层前 %d 项"), shown)
			}
			ui.Text(footText).Key("foot-info").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Spacer()
			ui.Text(ap.Format).Key("foot-fmt").Style(style.FontSize(11), style.Font("monospace"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
	})
}

func (d *View) tablePreviewSubtitle(tp builtinpreview.TablePreview) string {
	var sub []string
	if tp.ActiveSheet != "" {
		sub = append(sub, tp.ActiveSheet)
	}
	if len(tp.Sheets) > 1 {
		sub = append(sub, fmt.Sprintf(d.Tr("共 %d 个工作表"), len(tp.Sheets)))
	}
	if tp.TotalCols > 0 {
		prefix := ""
		if tp.EstimatedRows {
			prefix = "~"
		}
		sub = append(sub, fmt.Sprintf("%s%d %s × %d %s", prefix, tp.TotalRows, d.Tr("行"), tp.TotalCols, d.Tr("列")))
	}
	return strings.Join(sub, " · ")
}

func (d *View) renderTableGrid(k desktopkit.Kit, tp builtinpreview.TablePreview, cols int, pal Palette) {
	if cols <= 0 {
		return
	}
	ui.Column().Key("grid").Style(style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Key("hdr").Style(style.Padding(7, 12), style.Gap(8), style.Background(pal.FooterBg)).Children(func() {
			for col := range cols {
				ui.Text(tp.Headers[col]).Key(fmt.Sprint("h", col)).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-secondary")), style.SingleLine(true), style.Grow(1), style.Basis(0), style.MinWidth(0))
			}
		})
		rowLimit := min(len(tp.Rows), 5)
		for r := range rowLimit {
			renderTableDataRow(k, tp.Rows[r], cols, pal.Border)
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

func (d *View) RenderTablePreview(k desktopkit.Kit, v Entry, tp builtinpreview.TablePreview, pal Palette) {
	greenBg, greenFg := k.TagTint("green")
	displayName := cmp.Or(tp.Filename, d.EntryTitle(v))
	subtitle := d.tablePreviewSubtitle(tp)
	cols := min(len(tp.Headers), 4)

	ui.Column().Key("table-preview").Style(style.Radius(12), style.Overflow(style.Clip), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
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

		ui.Row().Key("footer").Style(style.Padding(8, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.FooterBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			foot := fmt.Sprintf(d.Tr("已预览前 %d 行"), len(tp.Rows))
			if cols == 0 && len(tp.Sheets) > 0 {
				foot = fmt.Sprintf(d.Tr("共 %d 个工作表"), len(tp.Sheets))
			} else if tp.TotalCols > cols {
				foot += fmt.Sprintf(d.Tr(" · 仅显示前 %d/%d 列"), cols, tp.TotalCols)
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

func renderTableSheetsOverview(k desktopkit.Kit, sheets []string, pal Palette) {
	ui.Row().Key("sheets").Style(style.Padding(10, 14), style.Gap(6), style.Align(style.Center), style.Background(pal.InsetBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		limit := min(len(sheets), 6)
		for i := range limit {
			ui.Box().Key(fmt.Sprint("sh", i)).Style(style.Padding(3, 8), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
				ui.Text(sheets[i]).Key("nm").Style(style.FontSize(11), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
		}
	})
}
