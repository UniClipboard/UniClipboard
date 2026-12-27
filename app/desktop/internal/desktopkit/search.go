package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

const workspaceSearchHeight = 32

type SearchFieldProps struct {
	Unified     bool // Match the workspace toolbar search surface.
	Label       string
	Value       *ui.Signal[string]
	Placeholder string
	// ShortcutHint is a display-only shortcut. The caller registers it.
	ShortcutHint                 string
	Disabled                     bool
	OnChange, OnSubmit, OnEscape func()
}

func (k Kit) SearchField(p SearchFieldProps) FieldResult {
	pal := k.fldPal()
	if p.Value == nil {
		p.Value = ui.NewSignal("")
	}
	var in ui.Element
	row := ui.Row().Style(s.Align(s.Center), s.Gap(8), s.PaddingX(pal.padX), s.MinWidth(160)).Role(ui.RoleSearch)
	glyph := float32(16)
	if p.Unified {
		pal.h = workspaceSearchHeight
		glyph = 14
		row.Style(s.Height(pal.h), s.Gap(6), s.PaddingX(10), s.MinWidth(0))
	}
	row.Children(func() {
		k.Icon(IconSearch, glyph).Key("glyph").Style(s.TextColor(pal.fg2))
		editor := ui.TextInputBase(p.Value).Placeholder(p.Placeholder).OnChange(p.OnChange).OnSubmit(p.OnSubmit)
		if p.OnEscape != nil {
			editor.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEscape && key.Mods == 0 {
					p.OnEscape()
					return true
				}
				return false
			})
		}
		in = fldBareInput(editor.Element.Label(p.Label).Disabled(p.Disabled), pal, p.Placeholder)
		if p.ShortcutHint != "" {
			ui.Show(func() bool { return p.Value.Get() == "" }, func() {
				if keycap.Mac {
					ui.Text(keycap.Compact(p.ShortcutHint)).Key("hint").Style(s.FontSize(11.5), s.TextColor(pal.hint), s.SingleLine(true), s.NoShrink(true))
				} else {
					ui.Text(p.ShortcutHint).Style(s.FontSize(pal.size-2), s.TextColor(pal.hint))
				}
			})
		}
	})
	if p.Unified && !p.Disabled {
		k.unifiedSearchSurface(row, in, func() bool { return false })
		return FieldResult{Element: row, Input: in}
	}
	k.fldStyle(row, pal, false, false, p.Disabled)
	if !p.Disabled {
		row.Style(s.FocusWithin(s.Shadow(s.BoxShadow{Spread: 2, Color: pal.focus, Inset: true})))
	}
	return FieldResult{Element: row, Input: in}
}

type SearchTokenProps struct {
	Field, Value string
	Kind         SearchTokenKind
	// RemoveLabel is the accessible name of the remove button.
	RemoveLabel string
	OnRemove    func()
}

// SearchToken is a read-only condition chip, optionally removable.
func (k Kit) SearchToken(p SearchTokenProps) ui.Element {
	h, radius, size := k.fldChipMetrics()
	bg, ink := k.fldKindColors(p.Kind)
	chip := ui.Row().Style(s.Height(h), s.Align(s.Center), s.Gap(4), s.PaddingX(9), s.Radius(radius),
		s.Background(bg), s.TextColor(ink), s.FontSize(size), s.Shrink(1), s.MinWidth(0))
	chip.Children(func() {
		if p.Field != "" {
			ui.Text(p.Field).Style(s.Opacity(.75), s.NoWrap(true), s.Ellipsis("…"))
		}
		ui.Text(p.Value).Style(s.FontWeight(600), s.NoWrap(true), s.Ellipsis("…"), s.MinWidth(0)).Tooltip(p.Value)
		if p.RemoveLabel != "" {
			k.fldRemoveButton(p.RemoveLabel, ink).OnClick(p.OnRemove)
		}
	})
	if p.RemoveLabel != "" {
		chip.Style(s.PaddingEnd(3))
	}
	return chip
}

func (k Kit) fldRemoveButton(label string, ink s.Color) ui.Element {
	return ui.ButtonBase().Label(label).KeepFocus().Style(s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.TextColor(ink), s.Hover(s.Background(ink.Alpha(.16)))).Children(func() {
		k.Icon(IconDismiss, 10)
	})
}
