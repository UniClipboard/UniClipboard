package desktopui

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type auditActions interface {
	Refresh(desktopmodel.AuditFilter, string, string)
	More()
	Select(string, bool)
	ApplyRange(string, string) bool
	Export(string, bool, func(string, bool))
	SaveRetention(int, func(bool))
	Clear(func(bool))
}

type auditWorkspaceState struct {
	desktopmodel.AuditPage
	actions          auditActions
	canWrite         func() bool
	canExport        bool
	management       auditManagementState
	perf             auditPerfState
	nav              desktopkit.NavState
	search           string
	searchValue      *ui.Signal[string]
	targetFilter     string
	timeRange        string // "24h", "7d", "30d", "all"
	mode             *ui.Signal[string]
	detailOpen       bool
	narrowSearchOpen bool
	collapsedStages  map[string]bool
	highlightStage   string
	highlightUntil   time.Time
}

func (d *viewState) auditNavValue() string {
	if d.audit.nav.Value == "" {
		d.audit.nav.SetValue("all")
	}
	return d.audit.nav.Value
}

func (d *viewState) auditTabValue() string {
	switch d.auditNavValue() {
	case "system":
		return "system"
	case "perf":
		return "perf"
	default:
		return "copy"
	}
}

func (d *viewState) auditTimeRange() string {
	if d.audit.timeRange == "" {
		d.audit.timeRange = "7d"
	}
	return d.audit.timeRange
}

func (d *viewState) auditFilter() desktopmodel.AuditFilter {
	return desktopmodel.AuditFilter{
		Section: d.auditNavValue(), TimeRange: d.auditTimeRange(),
		Search: d.audit.search, Target: d.audit.targetFilter,
	}
}

func (d *viewState) refreshAudit() {
	d.audit.actions.Refresh(d.auditFilter(), d.auditPerfWindow(), d.auditPerfRuntime())
	d.publishView()
}

func (d *viewState) auditWorkspace(k desktopkit.Kit) workspaceView {
	c := ui.Current()
	revision := d.updates.audit.signal()
	d.auditNavValue()
	pal := newAuditPalette(k)
	tab := func() string {
		revision.Get()
		return d.auditTabValue()
	}
	winWidth := func() float32 { return c.Size().Get().Width }
	narrow := func() bool { return winWidth() > 0 && winWidth() < 820 }
	searchTakeover := func() bool {
		revision.Get()
		return tab() != "perf" && narrow() && d.audit.narrowSearchOpen
	}
	readTitle := func() string {
		switch tab() {
		case "perf":
			return d.tr("性能统计")
		case "system":
			return d.tr("系统与信任事件")
		default:
			return d.tr("复制生命周期追踪")
		}
	}
	readSubtitle := func() string {
		if winWidth() > 0 && winWidth() < 1020 {
			return ""
		}
		if tab() == "perf" {
			data := d.audit.Performance.Data
			seconds := data.SampleIntervalMs / 1000
			if seconds <= 0 {
				seconds = 5
			}
			return fmt.Sprintf(d.tr("%d 个进程与插件 · 采样间隔 %ds"), len(data.Plugins), seconds)
		}
		av := d.audit.Availability
		if av.Status == "unavailable" && d.audit.Loaded {
			return d.tr("采集不可用")
		}
		if av.Degraded || len(av.Gaps) > 0 {
			return d.tr("采集降级")
		}
		return fmt.Sprintf(d.tr("共 %d 条"), len(d.audit.Traces))
	}
	ui.Watch(narrow, func(on, _ bool) {
		if !on && d.audit.narrowSearchOpen {
			d.audit.narrowSearchOpen = false
			d.publishView()
		}
	})

	return workspaceView{
		props: desktopkit.SplitViewProps{
			ReadTitle: readTitle, ReadSubtitle: readSubtitle,
			ToolbarLabel: d.tr("审计日志"),
			ReadToolbarLoading: func() bool {
				if tab() == "perf" {
					return d.auditPerfShowBusy()
				}
				return d.audit.Loading
			},
			Sidebar: func() { d.renderAuditSidebar(k, pal) },
			Search: func() {
				ui.Show(func() bool { return tab() != "perf" }, func() {
					d.renderAuditSearch(k, pal, narrow, searchTakeover, winWidth)
				})
			},
			ReadSearchTakeover: searchTakeover,
			SearchCloseLabel:   d.tr("收起搜索"),
			OnSearchClose: func() {
				d.audit.narrowSearchOpen = false
				d.publishView()
			},
			Toolbar: func() {
				ui.Show(func() bool { return tab() == "perf" }, func() {
					d.renderAuditPerfToolbar(k, 30, 8, narrow)
				}, func() {
					ui.Row().Key("audit-tb").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Show(func() bool { return !narrow() }, func() { d.renderAuditToolbarFilters(k, 30, 8) })
						ui.DynamicOn(func() bool {
							revision.Get()
							return d.audit.Loading
						}, func(busy bool) {
							k.ToolbarIconButton(desktopkit.ToolbarIconButtonProps{
								Icon: desktopkit.IconRetry, Label: d.tr("刷新"), Tooltip: d.tr("刷新审计日志"), Busy: busy, Disabled: busy,
							}).Key("audit-refresh").OnClick(func() { d.refreshAudit() })
						})
						d.renderAuditManagementMenu(k)
					})
				})
			},
		},
		body:    func() { d.renderAuditWorkspaceBody(k, pal, tab, winWidth) },
		overlay: func() { d.renderAuditManagementDialogs(k) },
	}
}

func (d *viewState) renderAuditWorkspaceBody(k desktopkit.Kit, pal auditPalette, tab func() string, winWidth func() float32) {
	body := ui.Column().Key("audit-body").Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Background(pal.workspaceBg))
	bodyWidth := func() float32 {
		if width := body.Size().Get().Width; width > 0 {
			return width
		}
		width := winWidth()
		chrome := k.ShellChrome()
		switch {
		case width >= desktopkit.SidebarOverlayWidth:
			return max(width-(chrome.ActivityRailWidth+chrome.SidebarWidth), 320)
		case width >= desktopkit.SinglePaneWidth:
			return max(width-chrome.ActivityRailWidth, 320)
		default:
			return width
		}
	}
	body.Children(func() {
		ui.Show(func() bool { return tab() == "perf" }, func() {
			d.renderAuditPerfViewResponsive(k, pal, bodyWidth)
		}, func() {
			d.renderAuditAvailabilityBanner(k)
			d.renderAuditSplit(k, pal, bodyWidth)
		})
	})
}

func (d *viewState) renderAuditSearch(k desktopkit.Kit, pal auditPalette, narrow, takeover func() bool, winWidth func() float32) {
	revision := d.updates.audit.signal()
	ui.Show(func() bool { return narrow() && !takeover() }, func() {
		ui.DynamicOn(func() bool {
			revision.Get()
			return strings.TrimSpace(d.audit.search) != ""
		}, func(active bool) {
			k.ToolbarIconButton(desktopkit.ToolbarIconButtonProps{
				Icon: desktopkit.IconSearch, Label: d.tr("搜索审计记录"), Tooltip: d.tr("搜索审计记录"), Active: active,
			}).Key("audit-search-open").OnClick(func() {
				d.audit.narrowSearchOpen = true
				d.publishView()
			})
		})
	}, func() {
		value := d.auditSearchValue()
		sf := k.SearchField(desktopkit.SearchFieldProps{
			Label: d.tr("搜索审计记录"), Value: value,
			Placeholder: d.tr("搜索 Trace ID、历史 ID、原因码…"),
			OnChange: func() {
				d.audit.search = value.Peek()
				d.refreshAudit()
			},
			OnEscape: func() {
				if narrow() {
					d.audit.narrowSearchOpen = false
					d.publishView()
				}
			},
		})
		sf.Element.Key("search").Style(s.Height(30), s.Radius(8), s.Background(pal.cardBg), s.BorderWidth(1), s.BorderColor(pal.cardBorder),
			s.Dynamic(func() s.Attr {
				if takeover() {
					return s.Of(s.Grow(1), s.MinWidth(160))
				}
				if winWidth() > 0 && winWidth() < 1020 {
					return s.Width(190)
				}
				return s.Width(240)
			}))
		sf.Input.Style(s.Height(28), s.FontSize(12))
		if d.audit.narrowSearchOpen {
			sf.Input.AutoFocus()
		}
	})
}

func (d *viewState) auditSearchValue() *ui.Signal[string] {
	if d.audit.searchValue == nil {
		d.audit.searchValue = ui.NewSignal(d.audit.search)
	}
	return d.audit.searchValue
}

func (d *viewState) auditTargetFilterItems() []desktopkit.SelectItem {
	items := []desktopkit.SelectItem{
		{Value: "", Label: d.tr("全部设备与渠道")},
	}
	seen := map[string]bool{"": true}
	addItem := func(id, name, prefix string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		if name == "" {
			name = id
		}
		items = append(items, desktopkit.SelectItem{Value: id, Label: prefix + name})
	}
	for _, dev := range d.devices {
		addItem(dev.id, dev.name, "")
	}
	for _, ch := range d.channels {
		addItem(ch.id, ch.name, d.tr("外部渠道 · "))
	}
	if d.audit.targetFilter != "" && !seen[d.audit.targetFilter] {
		items = append(items, desktopkit.SelectItem{Value: d.audit.targetFilter, Label: d.audit.targetFilter})
	}
	return items
}

func (d *viewState) renderAuditToolbarFilters(k desktopkit.Kit, controlH, controlR float32) {
	revision := d.updates.audit.signal()
	device := ui.NewSignal(d.audit.targetFilter)
	timeRange := ui.NewSignal(d.auditTimeRange())
	ui.Watch(device.Get, func(next, _ string) {
		if d.audit.targetFilter != next {
			d.audit.targetFilter = next
			d.refreshAudit()
		}
	})
	ui.Watch(timeRange.Get, func(next, _ string) {
		if d.auditTimeRange() != next {
			d.audit.timeRange = next
			d.refreshAudit()
		}
	})
	items := ui.NewMemoFunc(func() []desktopkit.SelectItem {
		revision.Get()
		return d.auditTargetFilterItems()
	}, func(a, b []desktopkit.SelectItem) bool { return reflect.DeepEqual(a, b) })
	ui.Dynamic(func() {
		k.Select(desktopkit.SelectProps{
			Label: d.tr("按涉及设备筛选"), Value: device, Items: items.Get(), Filter: true,
		}).Key("device-filter").Style(s.Height(controlH), s.Radius(controlR))
	})
	k.Select(desktopkit.SelectProps{
		Label: d.tr("时间范围"), Value: timeRange, Filter: true,
		Items: []desktopkit.SelectItem{
			{Value: "24h", Label: d.tr("最近 24 小时")},
			{Value: "7d", Label: d.tr("最近 7 天")},
			{Value: "30d", Label: d.tr("最近 30 天")},
			{Value: "all", Label: d.tr("全部时间")},
		},
	}).Key("time-filter").Style(s.Height(controlH), s.Radius(controlR))
	ui.Show(func() bool {
		revision.Get()
		return d.audit.search != "" || d.audit.targetFilter != "" || (d.auditTabValue() == "copy" && d.auditNavValue() != "all") || d.auditTimeRange() != "7d"
	}, func() {
		k.Button(d.tr("重置"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).
			Key("reset").Style(s.Height(controlH), s.Radius(controlR)).OnClick(func() {
			d.audit.search, d.audit.targetFilter, d.audit.timeRange = "", "", "7d"
			d.auditSearchValue().Set("")
			device.Set("")
			timeRange.Set("7d")
			if d.auditTabValue() == "copy" {
				d.audit.nav.SetValue("all")
			}
			d.refreshAudit()
		})
	})
}

func (d *viewState) renderAuditSidebar(k desktopkit.Kit, pal auditPalette) {
	infoTone := desktopkit.StatusInfo
	okTone := desktopkit.StatusPositive
	warnTone := desktopkit.StatusWarning
	errTone := desktopkit.StatusCritical
	sections := []desktopkit.SidebarNavSection{
		{
			ID:    "sec-copy",
			Title: d.tr("复制追踪"),
			Items: []desktopkit.SidebarNavItem{
				{ID: "all", Label: d.tr("全部追踪"), Status: &infoTone},
				{ID: "synced", Label: d.tr("有传输记录"), Status: &okTone},
				{ID: "blocked", Label: d.tr("策略 / 安全拦截"), Status: &warnTone},
				{ID: "failed", Label: d.tr("发送失败"), Status: &errTone},
				{ID: "unknown", Label: d.tr("结果未知"), Status: &warnTone},
				{ID: "received", Label: d.tr("对端接收"), Status: &infoTone},
			},
		},
		{
			ID:    "sec-system",
			Title: d.tr("系统与诊断"),
			Items: []desktopkit.SidebarNavItem{
				{ID: "system", Label: d.tr("系统与信任"), Icon: desktopkit.IconLock},
				{ID: "perf", Label: d.tr("性能统计"), Icon: desktopkit.IconQuickPanel},
			},
		},
	}

	k.SidebarNav(&d.audit.nav, desktopkit.SidebarNavProps{
		Label:    d.tr("审计日志"),
		Sections: sections,
		FooterContent: func() {
			type storage struct {
				loaded, unavailable, writing bool
				retentionDays                int
				diskBytes, diskLimitBytes    int64
			}
			ui.DynamicOn(func() storage {
				d.updates.audit.signal().Get()
				av := d.audit.Availability
				unavailable, writing, _ := d.auditManagementStatus()
				return storage{d.audit.Loaded, unavailable, writing, av.RetentionDays, av.DiskBytes, av.DiskLimitBytes}
			}, func(_ storage) { d.renderAuditSidebarFooter(k, pal) })
		},
		OnEvent: func() {
			if !d.audit.nav.Changed() {
				return
			}
			d.audit.detailOpen = false
			d.refreshAudit()
		},
	}).Style(s.Grow(1))
}

func (d *viewState) renderAuditSidebarFooter(k desktopkit.Kit, pal auditPalette) {
	av := d.audit.Availability
	retDays := av.RetentionDays
	if retDays <= 0 {
		retDays = 30
	}
	limitBytes := av.DiskLimitBytes
	if limitBytes <= 0 {
		limitBytes = 512 * 1024 * 1024
	}
	usedBytes := max(av.DiskBytes, 0)
	ratio := min(max(float32(usedBytes)/float32(limitBytes), 0), 1)
	if usedBytes > 0 && ratio < 0.03 {
		ratio = 0.03
	}
	unavailable, writing, _ := d.auditManagementStatus()

	ui.Column().Key("foot").Style(s.Gap(7)).Children(func() {
		card := ui.ButtonBase().Key("storage-card").Label(d.tr("审计日志保留期")).Disabled(unavailable || writing).DimDisabled(false).Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Padding(9, 10), s.Gap(6), s.Radius(9), s.Background(pal.cardBg), s.BorderWidth(1), s.BorderColor(pal.cardBorder))
		if !unavailable {
			card.Style(s.Hover(s.BorderColor(k.Color("border-button-hover"))))
		}
		card.Children(func() {
			ui.Row().Key("top").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(d.tr("本机存储")).Key("k").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(k.Color("text-primary")), s.Grow(1))
				ui.Textf("%s / %s", humanBytes(usedBytes), humanBytes(limitBytes)).Key("v").
					Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
			})
			ui.Row().Key("bar").Style(s.Height(4), s.Radius(999), s.Background(pal.insetBg), s.Overflow(s.Clip)).Children(func() {
				if ratio > 0 {
					ui.Box().Key("fill").Style(s.Grow(ratio), s.Height(4), s.Radius(999), s.Background(k.Color("accent-500")))
				}
				if ratio < 1 {
					ui.Box().Key("rem").Style(s.Grow(1-ratio), s.Height(4))
				}
			})
			ui.Row().Key("meta").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Textf(d.tr("保留 %d 天"), retDays).Key("ret").Style(s.FontSize(10.5), s.TextColor(k.Color("text-secondary")), s.Grow(1))
				ui.Text(d.tr("仅本机 SQLite")).Key("loc").Style(s.FontSize(10.5), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
			})
		})
		card.OnClick(func() { d.openAuditRetention(retDays) })

		k.Button(d.tr("清空本地审计"), desktopkit.ButtonProps{
			Variant:  desktopkit.Subtle,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconDelete,
			Disabled: unavailable || writing,
		}).Key("clear-btn").OnClick(d.openAuditClear)
	})
}

func (d *viewState) renderAuditAvailabilityBanner(k desktopkit.Kit) {
	type banner struct {
		tone desktopkit.StatusTone
		text string
	}
	ui.DynamicOn(func() banner {
		d.updates.audit.signal().Get()
		tone, text := d.auditAvailabilityBanner()
		return banner{tone, text}
	}, func(b banner) {
		if b.text != "" {
			d.renderAuditBannerBox(k, b.tone, b.text)
		}
	})
}

func (d *viewState) auditAvailabilityBanner() (desktopkit.StatusTone, string) {
	av := d.audit.Availability
	if d.audit.ListFailed {
		return desktopkit.StatusCritical, d.tr("无法读取本地审计日志。请重试。")
	}
	if av.Status == "unavailable" && d.audit.Loaded {
		return desktopkit.StatusWarning, d.tr("本机审计采集当前不可用，无法确认该时段内的操作记录。")
	}
	if av.Degraded || len(av.Gaps) > 0 {
		msg := d.tr("部分时段存在审计采集缺口或写入降级，受影响的操作结果可能不完整。")
		if av.DroppedCount > 0 {
			msg = fmt.Sprintf(d.tr("审计队列溢出或写入失败，已丢弃 %d 条事件。受影响的操作已标为不完整。"), av.DroppedCount)
		}
		return desktopkit.StatusWarning, msg
	}
	return desktopkit.StatusNeutral, ""
}

func (d *viewState) renderAuditBannerBox(k desktopkit.Kit, tone desktopkit.StatusTone, msg string) {
	bg, edge, fg := deviceWarnBannerSurface(k)
	if tone == desktopkit.StatusCritical {
		bg = k.Color("status-rose-background")
		edge = k.Color("status-rose-text").Alpha(0.35)
		fg = k.Color("status-rose-text")
	}
	ui.Row().Style(s.Padding(8, 16), s.Gap(8), s.Align(s.Center), s.Background(bg), s.Shadow(s.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: edge, Inset: true})).Children(func() {
		k.Icon(desktopkit.IconWarning, 14).Key("ic").Style(s.TextColor(fg)).Style(s.Shrink(0))
		ui.Text(msg).Key("txt").Style(s.TextColor(fg), s.FontSize(12), s.Grow(1))
	})
}

func (d *viewState) renderAuditSplit(k desktopkit.Kit, pal auditPalette, width func() float32) {
	listWidth := func() float32 {
		if w := width(); w > 0 && w < 920 {
			return 300
		}
		return 368
	}
	ui.Show(func() bool { return width() > 0 && width() < 700 }, func() {
		ui.Column().Key("single").Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
			ui.Show(func() bool {
				d.updates.audit.signal().Get()
				return d.audit.detailOpen
			}, func() {
				d.renderAuditInspectorPane(k, pal, true, width)
			}, func() {
				d.renderAuditMasterList(k, pal)
			})
		})
	}, func() {
		ui.Row().Key("split").Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
			ui.Column().Key("master").Style(s.Width(listWidth), s.NoShrink(true), s.MinHeight(0), s.Background(pal.workspaceBg),
				s.Shadow(s.BoxShadow{X: -1, Color: pal.sep, Inset: true})).Children(func() { d.renderAuditMasterList(k, pal) })
			d.renderAuditInspectorPane(k, pal, false, func() float32 { return max(width()-listWidth(), 360) })
		})
	})
}

func (d *viewState) renderAuditMasterEmpty(k desktopkit.Kit, pal auditPalette) {
	msg := d.tr("暂无匹配的生命周期记录")
	hint := d.tr("请调整筛选条件。空列表只表示没有匹配的记录。")
	if d.audit.Loading {
		msg = d.tr("正在加载审计记录…")
		hint = ""
	}
	ui.Column().Key("empty").Style(s.Padding(48, 24), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Row().Key("ic-box").Style(s.Width(48), s.Height(48), s.Radius(14), s.Align(s.Center), s.Justify(s.Center), s.Background(pal.insetBg)).Children(func() {
			k.Icon(desktopkit.IconShield, 22).Key("ic").Style(s.TextColor(k.Color("text-tertiary")))
		})
		ui.Text(msg).Key("msg").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(k.Color("text-primary")))
		if hint != "" {
			ui.Text(hint).Key("hint").Style(s.FontSize(12), s.TextColor(k.Color("text-secondary")))
		}
	})
}

func (d *viewState) renderAuditMasterList(k desktopkit.Kit, pal auditPalette) {
	revision := d.updates.audit.signal()
	k.Scroll().Key("scroll").Style(s.Grow(1), s.MinHeight(0)).Role(ui.RoleList).Label(d.tr("审计追踪列表")).Children(func() {
		ui.Column().Key("col").Children(func() {
			traces := ui.NewMemoFunc(func() []engineapi.AuditTraceSummary {
				revision.Get()
				return d.audit.Traces
			}, func(a, b []engineapi.AuditTraceSummary) bool { return reflect.DeepEqual(a, b) })
			ui.Show(func() bool { return len(traces.Get()) == 0 }, func() {
				ui.DynamicOn(func() bool {
					revision.Get()
					return d.audit.Loading
				}, func(_ bool) { d.renderAuditMasterEmpty(k, pal) })
			}, func() {
				ui.Dynamic(func() {
					for gi, g := range d.groupAuditTracesByDay(traces.Get()) {
						ui.Row().Key(fmt.Sprintf("day-%d", gi)).Style(s.Padding(6, 16), s.Align(s.Center), s.Background(pal.workspaceBg), s.Shadow(s.BoxShadow{Y: -1, Color: pal.sep, Inset: true})).Children(func() {
							ui.Text(g.label).Key("d").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(k.Color("text-secondary")), s.Grow(1))
							ui.Textf(d.tr("%d 条"), len(g.items)).Key("n").Style(s.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")))
						})
						for _, tr := range g.items {
							d.renderAuditTraceRow(k, pal, tr)
						}
					}
				})
				ui.Show(func() bool {
					revision.Get()
					return d.audit.HasMore
				}, func() {
					ui.Row().Key("more-wrap").Style(s.Padding(12, 16), s.Justify(s.Center)).Children(func() {
						k.Button(d.tr("加载更多"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).
							Key("more").Disabled(func() bool { revision.Get(); return d.audit.Loading }).OnClick(func() {
							d.audit.actions.More()
							d.publishView()
						})
					})
				})
			})
		})
	})
}

func (d *viewState) renderAuditInspectorPane(k desktopkit.Kit, pal auditPalette, singlePane bool, width func() float32) {
	revision := d.updates.audit.signal()
	stage := ui.Column().Key("detail-stage").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(pal.workspaceBg), s.Overflow(s.Clip))
	active := func() string {
		revision.Get()
		if d.audit.SelectedID != "" && !d.audit.DetailFailed && d.audit.Detail != nil {
			return d.audit.Detail.Trace.TraceID
		}
		return ""
	}
	switchProgress := desktopkit.DetailSwitchProgress(active)
	desktopkit.ApplyStaleDimming(stage, func() bool {
		revision.Get()
		return d.audit.DetailLoading && d.audit.Detail != nil && d.audit.Detail.Trace.TraceID != d.audit.SelectedID &&
			!d.audit.DetailLoadingSince.IsZero() && time.Since(d.audit.DetailLoadingSince) >= foregroundLoadingIndicatorDelay
	})
	stage.Children(func() {
		ui.DynamicOn(active, func(id string) {
			scroll := k.Scroll().Key("detail-"+id).Role(ui.RoleRegion).Label(d.tr("追踪详情")).
				Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(pal.workspaceBg))
			if id != "" {
				desktopkit.ApplyDetailFadeMotion(scroll, switchProgress)
			}
			scroll.Children(func() {
				type inspector struct {
					detail                             *engineapi.AuditTraceDetail
					returning                          string
					selected, failed, historyAvailable bool
					widthTier                          int
				}
				ui.DynamicOn(func() inspector {
					revision.Get()
					tier := 540
					switch w := width(); {
					case w > 0 && w < 420:
						tier = 419
					case w > 0 && w < 460:
						tier = 420
					case w > 0 && w < 540:
						tier = 460
					}
					return inspector{d.audit.Detail, d.audit.ReturnTraceID, d.audit.SelectedID != "", d.audit.DetailFailed, d.audit.DetailHistoryAvailable, tier}
				}, func(state inspector) {
					d.renderAuditInspector(k, pal, singlePane, float32(state.widthTier))
				})
			})
		})
	})
}
