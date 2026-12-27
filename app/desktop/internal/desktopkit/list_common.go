package desktopkit

import (
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ListState 是一个列表实例的持久状态（放在应用/视图状态里，每个列表一个，不要共用）。
// 选中集合按条目 id 保存。OnEvent 回调可以通过访问器读取本次交互结果。
type ListState struct {
	tableWidth        float32
	tableColumnWidths map[string]float32
	tableLayout       *ui.Signal[ui.TableLayout]
	scrollRow         func(int, style.Alignment)
	visibleRows       func() (int, int)
	mountRevision     uint64
	scroll            *ui.ScrollState
	cursor            *ui.Signal[string]
	onEvent           func()
	gridLayout        bool
	grid              gridSel
	sel               *ui.Set[string]
	rangeAnchor       string
	cur               int // 键盘移动的起点行

	ids   []string       // 当前帧 行号 -> 条目 id（分组头/占位行为 ""）
	rowOf map[string]int // id -> 行号
	// Resolve explicit selections again when the next frame builds its row index.
	pendingSelection []string

	// 本次交互事件。
	changed    bool
	prevSel    string
	clicked    string
	clickedB   bool
	activated  string
	activatedB bool
	deleted    []string
	deletedB   bool
	menuPick   string
	menuIDs    []string
	menuB      bool
	hoverID    string
	menuOpen   *ui.Signal[bool]
	endReached bool
	endWas     bool
	first      int // 可见区间（绝对序号，含 viewport.Offset）
	last       int
	nav        ListNav
	move       ListNav
	started    bool

	// 窗口化列表（HistoryWindowViewport）的命令版本，用于边沿触发。
	vpTop    int
	vpReset  string
	vpReveal string

	// 待生效的滚动命令：在下一帧列表/网格构建完当前帧的行索引后执行，避免使用上一帧的旧 rowOf。
	pendingScrollID string
	scrollIssued    uint64
	pendingAnchor   string
	anchorIssued    uint64
	anchorAdjusted  uint64
	anchorElement   ui.Element
}

// ListNav 是窗口化列表请求的翻页方向（HistoryWindowViewport.onNavigate）。
type ListNav int

const (
	NavNone  ListNav = iota
	NavNewer         // 向前（更新的结果）
	NavOlder         // 向后（更旧的结果）
)

// Selection 返回选中的条目 id（按列表顺序；未加载的选中项排在最后）。
func (s *ListState) Selection() []string {
	s.init()
	var out []string
	seen := map[string]bool{}
	for _, id := range s.ids {
		if id != "" && s.sel.PeekHas(id) && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	var rest []string
	for _, id := range s.sel.PeekKeys() {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sortStrings(rest)
	return append(out, rest...)
}

// MenuOpen reports whether the list's context menu is currently open and
// subscribes the current reactive computation to open/close transitions.
func (s *ListState) MenuOpen() bool {
	s.init()
	return s.menuOpen.Get()
}

// Hovered returns the item under the pointer in the current layout.
func (s *ListState) Hovered(grid bool) string {
	if grid {
		return s.grid.hover
	}
	return s.hoverID
}

// Has 报告 id 是否被选中。
func (s *ListState) Has(id string) bool {
	s.init()
	return s.sel.Has(id)
}

// Select 以 ids 替换选中集合（最后一个已加载的条目成为键盘起点）。不计入 Changed。
func (s *ListState) Select(ids ...string) {
	s.init()
	s.sel.Replace(ids...)
	s.cur = s.selectionRow(ids)
	s.pendingSelection = append(s.pendingSelection[:0], ids...)
	s.prevSel = s.selKey()
	s.rangeAnchor = ""
	s.cursor.Set("")
	if len(ids) > 0 {
		s.rangeAnchor = ids[len(ids)-1]
		s.cursor.Set(s.rangeAnchor)
	}
}

// Keep the Shift anchor by ID across list remounts and row reordering.
// Group headers and unloaded rows have no selectable ID.
func (s *ListState) selectRange(to int) {
	if to < 0 || to >= len(s.ids) {
		return
	}
	from, ok := s.rowOf[s.rangeAnchor]
	if !ok {
		from = to
		s.rangeAnchor = s.ids[to]
	}
	lo, hi := min(from, to), max(from, to)
	s.sel.Clear()
	for _, id := range s.ids[lo : hi+1] {
		if id != "" {
			s.sel.Add(id)
		}
	}
}

func (s *ListState) selectionRow(ids []string) int {
	for _, id := range slices.Backward(ids) {
		if row, ok := s.rowOf[id]; ok {
			return row
		}
	}
	return -1
}

func (s *ListState) applyPendingSelection() bool {
	if len(s.pendingSelection) == 0 {
		return false
	}
	s.cur = s.selectionRow(s.pendingSelection)
	clear(s.pendingSelection)
	s.pendingSelection = s.pendingSelection[:0]
	return true
}

// Changed 报告本帧选中集合是否变化（点击、键盘）。
func (s *ListState) Changed() bool { return s.changed }

// Clicked 返回本次交互中被主点击的条目 id（即使该条目本已选中）。
func (s *ListState) Clicked() (string, bool) { return s.clicked, s.clickedB }

// Activated 返回本次交互中被激活（Enter 或双击）的条目 id。
func (s *ListState) Activated() (string, bool) { return s.activated, s.activatedB }

// DeleteRequested 返回本次按下平台删除键时的选中集合。
func (s *ListState) DeleteRequested() ([]string, bool) { return s.deleted, s.deletedB }

// MenuChosen 返回本次右键菜单选中的条目 id 与作用的选中集合。
func (s *ListState) MenuChosen() (id string, ids []string, ok bool) {
	return s.menuPick, s.menuIDs, s.menuB
}

// EndReached 在列表滚动到已加载行末尾附近时的第一帧为 true（用于加载更多）。
func (s *ListState) EndReached() bool { return s.endReached }

// VisibleRange 返回可见条目的绝对区间 [first,last]（窗口化列表含 Offset）。
func (s *ListState) VisibleRange() (first, last int) { return s.first, s.last }

// Navigate 返回窗口化列表请求的翻页方向（滚入占位区）。
func (s *ListState) Navigate() ListNav { return s.nav }

// MoveRequest 返回键盘选择越过已加载窗口边界时请求的方向。
func (s *ListState) MoveRequest() ListNav { return s.move }

// ScrollToTop 将列表/网格滚动到最顶部（包含首个分组头）。
func (s *ListState) ScrollToTop() {
	s.init()
	s.pendingScrollID, s.pendingAnchor = "", ""
	s.scroll.ScrollTo(0, 0)
}

// AnchorNextLayout restores an item to the top when the collection is
// rebuilt with new pages. Scrolling the old layout would use its old index.
func (s *ListState) AnchorNextLayout(id string) {
	s.pendingAnchor, s.anchorIssued, s.anchorAdjusted = id, 0, 0
	s.anchorElement = ui.Element{}
}

// ScrollTo 把条目 id 滚到可见（在列表/网格构建完当前帧的行索引后执行，同时支持列表和网格）。
func (s *ListState) ScrollTo(id string) {
	if id == "" {
		return
	}
	s.pendingScrollID, s.scrollIssued = id, 0
	s.applyPendingScroll()
}

func (s *ListState) rowForID(id string) (int, bool) {
	row, ok := s.rowOf[id]
	if ok && s.gridLayout {
		return s.grid.rowOf[row], true
	}
	return row, ok
}

// A data or selection change can replace the collection before a requested
// scroll is presented. Keep the request until the target reaches the viewport.
func (s *ListState) applyPendingScroll() {
	if s.scrollRow == nil || s.pendingScrollID == "" || s.scrollIssued == s.mountRevision {
		return
	}
	if row, ok := s.rowForID(s.pendingScrollID); ok {
		s.scrollIssued = s.mountRevision
		s.scrollRow(row, 0)
	}
}

func (s *ListState) selKey() string {
	ks := append([]string(nil), s.sel.PeekKeys()...)
	sortStrings(ks)
	return strings.Join(ks, "\x00")
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func (s *ListState) init() {
	if s.started {
		return
	}
	s.started = true
	s.cur = -1
	s.sel = ui.NewSet[string]()
	s.cursor = ui.NewSignal("")
	s.menuOpen = ui.NewSignal(false)
	s.scroll = ui.NewScrollState()
}

func (s *ListState) begin() {
	s.init()
	s.changed, s.clickedB, s.activatedB, s.deletedB, s.menuB = false, false, false, false, false
	s.clicked, s.activated, s.deleted, s.menuPick, s.menuIDs = "", "", nil, "", nil
	s.nav, s.move = NavNone, NavNone
	s.endReached = false
}

func (s *ListState) bind(ids []string) {
	s.init()
	s.ids = ids
	if s.rowOf == nil {
		s.rowOf = make(map[string]int, len(ids))
	} else {
		clear(s.rowOf)
	}
	for i, id := range ids {
		if id != "" {
			s.rowOf[id] = i
		}
	}
	s.applyPendingSelection()
}

func (s *ListState) selectionChanged() {
	if now := s.selKey(); now != s.prevSel {
		s.prevSel, s.changed = now, true
	}
}

func (s *ListState) notify() {
	if s.onEvent != nil {
		s.onEvent()
	}
}

func (s *ListState) trackHover(id string, in bool) {
	if in {
		s.hoverID = id
	} else if s.hoverID == id {
		s.hoverID = ""
	}
}

func (s *ListState) observeList(el ui.Element, scroll func(int, style.Alignment, ...ui.Animation), scrollBy func(float32) bool, visible func() (int, int), event, report func()) {
	s.mountRevision++
	mount := s.mountRevision
	s.scrollRow = func(index int, align style.Alignment) { scroll(index, align) }
	s.visibleRows, s.onEvent = visible, event
	ui.OnCleanup(func() {
		if mount != s.mountRevision {
			return
		}
		s.mountRevision++
		s.scrollRow, s.visibleRows, s.onEvent = nil, nil, nil
		s.anchorElement = ui.Element{}
		s.hoverID = ""
		s.menuOpen.Set(false)
	})
	size := el.Size()
	type viewport struct {
		size    ui.Size
		y, maxY float32
	}
	ui.Watch(func() viewport {
		return viewport{size.Get(), s.scroll.Y(), s.scroll.MaxY()}
	}, func(v, prev viewport) {
		if mount != s.mountRevision || v.size.Width <= 0 || v.size.Height <= 0 {
			return
		}
		if v.y != prev.y && s.menuOpen != nil && s.menuOpen.Peek() {
			s.menuOpen.Set(false)
		}
		first, last := visible()
		// A newly mounted virtual collection has no measured rows yet.
		// Replacing the history viewport with this range would evict pending
		// previews every time a completed preview updates the rows.
		if last <= first {
			return
		}
		if s.restoreListAnchor(el, mount, first, last, scrollBy) {
			return
		}
		if id := s.pendingScrollID; id != "" {
			if row, ok := s.rowForID(id); ok && row >= first && row < last {
				s.pendingScrollID = ""
			} else {
				s.applyPendingScroll()
			}
		}
		s.begin()
		report()
		s.notify()
	})

}

// restoreListAnchor reports whether scrolling must settle before the viewport is published.
func (s *ListState) restoreListAnchor(el ui.Element, mount uint64, first, last int, scrollBy func(float32) bool) bool {
	if s.pendingAnchor == "" {
		return false
	}
	index, found := s.rowForID(s.pendingAnchor)
	if found && index != first {
		if s.anchorIssued != mount {
			s.anchorIssued = mount
			s.scrollRow(index, style.Start)
			return true
		}
		// Start places the row below its sticky header. Restore the viewport
		// boundary used by the history pager.
		if s.anchorAdjusted != mount && index > first && index < last && s.anchorElement.Valid() {
			s.anchorAdjusted = mount
			offset := s.anchorElement.LayoutBounds().Y - el.LayoutBounds().Y
			if offset > 0 && scrollBy(offset+0.01) {
				return true
			}
		}
	}
	s.pendingAnchor = ""
	s.anchorElement = ui.Element{}
	return false
}

func (s *ListState) bindDelete(e ui.Element) {
	request := func() {
		s.begin()
		if ids := s.Selection(); len(ids) > 0 {
			s.deleted, s.deletedB = ids, true
			s.notify()
		}
	}
	e.OnShortcut(0, ui.KeyDelete, request)
	if runtime.GOOS == "darwin" {
		e.OnShortcut(0, ui.KeyBackspace, request)
	}
}

type listLook struct {
	rowH       float32 // 行高（最小）
	padX       float32
	gap        float32
	radius     float32
	rowGap     float32 // 行间距
	titleSize  float32
	metaSize   float32
	headerH    float32
	cellPadX   float32 // 分组列表里行外侧的左右留白
	separators bool    // 行间 1px 分隔线（Adwaita）
	pill       bool    // 选中行首的 3x16 强调条（Windows）
}

func (k Kit) listLook() listLook {
	{
	}

	return listLook{rowH: 60, padX: 12, gap: 12, radius: 0, titleSize: 14, metaSize: 12.5, headerH: 34, separators: true}
}

func (k Kit) selectionFill() style.Color {
	return k.Color("background-tertiary-default")
}

func (k Kit) listHoverFill() style.Color {
	{
	}

	return k.Color("background-secondary-hover")
}

// surfaceSolid 是需要不透明时（粘性分组头）用的内容底色。
func (k Kit) surfaceSolid() style.Color {
	return k.workspaceCanvas()
}

// highlightRuns 把 title 按 terms（不区分大小写）切成 [文本, 是否命中] 片段。
func highlightRuns(title string, terms []string) (runs []string, hit []bool) {
	raw := []rune(title)
	low := []rune(strings.ToLower(title))
	mark := make([]bool, len(raw))
	found := false
	for _, term := range terms {
		needle := []rune(strings.ToLower(term))
		if len(needle) == 0 {
			continue
		}
		for at := 0; at+len(needle) <= len(low); at++ {
			if string(low[at:at+len(needle)]) == string(needle) {
				for j := at; j < at+len(needle); j++ {
					mark[j] = true
				}
				found = true
			}
		}
	}
	if !found {
		return []string{title}, []bool{false}
	}
	start := 0
	for i := 1; i <= len(raw); i++ {
		if i == len(raw) || mark[i] != mark[start] {
			runs = append(runs, string(raw[start:i]))
			hit = append(hit, mark[start])
			start = i
		}
	}
	return
}

// rowTitle 画标题（可高亮命中词，可等宽），一行省略。
func (k Kit) rowTitle(title string, mono bool, terms []string, col style.Color, size float32) {
	k.rowTitleWeighted(title, mono, terms, col, size, 0)
}

func (k Kit) rowTitleWeighted(title string, mono bool, terms []string, col style.Color, size float32, weight int) {
	k.HighlightedText(title, terms, HighlightTextProps{
		FontSize:   size,
		FontWeight: weight,
		TextColor:  col,
		Monospace:  mono,
		SingleLine: true,
	})
}

// l1ListRow renders the L1 + S-A floating-selection card row: rounded 10-DIP inset row
// with soft blue tint + accent border when selected, 28x28 Source App icon with 13x13
// bottom-right kind corner badge (or 32x32 image thumbnail), 2.5-line rich text hierarchy,
// user colored tag pills, and hover quick copy.
func (k Kit) l1ListRow(r ui.ListRow, it ItemListItem, state *ListState) ui.Element {
	row := ui.Row().Style(style.Align(style.Start), style.Gap(10), style.Padding(9, 11),
		style.Margin(0, 6, 3, 8), style.Radius(10), style.Grow(1), style.BorderWidth(1.25))
	hover := ui.NewSignal(false)
	row.OnHover(func(in bool) {
		hover.Set(in)
		state.trackHover(it.ID, in)
	})
	hovered := func() bool { return hover.Get() && !state.menuOpen.Get() }
	showCopy := hovered
	if it.OnCopy != nil {
		ready := ui.NewSignal(false)
		c := ui.Current()
		ui.Watch(hovered, func(in, _ bool) {
			if !in {
				ready.Set(false)
				return
			}
			// The watch owns the one-shot timer. Exit, menu open and row
			// disposal all cancel it without polling idle rows.
			ui.OnCleanup(c.After(quickCopyDwell, func() { ready.Set(true) }))
		})
		showCopy = func() bool { return ready.Get() && hovered() }
	}
	hoverFill := k.Color("background-secondary-default")
	bgAlpha, borderAlpha := float32(.09), float32(.48)
	if k.Dark {
		hoverFill, bgAlpha, borderAlpha = k.Color("background-primary-default"), .15, .62
	}
	selection := k.Color("accent-500").Alpha(bgAlpha)
	row.Style(style.Background(func() style.Color {
		switch {
		case r.Selected():
			return selection
		case hovered():
			return hoverFill
		default:
			return style.Transparent
		}
	}), style.BorderColor(func() style.Color {
		if r.Selected() {
			return k.Color("accent-500").Alpha(borderAlpha)
		}
		return style.Transparent
	}))
	badgeRing := func() style.Color {
		if r.Selected() {
			return selection.Over(k.surfaceSolid())
		}
		if hovered() {
			return hoverFill
		}
		return k.surfaceSolid()
	}

	row.Children(func() {
		// Leading provenance / media tile.
		k.renderListRowLeading(it, badgeRing)

		// Main 2.5-line stack: Title + Time (fixed 20-DIP top row so hover never shifts layout),
		// optional Excerpt, Meta + User Tags.
		ui.Column().Key("col").Style(style.Gap(2.5), style.Grow(1), style.MinWidth(0), style.Shrink(1)).Children(func() {
			ui.Row().Key("top").Style(style.Height(20), style.Align(style.Center), style.Gap(6), style.MinWidth(0)).Children(func() { k.renderListRowHeading(it, showCopy) })

			if it.Excerpt != "" {
				k.HighlightedText(it.Excerpt, it.Highlight, HighlightTextProps{
					FontSize:   11.8,
					TextColor:  k.Color("text-secondary"),
					Monospace:  it.ExcerptKind == KindCode,
					SingleLine: true,
				})
			}

			meta := it.Meta
			if meta == "" {
				meta = it.Subtitle
			}
			if meta != "" || len(it.Tags) > 0 {
				ui.Row().Key("bot").Style(style.Align(style.Center), style.Gap(6), style.MinWidth(0), style.Margin(1, 0, 0, 0)).Children(func() { k.renderListRowMetadata(meta, it) })
			}
		})
		// Float quick-copy over the top-right slot so hovering causes zero vertical or horizontal jitter.
		if it.OnCopy != nil {
			ui.Show(showCopy, func() {
				lbl := it.CopyLabel
				if lbl == "" {
					lbl = "Copy"
				}
				btn := ui.ButtonBase().Key("quick-copy").Style(ui.LiveOpacity(enterProgress(motionReveal)), style.Position(style.Absolute), style.Top(9), style.Right(11), style.ZIndex(2), style.Height(20), style.Padding(0, 6.5, 0, 6.5), style.Radius(5.5), style.Gap(3.5), style.Align(style.Center), style.NoShrink(true), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).TabStop(false).Label(lbl)

				copyHover := ui.NewSignal(false)
				btn.OnHover(copyHover.Set)
				ink := func() style.Color {
					if copyHover.Get() {
						return k.Color("text-on-accent")
					}
					return k.Color("text-secondary")
				}
				btn.Style(style.Hover(style.Background(k.Color("accent-500")), style.BorderColor(k.Color("accent-500"))))
				btn.Children(func() {
					k.Icon(IconCopy, 10.5).Style(style.TextColor(ink))
					ui.Text(lbl).Style(style.FontSize(10.5), style.FontWeight(500), style.TextColor(ink), style.SingleLine(true))
				})
				btn.OnClick(it.OnCopy)
			})
		}
	})
	return row
}

func (k Kit) renderListRowLeading(it ItemListItem, badgeRing func() style.Color) {
	switch {
	case it.ColorSwatch != nil:
		ui.Box().Key("color-swatch").Style(style.Width(28), style.Height(28), style.Margin(2, 0, 0, 0), style.Radius(7), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Background(*it.ColorSwatch), style.NoShrink(true)).AccessHidden(true)
	case it.VideoBadge != "":
		bg, fg := k.TagTint("purple")
		badge := strings.ToUpper(strings.TrimSpace(it.VideoBadge))
		if len(badge) > 4 {
			badge = badge[:4]
		}
		ui.Column().Key("video-tile").Style(style.Width(34), style.Height(34), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Justify(style.Center), style.Align(style.Center), style.Gap(1), style.NoShrink(true)).AccessHidden(true).Children(func() {
			ui.Box().Key("play").Style(style.Width(10), style.Height(10)).Draw(func(pt *ui.Painter, r ui.Rect) {
				var path ui.Path
				path.MoveTo(r.X+2.5, r.Y+1.5)
				path.LineTo(r.X+8.5, r.Y+5)
				path.LineTo(r.X+2.5, r.Y+8.5)
				path.Close()
				pt.FillPath(&path, fg)
			})
			ui.Text(badge).Key("ext").Style(style.FontSize(7.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(fg), style.SingleLine(true))
		})
	case (it.Kind == KindImage || it.Kind == KindFile) && (it.Image != nil || it.ImageLoading):
		slot := ui.Box().Key("thumb-slot").Style(style.Width(34), style.Height(34), style.Radius(7), style.Overflow(style.Clip), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.NoShrink(true)).AccessHidden(true)
		slot.Children(func() {
			if it.Image == nil {
				k.ShimmerBox(0).Style(style.Width(style.Fill), style.Height(style.Fill))
				return
			}
			imgEl := imageElement(it.Image).Fit(ui.Cover).Key("thumb").Style(style.Width(style.Fill), style.Height(style.Fill))
			if it.ImageDrawOver != nil {
				imgEl.DrawOver(it.ImageDrawOver)
			}
			imgEl.Style(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{
				Opacity: true, Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true},
			}))
		})
	case it.SourceAppName != "":
		bg, fg := k.gridKindTint(it.Kind)
		ui.Box().Key("app-tile").Style(style.Width(28), style.Height(28), style.Margin(2, 0, 0, 0), style.NoShrink(true)).AccessHidden(true).Children(func() {
			if it.SourceAppIcon != nil {
				imageElement(it.SourceAppIcon).Fit(ui.Contain).Key("app-icon").Style(style.Width(28), style.Height(28), style.Radius(7))
			} else {
				ui.Box().Key("app-fallback").Style(style.Width(28), style.Height(28), style.Radius(7), style.Background(k.Color("background-secondary-default")), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					k.Icon(IconPackage, 14).Style(style.TextColor(k.Color("text-secondary")))
				})
			}
			ui.Box().Key("kind-corner").Style(style.Position(style.Absolute), style.Bottom(-2), style.Right(-2), style.Width(14), style.Height(14), style.Radius(4.5), style.Background(bg), style.BorderWidth(1.5), style.BorderColor(badgeRing), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				k.Icon(kindIcon(it.Kind), 8.5).Style(style.TextColor(fg))
			})
		})
	default:
		bg, fg := k.gridKindTint(it.Kind)
		ui.Box().Key("kind-tile").Style(style.Width(28), style.Height(28), style.Margin(2, 0, 0, 0), style.Radius(7), style.Background(bg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
			k.Icon(kindIcon(it.Kind), 14).Style(style.TextColor(fg))
		})
	}
}

func (k Kit) renderListRowHeading(it ItemListItem, hovered func() bool) {
	ui.Box().Key("title-wrap").Style(style.Grow(1), style.MinWidth(0), style.Shrink(1)).Children(func() {
		k.rowTitleWeighted(it.Title, it.Monospace, it.Highlight, k.Color("text-primary"), 13, 600)
	})
	trail := ui.Row().Key("trail").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true))
	if it.OnCopy != nil {
		trail.Style(style.Opacity(func() float32 {
			if hovered() {
				return 0
			}
			return 1
		}))
	}
	trail.Children(func() {
		if it.Pinned {
			k.Icon(IconPin, 11).Style(style.TextColor(k.Color("status-orange-text")))
		}
		if it.Time != "" {
			ui.Text(it.Time).Key("time").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		}
	})
}

func (k Kit) renderListRowMetadata(meta string, it ItemListItem) {
	if meta != "" {
		if it.SourceIcon != nil {
			imageElement(it.SourceIcon).Fit(ui.Contain).Key("source-icon").Style(style.Width(14), style.Height(14), style.NoShrink(true)).AccessHidden(true)
		}
		ui.Text(meta).Key("meta").Style(style.FontSize(10.8), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
	} else {
		ui.Spacer()
	}
	if len(it.Tags) > 0 {
		ui.Row().Key("tags").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			limit := min(2, len(it.Tags))
			tagBg := k.Color("background-tertiary-default")
			if k.Dark {
				tagBg = k.Color("text-primary").Alpha(.08)
			}
			for idx := range limit {
				tag := it.Tags[idx]
				ui.Row().Key(idx).Style(style.Height(17), style.Padding(0, 5.5, 0, 5.5), style.Radius(8.5), style.Gap(3.5), style.Align(style.Center), style.Background(tagBg)).Children(func() {
					ui.Box().Key("dot").Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(k.SwatchColor(tag.Color)), style.NoShrink(true)).AccessHidden(true)
					ui.Text(tag.Label).Key("lbl").Style(style.FontSize(10), style.FontWeight(500), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
				})
			}
		})
	}
}

type listRowSpec struct {
	title, subtitle string
	mono            bool
	highlight       []string
	leading         func()
	trailing        func()
	check           func() bool // 勾选框（multiSelect）：非 nil 时显示
	first           bool
}

func (k Kit) listRow(r ui.ListRow, sp listRowSpec) ui.Element {
	lk := k.listLook()
	titleCol, metaCol := k.Color("text-primary"), k.Color("text-secondary")
	row := ui.Row().Style(style.Align(style.Center), style.Gap(lk.gap), style.Padding(0, lk.padX), style.MinHeight(lk.rowH), style.Grow(1))
	row.Style(style.Radius(lk.radius))
	row.DrawOver(func(p *ui.Painter, rc ui.Rect) {
		if lk.pill && r.Selected() && sp.check == nil {
			p.Fill(ui.Rect{X: rc.X, Y: rc.Y + rc.H/2 - 8, W: 3, H: 16}, k.Color("accent-500"), 1.5)
		}
		if lk.separators && !sp.first {
			p.Fill(ui.Rect{X: rc.X, Y: rc.Y, W: rc.W, H: 1}, k.Color("separator-border"), 0)
		}
	})
	row.Children(func() {
		if sp.check != nil {
			ui.Dynamic(func() { k.rowCheck(sp.check(), r.Selected()) })
		}
		if sp.leading != nil {
			sp.leading()
		}
		col := ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0), style.Shrink(1))
		col.Children(func() {
			k.rowTitle(sp.title, sp.mono, sp.highlight, titleCol, lk.titleSize)
			if sp.subtitle != "" {
				ui.Text(sp.subtitle).Style(style.FontSize(lk.metaSize), style.TextColor(metaCol), style.SingleLine(true))
			}
		})
		if sp.trailing != nil {
			t := ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true))
			t.Children(sp.trailing)
		}
	})
	return row
}

func (k Kit) rowCheck(on, selected bool) {
	b := ui.Box().Style(style.Width(20), style.Height(20), style.NoShrink(true), style.Radius(float32(8)))
	{
		b.Style(style.Radius(4))
	}
	if on || selected {
		fill := k.Color("accent-500")

		b.Style(style.Background(fill))
		fg := k.Color("text-on-accent")
		b.Draw(func(p *ui.Painter, r ui.Rect) {
			path := (&ui.Path{}).MoveTo(r.X+5, r.Y+10.5).LineTo(r.X+8.5, r.Y+14).LineTo(r.X+15, r.Y+6.5)
			p.StrokePath(path, 1.8, fg)
		})
		return
	}
	b.Style(style.BorderWidth(1), style.BorderColor(k.Color("text-secondary"))).Style(style.Background(k.surfaceSolid()))
}

// menuFromEntries 把 MenuEntry 填进 mygo 菜单；选中的条目 id 写入 *chosen。
func (k Kit) menuFromEntries(m *ui.Menu, items []MenuEntry, choose func(string)) {
	for _, e := range items {
		if e.Separator {
			m.Separator()
			continue
		}
		if len(e.Children) > 0 {
			m.Submenu(e.Label, func(sub *ui.Menu) { k.menuFromEntries(sub, e.Children, choose) }).Disabled(e.Disabled).Icon(k.menuEntryImage(e))
			continue
		}
		it := m.Item(e.Label).ID(e.ID).Disabled(e.Disabled).Icon(k.menuEntryImage(e))
		if e.Destructive {
			it.Danger()
		}
		if e.Checked {
			it.Checked(true)
		}
		if e.Count != "" {
			it.Trailing(e.Count)
		}
		it.OnClick(func() { choose(e.ID) })
	}
}

// AttachContextMenu opens a native context menu filled on request.
func (k Kit) AttachContextMenu(e ui.Element, items func() []MenuEntry, choose func(string)) {
	if items != nil && choose != nil {
		e.ContextMenu(func(m *ui.Menu) { k.menuFromEntries(m, items(), choose) })
	}
}

func (k Kit) listContextMenu(e ui.Element, s *ListState, items func(ids []string) []MenuEntry, hovered func() string) {
	if items == nil {
		return
	}
	// A fresh ui.ContextMenuBase starts with a zeroed anchor rect (0, 0).
	// Clear any stale open flag from a prior mount so rebuilding the list never
	// teleports the popup to the window origin.
	if s.menuOpen.Peek() {
		s.menuOpen.Set(false)
	}
	menu := ui.ContextMenuBase(e, s.menuOpen)
	menu.Popup(func(panel ui.Element) {
		id := hovered()
		ids := s.Selection()
		if id != "" && !s.sel.PeekHas(id) {
			ids = []string{id}
			ui.Current().After(0, func() {
				if s.menuOpen.Peek() {
					s.Select(id)
				}
			})
		}
		if len(ids) == 0 {
			menu.Close()
			return
		}
		k.popupSurface(panel)
		k.MenuEntries(menu, items(ids), func(chosen string) {
			s.begin()
			s.menuPick, s.menuIDs, s.menuB = chosen, ids, true
			s.notify()
		})
	})
}

// scrubPlaceholders 撤销落在占位行（窗口外）的选择，并把它转成翻页请求。
func (s *ListState) scrubPlaceholders(lo, hi int) {
	var drop []string
	for _, id := range s.sel.PeekKeys() {
		if len(id) > 0 && id[0] == 0 {
			drop = append(drop, id)
		}
	}
	for _, id := range drop {
		s.sel.Delete(id)
	}
	if hi > lo && s.cur >= 0 && (s.cur < lo || s.cur >= hi) {
		if s.cur < lo {
			s.move = NavNewer
			s.cur = lo
		} else {
			s.move = NavOlder
			s.cur = hi - 1
		}
		if s.cur < len(s.ids) && s.ids[s.cur] != "" && len(drop) > 0 {
			s.sel.Add(s.ids[s.cur])
		}
	}
}

// visible 记录可见区间、窗口翻页请求与“滚到末尾”的边沿。
func (s *ListState) visible(n int, loaded [2]int, abs func(int) int) {
	if n == 0 {
		s.first, s.last = 0, -1
		return
	}
	f, l := s.visibleRows()
	l--
	if abs != nil {
		s.first, s.last = abs(f), abs(l)
	} else {
		s.first, s.last = f, l
	}
	if loaded[1] > loaded[0] {
		if f < loaded[0] {
			s.nav = NavNewer
		} else if l >= loaded[1] {
			s.nav = NavOlder
		}
	}
	near := l >= n-1-3
	s.endReached = near && !s.endWas
	s.endWas = near
}
