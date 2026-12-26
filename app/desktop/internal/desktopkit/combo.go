package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type ComboFieldProps struct {
	Label           string
	Prefix          string
	Placeholder     string
	Value           *ui.Signal[string]
	Suggestions     []SearchSuggestion
	ReadSuggestions func() []SearchSuggestion
	// Highlighted is the suggestion index, or -1. Pointer hover and caller keys update it.
	Highlighted *ui.Signal[int]
	OnKey       func(SearchFieldKey) bool
	OnChange    func()
	OnDismiss   func()
	OnSelect    func(int)
	CreateColor *ComboFieldCreateColor
	MaxLength   int
	Footer      string
	AutoFocus   bool
	OpenAbove   bool
}

type ComboResult struct{ Element, Input ui.Element }

// ComboField is a pill-shaped entry with an anchored suggestion menu.
func (k Kit) ComboField(p ComboFieldProps) ComboResult {
	pal := k.fldPal()
	pal.h = 30
	pal.radius = pal.h / 2
	if p.Value == nil {
		p.Value = ui.NewSignal("")
	}
	if p.Highlighted == nil {
		p.Highlighted = ui.NewSignal(-1)
	}
	suggestions := p.ReadSuggestions
	if suggestions == nil {
		suggestions = func() []SearchSuggestion { return p.Suggestions }
	}
	var in ui.Element
	row := ui.Row().Style(s.Align(s.Center), s.Gap(2), s.PaddingX(pal.padX), s.MinWidth(140))
	row.Children(func() {
		if p.Prefix != "" {
			ui.Text(p.Prefix).Key("prefix").Style(s.FontSize(pal.size), s.TextColor(pal.fg2))
		}
		editor := ui.TextInputBase(p.Value).Placeholder(p.Placeholder).MaxLength(p.MaxLength).OnChange(p.OnChange)
		in = fldBareInput(editor.Element.Label(p.Label).Role(ui.RoleComboBox), pal, p.Placeholder)
		if p.AutoFocus {
			in.AutoFocus()
		}
		if p.OnKey != nil {
			editor.OnTextKey(func(key ui.TextKey) bool {
				start, end := editor.TextSelection()
				return p.OnKey(SearchFieldKey{Key: key.Key, Mods: key.Mods, Text: key.Text(), Start: start, End: end})
			})
		}
	})
	k.fldStyle(row, pal, false, false, false)
	row.Style(s.Shadow(s.BoxShadow{Spread: 2, Color: pal.focus, Inset: true}))
	if p.OnDismiss != nil {
		in.OnFocus(func(focused bool) {
			if !focused {
				p.OnDismiss()
			}
		})
	}
	show := ui.NewSignal(false)
	ui.Watch(func() bool { return in.Focused() && len(suggestions()) > 0 }, func(open, _ bool) { show.Set(open) })
	showKeys := keycap.Mac && p.Footer != ""
	place := ui.Placement{MatchWidth: !showKeys}
	size := ui.Current().Size()
	if p.OpenAbove {
		place.Side = ui.SideTop
	}
	ui.PopoverBase(row, show, func(panel ui.Element) {
		k.fldPopup(panel, pal, 220)
		if showKeys {
			panel.Style(s.Width(func() float32 { return min(400, size.Get().Width-24) }))
		}
		k.fldSuggestions(suggestions, suggestCfg{
			label: p.Label, footer: p.Footer, dots: true, typed: p.Value.Get, hi: p.Highlighted,
			createColor: p.CreateColor, onSelect: p.OnSelect,
		})
	}, place)
	return ComboResult{Element: row, Input: in}
}
