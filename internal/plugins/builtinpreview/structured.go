//go:build !unic_client

package builtinpreview

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/plugin"
)

const (
	ColorAnnotation = "color_preview.v1"
	JSONAnnotation  = "json_preview.v1"
	maxJSONBytes    = 32 << 10
)

func previewAnnotation(kind string, value any) (providerOutput, bool, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return providerOutput{}, false, err
	}
	return providerOutput{annotation: plugin.EnrichmentAnnotation{Type: kind, PayloadJSON: payload}}, true, nil
}

type RGBColor [3]uint8

func (c RGBColor) Hex() string { return "#" + strings.ToUpper(hex.EncodeToString(c[:])) }

// ParseColor accepts an entire #RGB, #RRGGBB or integer rgb() value.
func ParseColor(text string) (RGBColor, bool) {
	var color RGBColor
	if len(text) > 128 {
		return color, false
	}
	raw := strings.TrimSpace(text)
	if value, ok := strings.CutPrefix(raw, "#"); ok {
		switch len(value) {
		case 3:
			value = string([]byte{value[0], value[0], value[1], value[1], value[2], value[2]})
		case 6:
		default:
			return color, false
		}
		_, err := hex.Decode(color[:], []byte(value))
		return color, err == nil
	}
	value, ok := strings.CutPrefix(strings.ToLower(raw), "rgb(")
	if !ok || !strings.HasSuffix(value, ")") {
		return color, false
	}
	value = strings.TrimSuffix(value, ")")
	fields := strings.Fields(value)
	if strings.Contains(value, ",") {
		fields = strings.Split(value, ",")
	}
	if len(fields) != len(color) {
		return color, false
	}
	for i, field := range fields {
		digits := strings.TrimSpace(field)
		if digits == "" || strings.ContainsFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) {
			return color, false
		}
		n, err := strconv.ParseUint(digits, 10, 8)
		if err != nil {
			return color, false
		}
		color[i] = uint8(n)
	}
	return color, true
}

type colorPreviewProvider struct{}

func (colorPreviewProvider) AnnotationType() string          { return ColorAnnotation }
func (colorPreviewProvider) RequiredTags() []string          { return nil }
func (colorPreviewProvider) Enabled(s resolvedSettings) bool { return s.colorPreview }

func (colorPreviewProvider) Enrich(_ context.Context, item plugin.Item, _ plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type == "text" {
		if color, ok := ParseColor(item.Text); ok {
			return previewAnnotation(ColorAnnotation, color)
		}
	}
	return providerOutput{}, false, nil
}

type JSONSummary struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// ReadJSONPreview validates a complete JSON object or array and counts its
// immediate children. The optional visitor sees the original values in order.
// Its raw value is valid only during the callback.
func ReadJSONPreview(text string, visit func(key string, raw jsontext.Value)) (JSONSummary, bool) {
	if len(text) > maxJSONBytes {
		return JSONSummary{}, false
	}
	trimmed := strings.Trim(text, " \t\r\n")
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return JSONSummary{}, false
	}
	summary := JSONSummary{Kind: "array"}
	closeKind := jsontext.Kind(']')
	if trimmed[0] == '{' {
		summary.Kind = "object"
		closeKind = jsontext.Kind('}')
	}
	dec := jsontext.NewDecoder(strings.NewReader(trimmed))
	if _, err := dec.ReadToken(); err != nil {
		return JSONSummary{}, false
	}
	for dec.PeekKind() != closeKind {
		var key string
		if summary.Kind == "object" {
			token, err := dec.ReadToken()
			if err != nil || token.Kind() != jsontext.Kind('"') {
				return JSONSummary{}, false
			}
			key = token.String()
		} else if visit != nil {
			key = strconv.Itoa(summary.Count)
		}
		if visit == nil {
			if err := dec.SkipValue(); err != nil {
				return JSONSummary{}, false
			}
		} else {
			raw, err := dec.ReadValue()
			if err != nil {
				return JSONSummary{}, false
			}
			visit(key, raw)
		}
		summary.Count++
	}
	if _, err := dec.ReadToken(); err != nil {
		return JSONSummary{}, false
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return JSONSummary{}, false
	}
	return summary, true
}

type jsonPreviewProvider struct{}

func (jsonPreviewProvider) AnnotationType() string          { return JSONAnnotation }
func (jsonPreviewProvider) RequiredTags() []string          { return nil }
func (jsonPreviewProvider) Enabled(s resolvedSettings) bool { return s.jsonPreview }

func (jsonPreviewProvider) Enrich(_ context.Context, item plugin.Item, _ plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type == "text" {
		if summary, ok := ReadJSONPreview(item.Text, nil); ok {
			return previewAnnotation(JSONAnnotation, summary)
		}
	}
	return providerOutput{}, false, nil
}
