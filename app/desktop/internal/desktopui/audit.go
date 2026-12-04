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

type auditWorkspaceState struct {
	management             auditManagementState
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
	detailError            string
	returnTraceID          string
	readRevision           uint64
	loading                bool
	detailLoading          bool
	loaded                 bool
	dirty                  bool
	errMsg                 string
	lastQueryKey           string
	showStructured         bool
	detailOpen             bool
	collapsedStages        map[string]bool
}

func (d *viewState) auditNavValue() string {
	if d.audit.nav.Value == "" {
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
			if err != nil {
				d.audit.errMsg = err.Error()
				return
			}
			d.audit.errMsg = ""
			d.audit.availability = res.Availability
			d.audit.nextCursor = res.NextCursor
			if appendPage {
				d.audit.traces = append(d.audit.traces, res.Traces...)
			} else {
				d.audit.traces = res.Traces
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
	if l == nil || traceID == "" || d.audit.detailLoading {
		return
	}
	if !force && d.audit.detailLoadedID == traceID && d.audit.detail != nil {
		return
	}
	d.audit.detailLoading = true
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
			d.audit.detailLoading = false
			if d.audit.selectedID != traceID {
				return
			}
			if err != nil {
				d.audit.detail = nil
				d.audit.detailError = d.tr("追踪详情不可用。")
				return
			}
			d.audit.detailError = ""
			d.audit.detail = &detail
			d.audit.detailLoadedID = traceID
			d.audit.detailHistoryAvailable = histAvail
		}
	}) {
		d.audit.detailLoading = false
	}
}

func auditCaption(c *ui.Context, k desktopkit.Kit, text string) ui.Element {
	return ui.Text(c, text).FontSize(11.5).TextColor(k.Color("text-secondary"))
}

func (d *viewState) auditWorkspace(c *ui.Context, k desktopkit.Kit) workspaceView {
	if d.live != nil {
		d.live.loadAudit(d, false, "")
		if d.audit.detailError == "" {
			d.live.loadAuditDetail(d, d.audit.selectedID, false)
		}
	}
	d.auditNavValue()

	sidebar := func() {
		items := []desktopkit.SidebarNavItem{
			{ID: "all", Label: d.tr("全部追踪"), Icon: desktopkit.IconList},
			{ID: "blocked", Label: d.tr("策略拦截"), Icon: desktopkit.IconShield},
			{ID: "synced", Label: d.tr("已同步"), Icon: desktopkit.IconSend},
			{ID: "failed", Label: d.tr("发送失败"), Icon: desktopkit.IconWarning},
			{ID: "unknown", Label: d.tr("状态未知"), Icon: desktopkit.IconUnknown},
			{ID: "received", Label: d.tr("对端接收"), Icon: desktopkit.IconDownload},
			{ID: "system", Label: d.tr("系统事件"), Icon: desktopkit.IconSettings},
		}
		ui.Column(c.Key("audit-nav-wrap")).Grow(1).Gap(12).Children(func() {
			k.SidebarNav(c.Key("audit-nav"), &d.audit.nav, desktopkit.SidebarNavProps{
				Label: d.tr("审计视图"),
				Sections: []desktopkit.SidebarNavSection{
					{ID: "views", Title: d.tr("追踪视图"), Items: items},
				},
			}).Grow(1)
			ui.Column(c.Key("audit-nav-foot")).Padding(8, 12).Gap(4).Children(func() {
				retDays := d.audit.availability.RetentionDays
				if retDays <= 0 {
					retDays = 30
				}
				auditCaption(c.Key("audit-foot-1"), k, d.tr("仅保留在本机，不同步或上报"))
				auditCaption(c.Key("audit-foot-2"), k, fmt.Sprintf(d.tr("保留 %d 天"), retDays))
			})
		})
	}

	toolbar := func() {
		ui.Row(c.Key("audit-tb")).Gap(6).AlignItems(ui.Center).Children(func() {
			if k.ToolbarQuietButton(c.Key("audit-structured"), d.tr("结构化字段"), desktopkit.ToolbarQuietButtonProps{
				Icon:   desktopkit.IconCode,
				Active: d.audit.showStructured,
			}).Clicked() {
				d.audit.showStructured = !d.audit.showStructured
			}
			if k.ToolbarQuietButton(c.Key("audit-refresh"), d.tr("刷新"), desktopkit.ToolbarQuietButtonProps{
				Icon:     desktopkit.IconRetry,
				Busy:     d.audit.loading,
				Disabled: d.audit.loading,
			}).Clicked() {
				d.refreshAudit(true)
			}
			d.renderAuditManagementMenu(c.Key("audit-management"), k)
		})
	}

	body := func() {
		ui.Column(c.Key("audit-body")).Grow(1).MinHeight(0).Children(func() {
			d.renderAuditFilterBar(c.Key("audit-filters"), k)
			d.renderAuditAvailabilityBanner(c.Key("audit-avail"), k)
			k.MasterDetail(c.Key("audit-md"), desktopkit.MasterDetailProps{
				DetailKey:   d.audit.selectedID,
				DetailLabel: d.tr("追踪详情"),
				DetailOpen:  &d.audit.detailOpen,
				BackLabel:   d.tr("返回列表"),
			}, func() {
				d.renderAuditMasterList(c.Key("audit-list"), k)
			}, func() {
				d.renderAuditInspector(c.Key("audit-detail"), k)
			}).Grow(1)
		})
	}

	return workspaceView{
		props: desktopkit.SplitViewProps{
			Title:   d.tr("审计日志"),
			Sidebar: sidebar,
			Toolbar: toolbar,
		},
		body:    body,
		overlay: func() { d.renderAuditManagementDialogs(c.Key("audit-dialogs"), k) },
	}
}

func (d *viewState) renderAuditFilterBar(c *ui.Context, k desktopkit.Kit) {
	ui.Row(c).Padding(10, 16).Gap(8).AlignItems(ui.Center).Background(k.WorkspaceSurface()).InsetShadow(0, -1, 0, 0, k.Color("separator-border")).Children(func() {
		sf := k.SearchField(c.Key("search"), desktopkit.SearchFieldProps{
			Label:       d.tr("搜索审计记录"),
			Value:       &d.audit.search,
			Placeholder: d.tr("搜索追踪 ID、历史 ID、目标或原因码…"),
		})
		sf.Element.Grow(1).MinWidth(160)

		ranges := []struct {
			id    string
			label string
		}{
			{"24h", d.tr("24 小时")},
			{"7d", d.tr("7 天")},
			{"30d", d.tr("30 天")},
			{"all", d.tr("全部")},
		}
		cur := d.auditTimeRange()
		ui.Row(c.Key("time-seg")).Gap(4).Children(func() {
			for _, r := range ranges {
				variant := desktopkit.Subtle
				if cur == r.id {
					variant = desktopkit.Primary
				}
				if k.Button(c.Key("tr-"+r.id), r.label, desktopkit.ButtonProps{
					Variant: variant,
					Size:    desktopkit.SizeSmall,
				}).Clicked() {
					d.audit.timeRange = r.id
					d.refreshAudit(true)
				}
			}
		})

		if d.audit.search != "" || d.audit.targetFilter != "" || d.auditNavValue() != "all" || d.auditTimeRange() != "7d" {
			if k.Button(c.Key("reset"), d.tr("重置"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle,
				Size:    desktopkit.SizeSmall,
			}).Clicked() {
				d.audit.search = ""
				d.audit.targetFilter = ""
				d.audit.nav.Value = "all"
				d.audit.timeRange = "7d"
				d.refreshAudit(true)
			}
		}
	})
}

func (d *viewState) renderAuditAvailabilityBanner(c *ui.Context, k desktopkit.Kit) {
	av := d.audit.availability
	if d.audit.errMsg != "" {
		d.renderAuditBannerBox(c.Key("err"), k, desktopkit.StatusCritical, d.tr("无法读取本地审计日志：")+d.audit.errMsg)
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
	ui.Row(c).Padding(8, 14).Gap(8).AlignItems(ui.Center).Background(bg).InsetShadow(0, -1, 0, 0, edge).Children(func() {
		k.Icon(c.Key("ic"), desktopkit.IconWarning, 14).TextColor(fg)
		ui.Text(c.Key("txt"), msg).TextColor(fg).FontSize(12).Grow(1)
	})
}

func (d *viewState) renderAuditMasterList(c *ui.Context, k desktopkit.Kit) {
	k.Scroll(c.Key("scroll")).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c.Key("col")).Padding(8).Gap(6).Children(func() {
			if len(d.audit.traces) == 0 {
				msg := d.tr("当前筛选条件下未找到匹配的审计记录。")
				if d.audit.loading {
					msg = d.tr("正在加载审计记录…")
				}
				ui.Column(c.Key("empty")).Padding(24, 12).Gap(6).AlignItems(ui.Center).Children(func() {
					k.Icon(c.Key("ic"), desktopkit.IconShield, 24).TextColor(k.Color("text-tertiary"))
					ui.Text(c.Key("msg"), msg).TextColor(k.Color("text-secondary")).FontSize(12.5)
					if !d.audit.loading {
						auditCaption(c.Key("hint"), k, d.tr("空列表仅表示未找到匹配记录，不代表不存在未落盘的操作。"))
					}
				})
				return
			}

			for _, tr := range d.audit.traces {
				selected := tr.TraceID == d.audit.selectedID
				d.renderAuditTraceRow(c.Key("row-"+tr.TraceID), k, tr, selected)
			}

			if d.audit.nextCursor != "" {
				if k.Button(c.Key("more"), d.tr("加载更多"), desktopkit.ButtonProps{
					Variant:  desktopkit.Subtle,
					Size:     desktopkit.SizeSmall,
					Disabled: d.audit.loading,
				}).Clicked() {
					if d.live != nil {
						d.live.loadAudit(d, true, d.audit.nextCursor)
					}
				}
			}
		})
	})
}

func (d *viewState) renderAuditTraceRow(c *ui.Context, k desktopkit.Kit, tr engine.AuditTraceSummary, selected bool) {
	bg := k.CardSurface()
	edge := deviceCardBorder(k)
	if selected {
		bg, edge = deviceAccentSurface(k)
	}
	btn := ui.Column(c).
		Role(ui.RoleOption).
		Label(d.auditTraceTitle(tr)).
		Padding(10, 10).
		Gap(5).
		Background(bg).
		Radius(8).
		Border(1, edge).
		Children(func() {
			ui.Row(c.Key("top")).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("title"), d.auditTraceTitle(tr)).FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1).MinWidth(0)
				ui.Text(c.Key("time"), formatAuditShortTime(tr.UpdatedMs)).FontSize(11).TextColor(k.Color("text-tertiary"))
			})
			ui.Row(c.Key("mid")).Gap(6).AlignItems(ui.Center).Children(func() {
				d.renderImpactBadge(c.Key("impact"), k, tr.Impact, tr.PrimaryReason)
				if tr.Incomplete {
					d.renderSmallChip(c.Key("inc"), k, d.tr("记录不完整"), desktopkit.StatusWarning)
				}
			})
			if tr.Kind != "system" {
				ui.Row(c.Key("stages")).Gap(4).AlignItems(ui.Center).Children(func() {
					d.renderStageDot(c.Key("s1"), k, tr.Stages.Capture)
					d.renderStageDot(c.Key("s2"), k, tr.Stages.Processing)
					d.renderStageDot(c.Key("s3"), k, tr.Stages.Commit)
					d.renderStageDot(c.Key("s4"), k, tr.Stages.Sync)
					d.renderStageDot(c.Key("s5"), k, tr.Stages.Use)
					d.renderStageDot(c.Key("s6"), k, tr.Stages.End)
					ui.Box(c.Key("sp")).Grow(1)
					if tr.HistoryID != "" {
						auditCaption(c.Key("hid"), k, "#"+shortID(tr.HistoryID))
					}
				})
			}
		})
	if btn.Clicked() {
		d.audit.returnTraceID = ""
		d.selectAuditTrace(tr.TraceID)
		d.audit.detailOpen = true
		if d.live != nil {
			d.live.loadAuditDetail(d, tr.TraceID, false)
		}
	}
}

func (d *viewState) selectAuditTrace(traceID string) {
	if d.audit.selectedID == traceID {
		return
	}
	d.audit.selectedID = traceID
	d.audit.detail = nil
	d.audit.detailLoadedID = ""
	d.audit.detailError = ""
}

func (d *viewState) renderAuditInspector(c *ui.Context, k desktopkit.Kit) {
	if d.audit.selectedID == "" {
		ui.Column(c.Key("none")).Padding(32, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			k.Icon(c.Key("ic"), desktopkit.IconShield, 28).TextColor(k.Color("text-tertiary"))
			ui.Text(c.Key("t"), d.tr("选择左侧一条追踪记录以查看本机核验的生命周期证据")).TextColor(k.Color("text-secondary")).FontSize(13)
		})
		return
	}
	if d.audit.returnTraceID != "" {
		if k.Button(c.Key("return-trace"), d.tr("返回原追踪"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Icon: desktopkit.IconBack, Size: desktopkit.SizeSmall}).Clicked() {
			d.selectAuditTrace(d.audit.returnTraceID)
			d.audit.returnTraceID = ""
			return
		}
	}
	if d.audit.detail == nil || d.audit.detail.Trace.TraceID != d.audit.selectedID {
		ui.Column(c.Key("loading")).Padding(32, 16).AlignItems(ui.Center).Children(func() {
			label := d.audit.detailError
			if label == "" {
				label = d.tr("正在加载追踪详情…")
			}
			ui.Text(c.Key("t"), label).TextColor(k.Color("text-secondary")).FontSize(13)
		})
		return
	}

	det := d.audit.detail
	tr := det.Trace

	// Header card
	ui.Column(c.Key("head")).Padding(16).Gap(10).Background(k.CardSurface()).Radius(10).Border(1, deviceCardBorder(k)).Children(func() {
		ui.Row(c.Key("hrow")).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key("htitle")).Gap(3).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c.Key("t"), d.auditTraceTitle(tr)).FontSize(15).FontWeight(600).TextColor(k.Color("text-primary"))
				auditCaption(c.Key("sub"), k, fmt.Sprintf("Trace %s · %s · %s", tr.TraceID, d.auditOriginLabel(tr.Origin), formatAuditFullTime(tr.CreatedMs)))
			})
			d.renderImpactBadge(c.Key("impact"), k, tr.Impact, tr.PrimaryReason)
		})

		if tr.Incomplete {
			d.renderAuditBannerBox(c.Key("inc-warn"), k, desktopkit.StatusWarning,
				fmt.Sprintf(d.tr("审计记录不完整（%s）：受影响阶段的最终结果未知。"), d.auditReasonLabel(tr.IncompleteReason)))
		}
		d.renderAuditLineage(c.Key("lineage"), k, det)

		// Recovery action row (reuse existing history send path)
		if tr.HistoryID != "" {
			ui.Row(c.Key("actions")).Gap(8).AlignItems(ui.Center).Children(func() {
				if d.audit.detailHistoryAvailable {
					if k.Button(c.Key("resend"), d.tr("重新发送此历史条目"), desktopkit.ButtonProps{
						Variant: desktopkit.Primary,
						Size:    desktopkit.SizeSmall,
						Icon:    desktopkit.IconSend,
					}).Clicked() {
						d.startHistorySend(tr.HistoryID, "all", "", engine.Operation{})
					}
					auditCaption(c.Key("hnote"), k, d.tr("将通过现有发送路径向已连接设备追加一次新的发送尝试"))
				} else {
					k.Button(c.Key("resend-disabled"), d.tr("重新发送不可用"), desktopkit.ButtonProps{
						Variant:  desktopkit.Subtle,
						Size:     desktopkit.SizeSmall,
						Disabled: true,
					})
					auditCaption(c.Key("hgone"), k, d.tr("原始历史条目不可用。"))
				}
			})
		}
	})

	if tr.Kind == "system" {
		ui.Column(c.Key("system-events")).Gap(6).Children(func() {
			for _, st := range det.Steps {
				d.renderAuditStepRow(c.Key(fmt.Sprintf("step-%d", st.Seq)), k, st)
			}
		})
		if d.audit.showStructured {
			d.renderAuditStructuredFields(c.Key("structured"), k, tr)
		}
		return
	}

	// 6-stage lifecycle timeline
	stages := []struct {
		key   string
		label string
		state string
	}{
		{"capture", d.tr("① Capture · 捕获 / 接收"), tr.Stages.Capture},
		{"processing", d.tr("② Processing · 流水线处理"), tr.Stages.Processing},
		{"commit", d.tr("③ Commit · 本地落库"), tr.Stages.Commit},
		{"sync", d.tr("④ Sync · 多端同步分发"), tr.Stages.Sync},
		{"use", d.tr("⑤ Use · 消费与衍生"), tr.Stages.Use},
		{"end", d.tr("⑥ End · 生命周期状态"), tr.Stages.End},
	}

	ui.Column(c.Key("timeline")).Gap(10).Children(func() {
		for _, st := range stages {
			d.renderAuditStageCard(c.Key("stage-"+st.key), k, st.key, st.label, st.state, det)
		}
	})

	// Allowlisted structured fields panel
	if d.audit.showStructured {
		d.renderAuditStructuredFields(c.Key("structured"), k, tr)
	}
}

func (d *viewState) renderAuditLineage(c *ui.Context, k desktopkit.Kit, det *engine.AuditTraceDetail) {
	parent := det.Trace.ParentTraceID
	if parent == "" && len(det.ChildTraceIDs) == 0 {
		return
	}
	ui.Column(c).Gap(5).Children(func() {
		link := func(id, label string) {
			if k.Button(c.Key(id), label, desktopkit.ButtonProps{Variant: desktopkit.Subtle, Icon: desktopkit.IconLink, Size: desktopkit.SizeSmall}).Clicked() {
				if d.audit.returnTraceID == "" {
					d.audit.returnTraceID = d.audit.selectedID
				}
				d.selectAuditTrace(id)
			}
		}
		if parent != "" {
			if det.ParentTraceAvailable {
				link(parent, fmt.Sprintf(d.tr("来源追踪 %s"), shortID(parent)))
			} else {
				auditCaption(c.Key("parent-unavailable"), k, fmt.Sprintf(d.tr("来源追踪 %s 已不可用"), shortID(parent)))
			}
		}
		for _, child := range det.ChildTraceIDs {
			link(child, fmt.Sprintf(d.tr("结果追踪 %s"), shortID(child)))
		}
	})
}

func (d *viewState) renderAuditStageCard(c *ui.Context, k desktopkit.Kit, stageKey, label, state string, det *engine.AuditTraceDetail) {
	collapsed := d.audit.collapsedStages[stageKey]
	var stageSteps []engine.AuditStep
	for _, s := range det.Steps {
		if s.Stage == stageKey {
			stageSteps = append(stageSteps, s)
		}
	}

	ui.Column(c).Background(k.CardSurface()).Radius(10).Border(1, deviceCardBorder(k)).Children(func() {
		hdr := ui.Row(c.Key("hdr")).Padding(10, 14).Gap(8).AlignItems(ui.Center).Children(func() {
			d.renderStageDot(c.Key("dot"), k, state)
			ui.Text(c.Key("lbl"), label).FontSize(13).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1)
			d.renderSmallChip(c.Key("st"), k, d.auditStageStateLabel(state), stageStateTone(state))
			ic := desktopkit.IconChevronDown
			if collapsed {
				ic = desktopkit.IconChevronRight
			}
			k.Icon(c.Key("chev"), ic, 14).TextColor(k.Color("text-tertiary"))
		})
		if hdr.Clicked() {
			if d.audit.collapsedStages == nil {
				d.audit.collapsedStages = map[string]bool{}
			}
			d.audit.collapsedStages[stageKey] = !collapsed
		}

		if collapsed {
			return
		}

		ui.Column(c.Key("body")).Padding(0, 14, 12, 14).Gap(8).Children(func() {
			if stageKey == "sync" && len(det.Attempts) > 0 {
				for _, att := range det.Attempts {
					d.renderAuditAttemptCard(c.Key("att-"+att.AttemptID), k, att)
				}
			}
			if len(stageSteps) == 0 && !(stageKey == "sync" && len(det.Attempts) > 0) {
				msg := d.tr("该阶段无本机记录。")
				if state == "unavailable" {
					msg = d.tr("该阶段不在当前版本覆盖范围内或未捕获到早期证据（不可用）。")
				} else if state == "unknown" {
					msg = d.tr("操作中断且无终态证据，结果未知。")
				} else if state == "skipped" {
					msg = d.tr("已跳过该阶段。")
				}
				auditCaption(c.Key("empty"), k, msg)
				return
			}
			for _, st := range stageSteps {
				d.renderAuditStepRow(c.Key(fmt.Sprintf("step-%d", st.Seq)), k, st)
			}
		})
	})
}

func (d *viewState) renderAuditAttemptCard(c *ui.Context, k desktopkit.Kit, att engine.AuditAttempt) {
	ui.Column(c).Padding(10, 12).Gap(6).Background(k.SubtleCardSurface()).Radius(8).Border(1, deviceCardBorder(k)).Children(func() {
		ui.Row(c.Key("top")).Gap(8).AlignItems(ui.Center).Children(func() {
			title := fmt.Sprintf(d.tr("发送尝试 %s（%s）"), shortID(att.AttemptID), att.Trigger)
			ui.Text(c.Key("t"), title).FontSize(12).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1)
			dispLabel := att.Disposition
			if att.InFlight {
				dispLabel = d.tr("进行中")
			} else if att.Disposition == "unknown" {
				dispLabel = d.tr("未知（中断）")
			}
			auditCaption(c.Key("disp"), k, dispLabel)
		})
		if att.OperationID != "" {
			auditCaption(c.Key("op"), k, "Operation: "+att.OperationID)
		}
		if len(att.Targets) == 0 && att.ReasonCode != "" {
			auditCaption(c.Key("rc"), k, d.tr("原因：")+d.auditReasonLabel(att.ReasonCode))
		}
		for _, tg := range att.Targets {
			d.renderAuditTargetRow(c.Key("tg-"+tg.TargetID+"-"+tg.BackendID), k, tg)
		}
	})
}

func (d *viewState) renderAuditTargetRow(c *ui.Context, k desktopkit.Kit, tg engine.AuditTarget) {
	targetName := d.sourceName(tg.TargetID)
	if targetName == d.tr("已移除设备") || targetName == "" {
		targetName = tg.TargetID
	}
	ui.Column(c).Padding(8, 10).Gap(4).Background(k.CardSurface()).Radius(6).Border(1, deviceCardBorder(k)).Children(func() {
		ui.Row(c.Key("r1")).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("name"), targetName).FontSize(12).FontWeight(500).TextColor(k.Color("text-primary")).Grow(1)
			d.renderSmallChip(c.Key("rcpt"), k, d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
		})
		var routeParts []string
		if tg.P2POutcome != "" {
			routeParts = append(routeParts, "P2P: "+d.auditRouteOutcomeLabel(tg.P2POutcome))
		}
		if tg.RelayOutcome != "" {
			routeParts = append(routeParts, "Relay: "+d.auditRouteOutcomeLabel(tg.RelayOutcome))
		}
		if tg.BackendID != "" {
			routeParts = append(routeParts, tg.BackendID)
		}
		if tg.ReasonCode != "" {
			routeParts = append(routeParts, d.auditReasonLabel(tg.ReasonCode))
		}
		if len(routeParts) > 0 {
			auditCaption(c.Key("routes"), k, strings.Join(routeParts, " · "))
		}
	})
}

func (d *viewState) renderAuditStepRow(c *ui.Context, k desktopkit.Kit, st engine.AuditStep) {
	ui.Column(c).Padding(6, 8).Gap(4).Background(k.SubtleCardSurface()).Radius(6).Children(func() {
		ui.Row(c.Key("result")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("type"), d.auditStepTypeLabel(st.Type)).FontSize(12).TextColor(k.Color("text-primary")).Grow(1)
			if st.ActorID != "" {
				auditCaption(c.Key("actor"), k, st.ActorID)
			}
			if st.ReasonCode != "" {
				auditCaption(c.Key("reason"), k, d.auditReasonLabel(st.ReasonCode))
			}
			if st.DurationMs > 0 {
				auditCaption(c.Key("dur"), k, fmt.Sprintf("%d ms", st.DurationMs))
			}
			d.renderSmallChip(c.Key("st"), k, d.auditStageStateLabel(st.Status), stageStateTone(st.Status))
		})
		if st.Meta != nil {
			if st.Meta.ActionKey != "" {
				auditCaption(c.Key("action"), k, st.Meta.ActionKey)
			}
			switch st.Meta.ExternalEffect {
			case "confirmed":
				auditCaption(c.Key("effect"), k, d.tr("已确认外部效应"))
			case "unknown":
				auditCaption(c.Key("effect"), k, d.tr("外部效应未知"))
			}
			if st.Meta.TargetID != "" && st.Meta.TargetID != st.ActorID && st.Type != "sync.target_result" && st.Type != "sync.target_route" {
				auditCaption(c.Key("target"), k, st.Meta.TargetID)
			}
			if st.Meta.RemovedCount != nil {
				auditCaption(c.Key("removed"), k, fmt.Sprintf(d.tr("清理了 %d 条历史记录"), *st.Meta.RemovedCount))
			}
		}
	})
}

func (d *viewState) renderAuditStructuredFields(c *ui.Context, k desktopkit.Kit, tr engine.AuditTraceSummary) {
	ui.Column(c).Padding(14).Gap(8).Background(k.CardSurface()).Radius(10).Border(1, deviceCardBorder(k)).Children(func() {
		ui.Text(c.Key("h"), d.tr("白名单结构化字段")).FontSize(13).FontWeight(600).TextColor(k.Color("text-primary"))
		rows := [][2]string{
			{"trace_id", tr.TraceID},
			{"kind", tr.Kind},
			{"origin", tr.Origin},
			{"entry_type", tr.EntryType},
			{"history_id", tr.HistoryID},
			{"parent_trace_id", tr.ParentTraceID},
			{"source_app_id", tr.SourceAppID},
			{"os_marker", tr.OSMarker},
			{"content_type", tr.ContentType},
			{"size_bytes", fmt.Sprintf("%d", tr.SizeBytes)},
			{"impact", tr.Impact},
			{"primary_reason", tr.PrimaryReason},
			{"incomplete", fmt.Sprintf("%v (%s)", tr.Incomplete, tr.IncompleteReason)},
		}
		for i, pair := range rows {
			if pair[1] == "" || pair[1] == "-1" || pair[1] == "false ()" {
				continue
			}
			ui.Row(c.Key(fmt.Sprintf("kv-%d", i))).Gap(12).Children(func() {
				ui.Text(c.Key("k"), pair[0]).FontSize(11.5).TextColor(k.Color("text-secondary")).Width(130).Shrink(0)
				ui.Text(c.Key("v"), pair[1]).FontSize(11.5).TextColor(k.Color("text-primary")).Grow(1)
			})
		}
	})
}

func (d *viewState) renderImpactBadge(c *ui.Context, k desktopkit.Kit, impact, reason string) {
	var label string
	tone := desktopkit.StatusNeutral
	switch impact {
	case "blocked":
		label = d.tr("策略拦截")
		tone = desktopkit.StatusWarning
		if reason != "" {
			label += " · " + d.auditReasonLabel(reason)
		}
	case "synced":
		label = d.tr("已同步")
		tone = desktopkit.StatusPositive
	case "pending":
		label = d.tr("待确认")
		tone = desktopkit.StatusInfo
	case "partial":
		label = d.tr("部分完成")
		tone = desktopkit.StatusWarning
	case "failed":
		label = d.tr("失败")
		tone = desktopkit.StatusCritical
	case "unknown":
		label = d.tr("结果未知")
		tone = desktopkit.StatusWarning
	case "received":
		label = d.tr("对端接收")
		tone = desktopkit.StatusInfo
	case "system":
		label = d.tr("系统事件")
	default:
		label = d.tr("仅本机")
		tone = desktopkit.StatusNeutral
	}
	d.renderSmallChip(c, k, label, tone)
}

func (d *viewState) renderSmallChip(c *ui.Context, k desktopkit.Kit, label string, tone desktopkit.StatusTone) {
	bg, fg := k.Color("background-tertiary-default"), k.Color("text-secondary")
	switch tone {
	case desktopkit.StatusPositive:
		bg, fg = k.Color("status-lime-background"), k.Color("status-lime-text")
	case desktopkit.StatusWarning:
		bg, fg = k.Color("status-yellow-background"), k.Color("status-yellow-text")
	case desktopkit.StatusCritical:
		bg, fg = k.Color("status-rose-background"), k.Color("status-rose-text")
	case desktopkit.StatusInfo:
		bg, fg = k.Color("status-blue-background"), k.Color("status-blue-text")
	}
	ui.Box(c).Padding(2, 7).Radius(999).Background(bg).Children(func() {
		ui.Text(c.Key("t"), label).FontSize(11).FontWeight(500).TextColor(fg)
	})
}

func (d *viewState) renderStageDot(c *ui.Context, k desktopkit.Kit, state string) {
	col := k.Color("text-tertiary")
	switch state {
	case "ok", "active", "dedup":
		col = k.Color("status-lime-text")
	case "pending":
		col = k.Color("status-blue-text")
	case "blocked", "warn", "partial", "unknown", "terminated":
		col = k.Color("status-yellow-text")
	case "failed":
		col = k.Color("status-rose-text")
	}
	ui.Box(c).Size(7, 7).Radius(999).Background(col)
}

func stageStateTone(state string) desktopkit.StatusTone {
	switch state {
	case "ok", "active", "dedup":
		return desktopkit.StatusPositive
	case "pending", "in_flight":
		return desktopkit.StatusInfo
	case "blocked", "warn", "partial", "unknown", "terminated":
		return desktopkit.StatusWarning
	case "failed":
		return desktopkit.StatusCritical
	default:
		return desktopkit.StatusNeutral
	}
}

func receiptTone(stage, status string) desktopkit.StatusTone {
	switch stage {
	case "remote_received":
		return desktopkit.StatusPositive
	case "relay_stored", "local_written":
		return desktopkit.StatusInfo
	case "remote_discarded":
		return desktopkit.StatusWarning
	}
	switch status {
	case "failed":
		return desktopkit.StatusCritical
	case "unknown":
		return desktopkit.StatusWarning
	default:
		return desktopkit.StatusNeutral
	}
}

func (d *viewState) auditTraceTitle(tr engine.AuditTraceSummary) string {
	if tr.Kind == "system" {
		return d.auditStepTypeLabel(tr.EntryType)
	}
	app := tr.SourceAppName
	if app == "" {
		app = tr.SourceAppID
	}
	if tr.Origin == "host_block" {
		if app != "" {
			return fmt.Sprintf(d.tr("%s 剪贴板捕获已拦截"), app)
		}
		return d.tr("本机剪贴板捕获已拦截（未读取正文）")
	}
	kindLabel := d.auditContentTypeLabel(tr.ContentType)
	sizePart := ""
	if tr.SizeBytes >= 0 {
		sizePart = " · " + humanBytes(tr.SizeBytes)
	}
	if tr.Origin == "remote" || tr.Origin == "external" {
		return fmt.Sprintf(d.tr("收到远端%s%s"), kindLabel, sizePart)
	}
	if app != "" {
		return fmt.Sprintf(d.tr("%s 复制%s%s"), app, kindLabel, sizePart)
	}
	if tr.Origin == "action" {
		return fmt.Sprintf(d.tr("Action 生成%s%s"), kindLabel, sizePart)
	}
	return fmt.Sprintf(d.tr("本机%s%s"), kindLabel, sizePart)
}

func (d *viewState) auditContentTypeLabel(ct string) string {
	switch ct {
	case "text":
		return d.tr("文本")
	case "image":
		return d.tr("图片")
	case "files":
		return d.tr("文件")
	case "directory":
		return d.tr("文件夹")
	case "mixed":
		return d.tr("混合内容")
	default:
		return d.tr("内容")
	}
}

func (d *viewState) auditOriginLabel(origin string) string {
	switch origin {
	case "local_system":
		return d.tr("系统剪贴板")
	case "explicit":
		return d.tr("主动提交")
	case "action":
		return d.tr("Action 衍生")
	case "remote":
		return d.tr("已配对设备")
	case "external":
		return d.tr("外部渠道")
	case "host_block":
		return d.tr("预读拦截")
	case "legacy_history":
		return d.tr("既有历史")
	case "system":
		return d.tr("系统事件")
	default:
		return origin
	}
}

func (d *viewState) auditStageStateLabel(state string) string {
	switch state {
	case "ok":
		return d.tr("已完成")
	case "blocked":
		return d.tr("已拦截")
	case "warn":
		return d.tr("有警告")
	case "dedup":
		return d.tr("已去重")
	case "skipped":
		return d.tr("已跳过")
	case "pending", "in_flight":
		return d.tr("待确认")
	case "partial":
		return d.tr("部分完成")
	case "failed":
		return d.tr("失败")
	case "active":
		return d.tr("历史有效")
	case "deleted":
		return d.tr("历史已删")
	case "expired":
		return d.tr("历史过期")
	case "terminated":
		return d.tr("已终止")
	case "unknown":
		return d.tr("未知")
	default:
		return d.tr("不可用")
	}
}

func (d *viewState) auditReceiptLabel(stage, status string) string {
	switch stage {
	case "remote_received":
		return d.tr("对端已确认接收")
	case "remote_discarded":
		return d.tr("对端已确认丢弃")
	case "relay_stored":
		return d.tr("中转已存储（对端未确认）")
	case "local_written":
		return d.tr("本机已发出（待确认）")
	}
	switch status {
	case "failed":
		return d.tr("发送失败")
	case "cancelled":
		return d.tr("已取消")
	case "unknown":
		return d.tr("结果未知")
	default:
		return d.tr("排队中")
	}
}

func (d *viewState) auditRouteOutcomeLabel(o string) string {
	switch o {
	case "remote_received":
		return d.tr("对端确认接收")
	case "remote_discarded":
		return d.tr("对端确认丢弃")
	case "relay_stored":
		return d.tr("中转已存储")
	case "local_written":
		return d.tr("本机已写入")
	case "failed":
		return d.tr("失败")
	case "timeout":
		return d.tr("超时")
	case "cancelled":
		return d.tr("已取消")
	case "attempted":
		return d.tr("已尝试")
	default:
		return o
	}
}

func (d *viewState) auditStepTypeLabel(tp string) string {
	switch tp {
	case "capture.admitted":
		return d.tr("本机捕获准入")
	case "capture.blocked":
		return d.tr("宿主预读拦截（未读正文）")
	case "receive.admitted":
		return d.tr("入站接收准入")
	case "processor.guard":
		return d.tr("安全守卫处理（guard）")
	case "processor.annotate":
		return d.tr("标注处理（annotate）")
	case "enrich.completed":
		return d.tr("异步增强完成")
	case "enrich.failed":
		return d.tr("异步增强失败")
	case "commit.stored":
		return d.tr("写入本地历史")
	case "commit.dedup":
		return d.tr("内容去重命中")
	case "commit.skipped":
		return d.tr("未写入本地历史")
	case "commit.failed":
		return d.tr("落库失败")
	case "sync.skipped":
		return d.tr("未发起同步")
	case "sync.attempt_started":
		return d.tr("开始同步发送尝试")
	case "sync.target_route":
		return d.tr("传输路由观察")
	case "sync.target_result":
		return d.tr("目标投递结果")
	case "sync.attempt_finished":
		return d.tr("同步尝试结束")
	case "end.terminated":
		return d.tr("按策略终止")
	case "end.history_deleted":
		return d.tr("关联历史已删除")
	case "end.history_expired":
		return d.tr("关联历史已过期")
	case "use.apply_requested":
		return d.tr("请求写入本机剪贴板")
	case "use.applied":
		return d.tr("已写入本机剪贴板")
	case "use.apply_failed":
		return d.tr("本机剪贴板写入失败")
	case "use.apply_deferred":
		return d.tr("本机剪贴板写入已推迟")
	case "use.apply_invalidated":
		return d.tr("写入本机剪贴板的请求已失效")
	case "use.action_invoked":
		return d.tr("已调用操作")
	case "use.action_finished":
		return d.tr("操作结果")
	case "history.cleanup":
		return d.tr("已清理历史记录")
	case "trust.device_trusted":
		return d.tr("已信任设备")
	case "trust.device_approved":
		return d.tr("已批准设备")
	case "trust.device_revoked":
		return d.tr("已撤销设备信任")
	case "trust.binding_authorized":
		return d.tr("已授权设备关联")
	case "trust.binding_updated":
		return d.tr("已更新设备关联")
	case "trust.binding_removed":
		return d.tr("已移除设备关联")
	case "channel.added":
		return d.tr("已添加渠道")
	case "channel.updated":
		return d.tr("已更新渠道")
	case "channel.enabled":
		return d.tr("已启用渠道")
	case "channel.disabled":
		return d.tr("已停用渠道")
	case "channel.auto_apply_enabled":
		return d.tr("已启用渠道的自动写入")
	case "channel.auto_apply_disabled":
		return d.tr("已停用渠道的自动写入")
	case "channel.removed":
		return d.tr("已移除渠道")
	case "audit.cleared":
		return d.tr("已清空审计日志")
	default:
		return tp
	}
}

func (d *viewState) auditReasonLabel(rc string) string {
	switch rc {
	case "blocked_app":
		return d.tr("受限应用")
	case "concealed_type":
		return d.tr("系统敏感标记")
	case "password_manager":
		return d.tr("密码管理器")
	case "private_key":
		return d.tr("私钥")
	case "api_token":
		return d.tr("API 令牌")
	case "connection_string":
		return d.tr("连接串")
	case "credential":
		return d.tr("凭据")
	case "sensitive_file":
		return d.tr("敏感文件")
	case "custom_pattern":
		return d.tr("自定义规则")
	case "custom_keyword":
		return d.tr("自定义关键词")
	case "policy_blocked", "policy_filtered":
		return d.tr("策略禁止")
	case "sync_disabled", "auto_sync_disabled":
		return d.tr("同步未启用")
	case "no_targets":
		return d.tr("无可用目标")
	case "no_backend":
		return d.tr("无同步后端")
	case "size_limit":
		return d.tr("超出大小限制")
	case "timeout":
		return d.tr("超时")
	case "relay_unconfirmed":
		return d.tr("中转待对端确认")
	case "remote_discarded":
		return d.tr("对端丢弃")
	case "service_restart":
		return d.tr("服务重启中断")
	case "queue_overflow":
		return d.tr("队列溢出")
	case "step_limit":
		return d.tr("步骤数达上限")
	case "write_error":
		return d.tr("写入失败")
	default:
		return rc
	}
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

func formatAuditShortTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("15:04:05")
}

func formatAuditFullTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
