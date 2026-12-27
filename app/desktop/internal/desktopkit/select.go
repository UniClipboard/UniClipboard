package desktopkit

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type SelectItem struct{ Value, Label string }

type SelectProps struct {
	Items              []SelectItem
	Value              *ui.Signal[string]
	Label, Placeholder string
	Disabled, Filter   bool
	Shortcut           bool
}

func (k Kit) Select(p SelectProps) ui.Element {
	value := p.Value
	if value == nil {
		value = ui.NewSignal("")
	}
	items := make([]boardui.SelectItem, len(p.Items))
	for i, it := range p.Items {
		items[i] = boardui.SelectItem{Value: it.Value, Label: it.Label}
	}
	size := "md"
	if p.Filter {
		size = "sm"
	}
	var render func(string, string, bool)
	if p.Shortcut && keycap.Mac {
		render = func(value, label string, option bool) {
			if value == "" {
				ui.Text(label)
				return
			}
			if !option {
				ui.Text(keycap.Compact(label))
				return
			}
			keycap.Draw(label, k.ControlInk())
			switch value {
			case "alt":
				ui.Text("Option")
			case "control", "ctrl":
				ui.Text("Control")
			case "meta", "super":
				ui.Text("Command")
			case "shift":
				ui.Text("Shift")
			}
		}
	}
	return k.native().Select(boardui.SelectProps{
		RenderValue: render,
		Value:       value, Items: items, Label: p.Label, HideLabel: true, Placeholder: p.Placeholder, Disabled: p.Disabled, Size: size,
	})
}
