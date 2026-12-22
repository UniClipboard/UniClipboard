package desktopkit

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type NavAction struct {
	Label string
	Icon  IconName
}

type NavStatusIcon struct {
	Label string
	Icon  IconName
	Tone  StatusTone
}

type SidebarNavItem struct {
	ID        string
	Label     string
	Icon      IconName
	IconLabel string
	// LeadingKey enables SidebarNavProps.RenderLeading for a custom leading visual
	// (e.g. a plugin spec icon tile or PNG) while keeping SidebarNavItem comparable
	// so unrelated view refreshes do not remount pressed sidebar rows.
	LeadingKey string
	// Muted softens the row label for inactive/disabled entries.
	Muted bool
	// Accent gives a primary entry (e.g. Plugin Marketplace) an accented selection tint.
	Accent bool
	// Swatch 是智能视图/标签的色点。
	Swatch TagColor
	// Count 是已格式化的尾部计数。
	Count string
	// Status 非 nil 时用状态点代替图标（如设备连接状态）。
	Status *StatusTone
	// Indicator 非 nil 时在尾部显示状态圆点，同时保留左侧图标。
	Indicator *StatusTone
	// StatusIcon displays a labeled trailing glyph in the expanded sidebar.
	StatusIcon *NavStatusIcon
	// Badge 非空时在尾部显示强调徽章（如待批准设备数量红点胶囊）。
	Badge     string
	BadgeTone StatusTone
	// ShortcutHint 仅显示，如 `⌘,`。
	ShortcutHint string
	// Active highlights a footer workspace button subtly when it represents the
	// current page without introducing a second selected pill in the sidebar.
	Active bool
}

// NavPlaceholder 在分区没有条目时代替条目显示。
type NavPlaceholder struct {
	Text   string
	Action *NavAction
}

type NavCollapse struct {
	Collapsed bool
	Label     string
}

type SidebarNavSection struct {
	ID    string
	Title string
	// Count is an optional right-aligned tabular count shown on the section header.
	Count string
	// Separator draws a subtle hairline divider above the section.
	Separator bool
	Items     []SidebarNavItem
	// State 可选地为该分区指定独立的选中状态；为空时沿用 SidebarNav 的默认 NavState。
	State *NavState
	// Action 是标题上的命令（图标按钮），More 是条目后的链接行。
	Action      *NavAction
	More        *NavAction
	Placeholder *NavPlaceholder
	// Icon 是紧凑模式下该分区折成的一个图标（点击弹出其条目）。
	Icon     IconName
	Collapse *NavCollapse
}

type SidebarNavProps struct {
	Label        string
	Sections     []SidebarNavSection
	ReadSections func() []SidebarNavSection
	// ReadCount updates the expanded row label and trailing count in place.
	ReadCount func(id string) string
	// RenderLeading renders a custom leading visual for items with a non-empty LeadingKey.
	RenderLeading func(item SidebarNavItem) bool
	OnEvent       func()
	// Announcement renders an optional card pinned above the fixed footer,
	// outside the scroll viewport and aligned to the 12-DIP sidebar grid.
	Announcement func()
	// Footer 固定在底部（如设置），与其他条目一样选中。
	Footer     []SidebarNavItem
	ReadFooter func() []SidebarNavItem
	// FooterContent renders custom footer content pinned below the scroll area,
	// aligned to the same 12-DIP sidebar grid as the navigation rows.
	FooterContent func()
	// FooterIcons lays out the footer as one row of equal-width icon buttons.
	FooterIcons bool
	Compact     bool
}

// NavCommandKind 区分 NavState.Command 报告的命令。
type NavCommandKind int

const (
	NavNoCommand      NavCommandKind = iota
	NavSectionAction                 // 分区标题上的图标按钮
	NavMore                          // "更多" 链接行
	NavPlaceholderAct                // 占位里的按钮
	NavToggleCollapse                // 展开/收起（调用方翻转 Collapse.Collapsed）
)

// NavState 是侧边导航的持久状态；Value 可在挂载前初始化，挂载后用 SetValue 更新。
type NavState struct {
	Value     string
	selection *ui.Signal[string]

	changed bool
	cmd     NavCommandKind
	cmdSec  string
}

// Changed reports whether the latest user event selected a different item.
func (st *NavState) Changed() bool { return st.changed }

// Command reports the section command from the latest user event.
func (st *NavState) Command() (NavCommandKind, string) { return st.cmd, st.cmdSec }

func (st *NavState) SetValue(id string) {
	st.Value = id
	if st.selection != nil {
		st.selection.Set(id)
	}
}

func (st *NavState) current() string {
	if st.selection == nil {
		st.selection = ui.NewSignal(st.Value)
	}
	return st.selection.Get()
}

func (st *NavState) pick(id string, onEvent func()) bool {
	st.cmd, st.cmdSec = NavNoCommand, ""
	st.changed = st.Value != id
	if st.changed {
		st.SetValue(id)
		if onEvent != nil {
			onEvent()
		}
	}
	return st.changed
}

func (st *NavState) dispatch(kind NavCommandKind, section string, onEvent func()) {
	st.changed, st.cmd, st.cmdSec = false, kind, section
	if onEvent != nil {
		onEvent()
	}
}

type navLook struct {
	h, radius, padX, gap, icon float32
	heading                    float32
}

// Keep the 2-DIP focus ring one DIP inside full-width rows in the scroll viewport.
const sidebarRowFocusRingOffset = -3

func (k Kit) navLook() navLook {
	return navLook{h: 30, radius: 8, padX: 8, gap: 8, icon: 16, heading: 11}
}

func (k Kit) navSelectedFill() s.Color {
	if k.Dark {
		return k.Color("text-primary").Alpha(.095)
	}
	return k.Color("background-primary-default")
}

func (k Kit) navHoverFill() s.Color {
	if k.Dark {
		return k.Color("text-primary").Alpha(.045)
	}
	return k.Color("background-secondary-hover")
}

func (k Kit) navStatusColor(t StatusTone) s.Color {

	switch t {
	case StatusPositive:
		return k.Color("notification-success-foreground")
	case StatusInfo:
		return k.Color("accent-500")
	case StatusWarning:

		return k.Color("status-yellow-text")
	case StatusCritical:
		return k.Color("text-error-primary")
	}

	return k.Color("text-tertiary")
}

// SidebarNavEntry draws a single sidebar list item. OnChange receives user selection.
func (k Kit) SidebarNavEntry(st *NavState, item SidebarNavItem) ui.Element {
	return k.sidebarNavEntry(st, item, &SidebarNavProps{})
}

// Use the same count for the accessibility label and the visible caption.
func navEntryLabels(item SidebarNavItem, readCount func(string) string) (label, count func() string) {
	count = func() string { return item.Count }
	if readCount != nil {
		count = ui.NewMemo(func() string { return readCount(item.ID) }).Get
	}
	label = func() string {
		if n := count(); n != "" {
			return item.Label + ", " + n
		}
		return item.Label
	}
	return label, count
}

func (k Kit) sidebarNavEntry(st *NavState, item SidebarNavItem, p *SidebarNavProps) ui.Element {
	lk := k.navLook()
	selected := func() bool { return st.current() == item.ID }
	accLabel, count := navEntryLabels(item, p.ReadCount)
	height := lk.h
	if item.Accent {
		height = 34
	}
	row := ui.ButtonBase().Key(item.ID).Label(accLabel).Role(ui.RoleListItem).Group().AccessSelected(selected).
		Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(lk.gap), s.Padding(0, lk.padX), s.Height(height), s.NoShrink(true), s.Radius(lk.radius),
			s.Hover(s.Background(k.navHoverFill())),
			s.Dynamic(func() s.Attr {
				if selected() {
					return k.navSelectedStyle(item.Accent)
				}
				return s.Attr{}
			})).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(sidebarRowFocusRingOffset)
	iconSelected := k.Color("accent-600")
	inkSelected := k.Color("text-primary")
	if k.Dark {
		iconSelected = k.Color("accent-400")
	}
	if item.Accent {
		inkSelected = iconSelected
		if !k.Dark {
			iconSelected = k.Color("accent-500")
		}
	}
	row.Children(func() {
		switch {
		case p.RenderLeading != nil && item.LeadingKey != "" && p.RenderLeading(item):
		case item.Status != nil:
			navDotTile(lk.icon, 7, k.navStatusColor(*item.Status))
		case item.Swatch != "":
			navDotTile(lk.icon, 8, k.SwatchColor(item.Swatch))
		case item.Icon != "":
			icon := k.Icon(item.Icon, lk.icon).Key("icon").Style(s.NoShrink(true),
				s.TextColor(k.Color("foreground-icon-secondary")), s.GroupHover(s.TextColor(k.Color("foreground-icon-primary"))),
				s.Dynamic(func() s.Attr {
					if selected() {
						return s.Of(s.TextColor(iconSelected), s.GroupHover(s.TextColor(iconSelected)))
					}
					return s.Attr{}
				}))
			if item.IconLabel != "" {
				icon.AccessHidden(false).Role(ui.RoleImage).Label(item.IconLabel).Tooltip(item.IconLabel)
			}
		}
		navText(item.Label, "body-2-regular", "body-2-medium", selected).Style(s.TextColor(func() s.Color {
			if selected() {
				return inkSelected
			}
			if item.Muted {
				return k.Color("text-secondary")
			}
			return k.Color("text-primary")
		}), s.Grow(1), s.MinWidth(0))
		k.navEntryIndicator(item, lk)
		if p.ReadCount != nil || item.Count != "" {
			ui.Show(func() bool { return count() != "" }, func() {
				navText(count, "caption-1-regular", "caption-1-medium", selected).
					Style(s.NoShrink(true), s.TextColor(k.Color("text-secondary"))).AccessHidden(true)
			})
		}
		if item.ShortcutHint != "" {
			navText(item.ShortcutHint, "caption-1-regular", "caption-1-medium", selected).
				Style(s.NoShrink(true), s.TextColor(k.Color("text-secondary"))).AccessHidden(true)
		}
	})
	row.OnClick(func() {
		if st.pick(item.ID, p.OnEvent) {
			row.SetChanged()
		}
	})
	return row
}

func navText[T ui.StringValue](text T, regular, medium string, selected func() bool) ui.Element {
	t := boardui.Typography(regular)
	m := boardui.Typography(medium)
	return ui.Text(text).Style(s.Font(boardui.FontFamily), s.FontSize(t.Size), s.FixedLineHeight(t.LineHeight),
		s.LetterSpacing(t.LetterSpacing), s.FontWeight(func() s.Weight {
			if selected() {
				return s.Weight(m.Weight)
			}
			return s.Weight(t.Weight)
		}), s.SingleLine(true))
}

func navDotTile(size, dot float32, color s.Color) {
	ui.Row().Style(s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
		AccessHidden(true).Children(func() {
		ui.Box().Style(s.Width(dot), s.Height(dot), s.Radius(dot/2), s.Background(color))
	})
}

func (k Kit) navSelectedStyle(accent bool) s.Attr {
	bg := k.navSelectedFill()
	edge := k.Color("separator-border")
	if accent {
		bg, edge = k.Color("accent-50"), k.Color("accent-200")
		if k.Dark {
			bg = k.Color("accent-500").Alpha(.14)
			edge = k.Color("accent-400").Alpha(.35)
		}
	}
	fill := s.Of(s.Background(bg), s.Hover(s.Background(bg)))
	if k.Dark && !accent {
		return fill
	}
	stroke := s.Of(s.BorderWidth(1), s.BorderColor(edge))
	if accent {
		return s.Of(fill, stroke)
	}
	return s.Of(fill, stroke, s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: k.Color("sidebar-selection-shadow")}))
}

func (k Kit) navEntryIndicator(item SidebarNavItem, lk navLook) {
	switch {
	case item.Badge != "":
		k.navBadge(item)
	case item.StatusIcon != nil:
		status := item.StatusIcon
		ink := k.Color("foreground-icon-secondary")
		if status.Tone != StatusNeutral {
			ink = k.navStatusColor(status.Tone)
		}
		ui.Row().Key("status-icon").Role(ui.RoleImage).Label(status.Label).Tooltip(status.Label).
			Style(s.Width(lk.icon), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
			Children(func() { k.Icon(status.Icon, 12).Style(s.TextColor(ink)) })
	case item.Indicator != nil:
		ui.Box().Key("indicator").AccessHidden(true).Style(s.Width(7), s.Height(7), s.Radius(3.5),
			s.NoShrink(true), s.Background(k.navStatusColor(*item.Indicator)))
	}
}

func (k Kit) navBadge(item SidebarNavItem) ui.Element {
	tone := item.BadgeTone
	if tone == StatusNeutral {
		tone = StatusCritical
	}
	return ui.Row().Key("badge").Style(s.MinWidth(18), s.Height(18), s.Padding(0, 5), s.Radius(9),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(k.navStatusColor(tone))).AccessHidden(true).
		Children(func() {
			ui.Text(item.Badge).Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"),
				s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
		})
}

func (p SidebarNavProps) sections() []SidebarNavSection {
	if p.ReadSections != nil {
		return p.ReadSections()
	}
	return p.Sections
}

func (p SidebarNavProps) footer() []SidebarNavItem {
	if p.ReadFooter != nil {
		return p.ReadFooter()
	}
	return p.Footer
}

func navOrder(st *NavState, p SidebarNavProps) []string {
	var ids []string
	for _, sec := range p.sections() {
		if sec.State != nil && sec.State != st {
			continue
		}
		if sec.Collapse != nil && sec.Collapse.Collapsed {
			continue
		}
		for _, it := range sec.Items {
			ids = append(ids, it.ID)
		}
	}
	for _, it := range p.footer() {
		ids = append(ids, it.ID)
	}
	return ids
}

// SidebarNav renders single-selection navigation with keyboard-focusable rows.
func (k Kit) SidebarNav(st *NavState, p SidebarNavProps) ui.Element {
	if p.Compact {
		return k.SidebarNavCompact(st, p)
	}
	lk := k.navLook()
	nav := ui.Column().Label(p.Label).Role(ui.RoleNavigation).Style(s.MinHeight(0), s.Padding(4, 0, 4, 4))
	nav.Children(func() {
		k.Scroll().Key("body").Style(s.Grow(1), s.MinHeight(0), s.Gap(14), s.Padding(0, 12, 0, 0)).Children(func() {
			render := func(sec SidebarNavSection) {
				state := sec.State
				if state == nil {
					state = st
				}
				k.navSection(state, sec, lk, &p)
			}
			if p.ReadSections != nil {
				ui.For(p.ReadSections, func(sec SidebarNavSection) string { return sec.ID }, render)
			} else {
				for _, sec := range p.Sections {
					render(sec)
				}
			}
		})
		if p.Announcement != nil {
			ui.Column().Key("announcement-slot").Style(s.NoShrink(true), s.PaddingEnd(12)).Children(p.Announcement)
		}
		if p.FooterContent != nil {
			k.navFooterSeparator()
			ui.Column().Key("footer-content").Style(s.NoShrink(true), s.Padding(0, 12, 4, 0)).Children(p.FooterContent)
		}
		if p.ReadFooter != nil {
			ui.Show(func() bool { return len(p.ReadFooter()) > 0 }, func() { k.navFooter(st, p, lk) })
		} else if len(p.Footer) > 0 {
			k.navFooter(st, p, lk)
		}
	})
	k.navKeys(nav, st, p)
	return nav
}

func (k Kit) navFooterSeparator() {
	ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(k.Color("separator-border")), s.Margin(6, 12, 6, 0))
}

func (k Kit) navFooter(st *NavState, p SidebarNavProps, lk navLook) {
	var footer ui.Element
	if p.FooterIcons {
		footer = ui.Row().Style(s.Margin(8, 12, 4, 0), s.Padding(4), s.Gap(4), s.Radius(12), s.Background(k.Color("background-primary-default")),
			s.BorderWidth(1), s.BorderColor(k.Color("border-button-default")))
	} else {
		k.navFooterSeparator()
		footer = ui.Column().Style(s.Gap(2), s.PaddingEnd(12))
	}
	footer.Key("footer").Style(s.NoShrink(true)).Children(func() {
		render := func(item SidebarNavItem) { k.sidebarNavFooterButton(st, item, lk, p.FooterIcons, p.OnEvent) }
		if p.ReadFooter != nil {
			ui.For(p.ReadFooter, func(item SidebarNavItem) string { return item.ID }, render)
		} else {
			for _, item := range p.Footer {
				render(item)
			}
		}
	})
}

func (k Kit) navKeys(nav ui.Element, st *NavState, p SidebarNavProps) {
	nav.OnKey(func(event ui.KeyEvent) bool {
		id, handled := navChoice(st.Value, navOrder(st, p), event)
		if handled {
			st.pick(id, p.OnEvent)
		}
		return handled
	})
}

func navChoice(current string, order []string, event ui.KeyEvent) (string, bool) {
	if event.Mods != 0 || len(order) == 0 {
		return "", false
	}
	switch event.Key {
	case ui.KeyDown:
		return order[min(slices.Index(order, current)+1, len(order)-1)], true
	case ui.KeyUp:
		return order[max(slices.Index(order, current)-1, 0)], true
	case ui.KeyHome:
		return order[0], true
	case ui.KeyEnd:
		return order[len(order)-1], true
	}
	return "", false
}

func (k Kit) sidebarNavFooterButton(st *NavState, item SidebarNavItem, lk navLook, iconOnly bool, onEvent func()) {
	name := item.Label
	if item.Badge != "" {
		name += ", " + item.Badge
	}
	btn := ui.ButtonBase().Key(item.ID).Label(name).Group().Style(s.Align(s.Center), s.Justify(s.Start),
		s.Gap(lk.gap), s.Padding(0, lk.padX), s.Height(lk.h), s.NoShrink(true), s.Radius(lk.radius)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(sidebarRowFocusRingOffset)
	iconSize := lk.icon
	iconColor := k.Color("foreground-icon-secondary")
	labelColor := k.Color("text-secondary")
	labelStyle := "body-2-regular"
	hover := k.navHoverFill()
	if iconOnly {
		tip := name
		if item.ShortcutHint != "" {
			tip += " (" + item.ShortcutHint + ")"
		}
		btn.Tooltip(tip).Style(s.Justify(s.Center), s.Height(36), s.Padding(0), s.Grow(1), s.Basis(0), s.MinWidth(0),
			s.Pressed(s.Background(k.Color("accent-500").Alpha(.12))))
		iconSize = 20
		iconColor = k.Color("text-secondary")
		hover = k.Color("background-primary-hover")
	} else if item.Active {
		labelColor, labelStyle = k.Color("text-primary"), "body-2-medium"
		iconColor = k.Color("accent-600")
		if k.Dark {
			iconColor = k.Color("accent-400")
		}
	}
	btn.Style(s.Hover(s.Background(hover)))
	btn.Children(func() {
		if item.Icon != "" {
			icon := k.Icon(item.Icon, iconSize).Key("icon").AccessHidden(true).Style(s.NoShrink(true), s.TextColor(iconColor))
			if !item.Active || iconOnly {
				icon.Style(s.GroupHover(s.TextColor(k.Color("foreground-icon-primary"))), s.GroupPressed(s.TextColor(k.Color("foreground-icon-primary"))))
			}
		}
		if !iconOnly {
			k.native().Text(item.Label, labelStyle).Style(s.TextColor(labelColor), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				s.GroupHover(s.TextColor(k.Color("text-primary"))))
		}
		if item.Badge != "" {
			badge := k.navBadge(item)
			if iconOnly {
				badge.PassThrough(true).Style(s.Position(s.Absolute), s.Top(2), s.Right(4))
			}
		} else if item.Indicator != nil {
			dot := ui.Box().Key("indicator").AccessHidden(true).Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true),
				s.Background(k.navStatusColor(*item.Indicator)))
			if iconOnly {
				dot.PassThrough(true).Style(s.Position(s.Absolute), s.Top(6), s.Right(6))
			}
		}
		if !iconOnly && item.ShortcutHint != "" {
			k.native().Text(item.ShortcutHint, "caption-1-regular").Style(s.TextColor(k.Color("text-tertiary")), s.SingleLine(true),
				s.NoShrink(true)).AccessHidden(true)
		}
	})
	btn.OnClick(func() { st.pick(item.ID, onEvent) })
}

func (k Kit) navSection(st *NavState, sec SidebarNavSection, lk navLook, p *SidebarNavProps) {
	ui.Column().Key(sec.ID).Style(s.Gap(2), s.NoShrink(true)).Children(func() {
		if sec.Separator {
			ui.Box().Key("separator").Style(s.Height(1), s.NoShrink(true), s.Background(k.Color("separator-border")),
				s.Margin(2, lk.padX, 6, lk.padX))
		}
		collapsed := sec.Collapse != nil && sec.Collapse.Collapsed
		k.navSectionHeader(sec, lk, collapsed, st, p.OnEvent)
		if collapsed {
			return
		}
		k.navSectionItems(sec, p, st, lk)
		if sec.More != nil {
			k.navMore(sec, st, lk, p.OnEvent)
		}
	})
}

func (k Kit) navSectionHeader(sec SidebarNavSection, lk navLook, collapsed bool, st *NavState, onEvent func()) {
	if sec.Title == "" && sec.Action == nil && sec.Collapse == nil {
		return
	}
	padRight := lk.padX
	if sec.Action != nil || sec.Collapse != nil {
		padRight -= 4
	}
	ui.Row().Key("head").Style(s.Align(s.Center), s.Height(24), s.Padding(0, padRight, 0, lk.padX), s.Gap(4)).Children(func() {
		k.native().Text(sec.Title, "caption-2-semibold").Role(ui.RoleHeading).Level(2).
			Style(s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.Grow(1))
		if sec.Count != "" {
			ui.Text(sec.Count).Key("count").AccessHidden(true).Style(s.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"),
				s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
		}
		if sec.Collapse != nil {
			icon := IconChevronDown
			if collapsed {
				icon = IconChevronRight
			}
			k.navSectionAction(sec.Collapse.Label, icon).Key("collapse").Expanded(!collapsed).
				OnClick(func() { st.dispatch(NavToggleCollapse, sec.ID, onEvent) })
		}
		if sec.Action != nil {
			k.navSectionAction(sec.Action.Label, sec.Action.Icon).Key("action").
				OnClick(func() { st.dispatch(NavSectionAction, sec.ID, onEvent) })
		}
	})
}

func (k Kit) navSectionItems(sec SidebarNavSection, p *SidebarNavProps, st *NavState, lk navLook) {
	if len(sec.Items) > 0 {
		label := sec.Title
		if label == "" {
			label = p.Label
		}
		ui.Column().Key("items").Role(ui.RoleList).Label(label).Style(s.Gap(2)).Children(func() {
			for _, it := range sec.Items {
				k.sidebarNavEntry(st, it, p)
			}
		})
	} else if ph := sec.Placeholder; ph != nil {
		ui.Column().Key("placeholder").Style(s.Gap(6), s.Padding(4, lk.padX)).Children(func() {
			if ph.Text != "" {
				k.Text(ph.Text, TextProps{Tone: ToneSecondary, Role: RoleCaption})
			}
			if a := ph.Action; a != nil {
				k.Button(a.Label, ButtonProps{Variant: Subtle, Size: SizeSmall, Icon: a.Icon}).Key("action").
					OnClick(func() { st.dispatch(NavPlaceholderAct, sec.ID, p.OnEvent) })
			}
		})
	}
}

func (k Kit) navMore(sec SidebarNavSection, st *NavState, lk navLook, onEvent func()) {
	ui.ButtonBase().Key("more").Label(sec.More.Label).Group().FocusRingColor(k.Color("border-focus-ring")).
		FocusRingOffset(sidebarRowFocusRingOffset).Style(s.Height(26), s.NoShrink(true), s.Justify(s.Start), s.Align(s.Center),
		s.Gap(4), s.Padding(0, lk.padX, 0, lk.padX+lk.icon+lk.gap), s.Radius(lk.radius), s.Hover(s.Background(k.navHoverFill()))).
		Children(func() {
			ink := s.Of(s.TextColor(k.Color("text-secondary")), s.GroupHover(s.TextColor(k.Color("text-primary"))))
			k.native().Text(sec.More.Label, "caption-1-medium").Style(s.SingleLine(true), ink)
			k.Icon(IconChevronRight, 12).AccessHidden(true).Style(s.NoShrink(true), ink)
		}).OnClick(func() { st.dispatch(NavMore, sec.ID, onEvent) })
}

func (k Kit) navSectionAction(label string, icon IconName) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).Style(s.Width(24), s.Height(24), s.Radius(6), s.Justify(s.Center), s.Align(s.Center),
		s.TextColor(k.Color("foreground-icon-secondary")), s.Hover(s.Background(k.navHoverFill()), s.TextColor(k.Color("foreground-icon-primary")))).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).Children(func() { k.Icon(icon, 14).AccessHidden(true) })
}

func (k Kit) navFont() float32 { return 14 }
