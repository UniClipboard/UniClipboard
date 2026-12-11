package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type SourceListItem struct {
	ID       string
	Title    string
	Subtitle string
	// SubtitleTone 给副标题着色（如信任问题）；nil 用次要色。
	SubtitleTone *StatusTone
	Icon         IconName
	// Status 非 nil 时在图标上画状态点。
	Status *StatusTone
	// Dimmed 画淡（如离线设备）；Pending 表示还不是对象（待接受的邀请），图标描边。
	Dimmed  bool
	Pending bool
}

// SourceListAction 是分区标题上的图标按钮（如刷新）。
type SourceListAction struct {
	Label    string
	Icon     IconName
	Busy     bool
	Disabled bool
}

type SourceListSection struct {
	ID    string
	Title string
	Items []SourceListItem
	// Action 是标题命令，Placeholder 是没有条目时的按钮标签（如 "Invite Device"）。
	Action      *SourceListAction
	Placeholder string
	Extra       func()
}

type SourceListProps struct {
	Label        string
	Sections     []SourceListSection
	ReadSections func() []SourceListSection
	OnEvent      func()
	// Header 画在分区上方（如连接提示），Footer 是固定在底部的状态文字。
	Header func()
	Footer string
}

// SourceCommandKind 区分 SourceState.Command 报告的命令。
type SourceCommandKind int

const (
	SourceNoCommand SourceCommandKind = iota
	SourceSectionAction
	SourcePlaceholder
)

// SourceState 是管理视图对象列表的持久状态。
type SourceState struct {
	Value     string
	selection *ui.Signal[string]

	changed   bool
	activated bool
	cmd       SourceCommandKind
	cmdSec    string
}

// Changed reports whether the most recent user event selected a different row.
func (st *SourceState) Changed() bool { return st.changed }

// Activated reports a click on a row, including an already selected row.
func (st *SourceState) Activated() bool { return st.activated }

func (st *SourceState) Command() (SourceCommandKind, string) { return st.cmd, st.cmdSec }

func (st *SourceState) SetValue(id string) {
	st.Value = id
	if st.selection != nil {
		st.selection.Set(id)
	}
}

func (st *SourceState) current() string {
	if st.selection == nil {
		st.selection = ui.NewSignal(st.Value)
	}
	return st.selection.Get()
}

func (st *SourceState) pick(id string, activated bool, onEvent func()) {
	st.cmd, st.cmdSec = SourceNoCommand, ""
	st.changed, st.activated = st.Value != id, activated
	st.SetValue(id)
	if (st.changed || activated) && onEvent != nil {
		onEvent()
	}
}

func (st *SourceState) dispatch(kind SourceCommandKind, section string, onEvent func()) {
	st.changed, st.activated, st.cmd, st.cmdSec = false, false, kind, section
	if onEvent != nil {
		onEvent()
	}
}

// SourceList renders a single-selection list with keyboard navigation across sections.
func (k Kit) SourceList(st *SourceState, p SourceListProps) ui.Element {
	lk := k.sourceListLook()
	shell := ui.Column().Style(s.Gap(8), s.Padding(8, 8, 10))
	shell.Children(func() {
		if p.Header != nil {
			p.Header()
		}
		list := k.Scroll().Key("list").Label(p.Label).Role(ui.RoleList).Focusable().Style(s.Grow(1), s.MinHeight(0), s.Gap(10))
		list.Children(func() {
			render := func(sec SourceListSection) { k.sourceSection(st, sec, lk, p.OnEvent) }
			if p.ReadSections != nil {
				ui.For(p.ReadSections, func(sec SourceListSection) string { return sec.ID }, render)
			} else {
				for _, sec := range p.Sections {
					render(sec)
				}
			}
		})
		list.OnKey(func(event ui.KeyEvent) bool {
			sections := p.Sections
			if p.ReadSections != nil {
				sections = p.ReadSections()
			}
			var order []string
			for _, sec := range sections {
				for _, item := range sec.Items {
					order = append(order, item.ID)
				}
			}
			id, handled := navChoice(st.Value, order, event)
			if handled {
				st.pick(id, false, p.OnEvent)
			}
			return handled
		})
		if p.Footer != "" {
			k.Text(p.Footer, TextProps{Tone: ToneSecondary, Role: RoleCaption}).Style(s.Padding(0, lk.padX))
		}
	})
	return shell
}

func (k Kit) sourceSection(st *SourceState, sec SourceListSection, lk navLook, onEvent func()) {
	ui.Column().Key(sec.ID).Style(s.Gap(2), s.NoShrink(true)).Children(func() {
		if sec.Title != "" || sec.Action != nil {
			ui.Row().Key("head").Style(s.Align(s.Center), s.Padding(0, lk.padX), s.Gap(4)).Children(func() {
				ui.Text(sec.Title).Style(s.FontSize(lk.heading), s.FontWeight(600), s.TextColor(k.Color("text-secondary")),
					s.SingleLine(true), s.Grow(1))
				if a := sec.Action; a != nil {
					k.Button("", ButtonProps{Variant: Subtle, Size: SizeSmall, Icon: a.Icon, Label: a.Label, Disabled: a.Disabled, Busy: a.Busy}).
						Key("action").OnClick(func() { st.dispatch(SourceSectionAction, sec.ID, onEvent) })
				}
			})
		}
		for _, it := range sec.Items {
			k.sourceRow(st, it, lk, onEvent)
		}
		if len(sec.Items) == 0 && sec.Placeholder != "" {
			k.Button(sec.Placeholder, ButtonProps{Variant: Subtle}).Key("placeholder").
				OnClick(func() { st.dispatch(SourcePlaceholder, sec.ID, onEvent) })
		}
		if sec.Extra != nil {
			sec.Extra()
		}
	})
}

func (k Kit) sourceRow(st *SourceState, it SourceListItem, lk navLook, onEvent func()) {
	selected := func() bool { return st.current() == it.ID }
	fill := k.navSelectedFill()
	row := ui.ButtonBase().Key(it.ID).Label(it.Title).Role(ui.RoleListItem).TabStop(false).AccessSelected(selected).
		Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(10), s.Padding(6, lk.padX), s.MinHeight(44), s.NoShrink(true), s.Radius(lk.radius),
			s.Hover(s.Background(k.navHoverFill())), s.Dynamic(func() s.Attr {
				if selected() {
					return s.Of(s.Background(fill), s.Hover(s.Background(fill)))
				}
				return s.Attr{}
			}))
	if it.Dimmed {
		row.Style(s.Opacity(.55))
	}
	row.Children(func() {
		tile := ui.Row().Key("tile").Style(s.Width(32), s.Height(32), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Radius(8))
		if it.Pending {
			tile.Style(s.BorderWidth(1), s.BorderColor(k.Color("text-secondary")))
		} else {
			tile.Style(s.Background(k.Color("background-secondary-default")))
		}
		tile.Children(func() { k.Icon(it.Icon, 18).Style(s.TextColor(k.Color("text-primary"))) })
		if it.Status != nil {
			fill, ink := k.surfaceSolid(), k.navStatusColor(*it.Status)
			tile.DrawOver(func(p *ui.Painter, rc ui.Rect) {
				cx, cy := rc.X+rc.W-4, rc.Y+rc.H-4
				p.Fill(ui.Rect{X: cx - 6, Y: cy - 6, W: 12, H: 12}, fill, 6)
				p.Fill(ui.Rect{X: cx - 4, Y: cy - 4, W: 8, H: 8}, ink, 4)
			})
		}
		ui.Column().Key("label").Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(it.Title).Style(s.FontSize(k.navFont()), s.TextColor(k.Color("text-primary")), s.SingleLine(true))
			if it.Subtitle != "" {
				subtitle := k.Color("text-secondary")
				if it.SubtitleTone != nil {
					subtitle = k.navStatusColor(*it.SubtitleTone)
				}
				ui.Text(it.Subtitle).Style(s.FontSize(lk.heading+.5), s.TextColor(subtitle), s.SingleLine(true))
			}
		})
	})
	row.OnClick(func() { st.pick(it.ID, true, onEvent) })
}

func (k Kit) sourceListLook() navLook {
	return navLook{h: 38, radius: 6, padX: 10, gap: 10, icon: 16, heading: 12}
}
