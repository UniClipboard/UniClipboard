package desktopkit

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/boardui"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type fldPal struct {
	bg, fg, fg2, hint s.Color // field fill, text, secondary text, placeholder
	edge, underline   s.Color // hairline edge, Windows rest underline
	focus, accent     s.Color // focus ring (Adwaita/macOS), accent (macOS ring core, Fluent underline)
	danger            s.Color
	fill              s.Color // neutral chip / segmented-track fill
	hover, press      s.Color // row hover and pressed fills
	popup             s.Color // menu surface
	h, radius, padX   float32 // field height, corner radius, horizontal padding
	size              float32 // font size
	popupRadius       float32
}

func (k Kit) fldPal() fldPal {
	m := boardui.Geometry("input", "medium")
	return fldPal{
		bg: k.Color("background-tertiary-default"), fg: k.Color("text-primary"), fg2: k.Color("text-secondary"), hint: k.Color("text-tertiary"),
		edge: k.Color("border-button-default"), underline: k.Color("border-button-default"), focus: k.Color("border-button-active"), accent: k.Color("accent-500"), danger: k.Color("border-error-default"),
		fill: k.Color("background-secondary-default"), hover: k.Color("background-primary-hover"), press: k.Color("background-primary-active"), popup: k.Color("background-full"),
		h: m.Height, radius: m.Radius, padX: m.PaddingX, size: boardui.Typography("body-regular").Size, popupRadius: boardui.Number("select-popup-radius"),
	}
}

// fldStyle dresses application composites that contain a mature native editor.
func (k Kit) fldStyle(e ui.Element, p fldPal, focused, invalid, disabled bool) ui.Element {
	e.Style(s.Radius(p.radius)).Style(s.Background(p.bg)).Style(s.TextColor(p.fg)).FocusRing(false).DimDisabled(false)
	if invalid {
		e.Style(s.Background(k.Color("background-tertiary-error")))
	}
	if disabled {
		return e.Style(s.Background(k.Color("input-disabled-background"))).Style(s.TextColor(k.Color("input-disabled-text")))
	}
	if invalid {
		e.Style(s.Shadow(s.BoxShadow{Spread: 2, Color: p.danger, Inset: true}))
	} else {
		e.Style(s.Hover(s.Shadow(s.BoxShadow{Spread: 2, Color: k.Color("border-button-hover"), Inset: true})))
		if focused {
			e.Style(s.Shadow(s.BoxShadow{Spread: 2, Color: p.focus, Inset: true}))
		}
	}
	return e
}

func fldBareInput(e ui.Element, p fldPal, placeholder string) ui.Element {
	t := boardui.Typography("body-regular")
	e.Style(s.Background(s.Transparent)).Style(s.TextColor(p.fg)).Style(s.Font(boardui.FontFamily)).Style(s.FontSize(t.Size)).Style(s.FixedLineHeight(t.LineHeight)).Style(s.FontWeight(t.Weight)).Style(s.LetterSpacing(t.LetterSpacing)).Style(s.Grow(1)).Style(s.MinWidth(0)).Style(s.Height(p.h))
	if placeholder != "" {
		e.Style(s.PlaceholderColor(p.hint))
	}
	return e
}

// FieldResult is what text-like components report for one frame. Element is the outermost
// element (use it for layout: Grow, Width ...); Input is the text input itself (for
// Focus, Shortcut ...).
type FieldResult struct {
	Element, Input ui.Element
	Edited         bool // the text changed in this frame
	Submitted      bool // Return was pressed (not while an input method is composing)
	Escaped        bool // Escape was pressed in the field
}

// ---- tag / token colour families ------------------------------------------------------

// fldTagInk returns the chip fill and ink of a palette name ("orange","blue","green","purple",
// "gray"); a custom "#rrggbb" becomes a tinted chip, "" the neutral one.
func (k Kit) fldTagInk(color TagColor) (bg, ink s.Color) {
	name := string(color)
	if strings.HasPrefix(name, "#") {
		if c, ok := parseColor(name); ok {
			return c.Alpha(.18), c
		}
		name = ""
	}
	switch name {
	case "green":
		name = "lime"
	case "orange", "blue", "purple", "lime":
	default:
		return k.Color("background-secondary-default"), k.Color("text-primary")
	}
	return k.Color("status-" + name + "-background"), k.Color("status-" + name + "-text")
}

func (k Kit) fldSwatch(color TagColor) s.Color {
	if strings.HasPrefix(string(color), "#") {
		if c, ok := parseColor(string(color)); ok {
			return c
		}
	}
	_, ink := k.fldTagInk(color)
	return ink
}

// SearchTokenKind hints the colour family of a search token (design: source green, tag
// orange, time blue). The zero value draws the accent tint.
type SearchTokenKind int

const (
	SearchKindDefault SearchTokenKind = iota
	SearchKindTag
	SearchKindSource
	SearchKindTime
	SearchKindType
	SearchKindOther
)

// fldKindColors returns the chip fill and ink for a token kind.
func (k Kit) fldKindColors(kind SearchTokenKind) (bg, ink s.Color) {
	switch kind {
	case SearchKindType:
		return k.fldTagInk("blue")
	case SearchKindTag:
		return k.fldTagInk("purple")
	case SearchKindSource:
		if k.Dark {
			return s.RGBA(20, 184, 166, .20), s.RGB(94, 234, 212)
		}
		return s.RGB(204, 251, 241), s.RGB(15, 118, 110)
	case SearchKindTime:
		if k.Dark {
			return s.RGBA(245, 158, 11, .20), s.RGB(252, 211, 77)
		}
		return s.RGB(254, 243, 199), s.RGB(180, 83, 9)
	}
	return k.Color("background-secondary-default"), k.Color("text-primary")
}

// Caption chip geometry follows chip.tsx: py4, radius6, caption line-height16.
func (k Kit) fldChipMetrics() (h, radius, size float32) {
	t := boardui.Typography("caption-1-medium")
	return t.LineHeight + 8, 6, t.Size
}
