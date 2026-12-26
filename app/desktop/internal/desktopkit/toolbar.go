package desktopkit

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

// Toolbar is a row of commands with roving focus: one tab stop, Left/Right/Home/End move
// between items (mygo Toolbar), and items that do not fit fold into an overflow menu.
func (k Kit) Toolbar(label string, body func()) ui.Element {
	t := ui.Toolbar(body).Label(label).Style(style.Align(style.Center))
	{
		t.Style(style.Gap(6))
	}

	return t
}

func (k Kit) ToolbarGroup(body func()) ui.Element {
	g := ui.Row().Style(style.Align(style.Center))

	{
		g.Style(style.Gap(2))
	}
	return g.Children(body)
}

type ToolbarButtonProps struct {
	Variant ButtonVariant
	Icon    IconName
	// Label is the accessible name of an icon-only item (empty text); ignored otherwise.
	Label string
	// Tooltip is the hover/focus hint; icon-only items default to Label.
	Tooltip  string
	Disabled bool
}

// ToolbarButton is a command-bar item; read the click with .Clicked(). text == "" makes it
// icon-only, which then needs Label. Primary is an accent button, the rest are subtle.
func (k Kit) ToolbarButton(text string, p ToolbarButtonProps) ui.Element {
	v := p.Variant
	size := SizeMedium
	if v == Standard {
		v = Subtle
	}
	if v == Subtle {
		size = SizeSmall
	}
	tip := p.Tooltip
	if tip == "" && text == "" {
		tip = p.Label
	}
	return k.Button(text, ButtonProps{
		Variant: v, Size: size, Icon: p.Icon, Label: p.Label, Tooltip: tip, Disabled: p.Disabled,
	})
}

// ToolbarIconButtonProps configures a quiet 28×28 neutral icon command in the top toolbar.
type ToolbarIconButtonProps struct {
	Icon        IconName
	Label       string
	Tooltip     string
	Active      bool
	ActiveColor style.Color
	Disabled    bool
	Busy        bool
}

// ToolbarIconButton renders a quiet 28×28 neutral toolbar icon action with 0.98 press motion.
func (k Kit) ToolbarIconButton(p ToolbarIconButtonProps) ui.Element {
	return k.dressQuietButton(ui.ButtonBase(), "", quietButtonProps{
		Size:        SizeSmall,
		Icon:        p.Icon,
		Label:       p.Label,
		Tooltip:     p.Tooltip,
		Active:      p.Active,
		ActiveColor: p.ActiveColor,
		Disabled:    p.Disabled,
		Busy:        p.Busy,
	})
}

// ToolbarQuietButtonProps configures a quiet 28-DIP neutral toolbar command with an optional icon and label.
type ToolbarQuietButtonProps struct {
	Icon         IconName
	Label        string
	Tooltip      string
	ShortcutHint string
	Active       bool
	ActiveColor  style.Color
	Disabled     bool
	Busy         bool
}

// ToolbarQuietButton renders a quiet 28-DIP neutral toolbar command matching ToolbarIconButton's
// surface, neutral ink, hover/press feedback, and 0.98 press motion.
func (k Kit) ToolbarQuietButton(text string, p ToolbarQuietButtonProps) ui.Element {
	return k.dressQuietButton(ui.ButtonBase(), text, quietButtonProps{
		Size:         SizeSmall,
		Icon:         p.Icon,
		Label:        p.Label,
		Tooltip:      p.Tooltip,
		ShortcutHint: p.ShortcutHint,
		Active:       p.Active,
		ActiveColor:  p.ActiveColor,
		Disabled:     p.Disabled,
		Busy:         p.Busy,
	})
}

// ToolbarIconMenuProps configures a quiet 28×28 neutral icon menu trigger in the top toolbar.
type ToolbarIconMenuProps struct {
	Items       []MenuEntry
	ItemsFunc   func() []MenuEntry
	Icon        IconName
	Label       string
	Tooltip     string
	Active      bool
	ActiveColor style.Color
	Disabled    bool
	Open        *ui.Signal[bool]
	OnChoose    func(string)
}

// ToolbarIconMenu renders a quiet 28×28 neutral toolbar menu trigger backed by MenuBase.
func (k Kit) ToolbarIconMenu(p ToolbarIconMenuProps) ui.Element {
	open := p.Open
	if open == nil {
		open = ui.NewSignal(false)
	}
	m := ui.MenuBase(open)
	k.dressQuietButton(m.Trigger, "", quietButtonProps{
		Size: SizeSmall, Icon: p.Icon, Label: p.Label, Tooltip: p.Tooltip,
		Active: p.Active, ActiveColor: p.ActiveColor, Disabled: p.Disabled,
	})
	read := p.ItemsFunc
	if len(p.Items) > 0 {
		read = nil
	}
	k.menuPopup(m, p.Items, read, p.OnChoose)
	return m.Trigger
}

type quietButtonProps struct {
	Content      func()
	Size         ControlSize
	Icon         IconName
	Label        string
	Tooltip      string
	ShortcutHint string
	Active       bool
	ActiveColor  style.Color
	Disabled     bool
	Busy         bool
}

func (k Kit) dressQuietButton(e ui.Element, text string, p quietButtonProps) ui.Element {
	name := p.Label
	if name == "" {
		name = text
	}
	tip := p.Tooltip
	if tip == "" && text == "" {
		tip = name
	}
	disabled := p.Disabled || p.Busy
	e.Style(style.Align(style.Center)).Style(style.Justify(style.Center)).Style(style.Shrink(0)).
		Label(name).Disabled(disabled).DimDisabled(false).Busy(p.Busy).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	if tip != "" {
		e.Tooltip(tip)
	}
	switch {
	case text == "":
		e.Style(style.Width(28), style.Height(28)).Style(style.Radius(7))
	case p.Size == SizeSmall:
		e.Style(style.Height(28)).Style(style.Padding(0, 8)).Style(style.Gap(5)).Style(style.Radius(7))
	default:
		e.Style(style.Height(32)).Style(style.Padding(0, 10)).Style(style.Gap(6)).Style(style.Radius(8))
	}

	hoverBg := style.RGB(243, 243, 246)
	pressBg := style.RGB(236, 236, 240)
	if k.Dark {
		hoverBg = style.RGBA(255, 255, 255, .06)
		pressBg = style.RGBA(255, 255, 255, .10)
	}
	ink := k.ControlInk()
	textInk := k.ControlInk()
	if p.Active && !disabled && p.ActiveColor.A > 0 {
		ink = p.ActiveColor
		textInk = p.ActiveColor
	}
	switch {
	case p.Busy:
		e.Style(ui.LiveOpacity(.65))
	case disabled:
		e.Style(ui.LiveOpacity(.35))
	default:
		e.Style(style.Hover(style.Background(hoverBg)), style.Pressed(style.Background(pressBg)))
	}
	e.Style(style.TextColor(ink))
	e.Children(func() {
		if p.Busy {
			ui.Spinner().Key("busy").Style(style.Width(15), style.Height(15), style.NoShrink(true), style.TextColor(ink)).AccessHidden(true)
		} else if p.Icon != "" {
			k.Icon(p.Icon, 15).Style(style.TextColor(ink)).AccessHidden(true)
		}
		if p.Content != nil {
			p.Content()
		} else if text != "" {
			k.Text(text, TextProps{Role: RoleCallout, Emphasized: true, Truncate: true}).Style(style.TextColor(textInk))
		}
		if p.ShortcutHint != "" {
			if keycap.Mac {
				ui.Text(keycap.Compact(p.ShortcutHint)).Style(style.FontSize(11.5), style.TextColor(textInk), style.SingleLine(true))
			} else {
				ui.Box().Key("hint").Style(style.Padding(1.5, 5), style.Radius(5), style.Background(k.surfaceSolid()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.NoShrink(true)).AccessHidden(true).Children(func() {
					ui.Text(p.ShortcutHint).Style(style.FontSize(10), style.FontWeight(500), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				})
			}
		}
	})

	e.Style(style.Pressed(style.Scale(boardui.Number("press-scale"))),
		ui.Animate(&ui.Transition{Pose: true, Animation: ui.Animation{
			Duration: time.Duration(boardui.Number("return-ms")) * time.Millisecond, Ease: ui.EaseOut,
		}}))
	return e
}

// ToolbarDivider is a thin vertical separator between toolbar items.
func (k Kit) ToolbarDivider() ui.Element {
	return ui.Box().Style(style.Width(1), style.Height(20), style.Margin(0, 4), style.Background(k.dividerColor()))
}
