package desktopui

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	colorful "github.com/lucasb-eyer/go-colorful"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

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

func (d *viewState) renderColorPreview(c *ui.Context, k desktopkit.Kit, color builtinpreview.RGBColor) {
	h, s, l := (colorful.Color{R: float64(color[0]) / 255, G: float64(color[1]) / 255, B: float64(color[2]) / 255}).Hsl()
	ui.Column(c.Key("color-preview")).Gap(5).Shrink(0).Children(func() {
		ui.Box(c.Key("swatch")).FillWidth().Height(64).Radius(8).Background(displayColor(color)).
			Border(1, k.Color("separator-border")).Label(color.Hex())
		for _, value := range []string{
			color.Hex(),
			fmt.Sprintf("RGB %d, %d, %d", color[0], color[1], color[2]),
			fmt.Sprintf("HSL %.0f°, %.0f%%, %.0f%%", h, s*100, l*100),
		} {
			k.Text(c.Key(value), value, desktopkit.TextProps{Role: desktopkit.RoleCallout, Monospace: true}).Selectable()
		}
	})
}

type jsonDetailState struct {
	id      string
	nodes   []jsonDetailNode
	rawOpen bool
}

type jsonDetailNode struct {
	label    string
	children []jsonDetailNode
	open     bool
}

func jsonDetailNodes(text string, depth int, budget *int) []jsonDetailNode {
	var nodes []jsonDetailNode
	summary, ok := builtinpreview.ReadJSONPreview(text, func(key string, raw jsontext.Value) {
		if *budget == 0 || depth == 16 {
			return
		}
		*budget = *budget - 1
		label := strconv.Quote(key) + ": "
		node := jsonDetailNode{label: label + shortText(string(raw), 160)}
		switch raw.Kind() {
		case jsontext.Kind('{'):
			node.label = label + "{…}"
			node.children = jsonDetailNodes(string(raw), depth+1, budget)
		case jsontext.Kind('['):
			node.label = label + "[…]"
			node.children = jsonDetailNodes(string(raw), depth+1, budget)
		}
		nodes = append(nodes, node)
	})
	if ok && len(nodes) < summary.Count {
		nodes = append(nodes, jsonDetailNode{label: "…"})
	}
	return nodes
}

func (d *viewState) jsonPreviewTitle(summary builtinpreview.JSONSummary) string {
	if summary.Kind == "array" {
		return fmt.Sprintf(d.tr("JSON 数组 · %d 项"), summary.Count)
	}
	return fmt.Sprintf(d.tr("JSON 对象 · %d 个字段"), summary.Count)
}

func (d *viewState) renderJSONPreview(c *ui.Context, k desktopkit.Kit, v entry) {
	state := &d.jsonDetail
	if state.id != v.id {
		budget := 256
		*state = jsonDetailState{id: v.id, nodes: jsonDetailNodes(v.text, 0, &budget)}
	}
	ui.Column(c.Key("json-preview")).Padding(14).Gap(8).Radius(10).
		Background(k.SubtleCardSurface()).Shrink(0).Children(func() {
		k.Text(c.Key("summary"), d.jsonPreviewTitle(*v.jsonPreview), desktopkit.TextProps{Role: desktopkit.RoleHeadline})
		renderJSONNodes(c.Key("fields"), k, state.nodes)
		k.Disclosure(c.Key("original"), d.tr("JSON 原文"), &state.rawOpen, func() {
			k.Text(c.Key("text"), v.text, desktopkit.TextProps{Monospace: true}).Selectable()
		})
	})
}

func renderJSONNodes(c *ui.Context, k desktopkit.Kit, nodes []jsonDetailNode) {
	ui.Column(c).Gap(3).Children(func() {
		for i := range nodes {
			node := &nodes[i]
			if len(node.children) == 0 {
				k.Text(c.Key(i), node.label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Monospace: true}).Selectable()
				continue
			}
			k.Disclosure(c.Key(i), node.label, &node.open, func() {
				ui.Column(c.Key("nested")).Padding(0, 0, 0, 12).Children(func() {
					renderJSONNodes(c.Key("fields"), k, node.children)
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

func (d *viewState) renderQRPreview(c *ui.Context, k desktopkit.Kit, text string, interactive bool) {
	ui.Column(c.Key("qr-preview")).Padding(12, 14).Gap(7).Radius(10).
		Background(k.SubtleCardSurface()).Shrink(0).Children(func() {
		k.Text(c.Key("title"), d.qrPreviewTitle(text), desktopkit.TextProps{Role: desktopkit.RoleHeadline})
		k.Text(c.Key("text"), text, desktopkit.TextProps{Monospace: true}).Selectable()
		if link := qrLink(text); link != nil {
			if k.Button(c.Key("open"), d.tr("打开链接"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall, Disabled: !interactive,
			}).Clicked() {
				if err := d.openExternalURL(link.String()); err != nil {
					d.toastError(d.tr("无法打开链接。"))
				}
			}
		}
	})
}

func (d *viewState) renderVerificationCode(c *ui.Context, k desktopkit.Kit, code string, highlights []string) {
	ui.Column(c.Key("verification-code")).Padding(10, 14).Gap(3).Radius(10).
		Background(k.SubtleCardSurface()).Shrink(0).Children(func() {
		k.Text(c.Key("label"), d.tr("验证码"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
		k.HighlightedText(c.Key("code"), code, highlights, desktopkit.HighlightTextProps{
			FontSize: 22, FontWeight: 600, Monospace: true, SingleLine: true,
		})
	})
}
