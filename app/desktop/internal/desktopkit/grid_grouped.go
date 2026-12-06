package desktopkit

import (
	"math"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// gridSel 是 GroupedGrid 的专有状态（嵌在 ListState 里）。
type gridSel struct {
	cols   int
	width  float32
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
	ColorSwatch *ui.Color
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
	Size   float32
	Menu   func(ids []string) []MenuEntry
	Footer func()
}

type ggRow struct {
	header int // >=0：分组头（Groups 下标）
	first  int // 卡片行：首个条目序号；-1 为占位
	n      int
}

// GroupedGrid 是分组的语义卡片网格（方案 A1：顶部来源应用锚点 + 内容语义画布）。
func (k Kit) GroupedGrid(c *ui.Context, st *ListState, p GroupedGridProps) ui.Element {
	st.begin()
	g := &st.grid
	size := float32(math.Max(0, math.Min(1, float64(p.Size))))
	cardMin := 148 + 96*size
	gap := float32(12)
	width := g.width
	if width <= 0 {
		width = 640
	}
	cols := max(1, int(math.Floor(float64((width+gap)/(cardMin+gap)))))
	g.cols = cols
	cardH := 154 + 56*size
	if g.cols == 0 {
		g.cols = 1
	}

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

	keys := make([]string, len(rows))
	for i, r := range rows {
		switch {
		case r.header >= 0:
			keys[i] = "\x00h" + p.Groups[r.header].ID
		case r.first >= 0:
			keys[i] = "\x00c" + p.Items[r.first].ID
		default:
			keys[i] = "\x00hole" + itoaPos(i)
		}
	}
	st.ids = nil
	if st.rowOf == nil {
		st.rowOf = map[string]int{}
	}
	clear(st.rowOf)
	for i, it := range p.Items {
		st.rowOf[it.ID] = i
	}
	st.applyPendingSelection()
	st.list.Selected, st.list.Selection = nil, nil
	st.list.Key = func(i int) any {
		if i >= 0 && i < len(keys) {
			return keys[i]
		}
		return i
	}
	st.list.Header = func(i int) bool { return i >= 0 && i < len(rows) && rows[i].header >= 0 }
	st.list.Label = nil
	reveal := p.Viewport != nil && p.Viewport.Reveal != "" && p.Viewport.Reveal != st.vpReveal
	st.vpCommands(p.Viewport)
	if reveal {
		if i, ok := st.rowOf[p.Viewport.Reveal]; ok {
			st.list.ScrollIntoView(g.rowOf[i])
		}
	}
	st.applyPendingScroll(func(id string) (int, bool) {
		if i, ok := st.rowOf[id]; ok && i >= 0 && i < len(g.rowOf) {
			return g.rowOf[i], true
		}
		return 0, false
	})
	if st.cur >= len(p.Items) {
		st.cur = len(p.Items) - 1
	}
	g.hover = ""

	shell := ui.Column(c)
	shell.Children(func() {
		restore := k.withListTheme(c)
		const gridPadX = float32(16)
		e := scrollingIndicator(c, ui.List(c, &st.list, len(rows))).Rows(func(r ui.ListRow) {
			row := rows[r.Index]
			rc := r.Context
			switch {
			case row.header >= 0:
				k.gridGroupHeader(rc, p.Groups[row.header])
			default:
				k.gridCardRow(rc, st, p, row, cols, cardH, gap)
			}
		})
		restore()
		e.Label(p.Label).Grow(1).Padding(0, gridPadX, 0, gridPadX).Focusable()
		e.Multiselectable(true)
		g.width = max(e.Bounds().W-2*gridPadX, 0)
		k.gridKeys(e, st, p, cols)
		st.gridSettle(e)
		st.visibleGrid(len(rows), [2]int{loLoaded, hiLoaded}, rows, off)
		k.listContextMenu(c, e, st, p.Menu, g.hover)
		if p.Footer != nil {
			k.GroupedListFooter(c, p.Footer)
		}
	})
	return shell.Grow(1)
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
func (k Kit) gridGroupHeader(c *ui.Context, g ListGroup) {
	lk := k.listLook()
	h := ui.Row(c).AlignItems(ui.Center).Gap(8).Height(lk.headerH).Background(k.surfaceSolid())
	h.Role(ui.RoleNone)
	h.Children(func() {
		ui.Text(c, g.Title).FontSize(lk.titleSize - 1).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
		if g.Detail != "" {
			ui.Text(c, g.Detail).FontSize(lk.metaSize).TextColor(k.Color("text-secondary")).SingleLine()
		}
		ui.Spacer(c)
		if g.Trailing != "" {
			ui.Text(c, g.Trailing).FontSize(lk.metaSize).TextColor(k.Color("text-secondary")).SingleLine()
		}
	})
}

// gridCardRow 画一行卡片（cols 张，不足补空位使卡片等宽）。
func (k Kit) gridCardRow(c *ui.Context, st *ListState, p GroupedGridProps, row ggRow, cols int, cardH, gap float32) {
	r := ui.Row(c).Gap(gap).PaddingY(gap / 2).AlignItems(ui.Stretch).Role(ui.RoleNone)
	r.Children(func() {
		if row.first < 0 { // 占位行
			for j := 0; j < cols; j++ {
				ui.Box(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Height(cardH)
			}
			return
		}
		for j := 0; j < row.n; j++ {
			i := row.first + j
			k.gridCard(c.Key(p.Items[i].ID), st, p.Items[i], i, cardH)
		}
		for j := row.n; j < cols; j++ {
			ui.Box(c.Key("pad" + itoaPos(j))).Grow(1).Basis(0).MinWidth(0)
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

func (k Kit) gridCard(c *ui.Context, st *ListState, it GridItem, i int, cardH float32) {
	selected := st.sel.Has(it.ID)
	immersiveLink := isImmersiveLinkCard(it)
	immersiveTextLink := isImmersiveTextLinkCard(it)
	immersiveVideo := isImmersiveVideoCard(it)
	darkCanvas := immersiveLink || immersiveVideo
	rad := float32(12)

	surface := k.CardSurface()
	// Paint text-only previews on the card surface to avoid a second full-card fill.
	switch {
	case immersiveTextLink && k.Dark:
		surface = ui.RGB(21, 26, 38)
	case immersiveTextLink:
		surface = ui.RGB(248, 250, 254)
	case immersiveVideo && !immersiveLink:
		surface = ui.RGB(24, 19, 44)
	case selected:
		alpha := float32(.06)
		if k.Dark {
			alpha = .13
		}
		surface = k.Color("accent-500").Alpha(alpha).Over(surface)
	}
	card := ui.Column(c).Grow(1).Basis(0).MinWidth(0).Height(cardH).Radius(rad).Clip().
		Background(surface).Label(it.Title)
	card.Role(ui.RoleListItem)
	card.AccessSelected(selected)

	border := k.Color("separator-border")
	if darkCanvas {
		if k.Dark {
			border = ui.RGBA(255, 255, 255, .14)
		} else {
			border = ui.RGBA(0, 0, 0, .12)
		}
	}
	rawHovered := card.Hovered()
	if rawHovered {
		st.grid.hover = it.ID
	}
	hovered := rawHovered && !st.menuOpen
	if hovered {
		if !selected {
			if darkCanvas {
				if k.Dark {
					border = ui.RGBA(255, 255, 255, .30)
				} else {
					border = ui.RGBA(0, 0, 0, .24)
				}
			} else if immersiveTextLink {
				border = k.Color("border-button-hover")
			} else {
				card.Background(k.Color("background-primary-hover").MixOklab(surface, .55))
				border = k.Color("border-button-hover")
			}
		}
	}
	card.Border(1, border)

	ring := k.Color("accent-500")
	card.DrawOver(func(p *ui.Painter, rc ui.Rect) {
		if selected {
			p.Stroke(rc, ring, rad, 1.8)
		}
	})

	qaReserve := gridQAReserve(it, hovered)
	actionConsumed := false
	card.Children(func() {
		switch {
		case it.Kind == KindImage || it.Media != nil || it.ImageLoading:
			k.gridImageBody(c, it)
			k.gridA1Footer(c, it)
		case immersiveLink:
			k.gridImmersiveLinkCard(c, it, hovered, qaReserve > 0)
		case immersiveTextLink:
			k.gridImmersiveTextLinkCard(c, it, cardH, qaReserve)
		case immersiveVideo:
			k.gridImmersiveVideoCard(c, it, cardH, hovered, qaReserve)
		default:
			k.gridA1Header(c, it, qaReserve)
			k.gridSemanticBody(c, it)
			k.gridA1Footer(c, it)
		}

		if it.Badges != nil {
			badges := ui.Row(c.Key("badges")).Absolute().Top(6).Right(6).Gap(4)
			badges.Children(it.Badges)
		}
		if hovered && (it.OnCopy != nil || it.OnPin != nil) {
			pillBg := k.Color("background-primary-default").Alpha(.95)
			qa := ui.Row(c.Key("qa")).Absolute().Top(5).Right(8).Padding(2).Gap(2).Radius(7).
				Background(pillBg).Border(1, k.Color("border-button-default")).ZIndex(4)
			k.shadowed(qa, "xs")
			qa.Children(func() {
				if it.OnCopy != nil {
					lbl := it.CopyLabel
					if lbl == "" {
						lbl = "Copy"
					}
					b := ui.ButtonBase(c.Key("copy")).Size(22, 22).Radius(5.5).Center().Label(lbl).Tooltip(lbl).TabStop(false)
					ic := k.Color("text-secondary")
					if b.Hovered() {
						b.Background(k.Color("background-secondary-hover"))
						ic = k.Color("text-primary")
					}
					b.Children(func() { k.Icon(c, IconCopy, 12.5).TextColor(ic) })
					if b.Clicked() {
						actionConsumed = true
						it.OnCopy()
					}
				}
				if it.OnPin != nil {
					lbl := it.PinLabel
					if lbl == "" {
						lbl = "Pin"
					}
					b := ui.ButtonBase(c.Key("pin")).Size(22, 22).Radius(5.5).Center().Label(lbl).Tooltip(lbl).TabStop(false)
					ic := k.Color("text-secondary")
					if it.Pinned {
						ic = k.Color("status-orange-text")
					}
					if b.Hovered() {
						b.Background(k.Color("background-secondary-hover"))
						if !it.Pinned {
							ic = k.Color("text-primary")
						}
					}
					b.Children(func() { k.Icon(c, IconPin, 12.5).TextColor(ic) })
					if b.Clicked() {
						actionConsumed = true
						it.OnPin()
					}
				}
			})
		}
	})

	// 点击选择：普通点击单选，平台修饰键加/减，Shift 选区间。
	if !actionConsumed && card.Clicked() {
		mods := card.ClickModifiers()
		switch {
		case mods&ui.Shift != 0:
			st.gridRange(st.grid.anchor, i)
		case mods&ui.Cmd != 0 || mods&ui.Ctrl != 0:
			if st.sel.Has(it.ID) {
				st.sel.Remove(it.ID)
			} else {
				st.sel.Add(it.ID)
			}
			st.grid.anchor = i
		default:
			st.sel.Clear()
			st.sel.Add(it.ID)
			st.grid.anchor = i
		}
		st.cur = i
		st.clicked, st.clickedB = it.ID, true
	}
	if !actionConsumed && card.DoubleClicked() {
		st.activated, st.activatedB = it.ID, true
	}
}

func (k Kit) gridA1Header(c *ui.Context, it GridItem, qaReserve float32) {
	hideTrailing := qaReserve > 0
	padRight := float32(11)
	if qaReserve > padRight {
		padRight = qaReserve
	}
	ui.Row(c.Key("head")).Height(34).Padding(6, padRight, 4, 11).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if it.SourceAppName != "" {
			ui.Row(c.Key("src-app")).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
				if it.SourceAppIcon != nil {
					ui.Image(c.Key("app-icon"), it.SourceAppIcon).Size(18, 18).Radius(4.5).Fit(ui.Contain).Shrink(0).AccessHidden(true)
				} else {
					ui.Box(c.Key("app-fallback")).Size(18, 18).Radius(4.5).Background(k.Color("background-tertiary-default")).Center().Shrink(0).AccessHidden(true).Children(func() {
						k.Icon(c, IconPackage, 11).TextColor(k.Color("text-secondary"))
					})
				}
				ui.Text(c.Key("app-name"), it.SourceAppName).FontSize(11.5).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine().MinWidth(0).Shrink(1)
				if it.KindLabel != "" {
					ui.Text(c.Key("kind-dot"), "· "+it.KindLabel).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
				}
			})
		} else {
			k.gridA1KindPill(c, it)
			ui.Spacer(c)
		}
		if !hideTrailing {
			ui.Row(c.Key("trail")).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
				if it.Pinned {
					k.Icon(c.Key("pin"), IconPin, 11.5).TextColor(k.Color("status-orange-text"))
				}
				if it.Time != "" {
					ui.Text(c.Key("time"), it.Time).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine()
				}
			})
		}
	})
}

func (k Kit) gridA1KindPill(c *ui.Context, it GridItem) {
	bg, fg := k.gridHeaderKindTint(it)
	label := it.KindLabel
	if label == "" {
		label = defaultKindLabel(it.Kind)
	}
	ui.Row(c.Key("kind-pill")).Height(20).PaddingX(6.5).Radius(6).Gap(4).AlignItems(ui.Center).Background(bg).Shrink(0).Children(func() {
		switch {
		case it.VideoPreview != nil:
			drawPlayGlyph(c.Key("ico"), 9, fg)
		case it.LinkTitle != "" || it.LinkDescription != "":
			k.Icon(c, IconLink, 10.5).TextColor(fg)
		default:
			k.Icon(c, kindIcon(it.Kind), 11).TextColor(fg)
		}
		ui.Text(c.Key("kl"), label).FontSize(10.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

func (k Kit) gridHeaderKindTint(it GridItem) (bg, ink ui.Color) {
	switch {
	case it.VideoPreview != nil:
		return k.TagTint("purple")
	case it.LinkTitle != "" || it.LinkDescription != "":
		return k.TagTint("blue")
	default:
		return k.gridKindTint(it.Kind)
	}
}

func drawPlayGlyph(c *ui.Context, size float32, color ui.Color) {
	ui.Box(c).Size(size, size).Shrink(0).AccessHidden(true).Draw(func(pt *ui.Painter, r ui.Rect) {
		var path ui.Path
		path.MoveTo(r.X+r.W*0.24, r.Y+r.H*0.14)
		path.LineTo(r.X+r.W*0.86, r.Y+r.H*0.50)
		path.LineTo(r.X+r.W*0.24, r.Y+r.H*0.86)
		path.Close()
		pt.FillPath(&path, color)
	})
}

func (k Kit) gridImageBody(c *ui.Context, it GridItem) {
	wrap := ui.Box(c.Key("img-wrap")).Grow(1).Basis(0).MinHeight(0).Clip().Background(k.Color(k.thumbToken()))
	tf := ui.Local(wrap, "grid-img-fade", func() thumbFadeState { return thumbFadeState{} })
	hasMedia := it.Media != nil
	if !tf.initialized || tf.lastID != it.ID {
		tf.initialized = true
		tf.lastID = it.ID
		tf.hadImage = hasMedia
		wrap.Jump("gimg-a", 1)
	} else if !tf.hadImage && hasMedia {
		tf.hadImage = true
		wrap.Jump("gimg-a", 0)
	}
	alpha := wrap.AnimateTo("gimg-a", 1, ui.Animation{
		Duration:  140 * time.Millisecond,
		Ease:      ui.EaseOut,
		NonMotion: true,
	})
	wrap.Children(func() {
		if it.Media != nil {
			holder := ui.Box(c.Key("media-box")).Fill()
			if alpha < 0.999 {
				holder.Opacity(alpha)
			}
			holder.Children(it.Media)
		} else if it.ImageLoading {
			k.ShimmerBox(c.Key("img-skel"), 0).Fill()
		} else {
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				k.Icon(c, IconImage, 24).TextColor(k.Color("text-secondary"))
			})
		}
		if it.SourceAppName != "" {
			pillBg := k.Color("background-primary-default").Alpha(.9)
			badge := ui.Row(c.Key("img-app")).Absolute().Top(8).Left(8).Padding(3, 8, 3, 4).Radius(8).Gap(5).
				AlignItems(ui.Center).Background(pillBg).ZIndex(2)
			k.shadowed(badge, "xs")
			badge.Children(func() {
				if it.SourceAppIcon != nil {
					ui.Image(c.Key("ico"), it.SourceAppIcon).Size(15, 15).Radius(3.5).Fit(ui.Contain).Shrink(0).AccessHidden(true)
				} else {
					k.Icon(c, IconPackage, 12).TextColor(k.Color("text-secondary"))
				}
				ui.Text(c.Key("nm"), it.SourceAppName).FontSize(10.5).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
			})
		}
		if it.Pinned {
			pinBg := k.Color("background-primary-default").Alpha(.9)
			ui.Box(c.Key("img-pin")).Absolute().Bottom(7).Right(7).Size(22, 22).Radius(6).Center().Background(pinBg).ZIndex(2).Children(func() {
				k.Icon(c, IconPin, 11).TextColor(k.Color("status-orange-text"))
			})
		}
	})
	ui.Row(c.Key("img-cap")).Padding(6, 11, 0, 11).Gap(6).AlignItems(ui.Baseline).Shrink(0).Children(func() {
		k.HighlightedText(c.Key("title"), it.Title, it.Highlight, HighlightTextProps{
			FontSize:   12.5,
			FontWeight: 600,
			TextColor:  k.Color("text-primary"),
			SingleLine: true,
		}).Grow(1).MinWidth(0)
		if it.Time != "" {
			ui.Text(c.Key("time"), it.Time).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
		}
	})
}

func (k Kit) gridImmersiveLinkCard(c *ui.Context, it GridItem, hovered, hideTrailing bool) {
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
	ui.Box(c.Key("og-bg")).Absolute().Fill().PassThrough().AccessHidden(true).Children(func() {
		imgEl := ui.Image(c.Key("og-img"), it.LinkImage).Fill().Fit(ui.Cover).Label(cardTitle)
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
	ui.Box(c.Key("og-scrim")).Absolute().Fill().PassThrough().AccessHidden(true).
		LinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(10, 12, 16, .52), At: 0},
				{Color: ui.RGBA(10, 12, 16, windowAlpha), At: .26},
				{Color: ui.RGBA(10, 12, 16, .42), At: .48},
				{Color: ui.RGBA(10, 12, 16, .84), At: .68},
				{Color: ui.RGBA(10, 12, 16, .95), At: 1},
			},
		})

	// Layer 2: floating site badge + time at top, editorial title/summary/meta at bottom.
	ui.Column(c.Key("og-fg")).Grow(1).Basis(0).MinHeight(0).ZIndex(1).Children(func() {
		ui.Row(c.Key("og-head")).Padding(9, 10, 0, 10).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if siteLabel != "" || it.LinkFavicon != nil {
				ui.Row(c.Key("host")).Height(22).Padding(0, 8, 0, 5).Radius(999).Gap(5).
					AlignItems(ui.Center).Shrink(1).MinWidth(0).
					Background(ui.RGBA(12, 14, 18, .62)).Border(1, ui.RGBA(255, 255, 255, .16)).Children(func() {
					if it.LinkFavicon != nil {
						ui.Image(c.Key("fav"), it.LinkFavicon).Size(13, 13).Radius(3).Shrink(0).Fit(ui.Contain).Label(siteLabel)
					} else {
						k.Icon(c.Key("fav-ico"), IconLink, 10.5).TextColor(ui.RGB(147, 197, 253)).Shrink(0)
					}
					if siteLabel != "" {
						k.HighlightedText(c.Key("h"), siteLabel, it.Highlight, HighlightTextProps{
							FontSize:   10.5,
							FontWeight: 600,
							TextColor:  ui.RGBA(255, 255, 255, .94),
							SingleLine: true,
							OnDark:     true,
						}).MinWidth(0)
					}
				})
			}
			ui.Spacer(c)
			if !hideTrailing && (it.Pinned || it.Time != "") {
				ui.Row(c.Key("trail")).Height(20).PaddingX(6.5).Radius(999).Gap(4).
					AlignItems(ui.Center).Shrink(0).
					Background(ui.RGBA(12, 14, 18, .54)).Border(1, ui.RGBA(255, 255, 255, .12)).Children(func() {
					if it.Pinned {
						k.Icon(c.Key("pin"), IconPin, 10.5).TextColor(k.Color("status-orange-text"))
					}
					if it.Time != "" {
						ui.Text(c.Key("time"), it.Time).FontSize(10).FontWeight(500).
							TextColor(ui.RGBA(255, 255, 255, .86)).SingleLine()
					}
				})
			}
		})

		ui.Spacer(c)

		ui.Column(c.Key("og-content")).Padding(0, 11, 9, 11).Gap(2.5).Shrink(0).Children(func() {
			if cardTitle != "" {
				titleProps := HighlightTextProps{
					FontSize:   13,
					FontWeight: 600,
					TextColor:  ui.RGB(255, 255, 255),
					OnDark:     true,
				}
				if it.LinkDescription != "" {
					titleProps.SingleLine = true
				} else {
					titleProps.MaxLines = 2
				}
				k.HighlightedText(c.Key("t"), cardTitle, it.Highlight, titleProps).
					TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, .45))
			}
			if it.LinkDescription != "" {
				k.HighlightedText(c.Key("description"), it.LinkDescription, it.Highlight, HighlightTextProps{
					FontSize:   11,
					TextColor:  ui.RGBA(255, 255, 255, .78),
					SingleLine: true,
					OnDark:     true,
				})
			}
			if meta != "" || len(it.Tags) > 0 {
				ui.Row(c.Key("foot")).Padding(4, 0, 0, 0).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					if meta != "" {
						if it.SourceIcon != nil {
							ui.Image(c.Key("source-icon"), it.SourceIcon).Size(13, 13).Fit(ui.Contain).Shrink(0).AccessHidden(true)
						}
						ui.Text(c.Key("meta"), meta).FontSize(10).TextColor(ui.RGBA(255, 255, 255, .62)).SingleLine().Grow(1).MinWidth(0)
					} else {
						ui.Spacer(c)
					}
					if len(it.Tags) > 0 {
						ui.Row(c.Key("tags")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
							limit := min(2, len(it.Tags))
							for idx := range limit {
								tag := it.Tags[idx]
								ui.Row(c.Key(idx)).Height(17).PaddingX(6).Radius(9).Gap(4).AlignItems(ui.Center).
									Background(ui.RGBA(255, 255, 255, .15)).Children(func() {
									ui.Box(c.Key("dot")).Size(5, 5).Radius(2.5).Background(k.SwatchColor(tag.Color)).Shrink(0).AccessHidden(true)
									ui.Text(c.Key("lbl"), tag.Label).FontSize(9.5).FontWeight(500).TextColor(ui.RGBA(255, 255, 255, .90)).SingleLine()
								})
							}
						})
					}
				})
			}
		})
	})
}

func (k Kit) gridImmersiveTextLinkCard(c *ui.Context, it GridItem, cardH, qaReserve float32) {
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
	ui.Column(c.Key("link-fg")).Grow(1).Basis(0).MinHeight(0).ZIndex(1).Children(func() {
		k.gridImmersiveLinkTop(c, it, siteLabel, blueFg, padRight, qaReserve == 0)
		k.gridImmersiveLinkBody(c, it, cardTitle, path, cardH)
		k.gridImmersiveLinkFooter(c, it)
	})
}

func (k Kit) gridImmersiveLinkTop(c *ui.Context, it GridItem, siteLabel string, blueFg ui.Color, padRight float32, showTrailing bool) {
	pillBg := ui.RGBA(255, 255, 255, .86)
	pillBorder := blueFg.Alpha(.18)
	if k.Dark {
		pillBg = ui.RGBA(255, 255, 255, .09)
		pillBorder = ui.RGBA(255, 255, 255, .14)
	}
	ui.Row(c.Key("link-head")).Padding(9, padRight, 0, 11).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if siteLabel != "" || it.LinkFavicon != nil {
			ui.Row(c.Key("host")).Height(22).Padding(0, 8, 0, 5).Radius(999).Gap(5).
				AlignItems(ui.Center).Shrink(1).MinWidth(0).
				Background(pillBg).Border(1, pillBorder).Children(func() {
				if it.LinkFavicon != nil {
					ui.Image(c.Key("fav"), it.LinkFavicon).Size(13, 13).Radius(3).Shrink(0).Fit(ui.Contain).Label(siteLabel)
				} else {
					k.Icon(c.Key("fav-ico"), IconLink, 10.5).TextColor(blueFg).Shrink(0)
				}
				if siteLabel != "" {
					k.HighlightedText(c.Key("h"), siteLabel, it.Highlight, HighlightTextProps{
						FontSize:   10.5,
						FontWeight: 600,
						TextColor:  blueFg,
						SingleLine: true,
					}).MinWidth(0)
				}
			})
		}
		ui.Spacer(c)
		if showTrailing && (it.Pinned || it.Time != "") {
			ui.Row(c.Key("trail")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				if it.Pinned {
					k.Icon(c.Key("pin"), IconPin, 11).TextColor(k.Color("status-orange-text"))
				}
				if it.Time != "" {
					ui.Text(c.Key("time"), it.Time).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine()
				}
			})
		}
	})
}

func (k Kit) gridImmersiveLinkBody(c *ui.Context, it GridItem, cardTitle, path string, cardH float32) {
	padTop := float32(8)
	if cardH >= 175 {
		padTop = 10
	}
	ui.Column(c.Key("link-body")).Grow(1).MinHeight(0).Padding(padTop, 12, 4, 12).Gap(4.5).Clip().Children(func() {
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
			k.HighlightedText(c.Key("t"), cardTitle, it.Highlight, titleProps).Shrink(0)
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
			k.HighlightedText(c.Key("u"), desc, it.Highlight, HighlightTextProps{
				FontSize:  descSize,
				TextColor: descColor,
				Monospace: mono,
				MaxLines:  maxLines,
			})
		}
	})
}

func (k Kit) gridImmersiveLinkFooter(c *ui.Context, it GridItem) {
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
	ui.Row(c.Key("foot")).Padding(4, 12, 9, 12).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if meta != "" {
			switch {
			case it.SourceAppIcon != nil:
				ui.Image(c.Key("app-icon"), it.SourceAppIcon).Size(13, 13).Radius(3).Fit(ui.Contain).Shrink(0).AccessHidden(true)
			case it.SourceIcon != nil:
				ui.Image(c.Key("source-icon"), it.SourceIcon).Size(13, 13).Fit(ui.Contain).Shrink(0).AccessHidden(true)
			}
			ui.Text(c.Key("meta"), meta).FontSize(10).TextColor(k.Color("text-tertiary")).SingleLine().Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}
		if len(it.Tags) > 0 {
			ui.Row(c.Key("tags")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				limit := min(2, len(it.Tags))
				for idx := range limit {
					tag := it.Tags[idx]
					ui.Row(c.Key(idx)).Height(17).PaddingX(6).Radius(9).Gap(4).AlignItems(ui.Center).
						Background(k.Color("background-tertiary-default")).Children(func() {
						ui.Box(c.Key("dot")).Size(5, 5).Radius(2.5).Background(k.SwatchColor(tag.Color)).Shrink(0).AccessHidden(true)
						ui.Text(c.Key("lbl"), tag.Label).FontSize(9.5).FontWeight(500).TextColor(k.Color("text-secondary")).SingleLine()
					})
				}
			})
		}
	})
}

func (k Kit) gridImmersiveVideoCard(c *ui.Context, it GridItem, cardH float32, hovered bool, qaReserve float32) {
	vp := it.VideoPreview
	padRight := max(float32(10), qaReserve)
	ui.Column(c.Key("video-fg")).Grow(1).Basis(0).MinHeight(0).ZIndex(1).Children(func() {
		k.gridImmersiveVideoTop(c, it, vp, padRight, qaReserve == 0)
		k.gridImmersiveVideoCenter(c, cardH, hovered)
		k.gridImmersiveVideoBottom(c, it, vp)
	})
}

func (k Kit) gridImmersiveVideoTop(c *ui.Context, it GridItem, vp *GridVideoPreview, padRight float32, showTrailing bool) {
	ui.Row(c.Key("video-head")).Padding(9, padRight, 0, 10).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
		if vp.Container != "" {
			ui.Box(c.Key("cont")).Height(20).PaddingX(7).Radius(999).Center().Shrink(0).
				Background(ui.RGBA(255, 255, 255, .14)).Border(1, ui.RGBA(255, 255, 255, .20)).Children(func() {
				ui.Text(c, strings.ToUpper(vp.Container)).FontSize(9.5).FontWeight(700).Font("monospace").
					TextColor(ui.RGBA(255, 255, 255, .94)).SingleLine()
			})
		}
		badge := vp.Resolution
		if badge == "" && vp.Portrait {
			badge = vp.RatioLabel
		}
		if badge != "" {
			ui.Box(c.Key("res")).Height(20).PaddingX(6.5).Radius(999).Center().Shrink(0).
				Background(ui.RGBA(168, 128, 255, .24)).Border(1, ui.RGBA(196, 165, 255, .30)).Children(func() {
				ui.Text(c, badge).FontSize(9.5).FontWeight(600).TextColor(ui.RGB(233, 213, 255)).SingleLine()
			})
		}
		ui.Spacer(c)
		if showTrailing && (it.Pinned || it.Time != "") {
			ui.Row(c.Key("trail")).Height(20).PaddingX(6.5).Radius(999).Gap(4).
				AlignItems(ui.Center).Shrink(0).
				Background(ui.RGBA(12, 14, 18, .44)).Border(1, ui.RGBA(255, 255, 255, .12)).Children(func() {
				if it.Pinned {
					k.Icon(c.Key("pin"), IconPin, 10.5).TextColor(k.Color("status-orange-text"))
				}
				if it.Time != "" {
					ui.Text(c.Key("time"), it.Time).FontSize(10).FontWeight(500).
						TextColor(ui.RGBA(255, 255, 255, .84)).SingleLine()
				}
			})
		}
	})
}

func (k Kit) gridImmersiveVideoCenter(c *ui.Context, cardH float32, hovered bool) {
	playSize := float32(36)
	if cardH >= 180 {
		playSize = 40
	}
	emblemBg := ui.RGBA(255, 255, 255, .16)
	emblemBorder := ui.RGBA(255, 255, 255, .34)
	if hovered {
		emblemBg = ui.RGBA(255, 255, 255, .24)
		emblemBorder = ui.RGBA(255, 255, 255, .48)
	}
	ui.Box(c.Key("stage")).Grow(1).MinHeight(40).FillWidth().Center().AccessHidden(true).Children(func() {
		ui.Box(c.Key("play-emblem")).Size(playSize, playSize).Radius(playSize/2).Center().
			Background(emblemBg).Border(1.2, emblemBorder).Children(func() {
			drawPlayGlyph(c.Key("play"), playSize*0.40, ui.RGB(255, 255, 255))
		})
	})
}

func (k Kit) gridImmersiveVideoBottom(c *ui.Context, it GridItem, vp *GridVideoPreview) {
	meta := it.Meta
	if meta == "" {
		meta = it.Subtitle
	}
	ui.Column(c.Key("video-content")).Padding(4, 11, 9, 11).Gap(2.5).Shrink(0).Children(func() {
		if it.Title != "" || vp.Duration != "" {
			ui.Row(c.Key("title-row")).Gap(6).AlignItems(ui.Center).Children(func() {
				if it.Title != "" {
					titleProps := HighlightTextProps{
						FontSize:   13,
						FontWeight: 600,
						TextColor:  ui.RGB(255, 255, 255),
						OnDark:     true,
					}
					if vp.SpecLine != "" || vp.Duration != "" {
						titleProps.SingleLine = true
					} else {
						titleProps.MaxLines = 2
					}
					k.HighlightedText(c.Key("t"), it.Title, it.Highlight, titleProps).Grow(1).MinWidth(0)
				}
				if vp.Duration != "" {
					ui.Box(c.Key("dur-badge")).Padding(1.5, 6).Radius(5).Shrink(0).
						Background(ui.RGBA(255, 255, 255, .15)).Border(1, ui.RGBA(255, 255, 255, .18)).Children(func() {
						ui.Text(c.Key("dur"), vp.Duration).FontSize(10.5).FontWeight(700).Font("monospace").
							TextColor(ui.RGB(255, 255, 255)).SingleLine()
					})
				}
			})
		}
		if vp.SpecLine != "" {
			k.HighlightedText(c.Key("spec"), vp.SpecLine, it.Highlight, HighlightTextProps{
				FontSize:   10.5,
				TextColor:  ui.RGBA(255, 255, 255, .74),
				SingleLine: true,
				OnDark:     true,
			})
		}
		if meta != "" || len(it.Tags) > 0 {
			k.gridImmersiveDarkFooter(c, it, meta)
		}
	})
}

func (k Kit) gridImmersiveDarkFooter(c *ui.Context, it GridItem, meta string) {
	ui.Row(c.Key("foot")).Padding(3, 0, 0, 0).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if meta != "" {
			if it.SourceIcon != nil {
				ui.Image(c.Key("source-icon"), it.SourceIcon).Size(13, 13).Fit(ui.Contain).Shrink(0).AccessHidden(true)
			}
			ui.Text(c.Key("meta"), meta).FontSize(10).TextColor(ui.RGBA(255, 255, 255, .58)).SingleLine().Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}
		if len(it.Tags) > 0 {
			ui.Row(c.Key("tags")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				limit := min(2, len(it.Tags))
				for idx := range limit {
					tag := it.Tags[idx]
					ui.Row(c.Key(idx)).Height(17).PaddingX(6).Radius(9).Gap(4).AlignItems(ui.Center).
						Background(ui.RGBA(255, 255, 255, .15)).Children(func() {
						ui.Box(c.Key("dot")).Size(5, 5).Radius(2.5).Background(k.SwatchColor(tag.Color)).Shrink(0).AccessHidden(true)
						ui.Text(c.Key("lbl"), tag.Label).FontSize(9.5).FontWeight(500).TextColor(ui.RGBA(255, 255, 255, .90)).SingleLine()
					})
				}
			})
		}
	})
}

func (k Kit) gridSemanticBody(c *ui.Context, it GridItem) {
	body := ui.Column(c.Key("body")).Grow(1).Basis(0).MinHeight(0).Padding(3, 11, 4, 11).Gap(4).Clip()
	body.Children(func() {
		switch {
		case it.ColorSwatch != nil:
			ui.Box(c.Key("color-swatch")).Grow(1).MinHeight(0).FillWidth().Radius(6).
				Border(1, k.Color("separator-border")).Background(*it.ColorSwatch).AccessHidden(true)
			k.Text(c.Key("color-value"), it.Text, TextProps{Role: RoleCallout, Monospace: true, Truncate: true})
		case it.VerificationCode != "":
			k.HighlightedText(c.Key("verification-code"), it.VerificationCode, it.Highlight, HighlightTextProps{
				FontSize: 20, FontWeight: 600, Monospace: true, SingleLine: true,
			})
		case it.Kind == KindCode:
			ui.Box(c.Key("code")).Grow(1).MinHeight(0).Radius(8).Clip().Background(k.Color(k.codeBgToken())).Padding(8, 10).Children(func() {
				k.HighlightedText(c, it.Text, it.Highlight, HighlightTextProps{
					FontSize:  11,
					TextColor: k.codeInk(),
					Monospace: true,
					MaxLines:  4,
					OnDark:    true,
				})
			})
		case it.Kind == KindFile || it.Kind == KindFolder:
			k.gridFileBody(c, it)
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
				k.HighlightedText(c.Key("short"), display, it.Highlight, HighlightTextProps{
					FontSize:   13,
					FontWeight: 500,
					TextColor:  k.Color("text-primary"),
					MaxLines:   4,
				})
			} else {
				excerpt := stripLeadingTitle(trimmedText, trimmedTitle)
				if trimmedTitle != "" {
					k.HighlightedText(c.Key("t"), trimmedTitle, it.Highlight, HighlightTextProps{
						FontSize:   13,
						FontWeight: 600,
						TextColor:  k.Color("text-primary"),
						SingleLine: true,
					})
				}
				if excerpt != "" {
					k.HighlightedText(c.Key("body-text"), excerpt, it.Highlight, HighlightTextProps{
						FontSize:  12,
						TextColor: k.Color("text-secondary"),
						MaxLines:  3,
					})
				}
			}
		}
	})
}

func (k Kit) gridFileBody(c *ui.Context, it GridItem) {
	if it.Title != "" {
		k.HighlightedText(c.Key("t"), it.Title, it.Highlight, HighlightTextProps{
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
	ui.Column(c.Key("files")).Gap(4).Children(func() {
		limit := min(3, len(names))
		for idx := range limit {
			name := names[idx]
			ext, ebg, efg := k.fileExtBadge(name, it.Kind == KindFolder)
			ui.Row(c.Key(idx)).Padding(3, 7).Radius(6).Gap(6).AlignItems(ui.Center).
				Background(k.Color("background-secondary-default")).Children(func() {
				ui.Box(c.Key("ext")).Padding(1, 4).Radius(4).Background(ebg).Shrink(0).Children(func() {
					ui.Text(c, ext).FontSize(9).FontWeight(700).TextColor(efg).SingleLine()
				})
				k.HighlightedText(c.Key("fn"), name, it.Highlight, HighlightTextProps{
					FontSize:   11,
					TextColor:  k.Color("text-primary"),
					SingleLine: true,
				}).MinWidth(0).Grow(1)
			})
		}
	})
}

func (k Kit) gridA1Footer(c *ui.Context, it GridItem) {
	meta := it.Meta
	if meta == "" {
		meta = it.Subtitle
	}
	ui.Row(c.Key("foot")).Padding(4, 11, 9, 11).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if meta != "" {
			if it.SourceIcon != nil {
				ui.Image(c.Key("source-icon"), it.SourceIcon).Size(14, 14).Fit(ui.Contain).Shrink(0).AccessHidden(true)
			}
			ui.Text(c.Key("meta"), meta).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine().Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}
		if len(it.Tags) > 0 {
			ui.Row(c.Key("tags")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				limit := min(2, len(it.Tags))
				for idx := range limit {
					tag := it.Tags[idx]
					ui.Row(c.Key(idx)).Height(18).PaddingX(6).Radius(9).Gap(4).AlignItems(ui.Center).
						Background(k.Color("background-tertiary-default")).Children(func() {
						ui.Box(c.Key("dot")).Size(5.5, 5.5).Radius(3).Background(k.SwatchColor(tag.Color)).Shrink(0).AccessHidden(true)
						ui.Text(c.Key("lbl"), tag.Label).FontSize(10).FontWeight(500).TextColor(k.Color("text-secondary")).SingleLine()
					})
				}
			})
		}
	})
}

func (k Kit) gridKindTint(kind ContentKind) (bg, ink ui.Color) {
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

func (k Kit) fileExtBadge(name string, folder bool) (ext string, bg, fg ui.Color) {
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

func (k Kit) codeInk() ui.Color { return k.Color("text-white") }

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
	n := len(p.Items)
	if n == 0 {
		return
	}
	if st.cur < 0 {
		st.cur = -1
	}
	move := func(to int, extend bool) {
		to = max(0, min(n-1, to))
		if extend {
			st.gridRange(st.grid.anchor, to)
		} else {
			st.sel.Clear()
			st.sel.Add(st.grid.ids[to])
			st.grid.anchor = to
		}
		st.cur = to
		st.list.ScrollIntoView(st.grid.rowOf[to])
	}
	for _, ext := range []bool{false, true} {
		var mods ui.Modifiers
		if ext {
			mods = ui.Shift
		}
		base := st.cur
		if base < 0 {
			base = 0
		}
		switch {
		case e.Shortcut(mods, ui.KeyRight):
			move(base+b2i(st.cur >= 0), ext)
		case e.Shortcut(mods, ui.KeyLeft):
			move(base-1, ext)
		case e.Shortcut(mods, ui.KeyDown):
			move(base+cols*b2i(st.cur >= 0), ext)
		case e.Shortcut(mods, ui.KeyUp):
			move(base-cols, ext)
		case e.Shortcut(mods, ui.KeyHome):
			move(0, ext)
		case e.Shortcut(mods, ui.KeyEnd):
			move(n-1, ext)
		}
	}
	if e.Shortcut(ui.Cmd, ui.KeyA) {
		st.sel.Clear()
		for _, id := range st.grid.ids {
			st.sel.Add(id)
		}
	}
	if e.Shortcut(0, ui.KeyEnter) && st.cur >= 0 && st.cur < n {
		st.activated, st.activatedB = st.grid.ids[st.cur], true
	}
	if k.deleteKey(e) {
		if sel := st.Selection(); len(sel) > 0 {
			st.deleted, st.deletedB = sel, true
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// gridSettle 在网格构建后计算选区变化。
func (s *ListState) gridSettle(e ui.Element) {
	s.ids = s.grid.ids
	if now := s.selKey(); now != s.prevSel {
		s.prevSel, s.changed = now, true
	}
}

// visibleGrid 记录可见条目区间、翻页请求与“滚到末尾”边沿。
func (s *ListState) visibleGrid(n int, loaded [2]int, rows []ggRow, off int) {
	if n == 0 {
		s.first, s.last = 0, -1
		return
	}
	f, l := s.list.Visible()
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
