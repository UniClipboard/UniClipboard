package desktopkit

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type SelectItem struct{ Value, Label string }

type SelectProps struct {
	Items              []SelectItem
	Value              *ui.Signal[string]
	Label, Placeholder string
	Disabled, Filter   bool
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
	return k.native().Select(boardui.SelectProps{
		Value: value, Items: items, Label: p.Label, HideLabel: true, Placeholder: p.Placeholder, Disabled: p.Disabled, Size: size,
	})
}
