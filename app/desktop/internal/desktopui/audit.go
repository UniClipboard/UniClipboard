package desktopui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
)

const maxAuditDetailCacheEntries = 64

type cachedAuditDetail struct {
	detail           engine.AuditTraceDetail
	historyAvailable bool
}

type auditWorkspaceState struct {
	management             auditManagementState
	perf                   auditPerfState
	tabNav                 desktopkit.NavState
	nav                    desktopkit.NavState
	search                 string
	targetFilter           string
	timeRange              string // "24h", "7d", "30d", "all"
	traces                 []engine.AuditTraceSummary
	nextCursor             string
	availability           engine.AuditAvailability
	selectedID             string
	detail                 *engine.AuditTraceDetail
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
	showStructured         bool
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

func (a *auditWorkspaceState) cacheDetail(traceID string, detail engine.AuditTraceDetail, histAvail bool) {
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

func (d *viewState) auditTabValue() string {
	if d.audit.tabNav.Value == "" {
		if d.audit.nav.Value == "system" {
			d.audit.tabNav.Value = "system"
		} else {
			d.audit.tabNav.Value = "copy"
		}
	}
	return d.audit.tabNav.Value
}

func (d *viewState) auditNavValue() string {
	switch d.auditTabValue() {
	case "system":
		return "system"
	case "perf":
		return "perf"
	}
	if d.audit.nav.Value == "" || d.audit.nav.Value == "system" || d.audit.nav.Value == "perf" {
		d.audit.nav.Value = "all"
	}
	return d.audit.nav.Value
}

func (d *viewState) auditTimeRange() string {
	if d.audit.timeRange == "" {
		d.audit.timeRange = "7d"
	}
	return d.audit.timeRange
}

func (d *viewState) auditQuery() engine.AuditListQuery {
	q := engine.AuditListQuery{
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
		q.Impact = "received"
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
	if d.live == nil {
		return
	}
	if force {
		d.audit.dirty = true
	}
	d.live.loadAudit(d, force, "")
}

func (l *liveState) markAuditDirty() {
	if l == nil || l.auditChanged == nil {
		return
	}
	select {
	case l.auditChanged <- struct{}{}:
		l.wake()
	default:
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
	if !l.enqueue(func(ctx context.Context) func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := l.client.ListAuditTraces(reqCtx, q)
		return func() {
			if d.audit.readRevision != revision {
				return
			}
			d.audit.loading = false
			if d.auditQueryKey() != key {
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
	if !l.enqueue(func(ctx context.Context) func() {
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
			if err == nil {
				d.audit.cacheDetail(traceID, detail, histAvail)
			}
			if d.audit.detailRequestSeq == reqSeq {
				d.audit.clearDetailLoading()
			}
			if d.audit.selectedID != traceID {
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

func (d *viewState) auditWorkspace(c *ui.Context, k desktopkit.Kit) workspaceView {
	tab := d.auditTabValue()
	if d.live != nil {
		if tab == "perf" {
			d.live.loadAuditPerf(d, false)
		} else {
			d.live.loadAudit(d, false, "")
			if !d.audit.detailFailed {
				d.live.loadAuditDetail(d, d.audit.selectedID, false)
			}
		}
	}
	d.auditNavValue()
	pal := newAuditPalette(k)

	sidebar := func() {
		d.renderAuditSidebar(c.Key("audit-sidebar"), k, pal)
	}

	winW, _ := c.Size()
	narrowTB := winW > 0 && winW < 820
	compactTB := winW > 0 && winW < 1020
	if !narrowTB {
		d.audit.narrowSearchOpen = false
	}

	const controlH float32 = 30
	const controlR float32 = 8

	if tab == "perf" {
		sampleSec := d.audit.perf.data.SampleIntervalMs / 1000
		if sampleSec <= 0 {
			sampleSec = 5
		}
		subtitle := fmt.Sprintf(d.tr("%d 个进程与插件 · 采样间隔 %ds"), len(d.audit.perf.data.Plugins), sampleSec)
		if compactTB {
			subtitle = ""
		}
		return workspaceView{
			props: desktopkit.SplitViewProps{
				Title:          d.tr("性能统计"),
				Subtitle:       subtitle,
				ToolbarLabel:   d.tr("审计日志"),
				ToolbarLoading: d.auditPerfShowBusy(),
				Sidebar:        sidebar,
				Toolbar: func() {
					d.renderAuditPerfToolbar(c, k, controlH, controlR, narrowTB)
				},
			},
			body: func() {
				bodyCol := ui.Column(c.Key("audit-body")).Grow(1).MinHeight(0).MinWidth(0).Background(pal.workspaceBg)
				bodyW := bodyCol.Bounds().W
				if bodyW <= 0 {
					switch {
					case winW >= desktopkit.SidebarOverlayWidth:
						bodyW = max(winW-270, 320)
					case winW >= desktopkit.SinglePaneWidth:
						bodyW = max(winW-56, 320)
					default:
						bodyW = winW
					}
				}
				bodyCol.Children(func() {
					d.renderAuditPerfView(c.Key("audit-perf"), k, pal, bodyW)
				})
			},
			overlay: func() { d.renderAuditManagementDialogs(c.Key("audit-dialogs"), k) },
		}
	}

	title := d.tr("复制生命周期追踪")
	if tab == "system" {
		title = d.tr("系统与信任事件")
	}
	subtitle := fmt.Sprintf(d.tr("共 %d 条"), len(d.audit.traces))
	if d.audit.availability.Status == "unavailable" && d.audit.loaded {
		subtitle = d.tr("采集不可用")
	} else if d.audit.availability.Degraded || len(d.audit.availability.Gaps) > 0 {
		subtitle = d.tr("采集降级")
	}
	if compactTB {
		subtitle = ""
	}

	searchBar := func() {
		if narrowTB && !d.audit.narrowSearchOpen {
			if k.ToolbarIconButton(c.Key("audit-search-open"), desktopkit.ToolbarIconButtonProps{
				Icon:    desktopkit.IconSearch,
				Label:   d.tr("搜索审计记录"),
				Tooltip: d.tr("搜索审计记录"),
				Active:  strings.TrimSpace(d.audit.search) != "",
			}).Clicked() {
				d.audit.narrowSearchOpen = true
			}
			return
		}
		sf := k.SearchField(c.Key("search"), desktopkit.SearchFieldProps{
			Label:       d.tr("搜索审计记录"),
			Value:       &d.audit.search,
			Placeholder: d.tr("搜索 Trace ID、历史 ID、原因码…"),
		})
		sf.Element.Height(controlH).Radius(controlR).Background(pal.cardBg).Border(1, pal.cardBorder)
		sf.Input.Height(controlH - 2).FontSize(12)
		if narrowTB && d.audit.narrowSearchOpen {
			sf.Element.Grow(1).MinWidth(160)
		} else if compactTB {
			sf.Element.Width(190)
		} else {
			sf.Element.Width(240)
		}
		if sf.Escaped && narrowTB {
			d.audit.narrowSearchOpen = false
		}
	}

	toolbar := func() {
		ui.Row(c.Key("audit-tb")).Gap(6).AlignItems(ui.Center).Children(func() {
			if !narrowTB {
				d.renderAuditToolbarFilters(c, k, controlH, controlR)
			}

			if k.ToolbarIconButton(c.Key("audit-refresh"), desktopkit.ToolbarIconButtonProps{
				Icon:     desktopkit.IconRetry,
				Label:    d.tr("刷新"),
				Tooltip:  d.tr("刷新审计日志"),
				Busy:     d.audit.loading,
				Disabled: d.audit.loading,
			}).Clicked() {
				d.refreshAudit(true)
			}
			d.renderAuditManagementMenu(c.Key("audit-management"), k)
		})
	}

	body := func() {
		bodyCol := ui.Column(c.Key("audit-body")).Grow(1).MinHeight(0).MinWidth(0).Background(pal.workspaceBg)
		bodyW := bodyCol.Bounds().W
		if bodyW <= 0 {
			switch {
			case winW >= desktopkit.SidebarOverlayWidth:
				bodyW = max(winW-270, 320)
			case winW >= desktopkit.SinglePaneWidth:
				bodyW = max(winW-56, 320)
			default:
				bodyW = winW
			}
		}
		bodyCol.Children(func() {
			d.renderAuditAvailabilityBanner(c.Key("audit-avail"), k)
			d.renderAuditSplit(c.Key("audit-split"), k, pal, bodyW)
		})
	}

	return workspaceView{
		props: desktopkit.SplitViewProps{
			Title:            title,
			Subtitle:         subtitle,
			ToolbarLabel:     d.tr("审计日志"),
			ToolbarLoading:   d.audit.loading,
			Sidebar:          sidebar,
			Search:           searchBar,
			SearchTakeover:   narrowTB && d.audit.narrowSearchOpen,
			SearchCloseLabel: d.tr("收起搜索"),
			OnSearchClose: func() {
				d.audit.narrowSearchOpen = false
			},
			Toolbar: toolbar,
		},
		body:    body,
		overlay: func() { d.renderAuditManagementDialogs(c.Key("audit-dialogs"), k) },
	}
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

func (d *viewState) renderAuditToolbarFilters(c *ui.Context, k desktopkit.Kit, controlH, controlR float32) {
	devSel := k.Select(c.Key("device-filter"), desktopkit.SelectProps{
		Label:  d.tr("按涉及设备筛选"),
		Value:  &d.audit.targetFilter,
		Items:  d.auditTargetFilterItems(),
		Filter: true,
	})
	devSel.Element.Height(controlH).Radius(controlR)
	if devSel.Changed {
		d.refreshAudit(true)
	}

	curRange := d.auditTimeRange()
	timeSel := k.Select(c.Key("time-filter"), desktopkit.SelectProps{
		Label:  d.tr("时间范围"),
		Value:  &curRange,
		Filter: true,
		Items: []desktopkit.SelectItem{
			{Value: "24h", Label: d.tr("最近 24 小时")},
			{Value: "7d", Label: d.tr("最近 7 天")},
			{Value: "30d", Label: d.tr("最近 30 天")},
			{Value: "all", Label: d.tr("全部时间")},
		},
	})
	timeSel.Element.Height(controlH).Radius(controlR)
	if timeSel.Changed {
		d.audit.timeRange = curRange
		d.refreshAudit(true)
	}

	hasFilter := d.audit.search != "" || d.audit.targetFilter != "" || d.auditNavValue() != "all" || d.auditTimeRange() != "7d"
	if hasFilter && k.Button(c.Key("reset"), d.tr("重置"), desktopkit.ButtonProps{
		Variant: desktopkit.Subtle,
		Size:    desktopkit.SizeSmall,
	}).Height(controlH).Radius(controlR).Clicked() {
		d.audit.search = ""
		d.audit.targetFilter = ""
		d.audit.tabNav.Value = "copy"
		d.audit.nav.Value = "all"
		d.audit.timeRange = "7d"
		d.refreshAudit(true)
	}
}

func (d *viewState) renderAuditSidebar(c *ui.Context, k desktopkit.Kit, pal auditPalette) {
	sections := []desktopkit.SidebarNavSection{
		{
			ID:    "sec-persp",
			Title: d.tr("视图"),
			State: &d.audit.tabNav,
			Items: []desktopkit.SidebarNavItem{
				{ID: "copy", Label: d.tr("复制生命周期"), Icon: desktopkit.IconList},
				{ID: "system", Label: d.tr("系统与信任"), Icon: desktopkit.IconLock},
				{ID: "perf", Label: d.tr("性能统计"), Icon: desktopkit.IconQuickPanel},
			},
		},
	}
	if d.auditTabValue() == "copy" {
		infoTone := desktopkit.StatusInfo
		okTone := desktopkit.StatusPositive
		warnTone := desktopkit.StatusWarning
		errTone := desktopkit.StatusCritical
		sections = append(sections, desktopkit.SidebarNavSection{
			ID:    "sec-impact",
			Title: d.tr("按影响面筛选"),
			Items: []desktopkit.SidebarNavItem{
				{ID: "all", Label: d.tr("全部追踪"), Status: &infoTone},
				{ID: "synced", Label: d.tr("有传输记录"), Status: &okTone},
				{ID: "blocked", Label: d.tr("策略 / 安全拦截"), Status: &warnTone},
				{ID: "failed", Label: d.tr("发送失败"), Status: &errTone},
				{ID: "unknown", Label: d.tr("结果未知"), Status: &warnTone},
				{ID: "received", Label: d.tr("对端接收"), Status: &infoTone},
			},
		})
	}

	k.SidebarNav(c, &d.audit.nav, desktopkit.SidebarNavProps{
		Label:    d.tr("审计日志"),
		Sections: sections,
		FooterContent: func() {
			d.renderAuditSidebarFooter(c, k, pal)
		},
	}).Grow(1)

	switch {
	case d.audit.tabNav.Changed():
		switch d.audit.tabNav.Value {
		case "system":
			d.audit.nav.Value = "system"
		case "perf":
			d.audit.nav.Value = "perf"
			d.refreshAuditPerf()
		default:
			if d.audit.nav.Value == "system" || d.audit.nav.Value == "perf" || d.audit.nav.Value == "" {
				d.audit.nav.Value = "all"
			}
		}
		d.audit.returnTraceID = ""
		d.audit.detailOpen = false
		d.selectAuditTrace("")
		if d.audit.tabNav.Value != "perf" {
			d.refreshAudit(true)
		}
	case d.audit.nav.Changed():
		d.audit.returnTraceID = ""
		d.audit.detailOpen = false
		d.selectAuditTrace("")
		d.refreshAudit(true)
	}
}

func (d *viewState) renderAuditSidebarFooter(c *ui.Context, k desktopkit.Kit, pal auditPalette) {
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

	ui.Column(c.Key("foot")).Gap(7).Children(func() {
		card := ui.Column(c.Key("storage-card")).Padding(9, 10).Gap(6).Radius(9).
			Background(pal.cardBg).Border(1, pal.cardBorder)
		if !unavailable && card.Hovered() {
			card.Border(1, k.Color("border-button-hover"))
		}
		card.Children(func() {
			ui.Row(c.Key("top")).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c.Key("k"), d.tr("本机存储")).FontSize(11).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1)
				ui.Text(c.Key("v"), fmt.Sprintf("%s / %s", humanBytes(usedBytes), humanBytes(limitBytes))).
					FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			ui.Row(c.Key("bar")).Height(4).Radius(999).Background(pal.insetBg).Clip().Children(func() {
				if ratio > 0 {
					ui.Box(c.Key("fill")).Grow(ratio).Height(4).Radius(999).Background(k.Color("accent-500"))
				}
				if ratio < 1 {
					ui.Box(c.Key("rem")).Grow(1 - ratio).Height(4)
				}
			})
			ui.Row(c.Key("meta")).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c.Key("ret"), fmt.Sprintf(d.tr("保留 %d 天"), retDays)).FontSize(10.5).TextColor(k.Color("text-secondary")).Grow(1)
				ui.Text(c.Key("loc"), d.tr("仅本机 SQLite")).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine()
			})
		})
		if !unavailable && !writing && card.Clicked() {
			d.openAuditRetention(retDays)
		}

		if k.Button(c.Key("clear-btn"), d.tr("清空本地审计"), desktopkit.ButtonProps{
			Variant:  desktopkit.Subtle,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconDelete,
			Disabled: unavailable || writing,
		}).Clicked() {
			d.openAuditClear()
		}
	})
}

func (d *viewState) renderAuditAvailabilityBanner(c *ui.Context, k desktopkit.Kit) {
	av := d.audit.availability
	if d.audit.listFailed {
		d.renderAuditBannerBox(c.Key("err"), k, desktopkit.StatusCritical, d.tr("无法读取本地审计日志。请重试。"))
		return
	}
	if av.Status == "unavailable" && d.audit.loaded {
		d.renderAuditBannerBox(c.Key("unavail"), k, desktopkit.StatusWarning, d.tr("本机审计采集当前不可用，无法确认该时段内的操作记录。"))
		return
	}
	if av.Degraded || len(av.Gaps) > 0 {
		msg := d.tr("部分时段存在审计采集缺口或写入降级，受影响的操作结果可能不完整。")
		if av.DroppedCount > 0 {
			msg = fmt.Sprintf(d.tr("审计队列溢出或写入失败，已丢弃 %d 条事件。受影响的操作已标为不完整。"), av.DroppedCount)
		}
		d.renderAuditBannerBox(c.Key("gap"), k, desktopkit.StatusWarning, msg)
	}
}

func (d *viewState) renderAuditBannerBox(c *ui.Context, k desktopkit.Kit, tone desktopkit.StatusTone, msg string) {
	bg, edge, fg := deviceWarnBannerSurface(k)
	if tone == desktopkit.StatusCritical {
		bg = k.Color("status-rose-background")
		edge = k.Color("status-rose-text").Alpha(0.35)
		fg = k.Color("status-rose-text")
	}
	ui.Row(c).Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(bg).InsetShadow(0, -1, 0, 0, edge).Children(func() {
		k.Icon(c.Key("ic"), desktopkit.IconWarning, 14).TextColor(fg).Shrink(0)
		ui.Text(c.Key("txt"), msg).TextColor(fg).FontSize(12).Grow(1)
	})
}

func (d *viewState) renderAuditSplit(c *ui.Context, k desktopkit.Kit, pal auditPalette, bodyW float32) {
	// Require at least 700px of workspace width for Master-Detail split (300px list + 400px inspector);
	// narrower workspaces automatically switch to Single-Pane List <-> Detail navigation.
	if bodyW > 0 && bodyW < 700 {
		ui.Column(c.Key("single")).Grow(1).MinHeight(0).MinWidth(0).AlignItems(ui.Stretch).Clip().Children(func() {
			if !d.audit.detailOpen {
				d.renderAuditMasterList(c.Key("list"), k, pal)
				return
			}
			d.renderAuditInspectorPane(c.Key("detail"), k, pal, true, bodyW)
		})
		return
	}

	// Split proportions based on actual workspace width: 368px when >= 920px, 300px when 700..919px.
	listW := float32(368)
	if bodyW > 0 && bodyW < 920 {
		listW = 300
	}
	inspectorW := bodyW - listW
	if inspectorW < 360 {
		inspectorW = 360
	}

	ui.Row(c.Key("split")).Grow(1).MinHeight(0).MinWidth(0).AlignItems(ui.Stretch).Clip().Children(func() {
		ui.Column(c.Key("master")).Width(listW).Shrink(0).MinHeight(0).
			Background(pal.workspaceBg).InsetShadow(-1, 0, 0, 0, pal.sep).Children(func() {
			d.renderAuditMasterList(c.Key("list"), k, pal)
		})
		d.renderAuditInspectorPane(c.Key("detail"), k, pal, false, inspectorW)
	})
}

func (d *viewState) renderAuditMasterEmpty(c *ui.Context, k desktopkit.Kit, pal auditPalette) {
	msg := d.tr("暂无匹配的生命周期记录")
	hint := d.tr("请调整筛选条件。空列表只表示没有匹配的记录。")
	if d.audit.loading {
		msg = d.tr("正在加载审计记录…")
		hint = ""
	}
	ui.Column(c.Key("empty")).Padding(48, 24).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("ic-box")).Size(48, 48).Radius(14).Center().Background(pal.insetBg).Children(func() {
			k.Icon(c.Key("ic"), desktopkit.IconShield, 22).TextColor(k.Color("text-tertiary"))
		})
		ui.Text(c.Key("msg"), msg).FontSize(14).FontWeight(600).TextColor(k.Color("text-primary"))
		if hint != "" {
			ui.Text(c.Key("hint"), hint).FontSize(12).TextColor(k.Color("text-secondary"))
		}
	})
}

func (d *viewState) renderAuditMasterList(c *ui.Context, k desktopkit.Kit, pal auditPalette) {
	k.Scroll(c.Key("scroll")).Grow(1).MinHeight(0).Role(ui.RoleList).Label(d.tr("审计追踪列表")).Children(func() {
		ui.Column(c.Key("col")).Children(func() {
			if len(d.audit.traces) == 0 {
				d.renderAuditMasterEmpty(c, k, pal)
				return
			}

			// Group traces by local calendar day (今天 / 昨天 / YYYY-MM-DD)
			groups := d.groupAuditTracesByDay(d.audit.traces)
			for gi, g := range groups {
				ui.Row(c.Key(fmt.Sprintf("day-%d", gi))).Padding(6, 16).AlignItems(ui.Center).
					Background(pal.workspaceBg).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
					ui.Text(c.Key("d"), g.label).FontSize(11).FontWeight(600).TextColor(k.Color("text-secondary")).Grow(1)
					ui.Text(c.Key("n"), fmt.Sprintf(d.tr("%d 条"), len(g.items))).FontSize(11).FontWeight(500).
						FontFeatures("tnum").TextColor(k.Color("text-tertiary"))
				})
				for _, tr := range g.items {
					d.renderAuditTraceRow(c.Key("row-"+tr.TraceID), k, pal, tr, tr.TraceID == d.audit.selectedID)
				}
			}

			if d.audit.nextCursor != "" {
				ui.Row(c.Key("more-wrap")).Padding(12, 16).Justify(ui.Center).Children(func() {
					if k.Button(c.Key("more"), d.tr("加载更多"), desktopkit.ButtonProps{
						Variant:  desktopkit.Subtle,
						Size:     desktopkit.SizeSmall,
						Disabled: d.audit.loading,
					}).Clicked() && d.live != nil {
						d.live.loadAudit(d, true, d.audit.nextCursor)
					}
				})
			}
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
	if d.live == nil {
		d.audit.detail = nil
		d.audit.detailLoadedID = ""
	}
}

func (d *viewState) renderAuditInspectorPane(c *ui.Context, k desktopkit.Kit, pal auditPalette, singlePane bool, inspectorW float32) {
	stage := ui.Column(c.Key("detail-stage")).Grow(1).MinWidth(0).MinHeight(0).Background(pal.workspaceBg).Clip()
	activeKey := ""
	if d.audit.selectedID != "" && !d.audit.detailFailed && d.audit.detail != nil {
		activeKey = d.audit.detail.Trace.TraceID
	}
	switchP := desktopkit.DetailSwitchProgress(stage, "audit-detail", activeKey, c.Preferences().ReduceMotion)
	stale := d.audit.detailLoading &&
		d.audit.detail != nil &&
		d.audit.detail.Trace.TraceID != d.audit.selectedID &&
		!d.audit.detailLoadingSince.IsZero() &&
		time.Since(d.audit.detailLoadingSince) >= foregroundLoadingIndicatorDelay
	desktopkit.ApplyStaleDimming(stage, "audit-detail", stale)

	scrollKey := "detail-empty"
	if activeKey != "" {
		scrollKey = "detail-" + activeKey
	} else if d.audit.detailFailed {
		scrollKey = "detail-error"
	}
	stage.Children(func() {
		dc := c.Key(scrollKey)
		scroll := k.Scroll(dc).Role(ui.RoleRegion).Label(d.tr("追踪详情")).Grow(1).MinWidth(0).MinHeight(0).Background(pal.workspaceBg)
		if activeKey != "" {
			desktopkit.ApplyDetailFadeMotion(scroll, switchP)
		}
		scroll.Children(func() {
			ui.Column(dc.Key("col")).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				d.renderAuditInspector(dc.Key("content"), k, pal, singlePane, inspectorW)
			})
		})
	})
}
