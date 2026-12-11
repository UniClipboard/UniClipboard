package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type ChoiceListItem struct {
	ID          string
	Title       string
	Description string
	Icon        IconName
}

type ChoiceListProps struct {
	Label    string // accessible name when Title is empty
	Title    string // heading above the group, e.g. "Move or recover"
	Items    []ChoiceListItem
	Disabled bool
	OnSelect func(string)
}

func (k Kit) ChoiceList(p ChoiceListProps) ui.Element {
	pal := k.fldPal()
	name := p.Label
	if p.Title != "" {
		name = p.Title
	}
	outer := ui.Column().Style(s.Gap(6)).Role(ui.RoleGroup).Label(name)

	outer.Children(func() {
		if p.Title != "" {
			t := ui.Text(p.Title).Key("title").Style(s.FontWeight(700))

			{
				t.Style(s.FontSize(12)).Style(s.TextColor(pal.fg2)).Style(s.Margin(4, 0, 0, 12))
			}
		}
		var list ui.Element
		{
			bg := k.Color("background-primary-default")

			list = ui.Column().Key("group").Style(s.Radius(12), s.Background(bg), s.Overflow(s.Clip))

			{
				k.shadowed(list, "xs")
			}
		}
		body := func() {
			for i, it := range p.Items {
				row := ui.ButtonBase().Key(it.ID).Label(it.Title).Disabled(p.Disabled).Style(s.Align(s.Center), s.Gap(12), s.TextColor(pal.fg), s.Padding(10, 12))

				if p.Disabled {
					row.Style(s.Opacity(.5))
				} else {
					row.Style(s.Hover(s.Background(pal.hover)), s.Pressed(s.Background(pal.press)))
				}

				row.Children(func() { k.choiceListItemContents(it, pal) })
				if i > 0 {
					row.Style(s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: pal.edge.Alpha(.6), Inset: true}))
				}
				if p.OnSelect != nil {
					row.OnClick(func() { p.OnSelect(it.ID) })
				}
			}
		}

		{
			list.Children(body)
		}
	})
	return outer
}

func (k Kit) choiceListItemContents(it ChoiceListItem, pal fldPal) {
	if it.Icon != "" {
		{
			tile := ui.Row().Key("tile").Style(s.Width(32), s.Height(32), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.TextColor(k.Color("text-white")))
			switch it.Icon {
			case IconPhone:
				tile.Style(s.Background(k.Color("notification-success-foreground")))
			case IconPackage:
				tile.Style(s.Background(k.Color("text-tertiary")))
			default:
				tile.Style(s.Background(pal.accent)).Style(s.TextColor(k.Color("text-on-accent")))
			}
			tile.Children(func() { k.Icon(it.Icon, 18) })
		}
	}
	ui.Column().Key("text").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Text(it.Title).Key("t").Style(s.FontSize(pal.size), s.FontWeight(500), s.SingleLine(true))
		if it.Description != "" {
			ui.Text(it.Description).Key("d").Style(s.FontSize(pal.size-1.5), s.TextColor(pal.fg2))
		}
	})
	k.Icon(IconChevronRight, 14).Style(s.TextColor(pal.hint), s.NoShrink(true))
}
