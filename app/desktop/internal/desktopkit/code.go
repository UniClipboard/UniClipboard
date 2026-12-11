package desktopkit

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type CodeFieldProps struct {
	Label                        string
	Length                       int
	Value                        *ui.Signal[string]
	Invalid, Disabled, AutoFocus bool
	OnChange, OnSubmit, OnEscape func()
}

// fldDigits keeps the first n digits, normalizing full-width input.
func fldDigits(text string, n int) string {
	var digits strings.Builder
	for _, r := range text {
		if r >= '０' && r <= '９' {
			r = r - '０' + '0'
		}
		if r >= '0' && r <= '9' && digits.Len() < n {
			digits.WriteRune(r)
		}
	}
	return digits.String()
}

// CodeField uses one native input beneath a row of visual digit slots.
func (k Kit) CodeField(p CodeFieldProps) FieldResult {
	pal := k.fldPal()
	n := max(p.Length, 1)
	if p.Value == nil {
		p.Value = ui.NewSignal("")
	}
	normalize := func() string { return fldDigits(p.Value.Get(), n) }
	ui.Watch(p.Value.Get, func(value, _ string) {
		if text := fldDigits(value, n); value != text {
			p.Value.Set(text)
		}
	})
	var in ui.Element
	column := ui.Column().Style(s.Gap(8))
	column.Children(func() {
		ui.Box().Key("stack").Children(func() {
			editor := ui.TextInputBase(p.Value).OnSubmit(p.OnSubmit)
			in = editor.Element.Key("input").Label(p.Label).Disabled(p.Disabled).Invalid(p.Invalid).
				FocusRing(false).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(1),
				s.Background(s.Transparent), s.TextColor(s.Transparent), s.CaretWidth(-1), s.Cursor(s.CursorText))
			editor.OnChange(func() {
				if text := fldDigits(p.Value.Peek(), n); text != p.Value.Peek() {
					p.Value.Set(text)
				}
				if p.OnChange != nil {
					p.OnChange()
				}
			}).OnPaste(func(text string) bool {
				if digits := fldDigits(text, n); p.Value.Peek() != digits {
					p.Value.Set(digits)
					in.SetChanged()
				}
				return true
			})
			bindCodeFieldEscape(&p, editor)
			if p.AutoFocus {
				in.AutoFocus()
			}
			ui.Row().Key("boxes").Style(s.Align(s.Center), s.Gap(6)).Children(func() { k.codeFieldCells(pal, normalize, n, &in, &p) })
		})
	})
	return FieldResult{Element: column, Input: in}
}

func (k Kit) codeFieldCells(pal fldPal, normalize func() string, n int, in *ui.Element, p *CodeFieldProps) {
	slotPal := pal
	slotPal.radius = 8
	digits := ui.NewMemo(normalize)
	for i := range n {
		if i > 0 && n%2 == 0 && i == n/2 {
			ui.Box().Key("separator").Style(s.Width(10), s.Height(2), s.Radius(1), s.Background(pal.hint), s.MarginX(4))
		}
		active := func() bool { return in.Focused() && i == min(len(digits.Get()), n-1) && !p.Disabled }
		slot := ui.Row().Key(i).Style(s.Width(40), s.Height(48), s.Align(s.Center), s.Justify(s.Center),
			s.FontSize(22), s.FontWeight(700)).AccessHidden(true)
		k.fldStyle(slot, slotPal, false, p.Invalid, p.Disabled)
		if p.Invalid {
			slot.Style(s.TextColor(pal.danger))
		} else if !p.Disabled {
			slot.Style(s.Dynamic(func() s.Attr {
				if active() {
					return s.Shadow(s.BoxShadow{Spread: 2, Color: pal.focus, Inset: true})
				}
				return s.Attr{}
			}))
		}
		slot.Children(func() {
			ui.Show(func() bool { return i < len(digits.Get()) }, func() {
				ui.Text(func() string {
					text := digits.Get()
					if i < len(text) {
						return text[i : i+1]
					}
					return ""
				})
			}, func() {
				ui.Show(active, func() {
					ui.Box().Key("caret").Style(s.Width(1.5), s.Height(22), s.Background(pal.accent))
				})
			})
		})
	}
}

func bindCodeFieldEscape(p *CodeFieldProps, editor *ui.TextInputElement) {
	if p.OnEscape != nil {
		editor.OnTextKey(func(key ui.TextKey) bool {
			if key.Key == ui.KeyEscape && key.Mods == 0 {
				p.OnEscape()
				return true
			}
			return false
		})
	}
}
