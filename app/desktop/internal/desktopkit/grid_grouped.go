package desktopkit

import (
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// gridSel 是 GroupedGrid 的专有状态（嵌在 ListState 里）。
type gridSel struct {
	cols   int
	anchor int      // Shift 扩选的起点（条目序号）
	rowOf  []int    // 条目序号 -> 可视行号
	hover  string   // 本帧被指针悬停的卡片（右键菜单作用对象）
	ids    []string // 条目序号 -> id
}

// GridTag is a compact colored tag pill rendered in a grid card footer.
type GridTag struct {
	Label string
	Color TagColor
}

// GridVideoPreview carries lightweight container metadata for a Lite video grid card.
type GridVideoPreview struct {
	Container  string
	Duration   string
	Resolution string
	SpecLine   string
	RatioLabel string
	Portrait   bool
	Muted      bool
}

type GridItem struct {
	ID       string
	Title    string
	Subtitle string
	// Kind 决定卡片主体画什么：图片（Media）、深色代码片段、链接卡、文件清单或文本。
	Kind ContentKind
	// KindLabel is the localized short label for the content kind (e.g. "文本", "代码", "链接").
	KindLabel string
	// Text 是主体里的文字（代码/链接/文件列表/文本）。
	Text        string
	ColorSwatch *style.Color
	// Time is the short timestamp shown at the trailing edge of the A1 card header.
	Time string
	// Meta is the compact footer text (e.g. "工作电脑 · 96 个字符"); falls back to Subtitle.
	Meta string
	// SourceIcon identifies the sync source next to the footer text.
	SourceIcon ui.ImageSource
	// SourceAppName and SourceAppIcon identify the originating application in the A1 header.
	SourceAppName string
	SourceAppIcon ui.ImageSource
	// Pinned marks pinned entries with a subtle pin indicator.
	Pinned bool
	// Tags holds compact colored tag pills rendered in the card footer.
	Tags []GridTag
	// Highlight marks matched search terms inside card titles and bodies.
	Highlight []string
	// Media 构建图片主体（如缩略图元素）。
	Media func()
	// VerificationCode is the preview of a code extracted from the original text.
	VerificationCode string
	// VideoPreview enables the lightweight video container metadata card body.
	VideoPreview *GridVideoPreview
	// Optional enriched link preview fields (from link_preview.v1).
	LinkSite          string
	LinkTitle         string
	LinkDescription   string
	LinkFavicon       ui.ImageSource
	LinkImage         ui.ImageSource
	LinkImageDrawOver func(*ui.Painter, ui.Rect)
	// ImageLoading draws a BoardUI shimmer placeholder while the grid image thumbnail
	// is still decoding and Media is nil.
	ImageLoading bool
	// Badges 画在卡片上的额外小标记。
	Badges func()
	// OnCopy and OnPin handle hover quick actions without changing selection.
	OnCopy    func()
	OnPin     func()
	CopyLabel string
	PinLabel  string
}

type GroupedGridProps struct {
	Viewport *HistoryWindowViewport
	Label    string
	Groups   []ListGroup
	Items    []GridItem
	// Size 是工具栏滑块给出的卡片尺寸，0 最小到 1 最大。
	Size    float32
	Menu    func(ids []string) []MenuEntry
	Footer  func()
	OnEvent func()
}

type ggRow struct {
	key    string
	header int // >=0：分组头（Groups 下标）
	first  int // 卡片行：首个条目序号；-1 为占位
	n      int
}

// GroupedGrid 是分组的语义卡片网格（方案 A1：顶部来源应用锚点 + 内容语义画布）。
func (k Kit) GroupedGrid(st *ListState, p GroupedGridProps) ui.Element {
	const gridPadX = float32(16)
	shell := ui.Column().Style(style.Grow(1), style.MinHeight(0))
	width := shell.Size()
	cardSize := max(0, min(p.Size, 1))
	cardMin := 148 + 96*cardSize
	gap := float32(12)
	shell.Children(func() {
		ui.DynamicOn(func() int {
			w := width.Get().Width - 2*gridPadX
			if w <= 0 {
				w = 640
			}
			return max(1, int((w+gap)/(cardMin+gap)))
		}, func(cols int) {
			k.groupedGridRows(st, p, cols, 154+56*cardSize, gap).Style(style.Padding(0, gridPadX))
		})
		if p.Footer != nil {
			k.GroupedListFooter(p.Footer)
		}
	})
	return shell
}

func (k Kit) groupedGridRows(st *ListState, p GroupedGridProps, cols int, cardH, gap float32) ui.Element {
	st.begin()
	g := &st.grid
	g.cols = cols

	off := 0
	if p.Viewport != nil {
		off = max(p.Viewport.Offset, 0)
	}
	var rows []ggRow
	holes := func(n int) {
		for n > 0 {
			rows = append(rows, ggRow{header: -1, first: -1, n: min(cols, n)})
			n -= cols
		}
	}
	if p.Viewport != nil {
		holes(off)
	}
	loLoaded := len(rows)
	g.rowOf = g.rowOf[:0]
	g.ids = g.ids[:0]
	for _, it := range p.Items {
		g.ids = append(g.ids, it.ID)
		g.rowOf = append(g.rowOf, 0)
	}
	next := 0
	cardRows := func(count int) {
		for count > 0 {
			n := min(cols, count)
			for j := 0; j < n; j++ {
				g.rowOf[next+j] = len(rows)
			}
			rows = append(rows, ggRow{header: -1, first: next, n: n})
			next += n
			count -= n
		}
	}
	for gi, grp := range p.Groups {
		n := min(grp.Count, len(p.Items)-next)
		if n <= 0 && grp.Count <= 0 {
			continue
		}
		rows = append(rows, ggRow{header: gi, first: -1})
		cardRows(max(n, 0))
	}
	cardRows(len(p.Items) - next)
	hiLoaded := len(rows)
	if p.Viewport != nil {
		holes(p.Viewport.Total - off - len(p.Items))
	} else {
		loLoaded, hiLoaded = 0, 0
	}

	for i, row := range rows {
		switch {
		case row.header >= 0:
			rows[i].key = "\x00h" + p.Groups[row.header].ID
		case row.first >= 0:
			rows[i].key = "\x00c" + p.Items[row.first].ID
		default:
			rows[i].key = "\x00hole" + itoaPos(i)
		}
	}
	st.bind(g.ids)
	st.gridLayout = true
	if st.cur >= len(p.Items) {
		st.cur = len(p.Items) - 1
	}
	g.hover = ""
	list := ui.List(rows, func(row ggRow) string { return row.key }, func(row ggRow, lr ui.ListRow) {
		if index, ok := st.rowForID(st.pendingAnchor); ok && index == lr.Index() {
			st.anchorElement = lr.Element()
		}
		if row.header >= 0 {
			k.gridGroupHeader(p.Groups[row.header])
		} else {
			k.gridCardRow(st, p, row, cols, cardH, gap)
		}
	}).Header(func(row ggRow) bool { return row.header >= 0 })
	e := scrollingIndicatorWithState(list.Element, st.scroll).Label(p.Label).
		Style(style.Grow(1), style.MinHeight(0)).Focusable().Multiselectable(true)
	st.observeList(e, list.ScrollTo, list.ScrollBy, list.Visible, p.OnEvent, func() {
		st.visibleGrid(len(rows), [2]int{loLoaded, hiLoaded}, rows, off)
	})
	st.vpCommands(p.Viewport)
	k.gridKeys(e, st, p, cols)
	st.bindDelete(e)
	k.listContextMenu(e, st, p.Menu, func() string { return g.hover })
	return e
}

func itoaPos(i int) string {
	return string(rune('0'+i%10)) + func() string {
		if i >= 10 {
			return itoaPos(i / 10)
		}
		return ""
	}()
}

// gridGroupHeader aligns grid section titles flush with the 16-DIP card rail.
func (k Kit) gridGroupHeader(g ListGroup) {
	lk := k.listLook()
	h := ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Height(lk.headerH), style.Background(k.surfaceSolid()))
	h.Role(ui.RoleNone)
	h.Children(func() {
		ui.Text(g.Title).Style(style.FontSize(lk.titleSize-1), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		if g.Detail != "" {
			ui.Text(g.Detail).Style(style.FontSize(lk.metaSize), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
		}
		ui.Spacer()
		if g.Trailing != "" {
			ui.Text(g.Trailing).Style(style.FontSize(lk.metaSize), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
		}
	})
}

// gridCardRow 画一行卡片（cols 张，不足补空位使卡片等宽）。
func (k Kit) gridCardRow(st *ListState, p GroupedGridProps, row ggRow, cols int, cardH, gap float32) {
	r := ui.Row().Style(style.Gap(gap), style.Padding(gap/2, 0, gap/2, 0), style.Align(style.Stretch)).Role(ui.RoleNone)
	r.Children(func() {
		if row.first < 0 { // 占位行
			for j := 0; j < cols; j++ {
				ui.Box().Key(j).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(cardH))
			}
			return
		}
		for j := 0; j < row.n; j++ {
			i := row.first + j
			k.gridCard(st, p.Items[i], i, cardH)
		}
		for j := row.n; j < cols; j++ {
			ui.Box().Key("pad"+itoaPos(j)).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
		}
	})
}

func isImmersiveLinkCard(it GridItem) bool {
	return it.Kind != KindImage && it.Media == nil && !it.ImageLoading &&
		it.LinkImage != nil && (it.LinkTitle != "" || it.LinkDescription != "")
}

func isImmersiveTextLinkCard(it GridItem) bool {
	return it.Kind != KindImage && it.Media == nil && !it.ImageLoading &&
		it.LinkImage == nil && (it.LinkTitle != "" || it.LinkDescription != "")
}

func isImmersiveVideoCard(it GridItem) bool {
	return it.Kind != KindImage && it.Media == nil && !it.ImageLoading &&
		it.VideoPreview != nil
}

func gridQAReserve(it GridItem, hovered bool) float32 {
	if !hovered {
		return 0
	}
	btns := b2i(it.OnCopy != nil) + b2i(it.OnPin != nil)
	if btns == 1 {
		return 40
	}
	if btns >= 2 {
		return 66
	}
	return 0
}

func (k Kit) gridCard(st *ListState, it GridItem, i int, cardH float32) {
	selected := func() bool { return st.sel.Has(it.ID) }
	immersiveLink := isImmersiveLinkCard(it)
	immersiveTextLink := isImmersiveTextLinkCard(it)
	immersiveVideo := isImmersiveVideoCard(it)
	darkCanvas := immersiveLink || immersiveVideo
	rad := float32(12)

	surface := k.CardSurface()
	// Paint text-only previews on the card surface to avoid a second full-card fill.
	switch {
	case immersiveTextLink && k.Dark:
		surface = style.RGB(21, 26, 38)
	case immersiveTextLink:
		surface = style.RGB(248, 250, 254)
	case immersiveVideo && !immersiveLink:
		surface = style.RGB(24, 19, 44)
	}
	card := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(cardH), style.Radius(rad), style.Overflow(style.Clip), style.Background(surface)).Label(it.Title)
	card.Role(ui.RoleListItem)
	card.AccessSelected(selected)

	border, hoverBorder := k.gridCardBorders(darkCanvas)
	hover := ui.NewSignal(false)
	card.OnHover(func(in bool) {
		hover.Set(in)
		if in {
			st.grid.hover = it.ID
		} else if st.grid.hover == it.ID {
			st.grid.hover = ""
		}
	})
	hovered := func() bool { return hover.Get() && !st.menuOpen.Get() }
	card.Style(style.BorderWidth(1), style.BorderColor(func() style.Color {
		if hovered() && !selected() {
			return hoverBorder
		}
		return border
	}))
	k.styleGridCardSelection(darkCanvas, immersiveTextLink, surface, card, selected, hovered)

	ring := k.Color("accent-500")
	card.DrawOver(func(p *ui.Painter, rc ui.Rect) {
		if selected() {
			p.Border(rc, ring, 1.8, rad)
		}
	})

	card.Children(func() {
		renderBody := func(in bool) {
			qaReserve := gridQAReserve(it, in)
			switch {
			case it.Kind == KindImage || it.Media != nil || it.ImageLoading:
				k.gridImageBody(it)
				k.gridA1Footer(it)
			case immersiveLink:
				k.gridImmersiveLinkCard(it, in, qaReserve > 0)
			case immersiveTextLink:
				k.gridImmersiveTextLinkCard(it, cardH, qaReserve)
			case immersiveVideo:
				k.gridImmersiveVideoCard(it, cardH, in, qaReserve)
			default:
				k.gridA1Header(it, qaReserve)
				k.gridSemanticBody(it)
				k.gridA1Footer(it)
			}

		}
		if it.Kind == KindImage || it.Media != nil || it.ImageLoading || it.OnCopy == nil && it.OnPin == nil {
			renderBody(false)
		} else {
			ui.DynamicOn(hovered, renderBody)
		}

		if it.Badges != nil {
			badges := ui.Row().Key("badges").Style(style.Position(style.Absolute), style.Top(6), style.Right(6), style.Gap(4))
			badges.Children(it.Badges)
		}
		if it.OnCopy != nil || it.OnPin != nil {
			ui.Show(hovered, func() { k.gridCardQuickActions(it) })
		}
	})
	card.OnPointer(func(ev ui.PointerEvent) { handleGridCardPointer(card, st, i, it, ev) })
}

func (k Kit) gridCardBorders(darkCanvas bool) (normal, hover style.Color) {
	switch {
	case !darkCanvas:
		return k.Color("separator-border"), k.Color("border-button-hover")
	case k.Dark:
		return style.RGBA(255, 255, 255, .14), style.RGBA(255, 255, 255, .30)
	default:
		return style.RGBA(0, 0, 0, .12), style.RGBA(0, 0, 0, .24)
	}
}

func (k Kit) styleGridCardSelection(darkCanvas, immersiveTextLink bool, surface style.Color, card ui.Element, selected, hovered func() bool) {
	if !darkCanvas && !immersiveTextLink {
		alpha := float32(.06)
		if k.Dark {
			alpha = .13
		}
		tint := k.Color("accent-500").Alpha(alpha).Over(surface)
		hoverFill := k.Color("background-primary-hover").MixOklab(surface, .55)
		card.Style(style.Background(func() style.Color {
			if selected() {
				return tint
			}
			if hovered() {
				return hoverFill
			}
			return surface
		}))
	}
}

func (k Kit) gridCardQuickActions(it GridItem) {
	pillBg := k.Color("background-primary-default").Alpha(.95)
	qa := ui.Row().Key("qa").Style(style.Position(style.Absolute), style.Top(5), style.Right(8), style.Padding(2), style.Gap(2), style.Radius(7), style.Background(pillBg), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")), style.ZIndex(4))
	k.shadowed(qa, "xs")
	qa.Children(func() {
		if it.OnCopy != nil {
			lbl := it.CopyLabel
			if lbl == "" {
				lbl = "Copy"
			}
			b := ui.ButtonBase().Key("copy").Style(style.Width(22), style.Height(22), style.Radius(5.5), style.Align(style.Center), style.Justify(style.Center)).Label(lbl).Tooltip(lbl).TabStop(false)
			ic := k.Color("text-secondary")
			b.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
			b.Children(func() {
				k.Icon(IconCopy, 12.5).Style(style.TextColor(ic))
			})
			b.OnClick(func() {
				it.OnCopy()
			})
		}
		if it.OnPin != nil {
			lbl := it.PinLabel
			if lbl == "" {
				lbl = "Pin"
			}
			b := ui.ButtonBase().Key("pin").Style(style.Width(22), style.Height(22), style.Radius(5.5), style.Align(style.Center), style.Justify(style.Center)).Label(lbl).Tooltip(lbl).TabStop(false)
			ic := k.Color("text-secondary")
			if it.Pinned {
				ic = k.Color("status-orange-text")
			}
			b.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
			b.Children(func() {
				k.Icon(IconPin, 12.5).Style(style.TextColor(ic))
			})
			b.OnClick(func() {
				it.OnPin()
			})
		}
	})
}

func handleGridCardPointer(card ui.Element, st *ListState, i int, it GridItem, ev ui.PointerEvent) {
	if ev.Kind != ui.PointerRelease || ev.Button != 0 {
		return
	}
	bounds := card.Bounds()
	if ev.X < 0 || ev.Y < 0 || ev.X >= bounds.W || ev.Y >= bounds.H {
		return
	}
	st.begin()
	switch {
	case ev.Mods&ui.Shift != 0:
		st.gridRange(st.grid.anchor, i)
	case ev.Mods&ui.Cmd != 0 || ev.Mods&ui.Ctrl != 0:
		st.sel.Toggle(it.ID)
		st.grid.anchor = i
	default:
		st.sel.Replace(it.ID)
		st.grid.anchor = i
	}
	st.cur = i
	st.clicked, st.clickedB = it.ID, true
	if ev.Clicks == 2 {
		st.activated, st.activatedB = it.ID, true
	}
	st.selectionChanged()
	st.notify()
}

func (k Kit) gridA1Header(it GridItem, qaReserve float32) {
	hideTrailing := qaReserve > 0
	padRight := float32(11)
	if qaReserve > padRight {
		padRight = qaReserve
	}
	ui.Row().Key("head").Style(style.Height(34), style.Padding(6, padRight, 4, 11), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if it.SourceAppName != "" {
			ui.Row().Key("src-app").Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
				if it.SourceAppIcon != nil {
					imageElement(it.SourceAppIcon).Fit(ui.Contain).Key("app-icon").Style(style.Width(18), style.Height(18), style.Radius(4.5), style.NoShrink(true)).AccessHidden(true)
				} else {
					ui.Box().Key("app-fallback").Style(style.Width(18), style.Height(18), style.Radius(4.5), style.Background(k.Color("background-tertiary-default")), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
						k.Icon(IconPackage, 11).Style(style.TextColor(k.Color("text-secondary")))
					})
				}
				ui.Text(it.SourceAppName).Key("app-name").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
				if it.KindLabel != "" {
					ui.Text("· "+it.KindLabel).Key("kind-dot").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
				}
			})
		} else {
			k.gridA1KindPill(it)
			ui.Spacer()
		}
		if !hideTrailing {
			ui.Row().Key("trail").Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if it.Pinned {
					k.Icon(IconPin, 11.5).Style(style.TextColor(k.Color("status-orange-text")))
				}
				if it.Time != "" {
					ui.Text(it.Time).Key("time").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				}
			})
		}
	})
}

func (k Kit) gridA1KindPill(it GridItem) {
	bg, fg := k.gridHeaderKindTint(it)
	label := it.KindLabel
	if label == "" {
		label = defaultKindLabel(it.Kind)
	}
	ui.Row().Key("kind-pill").Style(style.Height(20), style.Padding(0, 6.5, 0, 6.5), style.Radius(6), style.Gap(4), style.Align(style.Center), style.Background(bg), style.NoShrink(true)).Children(func() {
		switch {
		case it.VideoPreview != nil:
			drawPlayGlyph(9, fg)
		case it.LinkTitle != "" || it.LinkDescription != "":
			k.Icon(IconLink, 10.5).Style(style.TextColor(fg))
		default:
			k.Icon(kindIcon(it.Kind), 11).Style(style.TextColor(fg))
		}
		ui.Text(label).Key("kl").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func (k Kit) gridHeaderKindTint(it GridItem) (bg, ink style.Color) {
	switch {
	case it.VideoPreview != nil:
		return k.TagTint("purple")
	case it.LinkTitle != "" || it.LinkDescription != "":
		return k.TagTint("blue")
	default:
		return k.gridKindTint(it.Kind)
	}
}

func drawPlayGlyph(size float32, color style.Color) {
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).AccessHidden(true).Draw(func(pt *ui.Painter, r ui.Rect) {
		var path ui.Path
		path.MoveTo(r.X+r.W*0.24, r.Y+r.H*0.14)
		path.LineTo(r.X+r.W*0.86, r.Y+r.H*0.50)
		path.LineTo(r.X+r.W*0.24, r.Y+r.H*0.86)
		path.Close()
		pt.FillPath(&path, color)
	})
}

func (k Kit) gridImageBody(it GridItem) {
	wrap := ui.Box().Key("img-wrap").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Overflow(style.Clip), style.Background(k.Color(k.thumbToken())))
	wrap.Children(func() {
		if it.Media != nil {
			holder := ui.Box().Key("media-box").Style(style.Width(style.Fill), style.Height(style.Fill))
			holder.Style(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{
				Opacity: true, Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true},
			}))
			holder.Children(it.Media)
		} else if it.ImageLoading {
			k.ShimmerBox(0).Style(style.Width(style.Fill), style.Height(style.Fill))
		} else {
			ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				k.Icon(IconImage, 24).Style(style.TextColor(k.Color("text-secondary")))
			})
		}
		if it.SourceAppName != "" {
			pillBg := k.Color("background-primary-default").Alpha(.9)
			badge := ui.Row().Key("img-app").Style(style.Position(style.Absolute), style.Top(8), style.Left(8), style.Padding(3, 8, 3, 4), style.Radius(8), style.Gap(5), style.Align(style.Center), style.Background(pillBg), style.ZIndex(2))
			k.shadowed(badge, "xs")
			badge.Children(func() {
				if it.SourceAppIcon != nil {
					imageElement(it.SourceAppIcon).Fit(ui.Contain).Key("ico").Style(style.Width(15), style.Height(15), style.Radius(3.5), style.NoShrink(true)).AccessHidden(true)
				} else {
					k.Icon(IconPackage, 12).Style(style.TextColor(k.Color("text-secondary")))
				}
				ui.Text(it.SourceAppName).Key("nm").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
		}
		if it.Pinned {
			pinBg := k.Color("background-primary-default").Alpha(.9)
			ui.Box().Key("img-pin").Style(style.Position(style.Absolute), style.Bottom(7), style.Right(7), style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Background(pinBg), style.ZIndex(2)).Children(func() {
				k.Icon(IconPin, 11).Style(style.TextColor(k.Color("status-orange-text")))
			})
		}
	})
	ui.Row().Key("img-cap").Style(style.Padding(6, 11, 0, 11), style.Gap(6), style.Align(style.Baseline), style.NoShrink(true)).Children(func() {
		k.HighlightedText(it.Title, it.Highlight, HighlightTextProps{
			FontSize:   12.5,
			FontWeight: 600,
			TextColor:  k.Color("text-primary"),
			SingleLine: true,
		}).Style(style.Grow(1), style.MinWidth(0))
		if it.Time != "" {
			ui.Text(it.Time).Key("time").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
		}
	})
}

func (k Kit) gridImmersiveLinkCard(it GridItem, hovered, hideTrailing bool) {
	host, _ := splitLinkPreview(it.Text)
	siteLabel := it.LinkSite
	if siteLabel == "" {
		siteLabel = host
	}
	cardTitle := it.LinkTitle
	if cardTitle == "" && it.Title != "" && it.Title != it.Text {
		cardTitle = it.Title
	}
	meta := it.Meta
	if meta == "" {
		meta = it.Subtitle
	}

	// Layer 0: full-bleed OG artwork spanning the entire card surface.
	ui.Box().Key("og-bg").Style(style.Position(style.Absolute), style.Width(style.Fill), style.Height(style.Fill)).PassThrough(true).AccessHidden(true).Children(func() {
		imgEl := imageElement(it.LinkImage).Fit(ui.Cover).Key("og-img").Style(style.Width(style.Fill), style.Height(style.Fill)).Label(cardTitle)
		if it.LinkImageDrawOver != nil {
			imgEl.DrawOver(it.LinkImageDrawOver)
		}
	})

	// Layer 1: multi-stop atmospheric scrim keeping the upper artwork open
	// while anchoring white typography cleanly at the top and bottom edges.
	windowAlpha := float32(.12)
	if hovered {
		windowAlpha = .05
	}
	ui.Box().Key("og-scrim").Style(style.Position(style.Absolute), style.Width(style.Fill), style.Height(style.Fill), ui.GradientFill(ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: style.RGBA(10, 12, 16, .52), At: 0},
			{Color: style.RGBA(10, 12, 16, windowAlpha), At: .26},
			{Color: style.RGBA(10, 12, 16, .42), At: .48},
			{Color: style.RGBA(10, 12, 16, .84), At: .68},
			{Color: style.RGBA(10, 12, 16, .95), At: 1},
		},
	})).PassThrough(true).AccessHidden(true)

	// Layer 2: floating site badge + time at top, editorial title/summary/meta at bottom.
	ui.Column().Key("og-fg").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.ZIndex(1)).Children(func() {
		ui.Row().Key("og-head").Style(style.Padding(9, 10, 0, 10), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() { k.gridLinkHeader(&siteLabel, it, hideTrailing) })

		ui.Spacer()

		ui.Column().Key("og-content").Style(style.Padding(0, 11, 9, 11), style.Gap(2.5), style.NoShrink(true)).Children(func() {
			if cardTitle != "" {
				titleProps := HighlightTextProps{
					FontSize:   13,
					FontWeight: 600,
					TextColor:  style.RGB(255, 255, 255),
					OnDark:     true,
				}
				if it.LinkDescription != "" {
					titleProps.SingleLine = true
				} else {
					titleProps.MaxLines = 2
				}
				k.HighlightedText(cardTitle, it.Highlight, titleProps).
					Style(ui.TextShadow(0, 1, 2, style.RGBA(0, 0, 0, .45)))
			}
			if it.LinkDescription != "" {
				k.HighlightedText(it.LinkDescription, it.Highlight, HighlightTextProps{
					FontSize:   11,
					TextColor:  style.RGBA(255, 255, 255, .78),
					SingleLine: true,
					OnDark:     true,
				})
			}
			if meta != "" || len(it.Tags) > 0 {
				ui.Row().Key("foot").Style(style.Padding(4, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() { k.gridLinkFooter(&meta, it) })
			}
		})
	})
}

func (k Kit) gridLinkHeader(siteLabel *string, it GridItem, hideTrailing bool) {
	if (*siteLabel) != "" || it.LinkFavicon != nil {
		ui.Row().Key("host").Style(style.Height(22), style.Padding(0, 8, 0, 5), style.Radius(999), style.Gap(5), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Background(style.RGBA(12, 14, 18, .62)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, .16))).Children(func() {
			if it.LinkFavicon != nil {
				imageElement(it.LinkFavicon).Fit(ui.Contain).Key("fav").Style(style.Width(13), style.Height(13), style.Radius(3), style.NoShrink(true)).Label((*siteLabel))
			} else {
				k.Icon(IconLink, 10.5).Style(style.TextColor(style.RGB(147, 197, 253)), style.NoShrink(true))
			}
			if (*siteLabel) != "" {
				k.HighlightedText((*siteLabel), it.Highlight, HighlightTextProps{
					FontSize:   10.5,
					FontWeight: 600,
					TextColor:  style.RGBA(255, 255, 255, .94),
					SingleLine: true,
					OnDark:     true,
				}).Style(style.MinWidth(0))
			}
		})
	}
	ui.Spacer()
	if !hideTrailing && (it.Pinned || it.Time != "") {
		ui.Row().Key("trail").Style(style.Height(20), style.Padding(0, 6.5, 0, 6.5), style.Radius(999), style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.Background(style.RGBA(12, 14, 18, .54)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, .12))).Children(func() {
			if it.Pinned {
				k.Icon(IconPin, 10.5).Style(style.TextColor(k.Color("status-orange-text")))
			}
			if it.Time != "" {
				ui.Text(it.Time).Key("time").Style(style.FontSize(10), style.FontWeight(500), style.TextColor(style.RGBA(255, 255, 255, .86)), style.SingleLine(true))
			}
		})
	}
}

func (k Kit) gridLinkFooter(meta *string, it GridItem) {
	if (*meta) != "" {
		if it.SourceIcon != nil {
			imageElement(it.SourceIcon).Fit(ui.Contain).Key("source-icon").Style(style.Width(13), style.Height(13), style.NoShrink(true)).AccessHidden(true)
		}
		ui.Text((*meta)).Key("meta").Style(style.FontSize(10), style.TextColor(style.RGBA(255, 255, 255, .62)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
	} else {
		ui.Spacer()
	}
	if len(it.Tags) > 0 {
		ui.Row().Key("tags").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			limit := min(2, len(it.Tags))
			for idx := range limit {
				tag := it.Tags[idx]
				ui.Row().Key(idx).Style(style.Height(17), style.Padding(0, 6, 0, 6), style.Radius(9), style.Gap(4), style.Align(style.Center), style.Background(style.RGBA(255, 255, 255, .15))).Children(func() {
					ui.Box().Key("dot").Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(k.SwatchColor(tag.Color)), style.NoShrink(true)).AccessHidden(true)
					ui.Text(tag.Label).Key("lbl").Style(style.FontSize(9.5), style.FontWeight(500), style.TextColor(style.RGBA(255, 255, 255, .90)), style.SingleLine(true))
				})
			}
		})
	}
}

func (k Kit) gridImmersiveTextLinkCard(it GridItem, cardH, qaReserve float32) {
	host, path := splitLinkPreview(it.Text)
	siteLabel := it.LinkSite
	if siteLabel == "" {
		siteLabel = host
	}
	cardTitle := it.LinkTitle
	if cardTitle == "" && it.Title != "" && it.Title != it.Text {
		cardTitle = it.Title
	}
	_, blueFg := k.TagTint("blue")

	padRight := max(float32(11), qaReserve)
	ui.Column().Key("link-fg").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.ZIndex(1)).Children(func() {
		k.gridImmersiveLinkTop(it, siteLabel, blueFg, padRight, qaReserve == 0)
		k.gridImmersiveLinkBody(it, cardTitle, path, cardH)
		k.gridImmersiveLinkFooter(it)
	})
}

func (k Kit) gridImmersiveLinkTop(it GridItem, siteLabel string, blueFg style.Color, padRight float32, showTrailing bool) {
	pillBg := style.RGBA(255, 255, 255, .86)
	pillBorder := blueFg.Alpha(.18)
	if k.Dark {
		pillBg = style.RGBA(255, 255, 255, .09)
		pillBorder = style.RGBA(255, 255, 255, .14)
	}
	ui.Row().Key("link-head").Style(style.Padding(9, padRight, 0, 11), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if siteLabel != "" || it.LinkFavicon != nil {
			ui.Row().Key("host").Style(style.Height(22), style.Padding(0, 8, 0, 5), style.Radius(999), style.Gap(5), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Background(pillBg), style.BorderWidth(1), style.BorderColor(pillBorder)).Children(func() {
				if it.LinkFavicon != nil {
					imageElement(it.LinkFavicon).Fit(ui.Contain).Key("fav").Style(style.Width(13), style.Height(13), style.Radius(3), style.NoShrink(true)).Label(siteLabel)
				} else {
					k.Icon(IconLink, 10.5).Style(style.TextColor(blueFg), style.NoShrink(true))
				}
				if siteLabel != "" {
					k.HighlightedText(siteLabel, it.Highlight, HighlightTextProps{
						FontSize:   10.5,
						FontWeight: 600,
						TextColor:  blueFg,
						SingleLine: true,
					}).Style(style.MinWidth(0))
				}
			})
		}
		ui.Spacer()
		if showTrailing && (it.Pinned || it.Time != "") {
			ui.Row().Key("trail").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if it.Pinned {
					k.Icon(IconPin, 11).Style(style.TextColor(k.Color("status-orange-text")))
				}
				if it.Time != "" {
					ui.Text(it.Time).Key("time").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				}
			})
		}
	})
}

func (k Kit) gridImmersiveLinkBody(it GridItem, cardTitle, path string, cardH float32) {
	padTop := float32(8)
	if cardH >= 175 {
		padTop = 10
	}
	ui.Column().Key("link-body").Style(style.Grow(1), style.MinHeight(0), style.Padding(padTop, 12, 4, 12), style.Gap(4.5), style.Overflow(style.Clip)).Children(func() {
		if cardTitle != "" {
			titleProps := HighlightTextProps{
				FontSize:   14,
				FontWeight: 700,
				TextColor:  k.Color("text-primary"),
				MaxLines:   2,
			}
			if it.LinkDescription != "" && cardH < 162 {
				titleProps.SingleLine = true
				titleProps.MaxLines = 0
			}
			k.HighlightedText(cardTitle, it.Highlight, titleProps).Style(style.NoShrink(true))
		}
		desc := it.LinkDescription
		mono := false
		descColor := k.Color("text-secondary")
		descSize := float32(11.5)
		maxLines := 2
		if cardH >= 195 {
			maxLines = 3
		}
		if desc == "" {
			mono = true
			descColor = k.Color("text-tertiary")
			descSize = 11
			desc = path
			if desc == "" {
				desc = it.Text
			}
		}
		if desc != "" {
			k.HighlightedText(desc, it.Highlight, HighlightTextProps{
				FontSize:  descSize,
				TextColor: descColor,
				Monospace: mono,
				MaxLines:  maxLines,
			})
		}
	})
}

func (k Kit) gridImmersiveLinkFooter(it GridItem) {
	meta := it.Meta
	if meta == "" {
		meta = it.Subtitle
	}
	if it.SourceAppName != "" {
		if meta != "" {
			meta = it.SourceAppName + " · " + meta
		} else {
			meta = it.SourceAppName
		}
	}
	ui.Row().Key("foot").Style(style.Padding(4, 12, 9, 12), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if meta != "" {
			switch {
			case it.SourceAppIcon != nil:
				imageElement(it.SourceAppIcon).Fit(ui.Contain).Key("app-icon").Style(style.Width(13), style.Height(13), style.Radius(3), style.NoShrink(true)).AccessHidden(true)
			case it.SourceIcon != nil:
				imageElement(it.SourceIcon).Fit(ui.Contain).Key("source-icon").Style(style.Width(13), style.Height(13), style.NoShrink(true)).AccessHidden(true)
			}
			ui.Text(meta).Key("meta").Style(style.FontSize(10), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		} else {
			ui.Spacer()
		}
		if len(it.Tags) > 0 {
			ui.Row().Key("tags").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				limit := min(2, len(it.Tags))
				for idx := range limit {
					tag := it.Tags[idx]
					ui.Row().Key(idx).Style(style.Height(17), style.Padding(0, 6, 0, 6), style.Radius(9), style.Gap(4), style.Align(style.Center), style.Background(k.Color("background-tertiary-default"))).Children(func() {
						ui.Box().Key("dot").Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(k.SwatchColor(tag.Color)), style.NoShrink(true)).AccessHidden(true)
						ui.Text(tag.Label).Key("lbl").Style(style.FontSize(9.5), style.FontWeight(500), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
					})
				}
			})
		}
	})
}

func (k Kit) gridImmersiveVideoCard(it GridItem, cardH float32, hovered bool, qaReserve float32) {
	vp := it.VideoPreview
	padRight := max(float32(10), qaReserve)
	ui.Column().Key("video-fg").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.ZIndex(1)).Children(func() {
		k.gridImmersiveVideoTop(it, vp, padRight, qaReserve == 0)
		k.gridImmersiveVideoCenter(cardH, hovered)
		k.gridImmersiveVideoBottom(it, vp)
	})
}

func (k Kit) gridImmersiveVideoTop(it GridItem, vp *GridVideoPreview, padRight float32, showTrailing bool) {
	ui.Row().Key("video-head").Style(style.Padding(9, padRight, 0, 10), style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if vp.Container != "" {
			ui.Box().Key("cont").Style(style.Height(20), style.Padding(0, 7, 0, 7), style.Radius(999), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(style.RGBA(255, 255, 255, .14)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, .20))).Children(func() {
				ui.Text(strings.ToUpper(vp.Container)).Style(style.FontSize(9.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(style.RGBA(255, 255, 255, .94)), style.SingleLine(true))
			})
		}
		badge := vp.Resolution
		if badge == "" && vp.Portrait {
			badge = vp.RatioLabel
		}
		if badge != "" {
			ui.Box().Key("res").Style(style.Height(20), style.Padding(0, 6.5, 0, 6.5), style.Radius(999), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(style.RGBA(168, 128, 255, .24)), style.BorderWidth(1), style.BorderColor(style.RGBA(196, 165, 255, .30))).Children(func() {
				ui.Text(badge).Style(style.FontSize(9.5), style.FontWeight(600), style.TextColor(style.RGB(233, 213, 255)), style.SingleLine(true))
			})
		}
		ui.Spacer()
		if showTrailing && (it.Pinned || it.Time != "") {
			ui.Row().Key("trail").Style(style.Height(20), style.Padding(0, 6.5, 0, 6.5), style.Radius(999), style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.Background(style.RGBA(12, 14, 18, .44)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, .12))).Children(func() {
				if it.Pinned {
					k.Icon(IconPin, 10.5).Style(style.TextColor(k.Color("status-orange-text")))
				}
				if it.Time != "" {
					ui.Text(it.Time).Key("time").Style(style.FontSize(10), style.FontWeight(500), style.TextColor(style.RGBA(255, 255, 255, .84)), style.SingleLine(true))
				}
			})
		}
	})
}

func (k Kit) gridImmersiveVideoCenter(cardH float32, hovered bool) {
	playSize := float32(36)
	if cardH >= 180 {
		playSize = 40
	}
	emblemBg := style.RGBA(255, 255, 255, .16)
	emblemBorder := style.RGBA(255, 255, 255, .34)
	if hovered {
		emblemBg = style.RGBA(255, 255, 255, .24)
		emblemBorder = style.RGBA(255, 255, 255, .48)
	}
	ui.Box().Key("stage").Style(style.Grow(1), style.MinHeight(40), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).AccessHidden(true).Children(func() {
		ui.Box().Key("play-emblem").Style(style.Width(playSize), style.Height(playSize), style.Radius(playSize/2), style.Align(style.Center), style.Justify(style.Center), style.Background(emblemBg), style.BorderWidth(1.2), style.BorderColor(emblemBorder)).Children(func() {
			drawPlayGlyph(playSize*0.40, style.RGB(255, 255, 255))
		})
	})
}

func (k Kit) gridImmersiveVideoBottom(it GridItem, vp *GridVideoPreview) {
	meta := it.Meta
	if meta == "" {
		meta = it.Subtitle
	}
	ui.Column().Key("video-content").Style(style.Padding(4, 11, 9, 11), style.Gap(2.5), style.NoShrink(true)).Children(func() {
		if it.Title != "" || vp.Duration != "" {
			ui.Row().Key("title-row").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				if it.Title != "" {
					titleProps := HighlightTextProps{
						FontSize:   13,
						FontWeight: 600,
						TextColor:  style.RGB(255, 255, 255),
						OnDark:     true,
					}
					if vp.SpecLine != "" || vp.Duration != "" {
						titleProps.SingleLine = true
					} else {
						titleProps.MaxLines = 2
					}
					k.HighlightedText(it.Title, it.Highlight, titleProps).Style(style.Grow(1), style.MinWidth(0))
				}
				if vp.Duration != "" {
					ui.Box().Key("dur-badge").Style(style.Padding(1.5, 6), style.Radius(5), style.NoShrink(true), style.Background(style.RGBA(255, 255, 255, .15)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, .18))).Children(func() {
						ui.Text(vp.Duration).Key("dur").Style(style.FontSize(10.5), style.FontWeight(700), style.Font("monospace"), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
					})
				}
			})
		}
		if vp.SpecLine != "" {
			k.HighlightedText(vp.SpecLine, it.Highlight, HighlightTextProps{
				FontSize:   10.5,
				TextColor:  style.RGBA(255, 255, 255, .74),
				SingleLine: true,
				OnDark:     true,
			})
		}
		if meta != "" || len(it.Tags) > 0 {
			k.gridImmersiveDarkFooter(it, meta)
		}
	})
}

func (k Kit) gridImmersiveDarkFooter(it GridItem, meta string) {
	ui.Row().Key("foot").Style(style.Padding(3, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if meta != "" {
			if it.SourceIcon != nil {
				imageElement(it.SourceIcon).Fit(ui.Contain).Key("source-icon").Style(style.Width(13), style.Height(13), style.NoShrink(true)).AccessHidden(true)
			}
			ui.Text(meta).Key("meta").Style(style.FontSize(10), style.TextColor(style.RGBA(255, 255, 255, .58)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		} else {
			ui.Spacer()
		}
		if len(it.Tags) > 0 {
			ui.Row().Key("tags").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				limit := min(2, len(it.Tags))
				for idx := range limit {
					tag := it.Tags[idx]
					ui.Row().Key(idx).Style(style.Height(17), style.Padding(0, 6, 0, 6), style.Radius(9), style.Gap(4), style.Align(style.Center), style.Background(style.RGBA(255, 255, 255, .15))).Children(func() {
						ui.Box().Key("dot").Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(k.SwatchColor(tag.Color)), style.NoShrink(true)).AccessHidden(true)
						ui.Text(tag.Label).Key("lbl").Style(style.FontSize(9.5), style.FontWeight(500), style.TextColor(style.RGBA(255, 255, 255, .90)), style.SingleLine(true))
					})
				}
			})
		}
	})
}

func (k Kit) gridSemanticBody(it GridItem) {
	body := ui.Column().Key("body").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(3, 11, 4, 11), style.Gap(4), style.Overflow(style.Clip))
	body.Children(func() {
		switch {
		case it.ColorSwatch != nil:
			ui.Box().Key("color-swatch").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Radius(6), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Background(*it.ColorSwatch)).AccessHidden(true)
			k.Text(it.Text, TextProps{Role: RoleCallout, Monospace: true, Truncate: true})
		case it.VerificationCode != "":
			k.HighlightedText(it.VerificationCode, it.Highlight, HighlightTextProps{
				FontSize: 20, FontWeight: 600, Monospace: true, SingleLine: true,
			})
		case it.Kind == KindCode:
			ui.Box().Key("code").Style(style.Grow(1), style.MinHeight(0), style.Radius(8), style.Overflow(style.Clip), style.Background(k.Color(k.codeBgToken())), style.Padding(8, 10)).Children(func() {
				k.HighlightedText(it.Text, it.Highlight, HighlightTextProps{
					FontSize:  11,
					TextColor: k.codeInk(),
					Monospace: true,
					MaxLines:  4,
					OnDark:    true,
				})
			})
		case it.Kind == KindFile || it.Kind == KindFolder:
			k.gridFileBody(it)
		default:
			trimmedTitle := strings.TrimSpace(it.Title)
			trimmedText := strings.TrimSpace(it.Text)
			isShort := trimmedText == "" || trimmedText == trimmedTitle ||
				(!strings.Contains(trimmedText, "\n") && len([]rune(trimmedText)) <= 56 && strings.HasPrefix(trimmedText, trimmedTitle))
			if isShort {
				display := trimmedText
				if display == "" {
					display = trimmedTitle
				}
				k.HighlightedText(display, it.Highlight, HighlightTextProps{
					FontSize:   13,
					FontWeight: 500,
					TextColor:  k.Color("text-primary"),
					MaxLines:   4,
				})
			} else {
				excerpt := stripLeadingTitle(trimmedText, trimmedTitle)
				if trimmedTitle != "" {
					k.HighlightedText(trimmedTitle, it.Highlight, HighlightTextProps{
						FontSize:   13,
						FontWeight: 600,
						TextColor:  k.Color("text-primary"),
						SingleLine: true,
					})
				}
				if excerpt != "" {
					k.HighlightedText(excerpt, it.Highlight, HighlightTextProps{
						FontSize:  12,
						TextColor: k.Color("text-secondary"),
						MaxLines:  3,
					})
				}
			}
		}
	})
}

func (k Kit) gridFileBody(it GridItem) {
	if it.Title != "" {
		k.HighlightedText(it.Title, it.Highlight, HighlightTextProps{
			FontSize:   12.5,
			FontWeight: 600,
			TextColor:  k.Color("text-primary"),
			SingleLine: true,
		})
	}
	names := nonEmptyLines(it.Text)
	if len(names) == 0 {
		return
	}
	ui.Column().Key("files").Style(style.Gap(4)).Children(func() {
		limit := min(3, len(names))
		for idx := range limit {
			name := names[idx]
			ext, ebg, efg := k.fileExtBadge(name, it.Kind == KindFolder)
			ui.Row().Key(idx).Style(style.Padding(3, 7), style.Radius(6), style.Gap(6), style.Align(style.Center), style.Background(k.Color("background-secondary-default"))).Children(func() {
				ui.Box().Key("ext").Style(style.Padding(1, 4), style.Radius(4), style.Background(ebg), style.NoShrink(true)).Children(func() {
					ui.Text(ext).Style(style.FontSize(9), style.FontWeight(700), style.TextColor(efg), style.SingleLine(true))
				})
				k.HighlightedText(name, it.Highlight, HighlightTextProps{
					FontSize:   11,
					TextColor:  k.Color("text-primary"),
					SingleLine: true,
				}).Style(style.MinWidth(0), style.Grow(1))
			})
		}
	})
}

func (k Kit) gridA1Footer(it GridItem) {
	meta := it.Meta
	if meta == "" {
		meta = it.Subtitle
	}
	ui.Row().Key("foot").Style(style.Padding(4, 11, 9, 11), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if meta != "" {
			if it.SourceIcon != nil {
				imageElement(it.SourceIcon).Fit(ui.Contain).Key("source-icon").Style(style.Width(14), style.Height(14), style.NoShrink(true)).AccessHidden(true)
			}
			ui.Text(meta).Key("meta").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		} else {
			ui.Spacer()
		}
		if len(it.Tags) > 0 {
			ui.Row().Key("tags").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				limit := min(2, len(it.Tags))
				for idx := range limit {
					tag := it.Tags[idx]
					ui.Row().Key(idx).Style(style.Height(18), style.Padding(0, 6, 0, 6), style.Radius(9), style.Gap(4), style.Align(style.Center), style.Background(k.Color("background-tertiary-default"))).Children(func() {
						ui.Box().Key("dot").Style(style.Width(5.5), style.Height(5.5), style.Radius(3), style.Background(k.SwatchColor(tag.Color)), style.NoShrink(true)).AccessHidden(true)
						ui.Text(tag.Label).Key("lbl").Style(style.FontSize(10), style.FontWeight(500), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
					})
				}
			})
		}
	})
}

func (k Kit) gridKindTint(kind ContentKind) (bg, ink style.Color) {
	switch kind {
	case KindCode:
		return k.TagTint("purple")
	case KindImage:
		return k.TagTint("green")
	case KindFile:
		return k.TagTint("orange")
	case KindFolder:
		return k.TagTint("purple")
	default:
		return k.Color("background-tertiary-default"), k.Color("text-secondary")
	}
}

func (k Kit) fileExtBadge(name string, folder bool) (ext string, bg, fg style.Color) {
	if folder {
		bg, fg = k.TagTint("purple")
		return "DIR", bg, fg
	}
	e := strings.TrimPrefix(strings.ToUpper(filepath.Ext(strings.TrimSpace(name))), ".")
	if e == "" {
		e = "FILE"
	} else if len(e) > 4 {
		e = e[:4]
	}
	switch e {
	case "PDF", "PPT", "PPTX":
		bg, fg = k.TagTint("orange")
	case "CSV", "XLS", "XLSX":
		bg, fg = k.TagTint("green")
	case "PNG", "JPG", "JPEG", "SVG", "WEBP":
		bg, fg = k.TagTint("blue")
	case "ZIP", "TAR", "GZ", "JSON", "MP4", "MOV", "M4V", "WEBM", "MKV", "AVI":
		bg, fg = k.TagTint("purple")
	default:
		bg, fg = k.Color("background-tertiary-default"), k.Color("text-secondary")
	}
	return e, bg, fg
}

func defaultKindLabel(kind ContentKind) string {
	switch kind {
	case KindCode:
		return "Code"
	case KindImage:
		return "Image"
	case KindFile:
		return "File"
	case KindFolder:
		return "Folder"
	default:
		return "Text"
	}
}

func splitLinkPreview(raw string) (host, path string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", strings.TrimSpace(raw)
	}
	host = strings.TrimPrefix(u.Host, "www.")
	path = u.RequestURI()
	if path == "/" {
		path = ""
	}
	return host, path
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func stripLeadingTitle(text, title string) string {
	if title == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && strings.TrimSpace(lines[0]) == title {
		return strings.TrimSpace(strings.Join(lines[1:], "\n"))
	}
	return text
}

func (k Kit) thumbToken() string {
	return "background-tertiary-default"
}

func (k Kit) codeBgToken() string {
	return "accent-950"
}

func (k Kit) codeInk() style.Color { return k.Color("text-white") }

// gridRange 把选区设为 anchor..to（含）。
func (s *ListState) gridRange(from, to int) {
	if from < 0 || from >= len(s.grid.ids) {
		from = to
	}
	lo, hi := min(from, to), max(from, to)
	s.sel.Clear()
	for j := lo; j <= hi && j < len(s.grid.ids); j++ {
		s.sel.Add(s.grid.ids[j])
	}
}

// gridKeys 处理二维方向键、Home/End、全选、Enter、删除。
func (k Kit) gridKeys(e ui.Element, st *ListState, p GroupedGridProps, cols int) {
	e.OnKey(func(ev ui.KeyEvent) bool {
		n := len(p.Items)
		if n == 0 {
			return false
		}
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyA {
			st.begin()
			st.sel.Replace(st.grid.ids...)
			st.selectionChanged()
			st.notify()
			return true
		}
		if ev.Mods == 0 && ev.Key == ui.KeyEnter && st.cur >= 0 && st.cur < n {
			st.begin()
			st.activated, st.activatedB = st.grid.ids[st.cur], true
			st.notify()
			return true
		}
		if ev.Mods != 0 && ev.Mods != ui.Shift {
			return false
		}
		base, to := max(st.cur, 0), 0
		switch ev.Key {
		case ui.KeyRight:
			if st.cur >= 0 {
				to = base + 1
			}
		case ui.KeyLeft:
			to = base - 1
		case ui.KeyDown:
			if st.cur >= 0 {
				to = base + cols
			}
		case ui.KeyUp:
			to = base - cols
		case ui.KeyHome:
		case ui.KeyEnd:
			to = n - 1
		default:
			return false
		}
		st.begin()
		to = min(max(to, 0), n-1)
		if ev.Mods == ui.Shift {
			st.gridRange(st.grid.anchor, to)
		} else {
			st.sel.Replace(st.grid.ids[to])
			st.grid.anchor = to
		}
		st.cur = to
		st.scrollRow(st.grid.rowOf[to], 0)
		st.selectionChanged()
		st.notify()
		return true
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// visibleGrid 记录可见条目区间、翻页请求与“滚到末尾”边沿。
func (s *ListState) visibleGrid(n int, loaded [2]int, rows []ggRow, off int) {
	if n == 0 {
		s.first, s.last = 0, -1
		return
	}
	f, l := s.visibleRows()
	l--
	s.first, s.last = off, off
	for i := f; i <= l && i < n; i++ {
		if rows[i].first >= 0 {
			s.first = off + rows[i].first
			break
		}
	}
	for i := l; i >= f && i >= 0; i-- {
		if i < n && rows[i].first >= 0 {
			s.last = off + rows[i].first + rows[i].n - 1
			break
		}
	}
	if loaded[1] > loaded[0] {
		if f < loaded[0] {
			s.nav = NavNewer
		} else if l >= loaded[1] {
			s.nav = NavOlder
		}
	}
	near := l >= n-1-1
	s.endReached = near && !s.endWas
	s.endWas = near
}
