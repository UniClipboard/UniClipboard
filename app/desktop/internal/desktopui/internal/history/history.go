package history

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

var (
	easeHistorySlider = ui.CubicBezier(.32, .72, 0, 1)
	easeHistoryStage  = ui.CubicBezier(.22, 1, .36, 1)
)

func (d *Page) sidebar(k desktopkit.Kit) {
	k.SidebarNav(&d.browser.Scope, desktopkit.SidebarNavProps{
		Label: d.tr("资料库"), ReadSections: d.historySidebarSections, ReadCount: d.historySidebarCount,
		OnEvent: func() {
			d.handleHistorySidebar()
			d.host.Publish()
		},
	}).Style(style.Grow(1))
}

func (d *Page) historySidebarSections() []desktopkit.SidebarNavSection {
	d.revision.Signal().Get()
	tags := []desktopkit.SidebarNavItem{}
	for _, tag := range d.browser.Tags {
		if !tag.Sidebar {
			continue
		}
		tags = append(tags, desktopkit.SidebarNavItem{ID: "tag:" + tag.ID, Label: d.browser.TagLabel(tag.ID), Swatch: tag.Color})
	}
	devices := []desktopkit.SidebarNavItem{}
	for _, v := range d.browser.Sources {
		if v.ID == "local" {
			continue
		}
		devices = append(devices, sourceItem(d.tr, v.ID, v.Name, v.DeviceInfo, v.Online, v.Connecting))
	}
	return []desktopkit.SidebarNavSection{
		{ID: "library", Items: []desktopkit.SidebarNavItem{{ID: "all", Label: d.tr("全部项目"), Icon: desktopkit.IconHistory}, {ID: "pinned", Label: d.tr("已收藏"), Icon: desktopkit.IconPin}}},
		{ID: "tags", Title: d.tr("标签"), Items: tags, Action: &desktopkit.NavAction{Label: d.tr("管理标签"), Icon: desktopkit.IconAdd}, More: &desktopkit.NavAction{Label: fmt.Sprintf(d.tr("全部标签 · %d"), len(d.browser.Tags))}},
		{ID: "devices", Title: d.tr("设备"), Items: devices, Action: &desktopkit.NavAction{Label: d.tr("设备管理"), Icon: desktopkit.IconChevronRight}},
	}
}

// Counts arrive after the history page. Bind them independently so a count
// update cannot replace a pressed scope button before pointer release.
func (d *Page) historySidebarCount(id string) string {
	d.revision.Signal().Get()
	if id == "all" {
		return d.CountLabel()
	}
	count, ok := d.browser.History.ScopeCount(id)
	if !ok {
		return ""
	}
	return strconv.FormatUint(count, 10)
}

func (d *Page) handleHistorySidebar() {
	cmd, section := d.browser.Scope.Command()
	if section == "tags" && (cmd == desktopkit.NavSectionAction || cmd == desktopkit.NavMore) {
		d.OpenTagManager()
	}
	manageDevices := section == "devices" && cmd == desktopkit.NavSectionAction
	if d.browser.Scope.Changed() || manageDevices {
		defer d.host.Post()
		d.host.Notice("")
		switch {
		case manageDevices:
			d.host.ManageDevices()
		case strings.HasPrefix(d.browser.Scope.Value, "tag:"):
			d.browser.Search.Tags, d.browser.Search.Sources = []string{strings.TrimPrefix(d.browser.Scope.Value, "tag:")}, nil
		case strings.HasPrefix(d.browser.Scope.Value, "device:"):
			d.browser.Search.Sources, d.browser.Search.Tags = []string{strings.TrimPrefix(d.browser.Scope.Value, "device:")}, nil
		default:
			d.browser.Search.Tags, d.browser.Search.Sources = nil, nil
			if d.browser.Scope.Value == "pinned" {
				d.browser.Search.Favorite = false
			}
		}
		d.host.CollapseSidebar()
	}
}

func (d *Page) Workspace(k desktopkit.Kit, dims frame.Layout) frame.Workspace {
	d.compact = dims.Compact
	c := ui.Current()
	revision := d.revision.Signal()
	layout := ui.NewSignal(d.browser.Layout)
	cardSize := ui.NewSignal(d.gridSize)
	sortOpen := ui.NewSignal(false)
	ui.Watch(sortOpen.Get, func(open, _ bool) { d.sortMenuOpen = open })
	ui.Watch(revision.Get, func(_, _ uint64) {
		layout.Set(d.browser.Layout)
		cardSize.Set(d.gridSize)
		sortOpen.Set(d.sortMenuOpen)
	})

	hostLeadingW, hostTrailingW := dims.LeadingWidth, dims.TrailingWidth
	if dims.Trailing && hostTrailingW <= 0 {
		hostTrailingW = 144
	}
	if dims.Leading && hostLeadingW <= 0 {
		hostLeadingW = 144
	}
	scale := dims.Scale
	metrics := func() desktopkit.ToolbarMetrics {
		return desktopkit.ToolbarLayoutWithHost(c, scale, 0, hostLeadingW, hostTrailingW)
	}
	ui.Watch(func() bool { return metrics().Narrow }, func(narrow, _ bool) {
		if narrow && !d.wasNarrow {
			d.narrowSearchOpen = d.browser.Search.WasFocused || d.browser.Search.Restore || d.filterOpen
			d.browser.Search.Restore = d.browser.Search.Restore || d.browser.Search.WasFocused
			d.browser.Search.HadActivity = d.browser.Search.HadActivity || d.narrowSearchOpen
		} else if !narrow && d.wasNarrow {
			d.narrowSearchOpen = false
		}
		d.wasNarrow = narrow
		revision.Set(revision.Peek() + 1)
	})
	detailOpen := func() bool {
		revision.Get()
		return d.browser.Layout != "grid" && d.detailOpen
	}
	drawerOpen := func() bool {
		revision.Get()
		return d.browser.Layout == "grid" && d.inspector && d.browser.Current() != nil
	}
	closeDetail := func() {
		d.CloseDetails()
		d.host.Publish()
	}
	ui.Shortcut(0, ui.KeyEscape, func() {
		switch {
		case drawerOpen():
			closeDetail()
		case len(d.browser.VisibleRows()) == 0 && (d.browser.Filters().HasActiveSearchOrFilter() || d.isSearchUnavailableState()) &&
			!d.tagsOpen && !d.tagEditor.open && !d.actionResult.open && !d.host.Blocked() && !d.filterOpen && !d.sortMenuOpen && !d.narrowSearchOpen:
			d.clearAllHistoryFilters()
			d.host.Publish()
		}
	})

	return frame.Workspace{
		Props: desktopkit.SplitViewProps{
			Title:        d.historyHeadingTitle(),
			ToolbarLabel: d.tr("工具栏"),
			ReadSubtitle: func() string {
				revision.Get()
				items := d.browser.VisibleRows()
				switch {
				case d.isSearchUnavailableState():
					return "—"
				case len(items) == 0 && d.browser.ForegroundLoading && !d.browser.Loaded:
					return ""
				default:
					return strconv.Itoa(len(items))
				}
			},
			ReadSubtitleMuted: func() bool {
				revision.Get()
				return d.browser.Loaded && d.browser.ShowForegroundLoading() && d.browser.DisplayedKey != d.browser.QueryKey()
			},
			ReadToolbarLoading: func() bool { revision.Get(); return d.browser.ShowForegroundLoading() },
			Sidebar:            func() { d.sidebar(k) },
			DetailOpen:         detailOpen,
			BackLabel:          d.tr("返回历史"),
			OnDetailBack:       closeDetail,
			DrawerOpen:         drawerOpen,
			DrawerLabel:        d.tr("历史详情"),
			DrawerWidth:        436,
			DrawerInset:        8,
			DrawerRadius:       12,
			SearchCentered:     true,
			ReadSearchTakeover: func() bool { revision.Get(); return metrics().Narrow && d.narrowSearchOpen },
			SearchCloseLabel:   d.tr("收起搜索"),
			OnSearchClose: func() {
				d.narrowSearchOpen, d.filterOpen, d.browser.Search.Open = false, false, false
				d.browser.Search.ReturnFocus = true
				d.host.Publish()
			},
			Drawer: func() {
				d.gridDetailDrawer(k, nil)
			},
			Search: func() {
				ui.DynamicOn(func() bool { return metrics().Narrow }, func(narrow bool) {
					tm := metrics()
					tm.Narrow = narrow
					d.historySearch(k, tm)
				})
			},
			ToolbarLeading: func() {
				d.renderHistoryLayoutControls(k, layout, cardSize, sortOpen, closeDetail)
			},
		},
		Body: func() {
			stage := ui.Row().Key("v3-layout-stage").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch),
				style.Overflow(style.Clip)).Role(ui.RoleRegion).Label(d.historyHeadingTitle()).TabStop(false)
			ui.Watch(func() bool { revision.Get(); return d.browser.Search.FocusHistory }, func(focus, _ bool) {
				if focus {
					d.browser.Search.FocusHistory = false
					stage.Focus(ui.FocusOptions{PreventScroll: true})
				}
			})
			stage.Children(func() {
				ui.DynamicOn(layout.Get, func(mode string) {
					d.historyBody(k, stage, mode, scale, detailOpen)
				})
			})
		},
		Overlay: func() {
			d.renderHistoryQuickLook(k)
		},
	}
}

// A preview enables the action. The service always reads the leased original.
func (d *Page) fileImageLabel(v *browse.Entry) string {
	if !d.FileImageCopy || v == nil || v.Kind != desktopkit.KindFile || v.Picture == nil {
		return ""
	}
	parts := d.browser.Items[v.ID].Parts
	if len(parts) != 1 || parts[0].Kind != "file" || !parts[0].Available {
		return ""
	}
	detail, ok := d.browser.Details.Cached(v.ID)
	if !ok || detail.Picture == nil {
		return ""
	}
	switch detail.Picture.FileCopy {
	case history.CopyImage:
		return "复制图片"
	case history.CopyFirstFrame:
		return "复制首帧"
	default:
		return ""
	}
}

func (d *Page) renderHistoryQuickLook(k desktopkit.Kit) {
	revision := d.revision.Signal()
	ui.Show(func() bool { revision.Get(); return d.quickLook && d.browser.Current() != nil }, func() {
		v := d.browser.Current()
		image := d.entryImage(*v)
		copyLabel := "复制图片"
		if v.Kind == desktopkit.KindFile {
			copyLabel = "复制文件"
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(current, _ bool) {
			if !current {
				d.quickLook = false
				d.host.Publish()
			}
		})
		id := v.ID
		restore := func() {
			if d.browser.Selected == id {
				d.Copy()
			}
			open.Set(false)
		}
		primary := restore
		var actions func()
		if label := d.fileImageLabel(v); label != "" {
			copyLabel = label
			primary = func() { d.copyFileImage(id); open.Set(false) }
			actions = func() {
				k.Button(d.tr("复制文件"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).OnClick(restore)
			}
		}
		k.QuickLook(desktopkit.QuickLookProps{
			Open: open, Title: desktopkit.SingleLineText(d.browser.EntryTitle(*v)), CloseLabel: d.tr("关闭预览"),
			Src: image.Source, Alt: v.Title, ImageDrawOver: image.DrawOver(), PrimaryLabel: d.tr(copyLabel),
			OnPrimary: primary, OnEnter: restore,
		}, actions)
	})
}

func (d *Page) renderHistoryLayoutControls(k desktopkit.Kit, layout *ui.Signal[string], cardSize *ui.Signal[float64], sortOpen *ui.Signal[bool], closeDetail func()) {
	revision := d.revision.Signal()
	ui.Row().Key("layout-controls").Style(style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Show(func() bool {
			revision.Get()
			return layout.Get() == "grid" && !d.compact && len(d.browser.VisibleRows()) != 0
		}, func() {
			ui.Row().Key("card-size-reveal").Style(style.Width(124), style.Height(30), style.Margin(0, 6, 0, 0),
				style.Gap(7), style.Padding(0, 4), style.Align(style.Center), style.NoShrink(true),
				style.Overflow(style.Clip), style.Enter(style.Width(0), style.Opacity(0)),
				style.Exit(style.Width(0), style.Opacity(0)),
				ui.Animate(&ui.Transition{Width: true, Opacity: true,
					Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: easeHistorySlider}})).
				Children(func() {
					k.Icon(desktopkit.IconGrid, 13).Key("small").Style(style.TextColor(k.Color("text-tertiary")))
					k.Slider(cardSize, desktopkit.SliderProps{Label: d.tr("卡片大小"), Min: 0, Max: 1, Step: .05, Compact: true}).
						Key("card-size").Style(style.Width(74)).OnChange(func() {
						d.SetGridSize(cardSize.Peek())
					})
					ui.Box().Key("large").Style(style.Width(13), style.Height(13), style.Radius(2.5), style.BorderWidth(1.4),
						style.BorderColor(k.Color("text-tertiary")), style.NoShrink(true)).AccessHidden(true)
				})
		})
		ui.DynamicOn(func() engineapi.HistorySearchSort { revision.Get(); return d.browser.SortMode() }, func(sortMode engineapi.HistorySearchSort) {
			sortLabel := d.tr("最近使用")
			if sortMode == engineapi.HistorySearchSortCreatedAt {
				sortLabel = d.tr("最近记录")
			}
			k.ToolbarIconMenu(desktopkit.ToolbarIconMenuProps{
				Icon: desktopkit.IconSort, Label: d.tr("排序方式"),
				Tooltip: fmt.Sprintf(d.tr("排序：%s"), sortLabel), Open: sortOpen,
				Active: sortMode == engineapi.HistorySearchSortCreatedAt, ActiveColor: k.Color("accent-500"),
				Items: []desktopkit.MenuEntry{
					{ID: string(engineapi.HistorySearchSortRecentUse), Label: d.tr("最近使用"), Subtitle: d.tr("复制或粘贴后移到最前"), Checked: sortMode == engineapi.HistorySearchSortRecentUse},
					{ID: string(engineapi.HistorySearchSortCreatedAt), Label: d.tr("最近记录"), Subtitle: d.tr("按最近记录时间倒序"), Checked: sortMode == engineapi.HistorySearchSortCreatedAt},
				},
				OnChoose: func(id string) {
					d.browser.SetSortMode(engineapi.HistorySearchSort(id), d.host.Edit)
					d.host.Publish()
				},
			}).Key("history-sort").Style(style.Margin(0, 6, 0, 0))
		})
		k.SegmentedControl(desktopkit.SegmentedControlProps{
			Label: d.tr("显示方式"), Value: layout, Toolbar: true,
			Items: []desktopkit.SegmentedItem{
				{Value: "list", Label: d.tr("列表"), Icon: desktopkit.IconList, IconOnly: true},
				{Value: "grid", Label: d.tr("网格"), Icon: desktopkit.IconGrid, IconOnly: true},
			},
		}).Key("layout").OnChange(func() {
			d.browser.Layout = layout.Peek()
			closeDetail()
		})
	})
}

type historyContentState struct {
	empty, cold, waiting, showLoading bool
}

func (d *Page) historyBody(k desktopkit.Kit, stage ui.Element, mode string, scale float32, detailOpen func() bool) {
	revision := d.revision.Signal()
	state := func() historyContentState {
		revision.Get()
		empty := len(d.browser.VisibleRows()) == 0
		return historyContentState{empty: empty, cold: empty && d.browser.ForegroundLoading && !d.browser.Loaded,
			waiting: empty && d.browser.ForegroundLoading, showLoading: empty && d.browser.ShowForegroundLoading()}
	}
	ui.Row().Key(mode).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		ui.DynamicOn(state, func(state historyContentState) {
			showColdDetail := state.cold && mode == "list" && !d.compact
			pane := desktopkit.PaneList
			if mode == "grid" || state.empty && !showColdDetail {
				pane = desktopkit.PaneMain
			}
			k.Pane(desktopkit.PaneProps{Kind: pane, Label: d.tr("历史列表"), DetailOpen: detailOpen, ContentScale: scale}, func() {
				d.renderHistoryResults(k, stage, mode, state)
			}).Key("browse")
			if mode != "grid" && (showColdDetail || !state.empty) {
				k.Pane(desktopkit.PaneProps{Kind: desktopkit.PaneDetail, Label: d.tr("历史详情"), DetailOpen: detailOpen, ContentScale: scale},
					func() {
						if showColdDetail {
							if state.showLoading {
								d.coldStartDetailSkeleton(k)
							}
							return
						}
						d.detail(k)
					}).Key("detail")
			}
		})
	})
}

func (d *Page) renderHistoryResults(k desktopkit.Kit, stage ui.Element, mode string, state historyContentState) {
	revision := d.revision.Signal()
	results := ui.Column().Key("results-stage").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch))
	desktopkit.ApplyStaleDimming(results, func() bool { revision.Get(); return !state.empty && d.browser.ShowForegroundLoading() })
	results.Children(func() {
		switch {
		case state.cold && state.showLoading:
			if mode == "grid" {
				d.coldStartGridSkeleton(k)
			} else {
				d.coldStartListSkeleton(k)
			}
		case state.waiting && state.showLoading:
			ui.Column().Key("history-loading").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center),
				style.Justify(style.Center), style.Gap(10)).Children(func() {
				ui.Spinner().Key("spin").Style(style.Width(18), style.Height(18), style.TextColor(k.Color("text-tertiary")))
				k.Text(d.tr("正在读取历史…"), secondary).Key("lbl")
			})
		case state.waiting:
		case state.empty:
			d.historyEmptyState(k)
		default:
			type rowsVersion struct {
				result, content uint64
				size            float64
				displayed       string
			}
			// mygo publishes TrackScroll after presenting a frame. A final
			// move and release can share that frame, so keep the same list
			// until the next frame can restore the published position.
			keepRows := ui.NewSignal(false)
			ui.Watch(func() bool { return k.ScrollbarPressed(&d.list) }, func(pressed, wasPressed bool) {
				if pressed {
					keepRows.Set(true)
				} else if wasPressed {
					// Watch owns the loop and cancels it on a new press or unmount.
					first := true
					ui.OnFrame(func(ui.Frame) bool {
						if first {
							first = false
							return true
						}
						keepRows.Set(false)
						return false
					})
				}
			})
			listKit := k.WithListScrollbar(&d.list)
			var lastRows rowsVersion
			hasRows := false
			ui.DynamicOn(func() rowsVersion {
				revision.Get()
				if (d.list.MenuOpen() || keepRows.Get()) && hasRows {
					return lastRows
				}
				lastRows = rowsVersion{d.browser.Revision, d.browser.ContentRevision, d.gridSize, d.browser.DisplayedKey}
				hasRows = true
				return lastRows
			}, func(_ rowsVersion) {
				// PaneMain fills the stage, which survives list/grid switches and resizes.
				d.List(listKit, d.browser.VisibleRows(), stage.LayoutBounds().W)
			})
		}
	})
}

func (d *Page) previewTextWhileLoading(v browse.Entry) (string, bool) {
	if !d.browser.DetailBusy || v.ContentError != "" || v.Preview == "" {
		return "", false
	}
	if v.Kind != desktopkit.KindText && v.Kind != desktopkit.KindCode {
		return "", false
	}
	if it, ok := d.browser.Items[v.ID]; ok {
		for _, p := range it.Parts {
			if p.MIME == "text/html" {
				return "", false
			}
		}
	}
	return v.Preview, true
}

func (d *Page) renderDetailImagePreview(k desktopkit.Kit, v browse.Entry, height float32) {
	img := d.entryImage(v)
	upgrading := v.Picture != nil && v.Picture.Edge > 0
	stage := ui.Box().Key("img-stage").Style(style.Width(style.Fill), style.Height(height), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center))
	stage.Children(func() {
		if img.Source == nil {
			k.ShimmerBox(8).Key("img-skel").Style(style.Width(style.Fill), style.Height(style.Fill))
			return
		}
		im := img.Element().Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(height),
			style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{
				Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true},
			}))
		if upgrading {
			im.Style(style.Blur(6))
			if !ui.Current().Preferences().ReduceMotion {
				im.Style(style.Scale(1.03))
			}
		}
		if upgrading && d.browser.ShowDetailLoading() {
			ui.Row().Key("hd-badge").Style(style.Position(style.Absolute), style.Right(10), style.Bottom(10), style.Padding(4, 9), style.Radius(999), style.Gap(5), style.Align(style.Center), style.Background(style.RGBA(17, 17, 20, .64)), style.ZIndex(2)).Children(func() {
				ui.Spinner().Key("spin").Style(style.Width(11), style.Height(11), style.TextColor(style.RGB(255, 255, 255)), style.NoShrink(true)).AccessHidden(true)
				ui.Text(d.tr("正在加载原图…")).Key("lbl").Style(style.FontSize(11), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
			})
		}
	})
}

func (d *Page) renderStreamingTailSkeleton(k desktopkit.Kit, padX float32, onDark bool) {
	sep := k.Color("separator-border")
	if onDark {
		sep = style.RGBA(255, 255, 255, .14)
	}
	ui.Column().Key("streaming-tail").Style(style.Margin(0, padX, 16, padX), style.Padding(10, 0, 0, 0), style.Gap(7), style.BorderColor(sep), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		k.ShimmerBox(5).Key("t1").Style(style.Width(style.Percent(88))).Style(style.Height(11))
		k.ShimmerBox(5).Key("t2").Style(style.Width(style.Percent(62))).Style(style.Height(11))
	})
}

func (d *Page) renderDetailLoadingSkeleton(k desktopkit.Kit, v browse.Entry, padY, padX float32) {
	if v.Kind == desktopkit.KindFolder {
		ui.Column().Key("folder-skel").Style(style.Padding(padY, padX), style.Gap(10), style.Width(style.Fill)).Children(func() {
			widths := []float32{78, 64, 86, 52}
			for i, w := range widths {
				ui.Row().Key(i).Style(style.Gap(10), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
					k.ShimmerBox(4).Key("ic").Style(style.Width(16), style.Height(16)).Style(style.Shrink(0))
					k.ShimmerBox(5).Key("ln").Style(style.Width(style.Percent(w))).Style(style.Height(12))
				})
			}
		})
		return
	}
	ui.Column().Key("body-skel").Style(style.Padding(padY, padX), style.Gap(10), style.Width(style.Fill)).Children(func() {
		k.ShimmerBox(5).Key("l1").Style(style.Width(style.Percent(84))).Style(style.Height(13))
		k.ShimmerBox(5).Key("l2").Style(style.Width(style.Percent(94))).Style(style.Height(13))
		k.ShimmerBox(5).Key("l3").Style(style.Width(style.Percent(62))).Style(style.Height(13))
	})
}

func (d *Page) coldStartListSkeleton(k desktopkit.Kit) {
	border := k.Color("separator-border")
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(10, 10, 24, 10), style.Gap(6)).Children(func() {
		ui.Row().Key("gh").Style(style.Padding(6, 6, 4, 6), style.Align(style.Center)).Children(func() {
			k.ShimmerBox(5).Key("t").Style(style.Width(44), style.Height(11))
			ui.Spacer()
			k.ShimmerBox(5).Key("cnt").Style(style.Width(28), style.Height(11))
		})
		widths := [][2]float32{{72, 54}, {64, 48}, {82, 66}, {58, 70}, {76, 44}}
		for i, w := range widths {
			ui.Row().Key(i).Style(style.Padding(9, 11), style.Radius(10), style.Gap(10), style.Align(style.Start), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(border), style.Width(style.Fill)).Children(func() {
				if i == 1 {
					k.ShimmerBox(7).Key("th").Style(style.Width(34), style.Height(34)).Style(style.Shrink(0))
				} else {
					k.ShimmerBox(7).Key("ic").Style(style.Width(28), style.Height(28)).Style(style.Margin(2, 0, 0, 0)).Style(style.Shrink(0))
				}
				ui.Column().Key("col").Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
					k.ShimmerBox(5).Key("r1").Style(style.Width(style.Percent(w[0]))).Style(style.Height(13))
					k.ShimmerBox(5).Key("r2").Style(style.Width(style.Percent(w[1]))).Style(style.Height(11))
					k.ShimmerBox(5).Key("r3").Style(style.Width(108), style.Height(10))
				})
			})
		}
	})
}

func (d *Page) coldStartDetailSkeleton(k desktopkit.Kit) {
	border := k.Color("separator-border")
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(18, 24, 36, 24), style.Gap(16)).Children(func() {
		ui.Row().Key("hdr").Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			k.ShimmerBox(6).Key("badge").Style(style.Width(48), style.Height(20))
			k.ShimmerBox(5).Key("prov").Style(style.Width(168), style.Height(13))
		})
		ui.Column().Key("frame").Style(style.Padding(20), style.Gap(10), style.Radius(12), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(border), style.Width(style.Fill)).Children(func() {
			k.ShimmerBox(5).Key("p1").Style(style.Width(style.Percent(82))).Style(style.Height(14))
			k.ShimmerBox(5).Key("p2").Style(style.Width(style.Percent(94))).Style(style.Height(14))
			k.ShimmerBox(5).Key("p3").Style(style.Width(style.Percent(76))).Style(style.Height(14))
			k.ShimmerBox(5).Key("p4").Style(style.Width(style.Percent(46))).Style(style.Height(14))
		})
		ui.Row().Key("facts").Style(style.Gap(8), style.Width(style.Fill)).Children(func() {
			for i := range 3 {
				ui.Column().Key(i).Style(style.Grow(1), style.Basis(0), style.Padding(9, 11), style.Radius(9), style.Gap(6), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(border)).Children(func() {
					k.ShimmerBox(4).Key("k").Style(style.Width(44), style.Height(10))
					k.ShimmerBox(5).Key("v").Style(style.Width(74), style.Height(13))
				})
			}
		})
	})
}

func (d *Page) coldStartGridSkeleton(k desktopkit.Kit) {
	border := k.Color("separator-border")
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(14, 16, 28, 16), style.Gap(12)).Children(func() {
		k.ShimmerBox(5).Key("gh").Style(style.Width(48), style.Height(12))
		for row := range 2 {
			ui.Row().Key(row).Style(style.Gap(12), style.Width(style.Fill)).Children(func() {
				for col := range 3 {
					ui.Column().Key(col).Style(style.Grow(1), style.Basis(0), style.Height(176), style.Padding(11), style.Radius(12), style.Gap(8), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(border)).Children(func() {
						ui.Row().Key("h").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							k.ShimmerBox(5).Key("ic").Style(style.Width(18), style.Height(18)).Style(style.Shrink(0))
							k.ShimmerBox(5).Key("t").Style(style.Width(style.Percent(58))).Style(style.Height(12))
						})
						k.ShimmerBox(8).Key("m").Style(style.Grow(1)).Style(style.Width(style.Fill))
						k.ShimmerBox(5).Key("f").Style(style.Width(style.Percent(52))).Style(style.Height(10))
					})
				}
			})
		}
	})
}

func listRowExcerpt(v browse.Entry, title string) string {
	body := browse.BodyText(v)
	switch v.Kind {
	case desktopkit.KindImage:
		return ""
	case desktopkit.KindFile, desktopkit.KindFolder:
		var parts []string
		for _, line := range strings.Split(body, "\n") {
			s := strings.TrimSpace(line)
			if s != "" && s != strings.TrimSpace(title) {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return ""
		}
		return strings.Join(parts, ", ")
	case desktopkit.KindCode:
		var parts []string
		for _, line := range strings.Split(body, "\n") {
			s := strings.TrimSpace(line)
			if s != "" {
				parts = append(parts, s)
			}
		}
		joined := strings.Join(parts, " ")
		if joined == "" || joined == strings.TrimSpace(title) {
			return ""
		}
		return joined
	default:
		text := strings.TrimSpace(body)
		tt := strings.TrimSpace(title)
		if text == "" || text == tt {
			return ""
		}
		if strings.HasPrefix(text, tt) {
			rest := strings.TrimSpace(strings.TrimPrefix(text, tt))
			if rest == "" {
				return ""
			}
			text = rest
		}
		return strings.Join(strings.Fields(text), " ")
	}
}

func (d *Page) List(k desktopkit.Kit, items []browse.Entry, stageWidth float32) {
	groups := []desktopkit.ListGroup{}
	for _, v := range items {
		day := strings.Fields(d.browser.EntryDisplayDate(v))[0]
		if len(groups) == 0 || groups[len(groups)-1].Title != day {
			groups = append(groups, desktopkit.ListGroup{ID: day, Title: day})
		}
		groups[len(groups)-1].Count++
	}
	for i := range groups {
		groups[i].Trailing = fmt.Sprintf(d.tr("%d 项"), groups[i].Count)
		continue
	}
	for i := range groups {
		groups[i].Title = d.tr(groups[i].Title)
	}
	onEvent := func() { d.handleHistoryListEvent(d.browser.VisibleRows()) }
	if d.browser.Layout == "grid" {
		cards := make([]desktopkit.GridItem, 0, len(items))
		for _, v := range items {
			cards = append(cards, d.historyGridCard(v))
		}
		k.GroupedGrid(&d.list, desktopkit.GroupedGridProps{
			Label: d.tr("历史网格"), Groups: groups, Items: cards, InitialWidth: stageWidth,
			Size: float32(d.gridSize), Menu: d.ItemMenu, OnEvent: onEvent,
		}).Key("grid").Style(style.Grow(1)).Style(style.MinHeight(0))
	} else {
		rows := make([]desktopkit.ItemListItem, 0, len(items))
		for _, v := range items {
			rows = append(rows, d.historyListRow(v))
		}
		k.GroupedList(&d.list, desktopkit.GroupedListProps{Label: d.tr("历史条目"), Groups: groups, Items: rows, Menu: d.ItemMenu, OnEvent: onEvent}).Key("list").Style(style.Grow(1)).Style(style.MinHeight(0))
	}

}

func (d *Page) historyGridCard(v browse.Entry) desktopkit.GridItem {
	id := v.ID
	displayDate := d.browser.EntryDisplayDate(v)
	shortTime := strings.TrimPrefix(strings.TrimPrefix(displayDate, "今天 "), "昨天 ")
	sourceName := d.historySourceName(v)
	meta := sourceName
	if v.Size != "" && v.Kind != desktopkit.KindImage {
		meta += " · " + v.Size
	}
	card := desktopkit.GridItem{
		ID:            v.ID,
		Title:         d.browser.EntryTitle(v),
		Subtitle:      sourceName + " · " + d.browser.DisplayDate(displayDate),
		Kind:          v.Kind,
		KindLabel:     d.tr(kindName(v.Kind)),
		Text:          browse.BodyText(v),
		Time:          shortTime,
		Meta:          meta,
		SourceIcon:    d.host.SyncImage(v.SourceBackendID),
		SourceAppName: v.SourceAppName,
		SourceAppIcon: v.SourceAppIcon,
		Pinned:        v.Pinned,
		Tags:          d.historyUserTags(v),
		Highlight:     d.browser.RowTerms(v),
		CopyLabel:     d.tr("复制"),
		PinLabel:      d.tr("切换收藏"),
		OnCopy: func() {
			d.setActiveEntry(id)
			d.list.Select(id)
			d.Copy()
		},
		OnPin: func() {
			d.host.Writer.ToggleFavorites([]string{id})
		},
	}
	if v.Kind == desktopkit.KindImage || (v.Kind == desktopkit.KindFile && d.browser.ExpectImagePreview(v)) {
		if img := d.entryImage(v); img.Source != nil {
			card.Media = func() { img.Element().Fit(ui.Cover).Style(style.Width(style.Fill), style.Grow(1)) }
		} else if v.Kind == desktopkit.KindImage || !d.browser.DetailCached(id) {
			card.ImageLoading = true
		}
	}
	if v.LinkPreview != nil {
		card.KindLabel = d.tr("链接")
		card.LinkSite = v.LinkPreview.SiteName
		card.LinkTitle = v.LinkPreview.Title
		card.LinkDescription = v.LinkPreview.Description
		card.LinkFavicon = v.LinkPreview.Favicon
		if v.LinkPreview.Thumbnail != nil && v.LinkPreview.Thumbnail.Bitmap != nil {
			card.LinkImage = v.LinkPreview.Thumbnail.Bitmap
			card.LinkImageDrawOver = browse.BitmapDrawOver(v.LinkPreview.Thumbnail)
		}
	}
	if v.VerificationCode != "" {
		card.KindLabel = d.tr("验证码")
		card.VerificationCode = v.VerificationCode
	}
	if v.ColorPreview != nil {
		swatch := browse.DisplayColor(*v.ColorPreview)
		card.ColorSwatch = &swatch
		card.Title, card.Text = v.ColorPreview.Hex(), v.ColorPreview.Hex()
		card.KindLabel = d.tr("颜色")
	}
	if v.JSONPreview != nil {
		card.Title, card.Text = d.browser.JSONPreviewTitle(*v.JSONPreview), ""
		card.KindLabel = "JSON"
	}
	if v.QRPreview != "" {
		card.Title = d.browser.QRPreviewTitle(v.QRPreview)
		card.Meta = card.Title + " · " + meta
	}
	if v.VideoPreview != nil {
		vp := *v.VideoPreview
		card.KindLabel = d.tr("视频")
		card.VideoPreview = &desktopkit.GridVideoPreview{
			Container:  vp.Container,
			Duration:   vp.FormatDuration(),
			Resolution: vp.ResolutionTier(),
			SpecLine:   d.videoPreviewSpecLine(vp),
			RatioLabel: vp.AspectLabel(),
			Portrait:   vp.Portrait(),
			Muted:      vp.HasAudio != nil && !*vp.HasAudio,
		}
	}
	return card
}

func (d *Page) historyListRow(v browse.Entry) desktopkit.ItemListItem {
	id := v.ID
	title, excerpt := d.RowText(v)
	shortTime := strings.TrimPrefix(strings.TrimPrefix(d.browser.EntryDisplayDate(v), "今天 "), "昨天 ")
	sourceName := d.historySourceName(v)
	sourceIcon := d.host.SyncImage(v.SourceBackendID)
	meta := d.historyRowMetadata(v, sourceName, sourceIcon)
	row := desktopkit.ItemListItem{
		ID:            v.ID,
		Title:         title,
		Subtitle:      sourceName + " · " + shortTime,
		Highlight:     d.browser.RowTerms(v),
		CardRow:       true,
		Monospace:     v.VerificationCode != "" || v.ColorPreview != nil,
		Excerpt:       excerpt,
		ExcerptKind:   v.Kind,
		Time:          shortTime,
		Meta:          meta,
		SourceIcon:    sourceIcon,
		SourceAppName: v.SourceAppName,
		SourceAppIcon: v.SourceAppIcon,
		Kind:          v.Kind,
		KindLabel:     d.tr(kindName(v.Kind)),
		Pinned:        v.Pinned,
		Tags:          d.historyUserTags(v),
		CopyLabel:     d.tr("复制"),
		OnCopy: func() {
			d.setActiveEntry(id)
			d.list.Select(id)
			d.Copy()
		},
	}
	if v.LinkPreview != nil {
		row.KindLabel = d.tr("链接")
	}
	if v.ColorPreview != nil {
		swatch := browse.DisplayColor(*v.ColorPreview)
		row.ColorSwatch = &swatch
	}
	if v.VideoPreview != nil {
		row.VideoBadge = v.VideoPreview.Container
		row.KindLabel = d.tr("视频")
	}
	if v.Kind == desktopkit.KindImage || (v.Kind == desktopkit.KindFile && d.browser.ExpectImagePreview(v)) {
		img := d.entryImage(v)
		row.Image, row.ImageDrawOver = img.Source, img.DrawOver()
		row.ImageLoading = row.Image == nil && (v.Kind == desktopkit.KindImage || !d.browser.DetailCached(id))
	}
	return row
}

func (d *Page) RowText(v browse.Entry) (string, string) {
	title := d.browser.EntryTitle(v)
	excerpt := listRowExcerpt(v, title)
	if lp := v.LinkPreview; lp != nil {
		if lp.Title != "" {
			title = lp.Title
		}
		if lp.Description != "" {
			excerpt = lp.Description
		} else if rawURL := strings.TrimSpace(v.Text); rawURL != "" && rawURL != title {
			excerpt = rawURL
		}
	}
	if v.VerificationCode != "" {
		title = v.VerificationCode
		excerpt = listRowExcerpt(v, title)
	}
	if v.ColorPreview != nil {
		title, excerpt = v.ColorPreview.Hex(), ""
	}
	if v.JSONPreview != nil {
		title, excerpt = d.browser.JSONPreviewTitle(*v.JSONPreview), ""
	}
	if v.QRPreview != "" {
		title, excerpt = d.browser.QRPreviewTitle(v.QRPreview), ""
	}
	if v.VideoPreview != nil {
		excerpt = d.videoPreviewExcerpt(*v.VideoPreview)
	}
	if v.ArchivePreview != nil {
		excerpt = d.archivePreviewExcerpt(*v.ArchivePreview)
	}
	if v.TablePreview != nil {
		excerpt = d.tablePreviewExcerpt(*v.TablePreview)
	}
	return title, excerpt
}

func (d *Page) historyRowMetadata(v browse.Entry, sourceName string, sourceIcon ui.ImageSource) string {
	meta := sourceName
	if v.SourceAppName != "" && sourceIcon != nil {
		meta += " · " + v.SourceAppName
	} else if v.SourceAppName != "" {
		meta = v.SourceAppName + " · " + meta
	} else if v.Size != "" {
		meta += " · " + v.Size
	}
	if v.VerificationCode != "" {
		meta = d.tr("验证码") + " · " + meta
	}
	if v.ColorPreview != nil {
		meta = d.tr("颜色") + " · " + meta
	}
	if v.VideoPreview != nil {
		meta = d.tr("视频") + " · " + meta
	}
	if v.ArchivePreview != nil {
		meta = d.tr("压缩包") + " · " + meta
	}
	if v.TablePreview != nil {
		meta = d.tr("表格") + " · " + meta
	}
	return meta
}

func (d *Page) historyUserTags(v browse.Entry) []desktopkit.GridTag {
	var tags []desktopkit.GridTag
	for _, name := range v.Tags {
		if tag := d.browser.TagByID(name); tag != nil && tag.Builtin {
			continue
		}
		tags = append(tags, desktopkit.GridTag{Label: d.browser.TagLabel(name), Color: d.browser.TagColor(name)})
	}
	return tags
}

func (d *Page) handleHistoryListEvent(items []browse.Entry) {
	first, last := d.list.VisibleRange()
	if first >= 0 && last >= first {
		d.browser.Prefetch(items, first, last)
		d.browser.BrowseRange(first, last, len(items))
	}
	changed := false

	if d.list.Changed() {
		if ids := d.list.Selection(); len(ids) > 0 {
			changed = true
			d.setActiveEntry(ids[0])
			d.host.Notice("")
			d.OpenDetails()
		}
	} else if id, ok := d.list.Clicked(); ok && d.browser.Layout == "grid" {
		if ids := d.list.Selection(); len(ids) == 1 {
			changed = true
			d.setActiveEntry(id)
			d.host.Notice("")
			d.OpenDetails()
		}
	}
	if id, ok := d.list.Activated(); ok {
		changed = true
		d.setActiveEntry(id)
		d.Copy()
		d.OpenDetails()
	}
	if cmd, ids, ok := d.list.MenuChosen(); ok && len(ids) > 0 {
		changed = true
		d.setActiveEntry(ids[0])
		switch {
		case cmd == "copy":
			d.Copy()
		case cmd == "pin":
			d.host.Writer.ToggleFavorites(ids)
		case cmd == "reveal" && len(ids) == 1:
			d.revealHistoryItem(ids[0])
		case strings.HasPrefix(cmd, "send:"):
			d.SendTo(strings.TrimPrefix(cmd, "send:"))
		case strings.HasPrefix(cmd, "action:"):
			if len(ids) == 1 {
				d.RunAction(ids[0], strings.TrimPrefix(cmd, "action:"))
			}
		case cmd == "delete":
			d.requestDelete(ids)
		}
	}

	d.browser.LoadDetail()

	if ids, ok := d.list.DeleteRequested(); ok && len(ids) > 0 {
		d.requestDelete(ids)
	}
	if changed {
		d.host.Publish()
	}
}

func (d *Page) actionPluginLabel(pluginID string) string {
	if name := d.host.BuiltinName(pluginID); name != "" {
		return d.tr(name)
	}
	return pluginID
}

func actionIconName(icon string) desktopkit.IconName {
	switch icon {
	case "chat":
		return desktopkit.IconChat
	case "code":
		return desktopkit.IconCode
	case "devices":
		return desktopkit.IconDevices
	case "download":
		return desktopkit.IconDownload
	case "edit":
		return desktopkit.IconEdit
	case "file":
		return desktopkit.IconFile
	case "filter":
		return desktopkit.IconFilter
	case "folder":
		return desktopkit.IconFolder
	case "globe":
		return desktopkit.IconGlobe
	case "image":
		return desktopkit.IconImage
	case "link":
		return desktopkit.IconLink
	case "lock":
		return desktopkit.IconLock
	case "package":
		return desktopkit.IconPackage
	case "send":
		return desktopkit.IconSend
	case "shield":
		return desktopkit.IconShield
	case "tag":
		return desktopkit.IconTag
	case "text":
		return desktopkit.IconText
	default:
		return ""
	}
}

func (d *Page) ActionsFor(id, idPrefix string, placements ...string) []desktopkit.MenuEntry {
	if len(placements) == 0 {
		return nil
	}
	item, ok := d.browser.Items[id]
	if !ok {
		return nil
	}
	var actions []desktopkit.MenuEntry
	for action := range history.ActionsFor(d.host.Actions(), item.Kind, placements) {
		actions = append(actions, desktopkit.MenuEntry{
			ID:       idPrefix + action.Key,
			Label:    d.tr(action.Title),
			Subtitle: d.actionPluginLabel(action.PluginID),
			Icon:     actionIconName(action.Icon),
			Disabled: d.host.Writer.ShowBusy(),
		})
	}
	return actions
}

func (d *Page) ItemMenu(ids []string) []desktopkit.MenuEntry {
	pinLabel := d.tr("收藏")
	if d.browser.History.AllFavorited(ids) {
		pinLabel = d.tr("取消收藏")
	}
	rawSend := d.sendMenuItems()
	sendChildren := make([]desktopkit.MenuEntry, len(rawSend))
	for i, it := range rawSend {
		if !it.Separator {
			it.ID = "send:" + it.ID
		}
		sendChildren[i] = it
	}
	sendDisabled := len(ids) != 1 || len(sendChildren) == 0 || sendChildren[0].Disabled
	entries := []desktopkit.MenuEntry{
		{ID: "copy", Label: d.tr("复制"), Icon: desktopkit.IconCopy, Disabled: len(ids) != 1},
		{ID: "pin", Label: pinLabel, Icon: desktopkit.IconPin, Disabled: len(ids) == 0 || d.host.Writer.ShowBusy()},
		{ID: "send", Label: d.tr("发送到"), Icon: desktopkit.IconSend, Disabled: sendDisabled, Children: sendChildren},
	}
	if len(ids) == 1 {
		if d.canRevealHistoryItem(ids[0]) {
			entries = append(entries, desktopkit.MenuEntry{ID: "reveal", Label: d.RevealLabel(), Icon: desktopkit.IconFolder})
		}
		if directActions := d.ActionsFor(ids[0], "action:", plugin.ActionPlacementHistoryContextMenu); len(directActions) > 0 {
			entries = append(entries, directActions...)
		}
		if actionChildren := d.ActionsFor(ids[0], "action:", plugin.ActionPlacementHistoryItemMenu); len(actionChildren) > 0 {
			entries = append(entries, desktopkit.MenuEntry{
				ID:       "actions",
				Label:    d.tr("动作"),
				Icon:     desktopkit.IconEdit,
				Disabled: d.host.Writer.ShowBusy(),
				Children: actionChildren,
			})
		}
	}
	entries = append(entries,
		desktopkit.MenuSeparator("sep"),
		desktopkit.MenuEntry{ID: "delete", Label: d.tr("删除"), Icon: desktopkit.IconDelete, Destructive: true, Disabled: len(ids) == 0},
	)
	return entries
}

func (d *Page) canRevealHistoryItem(id string) bool {
	return history.CanReveal(d.browser.Items[id], d.browser.Settings.View().Config.Desktop.QuickOpen.RevealOrDefault())
}

func (d *Page) revealHistoryItem(id string) {
	if !d.canRevealHistoryItem(id) {
		return
	}
	d.host.Writer.Enqueue(func(ctx context.Context) func() {
		path, unavailable := d.browser.History.ResolveReveal(ctx, id)
		return func() {
			if d.browser.Context.Err() != nil {
				return
			}
			if path != "" && d.revealHistoryPath(path) == nil {
				return
			}
			opts := desktopkit.ToastOptions{ID: desktopkit.LiveMessage}
			if unavailable {
				opts.Description = d.tr("文件内容不可用。")
			}
			d.browser.Toasts.Error(fmt.Sprintf(d.tr("「%s」执行失败"), d.RevealLabel()), opts)
		}
	})
}

func (d *Page) historySourceName(v browse.Entry) string {
	if v.SourceBackendID != "" {
		if name := d.host.SyncName(v.SourceBackendID); name != "" {
			return name
		}
	}
	return d.browser.SourceName(v.Source)
}

func (d *Page) historySourceLabel(v browse.Entry) string {
	if v.Source == string(engineapi.OriginKindExternal) {
		return d.tr("同步渠道")
	}
	return d.tr("来源设备")
}

// sourceApplication shows the stored origin application's identity, independent
// of the source device and the clipboard content preview.
func (d *Page) sourceApplication(k desktopkit.Kit, v browse.Entry) {
	if v.SourceAppName == "" {
		return
	}
	tooltip := v.SourceAppName
	if v.SourceAppID != "" && v.SourceAppID != v.SourceAppName {
		tooltip += "\n" + v.SourceAppID
	}
	ui.Row().Style(style.Gap(5), style.Align(style.Center), style.MinWidth(0), style.MaxWidth(180), style.Shrink(1)).
		Role(ui.RoleGroup).Label(d.tr("来源应用")).Tooltip(tooltip).Children(func() {
		if v.SourceAppIcon != nil {
			ui.Image(func() ui.ImageSource { return v.SourceAppIcon }).Fit(ui.Contain).Key("icon").Style(style.Width(16), style.Height(16), style.NoShrink(true)).Role(ui.RoleImage).Label(v.SourceAppName)
		} else {
			ui.Box().Key("icon").Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(k.Color("text-secondary"))).Role(ui.RoleImage).Label(v.SourceAppName).
				Children(func() { k.Icon(desktopkit.IconPackage, 16) })
		}
		k.Text(v.SourceAppName, desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("name").Style(style.MinWidth(0)).Style(style.Shrink(1))
	})
}

type historyDetailVersion struct {
	entry                         *browse.Entry
	selectedCount                 int
	multiKey                      string
	multiFavs                     int
	lang                          string
	content                       uint64
	detailBusy, showDetailLoading bool
}

func (d *Page) historyDetailVersion() historyDetailVersion {
	d.revision.Signal().Get()
	ids := d.list.Selection()
	v := historyDetailVersion{
		entry: d.browser.Current(), selectedCount: len(ids),
		lang:    d.browser.CurrentLanguage(),
		content: d.browser.ContentRevision, detailBusy: d.browser.DetailBusy,
		showDetailLoading: d.browser.ShowDetailLoading(),
	}
	if len(ids) > 1 {
		v.multiKey = strings.Join(ids, "\x00")
		v.multiFavs = d.multiSelectionFavCount(ids)
	}
	return v
}

func (d *Page) detail(k desktopkit.Kit) {
	progress := desktopkit.DetailSwitchProgress(func() string { d.revision.Signal().Get(); return d.browser.Selected })
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
		ui.DynamicOn(func() string { d.revision.Signal().Get(); return d.browser.Selected }, func(_ string) {
			deliveryOpen := ui.NewSignal(false)
			ui.DynamicOn(d.historyDetailVersion, func(_ historyDetailVersion) { d.renderDetail(k, progress, deliveryOpen) })
		})
		d.detailDock(k, true)
	})
}

func (d *Page) detailDock(k desktopkit.Kit, allowMulti bool) {
	type dockState struct {
		mode                 string
		id, lastTarget, lang string
		imageLabel           string
		allPinned            bool
		busy, sending        bool
		firstDevice          *browse.Source
		devices              int
	}
	ui.DynamicOn(func() dockState {
		d.revision.Signal().Get()
		ids := d.list.Selection()
		if len(ids) > 1 {
			if !allowMulti {
				return dockState{}
			}
			return dockState{
				mode:      "multi",
				lang:      d.browser.CurrentLanguage(),
				allPinned: d.browser.History.AllFavorited(ids),
				busy:      d.host.Writer.ShowBusy(),
			}
		}
		v := d.browser.Current()
		if v == nil {
			return dockState{}
		}
		state := dockState{
			mode: "single", id: v.ID, lang: d.browser.CurrentLanguage(),
			imageLabel: d.fileImageLabel(v),
			busy:       d.host.Writer.ShowBusy(), sending: d.host.Delivery.Sending(),
			lastTarget: d.lastSendTarget, devices: len(d.browser.Sources),
		}
		if len(d.browser.Sources) != 0 {
			state.firstDevice = &d.browser.Sources[0]
		}
		return state
	}, func(state dockState) {
		switch state.mode {
		case "multi":
			d.renderMultiSelectActionDock(k, state.allPinned, state.busy)
		case "single":
			d.renderDetailActionDock(k, d.browser.Current(), state.imageLabel)
		}
	})
}

func (d *Page) renderDetail(k desktopkit.Kit, progress *ui.Animated, deliveryOpen *ui.Signal[bool]) {
	if ids := d.list.Selection(); len(ids) > 1 {
		d.renderMultiSelectionDetail(k, ids)
		return
	}
	v := d.browser.Current()
	if v == nil {
		k.ContentUnavailable(desktopkit.ContentUnavailableProps{Title: d.tr("未选择历史"), Description: d.tr("选择一条历史以查看内容。")}, nil)
		return
	}
	border := k.Color("separator-border")
	detailStage := ui.Column().Key("detail-s1-stage").Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip))
	desktopkit.ApplyStaleDimming(detailStage, func() bool { d.revision.Signal().Get(); return d.browser.ShowForegroundLoading() })
	highlightTerms := d.browser.RowTerms(*v)
	sourceName := d.historySourceName(*v)
	detailStage.Children(func() {
		detailScroll := k.Scroll().Key(v.ID).Style(style.Grow(1)).Style(style.MinHeight(0))
		desktopkit.ApplyDetailSwitchMotion(detailScroll, progress)
		detailScroll.Children(func() {
			ui.Column().Style(style.Padding(4, 24, 88)).Style(style.Gap(16)).Children(func() {
				d.renderHistoryDetailHeader(k, v, sourceName)
				kind := d.historyPreviewKind(*v)
				d.renderHistoryEntryPreview(k, v, highlightTerms, border, kind, false)
				d.renderHistoryDetailFacts(k, v, sourceName, k.SubtleCardSurface(), border)
				if kind == desktopkit.PreviewImage {
					d.renderHistoryImageFacts(k, v)
				}
				d.detailTags(k, v)
				d.DeliveryCard(k, v, false, deliveryOpen)
			})
		})
	})
}

func (d *Page) renderHistoryDetailHeader(k desktopkit.Kit, v *browse.Entry, sourceName string) {
	// Main-toolbar actions own pin/delete on every platform.
	k.DetailHeader(desktopkit.DetailHeaderProps{}, func() {
		k.KindBadge(desktopkit.KindBadgeProps{Kind: v.Kind, Label: d.tr(kindName(v.Kind)), Variant: desktopkit.KindPill})
		ui.Row().Key("provenance").Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			if icon := d.host.SyncImage(v.SourceBackendID); icon != nil {
				ui.Image(func() ui.ImageSource { return icon }).Fit(ui.Contain).Key("source-icon").Style(style.Width(16), style.Height(16), style.NoShrink(true)).AccessHidden(true)
			}
			stamp := k.Text(sourceName+" · "+d.browser.DisplayDate(v.Date), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("device-time").Style(style.MinWidth(0))
			if v.SourceAppName == "" {
				stamp.Style(style.Grow(1))
			} else {
				stamp.Style(style.Shrink(0)).Style(style.MaxWidth(style.Percent(65)))
			}
			d.sourceApplication(k, *v)
		})
	})
}

func (d *Page) renderHistoryImageFacts(k desktopkit.Kit, v *browse.Entry) {
	var facts []desktopkit.Fact
	if v.Image != nil {
		w, h := browse.ImageDimensions(*v)
		facts = []desktopkit.Fact{{ID: "size", Label: d.tr("尺寸"), Value: fmt.Sprintf("%.0f × %.0f", w, h)}, {ID: "bytes", Label: d.tr("大小"), Value: v.Size}}
	} else if d.browser.DetailBusy {
		facts = []desktopkit.Fact{{ID: "size", Label: d.tr("尺寸"), Value: "—"}, {ID: "bytes", Label: d.tr("大小"), Value: v.Size}}
	}

	if len(facts) > 0 {
		k.FactList(desktopkit.FactListProps{Label: d.tr("图片信息"), Facts: facts})
	}
}

func (d *Page) historyPreviewKind(v browse.Entry) desktopkit.PreviewKind {
	switch {
	case d.browser.ExpectImagePreview(v) && (v.Image != nil || d.browser.DetailBusy):
		return desktopkit.PreviewImage
	case v.Kind == desktopkit.KindCode:
		return desktopkit.PreviewCode
	case v.Kind == desktopkit.KindFile || v.Kind == desktopkit.KindFolder:
		return desktopkit.PreviewFile
	default:
		return desktopkit.PreviewPlain
	}
}

func (d *Page) renderHistoryEntryPreview(k desktopkit.Kit, v *browse.Entry, highlights []string, border style.Color, kind desktopkit.PreviewKind, drawer bool) {
	palette := browse.DetailPalette(k, drawer, true)
	switch {
	case v.VerificationCode != "":
		d.browser.RenderVerificationCode(k, *v, highlights, palette)
	case v.ColorPreview != nil:
		d.browser.RenderColorPreview(k, *v, *v.ColorPreview, palette)
	case v.JSONPreview != nil:
		d.browser.RenderJSONPreview(k, *v, palette)
	case v.LinkPreview != nil:
		card, footer := k.SubtleCardSurface(), k.DrawerInnerSurface()
		if drawer {
			card, footer = footer, k.Color("background-primary-default")
		}
		d.browser.RenderLinkPreviewCard(k, *v, highlights, card, footer, border)
	case v.VideoPreview != nil:
		d.browser.RenderVideoPreview(k, *v, *v.VideoPreview, palette, drawer)
	case v.ArchivePreview != nil:
		d.browser.RenderArchivePreview(k, *v, *v.ArchivePreview, palette)
	case v.TablePreview != nil:
		d.browser.RenderTablePreview(k, *v, *v.TablePreview, palette)
	default:
		d.renderHistoryPreviewFrame(k, v, highlights, kind, drawer)
	}
	if v.QRPreview != "" {
		d.browser.RenderQRPreview(k, v.QRPreview, palette)
	}
}

func (d *Page) renderHistoryPreviewFrame(k desktopkit.Kit, v *browse.Entry, highlights []string, kind desktopkit.PreviewKind, drawer bool) {
	props := desktopkit.PreviewFrameProps{Kind: kind}
	if kind == desktopkit.PreviewImage {
		if v.Kind == desktopkit.KindFile {
			props.Caption = v.Text
			if props.Caption == "" {
				props.Caption = strings.TrimSpace(v.Preview)
			}
		}
		if v.Image != nil {
			props.BottomStart = func() {
				k.Button(d.tr("快速查看"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).OnClick(func() {
					d.quickLook = true
					d.host.Publish()
				})
			}
		}
	}
	k.PreviewFrame(props, func() { d.renderHistoryFrameContent(k, v, highlights, kind, drawer) })
}

func (d *Page) renderHistoryFrameContent(k desktopkit.Kit, v *browse.Entry, highlights []string, kind desktopkit.PreviewKind, drawer bool) {
	padY, padX, textPad := float32(20), float32(24), float32(24)
	imageHeight, richHeight := float32(220), float32(240)
	if drawer {
		padY, padX, textPad = 18, 20, 18
		imageHeight, richHeight = 210, 220
	}
	message := cmp.Or(v.ContentError, v.PreviewError)
	switch {
	case message != "" && !d.browser.DetailBusy:
		k.Text(d.tr(message), secondary).Style(style.Padding(padY, padX))
	case kind == desktopkit.PreviewImage:
		d.renderDetailImagePreview(k, *v, imageHeight)
	case d.browser.DetailBusy:
		d.renderHistoryLoadingPreview(k, *v, highlights, padY, padX, textPad)
	case v.Rich != nil:
		richtext.EditorBase(v.Rich, richtext.EditorOptions{Label: d.tr("富文本预览"), ReadOnly: true}).Style(style.Width(style.Fill)).Style(style.Height(richHeight))
	case v.Kind == desktopkit.KindFolder:
		d.folderPreview(k, v, secondary)
	case v.Kind == desktopkit.KindFile:
		d.renderHistoryPreviewFiles(k, v.Text)
	default:
		historyPreviewText(k, *v, v.Text, highlights, textPad)
	}
}

func (d *Page) renderHistoryLoadingPreview(k desktopkit.Kit, v browse.Entry, highlights []string, padY, padX, textPad float32) {
	if text, ok := d.previewTextWhileLoading(v); ok {
		ui.Column().Key("loading-preview").Style(style.Width(style.Fill)).Children(func() {
			historyPreviewText(k, v, text, highlights, textPad).Key("txt")
			if d.browser.ShowDetailLoading() && len([]rune(text)) >= 80 {
				d.renderStreamingTailSkeleton(k, textPad, v.Kind == desktopkit.KindCode)
			}
		})
		return
	}
	if files := strings.TrimSpace(v.Preview); v.Kind == desktopkit.KindFile && files != "" {
		d.renderHistoryPreviewFiles(k, files)
		return
	}
	d.renderDetailLoadingSkeleton(k, v, padY, padX)
}

func (d *Page) renderHistoryPreviewFiles(k desktopkit.Kit, files string) {
	for i, name := range strings.Split(files, "\n") {
		k.SettingsRow(desktopkit.SettingsRowProps{Label: name, Description: d.tr("已接收")}, nil, func() { k.Icon(desktopkit.IconFile, 18) }).Key(i)
	}
}

func historyPreviewText(k desktopkit.Kit, v browse.Entry, text string, highlights []string, padding float32) ui.Element {
	isCode := v.Kind == desktopkit.KindCode
	textColor := k.Color("text-primary")
	if isCode {
		textColor = style.RGBA(235, 235, 240, 1)
	}
	return k.HighlightedText(text, highlights, desktopkit.HighlightTextProps{
		FontSize: 13, TextColor: textColor, Monospace: isCode, OnDark: isCode,
	}).Style(style.Padding(padding)).Style(style.Width(style.Fill))
}

func (d *Page) renderHistoryDetailFacts(k desktopkit.Kit, v *browse.Entry, sourceName string, bg, border style.Color) {
	sizeVal := v.Size
	if sizeVal == "" {
		sizeVal = strconv.Itoa(len([]rune(v.Text)))
	}
	ui.Row().Key("facts").Style(style.Gap(8), style.Align(style.Stretch)).Children(func() {
		factCard := func(key, label, value string) {
			ui.Column().Key(key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Padding(8, 10), style.Radius(9), style.Gap(2), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).Children(func() {
				ui.Text(label).Key("k").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				ui.Text(value).Key("v").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
		}
		factCard("kind", d.tr("内容类型"), d.tr(kindName(v.Kind)))
		factCard("spec", d.tr("规格"), sizeVal)
		factCard("dev", d.historySourceLabel(*v), sourceName)
	})
}

func (d *Page) gridDetailDrawer(k desktopkit.Kit, _ []browse.Entry) {
	revision := d.revision.Signal()
	ui.DynamicOn(func() string { revision.Get(); return d.browser.Selected }, func(id string) {
		if id == "" {
			return
		}
		direction := float32(d.drawerSwitchDir)
		if direction == 0 {
			direction = 1
		}
		ui.Column().Key(id).Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch),
			style.Enter(style.X(24*direction), style.Opacity(0)),
			style.Exit(style.X(-16*direction), style.Opacity(0)),
			ui.Animate(&ui.Transition{Pose: true, Opacity: true,
				Animation: ui.Animation{Duration: 210 * time.Millisecond, Ease: easeHistoryStage}})).
			Children(func() {
				deliveryOpen := ui.NewSignal(false)
				ui.DynamicOn(d.historyDetailVersion, func(_ historyDetailVersion) { d.gridDetailDrawerContent(k, d.browser.VisibleRows(), deliveryOpen) })
				d.detailDock(k, false)
			})
	})
}

func (d *Page) gridDetailDrawerContent(k desktopkit.Kit, items []browse.Entry, deliveryOpen *ui.Signal[bool]) {
	v := d.browser.Current()
	if v == nil {
		return
	}
	curIdx := slices.IndexFunc(items, func(e browse.Entry) bool { return e.ID == v.ID })
	step := func(delta int) {
		if len(items) == 0 || curIdx < 0 {
			return
		}
		if delta >= 0 {
			d.drawerSwitchDir = 1
		} else {
			d.drawerSwitchDir = -1
		}
		next := (curIdx + delta + len(items)) % len(items)
		d.Select(items[next].ID)
		d.host.Notice("")
		d.ScrollTo(items[next].ID)
		d.browser.LoadDetail()
		d.host.Publish()
	}

	root := ui.Column().Key("drawer-root").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch))
	const headerH = float32(48)
	border := k.Color("separator-border")

	root.Children(func() {
		// 48-DIP integrated D1-b top bar: [App icon + Name + KindPill] ... [‹ ›] [Pin] [Del] [×].
		ui.Row().Key("drawer-bar").Style(style.Height(headerH), style.Padding(0, 12, 0, 16), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Background(k.Color("background-primary-default")), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: border, Inset: true})).Children(func() {
			ui.Box().Key("drawer-title-stage").Style(style.Grow(1), style.MinWidth(0), style.Height(28), style.Overflow(style.Clip)).DragWindow().Children(func() {
				d.renderHistoryDrawerTitle(k, "title-"+v.ID, v, border)
			})

			d.renderHistoryDrawerActions(k, v, len(items), step)
		})

		d.renderHistoryDrawerBody(k, v, curIdx, len(items), border, deliveryOpen)

	})
}

func (d *Page) renderHistoryDrawerTitle(k desktopkit.Kit, key string, item *browse.Entry, border style.Color) {
	row := ui.Row().Key(key).Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Gap(8), style.Align(style.Center))
	row.Children(func() {
		if item.SourceAppName != "" {
			if item.SourceAppIcon != nil {
				ui.Image(func() ui.ImageSource { return item.SourceAppIcon }).Fit(ui.Contain).Key("app-icon").Style(style.Width(22), style.Height(22), style.Radius(5.5), style.NoShrink(true)).Role(ui.RoleImage).Label(item.SourceAppName)
			} else {
				ui.Box().Key("app-fallback").Style(style.Width(22), style.Height(22), style.Radius(5.5), style.Background(k.Color("background-secondary-default")), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
					k.Icon(desktopkit.IconPackage, 13).Style(style.TextColor(k.Color("text-secondary")))
				})
			}
			ui.Text(item.SourceAppName).Key("app-name").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		} else {
			ui.Text(desktopkit.SingleLineText(d.browser.EntryTitle(*item))).Key("entry-title").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		}
		k.KindBadge(desktopkit.KindBadgeProps{Kind: item.Kind, Label: d.tr(kindName(item.Kind)), Variant: desktopkit.KindPill}).Key("kind").Style(style.Shrink(0))
	})
}

func (d *Page) renderHistoryDrawerBody(k desktopkit.Kit, item *browse.Entry, idx, itemCount int, border style.Color, deliveryOpen *ui.Signal[bool]) {
	layer := k.Scroll().Key("drawer-scroll-" + item.ID).Style(style.Grow(1)).Style(style.MinHeight(0))
	desktopkit.ApplyStaleDimming(layer, func() bool {
		d.revision.Signal().Get()
		return d.browser.ShowForegroundLoading()
	})
	drawerHighlights := d.browser.RowTerms(*item)
	sourceName := d.historySourceName(*item)
	layer.Children(func() {
		ui.Column().Style(style.Padding(14, 18, 88)).Style(style.Gap(14)).Children(func() {
			// Source and timestamp on the left, index counter on the right.
			ui.Row().Key("sub-meta").Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
				if icon := d.host.SyncImage(item.SourceBackendID); icon != nil {
					ui.Image(func() ui.ImageSource { return icon }).Fit(ui.Contain).Key("source-icon").Style(style.Width(16), style.Height(16), style.NoShrink(true)).AccessHidden(true)
				}
				ui.Text(sourceName+" · "+d.browser.DisplayDate(item.Date)).Key("sub").
					Style(style.FontSize(12), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if idx >= 0 && itemCount > 0 {
					ui.Textf("%d / %d", idx+1, itemCount).Key("counter").
						Style(style.FontSize(11.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
				}
			})

			d.renderHistoryEntryPreview(k, item, drawerHighlights, border, d.historyPreviewKind(*item), true)
			d.renderHistoryDetailFacts(k, item, sourceName, k.DrawerInnerSurface(), border)
			d.detailTags(k, item)
			d.DeliveryCard(k, item, true, deliveryOpen)
		})
	})
}

func (d *Page) renderHistoryDrawerActions(k desktopkit.Kit, v *browse.Entry, itemCount int, step func(int)) {
	// Trailing controls: compact ‹ › pager pill + Pin + Delete + Close.
	ui.Row().Key("drawer-actions").Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Row().Key("pager").Style(style.Padding(2), style.Gap(1), style.Radius(7), style.Margin(0, 3, 0, 0), style.Background(k.Color("background-tertiary-default")), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			prev := ui.ButtonBase().Key("prev").Style(style.Width(24), style.Height(22), style.Radius(5), style.Align(style.Center), style.Justify(style.Center)).
				Label(d.tr("上一条")).Tooltip(d.tr("上一条")).Disabled(itemCount <= 1)
			prevCol := k.Color("text-secondary")
			prev.Style(style.Hover(style.Background(k.Color("background-primary-default"))))
			prev.Children(func() { k.Icon(desktopkit.IconBack, 13).Style(style.TextColor(prevCol)) })
			prev.OnClick(func() {
				step(-1)
			})

			next := ui.ButtonBase().Key("next").Style(style.Width(24), style.Height(22), style.Radius(5), style.Align(style.Center), style.Justify(style.Center)).
				Label(d.tr("下一条")).Tooltip(d.tr("下一条")).Disabled(itemCount <= 1)
			nextCol := k.Color("text-secondary")
			next.Style(style.Hover(style.Background(k.Color("background-primary-default"))))
			next.Children(func() { k.Icon(desktopkit.IconChevronRight, 13).Style(style.TextColor(nextCol)) })
			next.OnClick(func() {
				step(1)
			})
		})

		busy := d.host.Writer.ShowBusy()
		pinBtn := ui.ButtonBase().Key("drawer-pin").Style(style.Width(28), style.Height(28), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).
			Label(d.tr("切换收藏")).Tooltip(d.tr("切换收藏")).Disabled(busy)
		pinCol := k.Color("text-secondary")
		if v.Pinned {
			pinCol = k.Color("status-orange-text")
		}
		pinBtn.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
		pinBtn.Children(func() { k.Icon(desktopkit.IconPin, 13).Style(style.TextColor(pinCol)) })
		pinBtn.OnClick(func() {
			d.host.Writer.ToggleFavorites([]string{v.ID})
		})

		delBtn := ui.ButtonBase().Key("drawer-del").Style(style.Width(28), style.Height(28), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).
			Label(d.tr("删除")).Tooltip(d.tr("删除"))
		delCol := k.Color("text-secondary")
		delBtn.Style(style.Hover(style.Background(k.Color("text-error-primary").Alpha(.1))))
		delBtn.Children(func() { k.Icon(desktopkit.IconDelete, 13).Style(style.TextColor(delCol)) })
		delBtn.OnClick(func() {
			d.RequestEntryDelete(v.ID)
		})

		closeBtn := ui.ButtonBase().Key("drawer-close").Style(style.Width(28), style.Height(28), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).
			Label(d.tr("关闭详情")).Tooltip(d.tr("关闭详情"))
		closeCol := k.Color("text-secondary")
		closeBtn.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
		closeBtn.Children(func() { k.Icon(desktopkit.IconDismiss, 14).Style(style.TextColor(closeCol)) })
		closeBtn.OnClick(func() {
			d.CloseDetails()
			d.host.Publish()
		})
	})
}

func (d *Page) dockCopyFeedback(k desktopkit.Kit, id string, imageAction bool, picker *ui.Signal[bool]) func() bool {
	c := ui.Current()
	revision := d.revision.Signal()
	copied := ui.NewSignal(false)
	ui.Watch(func() time.Time {
		revision.Get()
		if d.dockCopiedID != id {
			return time.Time{}
		}
		return d.dockCopiedUntil
	}, func(expires, _ time.Time) {
		remaining := expires.Sub(c.Now())
		copied.Set(remaining > 0)
		if remaining > 0 {
			// The watch cancels the previous timer on a new copy or dock disposal.
			ui.OnCleanup(c.After(remaining, func() { copied.Set(false) }))
		}
	})
	primaryCopied := func() bool {
		revision.Get()
		return copied.Get() && d.dockCopiedImage == imageAction
	}
	if !imageAction {
		return primaryCopied
	}
	// A file restore gets its own label without lighting up Copy image.
	ui.DynamicOn(func() string {
		if !copied.Get() || picker.Get() {
			return ""
		}
		if primaryCopied() {
			return d.tr("已复制图片")
		}
		return d.tr("已复制文件")
	}, func(label string) {
		if label == "" {
			return
		}
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0),
			style.Bottom(68), style.Justify(style.Center)).PassThrough(true).Children(func() {
			k.Tag(label, desktopkit.TagProps{Color: "green"}).Role(ui.RoleStatus).Label(label)
		})
	})
	return primaryCopied
}

func (d *Page) renderDetailActionDock(k desktopkit.Kit, v *browse.Entry, imageLabel string) {
	if v == nil {
		return
	}
	entryID := v.ID
	sendBusy := d.host.Delivery.Sending()
	peers := d.host.Directory.Peers()
	targets := make([]desktopkit.ActionDockTarget, 0, len(peers))
	for _, peer := range peers {
		linkTag := d.tr("中转待取")
		if peer.Connected {
			linkTag = d.tr("在线")
			for _, b := range peer.Bindings {
				if b.ConnectionPath == "direct" {
					linkTag = "P2P"
					break
				}
			}
		}
		targets = append(targets, desktopkit.ActionDockTarget{
			ID:       peer.ID,
			Name:     peer.Name,
			Online:   peer.Connected,
			LinkTag:  linkTag,
			Disabled: sendBusy,
		})
	}

	moreItems := make([]desktopkit.MenuEntry, 0, 6)
	copyLabel, copiedLabel, shortcut := d.tr("复制"), d.tr("已复制"), "↩"
	if imageLabel != "" {
		// The checkmark replaces the icon. Keep the same label and width.
		copyLabel, copiedLabel, shortcut = d.tr(imageLabel), d.tr(imageLabel), ""
		moreItems = append(moreItems, desktopkit.MenuEntry{
			ID: "copy-file", Label: d.tr("复制文件"), Icon: desktopkit.IconCopy, Shortcut: "↩",
		})
	}

	if acts := d.ActionsFor(entryID, "action:", plugin.ActionPlacementHistoryActionBarMore, plugin.ActionPlacementHistoryToolbar); len(acts) > 0 {
		moreItems = append(moreItems, acts...)
		moreItems = append(moreItems, desktopkit.MenuSeparator("dock-act-sep"))
	}

	moreItems = append(moreItems,
		desktopkit.MenuEntry{ID: "tags", Label: d.tr("管理标签"), Icon: desktopkit.IconTag},
		desktopkit.MenuEntry{ID: "delete", Label: d.tr("删除"), Icon: desktopkit.IconDelete, Destructive: true},
	)

	revision := d.revision.Signal()
	picker := ui.NewSignal(d.dockPickerOpen)
	ui.Watch(picker.Get, func(open, _ bool) { d.dockPickerOpen = open })
	// Keep the pressed button mounted through the metadata write.
	pinned := ui.NewMemo(func() bool {
		revision.Get()
		current := d.browser.Current()
		return current != nil && current.ID == entryID && current.Pinned
	})
	k.ActionDock(desktopkit.ActionDockProps{
		Floating:      true,
		CopyLabel:     copyLabel,
		CopiedLabel:   copiedLabel,
		CopyShortcut:  shortcut,
		ReadCopied:    d.dockCopyFeedback(k, entryID, imageLabel != "", picker),
		SendMenuLabel: d.tr("发送到…"),
		QuickSendPref: d.tr("发给 "),
		AllLabel:      d.tr("所有设备"),
		OnlineGroup:   d.tr("在线设备"),
		OfflineGroup:  d.tr("离线设备"),
		RecentBadge:   d.tr("最近"),
		CloseLabel:    d.tr("关闭"),
		LastTargetID:  d.lastSendTarget,
		Targets:       targets,
		SendDisabled:  sendBusy,
		PickerOpen:    picker,
		ShowPin:       true,
		ReadPinned:    pinned.Get,
		PinLabel:      d.tr("收藏"),
		UnpinLabel:    d.tr("取消收藏"),
		PinDisabled:   d.host.Writer.ShowBusy(),
		MoreLabel:     d.tr("更多动作"),
		MoreIcon:      desktopkit.IconMore,
		MoreItems:     moreItems,
		MoreDisabled:  d.host.Writer.ShowBusy(),
		ReadTransfer: func() desktopkit.ActionDockTransfer {
			revision.Get()
			return d.actionDockTransfer(entryID)
		},
		OnAction: func(res desktopkit.ActionDockResult) {
			d.handleHistoryDockAction(entryID, imageLabel != "", res)
		},
	})
}

func (d *Page) handleHistoryDockAction(id string, imageAction bool, res desktopkit.ActionDockResult) {
	defer d.host.Publish()
	if res.Copied && imageAction {
		d.copyFileImage(id)
		return
	}
	if (res.Copied || res.MoreCommand == "copy-file") && d.browser.Selected == id {
		d.Copy()
	}
	if res.SendTargetID != "" {
		if res.SendTargetID != "all" {
			d.lastSendTarget = res.SendTargetID
		}
		d.SendTo(res.SendTargetID)
	}
	if res.PinToggled {
		d.TogglePin()
	}
	if res.Canceled {
		d.host.Delivery.Cancel()
	}
	switch {
	case strings.HasPrefix(res.MoreCommand, "action:"):
		if !d.browser.Busy() {
			d.RunAction(id, strings.TrimPrefix(res.MoreCommand, "action:"))
		}
	case res.MoreCommand == "tags":
		d.OpenTagManager()
	case res.MoreCommand == "delete":
		d.RequestEntryDelete(id)
	}
}

func (d *Page) actionDockTransfer(entryID string) desktopkit.ActionDockTransfer {
	progress := d.host.Delivery.Transfer(entryID)
	if !progress.Active {
		return desktopkit.ActionDockTransfer{}
	}
	label := d.tr(historySendStageLabel(progress.Stage))
	if progress.Cancelling {
		label = d.tr("正在取消…")
	}
	return desktopkit.ActionDockTransfer{
		Active: true, Label: label, Percent: progress.Percent,
		CanCancel: !progress.Cancelling, CancelLabel: d.tr("取消"),
	}
}

// Send menus share the current remote-device registry, including offline peers.
func (d *Page) sendMenuItems() []desktopkit.MenuEntry {
	peers := d.host.Directory.Peers()
	busy := d.host.Delivery.Sending()
	items := []desktopkit.MenuEntry{{ID: "all", Label: d.tr("所有设备"), Icon: desktopkit.IconDevices, Disabled: len(peers) == 0 || busy}}
	for i, peer := range peers {
		if i == 0 {
			items = append(items, desktopkit.MenuSeparator("devices"))
		}
		items = append(items, desktopkit.MenuEntry{ID: peer.ID, Label: peer.Name, Disabled: busy})
	}
	return items
}

func (d *Page) SendTo(target string) {
	if v := d.browser.Current(); v != nil {
		d.Send(v.ID, target)
	}
}

func (d *Page) entryImage(v browse.Entry) browse.Preview {
	return v.PreviewImage()
}
func syncStateLabel(s string) string {
	switch s {
	case "sent":
		return "已发送"
	case "partial":
		return "部分发送"
	case "failed":
		return "发送失败"
	case "pending":
		return "正在发送"
	case "interrupted":
		return "已中断"
	default:
		return "未请求同步"
	}
}

func (d *Page) CountLabel() string {
	if count, ok := d.browser.History.ScopeCount("all"); ok {
		return strconv.FormatUint(count, 10)
	}
	if d.browser.History.HasMore() {
		return fmt.Sprintf("%d+", len(d.browser.Rows))
	}
	if !d.browser.Loaded {
		return ""
	}

	return strconv.Itoa(len(d.browser.Rows))
}

func (d *Page) Send(id, target string) {
	d.host.Delivery.Send(d.host.Directory.Peers(), id, target, d.historySendFinished)
}

func (d *Page) historySendFinished(outcome delivery.Result) {
	d.browser.History.Changed()
	opts := desktopkit.ToastOptions{ID: desktopkit.LiveMessage}
	switch outcome {
	case delivery.Failed:
		d.browser.Toasts.Error(d.tr("发送失败"), opts)
	case delivery.Paused:
		d.browser.Toasts.Warning(d.tr("同步已暂停"), opts)
	case delivery.Unqueued:
		d.browser.Toasts.Warning(d.tr("发送失败"), opts)
	}
}

func (d *Page) Leave() {
	d.dockPickerOpen = false
	d.quickLook = false
	d.browser.ReleaseOriginals()
}

func (d *Page) OwnsKeys() bool {
	return d.quickLook || d.tagsOpen || d.tagEditor.open || d.actionResult.open
}

func sourceItem(tr func(string) string, id, name string, info *engineapi.DeviceInfo, online, connecting bool) desktopkit.SidebarNavItem {
	kind, osKind := engineapi.DeviceKindUnknown, engineapi.DeviceOSUnknown
	if info != nil {
		kind, osKind = info.Kind, info.OS
	} else if id == "local" {
		local := devmodel.LocalInfo()
		kind, osKind = local.Kind, local.OS
	}
	icon, label := desktopkit.DeviceCategoryIcon(kind), desktopkit.DeviceCategoryLabel(tr, kind)
	switch {
	case osKind != engineapi.DeviceOSUnknown && kind != engineapi.DeviceKindPhone && kind != engineapi.DeviceKindTablet:
		icon, label = desktopkit.DeviceOSIcon(osKind), desktopkit.DeviceOSLabel(tr, osKind)
	case kind == engineapi.DeviceKindUnknown:
		icon = desktopkit.IconDevices
	}

	status := desktopkit.NavStatusIcon{Label: tr("离线"), Icon: desktopkit.IconRemove, Tone: desktopkit.StatusNeutral}
	if online {
		status = desktopkit.NavStatusIcon{Label: tr("已连接"), Icon: desktopkit.IconCheck, Tone: desktopkit.StatusPositive}
	} else if connecting {
		status = desktopkit.NavStatusIcon{Label: tr("连接中"), Icon: desktopkit.IconMore, Tone: desktopkit.StatusWarning}
	}
	return desktopkit.SidebarNavItem{ID: "device:" + id, Label: name, Icon: icon, IconLabel: label, StatusIcon: &status}
}

func (d *Page) SetGridSize(size float64) {
	d.gridSize = size
	d.host.Publish()
}
