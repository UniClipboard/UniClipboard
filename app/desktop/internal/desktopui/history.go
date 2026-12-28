package desktopui

import (
	"cmp"
	"context"
	"fmt"
	"mime"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/quickopen"
	"github.com/uniclipboard/unic/plugin"
)

var (
	easeHistorySlider = ui.CubicBezier(.32, .72, 0, 1)
	easeHistoryStage  = ui.CubicBezier(.22, 1, .36, 1)
)

func (d *viewState) sidebar(k desktopkit.Kit) {
	k.SidebarNav(&d.nav, desktopkit.SidebarNavProps{
		Label: d.tr("资料库"), ReadSections: d.historySidebarSections, ReadCount: d.historySidebarCount,
		OnEvent: func() {
			d.handleHistorySidebar()
			d.publishView()
		},
	}).Style(style.Grow(1))
}

func (d *viewState) historySidebarSections() []desktopkit.SidebarNavSection {
	d.viewRevision().Get()
	tags := []desktopkit.SidebarNavItem{}
	for _, tag := range d.tags {
		if !tag.sidebar {
			continue
		}
		tags = append(tags, desktopkit.SidebarNavItem{ID: "tag:" + tag.id, Label: d.tagLabel(tag.id), Swatch: tag.color})
	}
	devices := []desktopkit.SidebarNavItem{}
	for _, v := range d.devices {
		if v.id == "local" {
			continue
		}
		devices = append(devices, d.sidebarDeviceItem(v))
	}
	return []desktopkit.SidebarNavSection{
		{ID: "library", Items: []desktopkit.SidebarNavItem{{ID: "all", Label: d.tr("全部项目"), Icon: desktopkit.IconHistory}, {ID: "pinned", Label: d.tr("已收藏"), Icon: desktopkit.IconPin}}},
		{ID: "tags", Title: d.tr("标签"), Items: tags, Action: &desktopkit.NavAction{Label: d.tr("管理标签"), Icon: desktopkit.IconAdd}, More: &desktopkit.NavAction{Label: fmt.Sprintf(d.tr("全部标签 · %d"), len(d.tags))}},
		{ID: "devices", Title: d.tr("设备"), Items: devices, Action: &desktopkit.NavAction{Label: d.tr("设备管理"), Icon: desktopkit.IconChevronRight}},
	}
}

// Counts arrive after the history page. Bind them independently so a count
// update cannot replace a pressed scope button before pointer release.
func (d *viewState) historySidebarCount(id string) string {
	d.viewRevision().Get()
	if id == "all" {
		return d.historyCountLabel()
	}
	var count uint64
	var ok bool
	if id == "pinned" {
		count, ok = d.live.countFor(favoriteHistoryQuery())
	} else if tag, scoped := strings.CutPrefix(id, "tag:"); scoped {
		count, ok = d.live.countFor(tagHistoryQuery(tag))
	}
	if !ok {
		return ""
	}
	return strconv.FormatUint(count, 10)
}

func (d *viewState) handleHistorySidebar() {
	cmd, section := d.nav.Command()
	if section == "tags" && (cmd == desktopkit.NavSectionAction || cmd == desktopkit.NavMore) {
		d.tagsOpen = true
	}
	manageDevices := section == "devices" && cmd == desktopkit.NavSectionAction
	if d.nav.Changed() || manageDevices {
		defer d.live.wake()
		d.notice = ""
		switch {
		case manageDevices:
			if len(d.pending) > 0 {
				d.openPendingDevice("")
			} else {
				d.setWorkspace("devices")
				d.nav.SetValue("all")
			}
		case strings.HasPrefix(d.nav.Value, "tag:"):
			d.search.tags, d.search.sources = []string{strings.TrimPrefix(d.nav.Value, "tag:")}, nil
		case strings.HasPrefix(d.nav.Value, "device:"):
			d.search.sources, d.search.tags = []string{strings.TrimPrefix(d.nav.Value, "device:")}, nil
		default:
			d.search.tags, d.search.sources = nil, nil
			if d.nav.Value == "pinned" {
				d.search.favorite = false
			}
		}
		if d.compact {
			d.sidebarHidden = true
		}
	}
}

func (d *viewState) sidebarDeviceItem(v device) desktopkit.SidebarNavItem {
	kind, osKind := deviceCategoryAndOS(v)
	icon, label := deviceCategoryIcon(kind), d.deviceCategoryLabel(kind)
	switch {
	case osKind != engineapi.DeviceOSUnknown && kind != engineapi.DeviceKindPhone && kind != engineapi.DeviceKindTablet:
		icon, label = deviceOSIcon(osKind), d.deviceOSLabel(osKind)
	case kind == engineapi.DeviceKindUnknown:
		icon = desktopkit.IconDevices
	}

	status := desktopkit.NavStatusIcon{Label: d.tr("离线"), Icon: desktopkit.IconRemove, Tone: desktopkit.StatusNeutral}
	if v.online {
		status = desktopkit.NavStatusIcon{Label: d.tr("已连接"), Icon: desktopkit.IconCheck, Tone: desktopkit.StatusPositive}
	} else if slices.ContainsFunc(v.bindings, func(b deviceBinding) bool {
		return b.state == engineapi.BindingAuthorized && b.syncEnabled && b.connection == string(engineapi.Connecting)
	}) {
		status = desktopkit.NavStatusIcon{Label: d.tr("连接中"), Icon: desktopkit.IconMore, Tone: desktopkit.StatusWarning}
	}
	return desktopkit.SidebarNavItem{ID: "device:" + v.id, Label: v.name, Icon: icon, IconLabel: label, StatusIcon: &status}
}

func (d *viewState) historyWorkspace(k desktopkit.Kit, leading, trailing func()) workspaceView {
	c := ui.Current()
	revision := d.viewRevision()
	layout := ui.NewSignal(d.layout)
	cardSize := ui.NewSignal(d.gridSize)
	sortOpen := ui.NewSignal(false)
	ui.Watch(sortOpen.Get, func(open, _ bool) { d.sortMenuOpen = open })
	ui.Watch(revision.Get, func(_, _ uint64) {
		layout.Set(d.layout)
		cardSize.Set(d.gridSize)
		sortOpen.Set(d.sortMenuOpen)
	})

	hostLeadingW, hostTrailingW := d.hostLeadingW, d.hostTrailingW
	if trailing != nil && hostTrailingW <= 0 {
		hostTrailingW = 144
	}
	if leading != nil && hostLeadingW <= 0 {
		hostLeadingW = 144
	}
	scale := zoomScale(d.zoomStep)
	metrics := func() desktopkit.ToolbarMetrics {
		return desktopkit.ToolbarLayoutWithHost(c, scale, 0, hostLeadingW, hostTrailingW)
	}
	ui.Watch(func() bool { return metrics().Narrow }, func(narrow, _ bool) {
		if narrow && !d.wasNarrow {
			d.narrowSearchOpen = d.search.wasFocused || d.search.restore || d.filterOpen
			d.search.restore = d.search.restore || d.search.wasFocused
			d.search.hadActivity = d.search.hadActivity || d.narrowSearchOpen
		} else if !narrow && d.wasNarrow {
			d.narrowSearchOpen = false
		}
		d.wasNarrow = narrow
		revision.Set(revision.Peek() + 1)
	})
	detailOpen := func() bool {
		revision.Get()
		return d.layout != "grid" && d.detailOpen
	}
	drawerOpen := func() bool {
		revision.Get()
		return d.layout == "grid" && d.inspector && d.current() != nil
	}
	closeDetail := func() {
		d.inspector, d.detailOpen = false, false
		d.publishView()
	}
	ui.Shortcut(0, ui.KeyEscape, func() {
		switch {
		case drawerOpen():
			closeDetail()
		case len(d.filtered()) == 0 && (d.hasActiveSearchOrFilter() || d.isSearchUnavailableState()) &&
			!d.tagsOpen && !d.tagEditor.open && !d.actionResult.open && d.deviceTask == "" &&
			d.confirm == "" && !d.filterOpen && !d.sortMenuOpen && !d.narrowSearchOpen:
			d.clearAllHistoryFilters()
			d.publishView()
		}
	})

	return workspaceView{
		props: desktopkit.SplitViewProps{
			Title:        d.historyHeadingTitle(),
			ToolbarLabel: d.tr("工具栏"),
			ReadSubtitle: func() string {
				revision.Get()
				items := d.filtered()
				switch {
				case d.isSearchUnavailableState():
					return "—"
				case len(items) == 0 && d.live.foregroundLoading && !d.live.loaded:
					return ""
				default:
					return strconv.Itoa(len(items))
				}
			},
			ReadSubtitleMuted: func() bool {
				revision.Get()
				return d.live.loaded && d.live.showForegroundLoading() && d.live.displayedKey != d.liveQueryKey()
			},
			ReadToolbarLoading: func() bool { revision.Get(); return d.live.showForegroundLoading() },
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
				d.narrowSearchOpen, d.filterOpen, d.search.open = false, false, false
				d.search.returnFocus = true
				d.publishView()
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
		body: func() {
			stage := ui.Row().Key("v3-layout-stage").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch),
				style.Overflow(style.Clip)).Role(ui.RoleRegion).Label(d.historyHeadingTitle()).TabStop(false)
			ui.Watch(func() bool { revision.Get(); return d.search.focusHistory }, func(focus, _ bool) {
				if focus {
					d.search.focusHistory = false
					stage.Focus(ui.FocusOptions{PreventScroll: true})
				}
			})
			stage.Children(func() {
				ui.DynamicOn(layout.Get, func(mode string) {
					d.historyBody(k, stage, mode, scale, detailOpen)
				})
			})
		},
		overlay: func() {
			d.renderHistoryQuickLook(k)
		},
	}
}

// Use the decoded preview only to choose the action. The adapter reads the
// original again under the apply lease, including for a reduced thumbnail.
func (d *viewState) fileImageLabel(v *entry) string {
	if !d.fileImageCopy || v == nil || v.kind != desktopkit.KindFile || v.picture == nil || d.live == nil {
		return ""
	}
	parts := d.live.items[v.id].Parts
	if len(parts) != 1 || parts[0].Kind != "file" || !parts[0].Available {
		return ""
	}
	mediaType := v.picture.mediaType
	switch {
	case mediaType == clip.GIF || v.picture.animatedWebP:
		return "复制首帧"
	case mediaType == clip.PNG || clip.IsOriginalImage(mediaType):
		return "复制图片"
	default:
		return ""
	}
}

func (d *viewState) renderHistoryQuickLook(k desktopkit.Kit) {
	revision := d.viewRevision()
	ui.Show(func() bool { revision.Get(); return d.quickLook && d.current() != nil }, func() {
		v := d.current()
		image := d.entryImage(*v)
		copyLabel := "复制图片"
		if v.kind == desktopkit.KindFile {
			copyLabel = "复制文件"
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(current, _ bool) {
			if !current {
				d.quickLook = false
				d.publishView()
			}
		})
		id := v.id
		restore := func() {
			if d.selected == id {
				d.useEntry()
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
			Open: open, Title: desktopkit.SingleLineText(d.entryTitle(*v)), CloseLabel: d.tr("关闭预览"),
			Src: image.source, Alt: v.title, ImageDrawOver: image.drawOver(), PrimaryLabel: d.tr(copyLabel),
			OnPrimary: primary, OnEnter: restore,
		}, actions)
	})
}

func (d *viewState) renderHistoryLayoutControls(k desktopkit.Kit, layout *ui.Signal[string], cardSize *ui.Signal[float64], sortOpen *ui.Signal[bool], closeDetail func()) {
	revision := d.viewRevision()
	ui.Row().Key("layout-controls").Style(style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Show(func() bool {
			revision.Get()
			return layout.Get() == "grid" && !d.compact && len(d.filtered()) != 0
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
						d.gridSize = cardSize.Peek()
						d.publishView()
					})
					ui.Box().Key("large").Style(style.Width(13), style.Height(13), style.Radius(2.5), style.BorderWidth(1.4),
						style.BorderColor(k.Color("text-tertiary")), style.NoShrink(true)).AccessHidden(true)
				})
		})
		ui.DynamicOn(func() engineapi.HistorySearchSort { revision.Get(); return d.historySortMode() }, func(sortMode engineapi.HistorySearchSort) {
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
				OnChoose: func(id string) { d.setHistorySortMode(engineapi.HistorySearchSort(id)); d.publishView() },
			}).Key("history-sort").Style(style.Margin(0, 6, 0, 0))
		})
		k.SegmentedControl(desktopkit.SegmentedControlProps{
			Label: d.tr("显示方式"), Value: layout, Toolbar: true,
			Items: []desktopkit.SegmentedItem{
				{Value: "list", Label: d.tr("列表"), Icon: desktopkit.IconList, IconOnly: true},
				{Value: "grid", Label: d.tr("网格"), Icon: desktopkit.IconGrid, IconOnly: true},
			},
		}).Key("layout").OnChange(func() {
			d.layout = layout.Peek()
			closeDetail()
		})
	})
}

type historyContentState struct {
	empty, cold, waiting, showLoading bool
}

func (d *viewState) historyBody(k desktopkit.Kit, stage ui.Element, mode string, scale float32, detailOpen func() bool) {
	revision := d.viewRevision()
	state := func() historyContentState {
		revision.Get()
		empty := len(d.filtered()) == 0
		return historyContentState{empty: empty, cold: empty && d.live.foregroundLoading && !d.live.loaded,
			waiting: empty && d.live.foregroundLoading, showLoading: empty && d.live.showForegroundLoading()}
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

func (d *viewState) renderHistoryResults(k desktopkit.Kit, stage ui.Element, mode string, state historyContentState) {
	revision := d.viewRevision()
	results := ui.Column().Key("results-stage").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch))
	desktopkit.ApplyStaleDimming(results, func() bool { revision.Get(); return !state.empty && d.live.showForegroundLoading() })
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
			var lastRows rowsVersion
			hasRows := false
			ui.DynamicOn(func() rowsVersion {
				revision.Get()
				if (d.list.MenuOpen() || keepRows.Get()) && hasRows {
					return lastRows
				}
				lastRows = rowsVersion{d.live.appliedSerial, d.live.contentSerial, d.gridSize, d.live.displayedKey}
				hasRows = true
				return lastRows
			}, func(_ rowsVersion) {
				// PaneMain fills the stage, which survives list/grid switches and resizes.
				d.historyList(k, d.filtered(), stage.LayoutBounds().W)
			})
		}
	})
}

func isImageFilename(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	if ext == "" {
		return false
	}
	if strings.HasPrefix(mime.TypeByExtension(ext), "image/") {
		return true
	}
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif":
		return true
	default:
		return false
	}
}

func (d *viewState) detailCached(id string) bool {
	_, ok := d.live.details[id]
	return ok
}

func (d *viewState) expectImagePreview(v entry) bool {
	if v.kind == desktopkit.KindImage || v.image != nil {
		return true
	}
	if v.kind != desktopkit.KindFile {
		return false
	}

	if it, ok := d.live.items[v.id]; ok {
		fileCount := 0
		var size int64
		for _, p := range it.Parts {
			if p.Kind == "file" {
				fileCount++
				size = p.Size
			}
		}
		if fileCount != 1 || size > streamPreviewBytes {
			return false
		}
	}

	name := strings.TrimSpace(entryBodyText(v))
	if name == "" {
		name = strings.TrimSpace(v.title)
	}
	if name == "" || strings.Contains(name, "\n") {
		return false
	}
	return isImageFilename(name)
}

func (d *viewState) previewTextWhileLoading(v entry) (string, bool) {
	if !d.live.detailBusy || v.contentError != "" || v.preview == "" {
		return "", false
	}
	if v.kind != desktopkit.KindText && v.kind != desktopkit.KindCode {
		return "", false
	}
	if it, ok := d.live.items[v.id]; ok {
		for _, p := range it.Parts {
			if p.MIME == "text/html" {
				return "", false
			}
		}
	}
	return v.preview, true
}

func (d *viewState) renderDetailImagePreview(k desktopkit.Kit, v entry, height float32) {
	img := d.entryImage(v)
	upgrading := v.picture != nil && !v.picture.matches(0)
	stage := ui.Box().Key("img-stage").Style(style.Width(style.Fill), style.Height(height), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center))
	stage.Children(func() {
		if img.source == nil {
			k.ShimmerBox(8).Key("img-skel").Style(style.Width(style.Fill), style.Height(style.Fill))
			return
		}
		im := img.element().Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(height),
			style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{
				Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true},
			}))
		if upgrading {
			im.Style(style.Blur(6))
			if !ui.Current().Preferences().ReduceMotion {
				im.Style(style.Scale(1.03))
			}
		}
		if upgrading && d.live.showDetailLoading() {
			ui.Row().Key("hd-badge").Style(style.Position(style.Absolute), style.Right(10), style.Bottom(10), style.Padding(4, 9), style.Radius(999), style.Gap(5), style.Align(style.Center), style.Background(style.RGBA(17, 17, 20, .64)), style.ZIndex(2)).Children(func() {
				ui.Spinner().Key("spin").Style(style.Width(11), style.Height(11), style.TextColor(style.RGB(255, 255, 255)), style.NoShrink(true)).AccessHidden(true)
				ui.Text(d.tr("正在加载原图…")).Key("lbl").Style(style.FontSize(11), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
			})
		}
	})
}

func (d *viewState) renderStreamingTailSkeleton(k desktopkit.Kit, padX float32, onDark bool) {
	sep := k.Color("separator-border")
	if onDark {
		sep = style.RGBA(255, 255, 255, .14)
	}
	ui.Column().Key("streaming-tail").Style(style.Margin(0, padX, 16, padX), style.Padding(10, 0, 0, 0), style.Gap(7), style.BorderColor(sep), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		k.ShimmerBox(5).Key("t1").Style(style.Width(style.Percent(88))).Style(style.Height(11))
		k.ShimmerBox(5).Key("t2").Style(style.Width(style.Percent(62))).Style(style.Height(11))
	})
}

func (d *viewState) renderDetailLoadingSkeleton(k desktopkit.Kit, v entry, padY, padX float32) {
	if v.kind == desktopkit.KindFolder {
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

func (d *viewState) coldStartListSkeleton(k desktopkit.Kit) {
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

func (d *viewState) coldStartDetailSkeleton(k desktopkit.Kit) {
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

func (d *viewState) coldStartGridSkeleton(k desktopkit.Kit) {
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

func entryBodyText(v entry) string {
	if v.text != "" {
		return v.text
	}
	return v.preview
}

func listRowExcerpt(v entry, title string) string {
	body := entryBodyText(v)
	switch v.kind {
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

func (d *viewState) historyList(k desktopkit.Kit, items []entry, stageWidth float32) {
	groups := []desktopkit.ListGroup{}
	for _, v := range items {
		day := strings.Fields(d.entryDisplayDate(v))[0]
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
	onEvent := func() { d.handleHistoryListEvent(d.filtered()) }
	if d.layout == "grid" {
		cards := make([]desktopkit.GridItem, 0, len(items))
		for _, v := range items {
			cards = append(cards, d.historyGridCard(v))
		}
		k.GroupedGrid(&d.list, desktopkit.GroupedGridProps{
			Label: d.tr("历史网格"), Groups: groups, Items: cards, InitialWidth: stageWidth,
			Size: float32(d.gridSize), Menu: d.historyItemMenu, OnEvent: onEvent,
		}).Key("grid").Style(style.Grow(1)).Style(style.MinHeight(0))
	} else {
		rows := make([]desktopkit.ItemListItem, 0, len(items))
		for _, v := range items {
			rows = append(rows, d.historyListRow(v))
		}
		k.GroupedList(&d.list, desktopkit.GroupedListProps{Label: d.tr("历史条目"), Groups: groups, Items: rows, Menu: d.historyItemMenu, OnEvent: onEvent}).Key("list").Style(style.Grow(1)).Style(style.MinHeight(0))
	}

}

func (d *viewState) historyGridCard(v entry) desktopkit.GridItem {
	id := v.id
	displayDate := d.entryDisplayDate(v)
	shortTime := strings.TrimPrefix(strings.TrimPrefix(displayDate, "今天 "), "昨天 ")
	sourceName := d.historySourceName(v)
	meta := sourceName
	if v.size != "" && v.kind != desktopkit.KindImage {
		meta += " · " + v.size
	}
	card := desktopkit.GridItem{
		ID:            v.id,
		Title:         d.entryTitle(v),
		Subtitle:      sourceName + " · " + d.displayDate(displayDate),
		Kind:          v.kind,
		KindLabel:     d.tr(kindName(v.kind)),
		Text:          entryBodyText(v),
		Time:          shortTime,
		Meta:          meta,
		SourceIcon:    d.syncPluginImage(v.sourceBackendID),
		SourceAppName: v.sourceAppName,
		SourceAppIcon: v.sourceAppIcon,
		Pinned:        v.pinned,
		Tags:          d.historyUserTags(v),
		Highlight:     d.historyHighlightTerms(v),
		CopyLabel:     d.tr("复制"),
		PinLabel:      d.tr("切换收藏"),
		OnCopy: func() {
			d.selected = id
			d.list.Select(id)
			d.useEntry()
		},
		OnPin: func() {
			d.toggleFavorites([]string{id})
		},
	}
	if v.kind == desktopkit.KindImage || (v.kind == desktopkit.KindFile && d.expectImagePreview(v)) {
		if img := d.entryImage(v); img.source != nil {
			card.Media = func() { img.element().Fit(ui.Cover).Style(style.Width(style.Fill), style.Grow(1)) }
		} else if v.kind == desktopkit.KindImage || !d.detailCached(id) {
			card.ImageLoading = true
		}
	}
	if v.linkPreview != nil {
		card.KindLabel = d.tr("链接")
		card.LinkSite = v.linkPreview.siteName
		card.LinkTitle = v.linkPreview.title
		card.LinkDescription = v.linkPreview.description
		card.LinkFavicon = v.linkPreview.favicon
		if v.linkPreview.thumbnail != nil && v.linkPreview.thumbnail.bitmap != nil {
			card.LinkImage = v.linkPreview.thumbnail.bitmap
			card.LinkImageDrawOver = bitmapDrawOver(v.linkPreview.thumbnail)
		}
	}
	if v.verificationCode != "" {
		card.KindLabel = d.tr("验证码")
		card.VerificationCode = v.verificationCode
	}
	if v.colorPreview != nil {
		swatch := displayColor(*v.colorPreview)
		card.ColorSwatch = &swatch
		card.Title, card.Text = v.colorPreview.Hex(), v.colorPreview.Hex()
		card.KindLabel = d.tr("颜色")
	}
	if v.jsonPreview != nil {
		card.Title, card.Text = d.jsonPreviewTitle(*v.jsonPreview), ""
		card.KindLabel = "JSON"
	}
	if v.qrPreview != "" {
		card.Title = d.qrPreviewTitle(v.qrPreview)
		card.Meta = card.Title + " · " + meta
	}
	if v.videoPreview != nil {
		vp := *v.videoPreview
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

func (d *viewState) historyListRow(v entry) desktopkit.ItemListItem {
	id := v.id
	title, excerpt := d.historyRowText(v)
	shortTime := strings.TrimPrefix(strings.TrimPrefix(d.entryDisplayDate(v), "今天 "), "昨天 ")
	sourceName := d.historySourceName(v)
	sourceIcon := d.syncPluginImage(v.sourceBackendID)
	meta := d.historyRowMetadata(v, sourceName, sourceIcon)
	row := desktopkit.ItemListItem{
		ID:            v.id,
		Title:         title,
		Subtitle:      sourceName + " · " + shortTime,
		Highlight:     d.historyHighlightTerms(v),
		CardRow:       true,
		Monospace:     v.verificationCode != "" || v.colorPreview != nil,
		Excerpt:       excerpt,
		ExcerptKind:   v.kind,
		Time:          shortTime,
		Meta:          meta,
		SourceIcon:    sourceIcon,
		SourceAppName: v.sourceAppName,
		SourceAppIcon: v.sourceAppIcon,
		Kind:          v.kind,
		KindLabel:     d.tr(kindName(v.kind)),
		Pinned:        v.pinned,
		Tags:          d.historyUserTags(v),
		CopyLabel:     d.tr("复制"),
		OnCopy: func() {
			d.selected = id
			d.list.Select(id)
			d.useEntry()
		},
	}
	if v.linkPreview != nil {
		row.KindLabel = d.tr("链接")
	}
	if v.colorPreview != nil {
		swatch := displayColor(*v.colorPreview)
		row.ColorSwatch = &swatch
	}
	if v.videoPreview != nil {
		row.VideoBadge = v.videoPreview.Container
		row.KindLabel = d.tr("视频")
	}
	if v.kind == desktopkit.KindImage || (v.kind == desktopkit.KindFile && d.expectImagePreview(v)) {
		img := d.entryImage(v)
		row.Image, row.ImageDrawOver = img.source, img.drawOver()
		row.ImageLoading = row.Image == nil && (v.kind == desktopkit.KindImage || !d.detailCached(id))
	}
	return row
}

func (d *viewState) historyRowText(v entry) (string, string) {
	title := d.entryTitle(v)
	excerpt := listRowExcerpt(v, title)
	if lp := v.linkPreview; lp != nil {
		if lp.title != "" {
			title = lp.title
		}
		if lp.description != "" {
			excerpt = lp.description
		} else if rawURL := strings.TrimSpace(v.text); rawURL != "" && rawURL != title {
			excerpt = rawURL
		}
	}
	if v.verificationCode != "" {
		title = v.verificationCode
		excerpt = listRowExcerpt(v, title)
	}
	if v.colorPreview != nil {
		title, excerpt = v.colorPreview.Hex(), ""
	}
	if v.jsonPreview != nil {
		title, excerpt = d.jsonPreviewTitle(*v.jsonPreview), ""
	}
	if v.qrPreview != "" {
		title, excerpt = d.qrPreviewTitle(v.qrPreview), ""
	}
	if v.videoPreview != nil {
		excerpt = d.videoPreviewExcerpt(*v.videoPreview)
	}
	if v.archivePreview != nil {
		excerpt = d.archivePreviewExcerpt(*v.archivePreview)
	}
	if v.tablePreview != nil {
		excerpt = d.tablePreviewExcerpt(*v.tablePreview)
	}
	return title, excerpt
}

func (d *viewState) historyRowMetadata(v entry, sourceName string, sourceIcon ui.ImageSource) string {
	meta := sourceName
	if v.sourceAppName != "" && sourceIcon != nil {
		meta += " · " + v.sourceAppName
	} else if v.sourceAppName != "" {
		meta = v.sourceAppName + " · " + meta
	} else if v.size != "" {
		meta += " · " + v.size
	}
	if v.verificationCode != "" {
		meta = d.tr("验证码") + " · " + meta
	}
	if v.colorPreview != nil {
		meta = d.tr("颜色") + " · " + meta
	}
	if v.videoPreview != nil {
		meta = d.tr("视频") + " · " + meta
	}
	if v.archivePreview != nil {
		meta = d.tr("压缩包") + " · " + meta
	}
	if v.tablePreview != nil {
		meta = d.tr("表格") + " · " + meta
	}
	return meta
}

func (d *viewState) historyUserTags(v entry) []desktopkit.GridTag {
	var tags []desktopkit.GridTag
	for _, name := range v.tags {
		if tag := d.tagByID(name); tag != nil && tag.builtin {
			continue
		}
		tags = append(tags, desktopkit.GridTag{Label: d.tagLabel(name), Color: d.tagColor(name)})
	}
	return tags
}

func (d *viewState) handleHistoryListEvent(items []entry) {
	first, last := d.list.VisibleRange()
	if first >= 0 && last >= first {
		d.live.prefetchDetails(d, items, first, last)
		d.live.browseRange(d, first, last, len(items))
	}
	changed := false

	if d.list.Changed() {
		if ids := d.list.Selection(); len(ids) > 0 {
			changed = true
			d.selected, d.notice, d.detailOpen, d.inspector = ids[0], "", true, true
		}
	} else if id, ok := d.list.Clicked(); ok && d.layout == "grid" {
		if ids := d.list.Selection(); len(ids) == 1 {
			changed = true
			d.selected, d.notice, d.detailOpen, d.inspector = id, "", true, true
		}
	}
	if id, ok := d.list.Activated(); ok {
		changed = true
		d.selected = id
		d.useEntry()
		d.detailOpen, d.inspector = true, true
	}
	if cmd, ids, ok := d.list.MenuChosen(); ok && len(ids) > 0 {
		changed = true
		d.selected = ids[0]
		switch {
		case cmd == "copy":
			d.useEntry()
		case cmd == "pin":
			d.toggleFavorites(ids)
		case cmd == "reveal" && len(ids) == 1:
			d.revealHistoryItem(ids[0])
		case strings.HasPrefix(cmd, "send:"):
			d.sendTo(strings.TrimPrefix(cmd, "send:"))
		case strings.HasPrefix(cmd, "action:"):
			if len(ids) == 1 {
				d.runHistoryAction(ids[0], strings.TrimPrefix(cmd, "action:"))
			}
		case cmd == "delete":
			d.requestDelete(ids)
		}
	}

	d.live.loadDetail(d)

	if ids, ok := d.list.DeleteRequested(); ok && len(ids) > 0 {
		d.requestDelete(ids)
	}
	if changed {
		d.publishView()
	}
}

func (d *viewState) actionPluginLabel(pluginID string) string {
	for _, entry := range builtinPluginEntries {
		if entry.id == pluginID {
			return d.tr(entry.name)
		}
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

func (d *viewState) historyActionsFor(id, idPrefix string, placements ...string) []desktopkit.MenuEntry {
	if len(placements) == 0 {
		return nil
	}
	item, ok := d.live.items[id]
	if !ok {
		return nil
	}
	var actions []desktopkit.MenuEntry
	seen := make(map[string]bool)
	for _, action := range d.live.actions {
		if seen[action.Key] || !slices.Contains(action.Accepts, item.Kind) {
			continue
		}
		matched := false
		for _, p := range placements {
			if slices.Contains(action.Placements, p) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		seen[action.Key] = true
		actions = append(actions, desktopkit.MenuEntry{
			ID:       idPrefix + action.Key,
			Label:    d.tr(action.Title),
			Subtitle: d.actionPluginLabel(action.PluginID),
			Icon:     actionIconName(action.Icon),
			Disabled: d.live.showBusy(),
		})
	}
	return actions
}

func (d *viewState) historyItemMenu(ids []string) []desktopkit.MenuEntry {
	pinLabel := d.tr("收藏")
	if d.allFavorited(ids) {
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
		{ID: "pin", Label: pinLabel, Icon: desktopkit.IconPin, Disabled: len(ids) == 0 || d.live.showBusy()},
		{ID: "send", Label: d.tr("发送到"), Icon: desktopkit.IconSend, Disabled: sendDisabled, Children: sendChildren},
	}
	if len(ids) == 1 {
		if d.canRevealHistoryItem(ids[0]) {
			entries = append(entries, desktopkit.MenuEntry{ID: "reveal", Label: d.revealInFolderLabel(), Icon: desktopkit.IconFolder})
		}
		if directActions := d.historyActionsFor(ids[0], "action:", plugin.ActionPlacementHistoryContextMenu); len(directActions) > 0 {
			entries = append(entries, directActions...)
		}
		if actionChildren := d.historyActionsFor(ids[0], "action:", plugin.ActionPlacementHistoryItemMenu); len(actionChildren) > 0 {
			entries = append(entries, desktopkit.MenuEntry{
				ID:       "actions",
				Label:    d.tr("动作"),
				Icon:     desktopkit.IconEdit,
				Disabled: d.live.showBusy(),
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

func (d *viewState) canRevealHistoryItem(id string) bool {
	l := d.live
	item := l.items[id]
	switch item.Kind {
	case "files", "directory", "directory_reference":
		return l.config.Config.Desktop.QuickOpen.RevealOrDefault() && slices.ContainsFunc(item.Parts, func(part api.HistoryPart) bool {
			return part.Available
		})
	default:
		return false
	}
}

func (d *viewState) revealHistoryItem(id string) {
	if !d.canRevealHistoryItem(id) {
		return
	}
	l := d.live
	l.enqueue(func(ctx context.Context) func() {
		result, err := l.client.ExecuteAction(ctx, id, "host.open/reveal", api.ActionInput{})
		return func() {
			if l.ctx.Err() != nil {
				return
			}
			if effect := result.HostOpen; err == nil && effect != nil && effect.Target == quickopen.TargetReveal {
				if cuehelper.ExecuteOpenEffect(effect.Target, effect.Value) == nil {
					return
				}
			}
			opts := desktopkit.ToastOptions{ID: toastIDLiveMessage}
			switch api.ReasonOf(err) {
			case "unavailable", "not_found", "resource_expired", "source_changed":
				opts.Description = d.tr("文件内容不可用。")
			}
			d.toastError(fmt.Sprintf(d.tr("「%s」执行失败"), d.revealInFolderLabel()), opts)
		}
	})
}

func (d *viewState) historySourceName(v entry) string {
	if v.sourceBackendID != "" {
		if name := d.syncPluginName(v.sourceBackendID); name != "" {
			return name
		}
	}
	return d.sourceName(v.source)
}

func (d *viewState) historySourceLabel(v entry) string {
	if v.source == string(engineapi.OriginKindExternal) {
		return d.tr("同步渠道")
	}
	return d.tr("来源设备")
}

// sourceApplication shows the stored origin application's identity, independent
// of the source device and the clipboard content preview.
func (d *viewState) sourceApplication(k desktopkit.Kit, v entry) {
	if v.sourceAppName == "" {
		return
	}
	tooltip := v.sourceAppName
	if v.sourceAppID != "" && v.sourceAppID != v.sourceAppName {
		tooltip += "\n" + v.sourceAppID
	}
	ui.Row().Style(style.Gap(5), style.Align(style.Center), style.MinWidth(0), style.MaxWidth(180), style.Shrink(1)).
		Role(ui.RoleGroup).Label(d.tr("来源应用")).Tooltip(tooltip).Children(func() {
		if v.sourceAppIcon != nil {
			ui.Image(func() ui.ImageSource { return v.sourceAppIcon }).Fit(ui.Contain).Key("icon").Style(style.Width(16), style.Height(16), style.NoShrink(true)).Role(ui.RoleImage).Label(v.sourceAppName)
		} else {
			ui.Box().Key("icon").Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(k.Color("text-secondary"))).Role(ui.RoleImage).Label(v.sourceAppName).
				Children(func() { k.Icon(desktopkit.IconPackage, 16) })
		}
		k.Text(v.sourceAppName, desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("name").Style(style.MinWidth(0)).Style(style.Shrink(1))
	})
}

type historyDetailVersion struct {
	entry                         *entry
	selectedCount                 int
	multiKey                      string
	multiFavs                     int
	lang                          string
	content                       uint64
	detailBusy, showDetailLoading bool
}

func (d *viewState) historyDetailVersion() historyDetailVersion {
	d.viewRevision().Get()
	ids := d.list.Selection()
	v := historyDetailVersion{
		entry: d.current(), selectedCount: len(ids),
		lang:    d.currentLanguage(),
		content: d.live.contentSerial, detailBusy: d.live.detailBusy,
		showDetailLoading: d.live.showDetailLoading(),
	}
	if len(ids) > 1 {
		v.multiKey = strings.Join(ids, "\x00")
		v.multiFavs = d.multiSelectionFavCount(ids)
	}
	return v
}

func (d *viewState) detail(k desktopkit.Kit) {
	progress := desktopkit.DetailSwitchProgress(func() string { d.viewRevision().Get(); return d.selected })
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
		ui.DynamicOn(func() string { d.viewRevision().Get(); return d.selected }, func(_ string) {
			deliveryOpen := ui.NewSignal(false)
			ui.DynamicOn(d.historyDetailVersion, func(_ historyDetailVersion) { d.renderDetail(k, progress, deliveryOpen) })
		})
		d.detailDock(k, true)
	})
}

func (d *viewState) detailDock(k desktopkit.Kit, allowMulti bool) {
	type dockState struct {
		mode                 string
		id, lastTarget, lang string
		imageLabel           string
		allPinned            bool
		busy, sending        bool
		firstDevice          *device
		devices              int
	}
	ui.DynamicOn(func() dockState {
		d.viewRevision().Get()
		ids := d.list.Selection()
		if len(ids) > 1 {
			if !allowMulti {
				return dockState{}
			}
			return dockState{
				mode:      "multi",
				lang:      d.currentLanguage(),
				allPinned: d.allFavorited(ids),
				busy:      d.live.showBusy(),
			}
		}
		v := d.current()
		if v == nil {
			return dockState{}
		}
		state := dockState{
			mode: "single", id: v.id, lang: d.currentLanguage(),
			imageLabel: d.fileImageLabel(v),
			busy:       d.live.showBusy(), sending: d.live.sendCancel != nil,
			lastTarget: d.lastSendTarget, devices: len(d.devices),
		}
		if len(d.devices) != 0 {
			state.firstDevice = &d.devices[0]
		}
		return state
	}, func(state dockState) {
		switch state.mode {
		case "multi":
			d.renderMultiSelectActionDock(k, state.allPinned, state.busy)
		case "single":
			d.renderDetailActionDock(k, d.current(), state.imageLabel)
		}
	})
}

func (d *viewState) renderDetail(k desktopkit.Kit, progress *ui.Animated, deliveryOpen *ui.Signal[bool]) {
	if ids := d.list.Selection(); len(ids) > 1 {
		d.renderMultiSelectionDetail(k, ids)
		return
	}
	v := d.current()
	if v == nil {
		k.ContentUnavailable(desktopkit.ContentUnavailableProps{Title: d.tr("未选择历史"), Description: d.tr("选择一条历史以查看内容。")}, nil)
		return
	}
	border := k.Color("separator-border")
	detailStage := ui.Column().Key("detail-s1-stage").Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip))
	desktopkit.ApplyStaleDimming(detailStage, func() bool { d.viewRevision().Get(); return d.live.showForegroundLoading() })
	highlightTerms := d.historyHighlightTerms(*v)
	sourceName := d.historySourceName(*v)
	detailStage.Children(func() {
		detailScroll := k.Scroll().Key(v.id).Style(style.Grow(1)).Style(style.MinHeight(0))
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
				d.renderDeliverySection(k, v, false, deliveryOpen)
			})
		})
	})
}

func (d *viewState) renderHistoryDetailHeader(k desktopkit.Kit, v *entry, sourceName string) {
	// Main-toolbar actions own pin/delete on every platform.
	k.DetailHeader(desktopkit.DetailHeaderProps{}, func() {
		k.KindBadge(desktopkit.KindBadgeProps{Kind: v.kind, Label: d.tr(kindName(v.kind)), Variant: desktopkit.KindPill})
		ui.Row().Key("provenance").Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			if icon := d.syncPluginImage(v.sourceBackendID); icon != nil {
				ui.Image(func() ui.ImageSource { return icon }).Fit(ui.Contain).Key("source-icon").Style(style.Width(16), style.Height(16), style.NoShrink(true)).AccessHidden(true)
			}
			stamp := k.Text(sourceName+" · "+d.displayDate(v.date), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("device-time").Style(style.MinWidth(0))
			if v.sourceAppName == "" {
				stamp.Style(style.Grow(1))
			} else {
				stamp.Style(style.Shrink(0)).Style(style.MaxWidth(style.Percent(65)))
			}
			d.sourceApplication(k, *v)
		})
	})
}

func (d *viewState) renderHistoryImageFacts(k desktopkit.Kit, v *entry) {
	var facts []desktopkit.Fact
	if v.image != nil {
		w, h := imageDimensions(*v)
		facts = []desktopkit.Fact{{ID: "size", Label: d.tr("尺寸"), Value: fmt.Sprintf("%.0f × %.0f", w, h)}, {ID: "bytes", Label: d.tr("大小"), Value: v.size}}
	} else if d.live.detailBusy {
		facts = []desktopkit.Fact{{ID: "size", Label: d.tr("尺寸"), Value: "—"}, {ID: "bytes", Label: d.tr("大小"), Value: v.size}}
	}

	if len(facts) > 0 {
		k.FactList(desktopkit.FactListProps{Label: d.tr("图片信息"), Facts: facts})
	}
}

func (d *viewState) historyPreviewKind(v entry) desktopkit.PreviewKind {
	switch {
	case d.expectImagePreview(v) && (v.image != nil || d.live.detailBusy):
		return desktopkit.PreviewImage
	case v.kind == desktopkit.KindCode:
		return desktopkit.PreviewCode
	case v.kind == desktopkit.KindFile || v.kind == desktopkit.KindFolder:
		return desktopkit.PreviewFile
	default:
		return desktopkit.PreviewPlain
	}
}

func (d *viewState) renderHistoryEntryPreview(k desktopkit.Kit, v *entry, highlights []string, border style.Color, kind desktopkit.PreviewKind, drawer bool) {
	palette := detailPreviewPalette(k, drawer, true)
	switch {
	case v.verificationCode != "":
		d.renderVerificationCode(k, *v, highlights, palette)
	case v.colorPreview != nil:
		d.renderColorPreview(k, *v, *v.colorPreview, palette)
	case v.jsonPreview != nil:
		d.renderJSONPreview(k, *v, palette)
	case v.linkPreview != nil:
		card, footer := k.SubtleCardSurface(), k.DrawerInnerSurface()
		if drawer {
			card, footer = footer, k.Color("background-primary-default")
		}
		d.renderLinkPreviewCard(k, *v, highlights, card, footer, border)
	case v.videoPreview != nil:
		d.renderVideoPreview(k, *v, *v.videoPreview, palette, drawer)
	case v.archivePreview != nil:
		d.renderArchivePreview(k, *v, *v.archivePreview, palette)
	case v.tablePreview != nil:
		d.renderTablePreview(k, *v, *v.tablePreview, palette)
	default:
		d.renderHistoryPreviewFrame(k, v, highlights, kind, drawer)
	}
	if v.qrPreview != "" {
		d.renderQRPreview(k, v.qrPreview, palette)
	}
}

func (d *viewState) renderHistoryPreviewFrame(k desktopkit.Kit, v *entry, highlights []string, kind desktopkit.PreviewKind, drawer bool) {
	props := desktopkit.PreviewFrameProps{Kind: kind}
	if kind == desktopkit.PreviewImage {
		if v.kind == desktopkit.KindFile {
			props.Caption = v.text
			if props.Caption == "" {
				props.Caption = strings.TrimSpace(v.preview)
			}
		}
		if v.image != nil {
			props.BottomStart = func() {
				k.Button(d.tr("快速查看"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).OnClick(func() {
					d.quickLook = true
					d.publishView()
				})
			}
		}
	}
	k.PreviewFrame(props, func() { d.renderHistoryFrameContent(k, v, highlights, kind, drawer) })
}

func (d *viewState) renderHistoryFrameContent(k desktopkit.Kit, v *entry, highlights []string, kind desktopkit.PreviewKind, drawer bool) {
	padY, padX, textPad := float32(20), float32(24), float32(24)
	imageHeight, richHeight := float32(220), float32(240)
	if drawer {
		padY, padX, textPad = 18, 20, 18
		imageHeight, richHeight = 210, 220
	}
	message := cmp.Or(v.contentError, v.previewError)
	switch {
	case message != "" && !d.live.detailBusy:
		k.Text(d.tr(message), secondary).Style(style.Padding(padY, padX))
	case kind == desktopkit.PreviewImage:
		d.renderDetailImagePreview(k, *v, imageHeight)
	case d.live.detailBusy:
		d.renderHistoryLoadingPreview(k, *v, highlights, padY, padX, textPad)
	case v.rich != nil:
		richtext.EditorBase(v.rich, richtext.EditorOptions{Label: d.tr("富文本预览"), ReadOnly: true}).Style(style.Width(style.Fill)).Style(style.Height(richHeight))
	case v.kind == desktopkit.KindFolder:
		d.folderPreview(k, v, secondary)
	case v.kind == desktopkit.KindFile:
		d.renderHistoryPreviewFiles(k, v.text)
	default:
		historyPreviewText(k, *v, v.text, highlights, textPad)
	}
}

func (d *viewState) renderHistoryLoadingPreview(k desktopkit.Kit, v entry, highlights []string, padY, padX, textPad float32) {
	if text, ok := d.previewTextWhileLoading(v); ok {
		ui.Column().Key("loading-preview").Style(style.Width(style.Fill)).Children(func() {
			historyPreviewText(k, v, text, highlights, textPad).Key("txt")
			if d.live.showDetailLoading() && len([]rune(text)) >= 80 {
				d.renderStreamingTailSkeleton(k, textPad, v.kind == desktopkit.KindCode)
			}
		})
		return
	}
	if files := strings.TrimSpace(v.preview); v.kind == desktopkit.KindFile && files != "" {
		d.renderHistoryPreviewFiles(k, files)
		return
	}
	d.renderDetailLoadingSkeleton(k, v, padY, padX)
}

func (d *viewState) renderHistoryPreviewFiles(k desktopkit.Kit, files string) {
	for i, name := range strings.Split(files, "\n") {
		k.SettingsRow(desktopkit.SettingsRowProps{Label: name, Description: d.tr("已接收")}, nil, func() { k.Icon(desktopkit.IconFile, 18) }).Key(i)
	}
}

func historyPreviewText(k desktopkit.Kit, v entry, text string, highlights []string, padding float32) ui.Element {
	isCode := v.kind == desktopkit.KindCode
	textColor := k.Color("text-primary")
	if isCode {
		textColor = style.RGBA(235, 235, 240, 1)
	}
	return k.HighlightedText(text, highlights, desktopkit.HighlightTextProps{
		FontSize: 13, TextColor: textColor, Monospace: isCode, OnDark: isCode,
	}).Style(style.Padding(padding)).Style(style.Width(style.Fill))
}

func (d *viewState) renderHistoryDetailFacts(k desktopkit.Kit, v *entry, sourceName string, bg, border style.Color) {
	sizeVal := v.size
	if sizeVal == "" {
		sizeVal = strconv.Itoa(len([]rune(v.text)))
	}
	ui.Row().Key("facts").Style(style.Gap(8), style.Align(style.Stretch)).Children(func() {
		factCard := func(key, label, value string) {
			ui.Column().Key(key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Padding(8, 10), style.Radius(9), style.Gap(2), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).Children(func() {
				ui.Text(label).Key("k").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				ui.Text(value).Key("v").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
		}
		factCard("kind", d.tr("内容类型"), d.tr(kindName(v.kind)))
		factCard("spec", d.tr("规格"), sizeVal)
		factCard("dev", d.historySourceLabel(*v), sourceName)
	})
}

func (d *viewState) gridDetailDrawer(k desktopkit.Kit, _ []entry) {
	revision := d.viewRevision()
	ui.DynamicOn(func() string { revision.Get(); return d.selected }, func(id string) {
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
				ui.DynamicOn(d.historyDetailVersion, func(_ historyDetailVersion) { d.gridDetailDrawerContent(k, d.filtered(), deliveryOpen) })
				d.detailDock(k, false)
			})
	})
}

func (d *viewState) gridDetailDrawerContent(k desktopkit.Kit, items []entry, deliveryOpen *ui.Signal[bool]) {
	v := d.current()
	if v == nil {
		return
	}
	curIdx := slices.IndexFunc(items, func(e entry) bool { return e.id == v.id })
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
		d.selectEntry(items[next].id)
		d.notice = ""
		d.list.ScrollTo(items[next].id)
		d.live.loadDetail(d)
		d.publishView()
	}

	root := ui.Column().Key("drawer-root").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch))
	const headerH = float32(48)
	border := k.Color("separator-border")

	root.Children(func() {
		// 48-DIP integrated D1-b top bar: [App icon + Name + KindPill] ... [‹ ›] [Pin] [Del] [×].
		ui.Row().Key("drawer-bar").Style(style.Height(headerH), style.Padding(0, 12, 0, 16), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Background(k.Color("background-primary-default")), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: border, Inset: true})).Children(func() {
			ui.Box().Key("drawer-title-stage").Style(style.Grow(1), style.MinWidth(0), style.Height(28), style.Overflow(style.Clip)).DragWindow().Children(func() {
				d.renderHistoryDrawerTitle(k, "title-"+v.id, v, border)
			})

			d.renderHistoryDrawerActions(k, v, len(items), step)
		})

		d.renderHistoryDrawerBody(k, v, curIdx, len(items), border, deliveryOpen)

	})
}

func (d *viewState) renderHistoryDrawerTitle(k desktopkit.Kit, key string, item *entry, border style.Color) {
	row := ui.Row().Key(key).Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Gap(8), style.Align(style.Center))
	row.Children(func() {
		if item.sourceAppName != "" {
			if item.sourceAppIcon != nil {
				ui.Image(func() ui.ImageSource { return item.sourceAppIcon }).Fit(ui.Contain).Key("app-icon").Style(style.Width(22), style.Height(22), style.Radius(5.5), style.NoShrink(true)).Role(ui.RoleImage).Label(item.sourceAppName)
			} else {
				ui.Box().Key("app-fallback").Style(style.Width(22), style.Height(22), style.Radius(5.5), style.Background(k.Color("background-secondary-default")), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
					k.Icon(desktopkit.IconPackage, 13).Style(style.TextColor(k.Color("text-secondary")))
				})
			}
			ui.Text(item.sourceAppName).Key("app-name").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		} else {
			ui.Text(desktopkit.SingleLineText(d.entryTitle(*item))).Key("entry-title").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		}
		k.KindBadge(desktopkit.KindBadgeProps{Kind: item.kind, Label: d.tr(kindName(item.kind)), Variant: desktopkit.KindPill}).Key("kind").Style(style.Shrink(0))
	})
}

func (d *viewState) renderHistoryDrawerBody(k desktopkit.Kit, item *entry, idx, itemCount int, border style.Color, deliveryOpen *ui.Signal[bool]) {
	layer := k.Scroll().Key("drawer-scroll-" + item.id).Style(style.Grow(1)).Style(style.MinHeight(0))
	desktopkit.ApplyStaleDimming(layer, func() bool {
		d.viewRevision().Get()
		return d.live.showForegroundLoading()
	})
	drawerHighlights := d.historyHighlightTerms(*item)
	sourceName := d.historySourceName(*item)
	layer.Children(func() {
		ui.Column().Style(style.Padding(14, 18, 88)).Style(style.Gap(14)).Children(func() {
			// Source and timestamp on the left, index counter on the right.
			ui.Row().Key("sub-meta").Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
				if icon := d.syncPluginImage(item.sourceBackendID); icon != nil {
					ui.Image(func() ui.ImageSource { return icon }).Fit(ui.Contain).Key("source-icon").Style(style.Width(16), style.Height(16), style.NoShrink(true)).AccessHidden(true)
				}
				ui.Text(sourceName+" · "+d.displayDate(item.date)).Key("sub").
					Style(style.FontSize(12), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if idx >= 0 && itemCount > 0 {
					ui.Textf("%d / %d", idx+1, itemCount).Key("counter").
						Style(style.FontSize(11.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
				}
			})

			d.renderHistoryEntryPreview(k, item, drawerHighlights, border, d.historyPreviewKind(*item), true)
			d.renderHistoryDetailFacts(k, item, sourceName, k.DrawerInnerSurface(), border)
			d.detailTags(k, item)
			d.renderDeliverySection(k, item, true, deliveryOpen)
		})
	})
}

func (d *viewState) renderHistoryDrawerActions(k desktopkit.Kit, v *entry, itemCount int, step func(int)) {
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

		busy := d.live.showBusy()
		pinBtn := ui.ButtonBase().Key("drawer-pin").Style(style.Width(28), style.Height(28), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).
			Label(d.tr("切换收藏")).Tooltip(d.tr("切换收藏")).Disabled(busy)
		pinCol := k.Color("text-secondary")
		if v.pinned {
			pinCol = k.Color("status-orange-text")
		}
		pinBtn.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
		pinBtn.Children(func() { k.Icon(desktopkit.IconPin, 13).Style(style.TextColor(pinCol)) })
		pinBtn.OnClick(func() {
			d.toggleFavorites([]string{v.id})
		})

		delBtn := ui.ButtonBase().Key("drawer-del").Style(style.Width(28), style.Height(28), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).
			Label(d.tr("删除")).Tooltip(d.tr("删除"))
		delCol := k.Color("text-secondary")
		delBtn.Style(style.Hover(style.Background(k.Color("text-error-primary").Alpha(.1))))
		delBtn.Children(func() { k.Icon(desktopkit.IconDelete, 13).Style(style.TextColor(delCol)) })
		delBtn.OnClick(func() {
			d.requestEntryDelete(v.id)
		})

		closeBtn := ui.ButtonBase().Key("drawer-close").Style(style.Width(28), style.Height(28), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).
			Label(d.tr("关闭详情")).Tooltip(d.tr("关闭详情"))
		closeCol := k.Color("text-secondary")
		closeBtn.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
		closeBtn.Children(func() { k.Icon(desktopkit.IconDismiss, 14).Style(style.TextColor(closeCol)) })
		closeBtn.OnClick(func() {
			d.inspector, d.detailOpen = false, false
			d.publishView()
		})
	})
}

func (d *viewState) dockCopyFeedback(k desktopkit.Kit, id string, imageAction bool, picker *ui.Signal[bool]) func() bool {
	c := ui.Current()
	revision := d.viewRevision()
	copied := ui.NewSignal(false)
	var cancelCopyExpiry func()
	ui.Watch(func() time.Time {
		revision.Get()
		if d.dockCopiedID != id {
			return time.Time{}
		}
		return d.dockCopiedUntil
	}, func(expires, _ time.Time) {
		if cancelCopyExpiry != nil {
			cancelCopyExpiry()
			cancelCopyExpiry = nil
		}
		remaining := expires.Sub(c.Now())
		copied.Set(remaining > 0)
		if remaining > 0 {
			cancelCopyExpiry = c.After(remaining, func() { copied.Set(false) })
		}
	})
	ui.OnCleanup(func() {
		if cancelCopyExpiry != nil {
			cancelCopyExpiry()
		}
	})
	// A file restore must not light up the image button. Show the actual
	// result once, above the dock, without covering controls on narrow windows.
	if imageAction {
		ui.DynamicOn(func() string {
			revision.Get()
			if !copied.Get() || picker.Get() {
				return ""
			}
			if d.dockCopiedImage {
				return d.tr("已复制图片")
			}
			return d.tr("已复制文件")
		}, func(label string) {
			if label != "" {
				ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0),
					style.Bottom(68), style.Justify(style.Center)).PassThrough(true).Children(func() {
					k.Tag(label, desktopkit.TagProps{Color: "green"}).Role(ui.RoleStatus).Label(label)
				})
			}
		})
	}
	return func() bool {
		revision.Get()
		return copied.Get() && d.dockCopiedImage == imageAction
	}
}

func (d *viewState) renderDetailActionDock(k desktopkit.Kit, v *entry, imageLabel string) {
	if v == nil {
		return
	}
	sendBusy := d.live.sendCancel != nil
	targets := make([]desktopkit.ActionDockTarget, 0, len(d.devices))
	for _, peer := range d.devices {
		if peer.id == "local" {
			continue
		}
		linkTag := d.tr("中转待取")
		if peer.online {
			linkTag = d.tr("在线")
			for _, b := range peer.bindings {
				if b.connectionPath == "direct" {
					linkTag = "P2P"
					break
				}
			}
		}
		targets = append(targets, desktopkit.ActionDockTarget{
			ID:       peer.id,
			Name:     peer.name,
			Online:   peer.online,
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

	if acts := d.historyActionsFor(v.id, "action:", plugin.ActionPlacementHistoryActionBarMore, plugin.ActionPlacementHistoryToolbar); len(acts) > 0 {
		moreItems = append(moreItems, acts...)
		moreItems = append(moreItems, desktopkit.MenuSeparator("dock-act-sep"))
	}

	moreItems = append(moreItems,
		desktopkit.MenuEntry{ID: "tags", Label: d.tr("管理标签"), Icon: desktopkit.IconTag},
		desktopkit.MenuEntry{ID: "delete", Label: d.tr("删除"), Icon: desktopkit.IconDelete, Destructive: true},
	)

	revision := d.viewRevision()
	picker := ui.NewSignal(d.dockPickerOpen)
	ui.Watch(picker.Get, func(open, _ bool) { d.dockPickerOpen = open })
	// Keep the pressed button mounted through the metadata write.
	pinned := ui.NewMemo(func() bool {
		revision.Get()
		current := d.current()
		return current != nil && current.id == v.id && current.pinned
	})
	k.ActionDock(desktopkit.ActionDockProps{
		Floating:      true,
		CopyLabel:     copyLabel,
		CopiedLabel:   copiedLabel,
		CopyShortcut:  shortcut,
		ReadCopied:    d.dockCopyFeedback(k, v.id, imageLabel != "", picker),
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
		PinDisabled:   d.live.showBusy(),
		MoreLabel:     d.tr("更多动作"),
		MoreIcon:      desktopkit.IconMore,
		MoreItems:     moreItems,
		MoreDisabled:  d.live.showBusy(),
		ReadTransfer: func() desktopkit.ActionDockTransfer {
			revision.Get()
			return d.actionDockTransfer(v.id)
		},
		OnAction: func(res desktopkit.ActionDockResult) {
			if res.Copied && imageLabel != "" {
				d.copyFileImage(v.id)
				d.publishView()
				return
			}
			d.handleHistoryDockAction(v.id, res)
		},
	})
}

func (d *viewState) handleHistoryDockAction(id string, res desktopkit.ActionDockResult) {
	defer d.publishView()
	if (res.Copied || res.MoreCommand == "copy-file") && d.selected == id {
		d.useEntry()
	}
	if res.SendTargetID != "" {
		if res.SendTargetID != "all" {
			d.lastSendTarget = res.SendTargetID
		}
		d.sendTo(res.SendTargetID)
	}
	if res.PinToggled {
		d.togglePin()
	}
	if res.Canceled && d.live.sendCancel != nil && !d.live.sendCancelling {
		d.live.sendCancelling = true
		d.live.sendCancel()
	}
	switch {
	case strings.HasPrefix(res.MoreCommand, "action:"):
		if !d.live.busy {
			d.runHistoryAction(id, strings.TrimPrefix(res.MoreCommand, "action:"))
		}
	case res.MoreCommand == "tags":
		d.tagsOpen = true
	case res.MoreCommand == "delete":
		d.requestEntryDelete(id)
	}
}

func (d *viewState) actionDockTransfer(entryID string) desktopkit.ActionDockTransfer {
	var transfer desktopkit.ActionDockTransfer
	if d.live.sendCancel == nil || d.live.sendRetryItem != "" {
		return transfer
	}
	transfer.Active = true
	transfer.CanCancel = !d.live.sendCancelling
	transfer.CancelLabel = d.tr("取消")
	if d.live.sendCancelling {
		transfer.Label = d.tr("正在取消…")
	} else {
		transfer.Label = d.tr(historySendStageLabel(d.live.sendStage))
		if transfer.Label == "" {
			transfer.Label = d.tr("正在发送…")
		}
	}
	var totalBytes, sentBytes int64
	for _, op := range d.live.activeOps {
		if string(op.HistoryID) != entryID && op.RequestID != d.live.sendRequest {
			continue
		}
		for _, t := range op.Targets {
			if (t.State == engineapi.TargetQueued || t.State == engineapi.TargetSending) && t.Progress != nil && t.Progress.TotalBytes > 0 {
				totalBytes += t.Progress.TotalBytes
				sentBytes += t.Progress.BytesSent
			}
		}
	}
	if totalBytes > 0 {
		pct := float64(sentBytes) * 100 / float64(totalBytes)
		transfer.Percent = &pct
	}
	return transfer
}

// Send menus share the current remote-device registry, including offline peers.
func (d *viewState) sendMenuItems() []desktopkit.MenuEntry {
	items := []desktopkit.MenuEntry{{ID: "all", Label: d.tr("所有设备"), Icon: desktopkit.IconDevices, Disabled: d.live.sendCancel != nil}}
	for _, peer := range d.devices {
		if peer.id == "local" {
			continue
		}
		if len(items) == 1 {
			items = append(items, desktopkit.MenuSeparator("devices"))
		}
		items = append(items, desktopkit.MenuEntry{ID: peer.id, Label: peer.name, Disabled: d.live.sendCancel != nil})
	}
	items[0].Disabled = len(items) == 1 || (d.live.sendCancel != nil)
	return items
}

func (d *viewState) sendTo(target string) {
	if v := d.current(); v != nil {
		d.startHistorySend(v.id, target, "", engine.Operation{})
	}
}

func (d *viewState) entryImage(v entry) bitmapPreview {
	return v.bitmapPreview()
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

func (d *viewState) historyCountLabel() string {
	if count, ok := d.live.countFor(allHistoryQuery()); ok {
		return strconv.FormatUint(count, 10)
	}
	if d.live.cursor != "" {
		return fmt.Sprintf("%d+", len(d.entries))
	}
	if !d.live.loaded {
		return ""
	}

	return fmt.Sprint(len(d.entries))
}

func (d *viewState) historyHighlightTerms(v entry) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(term string) {
		t := strings.TrimSpace(term)
		if t == "" {
			return
		}
		low := strings.ToLower(t)
		if seen[low] {
			return
		}
		seen[low] = true
		out = append(out, t)
	}
	if len(v.highlights) > 0 {
		src := v.preview
		if src == "" {
			src = v.title
		}
		r := []rune(src)
		for _, span := range v.highlights {
			start, end := max(0, span.Start), min(len(r), span.End)
			if start < end {
				add(string(r[start:end]))
			}
		}
	}
	if len(out) == 0 && d.search.query != "" {
		for _, term := range searchHighlightTerms(d.search.query) {
			add(term)
		}
	}
	return out
}

func (d *viewState) startHistorySend(id, target, retryItem string, previous engine.Operation) {
	l := d.live
	if l.sendCancel != nil {
		return
	}
	var devices []string
	if target == "all" {
		for _, peer := range d.devices {
			if peer.id != "local" {
				devices = append(devices, peer.id)
			}
		}
		if len(devices) == 0 {
			return
		}
	} else {
		devices = []string{target}
	}
	request := newRequestID()
	ctx, cancel := context.WithCancel(l.ctx)
	l.sendCancel = cancel
	l.sendRequest = engineapi.RequestID(request)
	l.sendRetryItem = retryItem
	if retryItem != "" {
		if l.retryTargets == nil {
			l.retryTargets = make(map[engineapi.RequestID]historyRetry)
		}
		var sources []engineapi.OperationID
		if previous.RequestID != "" {
			sources = slices.Clone(l.retryTargets[previous.RequestID].sources)
		}
		if previous.ID != "" {
			sources = append(sources, previous.ID)
		}
		l.retryTargets[l.sendRequest] = historyRetry{
			targets: slices.Clone(previous.Targets),
			sources: sources,
		}
	}
	go func() {
		defer cancel()
		progress := func(stage string) {
			select {
			case l.results <- func() {
				if !l.sendCancelling {
					l.sendStage = stage
				}
			}:
				l.wake()
			case <-l.ctx.Done():
			}
		}
		// Await admission independently of user cancellation, so cancellation
		// cannot reach the service before it has registered this request.
		// Cancellation does not guarantee that blocking work has stopped.
		out, err := l.client.Submit(l.ctx, api.SubmitInput{RequestID: request, HistoryID: id, DeviceIDs: devices, Async: true})
		if err == nil && out.Phase == engineapi.SubmissionProcessing {
			out, err = l.client.WaitSubmission(ctx, request, progress)
		}
		if err == nil && out.OperationID != "" {
			progress("sending")
			l.markOperationsDirty()
			for {
				op, e := l.client.Operation(ctx, string(out.OperationID))
				if e != nil {
					err = e
					break
				}
				if op.Done() {
					break
				}
				select {
				case <-ctx.Done():
					err = ctx.Err()
				case <-time.After(150 * time.Millisecond):
				}
				if err != nil {
					break
				}
			}
		}
		cancelled := ctx.Err() != nil
		if cancelled {
			stop, end := context.WithTimeout(context.Background(), 3*time.Second)
			_ = l.client.CancelSubmission(stop, request)
			end()
		}
		select {
		case l.results <- func() {
			l.sendCancel = nil
			l.sendRequest = ""
			l.sendRetryItem, l.sendStage = "", ""
			l.sendCancelling = false
			l.nextRefresh = time.Time{}
			l.markOperationsDirty()
			if retry, ok := l.retryTargets[engineapi.RequestID(request)]; ok {
				// The operation feed can report the retry before the result is
				// available, including when cancellation interrupts the wait.
				if !retry.seen && out.OperationID == "" &&
					(out.Phase == engineapi.SubmissionFailed || out.Phase == engineapi.SubmissionCommitted) {
					delete(l.retryTargets, engineapi.RequestID(request))
				} else {
					retry.expiresAt = time.Now().Add(historyDeliveryRecentWindow)
					l.retryTargets[engineapi.RequestID(request)] = retry
				}
			}
			if cancelled {
				return
			}
			opts := desktopkit.ToastOptions{ID: toastIDLiveMessage}
			switch {
			case err != nil || out.SyncDisposition == engineapi.SyncFailed:
				d.toastError(d.tr("发送失败"), opts)
			case out.SyncDisposition == engineapi.SyncDisabled:
				d.toastWarning(d.tr("同步已暂停"), opts)
			case out.SyncDisposition != engineapi.SyncQueued:
				d.toastWarning(d.tr("发送失败"), opts)
			}
		}:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
}
