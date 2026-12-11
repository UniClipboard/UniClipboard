package desktopui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
)

type auditPalette struct {
	workspaceBg  ui.Color
	cardBg       ui.Color
	cardSubtleBg ui.Color
	cardHoverBg  ui.Color
	rowHoverBg   ui.Color
	pillBg       ui.Color
	insetBg      ui.Color
	sep          ui.Color
	cardBorder   ui.Color
	rowSelected  ui.Color
	accentBar    ui.Color
	skipDot      ui.Color
	bannerBg     ui.Color
	bannerBorder ui.Color
	bannerFg     ui.Color
}

func newAuditPalette(k desktopkit.Kit) auditPalette {
	pal := auditPalette{
		workspaceBg:  k.WorkspaceSurface(),
		cardBg:       k.CardSurface(),
		cardSubtleBg: k.Color("background-secondary-default"),
		cardHoverBg:  k.Color("background-primary-hover"),
		rowHoverBg:   k.Color("background-secondary-hover"),
		pillBg:       k.SubtleCardSurface(),
		insetBg:      k.Color("background-secondary-default"),
		sep:          k.Color("separator-border"),
		cardBorder:   deviceCardBorder(k),
		rowSelected:  k.Color("accent-50"),
		accentBar:    k.Color("accent-500"),
		skipDot:      k.Color("text-tertiary").Alpha(0.45),
		bannerBg:     k.Color("accent-50"),
		bannerBorder: k.Color("accent-200"),
		bannerFg:     k.Color("accent-600"),
	}
	if k.Dark {
		pal.cardSubtleBg = k.WorkspaceSurface()
		pal.rowSelected = k.Color("accent-500").Alpha(0.14)
		pal.bannerBg = k.Color("accent-500").Alpha(0.14)
		pal.bannerBorder = k.Color("accent-400").Alpha(0.32)
		pal.bannerFg = k.Color("accent-400")
	}
	return pal
}

func auditTraceTimeMs(tr engine.AuditTraceSummary) int64 {
	if tr.CreatedMs > 0 {
		return tr.CreatedMs
	}
	return tr.UpdatedMs
}

func (d *viewState) auditTargetName(id string) string {
	if name := d.sourceName(id); name != "" && name != d.tr("已移除设备") {
		return name
	}
	return id
}

type auditDayGroup struct {
	label string
	items []engine.AuditTraceSummary
}

func (d *viewState) groupAuditTracesByDay(traces []engine.AuditTraceSummary) []auditDayGroup {
	now := time.Now().Local()
	todayY, todayM, todayD := now.Date()
	yest := now.AddDate(0, 0, -1)
	yestY, yestM, yestD := yest.Date()

	dayLabel := func(ms int64) string {
		if ms <= 0 {
			return d.tr("未知日期")
		}
		t := time.UnixMilli(ms).Local()
		y, m, day := t.Date()
		if y == todayY && m == todayM && day == todayD {
			return d.tr("今天")
		}
		if y == yestY && m == yestM && day == yestD {
			return d.tr("昨天")
		}
		return t.Format("2006-01-02")
	}

	var groups []auditDayGroup
	idx := map[string]int{}
	for _, tr := range traces {
		lbl := dayLabel(auditTraceTimeMs(tr))
		i, ok := idx[lbl]
		if !ok {
			i = len(groups)
			idx[lbl] = i
			groups = append(groups, auditDayGroup{label: lbl})
		}
		groups[i].items = append(groups[i].items, tr)
	}
	return groups
}

func (d *viewState) renderAuditTraceRow(c *ui.Context, k desktopkit.Kit, pal auditPalette, tr engine.AuditTraceSummary, selected bool) {
	row := ui.Row(c).
		Role(ui.RoleOption).
		Label(d.auditTraceTitle(tr)).
		Padding(11, 14).
		Gap(10).
		AlignItems(ui.Start).
		InsetShadow(0, -1, 0, 0, pal.sep)
	row.AccessSelected(selected)
	if selected {
		row.Background(pal.rowSelected)
	} else if row.Hovered() {
		row.Background(pal.rowHoverBg)
	}

	row.Children(func() {
		if selected {
			ui.Box(c.Key("sel-bar")).Absolute().Left(0).Top(0).Bottom(0).Width(3).Background(pal.accentBar)
		}

		// Left 28x28 semantic origin tile
		d.renderAuditOriginTile(c.Key("tile"), k, tr)

		// Right 3-line calm summary column
		ui.Column(c.Key("main")).Grow(1).MinWidth(0).Gap(4).Children(func() {
			// Line 1: title + timestamp
			ui.Row(c.Key("top")).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("title"), d.auditTraceTitle(tr)).
					FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).
					SingleLine().Grow(1).MinWidth(0)
				ui.Text(c.Key("time"), formatAuditShortTime(auditTraceTimeMs(tr))).
					FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).Shrink(0)
			})

			// Line 2: single-line outcome summary
			if sub := d.auditTraceSubtitle(tr); sub != "" {
				ui.Text(c.Key("sub"), sub).
					FontSize(11.5).TextColor(k.Color("text-secondary")).SingleLine()
			}

			// Line 3: compact 6-segment micro-bar (left) + single status pill (right)
			ui.Row(c.Key("foot")).Gap(8).AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
				d.renderAuditMicroBar(c.Key("micro"), k, pal, tr)
				ui.Box(c.Key("sp")).Grow(1)
				d.renderImpactBadge(c.Key("impact"), k, tr.Impact, tr.PrimaryReason)
			})
		})
	})

	if row.Clicked() {
		d.audit.returnTraceID = ""
		d.selectAuditTrace(tr.TraceID)
		d.audit.detailOpen = true

		d.live.loadAuditDetail(d, tr.TraceID, false)
	}
}

func (d *viewState) renderAuditOriginTile(c *ui.Context, k desktopkit.Kit, tr engine.AuditTraceSummary) {
	icon, hue := auditOriginTileSpec(tr)
	bg := k.Color("status-" + hue + "-background")
	fg := k.Color("status-" + hue + "-text")
	ui.Row(c).Size(28, 28).Radius(8).Center().Shrink(0).Margin(1, 0, 0, 0).Background(bg).Children(func() {
		k.Icon(c.Key("ic"), icon, 15).TextColor(fg)
	})
}

func auditOriginTileSpec(tr engine.AuditTraceSummary) (desktopkit.IconName, string) {
	if tr.Kind == "system" {
		switch {
		case strings.Contains(tr.EntryType, "revoked") || strings.Contains(tr.EntryType, "removed"):
			return desktopkit.IconShield, "orange"
		case strings.HasPrefix(tr.EntryType, "trust."):
			return desktopkit.IconLock, "lime"
		default:
			return desktopkit.IconShield, "blue"
		}
	}
	if tr.Incomplete || tr.Impact == "failed" || tr.Impact == "unknown" {
		return desktopkit.IconWarning, "rose"
	}
	if tr.Origin == "host_block" || tr.Impact == "blocked" {
		return desktopkit.IconShield, "orange"
	}
	if tr.Origin == "action" {
		return desktopkit.IconPlugins, "purple"
	}
	if tr.Origin == "remote" || tr.Origin == "external" {
		return desktopkit.IconDownload, "lime"
	}
	switch tr.ContentType {
	case "image":
		return desktopkit.IconImage, "blue"
	case "directory":
		return desktopkit.IconFolder, "lime"
	case "files":
		return desktopkit.IconFile, "blue"
	default:
		return desktopkit.IconText, "blue"
	}
}

func (d *viewState) renderAuditMicroBar(c *ui.Context, k desktopkit.Kit, pal auditPalette, tr engine.AuditTraceSummary) {
	var states []string
	if tr.Kind == "system" {
		st := "ok"
		switch tr.Impact {
		case "blocked":
			st = "blocked"
		case "failed":
			st = "failed"
		}
		states = []string{st}
	} else {
		states = []string{
			tr.Stages.Capture,
			tr.Stages.Processing,
			tr.Stages.Commit,
			tr.Stages.Sync,
			tr.Stages.Use,
			tr.Stages.End,
		}
	}

	ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
		for i, st := range states {
			col := auditStageDotColor(k, pal, st)
			ui.Box(c.Key(fmt.Sprintf("seg-%d", i))).Size(12, 3.5).Radius(999).Background(col).Shrink(0)
		}
	})
}

func (d *viewState) renderAuditStatusPill(c *ui.Context, k desktopkit.Kit, label string, tone desktopkit.StatusTone) {
	bg, fg, dot := auditToneColors(k, tone)
	ui.Row(c).Padding(2, 7).Gap(4).AlignItems(ui.Center).Radius(999).Background(bg).Shrink(0).Children(func() {
		ui.Box(c.Key("dot")).Size(5, 5).Radius(999).Background(dot).Shrink(0)
		ui.Text(c.Key("t"), label).FontSize(10.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

func (d *viewState) renderAuditNeutralChip(c *ui.Context, k desktopkit.Kit, pal auditPalette, label string) {
	ui.Box(c).Padding(1.5, 6).Radius(5).Background(pal.insetBg).Border(1, pal.sep).Shrink(0).Children(func() {
		ui.Text(c.Key("t"), label).FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
	})
}

func (d *viewState) renderAuditInspector(c *ui.Context, k desktopkit.Kit, pal auditPalette, singlePane bool, inspectorW float32) {
	if d.audit.selectedID == "" {
		ui.Column(c.Key("none")).Padding(56, 24).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("ic-box")).Size(46, 46).Radius(13).Center().Background(pal.insetBg).Children(func() {
				k.Icon(c.Key("ic"), desktopkit.IconShield, 22).TextColor(k.Color("text-tertiary"))
			})
			ui.Text(c.Key("t"), d.tr("选择左侧追踪，查看本机可核验的生命周期证据")).
				TextColor(k.Color("text-tertiary")).FontSize(13)
		})
		return
	}
	if d.audit.detailFailed {
		ui.Column(c.Key("loading")).Padding(48, 24).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("t"), d.tr("追踪详情不可用。")).TextColor(k.Color("text-secondary")).FontSize(13)
		})
		return
	}
	if d.audit.detail == nil {
		ui.Column(c.Key("loading")).Padding(48, 24).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("t"), d.tr("正在加载追踪详情…")).TextColor(k.Color("text-secondary")).FontSize(13)
		})
		return
	}

	det := d.audit.detail
	narrowHead := inspectorW > 0 && inspectorW < 460
	narrowGrid := inspectorW > 0 && inspectorW < 420
	headPadH := float32(18)
	if inspectorW > 0 && inspectorW < 540 {
		headPadH = 14
	}

	d.renderAuditInspectorHeader(c, k, pal, det, singlePane, narrowHead, headPadH)
	d.renderAuditInspectorBody(c, k, pal, det, narrowGrid, headPadH)
}

func (d *viewState) renderAuditInspectorHeader(c *ui.Context, k desktopkit.Kit, pal auditPalette, det *engine.AuditTraceDetail, singlePane, narrowHead bool, headPadH float32) {
	tr := det.Trace
	ui.Column(c.Key("insp-head")).Padding(12, headPadH, 10, headPadH).Gap(7).
		Background(pal.workspaceBg).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
		if singlePane {
			ui.Row(c.Key("back-row")).Children(func() {
				if d.renderAuditLinkButton(c.Key("back-list"), k, d.tr("← 返回追踪列表")) {
					d.audit.detailOpen = false
				}
			})
		}
		if d.audit.returnTraceID != "" {
			ui.Row(c.Key("ret-row")).Children(func() {
				if k.Button(c.Key("return-trace"), d.tr("返回原追踪"), desktopkit.ButtonProps{
					Variant: desktopkit.Subtle,
					Icon:    desktopkit.IconBack,
					Size:    desktopkit.SizeSmall,
				}).Height(26).Radius(6).Clicked() {
					d.selectAuditTrace(d.audit.returnTraceID)
					d.audit.returnTraceID = ""
				}
			})
		}

		// Row 1: Title + Status Pill + Uniform 28px Actions
		if narrowHead {
			ui.Column(c.Key("head-top-stack")).Gap(7).Children(func() {
				d.renderAuditHeaderTitle(c.Key("head-left"), k, tr)
				d.renderAuditHeaderActions(c.Key("head-actions"), k, tr)
			})
		} else {
			ui.Row(c.Key("head-top")).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				d.renderAuditHeaderTitle(c.Key("head-left"), k, tr)
				d.renderAuditHeaderActions(c.Key("head-actions"), k, tr)
			})
		}

		// Row 2: Compact single-line metadata
		d.renderAuditHeaderMeta(c, k, pal, tr)

		// Row 3: Single sleek 26px 6-stage interactive ribbon
		if tr.Kind != "system" {
			d.renderAuditStageRibbon(c.Key("stage-ribbon"), k, pal, det)
		}
	})
}

func (d *viewState) renderAuditHeaderTitle(hc *ui.Context, k desktopkit.Kit, tr engine.AuditTraceSummary) {
	ui.Row(hc).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
		ui.Text(hc.Key("title"), d.auditTraceTitle(tr)).
			FontSize(14.5).FontWeight(700).TextColor(k.Color("text-primary")).SingleLine().MinWidth(0)
		d.renderImpactBadge(hc.Key("impact"), k, tr.Impact, tr.PrimaryReason)
	})
}

func (d *viewState) renderAuditHeaderActions(hc *ui.Context, k desktopkit.Kit, tr engine.AuditTraceSummary) {
	ui.Row(hc).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if tr.HistoryID != "" {
			if d.audit.detailHistoryAvailable {
				if k.Button(hc.Key("resend"), d.tr("重新发送"), desktopkit.ButtonProps{
					Variant: desktopkit.Subtle,
					Size:    desktopkit.SizeSmall,
					Icon:    desktopkit.IconSend,
				}).Height(28).Radius(7).Clicked() {
					d.startHistorySend(tr.HistoryID, "all", "", engine.Operation{})
				}
			} else {
				k.Button(hc.Key("resend-disabled"), d.tr("重新发送不可用"), desktopkit.ButtonProps{
					Variant:  desktopkit.Subtle,
					Size:     desktopkit.SizeSmall,
					Disabled: true,
				}).Height(28).Radius(7)
			}
		}
		m := &d.audit.management
		unavailable, _, exporting := d.auditManagementStatus()
		if k.Button(hc.Key("export-one"), d.tr("导出"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconDownload,
			Label:    d.tr("导出此追踪"),
			Tooltip:  d.tr("导出此追踪"),
			Disabled: unavailable || exporting || m.export == nil,
		}).Height(28).Radius(7).Clicked() {
			d.openAuditExport("selected")
		}
	})
}

func (d *viewState) renderAuditHeaderMeta(c *ui.Context, k desktopkit.Kit, pal auditPalette, tr engine.AuditTraceSummary) {
	metaText := fmt.Sprintf("%s · %s%s", formatAuditFullTime(auditTraceTimeMs(tr)), d.tr("来源："), d.auditSourceDisplay(tr))
	ui.Row(c.Key("meta-row")).Height(22).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c.Key("meta"), metaText).
			FontSize(11.5).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine().MinWidth(0).Shrink(1)

		idBtn := ui.Row(c.Key("tid-btn")).Role(ui.RoleButton).Label(d.tr("复制 Trace ID")).
			Height(20).Padding(0, 6).Gap(4).Radius(5).AlignItems(ui.Center).Shrink(0).
			Background(pal.insetBg).Border(1, pal.sep).Cursor(ui.CursorPointer)
		if idBtn.Hovered() {
			idBtn.Border(1, k.Color("border-button-hover"))
		}
		idBtn.Children(func() {
			ui.Text(c.Key("t"), shortID(tr.TraceID)).FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
			k.Icon(c.Key("ic"), desktopkit.IconCopy, 10).TextColor(k.Color("text-tertiary"))
		})
		if idBtn.Clicked() {
			d.copyPreviewText(tr.TraceID, d.tr("已复制 Trace ID"))
		}

		if tr.HistoryID != "" {
			hLabel := "#" + compactAuditID(tr.HistoryID)
			if !d.audit.detailHistoryAvailable {
				hLabel += d.tr(" · 已移除")
			}
			d.renderAuditNeutralChip(c.Key("hist"), k, pal, hLabel)
		}
	})
}

func (d *viewState) renderAuditInspectorBody(c *ui.Context, k desktopkit.Kit, pal auditPalette, det *engine.AuditTraceDetail, narrowGrid bool, headPadH float32) {
	tr := det.Trace
	ui.Column(c.Key("insp-body")).Padding(12, headPadH, 24, headPadH).Gap(11).Children(func() {
		if tr.Incomplete {
			bg, edge, fg := deviceWarnBannerSurface(k)
			ui.Row(c.Key("inc-callout")).Padding(9, 12).Gap(9).AlignItems(ui.Start).
				Radius(9).Background(bg).Border(1, edge).Children(func() {
				k.Icon(c.Key("ic"), desktopkit.IconWarning, 14).TextColor(fg).Shrink(0)
				ui.Text(c.Key("txt"), fmt.Sprintf(d.tr("审计记录不完整（%s）：部分在途步骤未收到终态回执，受影响结果已标记为「未知」。"), d.auditReasonLabel(tr.IncompleteReason))).
					FontSize(11.5).TextColor(fg).Grow(1)
			})
		}

		// View Switcher Toolbar: 时间线 | 白名单 JSON
		ui.Row(c.Key("view-bar")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			secLabel := d.tr("阶段证据时间线")
			if d.audit.showStructured {
				secLabel = d.tr("白名单结构化字段")
			}
			ui.Text(c.Key("lbl"), secLabel).FontSize(11.5).FontWeight(600).TextColor(k.Color("text-secondary")).Grow(1).MinWidth(100).SingleLine()

			mode := "timeline"
			if d.audit.showStructured {
				mode = "json"
			}
			if seg := k.SegmentedControl(c.Key("mode-seg"), desktopkit.SegmentedControlProps{
				Label:   d.tr("详情视图模式"),
				Value:   &mode,
				Toolbar: true,
				Items: []desktopkit.SegmentedItem{
					{Value: "timeline", Label: d.tr("时间线")},
					{Value: "json", Label: d.tr("白名单 JSON")},
				},
			}); seg.Changed {
				d.audit.showStructured = mode == "json"
			}
		})

		if d.audit.showStructured {
			d.renderAuditJSONPanel(c.Key("json-panel"), k, pal, det)
			return
		}

		if tr.Kind == "system" {
			d.renderAuditSystemTimeline(c.Key("sys-timeline"), k, pal, det, narrowGrid)
		} else {
			d.renderAuditCopyTimeline(c.Key("copy-timeline"), k, pal, det, narrowGrid)
		}
	})
}

func (d *viewState) renderAuditStageRibbon(c *ui.Context, k desktopkit.Kit, pal auditPalette, det *engine.AuditTraceDetail) {
	tr := det.Trace
	items := []struct {
		key   string
		name  string
		state string
	}{
		{"capture", d.tr("捕获"), tr.Stages.Capture},
		{"processing", d.tr("处理"), tr.Stages.Processing},
		{"commit", d.tr("落库"), tr.Stages.Commit},
		{"sync", d.tr("同步"), tr.Stages.Sync},
		{"use", d.tr("使用"), tr.Stages.Use},
		{"end", d.tr("终结"), tr.Stages.End},
	}

	ui.Row(c).Gap(4).AlignItems(ui.Center).Wrap().Padding(2, 0, 0, 0).Children(func() {
		for i, it := range items {
			isSkip := isAuditStageSkipped(it.state)
			dotCol := auditStageDotColor(k, pal, it.state)
			pill := ui.Row(c.Key("p-"+it.key)).Role(ui.RoleButton).Label(it.name).
				Height(24).Padding(0, 8).Gap(5).Radius(6).AlignItems(ui.Center).
				Background(pal.pillBg).Border(1, pal.sep).Cursor(ui.CursorPointer).Shrink(0)
			if isSkip {
				pill.Opacity(0.56)
			}
			if pill.Hovered() {
				pill.Background(pal.cardHoverBg).Border(1, k.Color("border-button-hover"))
			}
			pill.Children(func() {
				ui.Box(c.Key("d")).Size(6, 6).Radius(999).Background(dotCol).Shrink(0)
				ui.Text(c.Key("n"), it.name).FontSize(11).FontWeight(500).TextColor(k.Color("text-primary")).SingleLine()
			})
			if pill.Clicked() {
				d.audit.showStructured = false
				if d.audit.collapsedStages == nil {
					d.audit.collapsedStages = map[string]bool{}
				}
				d.audit.collapsedStages[tr.TraceID+":"+it.key] = false
				d.audit.highlightStage = it.key
				d.audit.highlightUntil = time.Now().Add(900 * time.Millisecond)
			}
			if i < len(items)-1 {
				ui.Box(c.Key(fmt.Sprintf("sep-%d", i))).Size(8, 1).Background(pal.sep).Shrink(0)
			}
		}
	})
}

func (d *viewState) renderAuditCopyTimeline(c *ui.Context, k desktopkit.Kit, pal auditPalette, det *engine.AuditTraceDetail, narrow bool) {
	tr := det.Trace
	captureLabel := d.tr("① Capture · 本机捕获")
	switch tr.Origin {
	case "remote", "external":
		captureLabel = d.tr("① Receive · 远端接收")
	case "action":
		captureLabel = d.tr("① Capture · Action 生成")
	case "host_block":
		captureLabel = d.tr("① Capture · 捕获前阻断")
	}

	stages := []struct {
		key   string
		label string
		state string
	}{
		{"capture", captureLabel, tr.Stages.Capture},
		{"processing", d.tr("② Processing · 流水线处理"), tr.Stages.Processing},
		{"commit", d.tr("③ Commit · 本地落库"), tr.Stages.Commit},
		{"sync", d.tr("④ Sync · 多端分发"), tr.Stages.Sync},
		{"use", d.tr("⑤ Use · 消费与衍生"), tr.Stages.Use},
		{"end", d.tr("⑥ End · 终结与保留"), tr.Stages.End},
	}

	ui.Column(c).Gap(10).Children(func() {
		for i, st := range stages {
			isLast := i == len(stages)-1
			d.renderAuditTimelineStage(c.Key("stage-"+st.key), k, pal, st.key, st.label, st.state, det, isLast, narrow)
		}
	})
}

func (d *viewState) renderAuditSystemTimeline(c *ui.Context, k desktopkit.Kit, pal auditPalette, det *engine.AuditTraceDetail, narrow bool) {
	if len(det.Steps) == 0 {
		d.renderAuditTimelineStage(c.Key("sys-0"), k, pal, det.Trace.EntryType, d.auditStepTypeLabel(det.Trace.EntryType), "ok", det, true, narrow)
		return
	}
	ui.Column(c).Gap(10).Children(func() {
		for i, st := range det.Steps {
			isLast := i == len(det.Steps)-1
			d.renderAuditSystemStepNode(c.Key(fmt.Sprintf("sys-%d", st.Seq)), k, pal, st, isLast, narrow)
		}
	})
}

func (d *viewState) renderAuditSystemStepNode(c *ui.Context, k desktopkit.Kit, pal auditPalette, st engine.AuditStep, isLast, narrow bool) {
	ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
		d.renderAuditStageRail(c.Key("rail"), k, pal, st.Status, isLast)
		ui.Column(c.Key("card")).Grow(1).MinWidth(0).
			Background(pal.cardBg).Radius(10).Border(1, pal.cardBorder).Children(func() {
			ui.Row(c.Key("head")).Padding(10, 14).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("name"), d.auditStepTypeLabel(st.Type)).
					FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1).MinWidth(0)
				if st.DurationMs > 0 {
					ui.Text(c.Key("dur"), fmt.Sprintf("%d ms", st.DurationMs)).
						FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary"))
				}
				d.renderAuditStatusPill(c.Key("pill"), k, d.auditStageStateLabel(st.Status), stageStateTone(st.Status))
			})
			kvs := d.auditStepKV(st)
			if len(kvs) > 0 {
				ui.Column(c.Key("body")).Padding(10, 14, 12, 14).Gap(8).InsetShadow(0, 1, 0, 0, pal.sep).Children(func() {
					d.renderAuditKVGrid(c.Key("kv"), k, kvs, narrow)
				})
			}
		})
	})
}

func (d *viewState) renderAuditStageRail(c *ui.Context, k desktopkit.Kit, pal auditPalette, state string, isLast bool) {
	markerBg, markerBorder, markerFg := auditMarkerColors(k, pal, state)
	glyph := auditStageGlyph(state)

	ui.Column(c).Width(22).Shrink(0).AlignItems(ui.Center).Padding(9, 0, 0, 0).Children(func() {
		ui.Row(c.Key("marker")).Size(20, 20).Radius(999).Center().Shrink(0).
			Background(markerBg).Border(1.5, markerBorder).Children(func() {
			ui.Text(c.Key("g"), glyph).FontSize(10).FontWeight(700).TextColor(markerFg).SingleLine()
		})
		if !isLast {
			ui.Box(c.Key("stem")).Width(1.5).Grow(1).MinHeight(12).Margin(4, 0, -19, 0).Background(pal.sep)
		}
	})
}

func (d *viewState) renderAuditStageHeader(c *ui.Context, k desktopkit.Kit, pal auditPalette, label, summary, dur string, collapsed bool) bool {
	hdr := ui.Row(c.Key("hdr")).Padding(10, 14).Gap(8).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if hdr.Hovered() {
		hdr.Background(pal.cardHoverBg)
	}
	hdr.Children(func() {
		ui.Row(c.Key("title-wrap")).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c.Key("lbl"), label).
				FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine().Shrink(0)
			if summary != "" {
				ui.Text(c.Key("sum"), summary).
					FontSize(12).TextColor(k.Color("text-secondary")).SingleLine().Grow(1).MinWidth(0)
			}
		})
		ui.Row(c.Key("right")).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if dur != "" {
				ui.Text(c.Key("dur"), dur).FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			}
			ic := desktopkit.IconChevronDown
			if collapsed {
				ic = desktopkit.IconChevronRight
			}
			k.Icon(c.Key("chev"), ic, 13).TextColor(k.Color("text-tertiary"))
		})
	})
	return hdr.Clicked()
}

func (d *viewState) renderAuditTimelineStage(c *ui.Context, k desktopkit.Kit, pal auditPalette, stageKey, label, state string, det *engine.AuditTraceDetail, isLast, narrow bool) {
	var stageSteps []engine.AuditStep
	for _, s := range det.Steps {
		if s.Stage == stageKey {
			stageSteps = append(stageSteps, s)
		}
	}

	cKey := det.Trace.TraceID + ":" + stageKey
	isSkip := isAuditStageSkipped(state)
	collapsed := isSkip
	if v, ok := d.audit.collapsedStages[cKey]; ok {
		collapsed = v
	}

	summary := d.auditStageSummary(stageKey, state, det, stageSteps)
	dur := d.auditStageDuration(stageKey, state, stageSteps)
	if stageKey == "capture" && det.Trace.Origin == "remote" && dur != "—" {
		dur = fmt.Sprintf(d.tr("接收阶段耗时 %s"), dur)
	}
	highlighted := d.audit.highlightStage == stageKey && time.Now().Before(d.audit.highlightUntil)

	ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
		d.renderAuditStageRail(c.Key("rail"), k, pal, state, isLast)

		cardBg := pal.cardBg
		if isSkip {
			cardBg = pal.cardSubtleBg
		}
		borderCol := pal.cardBorder
		if highlighted {
			borderCol = k.Color("accent-500")
		}
		card := ui.Column(c.Key("card")).Grow(1).MinWidth(0).
			Background(cardBg).Radius(10).Border(1, borderCol)
		if isSkip {
			card.Opacity(0.76)
		}

		card.Children(func() {
			if d.renderAuditStageHeader(c, k, pal, label, summary, dur, collapsed) {
				if d.audit.collapsedStages == nil {
					d.audit.collapsedStages = map[string]bool{}
				}
				d.audit.collapsedStages[cKey] = !collapsed
			}
			if collapsed {
				return
			}
			ui.Column(c.Key("body")).Padding(11, 14, 13, 14).Gap(10).
				Background(pal.cardBg).InsetShadow(0, 1, 0, 0, pal.sep).Children(func() {
				d.renderAuditStageBody(c.Key("content"), k, pal, stageKey, state, det, stageSteps, narrow)
			})
		})
	})
}

func (d *viewState) auditStageEmptyMessage(state string) string {
	switch state {
	case "unavailable":
		return d.tr("该阶段不在当前版本覆盖范围内或未捕获到早期证据（不可用）。")
	case "unknown":
		return d.tr("操作中断且无终态证据，结果未知。")
	case "skipped":
		return d.tr("已跳过该阶段。")
	default:
		return d.tr("该阶段无本机记录。")
	}
}

func (d *viewState) renderAuditStageBody(c *ui.Context, k desktopkit.Kit, pal auditPalette, stageKey, state string, det *engine.AuditTraceDetail, stageSteps []engine.AuditStep, narrow bool) {
	tr := det.Trace

	// Capture stage: Parent trace lineage banner at top
	if stageKey == "capture" && tr.ParentTraceID != "" {
		d.renderAuditLineageBanner(c.Key("parent-banner"), k, pal,
			fmt.Sprintf(d.tr("衍生自父追踪 #%s"), compactAuditID(tr.ParentTraceID)),
			d.tr("回到父追踪 →"),
			tr.ParentTraceID,
			det.ParentTraceAvailable,
		)
	}

	// 1. Key-value overview in 2-col (or 1-col narrow) grid
	kvs := d.auditStageKV(stageKey, det, stageSteps)
	if len(kvs) > 0 {
		d.renderAuditKVGrid(c.Key("kv"), k, kvs, narrow)
	}

	// 1b. Remote receive chunked transfer breakdown surface
	hasReceiveTransfer := stageKey == "capture" && tr.Origin == "remote"
	if hasReceiveTransfer {
		d.renderAuditReceiveTransferBox(c.Key("recv-transfer"), k, pal, auditReceiveTransfer(stageSteps), narrow)
		ui.Text(c.Key("recv-note"), d.tr("ⓘ 归属规则：同一块经两条路径到达时，仅计入最先通过校验并写入组装的路径；各路径累计耗时与顶部「接收阶段耗时」口径独立。")).
			FontSize(11).TextColor(k.Color("text-tertiary"))
	}

	// 2. Sync attempts grouped into Attempt Boxes with separate P2P & Relay route pills
	hasSyncAttempts := stageKey == "sync" && len(det.Attempts) > 0
	if hasSyncAttempts {
		for _, att := range det.Attempts {
			d.renderAuditAttemptBox(c.Key("att-"+att.AttemptID), k, pal, att, stageSteps)
		}
		ui.Text(c.Key("ev-note"), d.tr("ⓘ 证据边界：remote_received 仅证明对端已接收，不证明对端已写入系统剪贴板或粘贴；relay_stored 表示密文已存中转，对端接收尚未确认。")).
			FontSize(11).TextColor(k.Color("text-tertiary"))
	}

	// 3. Processing / Use / fallback step sub-rows
	showSteps := stageKey == "processing" || stageKey == "use" || (stageKey == "sync" && !hasSyncAttempts)
	if showSteps {
		for _, st := range stageSteps {
			d.renderAuditSubRow(c.Key(fmt.Sprintf("step-%d", st.Seq)), k, pal, st)
		}
	}

	// Empty state fallback if nothing rendered
	if len(kvs) == 0 && !hasReceiveTransfer && !hasSyncAttempts && (!showSteps || len(stageSteps) == 0) {
		ui.Text(c.Key("empty"), d.auditStageEmptyMessage(state)).FontSize(11.5).TextColor(k.Color("text-secondary"))
	}

	// 4. Commit stage: Jump to history entry link
	if stageKey == "commit" && tr.HistoryID != "" && d.audit.detailHistoryAvailable {
		ui.Row(c.Key("jump-hist")).Justify(ui.End).Padding(2, 0, 0, 0).Children(func() {
			if d.renderAuditLinkButton(c.Key("btn"), k, fmt.Sprintf(d.tr("跳转到历史条目 #%s →"), compactAuditID(tr.HistoryID))) {
				d.selectEntry(tr.HistoryID)
				d.page = "history"
				d.inspector = true
			}
		})
	}

	// 5. Use stage: Child trace lineage banners
	if stageKey == "use" && len(det.ChildTraceIDs) > 0 {
		for i, cid := range det.ChildTraceIDs {
			d.renderAuditLineageBanner(c.Key(fmt.Sprintf("child-banner-%d", i)), k, pal,
				fmt.Sprintf(d.tr("此操作产生了衍生追踪 #%s"), compactAuditID(cid)),
				d.tr("查看衍生追踪 →"),
				cid,
				true,
			)
		}
	}
}

func (d *viewState) renderAuditKVGrid(c *ui.Context, k desktopkit.Kit, rows [][2]string, narrow bool) {
	renderCell := func(cc *ui.Context, kv [2]string, grow bool) {
		col := ui.Column(cc).Gap(2)
		if grow {
			col.Grow(1).MinWidth(0)
		}
		col.Children(func() {
			ui.Text(cc.Key("k"), kv[0]).FontSize(11).TextColor(k.Color("text-tertiary"))
			ui.Text(cc.Key("v"), kv[1]).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(k.Color("text-primary"))
		})
	}
	if narrow || len(rows) == 1 {
		ui.Column(c).Gap(7).Children(func() {
			for i, kv := range rows {
				renderCell(c.Key(fmt.Sprintf("r-%d", i)), kv, false)
			}
		})
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		for i := 0; i < len(rows); i += 2 {
			ui.Row(c.Key(fmt.Sprintf("row-%d", i))).Gap(18).AlignItems(ui.Start).Children(func() {
				for j := i; j < i+2 && j < len(rows); j++ {
					renderCell(c.Key(fmt.Sprintf("c-%d", j)), rows[j], true)
				}
			})
		}
	})
}

func (d *viewState) renderAuditAttemptBox(c *ui.Context, k desktopkit.Kit, pal auditPalette, att engine.AuditAttempt, stageSteps []engine.AuditStep) {
	triggerLabel := att.Trigger
	switch att.Trigger {
	case "auto", "automatic":
		triggerLabel = d.tr("自动分发")
	case "explicit", "manual":
		triggerLabel = d.tr("手动发送")
	case "retry":
		triggerLabel = d.tr("手动重试")
	}
	if triggerLabel == "" {
		triggerLabel = d.tr("发送尝试")
	}

	ui.Column(c).Radius(9).Border(1, pal.sep).Background(pal.cardSubtleBg).Clip().Children(func() {
		// Attempt Box Header
		ui.Row(c.Key("head")).Padding(7, 11).Gap(8).AlignItems(ui.Center).Wrap().
			Background(pal.insetBg).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
			ui.Row(c.Key("hl")).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c.Key("lbl"), triggerLabel).FontSize(11.5).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
				if att.AttemptID != "" {
					d.renderAuditNeutralChip(c.Key("aid"), k, pal, shortID(att.AttemptID))
				}
			})
			if att.OperationID != "" {
				d.renderAuditNeutralChip(c.Key("op"), k, pal, "op="+shortID(att.OperationID))
			} else if att.InFlight {
				d.renderAuditStatusPill(c.Key("inf"), k, d.tr("进行中"), desktopkit.StatusInfo)
			}
		})

		if len(att.Targets) == 0 {
			desc := d.auditReasonLabel(att.ReasonCode)
			if desc == "" {
				desc = att.Disposition
			}
			ui.Row(c.Key("empty")).Padding(9, 11).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("d"), desc).FontSize(11.5).TextColor(k.Color("text-secondary")).Grow(1)
				if att.Disposition != "" {
					d.renderAuditNeutralChip(c.Key("disp"), k, pal, att.Disposition)
				}
			})
			return
		}

		for i, tg := range att.Targets {
			route, path := auditTargetRoute(stageSteps, att.AttemptID, tg.TargetID, tg.BackendID)
			d.renderAuditTargetRouteRow(c.Key("tg-"+tg.TargetID+"-"+tg.BackendID), k, pal, tg, route, path, i == len(att.Targets)-1)
		}
	})
}

func (d *viewState) renderAuditTargetRouteRow(c *ui.Context, k desktopkit.Kit, pal auditPalette, tg engine.AuditTarget, route, transportPath string, isLast bool) {
	targetName := d.auditTargetName(tg.TargetID)
	lanDirect := route == string(engine.RouteLANDirect)

	row := ui.Column(c).Padding(9, 11).Gap(6)
	if !isLast {
		row.InsetShadow(0, -1, 0, 0, pal.sep)
	}
	row.Children(func() {
		ui.Row(c.Key("top")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("name-row")).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c.Key("name"), targetName).FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
				if tg.BackendID != "" {
					d.renderAuditNeutralChip(c.Key("be"), k, pal, tg.BackendID)
				}
			})
			d.renderAuditStatusPill(c.Key("rcpt"), k, d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
		})

		// Separate route evidence pills (P2P + Relay shown independently per 0047 §1)
		ui.Row(c.Key("routes")).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			if lanDirect {
				d.renderAuditRoutePill(c.Key("lan"), k, pal, d.tr("局域网直传"), d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
			}
			if tg.P2POutcome != "" {
				p2pKind := "P2P"
				if lbl := d.auditTransportPathLabel(transportPath); lbl != "" {
					p2pKind = "P2P · " + lbl
				}
				p2pTone := routeOutcomeTone(tg.P2POutcome)
				if transportPath == "derp" && p2pTone == desktopkit.StatusPositive {
					p2pTone = desktopkit.StatusWarning
				}
				d.renderAuditRoutePill(c.Key("p2p"), k, pal, p2pKind, d.auditRouteOutcomeLabel(tg.P2POutcome), p2pTone)
			}
			if tg.RelayOutcome != "" {
				d.renderAuditRoutePill(c.Key("relay"), k, pal, d.tr("中转"), d.auditRouteOutcomeLabel(tg.RelayOutcome), desktopkit.StatusInfo)
			}
			if tg.ReasonCode != "" {
				d.renderAuditRoutePill(c.Key("reason"), k, pal, d.tr("原因"), d.auditReasonLabel(tg.ReasonCode), desktopkit.StatusWarning)
			}
			if !lanDirect && tg.P2POutcome == "" && tg.RelayOutcome == "" && tg.ReasonCode == "" {
				d.renderAuditRoutePill(c.Key("st"), k, pal, auditTargetPhaseTag(tg), d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
			}
		})
	})
}

func (d *viewState) renderAuditRoutePill(c *ui.Context, k desktopkit.Kit, pal auditPalette, kind, text string, tone desktopkit.StatusTone) {
	bg, fg, _ := auditToneColors(k, tone)
	if tone == desktopkit.StatusNeutral {
		bg = pal.cardBg
		fg = k.Color("text-secondary")
	}
	ui.Row(c).Padding(2, 8).Gap(5).Radius(6).AlignItems(ui.Center).
		Background(bg).Border(1, fg.Alpha(0.24)).Shrink(0).Children(func() {
		ui.Text(c.Key("k"), kind).FontSize(10.5).FontWeight(700).FontFeatures("tnum").TextColor(fg).SingleLine()
		ui.Text(c.Key("v"), text).FontSize(11).TextColor(fg).SingleLine()
	})
}

func routeOutcomeTone(outcome string) desktopkit.StatusTone {
	switch outcome {
	case "remote_received", "ok", "delivered":
		return desktopkit.StatusPositive
	case "failed", "timeout", "probe_timeout", "unknown":
		return desktopkit.StatusWarning
	default:
		return desktopkit.StatusInfo
	}
}

func (d *viewState) renderAuditJSONPanel(c *ui.Context, k desktopkit.Kit, pal auditPalette, det *engine.AuditTraceDetail) {
	jsonStr := auditStructuredJSON(det)
	ui.Column(c).Background(pal.cardBg).Radius(10).Border(1, pal.cardBorder).Clip().Children(func() {
		ui.Row(c.Key("hdr")).Padding(9, 14).Gap(10).AlignItems(ui.Center).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
			ui.Text(c.Key("title"), d.tr("仅含白名单字段 · 零剪贴板正文 / 路径 / 设备地址 / 分享 URL")).
				FontSize(11.5).TextColor(k.Color("text-secondary")).Grow(1).MinWidth(0).SingleLine()
			if k.Button(c.Key("copy"), d.tr("复制 JSON"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle,
				Size:    desktopkit.SizeSmall,
			}).Clicked() {
				d.copyPreviewText(jsonStr, d.tr("已复制 Trace JSON"))
			}
		})
		ui.Box(c.Key("box")).Padding(12, 14).Background(pal.insetBg).Children(func() {
			ui.Text(c.Key("code"), jsonStr).FontSize(11.5).FontFeatures("tnum").TextColor(k.Color("text-secondary"))
		})
	})
}

func (d *viewState) renderAuditLinkButton(c *ui.Context, k desktopkit.Kit, label string) bool {
	fg := k.Color("accent-600")
	if k.Dark {
		fg = k.Color("accent-400")
	}
	btn := ui.Row(c).Role(ui.RoleButton).Label(label).Padding(3, 6).MinHeight(22).Radius(5).
		AlignItems(ui.Center).Focusable().Cursor(ui.CursorPointer)
	if btn.Hovered() {
		btn.Background(k.Color("accent-500").Alpha(0.10))
	}
	btn.Children(func() {
		ui.Text(c.Key("t"), label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
	})
	return btn.Clicked()
}

func (d *viewState) renderAuditLineageBanner(c *ui.Context, k desktopkit.Kit, pal auditPalette, text, btnLabel, targetTraceID string, available bool) {
	ui.Row(c).Padding(8, 10).Gap(10).AlignItems(ui.Center).
		Background(pal.bannerBg).Radius(8).Border(1, pal.bannerBorder).Children(func() {
		ui.Text(c.Key("txt"), text).FontSize(11.5).TextColor(pal.bannerFg).Grow(1).MinWidth(0)
		if !available {
			ui.Text(c.Key("unavail"), d.tr("已不可用")).FontSize(11).TextColor(k.Color("text-tertiary"))
			return
		}
		if !d.renderAuditLinkButton(c.Key("jump"), k, btnLabel) {
			return
		}
		if d.audit.returnTraceID == "" {
			d.audit.returnTraceID = d.audit.selectedID
		}
		d.selectAuditTrace(targetTraceID)

		d.live.loadAuditDetail(d, targetTraceID, false)

	})
}

func (d *viewState) renderAuditSubRow(c *ui.Context, k desktopkit.Kit, pal auditPalette, st engine.AuditStep) {
	phase, title, desc := d.auditSubRowDetails(st)
	ui.Row(c).Padding(7, 9).Gap(10).AlignItems(ui.Start).
		Background(pal.cardSubtleBg).Radius(8).Border(1, pal.sep).Children(func() {
		ui.Column(c.Key("left")).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c.Key("title-row")).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				if phase != "" {
					d.renderAuditPhaseTag(c.Key("phase"), k, pal, phase)
				}
				ui.Text(c.Key("title"), title).FontSize(12).FontWeight(600).TextColor(k.Color("text-primary"))
			})
			if desc != "" {
				ui.Text(c.Key("desc"), desc).FontSize(11.5).TextColor(k.Color("text-secondary"))
			}
		})
		ui.Column(c.Key("right")).Gap(3).AlignItems(ui.End).Shrink(0).Children(func() {
			d.renderAuditStatusPill(c.Key("pill"), k, d.auditStageStateLabel(st.Status), stageStateTone(st.Status))
			if st.DurationMs > 0 {
				ui.Text(c.Key("dur"), fmt.Sprintf("%d ms", st.DurationMs)).
					FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary"))
			}
		})
	})
}

func (d *viewState) renderAuditPhaseTag(c *ui.Context, k desktopkit.Kit, pal auditPalette, phase string) {
	bg := pal.insetBg
	fg := k.Color("text-secondary")
	hasBorder := true
	switch phase {
	case "guard":
		bg = k.Color("status-yellow-background")
		fg = k.Color("status-yellow-text")
		hasBorder = false
	case "annotate", "enrich":
		bg = k.Color("status-purple-background")
		fg = k.Color("status-purple-text")
		hasBorder = false
	case "relay":
		bg = k.Color("status-blue-background")
		fg = k.Color("status-blue-text")
		hasBorder = false
	}
	box := ui.Box(c).Padding(1, 5).Radius(4).Background(bg).Shrink(0)
	if hasBorder {
		box.Border(1, pal.cardBorder)
	}
	box.Children(func() {
		ui.Text(c.Key("t"), phase).FontSize(10).FontWeight(600).TextColor(fg).SingleLine()
	})
}

func auditStructuredJSON(det *engine.AuditTraceDetail) string {
	b, err := json.MarshalIndent(det, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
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
	d.renderAuditStatusPill(c, k, label, tone)
}

func auditToneColors(k desktopkit.Kit, tone desktopkit.StatusTone) (bg, fg, dot ui.Color) {
	switch tone {
	case desktopkit.StatusPositive:
		return k.Color("status-lime-background"), k.Color("status-lime-text"), k.Color("notification-success-foreground")
	case desktopkit.StatusWarning:
		return k.Color("status-yellow-background"), k.Color("status-yellow-text"), k.Color("status-yellow-text")
	case desktopkit.StatusCritical:
		return k.Color("status-rose-background"), k.Color("status-rose-text"), k.Color("text-error-primary")
	case desktopkit.StatusInfo:
		return k.Color("status-blue-background"), k.Color("status-blue-text"), k.Color("accent-500")
	default:
		return k.Color("background-tertiary-default"), k.Color("text-secondary"), k.Color("text-tertiary")
	}
}

func stageMarkerTone(state string) desktopkit.StatusTone {
	if state == "active" {
		return desktopkit.StatusInfo
	}
	return stageStateTone(state)
}

func auditStageDotColor(k desktopkit.Kit, pal auditPalette, state string) ui.Color {
	tone := stageMarkerTone(state)
	if tone == desktopkit.StatusNeutral {
		return pal.skipDot
	}
	_, _, dot := auditToneColors(k, tone)
	return dot
}

func auditMarkerColors(k desktopkit.Kit, pal auditPalette, state string) (bg, border, fg ui.Color) {
	tone := stageMarkerTone(state)
	if tone == desktopkit.StatusNeutral {
		return pal.cardBg, pal.skipDot, k.Color("text-tertiary")
	}
	bg, fg, dot := auditToneColors(k, tone)
	return bg, dot, fg
}

func auditStageGlyph(state string) string {
	switch state {
	case "ok", "dedup":
		return "✓"
	case "blocked", "warn", "partial", "terminated":
		return "!"
	case "failed":
		return "×"
	case "active", "pending", "in_flight":
		return "●"
	case "unknown":
		return "?"
	default:
		return "·"
	}
}

func isAuditStageSkipped(state string) bool {
	return state == "" || state == "skipped" || state == "unavailable"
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

func auditTargetPhaseTag(tg engine.AuditTarget) string {
	if tg.TargetKind == "channel" {
		return "channel"
	}
	if tg.RelayOutcome != "" && tg.P2POutcome != "remote_received" {
		return "relay"
	}
	if strings.Contains(tg.BackendID, "tailcat") {
		return "tailcat"
	}
	if tg.BackendID != "" {
		return tg.BackendID
	}
	return "sync"
}

func (d *viewState) auditSourceDisplay(tr engine.AuditTraceSummary) string {
	if tr.SourceAppName != "" {
		return tr.SourceAppName
	}
	if tr.SourceAppID != "" {
		return tr.SourceAppID
	}
	return d.auditOriginLabel(tr.Origin)
}

func (d *viewState) auditTraceSubtitle(tr engine.AuditTraceSummary) string {
	if tr.Kind == "system" {
		if tr.EntryType == "audit.cleared" {
			return d.tr("旧记录已清空并提交清空回执")
		}
		if len(tr.TargetIDs) > 0 {
			return fmt.Sprintf(d.tr("涉及对象：%s"), d.auditTargetName(tr.TargetIDs[0]))
		}
		return d.tr("本机系统与信任状态变更")
	}
	if tr.Incomplete {
		return fmt.Sprintf(d.tr("审计记录不完整（%s），部分阶段最终结果未知"), d.auditReasonLabel(tr.IncompleteReason))
	}
	if tr.Origin == "host_block" {
		if tr.OSMarker != "" {
			return fmt.Sprintf(d.tr("宿主检测到 %s，在读取正文前拦截捕获"), tr.OSMarker)
		}
		return d.tr("宿主在读取剪贴板正文前按策略拦截")
	}
	if tr.PrimaryReason == "large_file_auto_sync_blocked" {
		return d.tr("超限文件不会自动同步。可在局域网内手动发送。")
	}
	if tr.Impact == "blocked" && tr.PrimaryReason != "" {
		return fmt.Sprintf(d.tr("命中策略规则（%s），已阻止继续处理或同步"), d.auditReasonLabel(tr.PrimaryReason))
	}
	if tr.Origin == "remote" || tr.Origin == "external" {
		return fmt.Sprintf(d.tr("来源：%s · 仅本机落库与消费，不二次转发"), d.auditOriginLabel(tr.Origin))
	}
	if len(tr.TargetIDs) > 0 {
		var names []string
		for _, id := range tr.TargetIDs {
			names = append(names, d.auditTargetName(id))
			if len(names) >= 2 {
				break
			}
		}
		extra := ""
		if len(tr.TargetIDs) > 2 {
			extra = fmt.Sprintf(d.tr(" 等 %d 个目标"), len(tr.TargetIDs))
		}
		return fmt.Sprintf(d.tr("涉及目标：%s%s"), strings.Join(names, "、"), extra)
	}
	if tr.PrimaryReason != "" {
		return fmt.Sprintf(d.tr("%s · %s"), d.auditOriginLabel(tr.Origin), d.auditReasonLabel(tr.PrimaryReason))
	}
	return fmt.Sprintf(d.tr("来源：%s · 已写入本机历史"), d.auditOriginLabel(tr.Origin))
}

func (d *viewState) auditStageSummary(stageKey, state string, det *engine.AuditTraceDetail, steps []engine.AuditStep) string {
	tr := det.Trace
	switch stageKey {
	case "capture":
		if tr.Origin == "host_block" {
			return d.tr("宿主在读取正文前拦截")
		}
		if tr.Origin == "remote" {
			route := d.auditReceiveRouteLabel(auditReceiveTransfer(steps))
			return fmt.Sprintf("%s · %s", route, d.auditContentTypeLabel(tr.ContentType))
		}
		return fmt.Sprintf("%s · %s", d.auditOriginLabel(tr.Origin), d.auditContentTypeLabel(tr.ContentType))
	case "processing":
		if isAuditStageSkipped(state) {
			return d.tr("未进入处理阶段")
		}
		if len(steps) > 0 {
			return fmt.Sprintf(d.tr("执行了 %d 个处理步骤"), len(steps))
		}
		return d.auditStageStateLabel(state)
	case "commit":
		if tr.HistoryID != "" {
			return fmt.Sprintf(d.tr("已写入本地历史 #%s"), compactAuditID(tr.HistoryID))
		}
		if isAuditStageSkipped(state) || state == "blocked" {
			return d.tr("未写入本地历史")
		}
		return d.auditStageStateLabel(state)
	case "sync":
		if len(det.Attempts) > 0 {
			att := det.Attempts[len(det.Attempts)-1]
			if len(att.Targets) > 0 {
				return fmt.Sprintf(d.tr("%d 次尝试 · %d 个目标"), len(det.Attempts), len(att.Targets))
			}
			if att.ReasonCode != "" {
				return d.auditReasonLabel(att.ReasonCode)
			}
		}
		if tr.Origin == "remote" || tr.Origin == "external" {
			return d.tr("远端接收内容不二次转发")
		}
		if isAuditStageSkipped(state) {
			return d.tr("本次未发起同步")
		}
		return d.auditStageStateLabel(state)
	case "use":
		if len(steps) > 0 {
			return fmt.Sprintf(d.tr("%d 条使用/衍生记录"), len(steps))
		}
		return d.tr("本机审计尚无使用记录")
	case "end":
		if state == "active" {
			return d.tr("关联历史仍可查询")
		}
		return d.auditStageStateLabel(state)
	}
	return ""
}

func (d *viewState) auditStageDuration(stageKey, state string, steps []engine.AuditStep) string {
	if isAuditStageSkipped(state) {
		return "—"
	}
	if stageKey == "end" {
		if state == "active" {
			return d.tr("活跃中")
		}
		return d.auditStageStateLabel(state)
	}
	var totalMs int64
	for _, s := range steps {
		totalMs += s.DurationMs
	}
	if totalMs > 0 {
		return auditDuration(totalMs)
	}
	if stageKey == "use" && len(steps) > 0 {
		return fmt.Sprintf(d.tr("%d 次"), len(steps))
	}
	return "—"
}

func auditDuration(ms int64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.2f s", float64(ms)/1000)
	}
	return fmt.Sprintf("%d ms", ms)
}

func auditReceiveTransfer(steps []engine.AuditStep) *engine.AuditReceiveTransfer {
	for _, step := range steps {
		if step.Type == "receive.admitted" && step.Meta != nil {
			return step.Meta.ReceiveTransfer
		}
	}
	return nil
}

func auditTransportPathTone(path string) desktopkit.StatusTone {
	switch path {
	case "derp":
		return desktopkit.StatusWarning
	case "peer_relay":
		return desktopkit.StatusInfo
	default:
		return desktopkit.StatusPositive
	}
}

func (d *viewState) auditTransportPathLabel(path string) string {
	switch path {
	case "direct":
		return d.tr("UDP 直连")
	case "derp":
		return d.tr("DERP 中继")
	case "peer_relay":
		return d.tr("对等中继")
	case "unknown":
		return d.tr("路径未知")
	default:
		return ""
	}
}

func auditTargetRoute(steps []engine.AuditStep, attemptID, targetID, backendID string) (route, path string) {
	for _, st := range steps {
		if st.AttemptID != attemptID || st.Meta == nil {
			continue
		}
		if st.Meta.TargetID != targetID || st.Meta.BackendID != backendID {
			continue
		}
		if st.Meta.TransportPath == "" && st.Meta.Route != string(engine.RouteLANDirect) {
			continue
		}
		switch st.Type {
		case "sync.target_result":
			return st.Meta.Route, st.Meta.TransportPath
		case "sync.target_route":
			route, path = st.Meta.Route, st.Meta.TransportPath
		}
	}
	return route, path
}

func auditReceiveP2PTransportPath(transfer *engine.AuditReceiveTransfer) string {
	if transfer == nil || transfer.P2P == nil {
		return ""
	}
	return transfer.P2P.TransportPath
}

func (d *viewState) auditReceiveRouteLabel(transfer *engine.AuditReceiveTransfer) string {
	if transfer != nil {
		tp := auditReceiveP2PTransportPath(transfer)
		switch transfer.Route {
		case string(engine.RouteLANDirect):
			return d.tr("局域网直传")
		case string(engine.RouteP2P):
			switch tp {
			case "direct":
				return d.tr("仅 P2P（UDP 直连）")
			case "derp":
				return d.tr("仅 P2P（DERP 中继）")
			case "peer_relay":
				return d.tr("仅 P2P（对等中继）")
			default:
				return d.tr("仅 P2P")
			}
		case string(engine.RouteRelay):
			return d.tr("仅中转")
		case string(engine.RouteHybrid):
			switch tp {
			case "direct":
				return d.tr("P2P（UDP 直连）+ 中转")
			case "derp":
				return d.tr("P2P（DERP 中继）+ 中转")
			case "peer_relay":
				return d.tr("P2P（对等中继）+ 中转")
			default:
				return d.tr("P2P + 中转")
			}
		}
	}
	return d.tr("未记录")
}

func auditReceiveRouteColors(k desktopkit.Kit, transfer *engine.AuditReceiveTransfer) (bg, fg, dot ui.Color, hybrid bool) {
	if transfer != nil {
		switch transfer.Route {
		case string(engine.RouteLANDirect):
			bg, fg, dot = auditToneColors(k, desktopkit.StatusPositive)
			return bg, fg, dot, false
		case string(engine.RouteP2P):
			bg, fg, dot = auditToneColors(k, auditTransportPathTone(auditReceiveP2PTransportPath(transfer)))
			return bg, fg, dot, false
		case string(engine.RouteRelay):
			bg, fg, dot = auditToneColors(k, desktopkit.StatusInfo)
			return bg, fg, dot, false
		case string(engine.RouteHybrid):
			return k.Color("status-purple-background"), k.Color("status-purple-text"), k.Color("status-purple-text"), true
		}
	}
	bg, fg, dot = auditToneColors(k, desktopkit.StatusNeutral)
	return bg, fg, dot, false
}

func auditReceiveByteShare(partBytes, totalBytes int64) string {
	if totalBytes <= 0 || partBytes <= 0 {
		return "0%"
	}
	pct := float64(partBytes) * 100.0 / float64(totalBytes)
	if pct >= 99.95 {
		return "100%"
	}
	if pct < 0.1 {
		return "<0.1%"
	}
	return fmt.Sprintf("%.1f%%", pct)
}

func (d *viewState) renderAuditReceiveRoutePill(c *ui.Context, k desktopkit.Kit, transfer *engine.AuditReceiveTransfer) {
	bg, fg, dot, hybrid := auditReceiveRouteColors(k, transfer)
	ui.Row(c).Padding(2, 8).Gap(5).AlignItems(ui.Center).Radius(999).
		Background(bg).Border(1, fg.Alpha(0.24)).Shrink(0).Children(func() {
		if hybrid {
			_, _, p2pDot := auditToneColors(k, desktopkit.StatusPositive)
			_, _, relayDot := auditToneColors(k, desktopkit.StatusInfo)
			ui.Row(c.Key("split-dot")).Gap(1).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Box(c.Key("d1")).Size(5, 5).Radius(999).Background(p2pDot).Shrink(0)
				ui.Box(c.Key("d2")).Size(5, 5).Radius(999).Background(relayDot).Shrink(0)
			})
		} else {
			ui.Box(c.Key("dot")).Size(5.5, 5.5).Radius(999).Background(dot).Shrink(0)
		}
		ui.Text(c.Key("lbl"), d.auditReceiveRouteLabel(transfer)).
			FontSize(10.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

type auditReceiveStats struct {
	p2pChunks   int
	relayChunks int
	p2pBytes    int64
	relayBytes  int64
	chunked     bool
}

func (s auditReceiveStats) totalChunks() int  { return s.p2pChunks + s.relayChunks }
func (s auditReceiveStats) totalBytes() int64 { return s.p2pBytes + s.relayBytes }

func computeAuditReceiveStats(transfer *engine.AuditReceiveTransfer) auditReceiveStats {
	var st auditReceiveStats
	if transfer == nil {
		return st
	}
	if transfer.P2P != nil {
		st.p2pBytes = transfer.P2P.Bytes
		if transfer.P2P.Chunks != nil {
			st.chunked = true
			st.p2pChunks = *transfer.P2P.Chunks
		}
	}
	if transfer.Relay != nil {
		st.relayBytes = transfer.Relay.Bytes
		if transfer.Relay.Chunks != nil {
			st.chunked = true
			st.relayChunks = *transfer.Relay.Chunks
		}
	}
	return st
}

func (d *viewState) renderAuditReceiveTransferBox(c *ui.Context, k desktopkit.Kit, pal auditPalette, transfer *engine.AuditReceiveTransfer, narrow bool) {
	st := computeAuditReceiveStats(transfer)
	ui.Column(c).Radius(9).Border(1, pal.sep).Background(pal.cardSubtleBg).Clip().Children(func() {
		d.renderAuditReceiveTransferHeader(c.Key("head"), k, pal, transfer, st)

		if transfer == nil {
			ui.Column(c.Key("legacy")).Padding(10, 11).Gap(4).Children(func() {
				ui.Text(c.Key("t"), d.tr("传输路径")+" · "+d.tr("未记录")).
					FontSize(12).FontWeight(600).TextColor(k.Color("text-primary"))
				ui.Text(c.Key("desc"), d.tr("旧记录未采集传输路径与分块明细。")).
					FontSize(11.5).TextColor(k.Color("text-secondary"))
			})
			return
		}
		if transfer.Route == string(engine.RouteLANDirect) {
			return
		}

		ui.Column(c.Key("inner")).Padding(10, 11).Gap(9).Children(func() {
			d.renderAuditReceiveChunkBar(c.Key("viz"), k, pal, transfer, st, narrow)
			d.renderAuditReceivePathCards(c.Key("cards"), k, pal, transfer, st, narrow)
		})
	})
}

func (d *viewState) renderAuditReceiveTransferHeader(c *ui.Context, k desktopkit.Kit, pal auditPalette, transfer *engine.AuditReceiveTransfer, st auditReceiveStats) {
	ui.Row(c).Padding(7, 11).Gap(8).AlignItems(ui.Center).Wrap().
		Background(pal.insetBg).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
		ui.Row(c.Key("left")).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Wrap().Children(func() {
			d.renderAuditReceiveRoutePill(c.Key("route"), k, transfer)
			if transfer != nil {
				d.renderAuditReceiveDeliveryChip(c.Key("mode"), k, pal, transfer.DeliveryMode)
			}
		})

		if transfer == nil {
			ui.Text(c.Key("sum"), d.tr("传输路径")).FontSize(11).
				TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
			return
		}
		if transfer.Route == string(engine.RouteLANDirect) {
			return
		}
		summary := humanBytes(st.totalBytes())
		if st.chunked {
			summary = fmt.Sprintf(d.tr("共 %d 块"), st.totalChunks()) + " · " + summary
		}
		ui.Text(c.Key("sum"), summary).FontSize(11).FontWeight(600).FontFeatures("tnum").
			TextColor(k.Color("text-secondary")).SingleLine().Shrink(0)
	})
}

func (d *viewState) renderAuditReceiveDeliveryChip(c *ui.Context, k desktopkit.Kit, pal auditPalette, mode string) {
	switch mode {
	case string(engine.DeliveryLive):
		d.renderAuditNeutralChip(c, k, pal, d.tr("实时接收"))
	case string(engine.DeliveryCatchup):
		bg, fg, _ := auditToneColors(k, desktopkit.StatusWarning)
		ui.Box(c).Padding(1.5, 6).Radius(5).Background(bg).Border(1, fg.Alpha(0.26)).Shrink(0).Children(func() {
			ui.Text(c.Key("t"), d.tr("补收")).FontSize(10.5).FontWeight(600).TextColor(fg).SingleLine()
		})
	}
}

func (d *viewState) renderAuditReceiveChunkBar(c *ui.Context, k desktopkit.Kit, pal auditPalette, transfer *engine.AuditReceiveTransfer, st auditReceiveStats, narrow bool) {
	_, _, p2pBar := auditToneColors(k, desktopkit.StatusPositive)
	relayBg, relayFg, relayBar := auditToneColors(k, desktopkit.StatusInfo)
	totalBytes := st.totalBytes()

	if !st.chunked {
		var barBg, barFg ui.Color
		var label string
		if transfer.Route == string(engine.RouteRelay) {
			barBg, barFg, label = relayBg, relayFg, d.tr("普通中转流（未启用分块）")
		} else {
			tp := auditReceiveP2PTransportPath(transfer)
			barBg, barFg, _ = auditToneColors(k, auditTransportPathTone(tp))
			switch tp {
			case "direct":
				label = d.tr("P2P 直连流（UDP，未启用分块）")
			case "derp":
				label = d.tr("P2P 中继流（DERP，未启用分块）")
			case "peer_relay":
				label = d.tr("P2P 对等中继流（未启用分块）")
			default:
				label = d.tr("普通 P2P 流（未启用分块）")
			}
		}
		ui.Row(c).Height(24).Padding(0, 10).Gap(8).AlignItems(ui.Center).Radius(6).
			Background(barBg).Border(1, barFg.Alpha(0.24)).Children(func() {
			ui.Text(c.Key("lbl"), label).FontSize(11).FontWeight(600).TextColor(barFg).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c.Key("sz"), humanBytes(totalBytes)).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(barFg).SingleLine().Shrink(0)
		})
		return
	}

	var shareParts []string
	if st.p2pBytes > 0 {
		shareParts = append(shareParts, "P2P "+auditReceiveByteShare(st.p2pBytes, totalBytes))
	}
	if st.relayBytes > 0 {
		shareParts = append(shareParts, d.tr("中转")+" "+auditReceiveByteShare(st.relayBytes, totalBytes))
	}

	ui.Column(c).Gap(5).Children(func() {
		ui.Row(c.Key("hdr")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("lbl"), d.tr("分块路径归属汇总")).FontSize(11).TextColor(k.Color("text-tertiary")).Grow(1).MinWidth(0).SingleLine()
			if len(shareParts) > 0 {
				ui.Text(c.Key("pct"), strings.Join(shareParts, " · ")).FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
			}
		})

		d.renderAuditReceiveChunkBlocks(c.Key("blocks"), k, st, narrow)

		if totalBytes > 0 {
			ui.Row(c.Key("ratio")).Height(4).Gap(2).Radius(999).Background(pal.insetBg).Clip().Children(func() {
				if st.p2pBytes > 0 {
					ui.Box(c.Key("p2p")).Grow(float32(st.p2pBytes)).MinWidth(4).Height(4).Radius(999).Background(p2pBar)
				}
				if st.relayBytes > 0 {
					ui.Box(c.Key("rly")).Grow(float32(st.relayBytes)).MinWidth(4).Height(4).Radius(999).Background(relayBar)
				}
			})
		}
	})
}

func (d *viewState) renderAuditReceiveChunkBlocks(c *ui.Context, k desktopkit.Kit, st auditReceiveStats, narrow bool) {
	p2pBg, p2pFg, p2pBar := auditToneColors(k, desktopkit.StatusPositive)
	relayBg, relayFg, relayBar := auditToneColors(k, desktopkit.StatusInfo)
	maxDiscrete := 12
	if narrow {
		maxDiscrete = 8
	}

	ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
		total := st.totalChunks()
		if total <= maxDiscrete {
			for i := 0; i < st.p2pChunks; i++ {
				ui.Row(c.Key(fmt.Sprintf("p2p-%d", i))).Grow(1).MinWidth(0).Height(18).Radius(4).Center().Clip().
					Background(p2pBg).Border(1, p2pBar.Alpha(0.45)).Children(func() {
					ui.Text(c.Key("t"), "P2P").FontSize(9.5).FontWeight(700).TextColor(p2pFg).SingleLine()
				})
			}
			for i := 0; i < st.relayChunks; i++ {
				ui.Row(c.Key(fmt.Sprintf("rly-%d", i))).Grow(1).MinWidth(0).Height(18).Radius(4).Center().Clip().
					Background(relayBg).Border(1, relayBar.Alpha(0.45)).Children(func() {
					ui.Text(c.Key("t"), d.tr("中转")).FontSize(9.5).FontWeight(700).TextColor(relayFg).SingleLine()
				})
			}
			return
		}
		renderGroupedChunkSegment(c.Key("p2p-grp"), st.p2pChunks, total, "P2P · "+fmt.Sprintf(d.tr("%d 块"), st.p2pChunks), p2pBg, p2pFg, p2pBar)
		renderGroupedChunkSegment(c.Key("rly-grp"), st.relayChunks, total, d.tr("中转")+" · "+fmt.Sprintf(d.tr("%d 块"), st.relayChunks), relayBg, relayFg, relayBar)
	})
}

func renderGroupedChunkSegment(c *ui.Context, count, total int, label string, bg, fg, bar ui.Color) {
	if count <= 0 || total <= 0 {
		return
	}
	const minLabelRatio = 0.18
	showLabel := float64(count)/float64(total) >= minLabelRatio
	ui.Row(c).Grow(float32(count)).MinWidth(8).Height(18).Radius(4).Center().Clip().
		Background(bg).Border(1, bar.Alpha(0.45)).Children(func() {
		if showLabel {
			ui.Text(c.Key("t"), label).FontSize(9.5).FontWeight(700).FontFeatures("tnum").TextColor(fg).SingleLine()
		}
	})
}

func (d *viewState) renderAuditReceivePathCards(c *ui.Context, k desktopkit.Kit, pal auditPalette, transfer *engine.AuditReceiveTransfer, st auditReceiveStats, narrow bool) {
	totalBytes := st.totalBytes()
	p2pTitle := d.tr("P2P 接收")
	p2pTone := desktopkit.StatusPositive
	if tp := auditReceiveP2PTransportPath(transfer); tp != "" {
		if lbl := d.auditTransportPathLabel(tp); lbl != "" {
			p2pTitle = d.tr("P2P 接收") + " · " + lbl
		}
		p2pTone = auditTransportPathTone(tp)
	}
	renderBoth := func(parent *ui.Context, grow bool) {
		d.renderAuditReceivePathCard(parent.Key("p2p"), k, pal, p2pTitle, transfer.P2P, p2pTone, st.chunked, totalBytes, grow)
		d.renderAuditReceivePathCard(parent.Key("relay"), k, pal, d.tr("中转接收"), transfer.Relay, desktopkit.StatusInfo, st.chunked, totalBytes, grow)
	}
	if narrow {
		ui.Column(c).Gap(8).Children(func() {
			renderBoth(c, false)
		})
		return
	}
	ui.Row(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
		renderBoth(c, true)
	})
}

func (d *viewState) renderAuditReceivePathCard(c *ui.Context, k desktopkit.Kit, pal auditPalette, title string, path *engine.AuditReceivePath, tone desktopkit.StatusTone, chunked bool, totalBytes int64, grow bool) {
	toneBg, toneFg, toneDot := auditToneColors(k, tone)
	active := path != nil

	cardBg, borderCol, dotCol := pal.cardSubtleBg, pal.sep, pal.skipDot
	shareText, shareBg, shareFg := "0%", pal.insetBg, k.Color("text-tertiary")
	if active {
		cardBg, borderCol, dotCol = pal.cardBg, toneFg.Alpha(0.26), toneDot
		shareText = auditReceiveByteShare(path.Bytes, totalBytes)
		shareBg, shareFg = toneBg, toneFg
	}

	card := ui.Column(c).Radius(8).Border(1, borderCol).Background(cardBg).Clip()
	if grow {
		card.Grow(1).MinWidth(0)
	}
	if !active {
		card.Opacity(0.75)
	}

	card.Children(func() {
		if active {
			ui.Box(c.Key("bar")).Absolute().Left(0).Top(0).Bottom(0).Width(3).Background(toneDot)
		}

		ui.Column(c.Key("pad")).Padding(8, 10, 8, 12).Gap(6).Children(func() {
			ui.Row(c.Key("top")).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Row(c.Key("name")).Gap(5).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					ui.Box(c.Key("d")).Size(6, 6).Radius(999).Background(dotCol).Shrink(0)
					ui.Text(c.Key("t"), title).FontSize(11.5).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
				})
				ui.Box(c.Key("share")).Padding(1, 6).Radius(999).Background(shareBg).Shrink(0).Children(func() {
					ui.Text(c.Key("t"), shareText).FontSize(10).FontWeight(600).FontFeatures("tnum").TextColor(shareFg).SingleLine()
				})
			})

			d.renderAuditReceivePathMetrics(c.Key("metrics"), k, path, chunked)

			ui.Row(c.Key("foot")).Padding(5, 0, 0, 0).Gap(6).AlignItems(ui.Center).
				InsetShadow(0, 1, 0, 0, pal.sep).Children(func() {
				ui.Text(c.Key("k"), d.tr("累计耗时")).FontSize(11).TextColor(k.Color("text-tertiary")).Grow(1).MinWidth(0).SingleLine()
				ui.Text(c.Key("v"), d.auditReceivePathDuration(path)).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine().Shrink(0)
			})
		})
	})
}

func (d *viewState) renderAuditReceivePathMetrics(c *ui.Context, k desktopkit.Kit, path *engine.AuditReceivePath, chunked bool) {
	if path == nil {
		unusedText := d.tr("未使用")
		if chunked {
			unusedText = fmt.Sprintf(d.tr("%d 块"), 0) + " · " + unusedText
		}
		ui.Text(c.Key("unused"), unusedText).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
		return
	}
	chunkLabel := d.tr("分块不适用")
	chunkFontSize := float32(12)
	if path.Chunks != nil {
		chunkLabel = fmt.Sprintf(d.tr("%d 块"), *path.Chunks)
		chunkFontSize = 14.5
	}
	ui.Row(c.Key("primary")).Gap(6).AlignItems(ui.Baseline).Wrap().Children(func() {
		ui.Text(c.Key("chunks"), chunkLabel).FontSize(chunkFontSize).FontWeight(700).FontFeatures("tnum").
			TextColor(k.Color("text-primary")).SingleLine()
		ui.Text(c.Key("bytes"), humanBytes(path.Bytes)).FontSize(11.5).FontWeight(500).FontFeatures("tnum").
			TextColor(k.Color("text-secondary")).SingleLine()
	})
}

func (d *viewState) auditReceivePathDuration(path *engine.AuditReceivePath) string {
	if path == nil {
		return "—"
	}
	if path.DurationMs == nil {
		return d.tr("未记录")
	}
	return auditDuration(*path.DurationMs)
}

func (d *viewState) auditStageKV(stageKey string, det *engine.AuditTraceDetail, steps []engine.AuditStep) [][2]string {
	tr := det.Trace
	switch stageKey {
	case "capture":
		var rows [][2]string
		rows = append(rows, [2]string{d.tr("入口类型"), fmt.Sprintf("%s (origin=%s)", d.auditOriginLabel(tr.Origin), tr.Origin)})
		if src := d.auditSourceDisplay(tr); src != "" {
			if tr.SourceAppPlatform != "" {
				src += " (" + tr.SourceAppPlatform + ")"
			}
			rows = append(rows, [2]string{d.tr("来源应用"), src})
		}
		if tr.ContentType != "" {
			ct := d.auditContentTypeLabel(tr.ContentType)
			if tr.SizeBytes >= 0 {
				ct += " · " + humanBytes(tr.SizeBytes)
			}
			rows = append(rows, [2]string{d.tr("内容类型"), ct})
		}
		if tr.OSMarker != "" {
			rows = append(rows, [2]string{d.tr("系统敏感标记"), tr.OSMarker})
		}
		if tr.Origin == "host_block" && tr.PrimaryReason != "" {
			rows = append(rows, [2]string{d.tr("原因码"), tr.PrimaryReason})
		}
		return rows
	case "commit":
		var rows [][2]string
		if tr.HistoryID != "" {
			rows = append(rows, [2]string{d.tr("历史条目 ID"), tr.HistoryID})
		}
		rows = append(rows, [2]string{d.tr("落库结果"), d.auditStageStateLabel(tr.Stages.Commit)})
		for _, s := range steps {
			if s.ReasonCode != "" {
				rows = append(rows, [2]string{d.tr("原因"), d.auditReasonLabel(s.ReasonCode)})
				break
			}
		}
		return rows
	case "end":
		retDays := d.audit.availability.RetentionDays
		if retDays <= 0 {
			retDays = 30
		}
		return [][2]string{
			{d.tr("当前状态"), d.auditStageStateLabel(tr.Stages.End)},
			{d.tr("审计保留"), fmt.Sprintf(d.tr("默认 %d 天，仅存本机"), retDays)},
		}
	}
	return nil
}

func (d *viewState) auditStepKV(st engine.AuditStep) [][2]string {
	var rows [][2]string
	if st.ActorID != "" {
		rows = append(rows, [2]string{d.tr("执行者"), st.ActorID})
	}
	if st.ReasonCode != "" {
		rows = append(rows, [2]string{d.tr("原因"), d.auditReasonLabel(st.ReasonCode)})
	}
	if st.Meta != nil {
		if st.Meta.TargetID != "" && st.Meta.TargetID != st.ActorID {
			rows = append(rows, [2]string{d.tr("涉及对象"), st.Meta.TargetID})
		}
		if st.Meta.RemovedCount != nil {
			rows = append(rows, [2]string{d.tr("清理数量"), fmt.Sprintf(d.tr("%d 条"), *st.Meta.RemovedCount)})
		}
	}
	return rows
}

func (d *viewState) auditSubRowDetails(st engine.AuditStep) (phase, title, desc string) {
	switch st.Type {
	case "processor.guard":
		phase = "guard"
	case "processor.annotate":
		phase = "annotate"
	case "enrich.completed", "enrich.failed":
		phase = "enrich"
	case "use.action_invoked", "use.action_finished":
		phase = "action"
	case "use.apply_requested", "use.applied", "use.apply_failed", "use.apply_deferred", "use.apply_invalidated":
		phase = "apply"
	}
	title = d.auditStepTypeLabel(st.Type)
	if st.ActorID != "" {
		title = st.ActorID
	}

	var parts []string
	if st.ActorID != "" {
		parts = append(parts, d.auditStepTypeLabel(st.Type))
	}
	if st.ReasonCode != "" {
		parts = append(parts, d.auditReasonLabel(st.ReasonCode))
	}
	if st.Meta != nil {
		if st.Meta.Persist != nil && st.Meta.Sync != nil {
			parts = append(parts, fmt.Sprintf("persist=%v, sync=%v", *st.Meta.Persist, *st.Meta.Sync))
		}
		if len(st.Meta.AddedTags) > 0 {
			parts = append(parts, d.tr("标签：")+strings.Join(st.Meta.AddedTags, ", "))
		}
		if st.Meta.ActionKey != "" {
			parts = append(parts, st.Meta.ActionKey)
		}
		if lbl := d.auditTransportPathLabel(st.Meta.TransportPath); lbl != "" {
			parts = append(parts, lbl)
		}
		switch st.Meta.ExternalEffect {
		case "confirmed":
			parts = append(parts, d.tr("已确认外部效应"))
		case "unknown":
			parts = append(parts, d.tr("外部效应未知"))
		}
	}
	desc = strings.Join(parts, " · ")
	return phase, title, desc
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
	case "receive.rejected":
		return d.tr("入站接收被拒绝")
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
	case "large_file_auto_sync_blocked":
		return d.tr("大文件未自动同步")
	case "timeout":
		return d.tr("超时")
	case "transport_error":
		return d.tr("传输错误")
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

func compactAuditID(id string) string {
	for _, p := range []string{"hist_", "trc_", "att_"} {
		if strings.HasPrefix(id, p) && len(id) > len(p) {
			id = id[len(p):]
			break
		}
	}
	if len(id) <= 8 {
		return id
	}
	return id[:8]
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
