package desktopkit

import (
	"github.com/egoist/mygo/ui"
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
	// Leading renders a custom leading visual (e.g. a plugin spec icon tile or PNG)
	// in place of the default monochrome Icon glyph.
	Leading func()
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
	Label    string
	Sections []SidebarNavSection
	// Announcement renders an optional card pinned above the fixed footer,
	// outside the scroll viewport and aligned to the 12-DIP sidebar grid.
	Announcement func() AnnouncementResult
	// Footer 固定在底部（如设置），与其他条目一样选中。
	Footer []SidebarNavItem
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

// NavState 是侧边导航的持久状态；Value 即选中的条目 id，调用方可直接读写。
type NavState struct {
	Value string

	changed bool
	cmd     NavCommandKind
	cmdSec  string
}

// Changed 报告本帧 Value 被点击或键盘改变。
func (s *NavState) Changed() bool { return s.changed }

// Command 返回本帧触发的命令与所属分区 id。
func (s *NavState) Command() (NavCommandKind, string) { return s.cmd, s.cmdSec }

func (s *NavState) pick(id string) {
	if s.Value != id {
		s.Value, s.changed = id, true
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

func (k Kit) navSelectedFill() ui.Color {
	if k.Dark {
		return k.Color("text-primary").Alpha(.095)
	}
	return k.Color("background-primary-default")
}

func (k Kit) navHoverFill() ui.Color {
	if k.Dark {
		return k.Color("text-primary").Alpha(.045)
	}
	return k.Color("background-secondary-hover")
}

func (k Kit) navStatusColor(t StatusTone) ui.Color {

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

// SidebarNavEntry 画一条导航条目（图标/色点/状态点、标签、计数、快捷键提示），点击选中。
// 在 SidebarNav 内使用；单独使用时由调用方读 NavState。
func (k Kit) SidebarNavEntry(c *ui.Context, st *NavState, item SidebarNavItem) ui.Element {
	lk := k.navLook()
	selected := st.Value == item.ID
	accLabel := item.Label
	if item.Count != "" {
		accLabel = item.Label + ", " + item.Count
	}
	row := ui.Row(c.Key(item.ID)).AlignItems(ui.Center).Gap(lk.gap).Padding(0, lk.padX).Height(lk.h).Shrink(0).
		Radius(lk.radius).Label(accLabel).Role(ui.RoleListItem).
		Focusable().FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(sidebarRowFocusRingOffset)
	row.AccessSelected(selected)
	hovered := row.Hovered()
	fg := k.Color("text-primary")
	if item.Muted && !selected {
		fg = k.Color("text-secondary")
	}
	iconColor := k.Color("foreground-icon-secondary")
	mute := k.Color("text-secondary")
	labelStyle := "body-2-regular"
	countStyle := "caption-1-regular"
	if selected {
		if item.Accent {
			if k.Dark {
				row.Background(k.Color("accent-500").Alpha(.14)).Border(1, k.Color("accent-400").Alpha(.35))
				fg = k.Color("accent-400")
				iconColor = k.Color("accent-400")
			} else {
				row.Background(k.Color("accent-50")).Border(1, k.Color("accent-200"))
				fg = k.Color("accent-600")
				iconColor = k.Color("accent-500")
			}
		} else {
			// Soft borderless tint in dark mode and elevated white pill in light mode
			// keep colored tag swatches legible while giving leading icons a restrained accent.
			row.Background(k.navSelectedFill())
			if !k.Dark {
				row.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			}
			if k.Dark {
				iconColor = k.Color("accent-400")
			} else {
				iconColor = k.Color("accent-600")
			}
		}
		labelStyle = "body-2-medium"
		countStyle = "caption-1-medium"
	} else if hovered {
		row.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
	}
	if item.Accent {
		row.Height(34)
	}
	row.Children(func() {
		switch {
		case item.Leading != nil:
			item.Leading()
		case item.Status != nil:
			box := ui.Row(c).Size(lk.icon, lk.icon).Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
			box.Children(func() {
				ui.Box(c).Size(7, 7).Radius(3.5).Background(k.navStatusColor(*item.Status))
			})
		case item.Swatch != "":
			box := ui.Row(c).Size(lk.icon, lk.icon).Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
			box.Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(k.SwatchColor(item.Swatch))
			})
		case item.Icon != "":
			icon := k.Icon(c.Key("icon"), item.Icon, lk.icon).TextColor(iconColor).Shrink(0)
			if item.IconLabel != "" {
				icon.AccessHidden(false).Role(ui.RoleImage).Label(item.IconLabel).Tooltip(item.IconLabel)
			}
		}
		k.native().Text(c, item.Label, labelStyle).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
		if item.Badge != "" {
			tone := item.BadgeTone
			if tone == StatusNeutral {
				tone = StatusCritical
			}
			bg := k.navStatusColor(tone)
			ui.Row(c.Key("badge")).MinWidth(18).Height(18).Padding(0, 5).Radius(9).
				Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Background(bg).Children(func() {
				ui.Text(c.Key("t"), item.Badge).FontSize(11).FontWeight(600).FontFeatures("tnum").
					TextColor(ui.RGB(255, 255, 255)).SingleLine()
			})
		} else if status := item.StatusIcon; status != nil {
			ink := k.navStatusColor(status.Tone)
			if status.Tone == StatusNeutral {
				ink = k.Color("foreground-icon-secondary")
			}
			ui.Row(c.Key("status-icon")).Size(lk.icon, 24).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
				Role(ui.RoleImage).Label(status.Label).Tooltip(status.Label).Children(func() {
				k.Icon(c, status.Icon, 12).TextColor(ink)
			})
		} else if item.Indicator != nil {
			ui.Box(c.Key("ind")).Size(7, 7).Radius(3.5).Shrink(0).Background(k.navStatusColor(*item.Indicator)).AccessHidden(true)
		}
		if item.Count != "" {
			k.native().Text(c, item.Count, countStyle).TextColor(mute).SingleLine().Shrink(0).AccessHidden(true)
		}
		if item.ShortcutHint != "" {
			k.native().Text(c, item.ShortcutHint, countStyle).TextColor(mute).SingleLine().Shrink(0).AccessHidden(true)
		}
	})
	if row.Clicked() {
		st.pick(item.ID)
	}
	return row
}

func (k Kit) navFont() float32 {

	return 14
}

// navOrder 列出可选条目 id（按显示顺序，跳过收起分区或使用独立 NavState 的分区）。
func navOrder(st *NavState, p SidebarNavProps) []string {
	var ids []string
	for _, s := range p.Sections {
		if s.State != nil && s.State != st {
			continue
		}
		if s.Collapse != nil && s.Collapse.Collapsed {
			continue
		}
		for _, it := range s.Items {
			ids = append(ids, it.ID)
		}
	}
	for _, it := range p.Footer {
		ids = append(ids, it.ID)
	}
	return ids
}

// SidebarNav renders single-selection navigation with keyboard-focusable rows.
func (k Kit) SidebarNav(c *ui.Context, st *NavState, p SidebarNavProps) ui.Element {
	st.changed, st.cmd, st.cmdSec = false, NavNoCommand, ""
	for _, s := range p.Sections {
		if s.State != nil && s.State != st {
			s.State.changed, s.State.cmd, s.State.cmdSec = false, NavNoCommand, ""
		}
	}
	if p.Compact {
		return k.SidebarNavCompact(c, st, p)
	}
	lk := k.navLook()
	// SplitView contributes 8 DIP on the leading edge; 4 DIP here yields a
	// symmetric 12-DIP margin against the 12-DIP trailing scrollbar lane.
	nav := ui.Column(c).Label(p.Label).Role(ui.RoleNavigation).MinHeight(0).Gap(0).Padding(4, 0, 4, 4)

	nav.Children(func() {
		// The native overlay indicator and its hit target need a content-free lane.
		// Keep it stable while idle so rows do not shift when scrolling starts.
		body := k.Scroll(c).Grow(1).MinHeight(0).Gap(14).Padding(0, 12, 0, 0)
		body.Children(func() {
			for _, s := range p.Sections {
				secState := st
				if s.State != nil {
					secState = s.State
				}
				k.navSection(c, secState, s, lk, p.Label)
			}
		})
		if p.Announcement != nil {
			slot := ui.Column(c.Key("announcement-slot")).Shrink(0).Padding(0, 12, 0, 0)
			slot.Children(func() {
				if res := p.Announcement(); res.Present {
					res.Margin(8, 0, 4, 0)
				}
			})
		}
		if p.FooterContent != nil {
			ui.Box(c.Key("footer-sep")).Height(1).Shrink(0).Background(k.Color("separator-border")).Margin(6, 12, 6, 0)
			ui.Column(c.Key("footer-content")).Shrink(0).Padding(0, 12, 4, 0).Children(p.FooterContent)
		}
		if len(p.Footer) > 0 {
			var foot ui.Element
			if p.FooterIcons {
				foot = ui.Row(c.Key("footer")).Margin(8, 12, 4, 0).Padding(4).Gap(4).Radius(12).
					Background(k.Color("background-primary-default")).Border(1, k.Color("border-button-default"))
			} else {
				ui.Box(c).Height(1).Shrink(0).Background(k.Color("separator-border")).Margin(6, 12, 6, 0)
				foot = ui.Column(c.Key("footer")).Gap(2).Padding(0, 12, 0, 0)
			}
			foot.Shrink(0).Children(func() {
				for _, it := range p.Footer {
					k.sidebarNavFooterButton(c, st, it, lk, p.FooterIcons)
				}
			})
		}
	})
	k.navKeys(nav, st, navOrder(st, p))
	return nav
}

func (k Kit) navKeys(nav ui.Element, st *NavState, order []string) {
	if len(order) == 0 {
		return
	}
	idx := -1
	for i, id := range order {
		if id == st.Value {
			idx = i
		}
	}
	switch {
	case nav.Shortcut(0, ui.KeyDown):
		st.pick(order[min(idx+1, len(order)-1)])
	case nav.Shortcut(0, ui.KeyUp):
		st.pick(order[max(idx-1, 0)])
	case nav.Shortcut(0, ui.KeyHome):
		st.pick(order[0])
	case nav.Shortcut(0, ui.KeyEnd):
		st.pick(order[len(order)-1])
	}
}

func (k Kit) sidebarNavFooterButton(c *ui.Context, st *NavState, item SidebarNavItem, lk navLook, iconOnly bool) {
	accLabel := item.Label
	if item.Badge != "" {
		accLabel = item.Label + ", " + item.Badge
	}
	btn := ui.ButtonBase(c.Key(item.ID)).AlignItems(ui.Center).Justify(ui.Start).Gap(lk.gap).Padding(0, lk.padX).Height(lk.h).Shrink(0).
		Radius(lk.radius).Label(accLabel).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(sidebarRowFocusRingOffset)
	iconSize := lk.icon
	iconColor := k.Color("foreground-icon-secondary")
	labelColor := k.Color("text-secondary")
	labelStyle := "body-2-regular"
	hoverFill := k.navHoverFill()
	if iconOnly {
		tip := accLabel
		if item.ShortcutHint != "" {
			tip += " (" + item.ShortcutHint + ")"
		}
		btn.Center().Height(36).Padding(0).Grow(1).Basis(0).MinWidth(0).Tooltip(tip).
			FocusRingOffset(sidebarRowFocusRingOffset)
		iconSize = 20
		iconColor = k.Color("text-secondary")
		hoverFill = k.Color("background-primary-hover")
	}
	switch {
	case iconOnly && (btn.Pressed() || (btn.Focused() && c.KeyDown(ui.KeySpace))):
		btn.Background(k.Color("accent-500").Alpha(.12))
		iconColor = k.Color("foreground-icon-primary")
	case item.Active && !iconOnly:
		labelColor = k.Color("text-primary")
		labelStyle = "body-2-medium"
		if k.Dark {
			iconColor = k.Color("accent-400")
		} else {
			iconColor = k.Color("accent-600")
		}
		if btn.Hovered() {
			btn.Background(hoverFill)
		}
	case btn.Hovered():
		btn.Background(hoverFill)
		iconColor = k.Color("foreground-icon-primary")
		labelColor = k.Color("text-primary")
	}
	btn.Children(func() {
		if item.Icon != "" {
			k.Icon(c.Key("icon"), item.Icon, iconSize).TextColor(iconColor).Shrink(0).AccessHidden(true)
		}
		if !iconOnly {
			k.native().Text(c, item.Label, labelStyle).TextColor(labelColor).SingleLine().Grow(1).MinWidth(0)
		}
		if item.Badge != "" {
			tone := item.BadgeTone
			if tone == StatusNeutral {
				tone = StatusCritical
			}
			bg := k.navStatusColor(tone)
			badge := ui.Row(c.Key("badge")).MinWidth(18).Height(18).Padding(0, 5).Radius(9).
				Center().Shrink(0).Background(bg).AccessHidden(true)
			if iconOnly {
				badge.Absolute().Top(2).Right(4).PassThrough()
			}
			badge.Children(func() {
				ui.Text(c.Key("t"), item.Badge).FontSize(11).FontWeight(600).FontFeatures("tnum").
					TextColor(ui.RGB(255, 255, 255)).SingleLine()
			})
		} else if item.Indicator != nil {
			ind := ui.Box(c.Key("ind")).Size(7, 7).Radius(3.5).Shrink(0).Background(k.navStatusColor(*item.Indicator)).AccessHidden(true)
			if iconOnly {
				ind.Absolute().Top(6).Right(6).PassThrough()
			}
		}
		if !iconOnly && item.ShortcutHint != "" {
			k.native().Text(c, item.ShortcutHint, "caption-1-regular").TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0).AccessHidden(true)
		}
	})
	if btn.Clicked() {
		st.pick(item.ID)
	}
}

func (k Kit) navSection(c *ui.Context, st *NavState, s SidebarNavSection, lk navLook, navLabel string) {
	sec := ui.Column(c.Key(s.ID)).Gap(2).Shrink(0)

	sec.Children(func() {
		if s.Separator {
			ui.Box(c.Key("sep")).Height(1).Shrink(0).Background(k.Color("separator-border")).Margin(2, lk.padX, 6, lk.padX)
		}
		collapsed := s.Collapse != nil && s.Collapse.Collapsed
		if s.Title != "" || s.Action != nil || s.Collapse != nil {
			// Inset the trailing edge by 4 DIP less so the centered 14-DIP glyph
			// inside a 24-DIP action button aligns visually with row counts.
			padRight := lk.padX
			if s.Action != nil || s.Collapse != nil {
				padRight = lk.padX - 4
			}
			head := ui.Row(c).AlignItems(ui.Center).Height(24).Padding(0, padRight, 0, lk.padX).Gap(4)

			head.Children(func() {
				k.native().Text(c, s.Title, "caption-2-semibold").TextColor(k.Color("text-tertiary")).SingleLine().Grow(1).Role(ui.RoleHeading).Level(2)
				if s.Count != "" {
					ui.Text(c.Key("count"), s.Count).FontSize(11).FontWeight(500).FontFeatures("tnum").
						TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0).AccessHidden(true)
				}
				if s.Collapse != nil {
					ic := IconChevronDown
					if collapsed {
						ic = IconChevronRight
					}
					b := k.navSectionAction(c.Key("collapse"), s.Collapse.Label, ic)
					if b.Clicked() {
						st.cmd, st.cmdSec = NavToggleCollapse, s.ID
					}
				}
				if s.Action != nil {
					b := k.navSectionAction(c.Key("action"), s.Action.Label, s.Action.Icon)
					if b.Clicked() {
						st.cmd, st.cmdSec = NavSectionAction, s.ID
					}
				}
			})
		}
		if collapsed {
			return
		}
		if len(s.Items) > 0 {
			listLabel := s.Title
			if listLabel == "" {
				listLabel = navLabel
			}
			ui.Column(c.Key("items")).Gap(2).Role(ui.RoleList).Label(listLabel).Children(func() {
				for _, it := range s.Items {
					k.SidebarNavEntry(c, st, it)
				}
			})
		}
		if len(s.Items) == 0 && s.Placeholder != nil {
			ph := ui.Column(c).Gap(6).Padding(4, lk.padX)
			ph.Children(func() {
				if s.Placeholder.Text != "" {
					k.Text(c, s.Placeholder.Text, TextProps{Tone: ToneSecondary, Role: RoleCaption})
				}
				if a := s.Placeholder.Action; a != nil {
					if k.Button(c.Key("ph"), a.Label, ButtonProps{Variant: Subtle, Size: SizeSmall, Icon: a.Icon}).Clicked() {
						st.cmd, st.cmdSec = NavPlaceholderAct, s.ID
					}
				}
			})
		}
		if s.More != nil {
			more := ui.ButtonBase(c.Key("more")).Label(s.More.Label).Height(26).Shrink(0).Justify(ui.Start).AlignItems(ui.Center).
				Gap(4).Padding(0, lk.padX, 0, lk.padX+lk.icon+lk.gap).Radius(lk.radius).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(sidebarRowFocusRingOffset)
			textColor := k.Color("text-tertiary")
			if more.Hovered() {
				more.Background(k.navHoverFill())
				textColor = k.Color("text-secondary")
			}
			more.Children(func() {
				k.native().Text(c, s.More.Label, "caption-1-medium").TextColor(textColor).SingleLine()
				k.Icon(c.Key("chev"), IconChevronRight, 12).TextColor(textColor).Shrink(0).AccessHidden(true)
			})
			if more.Clicked() {
				st.cmd, st.cmdSec = NavMore, s.ID
			}
		}
	})
}

// navSectionAction is a quiet inline section command, not a page CTA.
func (k Kit) navSectionAction(c *ui.Context, label string, icon IconName) ui.Element {
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Size(24, 24).Radius(6).Justify(ui.Center).AlignItems(ui.Center).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	iconColor := k.Color("foreground-icon-secondary")
	if b.Hovered() {
		b.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
	}
	b.Children(func() { k.Icon(c, icon, 14).TextColor(iconColor).AccessHidden(true) })
	return b
}
