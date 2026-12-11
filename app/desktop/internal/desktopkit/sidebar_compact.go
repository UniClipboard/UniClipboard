package desktopkit

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (k Kit) SidebarNavCompact(st *NavState, p SidebarNavProps) ui.Element {
	rail := ui.Column().Label(p.Label).Role(ui.RoleList).Focusable().Style(s.Align(s.Center), s.Gap(2), s.Padding(4, 0), s.Width(48))
	rail.Children(func() {
		first := func(sec SidebarNavSection) {
			state := sec.State
			if state == nil {
				state = st
			}
			for _, item := range sec.Items {
				k.navRailButton(state, item, p.OnEvent)
			}
		}
		second := func(sec SidebarNavSection) {
			state := sec.State
			if state == nil {
				state = st
			}
			k.navFlyout(state, sec, p.OnEvent)
		}
		k.renderCompactSidebarSections(p, first, second)
		ui.Spacer()
		render := func(item SidebarNavItem) { k.navRailButton(st, item, p.OnEvent) }
		if p.ReadFooter != nil {
			ui.For(p.ReadFooter, func(item SidebarNavItem) string { return item.ID }, render)
		} else {
			for _, item := range p.Footer {
				render(item)
			}
		}
	})
	k.navKeys(rail, st, p)
	return rail
}

func (k Kit) renderCompactSidebarSections(p SidebarNavProps, actionSection, itemSection func(SidebarNavSection)) {
	if p.ReadSections != nil {
		sections := func(flyout bool) []SidebarNavSection {
			return slices.DeleteFunc(slices.Clone(p.ReadSections()), func(sec SidebarNavSection) bool {
				return (sec.Icon != "") != flyout
			})
		}
		key := func(sec SidebarNavSection) string { return sec.ID }
		ui.For(func() []SidebarNavSection { return sections(false) }, key, actionSection)
		ui.Show(func() bool { return len(sections(true)) > 0 }, func() { k.navRailSeparator() })
		ui.For(func() []SidebarNavSection { return sections(true) }, key, itemSection)
	} else {
		extra := make([]SidebarNavSection, 0, len(p.Sections))
		for _, sec := range p.Sections {
			if sec.Icon == "" {
				actionSection(sec)
			} else {
				extra = append(extra, sec)
			}
		}
		if len(extra) > 0 {
			k.navRailSeparator()
		}
		for _, sec := range extra {
			itemSection(sec)
		}
	}
}

func (k Kit) navRailSeparator() {
	ui.Box().Style(s.Width(24), s.Height(1), s.Background(k.Color("separator-border")), s.Margin(6, 0))
}

func (k Kit) navRailButton(st *NavState, item SidebarNavItem, onEvent func()) {
	if item.Icon == "" {
		return
	}
	selected := func() bool { return st.current() == item.ID }
	dot := item.Indicator
	if item.Badge != "" {
		tone := item.BadgeTone
		if tone == StatusNeutral {
			tone = StatusCritical
		}
		dot = &tone
	}
	bg := k.navSelectedFill()
	btn := ui.ButtonBase().Key(item.ID).Label(item.Label).Role(ui.RoleListItem).AccessSelected(selected).
		Tooltip(item.Label).Style(s.Width(40), s.Height(36), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Radius(6),
		s.Hover(s.Background(k.navHoverFill())), s.Dynamic(func() s.Attr {
			if selected() {
				return s.Of(s.Background(bg), s.Hover(s.Background(bg)))
			}
			return s.Attr{}
		}))
	btn.Children(func() {
		k.Icon(item.Icon, 16).Key("icon").Style(s.TextColor(func() s.Color {
			if selected() {
				return k.Color("accent-500")
			}
			return k.Color("text-primary")
		}))
		ui.Show(selected, func() {
			ui.Box().Key("selection-mark").AccessHidden(true).PassThrough(true).
				Style(s.Position(s.Absolute), s.Left(0), s.Top(s.Percent(50)), s.Y(-8), s.Width(3), s.Height(16),
					s.Radius(1.5), s.Background(k.Color("accent-500")))
		})
		if dot != nil {
			ui.Box().Key("indicator").AccessHidden(true).PassThrough(true).
				Style(s.Position(s.Absolute), s.Right(4), s.Top(6), s.Width(7), s.Height(7), s.Radius(3.5),
					s.Background(k.navStatusColor(*dot)))
		}
	})
	btn.OnClick(func() { st.pick(item.ID, onEvent) })
}

func (k Kit) navFlyout(st *NavState, sec SidebarNavSection, onEvent func()) {
	title := sec.Title
	if title == "" {
		title = sec.ID
	}
	k.Menu(MenuProps{
		Label: title, Icon: sec.Icon, IconOnly: true, Variant: Subtle,
		ReadItems: func() []MenuEntry {
			items := make([]MenuEntry, 0, len(sec.Items)+2)
			selected := st.current()
			for _, item := range sec.Items {
				items = append(items, MenuEntry{ID: "item:" + item.ID, Label: item.Label, Icon: item.Icon, Count: item.Count,
					Swatch: item.Swatch, Checked: item.ID == selected})
			}
			if len(sec.Items) == 0 && sec.Placeholder != nil && sec.Placeholder.Action != nil {
				items = append(items, MenuEntry{ID: "placeholder", Label: sec.Placeholder.Action.Label})
			}
			if sec.More != nil {
				items = append(items, MenuSeparator("separator"), MenuEntry{ID: "more", Label: sec.More.Label})
			}
			return items
		},
		OnChoose: func(id string) {
			switch id {
			case "placeholder":
				st.dispatch(NavPlaceholderAct, sec.ID, onEvent)
			case "more":
				st.dispatch(NavMore, sec.ID, onEvent)
			default:
				if value, ok := strings.CutPrefix(id, "item:"); ok {
					st.pick(value, onEvent)
				}
			}
		},
	}).Key(sec.ID)
}
