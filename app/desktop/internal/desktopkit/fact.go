package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// Fact is one label/value pair of a FactList.
)

type Fact struct {
	ID        string
	Label     string
	Value     string
	Monospace bool
}

type FactListProps struct {
	Label string // accessible name of the list
	Facts []Fact
}

// FactList shows small facts side by side, e.g. an image's dimensions and format: wrapping
// tiles with the label above the value.
func (k Kit) FactList(p FactListProps) ui.Element {
	t := k.layTok()
	r := k.layRadius()
	return ui.Row().Style(s.Wrap(true), s.Gap(8)).Role(ui.RoleGroup).Label(p.Label).Children(func() {
		for _, f := range p.Facts {
			tile := ui.Column().Key(f.ID).Style(s.MinWidth(120), s.Padding(8, 12), s.Radius(r), s.Gap(2), s.Background(t.Card))

			{
				tile.Style(s.BorderWidth(1), s.BorderColor(t.CardStroke))
			}
			tile.Children(func() {
				k.Text(f.Label, TextProps{Role: RoleCaption, Tone: ToneSecondary})
				v := k.Text(f.Value, TextProps{Role: RoleCallout, Emphasized: true, Truncate: true})
				if f.Monospace {
					v.Style(s.Font("monospace"))
				}
			})
		}
	})
}
