package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type MenuEntry struct {
	ID    string // stable id; returned when the entry is chosen
	Label string
	// Subtitle is optional secondary caption text shown below Label in smaller muted type.
	Subtitle string
	Icon     IconName
	// Shortcut is a display-only hint.
	Shortcut    string
	Destructive bool
	Disabled    bool
	// Count is a trailing count, already formatted by the caller.
	Count  string
	Swatch TagColor
	// Checked marks the current choice, e.g. a tag's colour.
	Checked bool
	// Children makes the entry a submenu such as "Merge into ›".
	Children []MenuEntry
	// Separator draws a divider line; every other field is ignored.
	Separator bool
}

// MenuSeparator is a divider entry.
func MenuSeparator(id string) MenuEntry { return MenuEntry{ID: id, Separator: true} }

type MenuProps struct {
	Items     []MenuEntry
	ReadItems func() []MenuEntry
	OnChoose  func(string)
	Label     string // trigger text, or its accessible name when IconOnly
	Icon      IconName
	IconOnly  bool
	Variant   ButtonVariant
	Size      ControlSize
	// Count is a badge on the trigger, e.g. active filter values; 0 hides it.
	Count int
	// Open is the optional open state; nil lets the menu keep its own.
	Open *ui.Signal[bool]
}

type ContextMenuProps struct {
	Items     []MenuEntry
	ReadItems func() []MenuEntry
	OnChoose  func(string)
	// Open is the optional open state; nil lets the menu keep its own.
	Open *ui.Signal[bool]
}

// Menu draws a trigger with pointer and keyboard navigation. OnChoose runs
// after the item is chosen and the menu closes.
func (k Kit) Menu(p MenuProps) ui.Element {
	open := p.Open
	if open == nil {
		open = ui.NewSignal(false)
	}
	m := ui.MenuBase(open)
	k.menuTrigger(m.Trigger, p)
	k.menuPopup(m, p.Items, p.ReadItems, p.OnChoose)
	return m.Trigger
}

func (k Kit) ContextMenu(p ContextMenuProps, body func()) ui.Element {
	area := ui.Column().Children(body)
	open := p.Open
	if open == nil {
		open = ui.NewSignal(false)
	} else if open.Peek() {
		open.Set(false)
	}
	k.menuPopup(ui.ContextMenuBase(area, open), p.Items, p.ReadItems, p.OnChoose)
	return area
}

func (k Kit) menuPopup(m *ui.MenuParts, items []MenuEntry, read func() []MenuEntry, choose func(string)) {
	m.Popup(func(panel ui.Element) {
		k.popupSurface(panel)
		if read == nil {
			k.MenuEntries(m, items, choose)
		} else {
			ui.Dynamic(func() { k.MenuEntries(m, read(), choose) })
		}
	})
}

// MenuEntries supplies a menu's contents, including deferred submenu panels.
func (k Kit) MenuEntries(m *ui.MenuParts, items []MenuEntry, choose func(string)) {
	prim, _, tert := k.fgTone()
	gutter := false
	anyChecked := false
	for _, e := range items {
		if e.Icon != "" || e.Swatch != "" || e.Checked {
			gutter = true
		}
		anyChecked = anyChecked || e.Checked
	}
	for _, e := range items {
		if e.Separator {
			m.Separator().Style(s.Height(1), s.Background(k.dividerColor()), s.Margin(4, 0))
			continue
		}
		var item ui.Element
		var submenu *ui.MenuParts
		switch {
		case len(e.Children) > 0:
			submenu = m.Submenu()
			item = submenu.Trigger
		case anyChecked:
			item = m.RadioItem(ui.NewSignal(e.Checked), true)
		default:
			item = m.Item()
		}
		item.Key(e.ID).Label(e.Label)
		k.menuRowStyle(item, e.Subtitle != "")
		col, hi := prim, k.hoverFill()
		switch {
		case e.Disabled:
			col = tert
		case e.Destructive:
			col = k.dangerText()
		}

		item.Style(s.TextColor(col)).Disabled(e.Disabled)
		if !e.Disabled {
			item.Style(s.Focused(s.Background(hi)))
		}
		item.Children(func() { k.menuEntryContent(&gutter, e, &col, tert) })
		if submenu != nil {
			k.menuPopup(submenu, e.Children, nil, choose)
		} else if !e.Disabled && choose != nil {
			item.OnClick(func() { choose(e.ID) })
		}
	}
}

func (k Kit) menuEntryContent(gutter *bool, e MenuEntry, col *s.Color, tert s.Color) {
	if *gutter {
		g := ui.Row().Style(s.Width(16), s.Height(16), s.Justify(s.Center), s.Align(s.Center))
		g.Children(func() {
			switch {
			case e.Icon != "":
				k.Icon(e.Icon, 14)
			case e.Swatch != "":
				ui.Box().Style(s.Width(12), s.Height(12), s.Radius(3), s.Background(k.swatchColor(e.Swatch)))
			case e.Checked:
				drawCheck(ui.Box().Style(s.Width(14), s.Height(14)), (*col), 1.6)
			}
		})
	}
	if e.Subtitle != "" {
		ui.Column().Style(s.Grow(1), s.Gap(1)).Children(func() {
			ui.Text(e.Label).Style(s.FontSize(k.menuFont()), s.SingleLine(true))
			ui.Text(e.Subtitle).Style(s.FontSize(11), s.TextColor(tert), s.SingleLine(true))
		})
	} else {
		ui.Text(e.Label).Style(s.Grow(1), s.FontSize(k.menuFont()))
	}
	if e.Count != "" {
		ui.Text(e.Count).Style(s.FontSize(k.menuFont()-1), s.Opacity(.6))
	}
	if e.Shortcut != "" {
		if keycap.Mac {
			keycap.Draw(e.Shortcut, k.ControlInk())
		} else {
			ui.Text(e.Shortcut).Style(s.FontSize(k.menuFont()-1), s.Opacity(.6))
		}
	}
	if len(e.Children) > 0 {
		k.Icon(IconChevronRight, 10)
	}
}

func (k Kit) menuFont() float32 { return 14 }

func (k Kit) menuRowStyle(item ui.Element, hasSubtitle bool) {
	if hasSubtitle {
		item.Style(s.MinHeight(42)).Style(s.Padding(6, 12)).Style(s.Radius(6)).Style(s.Gap(10))
	} else {
		item.Style(s.Height(32)).Style(s.Padding(0, 12)).Style(s.Radius(6)).Style(s.Gap(10))
	}

	item.Style(s.Align(s.Center))
}

// menuTrigger gives the MenuBase trigger the look of a button of the requested variant.
func (k Kit) menuTrigger(t ui.Element, p MenuProps) {
	label := p.Label
	if p.IconOnly {
		label = ""
	}
	k.dressButton(t, label, ButtonProps{Variant: p.Variant, Size: p.Size, Icon: p.Icon, Label: p.Label}, false)
	t.Style(s.AlignSelf(s.Center))
	if p.Count > 0 {
		t.Description(itoa(p.Count))
	}
}
