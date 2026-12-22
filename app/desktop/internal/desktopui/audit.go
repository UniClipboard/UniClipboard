package desktopui

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

const maxAuditDetailCacheEntries = 64

type cachedAuditDetail struct {
	detail           engineapi.AuditTraceDetail
	historyAvailable bool
}

type auditWorkspaceState struct {
	ctx                    context.Context
	cancel                 context.CancelFunc
	management             auditManagementState
	perf                   auditPerfState
	nav                    desktopkit.NavState
	search                 string
	searchValue            *ui.Signal[string]
	targetFilter           string
	timeRange              string // "24h", "7d", "30d", "all"
	traces                 []engineapi.AuditTraceSummary
	nextCursor             string
	availability           engineapi.AuditAvailability
	selectedID             string
	detail                 *engineapi.AuditTraceDetail
	detailLoadedID         string
	detailHistoryAvailable bool
	detailFailed           bool
	detailCache            map[string]cachedAuditDetail
	detailCacheOrder       []string
	detailLoadingID        string
	detailLoadingSince     time.Time
	detailRequestSeq       uint64
	returnTraceID          string
	readRevision           uint64
	loading                bool
	detailLoading          bool
	loaded                 bool
	dirty                  bool
	listFailed             bool
	lastQueryKey           string
	mode                   *ui.Signal[string]
	detailOpen             bool
	narrowSearchOpen       bool
	collapsedStages        map[string]bool
	highlightStage         string
	highlightUntil         time.Time
}

func (a *auditWorkspaceState) clearDetailLoading() {
	a.detailLoading = false
	a.detailLoadingID = ""
	a.detailLoadingSince = time.Time{}
}

func (a *auditWorkspaceState) cacheDetail(traceID string, detail engineapi.AuditTraceDetail, histAvail bool) {
	if traceID == "" {
		return
	}
	if a.detailCache == nil {
		a.detailCache = make(map[string]cachedAuditDetail)
	}
	if _, exists := a.detailCache[traceID]; !exists {
		a.detailCacheOrder = append(a.detailCacheOrder, traceID)
	}
	a.detailCache[traceID] = cachedAuditDetail{
		detail:           detail,
		historyAvailable: histAvail,
	}
	for len(a.detailCacheOrder) > maxAuditDetailCacheEntries {
		evict := a.detailCacheOrder[0]
		a.detailCacheOrder = a.detailCacheOrder[1:]
		if evict != traceID && evict != a.selectedID {
			delete(a.detailCache, evict)
		}
	}
}

func (a *auditWorkspaceState) clearDetailCache() {
	a.detailCache = nil
	a.detailCacheOrder = nil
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

func (d *viewState) auditQuery() engineapi.AuditListQuery {
	q := engineapi.AuditListQuery{
		Search:   strings.TrimSpace(d.audit.search),
		TargetID: strings.TrimSpace(d.audit.targetFilter),
		Limit:    50,
	}
	now := time.Now()
	switch d.auditTimeRange() {
	case "24h":
		q.SinceMs = now.Add(-24 * time.Hour).UnixMilli()
	case "7d":
		q.SinceMs = now.Add(-7 * 24 * time.Hour).UnixMilli()
	case "30d":
		q.SinceMs = now.Add(-30 * 24 * time.Hour).UnixMilli()
	}
	switch d.auditNavValue() {
	case "blocked":
		q.Impact = "blocked"
	case "synced":
		q.Impact = "synced"
	case "failed":
		q.Impact = "failed"
	case "received":
		q.Origin = "remote"
	case "unknown":
		q.Impact = "unknown"
	case "system":
		q.Kind = "system"
	}
	return q
}

func (d *viewState) auditQueryKey() string {
	return fmt.Sprintf("%s|%s|%s|%s",
		d.auditNavValue(),
		d.auditTimeRange(),
		strings.TrimSpace(d.audit.search),
		strings.TrimSpace(d.audit.targetFilter),
	)
}

func (d *viewState) refreshAudit(force bool) {
	if force {
		d.audit.dirty = true
	}
	d.live.loadAudit(d, force, "")
	d.publishView()
}

func (d *viewState) setAuditEnabled(enabled bool) {
	if (d.audit != nil) == enabled {
		return
	}
	if enabled {
		ctx, cancel := context.WithCancel(d.live.ctx)
		d.audit = &auditWorkspaceState{ctx: ctx, cancel: cancel}
		d.audit.management.export = d.live.auditExporter
		return
	}
	if d.page == "audit" {
		d.returnToHistory()
	}
	if d.prevWorkspace == "audit" {
		d.prevWorkspace = "history"
	}
	d.audit.cancel()
	d.audit = nil
	d.live.scheduleWake(d)
}

// A queued read or write belongs to exactly one workspace, even across rapid off/on changes.
func (d *viewState) enqueueAudit(job func(context.Context) func()) bool {
	session := d.audit.ctx
	return d.live.enqueue(func(ctx context.Context) func() {
		if session.Err() != nil {
			return func() {}
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		detach := context.AfterFunc(session, cancel)
		defer detach()
		apply := job(ctx)
		return func() {
			if session.Err() == nil {
				apply()
			}
		}
	})
}

func (l *liveState) markAuditDirty() {
	if !l.auditChanged.Swap(true) {
		l.wake()
	}
}

func (l *liveState) loadAudit(d *viewState, force bool, cursor string) {
	if l == nil || d.audit.loading {
		return
	}
	key := d.auditQueryKey()
	if !force && cursor == "" && d.audit.loaded && !d.audit.dirty && key == d.audit.lastQueryKey {
		return
	}
	q := d.auditQuery()
	q.Cursor = cursor
	d.audit.loading = true
	d.audit.dirty = false
	d.audit.lastQueryKey = key
	appendPage := cursor != ""
	revision := d.audit.readRevision
	if !d.enqueueAudit(func(ctx context.Context) func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := l.client.ListAuditTraces(reqCtx, q)
		return func() {
			if d.audit.readRevision != revision {
				return
			}
			d.audit.loading = false
			if d.auditQueryKey() != key {
				if d.page == "audit" && d.auditTabValue() != "perf" {
					l.loadAudit(d, false, "")
				}
				return
			}
			d.audit.loaded = true
			d.audit.listFailed = err != nil
			if err != nil {
				return
			}
			d.audit.availability = res.Availability
			d.audit.nextCursor = res.NextCursor
			if appendPage {
				d.audit.traces = append(d.audit.traces, res.Traces...)
			} else {
				d.audit.traces = res.Traces
				d.audit.clearDetailCache()
			}
			if d.audit.selectedID != "" && d.audit.returnTraceID == "" {
				found := false
				for _, tr := range d.audit.traces {
					if tr.TraceID == d.audit.selectedID {
						found = true
						break
					}
				}
				if !found {
					d.selectAuditTrace("")
				}
			}
			if d.audit.selectedID == "" && len(d.audit.traces) > 0 {
				d.audit.selectedID = d.audit.traces[0].TraceID
			}
			if d.audit.selectedID != "" {
				l.loadAuditDetail(d, d.audit.selectedID, true)
			}
		}
	}) {
		d.audit.loading = false
		d.audit.dirty = true
	}
}

func (l *liveState) loadAuditDetail(d *viewState, traceID string, force bool) {
	if l == nil || traceID == "" {
		return
	}
	if d.audit.detailLoading && d.audit.detailLoadingID == traceID && !force {
		return
	}
	if !force && d.audit.detailLoadedID == traceID && d.audit.detail != nil {
		return
	}
	d.audit.detailRequestSeq++
	reqSeq := d.audit.detailRequestSeq
	d.audit.detailLoading = true
	d.audit.detailLoadingID = traceID
	if d.audit.detail == nil || d.audit.detail.Trace.TraceID != traceID {
		d.audit.detailLoadingSince = time.Now()
		l.scheduleWake(d)
	} else {
		d.audit.detailLoadingSince = time.Time{}
	}
	revision := d.audit.readRevision
	if !d.enqueueAudit(func(ctx context.Context) func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		detail, err := l.client.GetAuditTrace(reqCtx, traceID)
		histAvail := false
		if err == nil && detail.Trace.HistoryID != "" {
			if _, herr := l.client.GetHistory(reqCtx, detail.Trace.HistoryID); herr == nil {
				histAvail = true
			}
		}
		return func() {
			if d.audit.readRevision != revision {
				return
			}
			current := d.audit.detailRequestSeq == reqSeq
			if err == nil && (current || d.audit.selectedID != traceID) {
				d.audit.cacheDetail(traceID, detail, histAvail)
			}
			if current {
				d.audit.clearDetailLoading()
			}
			if !current || d.audit.selectedID != traceID {
				return
			}
			if err != nil {
				d.audit.detail = nil
				d.audit.detailLoadedID = ""
				d.audit.detailFailed = true
				return
			}
			d.audit.detailFailed = false
			d.audit.detail = &detail
			d.audit.detailLoadedID = traceID
			d.audit.detailHistoryAvailable = histAvail
		}
	}) {
		if d.audit.detailRequestSeq == reqSeq {
			d.audit.clearDetailLoading()
		}
	}
}

func (d *viewState) auditWorkspace(k desktopkit.Kit) workspaceView {
	c := ui.Current()
	revision := d.viewRevision()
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
			data := d.audit.perf.data
			seconds := data.SampleIntervalMs / 1000
			if seconds <= 0 {
				seconds = 5
			}
			return fmt.Sprintf(d.tr("%d 个进程与插件 · 采样间隔 %ds"), len(data.Plugins), seconds)
		}
		av := d.audit.availability
		if av.Status == "unavailable" && d.audit.loaded {
			return d.tr("采集不可用")
		}
		if av.Degraded || len(av.Gaps) > 0 {
			return d.tr("采集降级")
		}
		return fmt.Sprintf(d.tr("共 %d 条"), len(d.audit.traces))
	}
	d.watchAuditWorkspace(revision)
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
				return d.audit.loading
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
							return d.audit.loading
						}, func(busy bool) {
							k.ToolbarIconButton(desktopkit.ToolbarIconButtonProps{
								Icon: desktopkit.IconRetry, Label: d.tr("刷新"), Tooltip: d.tr("刷新审计日志"), Busy: busy, Disabled: busy,
							}).Key("audit-refresh").OnClick(func() { d.refreshAudit(true) })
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

func (d *viewState) watchAuditWorkspace(revision *ui.Signal[uint64]) {
	if d.live != nil && d.live.ctx.Err() == nil {
		ui.Watch(revision.Get, func(_, _ uint64) {
			if d.audit == nil {
				return
			}
			before := [3]bool{d.audit.loading, d.audit.detailLoading, d.audit.perf.loading}
			if d.auditTabValue() == "perf" {
				d.live.loadAuditPerf(d, false)
			} else {
				d.live.loadAudit(d, false, "")
				if !d.audit.detailFailed {
					d.live.loadAuditDetail(d, d.audit.selectedID, false)
				}
			}
			after := [3]bool{d.audit.loading, d.audit.detailLoading, d.audit.perf.loading}
			if before != after {
				d.publishView()
			}
		})
	}
}

func (d *viewState) renderAuditWorkspaceBody(k desktopkit.Kit, pal auditPalette, tab func() string, winWidth func() float32) {
	c := ui.Current()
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
			d.scheduleAuditPerfUpdates(c)
			d.renderAuditPerfViewResponsive(k, pal, bodyWidth)
		}, func() {
			d.renderAuditAvailabilityBanner(k)
			d.renderAuditSplit(k, pal, bodyWidth)
		})
	})
}

func (d *viewState) renderAuditSearch(k desktopkit.Kit, pal auditPalette, narrow, takeover func() bool, winWidth func() float32) {
	revision := d.viewRevision()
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
				d.refreshAudit(true)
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
	revision := d.viewRevision()
	device := ui.NewSignal(d.audit.targetFilter)
	timeRange := ui.NewSignal(d.auditTimeRange())
	ui.Watch(device.Get, func(next, _ string) {
		if d.audit.targetFilter != next {
			d.audit.targetFilter = next
			d.refreshAudit(true)
		}
	})
	ui.Watch(timeRange.Get, func(next, _ string) {
		if d.auditTimeRange() != next {
			d.audit.timeRange = next
			d.refreshAudit(true)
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
			d.refreshAudit(true)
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
				d.viewRevision().Get()
				av := d.audit.availability
				unavailable, writing, _ := d.auditManagementStatus()
				return storage{d.audit.loaded, unavailable, writing, av.RetentionDays, av.DiskBytes, av.DiskLimitBytes}
			}, func(_ storage) { d.renderAuditSidebarFooter(k, pal) })
		},
		OnEvent: func() {
			if !d.audit.nav.Changed() {
				return
			}
			d.audit.returnTraceID = ""
			d.audit.detailOpen = false
			d.selectAuditTrace("")
			if d.auditNavValue() == "perf" {
				d.refreshAuditPerf()
			} else {
				d.refreshAudit(true)
			}
		},
	}).Style(s.Grow(1))
}

func (d *viewState) renderAuditSidebarFooter(k desktopkit.Kit, pal auditPalette) {
	av := d.audit.availability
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
		d.viewRevision().Get()
		tone, text := d.auditAvailabilityBanner()
		return banner{tone, text}
	}, func(b banner) {
		if b.text != "" {
			d.renderAuditBannerBox(k, b.tone, b.text)
		}
	})
}

func (d *viewState) auditAvailabilityBanner() (desktopkit.StatusTone, string) {
	av := d.audit.availability
	if d.audit.listFailed {
		return desktopkit.StatusCritical, d.tr("无法读取本地审计日志。请重试。")
	}
	if av.Status == "unavailable" && d.audit.loaded {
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
				d.viewRevision().Get()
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
	if d.audit.loading {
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
	revision := d.viewRevision()
	k.Scroll().Key("scroll").Style(s.Grow(1), s.MinHeight(0)).Role(ui.RoleList).Label(d.tr("审计追踪列表")).Children(func() {
		ui.Column().Key("col").Children(func() {
			traces := ui.NewMemoFunc(func() []engineapi.AuditTraceSummary {
				revision.Get()
				return d.audit.traces
			}, func(a, b []engineapi.AuditTraceSummary) bool { return reflect.DeepEqual(a, b) })
			ui.Show(func() bool { return len(traces.Get()) == 0 }, func() {
				ui.DynamicOn(func() bool {
					revision.Get()
					return d.audit.loading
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
					return d.audit.nextCursor != ""
				}, func() {
					ui.Row().Key("more-wrap").Style(s.Padding(12, 16), s.Justify(s.Center)).Children(func() {
						k.Button(d.tr("加载更多"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).
							Key("more").Disabled(func() bool { revision.Get(); return d.audit.loading }).OnClick(func() {
							d.live.loadAudit(d, true, d.audit.nextCursor)
							d.publishView()
						})
					})
				})
			})
		})
	})
}

func (d *viewState) selectAuditTrace(traceID string) {
	if d.audit.selectedID == traceID {
		return
	}
	d.audit.selectedID = traceID
	d.audit.detailFailed = false
	if traceID == "" {
		d.audit.detail = nil
		d.audit.detailLoadedID = ""
		d.audit.clearDetailLoading()
		return
	}
	if cached, ok := d.audit.detailCache[traceID]; ok {
		det := cached.detail
		d.audit.detail = &det
		d.audit.detailHistoryAvailable = cached.historyAvailable
		d.audit.clearDetailLoading()
		if det.Trace.Stages.Sync == "pending" || det.Trace.Stages.Sync == "in_flight" {
			d.audit.detailLoadedID = ""
		} else {
			d.audit.detailLoadedID = traceID
		}
		return
	}
}

func (d *viewState) renderAuditInspectorPane(k desktopkit.Kit, pal auditPalette, singlePane bool, width func() float32) {
	revision := d.viewRevision()
	stage := ui.Column().Key("detail-stage").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(pal.workspaceBg), s.Overflow(s.Clip))
	active := func() string {
		revision.Get()
		if d.audit.selectedID != "" && !d.audit.detailFailed && d.audit.detail != nil {
			return d.audit.detail.Trace.TraceID
		}
		return ""
	}
	switchProgress := desktopkit.DetailSwitchProgress(active)
	desktopkit.ApplyStaleDimming(stage, func() bool {
		revision.Get()
		return d.audit.detailLoading && d.audit.detail != nil && d.audit.detail.Trace.TraceID != d.audit.selectedID &&
			!d.audit.detailLoadingSince.IsZero() && time.Since(d.audit.detailLoadingSince) >= foregroundLoadingIndicatorDelay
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
					return inspector{d.audit.detail, d.audit.returnTraceID, d.audit.selectedID != "", d.audit.detailFailed, d.audit.detailHistoryAvailable, tier}
				}, func(state inspector) {
					d.renderAuditInspector(k, pal, singlePane, float32(state.widthTier))
				})
			})
		})
	})
}
