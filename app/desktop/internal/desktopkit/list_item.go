package desktopkit

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type ItemListItem struct {
	ID       string
	Title    string
	Subtitle string
	// Monospace 以等宽字体显示标题。
	Monospace bool
	// Leading 是行首视觉（类型徽标/缩略图），Trailing 是行尾内容（标签/置顶标记）。
	// 在行内构建（用同一个 *ui.Context）。
	Leading  func()
	Trailing func()
	// Highlight 是标题里要标出的搜索词（系统查找高亮）。
	Highlight []string

	// CardRow enables the L1 + S-A modern floating-selection list row layout.
	CardRow       bool
	Excerpt       string
	ExcerptKind   ContentKind
	Time          string
	Meta          string
	SourceIcon    ui.ImageSource // sync source, rendered next to Meta
	SourceAppName string
	SourceAppIcon ui.ImageSource
	Kind          ContentKind
	KindLabel     string
	Pinned        bool
	Tags          []GridTag
	Image         ui.ImageSource
	ColorSwatch   *s.Color
	VideoBadge    string // optional container label (e.g. "MP4") for Lite video preview tile
	ImageDrawOver func(*ui.Painter, ui.Rect)
	// ImageLoading reserves the 34x34 thumbnail slot with a shimmer placeholder while
	// an image thumbnail is still decoding.
	ImageLoading bool
	OnCopy       func()
	CopyLabel    string
}

type ItemListProps struct {
	Label       string
	Items       []ItemListItem
	MultiSelect bool
	OnEvent     func()
	// Menu 为选区的右键菜单（nil 无菜单）；选中的条目由 st.MenuChosen 读出。
	Menu func(ids []string) []MenuEntry
}

// ItemList 是带 listbox 语义的可选列表。返回的元素可继续设尺寸（如 .Grow(1)）。
func (k Kit) ItemList(st *ListState, p ItemListProps) ui.Element {
	ids := make([]string, len(p.Items))
	for i, it := range p.Items {
		ids[i] = it.ID
	}
	return k.runList(st, listRun{
		label: p.Label, ids: ids, multi: p.MultiSelect, menu: p.Menu, onEvent: p.OnEvent,
		text: func(i int) string { return p.Items[i].Title },
		row: func(r ui.ListRow, i int) {
			it := p.Items[i]
			sp := listRowSpec{title: it.Title, subtitle: it.Subtitle, mono: it.Monospace, highlight: it.Highlight,
				leading: it.Leading, trailing: it.Trailing, first: i == 0}
			if p.MultiSelect {
				sp.check = r.Selected
			}
			k.listRow(r, sp).OnHover(func(in bool) { st.trackHover(it.ID, in) })

		},
	})
}

// listRun 描述一次列表构建。
type listRun struct {
	label    string
	ids      []string // 行 -> 条目 id；"" 表示分组头/占位
	header   func(int) bool
	multi    bool
	cardMode bool
	menu     func(ids []string) []MenuEntry
	onEvent  func()
	text     func(i int) string
	row      func(r ui.ListRow, i int)
	// loaded 是真实行的区间 [lo,hi)；hi>lo 时，键盘选到区间外的占位行会被撤销并转成 MoveRequest。
	loaded [2]int
	// abs 把行号映射为窗口化列表的绝对条目序号（nil 则不报告 VisibleRange）。
	abs func(row int) int
}

type virtualListRow struct {
	key, id, label string
	index          int
	header         bool
}

func (k Kit) runList(st *ListState, r listRun) ui.Element {
	st.begin()
	st.gridLayout = false
	st.bind(r.ids)
	rows := make([]virtualListRow, len(r.ids))
	for i, id := range r.ids {
		key := id
		if key == "" {
			key = "\x00row" + strconv.Itoa(i)
		}
		rows[i] = virtualListRow{key: key, id: id, index: i, header: r.header != nil && r.header(i), label: r.text(i)}
	}
	list := ui.List(rows, func(row virtualListRow) string { return row.key }, func(row virtualListRow, lr ui.ListRow) {
		if row.id != "" && row.id == st.pendingAnchor {
			st.anchorElement = lr.Element()
		}
		r.row(lr, row.index)
	}).RowLabel(func(row virtualListRow) string { return row.label }).
		Header(func(row virtualListRow) bool { return row.header }).Select(st.cursor).MenuKeepsSelection()
	if r.multi {
		list.SelectMany(st.sel)
	}
	lk := k.listLook()
	selection, hover := k.selectionFill(), k.listHoverFill()
	if r.cardMode {
		selection, hover = s.Transparent, s.Transparent
	}
	list.SelectionColor(selection).SelectionTextColor(k.Color("text-primary")).
		RowStyle(s.Of(s.Radius(lk.radius), s.Hover(s.Background(hover))))
	list.OnActivate(func(row virtualListRow) {
		if row.id == "" {
			return
		}
		st.begin()
		st.activated, st.activatedB = row.id, true
		st.notify()
	})
	e := k.scrollingIndicatorWithState(list.Element, st.scroll).Label(r.label)
	st.observeList(e, list.ScrollTo, list.ScrollBy, list.Visible, r.onEvent, func() {
		st.visible(len(rows), r.loaded, r.abs)
	})
	// mygo keeps its Shift pivot on the mounted list. Use native range
	// selection once a gesture has established that pivot on this mount.
	var mountedAnchor string
	e.OnChange(func() {
		st.begin()
		key := st.cursor.Peek()
		st.cur = st.selectionRow([]string{key})
		switch {
		case r.multi && r.header != nil && ui.Current().Modifiers() == ui.Shift:
			if mountedAnchor != st.rangeAnchor {
				st.selectRange(st.cur)
			}
		case r.multi && r.header != nil:
			mountedAnchor, st.rangeAnchor = key, key
		case !r.multi && st.cur >= 0:
			st.sel.Replace(key)
		case !r.multi:
			st.sel.Clear()
		}
		if r.header != nil || r.loaded[1] > r.loaded[0] {
			st.scrubPlaceholders(r.loaded[0], r.loaded[1])
		}
		st.selectionChanged()
		st.notify()
	})
	st.bindDelete(e)
	k.listContextMenu(e, st, r.menu, func() string { return st.hoverID })
	return e
}
