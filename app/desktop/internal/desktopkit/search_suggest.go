package desktopkit

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type SearchSuggestion struct {
	Swatch TagColor
	ID     string
	Label  string
	Group  string
	Detail string
	Kind   SearchTokenKind
	// Selected marks an applied choice, Muted marks an empty match, and Create adds a choice.
	Selected, Muted, Create bool
}

// SearchFieldKey carries the live editor text and selection ahead of a key action.
type SearchFieldKey struct {
	Key        ui.Key
	Mods       ui.Modifiers
	Text       string
	Start, End int
}

func (key SearchFieldKey) Shift() bool { return key.Mods&ui.Shift != 0 }

type ComboFieldCreateColor struct {
	Label  string
	Colors []TagColor
	Value  *ui.Signal[TagColor]
}

type suggestCfg struct {
	label, footer string
	feedback      func() string
	typed         func() string
	dots          bool
	hi            *ui.Signal[int]
	createColor   *ComboFieldCreateColor
	onSelect      func(int)
}

func (k Kit) fldPopup(panel ui.Element, pal fldPal, minW float32) {
	panel.Style(s.Background(pal.popup), s.Radius(pal.popupRadius), s.Padding(6), s.MinWidth(minW),
		s.TextColor(pal.fg), s.BorderWidth(1), s.BorderColor(pal.edge))
	k.shadowed(panel, "dropdown")
}

type suggestionRow struct {
	index int
	item  SearchSuggestion
}

func (k Kit) fldSuggestions(list func() []SearchSuggestion, cfg suggestCfg) {
	pal := k.fldPal()
	if cfg.feedback != nil {
		ui.Show(func() bool { return cfg.feedback() != "" }, func() {
			ui.Text(cfg.feedback).Key("feedback").Role(ui.RoleStatus).Style(s.FontSize(pal.size-1), s.TextColor(pal.fg2), s.Padding(4, 10))
		})
	}
	ui.Column().Key("list").Role(ui.RoleListBox).Label(cfg.label).Children(func() {
		ui.For(func() []suggestionRow {
			items := list()
			rows := make([]suggestionRow, len(items))
			for i, item := range items {
				rows[i] = suggestionRow{index: i, item: item}
			}
			return rows
		}, func(row suggestionRow) suggestionRow { return row }, func(row suggestionRow) {
			k.suggestionRow(row.index, row.item, cfg, pal)
		})
	})
	if cfg.footer != "" {
		if keycap.Mac {
			ui.Row().Key("footer").Style(s.Padding(6, 10, 2), s.Wrap(true), s.Align(s.Center), s.GapX(12), s.GapY(3)).Children(func() {
				for i, hint := range strings.Split(cfg.footer, " · ") {
					render := func() { ui.Text(hint).Style(s.FontSize(pal.size-2), s.TextColor(pal.fg2)) }
					if !cfg.dots && i == 1 && cfg.feedback != nil {
						ui.Show(func() bool { return cfg.feedback() == "" }, render)
					} else {
						render()
					}
				}
			})
		} else {
			ui.Text(cfg.footer).Key("footer").Style(s.FontSize(pal.size-2), s.TextColor(pal.fg2), s.Padding(6, 10, 2))
		}
	}
}

func (k Kit) suggestionRow(index int, item SearchSuggestion, cfg suggestCfg, pal fldPal) {
	if item.Group != "" {
		ui.Text(item.Group).Key("group").Style(s.FontSize(pal.size-2), s.FontWeight(600), s.TextColor(pal.fg2), s.Padding(6, 10, 2))
	}
	highlighted := func() bool { return cfg.hi.Get() == index }
	row := ui.ButtonBase().Label(item.Label).AccessSelected(highlighted).Role(ui.RoleOption).KeepFocus().
		Style(s.Radius(6), s.Padding(5, 10), s.Gap(8), s.Align(s.Center), s.TextColor(pal.fg), s.FontSize(pal.size),
			s.Background(func() s.Color {
				if highlighted() {
					return pal.hover
				}
				return s.Transparent
			}))
	row.OnHover(func(on bool) {
		if on {
			cfg.hi.Set(index)
		}
	})
	ui.Watch(highlighted, func(on, prev bool) {
		if on && !prev {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	row.OnClick(func() {
		if cfg.onSelect != nil {
			cfg.onSelect(index)
		}
	})
	if item.Muted {
		row.Style(s.Opacity(.5))
	}
	row.Children(func() {
		switch {
		case item.Create:
			k.Icon(IconAdd, 14).Key("add")
			k.suggestionCreateLabel(item.Label, cfg, pal)
		case cfg.dots:
			ui.Box().Key("dot").Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Background(k.fldSwatch(item.Swatch)))
			ui.Text(item.Label).Style(s.NoWrap(true), s.Ellipsis("…"))
		default:
			bg, ink := k.fldKindColors(item.Kind)
			h, radius, size := k.fldChipMetrics()
			ui.Row().Key("chip").Style(s.Height(h), s.PaddingX(9), s.Radius(radius), s.Align(s.Center), s.Background(bg),
				s.TextColor(ink), s.FontSize(size), s.FontWeight(600)).Children(func() {
				ui.Text(item.Label).Style(s.NoWrap(true), s.Ellipsis("…"))
			})
		}
		if !item.Create {
			ui.Spacer()
		}
		if item.Detail != "" {
			ui.Text(item.Detail).Key("detail").Style(s.FontSize(pal.size-2), s.Opacity(.65), s.NoWrap(true), s.Ellipsis("…"))
		}
		if item.Selected {
			drawCheck(ui.Box().Key("check").Style(s.Width(14), s.Height(14), s.NoShrink(true)), pal.fg, 1.6)
		}
	})
	if item.Create && cfg.createColor != nil && cfg.createColor.Value != nil {
		k.fldCreateColors(cfg.createColor, pal)
	}
}

func (k Kit) suggestionCreateLabel(label string, cfg suggestCfg, pal fldPal) {
	if cfg.dots && cfg.typed != nil {
		ui.DynamicOn(cfg.typed, func(typed string) {
			suffix := "#" + typed
			if typed != "" && strings.HasSuffix(label, suffix) {
				ui.Row().Key("create-label").Children(func() {
					ui.Text(strings.TrimSuffix(label, suffix)).Key("verb").Style(s.NoWrap(true))
					ui.Text(suffix).Key("name").Style(s.FontWeight(600), s.NoWrap(true))
				})
				return
			}
			ui.Text(label).Style(s.NoWrap(true), s.Ellipsis("…"))
		})
		ui.Spacer()
		ui.Text("↩").Key("return").Style(s.FontSize(pal.size-2), s.Opacity(.6))
		return
	}
	ui.Text(label).Style(s.NoWrap(true), s.Ellipsis("…"))
}

func (k Kit) fldCreateColors(p *ComboFieldCreateColor, pal fldPal) {
	ui.Row().Key("colors").Role(ui.RoleRadioGroup).Label(p.Label).
		Style(s.Align(s.Center), s.Gap(6), s.Padding(2, 10, 6)).Children(func() {
		ui.Text(p.Label).Key("color-label").Style(s.FontSize(pal.size-2), s.TextColor(pal.fg2))
		for _, color := range p.Colors {
			selected := func() bool { return p.Value.Get() == color }
			ui.RadioBase(p.Value, color).Key(string(color)).Label(string(color)).KeepFocus().AccessSelected(selected).
				Style(s.Width(16), s.Height(16), s.Radius(8), s.NoShrink(true), s.Background(k.fldSwatch(color)),
					s.Checked(s.BorderWidth(2), s.BorderColor(pal.fg)))
		}
	})
}
