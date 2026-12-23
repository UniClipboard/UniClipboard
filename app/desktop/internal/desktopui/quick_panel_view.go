package desktopui

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type qpPalette struct {
	background, foreground, muted, quiet, border, primary, white s.Color
	suggestionHighlight, onAccent                                s.Color
}

func (p *quickPanelState) palette() qpPalette {
	c := ui.Current()
	dark := c.Theme().Dark
	if p.theme != "system" {
		dark = p.theme == "dark"
	}
	k := desktopkit.Kit{Dark: dark, Colors: p.colors}
	return qpPalette{
		background:          k.Color("background-primary-default"),
		foreground:          k.Color("text-primary"),
		muted:               k.Color("background-tertiary-default"),
		quiet:               k.Color("text-secondary"),
		border:              k.Color("separator-border"),
		primary:             k.Color("accent-500"),
		white:               k.Color("text-white"),
		suggestionHighlight: k.Color("accent-600"),
		onAccent:            k.Color("text-on-accent"),
	}
}
func (p *quickPanelState) commandLabel() string {
	if p.commandLabelOverride != "" {
		return p.commandLabelOverride
	}
	if runtime.GOOS == "darwin" {
		return "⌘"
	}
	return "Ctrl+"
}
func qpKeycap(text string, a qpPalette) {
	ui.Row().Style(s.MinWidth(18), s.Height(18), s.Padding(0, 5, 0, 5), s.Radius(4), s.Background(a.muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(text).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(a.quiet), s.SingleLine(true))
	})
}
func (p *quickPanelState) panel() {
	p.renderPanel(nil)
}

func (p *quickPanelState) renderPanel(win *mygo.Window) {
	c := ui.Current()
	a := p.palette()
	k := desktopkit.Kit{Dark: p.theme == "dark" || (p.theme == "system" && c.Theme().Dark), Colors: p.colors}
	k.Apply()
	p.bindPanel(win)
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(a.background), s.TextColor(a.foreground))
	windowchrome.DecorateFloatingRoot(win, root, a.border, k.Dark, false)
	root.Children(func() {
		ui.Show(func() bool { p.observePanel(); return p.visible }, func() {
			if p.bottomUp {
				p.panelFooter(k, a)
				p.historyRows(k, a)
				p.searchRow(k, a)
			} else {
				p.searchRow(k, a)
				p.historyRows(k, a)
				p.panelFooter(k, a)
			}
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				ui.Text(p.tr("面板已关闭")).Style(s.FontSize(p.scaledPanelText(15)))
				ui.Button(p.tr("重新唤起")).OnClick(func() {
					p.visible = true
					p.search().clear(p.live.d)
					p.applySearch()
				})
			})
		})
	})
	p.recordPanelFrame(win)
}

func (p *quickPanelState) observePanel() { p.panelRevision().Get() }

func (p *quickPanelState) scaledPanelText(size float32) func() float32 {
	return func() float32 {
		p.observePanel()
		return size * zoomScale(p.textZoom)
	}
}

func (p *quickPanelState) panelLoading() bool {
	p.observePanel()
	return p.live.d.live.showForegroundLoading()
}

func (p *quickPanelState) panelSearchPending() bool {
	p.observePanel()
	return !p.queryDue.IsZero() || p.live.d.live.foregroundLoading
}

type qpIndexedEntry struct {
	index int
	entry qpEntry
}

func (p *quickPanelState) historyRows(k desktopkit.Kit, a qpPalette) {
	c := ui.Current()
	offset := ui.NewScrollState()
	elements := make(map[string]ui.Element)
	rememberRow := func(id string, el ui.Element) {
		elements[id] = el
		ui.OnCleanup(func() {
			if elements[id] == el {
				delete(elements, id)
			}
		})
	}
	type projection struct {
		first *qpEntry
		size  int
	}
	rows := ui.NewMemo(func() projection {
		p.observePanel()
		if len(p.rows) == 0 {
			return projection{}
		}
		return projection{&p.rows[0], len(p.rows)}
	})
	// Keep a single source for the keyed list, including replacement at the same length.
	rowsList := func() []qpIndexedEntry {
		source := rows.Get()
		items := make([]qpIndexedEntry, source.size)
		for i, e := range p.rows {
			items[i] = qpIndexedEntry{index: i, entry: e}
		}
		if p.bottomUp {
			slices.Reverse(items)
		}
		return items
	}
	stale := ui.NewMemo(p.panelSearchPending)
	scroll := k.Scroll().Key("history-scroll").TrackScroll(offset).Style(s.Grow(1), s.MinHeight(0))
	viewport := scroll.Size()
	scroll.Children(func() {
		opacity := ui.AnimateTo(func() float32 {
			if p.panelLoading() && len(p.rows) > 0 {
				return 0.76
			}
			return 1
		}, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true})
		body := ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Opacity(opacity.Get))
		if p.bottomUp {
			body.Style(s.MinHeight(func() float32 {
				if h := viewport.Get().Height; h > 0 {
					return h
				}
				return 0
			}), s.Justify(s.End))
		}
		body.Children(func() { p.renderPanelHistory(k, a, rowsList, stale.Get, rememberRow) })
	})
	type viewportChange struct {
		revision uint64
		viewport ui.Size
		input    ui.Size
		scroll   float32
		maxY     float32
	}
	postGeometry := false
	prevMaxY := float32(0)
	ui.Watch(func() viewportChange {
		var inputSize ui.Size
		if p.input.Valid() {
			inputSize = p.input.Size().Get()
		}
		return viewportChange{p.panelRevision().Get(), viewport.Get(), inputSize, offset.Y(), offset.MaxY()}
	}, func(_, _ viewportChange) {
		if postGeometry {
			return
		}
		postGeometry = true
		c.Post(func() {
			postGeometry = false
			if !scroll.Valid() || p.live == nil || !p.visible {
				return
			}
			curMaxY := offset.MaxY()
			if p.bottomUp && !p.revealSelection && prevMaxY > 0 && curMaxY > prevMaxY {
				// Preserve the user's visual position when older pages prepend above the viewport.
				offset.ScrollTo(0, offset.Y()+(curMaxY-prevMaxY))
			}
			prevMaxY = curMaxY
			p.listViewport = scroll.Bounds()
			p.searchInputBounds = p.input.Bounds()
			p.syncPanelRows(elements, offset)
			p.withPanelTextMeasure(c, p.syncFloatingAnchors)
		})
	})
}

type panelHistoryMode int

const (
	panelHistoryEmpty panelHistoryMode = iota
	panelHistoryPending
	panelHistoryWaiting
	panelHistoryGrid
	panelHistoryList
)

func (p *quickPanelState) panelHistoryMode() panelHistoryMode {
	p.observePanel()
	if len(p.rows) > 0 {
		if p.showsImageGrid() {
			return panelHistoryGrid
		}
		return panelHistoryList
	}
	if p.panelSearchPending() {
		if p.panelLoading() || !p.queryDue.IsZero() {
			return panelHistoryPending
		}
		return panelHistoryWaiting
	}
	return panelHistoryEmpty
}

func (p *quickPanelState) renderPanelHistory(k desktopkit.Kit, a qpPalette, rowsList func() []qpIndexedEntry, stale func() bool, rememberRow func(string, ui.Element)) {
	ui.DynamicOn(p.panelHistoryMode, func(mode panelHistoryMode) {
		switch mode {
		case panelHistoryPending:
			ui.Row().Key("qp-loading").Style(s.Padding(24), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner().Key("spin").Style(s.Width(14), s.Height(14), s.TextColor(a.quiet)).AccessHidden(true)
				ui.Text(p.tr("正在搜索…")).Style(s.FontSize(p.scaledPanelText(13)), s.TextColor(a.quiet))
			})
		case panelHistoryEmpty:
			p.emptyView(a)
		case panelHistoryGrid:
			p.imageGrid(k, a, rememberRow)
		case panelHistoryList:
			// Keep the pressed button alive when a metadata refresh changes its contents.
			ui.ForStore(rowsList, func(item qpIndexedEntry) string { return item.entry.id }, func(item *ui.Store[qpIndexedEntry]) {
				row := p.resultRow(k, a, item, stale)
				rememberRow(item.Peek().entry.id, row)
			})
		}
	})
}

func (p *quickPanelState) syncPanelRows(elements map[string]ui.Element, offset *ui.ScrollState) {
	p.anchor = ui.Rect{}
	first, last := len(p.rows), -1
	active := p.activeIndex()
	for i, e := range p.rows {
		el := elements[e.id]
		if !el.Valid() {
			continue
		}
		rect := el.Bounds()
		if i == p.selected && p.revealSelection && rect.H > 0 && p.listViewport.H > 0 {
			if p.bottomUp && p.selected == 0 && offset != nil {
				maxY := offset.MaxY()
				if maxY > 0 {
					offset.ScrollTo(0, maxY)
					p.revealSelection = false
				} else if rect.Y+rect.H <= p.listViewport.Y+p.listViewport.H {
					p.revealSelection = false
				}
			} else if p.keyboard {
				el.ScrollIntoView(ui.ScrollIntoViewOptions{})
				p.revealSelection = false
			}
		}
		if rect.H > 0 && p.listViewport.H > 0 && rect.Y < p.listViewport.Y+p.listViewport.H && rect.Y+rect.H > p.listViewport.Y {
			first, last = min(first, i), i
		}
		if i == active && !p.suggestFocused {
			p.anchor = p.clampedAnchor(rect, p.listViewport)
		}
	}
	if p.showsImageGrid() {
		first, last = p.gridTop*3, min(len(p.rows)-1, p.gridTop*3+p.imageGridVisibleRows()*3-1)
	}
	if p.queryDue.IsZero() && (p.showsImageGrid() || len(p.rows) == 0 || p.listViewport.H > 0) {
		p.live.d.live.prefetchDetails(p.live.d, p.live.d.entries, first, last)
	}
}

func (p *quickPanelState) withPanelTextMeasure(c *ui.Context, fn func()) {
	prev := p.measureText
	p.measureText = func(width float32, span ui.Span) (float32, float32) {
		layout := c.ShapeText(span.Text, span.Style, width)
		return layout.Width, layout.Height
	}
	defer func() { p.measureText = prev }()
	fn()
}

func (p *quickPanelState) panelFooter(k desktopkit.Kit, a qpPalette) {
	footerBorder := s.BorderWidth(1, 0, 0, 0)
	if p.bottomUp {
		footerBorder = s.BorderWidth(0, 0, 1, 0)
	}
	ui.Row().Style(s.Height(34), s.NoShrink(true), s.Padding(0, 10, 0, 12), s.BorderColor(a.border), s.Align(s.Center), s.Gap(7), footerBorder).Children(func() {
		ui.Row().Style(s.Width(16), s.Height(16), s.Radius(4), s.Background(a.foreground), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text("T").Style(s.FontSize(p.scaledPanelText(9)), s.TextColor(a.background))
		})
		ui.Text(func() string {
			p.observePanel()
			return p.pasteTargetLabel()
		}).Style(s.FontSize(p.scaledPanelText(12)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.DynamicOn(func() bool {
			p.observePanel()
			return p.live.system != nil && p.live.system.CanPaste
		}, func(canPaste bool) {
			shortcut := "⏎"
			if !canPaste {
				shortcut = p.commandLabel() + "C"
			}
			qpKeycap(shortcut, a)
		})
		ui.Spacer()
		sortTip := func() string {
			p.observePanel()
			if p.sortByCreatedAt() {
				return p.tr("排序：最近记录（点击切换为最近使用）")
			}
			return p.tr("排序：最近使用（点击切换为最近记录）")
		}
		sortBtn := ui.ButtonBase().Key("sort-toggle").Label(p.tr("排序方式")).Tooltip(sortTip).KeepFocus().
			Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Padding(3, 5), s.Radius(5), p.panelToggleStyle(a, p.sortByCreatedAt))
		sortBtn.Children(func() {
			k.Icon(desktopkit.IconSort, 13.5).Key("ic").Style(s.TextColor(p.panelToggleInk(a, p.sortByCreatedAt)))
		})
		sortBtn.OnClick(func() {
			p.toggleHistorySort()
			p.input.Focus()
		})
		multiLabel := func() string {
			p.observePanel()
			if p.inMultiSelect() {
				return p.tr("退出多选")
			}
			return p.tr("多选")
		}
		multiBtn := ui.ButtonBase().Key("multi-toggle").Label(multiLabel).KeepFocus().
			Style(s.Direction(s.Horizontal), s.Gap(4), s.Align(s.Center), s.Padding(2, 5), s.Radius(5), p.panelToggleStyle(a, p.inMultiSelect))
		multiBtn.Children(func() {
			ui.Text(multiLabel).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(p.panelToggleInk(a, p.inMultiSelect)))
		})
		multiBtn.OnClick(func() {
			if p.inMultiSelect() {
				p.exitMultiSelect()
			} else {
				p.enterMultiSelect()
			}
			p.input.Focus()
		})
		b := ui.ButtonBase().Key("actions").Label(p.tr("操作")).KeepFocus().Style(s.Direction(s.Horizontal), s.Gap(6), s.Align(s.Center))
		b.Children(func() {
			ui.Text(p.tr("操作")).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet))
			hint := shortcutHint(p.live.d.live.config.Config.Desktop.Shortcuts, desktopkeys.PanelActions)
			if hint != "" {
				qpKeycap(hint, a)
			}
		})
		b.OnClick(p.openActions)
	})
}

func (p *quickPanelState) panelToggleStyle(a qpPalette, on func() bool) s.Attr {
	return s.Dynamic(func() s.Attr {
		p.observePanel()
		if on() {
			return s.Background(a.primary.Alpha(.14))
		}
		return s.Hover(s.Background(a.muted))
	})
}

func (p *quickPanelState) panelToggleInk(a qpPalette, on func() bool) func() s.Color {
	return func() s.Color {
		p.observePanel()
		if on() {
			return a.primary
		}
		return a.quiet
	}
}

func (p *quickPanelState) searchRow(k desktopkit.Kit, a qpPalette) {
	c := ui.Current()
	overrides := p.live.d.live.config.Config.Desktop.Shortcuts
	searchBorder := s.BorderWidth(0, 0, 1, 0)
	if p.bottomUp {
		searchBorder = s.BorderWidth(1, 0, 0, 0)
	}
	ui.Row().Style(s.Height(48), s.NoShrink(true), s.Padding(0, 14, 0, 14), s.Gap(8), s.Align(s.Center), s.BorderColor(a.border), searchBorder).Children(func() {
		ui.Show(p.panelLoading, func() {
			ui.Spinner().Key("search-spin").Style(s.Width(16), s.Height(16), s.TextColor(a.primary), s.NoShrink(true)).AccessHidden(true)
		}, func() {
			k.Icon(desktopkit.IconSearch, 16).Style(s.TextColor(a.foreground))
		})
		// Keep the editor and actions reachable even for long translated
		// labels. Only the accepted filters scroll horizontally.
		chips := ui.NewMemoFunc(func() []searchCandidate {
			p.observePanel()
			return p.filterChips()
		}, slices.Equal[[]searchCandidate])
		ui.Show(func() bool { return len(chips.Get()) > 0 }, func() {
			ui.Row().Key("filters").Style(s.Height(30), s.Align(s.Center), s.Gap(4), s.MaxWidth(88), s.MinWidth(28), s.Shrink(1), s.Overflow(s.ScrollX)).Children(func() {
				ui.For(chips.Get, func(f searchCandidate) string { return f.dimension + ":" + f.value }, func(f searchCandidate) {
					b := ui.ButtonBase().Key(f.dimension+":"+f.value).Label(p.tr("移除 ")+p.filterLabel(f)).Tooltip(p.filterLabel(f)).KeepFocus().
						Style(s.Height(24), s.Padding(0, 5), s.Radius(6), s.Background(a.muted), s.NoShrink(true))
					b.Children(func() {
						ui.Text(p.filterLabel(f)).Style(s.FontSize(p.scaledPanelText(12.5)), s.TextColor(a.primary), s.SingleLine(true), s.MaxWidth(78), s.Ellipsis("…"))
					})
					b.OnClick(func() {
						p.removeFilter(f)
						p.input.Focus()
					})
				})
			})
		})
		in := p.panelSearchInput(c, a)
		p.bindKeys(in)
		hasFilter := func() bool { p.observePanel(); return p.hasActiveFilter() }
		ui.Show(hasFilter, func() {
			opacity := ui.AnimateTo(func() float32 {
				if p.panelSearchPending() {
					return .45
				}
				return 1
			}, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true})
			ui.Text(func() string {
				p.observePanel()
				if len(chips.Get()) > 0 && len(p.suggestions()) == 0 {
					return strconv.Itoa(len(p.rows))
				}
				if len(p.suggestions()) > 0 {
					return fmt.Sprintf(p.tr("%d 条文字匹配"), len(p.rows))
				}
				return fmt.Sprintf(p.tr("%d 条"), len(p.rows))
			}).Key("qp-count").Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet), s.SingleLine(true), s.MinWidth(16), s.MaxWidth(80), s.Ellipsis("…"), s.Shrink(1), s.Opacity(opacity.Get))
		})
		p.renderPanelFavoriteFilter(k, a, overrides)

		b := ui.ButtonBase().Key("type").Label(p.tr("切换类型")).KeepFocus().Style(s.Direction(s.Horizontal), s.Gap(6), s.Align(s.Center), s.NoShrink(true))
		b.Children(func() {
			ui.Text(func() string {
				p.observePanel()
				if p.search().kindLabel() == "" {
					return p.tr("全部")
				}
				return p.tr(p.search().kindLabel())
			}).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet), s.SingleLine(true), s.MaxWidth(66), s.Ellipsis("…"))
			qpKeycap("⇥", a)
		})
		b.OnClick(func() { p.tab(false); p.input.Focus() })
		ui.Show(hasFilter, func() {
			ui.ButtonBase().Key("clear").Label(p.tr("清空")).KeepFocus().Style(s.Width(18), s.Height(18), s.NoShrink(true)).Children(func() {
				ui.Text("×").Style(s.FontSize(p.scaledPanelText(16)), s.TextColor(a.quiet))
			}).OnClick(func() { p.clear(); p.input.Focus() })
		})
		ui.Show(func() bool { return p.panelLoading() || !p.queryDue.IsZero() }, func() {
			k.TopHairlineProgress(true)
		})
	})
}

func (p *quickPanelState) panelSearchInput(c *ui.Context, a qpPalette) *ui.TextInputElement {
	in := ui.TextInputBase(p.queryText).Placeholder(p.tr("搜索，或输入 # 标签  / 类型  @ 设备  on: 时间")).
		ReadOnly(func() bool { p.observePanel(); return p.menu != "" })
	in.Key("search").Label(p.tr("搜索快捷面板")).Style(s.PlaceholderColor(a.quiet), s.FontSize(p.scaledPanelText(15)), s.Height(32), s.Grow(1), s.MinWidth(66)).Ref(&p.input).AutoFocus()
	ui.Watch(p.panelRevision().Get, func(_, _ uint64) {
		model := p.search()
		if model.restore && in.Valid() {
			in.SetTextSelection(model.start, model.end)
			model.restore = false
		}
	})
	in.OnChange(func() {
		if p.menu != "" {
			return
		}
		if p.suppressSpaceText {
			p.suppressSpaceText = false
			if p.queryText.Peek() != p.suppressSpaceQuery {
				p.queryText.Set(p.suppressSpaceQuery)
				p.update()
				return
			}
		}
		p.live.d.updateHistorySearchInput(p.queryText, in, p.queryChanged)
		p.search().restore = false
	})
	in.ObserveInput(func(ev ui.InputEvent) {
		if !p.visible {
			return
		}
		switch ev.Kind {
		case ui.InputCompose:
			p.composing = ev.Text != ""
		case ui.InputText:
			p.composing = false
		case ui.InputKeyDown:
			if ev.Key == ui.KeyEscape {
				p.composing = false
			}
		}
	})
	updateSelection := func() {
		c.Post(func() {
			if !in.Valid() || !p.visible || p.composing {
				return
			}
			start, end := in.TextSelection()
			p.live.d.updateHistorySearchSelection(start, end, func() {
				p.suggestFocused = p.search().open
				p.update()
			})
		})
	}
	in.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerRelease {
			updateSelection()
		}
	})
	in.OnKeyUp(func(ev ui.KeyEvent) bool {
		if ev.Key == ui.KeySpace {
			p.suppressSpaceText = false
		}
		return false
	})
	in.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight || ev.Key == ui.KeyHome || ev.Key == ui.KeyEnd {
			updateSelection()
		}
		return p.handlePanelSearchKey(in, ev)
	})
	return in
}

func (p *quickPanelState) handlePanelSearchKey(in *ui.TextInputElement, ev ui.KeyEvent) bool {
	if !p.visible {
		return false
	}
	p.suppressSpaceText = false
	if p.menu != "" || p.composing || ev.Repeat {
		return false
	}
	p.search().start, p.search().end = in.TextSelection()
	if ev.Mods == ui.Alt && ev.Key == ui.KeyS && p.inMultiSelect() && len(p.suggestions()) == 0 {
		p.cycleMergeSeparator()
		return true
	}
	if ev.Key == ui.KeySpace && len(p.suggestions()) == 0 {
		if ev.Mods == ui.Shift || (ev.Mods == 0 && p.search().start == p.search().end && p.canSpaceToggleMulti()) {
			if e := p.active(); e != nil {
				p.suppressSpaceText = true
				p.suppressSpaceQuery = p.search().buffer
				p.toggleMultiSelect(*e)
				return true
			}
			if ev.Mods == ui.Shift {
				p.suppressSpaceText = true
				p.suppressSpaceQuery = p.search().buffer
				return true
			}
		}
	}
	return false
}

func (p *quickPanelState) renderPanelFavoriteFilter(k desktopkit.Kit, a qpPalette, overrides map[string][]string) {
	favHint := shortcutHint(overrides, desktopkeys.PanelFavoritesFilter)
	favTip := p.tr("仅看已收藏")
	if favHint != "" {
		favTip += " (" + favHint + ")"
	}
	favoriteOnly := func() bool { p.observePanel(); return p.search().favorite }
	favBtn := ui.ButtonBase().Key("favorites-toggle").Label(p.tr("仅看已收藏")).Tooltip(favTip).KeepFocus().Style(s.Height(24), s.Radius(6), s.Padding(0, 6), s.Direction(s.Horizontal), s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Hover(s.Background(a.muted)), s.Dynamic(func() s.Attr {
		if favoriteOnly() {
			return s.Background(a.muted)
		}
		return s.Of()
	}))
	favBtn.Children(func() {
		ui.Text("★").Style(s.FontSize(p.scaledPanelText(12.5)), s.TextColor(func() s.Color {
			if favoriteOnly() {
				return k.Color("status-yellow-text")
			}
			return a.quiet
		}), s.SingleLine(true))
		ui.Show(favoriteOnly, func() {
			ui.Text(p.tr("已收藏")).Style(s.FontSize(p.scaledPanelText(11.5)), s.FontWeight(600), s.TextColor(a.foreground), s.SingleLine(true))
		})
	})
	favBtn.OnClick(func() { p.toggleFavoriteFilter(); p.input.Focus() })
}

func (p *quickPanelState) bindKeys(in *ui.TextInputElement) {
	handlers := make(map[shortcutStroke]func())
	overrides := p.live.d.live.config.Config.Desktop.Shortcuts

	commands := shortcutCommands(overrides, map[string]func(){
		desktopkeys.PanelActions:         p.openActions,
		desktopkeys.PanelSend:            func() { p.openSendMenu(false) },
		desktopkeys.PanelClear:           p.clear,
		desktopkeys.PanelFavoritesFilter: p.toggleFavoriteFilter,
		desktopkeys.PanelFavorite: func() {
			if p.active() != nil && p.queryDue.IsZero() {
				p.runAction("favorite")
			}
		},
		desktopkeys.PanelWindowIn:  func() { p.windowZoom = min(5, p.windowZoom+1) },
		desktopkeys.PanelWindowOut: func() { p.windowZoom = max(-2, p.windowZoom-1) },
		desktopkeys.PanelTextIn:    func() { p.textZoom = min(4, p.textZoom+1) },
		desktopkeys.PanelTextOut:   func() { p.textZoom = max(-2, p.textZoom-1) },
	})
	menuCommands := shortcutCommands(overrides, map[string]func(){
		desktopkeys.PanelActions: p.openActions,
		desktopkeys.PanelSend:    func() { p.openSendMenu(p.menu == "main") },
	})
	bind := func(mods ui.Modifiers, key ui.Key, fn func()) { handlers[shortcutStroke{mods, key}] = fn }
	command := ui.Cmd
	if runtime.GOOS != "darwin" {
		command = ui.Ctrl
	}
	in.OnTextKey(func(key ui.TextKey) bool {
		return p.handlePanelTextKey(in, key, command, handlers, commands, menuCommands)
	})
	p.bindPanelNavigation(command, bind)
	p.bindPanelActions(command, bind)
	ui.Shortcut(command, ui.KeyQ, func() {
		p.closeMenu()
		p.invalidateMerge()
		p.invalidateSend()
		if p.live.system != nil {
			p.live.system.Dismiss(true)
		}
		p.visible = false
		p.update()
	})
}

func (p *quickPanelState) activatePanelSelection(plain, keep bool) {
	if p.menu != "" && !plain && !keep {
		rows := p.actions()
		if len(rows) > p.cursor && rows[p.cursor].enabled {
			p.runAction(rows[p.cursor].id)
		}
		return
	}
	if options := p.suggestions(); len(options) > 0 && !plain && !keep {
		at := 0
		if p.suggestFocused && p.search().highlight >= 0 && p.search().highlight < len(options) {
			at = p.search().highlight
		}
		p.accept(options[at])
		return
	}
	if len(p.rows) == 0 && !plain && !keep && !p.inMultiSelect() {
		options := p.relaxations()
		if len(options) > 0 {
			p.relax(options[min(p.relaxCursor, len(options)-1)].id)
		}
		return
	}
	if p.inMultiSelect() {
		p.closeMenu()
		if plain && !keep {
			p.startFloatingStack()
			return
		}
		p.mergeAndApply(true, keep)
		return
	}
	p.closeMenu()
	p.restore(true, plain, keep)
}

func (p *quickPanelState) stepPanelImageColumn(right bool) {
	if !p.showsImageGrid() || p.menu != "" || len(p.rows) == 0 {
		return
	}
	at := p.selected
	if !right && at%3 > 0 {
		at--
	}
	if right && at%3 < 2 {
		at++
	}
	p.listBrowsing = true
	p.selectRow(at)
}

func (p *quickPanelState) handlePanelMenuKey(key ui.TextKey, command ui.Modifiers, menuCommands []shortcutCommand) {
	if p.keySequence.take(shortcutStroke{key.Mods, key.Key}, menuCommands) {
		p.update()
		return
	}
	switch {
	case key.Mods == 0 && key.Key == ui.KeyEscape:
		p.escape()
	case (key.Mods == 0 && key.Key == ui.KeyUp) || (key.Mods == ui.Ctrl && key.Key == ui.KeyP):
		p.navigate(false)
	case (key.Mods == 0 && key.Key == ui.KeyDown) || (key.Mods == ui.Ctrl && key.Key == ui.KeyN):
		p.navigate(true)
	case key.Mods == 0 && key.Key == ui.KeyRight:
		rows := p.actions()
		if p.cursor >= 0 && p.cursor < len(rows) && rows[p.cursor].enabled && rows[p.cursor].submenu {
			p.runAction(rows[p.cursor].id)
		}
	case key.Mods == 0 && (key.Key == ui.KeyLeft || key.Key == ui.KeyBackspace):
		if p.menu == "send" {
			p.leaveSendMenu()
		}
	case key.Mods == 0 && key.Key == ui.KeyEnter:
		p.activatePanelSelection(false, false)
	case key.Mods == command && key.Key == ui.KeyQ:
		p.closeMenu()
		p.invalidateMerge()
		p.invalidateSend()
		if p.live.system != nil {
			p.live.system.Dismiss(true)
		}
		p.visible = false
		p.update()
	}
}

func (p *quickPanelState) handlePanelEmptyQueryKey(key ui.TextKey, command ui.Modifiers) bool {
	switch {
	case key.Mods == 0 && key.Key == ui.KeyBackspace:
		return p.removePanelFilterWithBackspace()
	case key.Mods == command && key.Key == ui.KeyV:
		if p.inMultiSelect() {
			p.mergeAndApply(true, false)
			return true
		}
		p.restore(true, false, false)
		p.update()
		return true
	case key.Mods == (command|ui.Shift) && key.Key == ui.KeyV:
		if p.inMultiSelect() {
			p.mergeAndApply(true, false)
			return true
		}
		p.restore(true, true, false)
		p.update()
		return true
	case key.Mods == 0 && key.Key == ui.KeyHome:
		if len(p.rows) > 0 {
			p.listBrowsing = true
			p.selectRow(0)
			return true
		}
	case key.Mods == 0 && key.Key == ui.KeyEnd:
		if len(p.rows) > 0 {
			p.listBrowsing = true
			p.selectRow(len(p.rows) - 1)
			return true
		}
	case key.Mods == 0 && (key.Key == ui.KeyLeft || key.Key == ui.KeyRight) && p.showsImageGrid():
		p.stepPanelImageColumn(key.Key == ui.KeyRight)
		return true
	}
	return false
}

func (p *quickPanelState) removePanelFilterWithBackspace() bool {
	if chips := p.filterChips(); len(chips) != 0 {
		p.removeFilter(chips[len(chips)-1])
		return true
	}
	if len(p.search().types) != 0 {
		p.relax("type")
		return true
	}
	if p.search().favorite {
		p.search().favorite = false
		p.queryDue = time.Time{}
		p.applySearch()
		p.update()
		return true
	}
	return false
}

func (p *quickPanelState) handlePanelEditingShortcut(key ui.TextKey, command ui.Modifiers, emptySelection, emptyQuery bool) (handled, intercept bool) {
	if p.inMultiSelect() && emptySelection && (emptyQuery || p.listBrowsing) && len(p.suggestions()) == 0 {
		if (key.Mods == command || key.Mods == (command|ui.Shift)) && key.Key == ui.KeyV {
			p.mergeAndApply(true, false)
			return true, true
		}
	}
	if key.Mods == command && key.Key == ui.KeyC {
		if emptySelection {
			if p.inMultiSelect() {
				p.mergeAndApply(false, false)
				return true, true
			}
			p.restore(false, false, false)
			p.update()
			return true, true
		}
		return false, true
	}
	if key.Mods == command && key.Key == ui.Key0 {
		if p.toggleImageActualSize() {
			return true, true
		}
		if runtime.GOOS == "linux" {
			p.selectAndPaste(9, false)
			return true, true
		}
	}
	return false, false
}

func (p *quickPanelState) handlePanelTextKey(in *ui.TextInputElement, key ui.TextKey, command ui.Modifiers, handlers map[shortcutStroke]func(), commands, menuCommands []shortcutCommand) bool {
	if !p.visible {
		return false
	}
	p.search().buffer = key.Text()
	selStart, selEnd := in.TextSelection()
	p.search().start, p.search().end = selStart, selEnd
	before := p.search().buffer

	// When the action menu is open, handle menu navigation and lock the
	// search box so stray character keys never wipe out the menu.
	if p.menu != "" {
		p.handlePanelMenuKey(key, command, menuCommands)
		return true
	}

	// Live query-dependent shortcuts evaluated against current key.Text().
	if before == "" {
		if p.handlePanelEmptyQueryKey(key, command) {
			return true
		}
	}
	if handled, intercept := p.handlePanelEditingShortcut(key, command, selStart == selEnd, before == ""); intercept {
		return handled
	}

	taken := p.keySequence.take(shortcutStroke{key.Mods, key.Key}, commands)
	if !taken {
		fn := handlers[shortcutStroke{key.Mods, key.Key}]
		if fn == nil {
			p.listBrowsing = false
			return false
		}
		fn()
	}
	if before != p.search().buffer {
		key.SetText(p.search().buffer)
		in.SetTextSelection(p.search().start, p.search().end)
		p.search().restore = false
	}
	p.update()
	return true
}

func (p *quickPanelState) bindPanelNavigation(command ui.Modifiers, bind func(ui.Modifiers, ui.Key, func())) {
	bind(0, ui.KeyEscape, p.escape)
	bind(0, ui.KeyTab, func() { p.tab(false) })
	bind(ui.Shift, ui.KeyTab, func() { p.tab(true) })
	bind(0, ui.KeyUp, func() { p.navigate(false) })
	bind(0, ui.KeyDown, func() { p.navigate(true) })
	bind(ui.Shift, ui.KeyUp, func() {
		p.extendMultiSelect(p.verticalListStep(false, 1, 3))
	})
	bind(ui.Shift, ui.KeyDown, func() {
		p.extendMultiSelect(p.verticalListStep(true, 1, 3))
	})
	bind(ui.Alt, ui.KeyS, func() {
		if p.inMultiSelect() {
			p.cycleMergeSeparator()
		}
	})
	bind(ui.Ctrl, ui.KeyN, func() { p.navigate(true) })
	bind(ui.Ctrl, ui.KeyP, func() { p.navigate(false) })
	bind(0, ui.KeyPageUp, func() { p.pageNavigate(false) })
	bind(0, ui.KeyPageDown, func() { p.pageNavigate(true) })
	bind(ui.Alt, ui.KeyHome, func() {
		if len(p.rows) > 0 {
			p.listBrowsing = true
			p.selectRow(0)
		}
	})
	bind(ui.Alt, ui.KeyEnd, func() {
		if len(p.rows) > 0 {
			p.listBrowsing = true
			p.selectRow(len(p.rows) - 1)
		}
	})
	bind(command, ui.KeyHome, func() {
		if len(p.rows) > 0 {
			p.listBrowsing = true
			p.selectRow(0)
		}
	})
	bind(command, ui.KeyEnd, func() {
		if len(p.rows) > 0 {
			p.listBrowsing = true
			p.selectRow(len(p.rows) - 1)
		}
	})
	bind(ui.Alt, ui.KeyLeft, func() { p.stepPanelImageColumn(false) })
	bind(ui.Alt, ui.KeyRight, func() { p.stepPanelImageColumn(true) })
	bind(ui.Alt, ui.KeyUp, func() { p.scrollPreview(-120) })
	bind(ui.Alt, ui.KeyDown, func() { p.scrollPreview(120) })
	bind(ui.Shift, ui.KeyPageUp, func() { p.scrollPreview(-220) })
	bind(ui.Shift, ui.KeyPageDown, func() { p.scrollPreview(220) })
	bind(ui.Ctrl, ui.KeySpace, p.togglePreviewNow)
	bind(ui.Alt, ui.KeySpace, p.togglePreviewNow)
	bind(ui.Alt, ui.Key0, func() { p.toggleImageActualSize() })
	bind(0, ui.KeyEnter, func() { p.activatePanelSelection(false, false) })
	bind(ui.Shift, ui.KeyEnter, func() { p.activatePanelSelection(true, false) })
	bind(command, ui.KeyEnter, func() { p.activatePanelSelection(false, true) })
	bind(command|ui.Shift, ui.KeyEnter, func() { p.activatePanelSelection(false, true) })
}

func (p *quickPanelState) bindPanelActions(command ui.Modifiers, bind func(ui.Modifiers, ui.Key, func())) {
	bind(command|ui.Shift, ui.KeyBackspace, func() { p.runAction("delete") })
	if runtime.GOOS == "linux" {
		bind(ui.Alt, ui.KeyBackspace, func() { p.runAction("delete") })
		bind(ui.Alt, ui.KeyEnter, func() { p.activatePanelSelection(true, false) })
		for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9, ui.Key0} {
			idx := i
			bind(command|ui.Alt, key, func() { p.selectAndPaste(idx, true) })
		}
	}
	bind(command, ui.KeyO, func() {
		e := p.active()
		if e != nil && (e.kind == "链接" || e.kind == "文件") {
			p.runAction("open")
		}
	})
	bind(command|ui.Shift, ui.KeyO, func() { p.host("main") })
	bind(command, ui.KeyComma, func() { p.host("settings") })
	for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
		idx := i
		for _, plain := range []bool{false, true} {
			isPlain := plain
			mods := command
			if isPlain {
				mods |= ui.Shift
			}
			bind(mods, key, func() {
				if !isPlain && len(p.rows) == 0 && len(p.suggestions()) == 0 {
					opts := p.relaxations()
					if idx < len(opts) {
						p.relax(opts[idx].id)
						return
					}
				}
				p.selectAndPaste(idx, isPlain)
			})
		}
	}
}

func (p *quickPanelState) imageGridVisibleRows() int {
	if p.inMultiSelect() {
		return 2
	}
	return 3
}

func (p *quickPanelState) selectAndPaste(index int, plain bool) {
	if p.showsImageGrid() {
		if index >= p.imageGridVisibleRows()*3 {
			return
		}
		index += p.gridTop * 3
	}
	if index < len(p.rows) {
		p.selectRow(index)
		if p.inMultiSelect() {
			p.toggleMultiSelect(p.rows[index])
			return
		}
		p.restore(true, plain, false)
	}
}

func (p *quickPanelState) syncFloatingAnchors() {
	if !p.visible {
		return
	}
	scale := zoomScale(p.windowZoom)
	panelW := int(qpPanelWidth * scale)
	panelH := int(qpPanelHeight * scale)
	if p.onUpdate != nil && (p.menu != "" || p.inMultiSelect() || p.previewEntry() != nil) {
		bounds := p.satelliteAnchorBounds(panelW, panelH)
		if w, h := p.satelliteSize(); w != p.satelliteWidth || h != p.satelliteHeight || bounds != p.satelliteAnchor {
			p.satelliteAnchor = bounds
			p.onUpdate()
		}
	}
	if p.syncSuggestions != nil {
		var anchor mygo.Rectangle
		sw, sh := p.suggestionFlyoutSize()
		if sh > 0 {
			anchor = p.suggestionAnchorBounds(panelW, sw)
		}
		p.syncSuggestions(anchor, sh)
	}
}

func (p *quickPanelState) suggestView() {
	p.renderSuggestions(nil)
}

var qpSuggestDimensionLabels = map[string]string{
	"favorite":  "收藏",
	"type":      "类型",
	"tag":       "标签",
	"source":    "设备",
	"time":      "时间",
	"extension": "扩展名",
}

func (p *quickPanelState) renderSuggestions(win *mygo.Window) {
	c := ui.Current()
	a := p.palette()
	k := desktopkit.Kit{Dark: p.theme == "dark" || (p.theme == "system" && c.Theme().Dark), Colors: p.colors}
	k.Apply()
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(a.background), s.TextColor(a.foreground))
	windowchrome.DecorateFloatingRoot(win, root, a.border, k.Dark, true)
	root.Children(func() {
		options := func() []searchCandidate {
			p.observePanel()
			if p.menu != "" {
				return nil
			}
			return p.suggestions()
		}
		cursor := ui.NewMemo(func() int {
			n := len(options())
			if p.suggestFocused && p.search().highlight >= 0 && p.search().highlight < n {
				return p.search().highlight
			}
			return 0
		})
		ui.Show(func() bool { return len(options()) > 0 }, func() {
			ui.Column().Key("suggest-flyout-body").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(qpSuggestPad), s.Gap(qpSuggestRowGap)).Children(func() {
				ui.Row().Key("suggest-heading").Style(s.Height(func() float32 {
					p.observePanel()
					return qpSuggestHeaderHeight * max(1, zoomScale(p.textZoom))
				}), s.Padding(0, 8, 0, 8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Text(p.tr("建议")).Style(s.FontSize(p.scaledPanelText(11)), s.FontWeight(s.Bold), s.TextColor(a.quiet))
					ui.Spacer()
					ui.Text("↑↓ · ⏎/⇥").Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet))
				})
				ui.For(func() []panelSuggestionItem {
					return p.visibleSuggestionItems(options(), cursor.Get())
				}, func(item panelSuggestionItem) string {
					if item.hidden > 0 {
						return "suggest-more"
					}
					return item.filter.dimension + "/" + item.filter.value
				}, func(item panelSuggestionItem) {
					if item.hidden > 0 {
						p.renderSuggestionMore(a, item.hidden)
						return
					}
					p.renderSuggestionRow(a, item.filter, item.index, func() bool { return cursor.Get() == item.index })
				})
			})
		})
	})
}

type panelSuggestionItem struct {
	filter searchCandidate
	index  int
	hidden int
}

func (p *quickPanelState) visibleSuggestionItems(filters []searchCandidate, cursor int) []panelSuggestionItem {
	start := max(0, min(cursor-qpSuggestMaxVisible+1, len(filters)-qpSuggestMaxVisible))
	end := min(len(filters), start+qpSuggestMaxVisible)
	items := make([]panelSuggestionItem, 0, end-start+1)
	for i := start; i < end; i++ {
		items = append(items, panelSuggestionItem{filter: filters[i], index: i})
	}
	if hidden := len(filters) - end; hidden > 0 {
		items = append(items, panelSuggestionItem{hidden: hidden})
	}
	if !p.suggestBelow {
		slices.Reverse(items)
	}
	return items
}

func (p *quickPanelState) renderSuggestionMore(a qpPalette, hidden int) {
	ui.Row().Key("suggest-more").Style(s.Height(func() float32 {
		p.observePanel()
		return qpSuggestMoreHeight * max(1, zoomScale(p.textZoom))
	}), s.Padding(0, 8, 0, 8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Textf(p.tr("还有 %d 条"), hidden).Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet))
	})
}

func (p *quickPanelState) renderSuggestionRow(a qpPalette, f searchCandidate, idx int, highlighted func() bool) {
	b := ui.ButtonBase().Key("suggest-"+f.dimension+f.value).Label(p.tr("建议：")+p.filterLabel(f)).KeepFocus().
		Style(s.Height(func() float32 {
			p.observePanel()
			return qpSuggestRowHeight * max(1, zoomScale(p.textZoom))
		}), s.Width(s.Fill), s.Padding(0, 8, 0, 8), s.Radius(7), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if highlighted() {
					return s.Of(s.Background(a.suggestionHighlight), s.TextColor(a.onAccent))
				}
				return s.Hover(s.Background(a.muted))
			}))
	b.OnHover(func(in bool) {
		if in && (p.search().highlight != idx || !p.suggestFocused) {
			p.suggestFocused, p.search().highlight = true, idx
			p.update()
		}
	})
	color := func(fallback s.Color) func() s.Color {
		return func() s.Color {
			if highlighted() {
				return a.onAccent
			}
			return fallback
		}
	}
	b.Children(func() {
		ui.Text(p.filterLabel(f)).Style(s.FontSize(p.scaledPanelText(12.5)), s.FontWeight(s.Bold), s.TextColor(color(a.primary)), s.Padding(1, 7), s.Radius(5), s.Background(func() s.Color {
			if highlighted() {
				return s.Transparent
			}
			return a.muted
		}), s.MaxLines(1))
		ui.Text(p.tr(qpSuggestDimensionLabels[f.dimension])).Style(s.FontSize(p.scaledPanelText(11.5)), s.TextColor(color(a.quiet)), s.Grow(1), s.MinWidth(0), s.MaxLines(1))
		ui.DynamicOn(highlighted, func(active bool) {
			colors := a
			if active {
				colors.muted, colors.quiet = s.Transparent, a.onAccent
				qpKeycap("⏎", colors)
			} else {
				qpKeycap("⇥", colors)
			}
		})
	})
	b.OnClick(func() { p.accept(f); p.input.Focus() })
}

func qpMarkedSpans(e qpEntry, query string, selected, staleQuery bool, ink, quiet s.Color) []ui.Span {
	text := strings.NewReplacer("\n", " ", "\r", " ").Replace(e.title)
	runes := []rune(text)
	var lower []rune
	var terms [][]rune
	if (staleQuery || len(e.highlights) == 0) && query != "" {
		lower = []rune(strings.ToLower(text))
		for _, term := range searchHighlightTerms(query) {
			terms = append(terms, []rune(strings.ToLower(term)))
		}
	}
	tint := ink.Alpha(.22)
	if selected {
		tint = ink.Alpha(.3)
	}
	link := e.kind == "链接" && !strings.Contains(e.title, " ")
	slash := slices.Index(runes, '/')
	type spanLook struct {
		matched, linkPath bool
	}
	var spans []ui.Span
	add := func(chars []rune, look spanLook) {
		color := ink
		weight := s.Weight(0)
		if look.linkPath {
			color = quiet
		} else if link {
			weight = 500
		}
		attrs := s.Of(s.TextColor(color), s.Strikethrough(e.lost))
		if weight != 0 {
			attrs = s.Of(attrs, s.FontWeight(weight))
		}
		if look.matched {
			attrs = s.Of(attrs, s.Background(tint), s.Radius(3), s.Padding(0, 1.5))
		}
		spans = append(spans, ui.Span{Text: string(chars), Style: attrs})
	}
	var prev spanLook
	start, end := 0, 0
	for at := range runes {
		if !staleQuery && len(e.highlights) > 0 {
			for _, span := range e.highlights {
				if at >= span.Start && at < span.End {
					end = span.End
					break
				}
			}
		} else {
			for _, term := range terms {
				if next := at + len(term); next <= len(lower) && slices.Equal(lower[at:next], term) {
					end = max(end, next)
				}
			}
		}
		matched := at < end
		look := spanLook{matched, link && slash >= 0 && at >= slash}
		if at > start && look != prev {
			add(runes[start:at], prev)
			start = at
		}
		prev = look
	}
	if len(runes) > 0 {
		add(runes[start:], prev)
	}
	return spans
}

func qpSingleFileName(e qpEntry) string {
	lines := 0
	name := ""
	for _, line := range strings.Split(e.text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines++
			name = trimmed
		}
	}
	if lines > 1 {
		return ""
	}
	if name == "" {
		name = strings.TrimSpace(e.title)
	}
	return name
}

func qpFileExtensionBadge(e qpEntry) string {
	name := ""
	for _, line := range strings.Split(e.text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			name = trimmed
			break
		}
	}
	if name == "" {
		name = strings.TrimSpace(e.title)
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot == len(name)-1 {
		return ""
	}
	ext := name[dot+1:]
	if len(ext) > 5 {
		return ""
	}
	for i := 0; i < len(ext); i++ {
		b := ext[i]
		isLetter := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isLetter && !isDigit {
			return ""
		}
	}
	return strings.ToUpper(ext)
}

func qpKindIcon(kind string) desktopkit.IconName {
	switch kind {
	case "代码":
		return desktopkit.IconPackage
	case "链接":
		return desktopkit.IconGlobe
	case "文件":
		return desktopkit.IconFile
	case "文件夹":
		return desktopkit.IconFolder
	default:
		return desktopkit.IconList
	}
}

func (p *quickPanelState) renderImageLeadIcon(k desktopkit.Kit, e qpEntry, hasSourceApp bool, rowBg, quiet s.Color) {
	if img := p.quickImage(e); img.source != nil {
		img.element().Fit(ui.Cover).Style(s.Width(24), s.Height(16), s.Radius(3))
	} else if e.previewError != "" {
		k.Icon(desktopkit.IconImage, 14).Style(s.TextColor(quiet))
	} else {
		k.ShimmerBox(3).Key("thumb-skel").Style(s.Width(24), s.Height(16))
	}
	if !hasSourceApp {
		return
	}
	ui.Box().Key("img-app-badge").Style(s.Position(s.Absolute), s.Right(0), s.Bottom(0), s.Width(12), s.Height(12), s.Radius(3.5), s.Background(rowBg), s.BorderWidth(1), s.BorderColor(rowBg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {
		if e.sourceAppIcon != nil {
			ui.Image(func() ui.ImageSource { return e.sourceAppIcon }).Fit(ui.Contain).Key("ico").Style(s.Width(10), s.Height(10), s.Radius(2.5)).AccessHidden(true)
			return
		}
		k.Icon(desktopkit.IconPackage, 8).Style(s.TextColor(quiet))
	})
}

func renderAppLeadIcon(k desktopkit.Kit, a qpPalette, e qpEntry, selected bool, rowBg s.Color) {
	appWrap := ui.Box().Key("app-wrap").Style(s.Width(18), s.Height(18), s.Radius(4.5), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip)).AccessHidden(true)
	if selected {
		appWrap.Style(s.BorderWidth(1), s.BorderColor(a.white.Alpha(.34)))
	}
	appWrap.Children(func() {
		if e.sourceAppIcon != nil {
			ui.Image(func() ui.ImageSource { return e.sourceAppIcon }).Fit(ui.Contain).Key("app-ico").Style(s.Width(18), s.Height(18), s.Radius(4.5)).AccessHidden(true)
			return
		}
		bg, fg := a.muted, a.quiet
		if selected {
			bg, fg = a.white.Alpha(.22), a.white
		}
		ui.Box().Key("app-fallback").Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(4.5), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {
			k.Icon(desktopkit.IconPackage, 11).Style(s.TextColor(fg))
		})
	})
	subBg, subFg := a.background, a.quiet
	if selected {
		subBg, subFg = a.suggestionHighlight, a.white
	}
	ui.Box().Key("type-subbadge").Style(s.Position(s.Absolute), s.Right(0), s.Bottom(0), s.Width(11), s.Height(11), s.Radius(3.5), s.Background(subBg), s.BorderWidth(1), s.BorderColor(rowBg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {
		k.Icon(qpKindIcon(e.kind), 7).Style(s.TextColor(subFg))
	})
}

func (p *quickPanelState) renderRowLeadIcon(k desktopkit.Kit, a qpPalette, e qpEntry, selected bool, rowBg, quiet s.Color) {
	hasSourceApp := e.sourceAppIcon != nil || e.sourceAppName != ""
	ui.Box().Key("lead-slot").Style(s.Width(24), s.Height(22), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		switch {
		case e.colorSwatch != nil:
			borderCol := a.border
			if selected {
				borderCol = a.white.Alpha(.6)
			}
			ui.Box().Key("color-swatch").Style(s.Width(16), s.Height(16), s.Radius(4.5), s.Background(*e.colorSwatch), s.BorderWidth(1), s.BorderColor(borderCol)).AccessHidden(true)
		case p.quickHasImagePreview(e):
			p.renderImageLeadIcon(k, e, hasSourceApp, rowBg, quiet)
		case e.linkFavicon != nil && !hasSourceApp:
			ui.Image(func() ui.ImageSource { return e.linkFavicon }).Fit(ui.Contain).Key("link-fav").Style(s.Width(16), s.Height(16), s.Radius(4)).AccessHidden(true)
		case hasSourceApp:
			renderAppLeadIcon(k, a, e, selected, rowBg)
		default:
			k.Icon(qpKindIcon(e.kind), 14).Style(s.TextColor(quiet))
		}
	})
}

func (p *quickPanelState) resultRow(k desktopkit.Kit, a qpPalette, item *ui.Store[qpIndexedEntry], staleQuery func() bool) ui.Element {
	id := item.Peek().entry.id
	selected := ui.NewMemo(func() bool {
		p.observePanel()
		return item.Get().index == p.selected && !p.suggestFocused
	})
	order := ui.NewMemo(func() int { p.observePanel(); return p.multiOrder(id) })
	inside := ui.NewSignal(false)
	hovered := ui.NewMemo(func() bool { p.observePanel(); return inside.Get() && !p.keyboard })
	ink := func() s.Color {
		if selected.Get() {
			return a.white
		}
		return a.foreground
	}
	quiet := func() s.Color {
		if selected.Get() {
			return a.white.Alpha(.78)
		}
		return a.quiet
	}
	b := ui.ButtonBase().Key(id).Label(func() string { return p.tr("历史：") + item.Get().entry.title }).KeepFocus().
		Style(s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Padding(0, 10, 0, 6), s.Radius(7), s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center), s.TextColor(ink), s.Background(func() s.Color {
			switch {
			case selected.Get():
				return a.primary
			case order.Get() > 0:
				return a.primary.Alpha(.12)
			case hovered.Get():
				return a.muted
			default:
				return s.Transparent
			}
		}))
	b.OnHover(inside.Set)
	b.Children(func() {
		ui.Dynamic(func() {
			current := item.Get()
			i, e := current.index, current.entry
			p.renderResultOrder(a, selected.Get, order.Get)
			p.renderResultLead(k, a, e, selected.Get, hovered.Get, order.Peek)
			text := ui.Spans(func() []ui.Span {
				return qpMarkedSpans(e, p.queryText.Get(), selected.Get(), staleQuery(), ink(), quiet())
			}).Style(s.FontSize(p.scaledPanelText(13)), s.Grow(1), s.MinWidth(0), s.MaxLines(1))
			if e.kind == "代码" {
				text.Style(s.Font("monospace"), s.FontSize(p.scaledPanelText(12)))
			} else if e.monospaceTitle {
				text.Style(s.Font("monospace"), s.FontWeight(600))
			}
			if e.lost {
				text.Style(s.Opacity(.5))
			}
			if badge := p.resultBadge(e); badge != "" {
				ui.Text(badge).Style(s.FontSize(p.scaledPanelText(10.5)), s.TextColor(quiet), s.Background(a.muted), s.Radius(4), s.Padding(1, 5), s.NoShrink(true))
			}
			if e.favorite {
				ui.Text("★").Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(k.Color("status-yellow-text")))
			}
			if e.source != "本机" && e.source != p.tr("本机") {
				k.Icon(desktopkit.IconDownload, 12).Style(s.TextColor(quiet))
			}
			ui.Text(e.age).Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(quiet), s.NoShrink(true))
			if i < 9 {
				qpKeycap(p.commandLabel()+strconv.Itoa(i+1), a)
			}
		})
	})
	p.bindPanelRow(b, item)
	return b
}

func (p *quickPanelState) resultBadge(e qpEntry) string {
	if e.smartBadge != "" {
		return e.smartBadge
	}
	switch e.kind {
	case "文件":
		if ext := qpFileExtensionBadge(e); ext != "" {
			return ext
		}
	case "富文本", "文件夹":
	default:
		return ""
	}
	return p.tr(e.kind)
}

func (p *quickPanelState) renderResultOrder(a qpPalette, selected func() bool, order func() int) {
	ui.Show(func() bool { p.observePanel(); return p.inMultiSelect() }, func() {
		badge := ui.Row().Key("order").Style(s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
			switch {
			case order() > 0 && selected():
				return s.Background(a.white)
			case order() > 0:
				return s.Background(a.primary)
			case selected():
				return s.Of(s.BorderWidth(1.5), s.BorderColor(a.white.Alpha(.72)))
			default:
				return s.Of(s.BorderWidth(1.5), s.BorderColor(a.quiet.Alpha(.55)), s.Background(a.background))
			}
		}))
		badge.Children(func() {
			ui.Show(func() bool { return order() > 0 }, func() {
				ui.Text(func() string { return strconv.Itoa(order()) }).
					Style(s.FontSize(p.scaledPanelText(10.5)), s.FontWeight(s.Bold), s.TextColor(func() s.Color {
						if selected() {
							return a.primary
						}
						return a.white
					}))
			})
		})
	})
}

func (p *quickPanelState) renderResultLead(k desktopkit.Kit, a qpPalette, e qpEntry, selected, hovered func() bool, order func() int) {
	type leadState struct {
		selected, hovered, hasPreview bool
		image                         bitmapPreview
	}
	ui.DynamicOn(func() leadState {
		lead := leadState{selected: selected(), hovered: hovered()}
		if e.kind == "图片" || e.kind == "文件" {
			p.observePanel()
			lead.hasPreview = p.quickHasImagePreview(e)
			if lead.hasPreview {
				lead.image = p.quickImage(e)
			}
		}
		return lead
	}, func(state leadState) {
		rowBg := a.background
		switch {
		case state.selected:
			rowBg = a.primary
		case state.hovered && order() == 0:
			rowBg = a.muted
		}
		color := a.quiet
		if state.selected {
			color = a.white.Alpha(.78)
		}
		p.renderRowLeadIcon(k, a, e, state.selected, rowBg, color)
	})
}

func (p *quickPanelState) bindPanelRow(b ui.Element, item *ui.Store[qpIndexedEntry]) {
	b.OnPointerMove(func(x, y float32) {
		index := item.Peek().index
		x, y = b.LocalToWindow(x, y)
		if p.pointerKnown && x == p.pointerX && y == p.pointerY {
			return
		}
		p.pointerKnown, p.pointerX, p.pointerY = true, x, y
		if p.menu != "" || (!p.keyboard && p.hovered == index) {
			return
		}
		p.keyboard, p.hovered = false, index
		p.schedulePreview()
		p.update()
	})
	var doubleClick bool
	b.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerRelease {
			return
		}
		doubleClick = ev.Button == 0 && ev.Clicks == 2
		if ev.Button == 1 {
			p.selectRow(item.Peek().index)
			p.openActions()
		}
	})
	command := ui.Cmd
	if runtime.GOOS != "darwin" {
		command = ui.Ctrl
	}
	b.OnClick(func() {
		mods := ui.Current().Modifiers()
		current := item.Peek()
		p.selectRow(current.index)
		if p.inMultiSelect() || mods&command != 0 {
			p.toggleMultiSelect(current.entry)
			p.input.Focus()
			return
		}
		if mods&ui.Shift != 0 {
			p.restore(true, true, false)
		} else if doubleClick {
			action := p.live.d.live.config.Config.Desktop.QuickPanelDoubleClickOrDefault()
			reopen := action == config.QuickPanelDoubleClickPasteReopen
			p.restore(action == config.QuickPanelDoubleClickPaste || reopen, false, reopen)
		}
	})
}

func (p *quickPanelState) imageGrid(k desktopkit.Kit, a qpPalette, rememberRow func(string, ui.Element)) {
	grid := ui.Column().Key("image-wall").Style(s.Width(s.Fill)).OnScroll(func(ev ui.ScrollEvent) bool {
		rows := int(math.Round(float64(ev.DY) / 30))
		if p.bottomUp {
			rows = -rows
		}
		p.gridTop = max(0, min(p.gridTop+rows, max(0, (len(p.rows)+2)/3-p.imageGridVisibleRows())))
		p.update()
		return true
	})
	grid.Children(func() {
		ui.For(func() []int {
			p.observePanel()
			rows := slices.Clone([]int{0, 1, 2}[:p.imageGridVisibleRows()])
			if p.bottomUp {
				slices.Reverse(rows)
			}
			return rows
		}, func(i int) int { return i }, func(row int) {
			ui.Row().Key(row).Style(s.Width(s.Fill), s.Height(90), s.Gap(4)).Children(func() {
				for col := range 3 {
					ui.ForStore(func() []qpIndexedEntry {
						p.observePanel()
						at := p.gridTop*3 + row*3 + col
						if at >= len(p.rows) {
							return []qpIndexedEntry{{index: -1}}
						}
						return []qpIndexedEntry{{index: at, entry: p.rows[at]}}
					}, func(item qpIndexedEntry) string { return item.entry.id }, func(item *ui.Store[qpIndexedEntry]) {
						if item.Peek().index < 0 {
							ui.Column().Style(s.Grow(1), s.Height(86))
							return
						}
						tile := p.imageTile(k, a, item, row*3+col)
						rememberRow(item.Peek().entry.id, tile)
					})
				}
			})
		})
	})
}

func (p *quickPanelState) imageTile(k desktopkit.Kit, a qpPalette, item *ui.Store[qpIndexedEntry], slot int) ui.Element {
	id := item.Peek().entry.id
	order := ui.NewMemo(func() int { p.observePanel(); return p.multiOrder(id) })
	b := ui.ButtonBase().Key(id).Label(func() string { return p.tr("图片：") + item.Get().entry.title }).KeepFocus().
		Style(s.Grow(1), s.MinWidth(0), s.Height(86), s.Padding(2), s.Radius(7), s.BorderWidth(2), s.Overflow(s.Clip), s.BorderColor(func() s.Color {
			p.observePanel()
			if item.Get().index == p.selected {
				return a.primary
			}
			if order.Get() > 0 {
				return a.primary.Alpha(.55)
			}
			return a.border
		}))
	b.Children(func() {
		ui.Dynamic(func() {
			e := item.Get().entry
			ui.DynamicOn(func() bitmapPreview {
				p.observePanel()
				return p.quickImage(e)
			}, func(img bitmapPreview) {
				switch {
				case img.source != nil:
					img.element().Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(5))
				case e.previewError != "":
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						k.Icon(desktopkit.IconImage, 24).Style(s.TextColor(a.quiet))
					})
				default:
					k.ShimmerBox(5).Key("img-skel").Style(s.Width(s.Fill), s.Height(s.Fill))
				}
			})
			ui.Show(func() bool { return order.Get() > 0 }, func() {
				ui.Row().Key("img-order").Style(s.Position(s.Absolute), s.Left(5), s.Top(5), s.Width(18), s.Height(18), s.Radius(9), s.Background(a.primary), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(func() string { return strconv.Itoa(order.Get()) }).Style(s.FontSize(p.scaledPanelText(10.5)), s.FontWeight(s.Bold), s.TextColor(a.white))
				})
			})
			if e.sourceAppIcon != nil || e.sourceAppName != "" {
				ui.Box().Key("img-grid-app").Style(s.Position(s.Absolute), s.Left(4), s.Bottom(4), s.Width(20), s.Height(20), s.Radius(5), s.Background(a.background.Alpha(.9)), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {
					if e.sourceAppIcon != nil {
						ui.Image(func() ui.ImageSource { return e.sourceAppIcon }).Fit(ui.Contain).Key("ico").Style(s.Width(14), s.Height(14), s.Radius(3)).AccessHidden(true)
					} else {
						k.Icon(desktopkit.IconPackage, 11).Style(s.TextColor(a.quiet))
					}
				})
			}
			ui.Row().Style(s.Position(s.Absolute), s.Right(4), s.Bottom(4)).Children(func() { qpKeycap(p.commandLabel()+strconv.Itoa(slot+1), a) })
		})
	})
	p.bindPanelRow(b, item)
	return b
}

func (p *quickPanelState) emptyView(a qpPalette) {
	title := func() string {
		p.observePanel()
		switch {
		case p.live.d.live.readError != "":
			return p.tr(p.live.d.live.readError)
		case p.search().buffer != "":
			return p.tr("没有匹配“") + p.search().buffer + p.tr("”的内容")
		case p.hasActiveFilter():
			return p.tr("没有符合条件的内容")
		default:
			return p.tr("还没有剪贴板历史")
		}
	}
	hint := func() string {
		p.observePanel()
		if p.live.d.live.readError != "" || !p.hasActiveFilter() {
			return p.tr("在任意设备上复制内容，都会出现在这里。")
		}
		if len(p.multiIDs) > 0 {
			return fmt.Sprintf(p.tr("已保留已选中的 %d 项，清空筛选即可查看"), len(p.multiIDs))
		}
		return p.tr("试试其他关键词或筛选条件")
	}
	ui.Column().Style(s.Width(s.Fill), s.MinHeight(220), s.Gap(10), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Style(s.FontSize(p.scaledPanelText(15)), s.FontWeight(s.Bold))
		ui.Text(hint).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet))
		ui.Show(func() bool { p.observePanel(); return p.hasActiveFilter() }, func() {
			options := func() []historyRelaxation { p.observePanel(); return p.relaxations() }
			ui.Show(func() bool { return len(options()) > 0 }, func() {
				ui.Text(p.tr("试试放宽：")).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet))
			})
			type relaxItem struct {
				historyRelaxation
				index int
			}
			ui.For(func() []relaxItem {
				relaxations := options()
				rows := make([]relaxItem, len(relaxations))
				for i, r := range relaxations {
					rows[i] = relaxItem{r, i}
				}
				return rows
			}, func(item relaxItem) string { return item.id }, func(item relaxItem) {
				b := ui.ButtonBase().Key(item.id).Label(item.label).KeepFocus().
					Style(s.Width(s.Fill), s.Height(30), s.Radius(7), s.Padding(0, 10), s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center), s.Background(func() s.Color {
						p.observePanel()
						if item.index == p.relaxCursor {
							return a.muted
						}
						return s.Transparent
					}))
				b.Children(func() {
					qpKeycap(p.commandLabel()+strconv.Itoa(item.index+1), a)
					ui.Text(item.label).Style(s.FontSize(p.scaledPanelText(13)), s.Grow(1))
					ui.Textf(p.tr("%d 条"), item.count).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet))
				})
				b.OnClick(func() { p.relax(item.id); p.input.Focus() })
			})
			ui.Button(p.tr("清空筛选")).KeepFocus().OnClick(func() { p.clear(); p.input.Focus() })
		}, func() {
			ui.Text(func() string {
				p.observePanel()
				d := p.live.d
				bindings := panelToggleBindings(&d.live.config.Config.Desktop)
				if len(bindings) == 0 {
					return ""
				}
				labels := make([]string, len(bindings))
				for i, binding := range bindings {
					labels[i] = d.shortcutLabel(binding)
				}
				return p.tr("随时唤起  ") + strings.Join(labels, " / ")
			}).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet), s.Width(s.Fill), s.TextAlign(s.Center), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
}
func (p *quickPanelState) satellite() {
	p.renderSatellite(nil)
}

func (p *quickPanelState) renderSatellite(win *mygo.Window) {
	c := ui.Current()
	a := p.palette()
	k := desktopkit.Kit{Dark: p.theme == "dark" || (p.theme == "system" && c.Theme().Dark), Colors: p.colors}
	k.Apply()
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(a.background), s.TextColor(a.foreground))
	windowchrome.DecorateFloatingRoot(win, root, a.border, k.Dark, true)
	type satelliteMode uint8
	const (
		previewMode satelliteMode = iota
		menuMode
		multiMode
	)
	root.Children(func() {
		ui.DynamicOn(func() satelliteMode {
			p.observePanel()
			switch {
			case p.menu != "":
				return menuMode
			case p.inMultiSelect():
				return multiMode
			default:
				return previewMode
			}
		}, func(mode satelliteMode) {
			switch mode {
			case menuMode:
				p.renderPanelMenu(k, a)
			case multiMode:
				p.renderMultiSatellite(k, a)
			default:
				p.renderPanelPreview(k, a)
			}
		})
	})
	ui.Watch(func() uint64 { return p.panelRevision().Get() }, func(_, _ uint64) {
		if p.visible && p.onUpdate != nil {
			p.withPanelTextMeasure(c, func() {
				if w, h := p.satelliteSize(); w != p.satelliteWidth || h != p.satelliteHeight {
					p.onUpdate()
				}
			})
		}
	})
}

func (p *quickPanelState) renderPanelMenu(k desktopkit.Kit, a qpPalette) {
	ui.DynamicOn(func() string {
		p.observePanel()
		return p.menu + "\x00" + p.menuReturn + "\x00" + p.live.d.currentLanguage()
	}, func(_ string) {
		if p.menu == "send" && p.menuReturn == "main" {
			ui.Row().Key("menu-hdr-back").Style(s.Width(s.Fill), s.Padding(qpSatelliteMenuPad), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				backBtn := ui.ButtonBase().Key("menu-back").Label(p.tr("返回")).KeepFocus().
					Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.Radius(4), s.Hover(s.Background(a.muted)))
				backBtn.Children(func() {
					ui.Text("←").Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet))
					ui.Text(p.tr("发送到")).Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet))
				})
				backBtn.OnClick(func() { p.leaveSendMenu(); p.input.Focus() })
			})
			return
		}
		ui.Text(p.menuTitle()).Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet), s.NoShrink(true), s.Padding(qpSatelliteMenuPad))
	})
	scroll := k.Scroll().Key("satellite-menu-scroll").TrackScroll(p.satelliteScrollState()).Style(s.Grow(1), s.MinHeight(0))
	scroll.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(qpSatelliteMenuListPad), s.Gap(qpSatelliteMenuRowGap)).Children(func() {
			type menuRow struct {
				action    qpAction
				index     int
				separator bool
			}
			ui.ForStore(func() []menuRow {
				p.observePanel()
				actions := p.actions()
				rows := make([]menuRow, 0, len(actions)+1)
				for i, act := range actions {
					if act.separatorBefore {
						rows = append(rows, menuRow{
							action:    qpAction{id: "sep:" + act.id},
							index:     -1,
							separator: true,
						})
					}
					rows = append(rows, menuRow{action: act, index: i})
				}
				return rows
			}, func(row menuRow) string { return row.action.id }, func(item *ui.Store[menuRow]) {
				if item.Peek().separator {
					sepCol := a.border
					if k.Dark {
						sepCol = k.Color("border-button-default")
					}
					ui.Box().Key(item.Peek().action.id).Style(s.Width(s.Fill), s.Height(qpSatelliteMenuSepHeight), s.Padding(0, 10), s.Justify(s.Center), s.NoShrink(true)).AccessHidden(true).Children(func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(sepCol))
					})
					return
				}
				highlighted := func() bool {
					p.observePanel()
					return item.Get().index == p.cursor
				}
				b := ui.ButtonBase().Key(item.Peek().action.id).Label(func() string {
					p.observePanel()
					return p.actionLabel(item.Get().action)
				}).KeepFocus().Disabled(func() bool {
					return !item.Get().action.enabled
				}).Style(s.Width(s.Fill), s.Height(qpSatelliteMenuRowHeight), s.Padding(0, 10, 0, 10), s.Radius(7), s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.Dynamic(func() s.Attr {
					row := item.Get().action
					attrs := s.Of()
					if !row.enabled {
						attrs = s.Of(attrs, s.Opacity(.45))
					}
					if highlighted() {
						return s.Of(attrs, s.Background(a.primary), s.TextColor(a.white))
					}
					if row.enabled {
						return s.Of(attrs, s.Hover(s.Background(a.muted)))
					}
					return attrs
				}))
				b.Children(func() {
					ui.Dynamic(func() {
						row := item.Get().action
						if row.icon != "" {
							k.Icon(row.icon, 13).Style(s.NoShrink(true), s.TextColor(func() s.Color {
								if highlighted() {
									return a.white
								}
								return a.quiet
							}))
						}
						ui.Text(func() string {
							p.observePanel()
							return p.actionLabel(row)
						}).Style(s.FontSize(p.scaledPanelText(13)), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						if row.hasOnline {
							ui.Box().Key("dot").Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(func() s.Color {
								if row.online {
									if highlighted() {
										return a.white
									}
									return k.Color("status-lime-text")
								}
								if highlighted() {
									return a.white.Alpha(.45)
								}
								return a.quiet.Alpha(.35)
							})).AccessHidden(true)
						}
						if row.shortcut != "" {
							qpKeycap(row.shortcut, a)
						}
						if row.submenu {
							ui.Text("›").Style(s.FontSize(p.scaledPanelText(14)), s.NoShrink(true), s.TextColor(func() s.Color {
								if highlighted() {
									return a.white.Alpha(.85)
								}
								return a.quiet
							})).AccessHidden(true)
						}
					})
				})
				b.OnClick(func() { p.runAction(item.Peek().action.id) })
			})
		})
	})
	ui.Text(p.tr("↑↓ 选择 · ⏎ 执行 · esc 返回")).Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet), s.Padding(10, 12), s.NoShrink(true))
}

func (p *quickPanelState) renderPanelPreview(k desktopkit.Kit, a qpPalette) {
	type previewItem struct {
		entry qpEntry
		image bool
	}
	ui.For(func() []previewItem {
		p.observePanel()
		if e := p.previewEntry(); e != nil {
			return []previewItem{{*e, p.quickHasImagePreview(*e)}}
		}
		return nil
	}, func(item previewItem) string { return item.entry.id }, func(item previewItem) {
		e := item.entry
		if p.lastPreviewID != e.id {
			p.lastPreviewID = e.id
			p.satelliteScrollState().ScrollTo(0, 0)
		}
		if item.image {
			p.imagePreview(k, a, e)
			return
		}
		p.telemetry.onPreviewReady(e.id)
		if e.sourceAppName != "" {
			ui.Row().Key("sat-app-header").Style(s.Width(s.Fill), s.Padding(qpSatelliteHeaderPadTop, qpSatelliteHeaderPadSide, qpSatelliteHeaderPadBot, qpSatelliteHeaderPadSide), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if e.sourceAppIcon != nil {
					ui.Image(func() ui.ImageSource { return e.sourceAppIcon }).Fit(ui.Contain).Key("sat-app-ico").Style(s.Width(16), s.Height(16), s.Radius(4), s.NoShrink(true)).AccessHidden(true)
				} else {
					ui.Box().Key("sat-app-fallback").Style(s.Width(16), s.Height(16), s.Radius(4), s.Background(a.muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).AccessHidden(true).Children(func() {
						k.Icon(desktopkit.IconPackage, 10).Style(s.TextColor(a.quiet))
					})
				}
				ui.Text(e.sourceAppName).Key("sat-app-name").Style(s.FontSize(p.scaledPanelText(11.5)), s.FontWeight(600), s.TextColor(a.foreground), s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
				ui.Text("· "+p.tr(e.kind)+" · "+e.age+" · "+e.source).Key("sat-meta").Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet), s.SingleLine(true), s.NoShrink(true))
			})
		} else {
			title := p.tr(e.kind) + " · " + e.age + p.tr(" · 来自 ") + e.source
			ui.Text(title).Style(s.FontSize(p.scaledPanelText(11)), s.TextColor(a.quiet), s.NoShrink(true), s.Padding(qpSatelliteHeaderPadTop, qpSatelliteHeaderPadSide, qpSatelliteHeaderPadBot, qpSatelliteHeaderPadSide))
		}
		scroll := k.Scroll().Key("satellite-scroll--"+e.id).TrackScroll(p.satelliteScrollState()).Style(s.Grow(1), s.MinHeight(0))
		scroll.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(qpSatelliteBodyPadTop, qpSatelliteBodyPadSide, qpSatelliteBodyPadBot, qpSatelliteBodyPadSide), s.Gap(qpSatelliteBodyGap)).Children(func() {
				ui.DynamicOn(func() qpPreviewBodyKey {
					p.observePanel()
					return p.quickPreviewBodyKey(e)
				}, func(bodyKey qpPreviewBodyKey) {
					if bodyKey.smartKind != "" {
						if v, ok := p.quickEntry(e.id); ok && p.renderQuickSmartPreview(k, v) {
							return
						}
					}
					switch e.kind {
					case "链接":
						ui.Text(e.title).Style(s.FontSize(p.scaledPanelText(14)), s.FontWeight(s.Bold), s.Width(s.Fill)).Selectable()
						ui.Text(e.text).Style(s.FontSize(p.scaledPanelText(12)), s.TextColor(a.quiet), s.Width(s.Fill)).Selectable()
					case "文件":
						for file := range strings.SplitSeq(e.text, "\n") {
							ui.Row().Style(s.Width(s.Fill), s.Gap(qpSatelliteFileRowGap), s.Align(s.Center)).Children(func() {
								k.Icon(desktopkit.IconFile, qpSatelliteFileIconSize).Style(s.Shrink(0))
								ui.Text(file).Style(s.FontSize(p.scaledPanelText(13)), s.Grow(1), s.MinWidth(0))
							})
						}
					default:
						text := ui.Text(e.text).Style(s.FontSize(p.scaledPanelText(14)), s.Width(s.Fill)).Selectable()
						if e.kind == "代码" {
							text.Style(s.Font("monospace"), s.FontSize(p.scaledPanelText(12)))
						}
					}
				})
			})
		})
		p.renderSatelliteTags(k, a, e)
	})
}

func (p *quickPanelState) pasteTargetLabel() string {
	if p.live.system != nil && p.live.system.CanPaste {
		if p.live.system.TargetName == "" {
			return p.tr("粘贴到原应用")
		}
		return p.tr("粘贴到 ") + p.live.system.TargetName
	}
	return p.tr("复制到剪贴板")
}
