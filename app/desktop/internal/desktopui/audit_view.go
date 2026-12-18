package desktopui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type auditPalette struct {
	workspaceBg  style.Color
	cardBg       style.Color
	cardSubtleBg style.Color
	cardHoverBg  style.Color
	rowHoverBg   style.Color
	pillBg       style.Color
	insetBg      style.Color
	sep          style.Color
	cardBorder   style.Color
	rowSelected  style.Color
	accentBar    style.Color
	skipDot      style.Color
	bannerBg     style.Color
	bannerBorder style.Color
	bannerFg     style.Color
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

func auditTraceTimeMs(tr engineapi.AuditTraceSummary) int64 {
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
	items []engineapi.AuditTraceSummary
}

func (d *viewState) groupAuditTracesByDay(traces []engineapi.AuditTraceSummary) []auditDayGroup {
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

func (d *viewState) renderAuditTraceRow(k desktopkit.Kit, pal auditPalette, tr engineapi.AuditTraceSummary) {
	selected := func() bool { d.viewRevision().Get(); return d.audit.selectedID == tr.TraceID }
	row := ui.ButtonBase().Key(tr.TraceID).
		Role(ui.RoleOption).
		Label(d.auditTraceTitle(tr)).
		Style(style.Padding(11, 14), style.Gap(10), style.Align(style.Start), style.Justify(style.Start), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true}))
	row.AccessSelected(selected).Style(style.Dynamic(func() style.Attr {
		if selected() {
			return style.Background(pal.rowSelected)
		}
		return style.Hover(style.Background(pal.rowHoverBg))
	}))
	row.Children(func() {
		ui.Show(selected, func() {
			ui.Box().Key("sel-bar").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(3), style.Background(pal.accentBar))
		})

		// Left 28x28 semantic origin tile
		d.renderAuditOriginTile(k, tr)

		// Right 3-line calm summary column
		ui.Column().Key("main").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			// Line 1: title + timestamp
			ui.Row().Key("top").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(d.auditTraceTitle(tr)).Key("title").
					Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(formatAuditShortTime(auditTraceTimeMs(tr))).Key("time").
					Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.NoShrink(true))
			})

			// Line 2: single-line outcome summary
			if sub := d.auditTraceSubtitle(tr); sub != "" {
				ui.Text(sub).Key("sub").
					Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
			}

			// Line 3: compact 6-segment micro-bar (left) + single status pill (right)
			ui.Row().Key("foot").Style(style.Gap(8), style.Align(style.Center), style.Margin(2, 0, 0, 0)).Children(func() {
				d.renderAuditMicroBar(k, pal, tr)
				ui.Box().Key("sp").Style(style.Grow(1))
				d.renderImpactBadge(k, tr.Impact, tr.PrimaryReason)
			})
		})
	})

	row.OnClick(func() {
		d.audit.returnTraceID = ""
		d.selectAuditTrace(tr.TraceID)
		d.audit.detailOpen = true

		d.live.loadAuditDetail(d, tr.TraceID, false)
		d.publishView()
	})
}

func (d *viewState) renderAuditOriginTile(k desktopkit.Kit, tr engineapi.AuditTraceSummary) {
	icon, hue := auditOriginTileSpec(tr)
	bg := k.Color("status-" + hue + "-background")
	fg := k.Color("status-" + hue + "-text")
	ui.Row().Style(style.Width(28), style.Height(28), style.Radius(8), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Margin(1, 0, 0, 0), style.Background(bg)).Children(func() {
		k.Icon(icon, 15).Key("ic").Style(style.TextColor(fg))
	})
}

func auditOriginTileSpec(tr engineapi.AuditTraceSummary) (desktopkit.IconName, string) {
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

func (d *viewState) renderAuditMicroBar(k desktopkit.Kit, pal auditPalette, tr engineapi.AuditTraceSummary) {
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

	ui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		for i, st := range states {
			col := auditStageDotColor(k, pal, st)
			ui.Box().Key(fmt.Sprintf("seg-%d", i)).Style(style.Width(12), style.Height(3.5), style.Radius(999), style.Background(col), style.NoShrink(true))
		}
	})
}

func (d *viewState) renderAuditStatusPill(k desktopkit.Kit, label string, tone desktopkit.StatusTone) {
	bg, fg, dot := auditToneColors(k, tone)
	ui.Row().Style(style.Padding(2, 7), style.Gap(4), style.Align(style.Center), style.Radius(999), style.Background(bg), style.NoShrink(true)).Children(func() {
		ui.Box().Key("dot").Style(style.Width(5), style.Height(5), style.Radius(999), style.Background(dot), style.NoShrink(true))
		ui.Text(label).Key("t").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func (d *viewState) renderAuditNeutralChip(k desktopkit.Kit, pal auditPalette, label string) {
	ui.Box().Style(style.Padding(1.5, 6), style.Radius(5), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep), style.NoShrink(true)).Children(func() {
		ui.Text(label).Key("t").Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
	})
}

func (d *viewState) renderAuditInspector(k desktopkit.Kit, pal auditPalette, singlePane bool, inspectorW float32) {
	if d.audit.selectedID == "" {
		ui.Column().Key("none").Style(style.Padding(56, 24), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Row().Key("ic-box").Style(style.Width(46), style.Height(46), style.Radius(13), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.insetBg)).Children(func() {
				k.Icon(desktopkit.IconShield, 22).Key("ic").Style(style.TextColor(k.Color("text-tertiary")))
			})
			ui.Text(d.tr("选择左侧追踪，查看本机可核验的生命周期证据")).Key("t").
				Style(style.TextColor(k.Color("text-tertiary")), style.FontSize(13))
		})
		return
	}
	if d.audit.detailFailed {
		ui.Column().Key("loading").Style(style.Padding(48, 24), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(d.tr("追踪详情不可用。")).Key("t").Style(style.TextColor(k.Color("text-secondary")), style.FontSize(13))
		})
		return
	}
	if d.audit.detail == nil {
		ui.Column().Key("loading").Style(style.Padding(48, 24), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(d.tr("正在加载追踪详情…")).Key("t").Style(style.TextColor(k.Color("text-secondary")), style.FontSize(13))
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

	d.renderAuditInspectorHeader(k, pal, det, singlePane, narrowHead, headPadH)
	d.renderAuditInspectorBody(k, pal, det, narrowGrid, headPadH)
}

func (d *viewState) renderAuditInspectorHeader(k desktopkit.Kit, pal auditPalette, det *engineapi.AuditTraceDetail, singlePane, narrowHead bool, headPadH float32) {
	tr := det.Trace
	ui.Column().Key("insp-head").Style(style.Padding(12, headPadH, 10, headPadH), style.Gap(7), style.Background(pal.workspaceBg), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
		if singlePane {
			ui.Row().Key("back-row").Children(func() {
				d.renderAuditLinkButton(k, d.tr("← 返回追踪列表"), func() {
					d.audit.detailOpen = false
					d.publishView()
				})
			})
		}
		if d.audit.returnTraceID != "" {
			ui.Row().Key("ret-row").Children(func() {
				k.Button(d.tr("返回原追踪"), desktopkit.ButtonProps{
					Variant: desktopkit.Subtle,
					Icon:    desktopkit.IconBack,
					Size:    desktopkit.SizeSmall,
				}).Key("return-trace").Style(style.Height(26), style.Radius(6)).OnClick(func() {
					d.selectAuditTrace(d.audit.returnTraceID)
					d.audit.returnTraceID = ""
					d.live.loadAuditDetail(d, d.audit.selectedID, false)
					d.publishView()
				})
			})
		}

		// Row 1: Title + Status Pill + Uniform 28px Actions
		if narrowHead {
			ui.Column().Key("head-top-stack").Style(style.Gap(7)).Children(func() {
				d.renderAuditHeaderTitle(k, tr)
				d.renderAuditHeaderActions(k, tr)
			})
		} else {
			ui.Row().Key("head-top").Style(style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
				d.renderAuditHeaderTitle(k, tr)
				d.renderAuditHeaderActions(k, tr)
			})
		}

		// Row 2: Compact single-line metadata
		d.renderAuditHeaderMeta(k, pal, tr)

		// Row 3: Single sleek 26px 6-stage interactive ribbon
		if tr.Kind != "system" {
			d.renderAuditStageRibbon(k, pal, det)
		}
	})
}

func (d *viewState) renderAuditHeaderTitle(k desktopkit.Kit, tr engineapi.AuditTraceSummary) {
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
		ui.Text(d.auditTraceTitle(tr)).Key("title").
			Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.MinWidth(0))
		d.renderImpactBadge(k, tr.Impact, tr.PrimaryReason)
	})
}

func (d *viewState) renderAuditHeaderActions(k desktopkit.Kit, tr engineapi.AuditTraceSummary) {
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if tr.HistoryID != "" {
			if d.audit.detailHistoryAvailable {
				k.Button(d.tr("重新发送"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconSend}).
					Key("resend").Style(style.Height(28), style.Radius(7)).OnClick(func() {
					d.startHistorySend(tr.HistoryID, "all", "", engine.Operation{})
					d.publishView()
				})
			} else {
				k.Button(d.tr("重新发送不可用"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Disabled: true}).
					Key("resend-disabled").Style(style.Height(28), style.Radius(7))
			}
		}
		k.Button(d.tr("导出"), desktopkit.ButtonProps{
			Size: desktopkit.SizeSmall, Icon: desktopkit.IconDownload, Label: d.tr("导出此追踪"), Tooltip: d.tr("导出此追踪"),
		}).Key("export-one").Style(style.Height(28), style.Radius(7)).Disabled(func() bool {
			d.viewRevision().Get()
			unavailable, _, exporting := d.auditManagementStatus()
			return unavailable || exporting || d.audit.management.export == nil
		}).OnClick(func() { d.openAuditExport("selected") })
	})
}

func (d *viewState) renderAuditHeaderMeta(k desktopkit.Kit, pal auditPalette, tr engineapi.AuditTraceSummary) {
	metaText := fmt.Sprintf("%s · %s%s", formatAuditFullTime(auditTraceTimeMs(tr)), d.tr("来源："), d.auditSourceDisplay(tr))
	ui.Row().Key("meta-row").Style(style.Height(22), style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
		ui.Text(metaText).Key("meta").
			Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))

		idBtn := ui.ButtonBase().Key("tid-btn").Label(d.tr("复制 Trace ID")).
			Style(style.Height(20), style.Padding(0, 6), style.Gap(4), style.Radius(5), style.Align(style.Center), style.NoShrink(true), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep), style.Cursor(style.CursorPointer))
		idBtn.Style(style.Hover(style.BorderColor(k.Color("border-button-hover"))))
		idBtn.Children(func() {
			ui.Text(shortID(tr.TraceID)).Key("t").Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
			k.Icon(desktopkit.IconCopy, 10).Key("ic").Style(style.TextColor(k.Color("text-tertiary")))
		})
		idBtn.OnClick(func() {
			d.copyPreviewText(tr.TraceID, d.tr("已复制 Trace ID"))
		})

		if tr.HistoryID != "" {
			hLabel := "#" + compactAuditID(tr.HistoryID)
			if !d.audit.detailHistoryAvailable {
				hLabel += d.tr(" · 已移除")
			}
			d.renderAuditNeutralChip(k, pal, hLabel)
		}
	})
}

func (d *viewState) renderAuditInspectorBody(k desktopkit.Kit, pal auditPalette, det *engineapi.AuditTraceDetail, narrowGrid bool, headPadH float32) {
	tr := det.Trace
	ui.Column().Key("insp-body").Style(style.Padding(12, headPadH, 24, headPadH), style.Gap(11)).Children(func() {
		if tr.Incomplete {
			bg, edge, fg := deviceWarnBannerSurface(k)
			ui.Row().Key("inc-callout").Style(style.Padding(9, 12), style.Gap(9), style.Align(style.Start), style.Radius(9), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
				k.Icon(desktopkit.IconWarning, 14).Key("ic").Style(style.TextColor(fg)).Style(style.Shrink(0))
				ui.Textf(d.tr("审计记录不完整（%s）：部分在途步骤未收到终态回执，受影响结果已标记为「未知」。"), d.auditReasonLabel(tr.IncompleteReason)).Key("txt").
					Style(style.FontSize(11.5), style.TextColor(fg), style.Grow(1))
			})
		}

		mode := d.auditModeValue()
		showJSON := func() bool { return mode.Get() == "json" }
		ui.Row().Key("view-bar").Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Text(func() string {
				if showJSON() {
					return d.tr("白名单结构化字段")
				}
				return d.tr("阶段证据时间线")
			}).Key("lbl").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(k.Color("text-secondary")),
				style.Grow(1), style.MinWidth(100), style.SingleLine(true))
			k.SegmentedControl(desktopkit.SegmentedControlProps{
				Label: d.tr("详情视图模式"), Value: mode, Toolbar: true,
				Items: []desktopkit.SegmentedItem{
					{Value: "timeline", Label: d.tr("时间线")}, {Value: "json", Label: d.tr("白名单 JSON")},
				},
			}).Key("mode-seg")
		})
		ui.Show(showJSON, func() {
			d.renderAuditJSONPanel(k, pal, det)
		}, func() {
			if tr.Kind == "system" {
				d.renderAuditSystemTimeline(k, pal, det, narrowGrid)
			} else {
				d.renderAuditCopyTimeline(k, pal, det, narrowGrid)
			}
		})

	})
}

func (d *viewState) auditModeValue() *ui.Signal[string] {
	if d.audit.mode == nil {
		d.audit.mode = ui.NewSignal("timeline")
	}
	return d.audit.mode
}

func (d *viewState) renderAuditStageRibbon(k desktopkit.Kit, pal auditPalette, det *engineapi.AuditTraceDetail) {
	c := ui.Current()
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

	ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Wrap(true), style.Padding(2, 0, 0, 0)).Children(func() {
		for i, it := range items {
			isSkip := isAuditStageSkipped(it.state)
			dotCol := auditStageDotColor(k, pal, it.state)
			pill := ui.ButtonBase().Key("p-"+it.key).Label(it.name).
				Style(style.Height(24), style.Padding(0, 8), style.Gap(5), style.Radius(6), style.Align(style.Center), style.Background(pal.pillBg), style.BorderWidth(1), style.BorderColor(pal.sep), style.Cursor(style.CursorPointer), style.NoShrink(true))
			if isSkip {
				pill.Style(ui.LiveOpacity(0.56))
			}
			pill.Style(style.Hover(style.Background(pal.cardHoverBg), style.BorderColor(k.Color("border-button-hover"))))
			pill.Children(func() {
				ui.Box().Key("d").Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(dotCol), style.NoShrink(true))
				ui.Text(it.name).Key("n").Style(style.FontSize(11), style.FontWeight(500), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
			pill.OnClick(func() {
				d.auditModeValue().Set("timeline")
				if d.audit.collapsedStages == nil {
					d.audit.collapsedStages = map[string]bool{}
				}
				d.audit.collapsedStages[tr.TraceID+":"+it.key] = false
				d.audit.highlightStage = it.key
				until := time.Now().Add(900 * time.Millisecond)
				d.audit.highlightUntil = until
				d.publishView()
				c.After(900*time.Millisecond, func() {
					if d.audit.highlightUntil.Equal(until) {
						d.audit.highlightStage = ""
						d.publishView()
					}
				})
			})
			if i < len(items)-1 {
				ui.Box().Key(fmt.Sprintf("sep-%d", i)).Style(style.Width(8), style.Height(1), style.Background(pal.sep), style.NoShrink(true))
			}
		}
	})
}

func (d *viewState) renderAuditCopyTimeline(k desktopkit.Kit, pal auditPalette, det *engineapi.AuditTraceDetail, narrow bool) {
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

	ui.Column().Style(style.Gap(10)).Children(func() {
		for i, st := range stages {
			isLast := i == len(stages)-1
			d.renderAuditTimelineStage(k, pal, st.key, st.label, st.state, det, isLast, narrow)
		}
	})
}

func (d *viewState) renderAuditSystemTimeline(k desktopkit.Kit, pal auditPalette, det *engineapi.AuditTraceDetail, narrow bool) {
	if len(det.Steps) == 0 {
		d.renderAuditTimelineStage(k, pal, det.Trace.EntryType, d.auditStepTypeLabel(det.Trace.EntryType), "ok", det, true, narrow)
		return
	}
	ui.Column().Style(style.Gap(10)).Children(func() {
		for i, st := range det.Steps {
			isLast := i == len(det.Steps)-1
			d.renderAuditSystemStepNode(k, pal, st, isLast, narrow)
		}
	})
}

func (d *viewState) renderAuditSystemStepNode(k desktopkit.Kit, pal auditPalette, st engineapi.AuditStep, isLast, narrow bool) {
	ui.Row().Style(style.Gap(12), style.Align(style.Stretch)).Children(func() {
		d.renderAuditStageRail(k, pal, st.Status, isLast)
		ui.Column().Key("card").Style(style.Grow(1), style.MinWidth(0), style.Background(pal.cardBg), style.Radius(10), style.BorderWidth(1), style.BorderColor(pal.cardBorder)).Children(func() {
			ui.Row().Key("head").Style(style.Padding(10, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(d.auditStepTypeLabel(st.Type)).Key("name").
					Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.Grow(1), style.MinWidth(0))
				if st.DurationMs > 0 {
					ui.Textf("%d ms", st.DurationMs).Key("dur").
						Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")))
				}
				d.renderAuditStatusPill(k, d.auditStageStateLabel(st.Status), stageStateTone(st.Status))
			})
			kvs := d.auditStepKV(st)
			if len(kvs) > 0 {
				ui.Column().Key("body").Style(style.Padding(10, 14, 12, 14), style.Gap(8), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
					d.renderAuditKVGrid(k, kvs, narrow)
				})
			}
		})
	})
}

func (d *viewState) renderAuditStageRail(k desktopkit.Kit, pal auditPalette, state string, isLast bool) {
	markerBg, markerBorder, markerFg := auditMarkerColors(k, pal, state)
	glyph := auditStageGlyph(state)

	ui.Column().Style(style.Width(22), style.NoShrink(true), style.Align(style.Center), style.Padding(9, 0, 0, 0)).Children(func() {
		ui.Row().Key("marker").Style(style.Width(20), style.Height(20), style.Radius(999), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(markerBg), style.BorderWidth(1.5), style.BorderColor(markerBorder)).Children(func() {
			ui.Text(glyph).Key("g").Style(style.FontSize(10), style.FontWeight(700), style.TextColor(markerFg), style.SingleLine(true))
		})
		if !isLast {
			ui.Box().Key("stem").Style(style.Width(1.5), style.Grow(1), style.MinHeight(12), style.Margin(4, 0, -19, 0), style.Background(pal.sep))
		}
	})
}

func (d *viewState) renderAuditStageHeader(k desktopkit.Kit, pal auditPalette, label, summary, dur string, collapsed func() bool, click func()) {
	hdr := ui.ButtonBase().Key("hdr").Style(style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Cursor(style.CursorPointer))
	hdr.Style(style.Hover(style.Background(pal.cardHoverBg))).OnClick(click)
	hdr.Children(func() {
		ui.Row().Key("title-wrap").Style(style.Gap(8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text(label).Key("lbl").
				Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.NoShrink(true))
			if summary != "" {
				ui.Text(summary).Key("sum").
					Style(style.FontSize(12), style.TextColor(k.Color("text-secondary")), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			}
		})
		ui.Row().Key("right").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			if dur != "" {
				ui.Text(dur).Key("dur").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			}
			ui.Show(collapsed, func() {
				k.Icon(desktopkit.IconChevronRight, 13).Key("chev").Style(style.TextColor(k.Color("text-tertiary")))
			}, func() {
				k.Icon(desktopkit.IconChevronDown, 13).Key("chev").Style(style.TextColor(k.Color("text-tertiary")))
			})
		})
	})
}

func (d *viewState) renderAuditTimelineStage(k desktopkit.Kit, pal auditPalette, stageKey, label, state string, det *engineapi.AuditTraceDetail, isLast, narrow bool) {
	var stageSteps []engineapi.AuditStep
	for _, s := range det.Steps {
		if s.Stage == stageKey {
			stageSteps = append(stageSteps, s)
		}
	}

	cKey := det.Trace.TraceID + ":" + stageKey
	isSkip := isAuditStageSkipped(state)
	collapsed := func() bool {
		d.viewRevision().Get()
		if v, ok := d.audit.collapsedStages[cKey]; ok {
			return v
		}
		return isSkip
	}

	summary := d.auditStageSummary(stageKey, state, det, stageSteps)
	dur := d.auditStageDuration(stageKey, state, stageSteps)
	if stageKey == "capture" && det.Trace.Origin == "remote" && dur != "—" {
		dur = fmt.Sprintf(d.tr("接收阶段耗时 %s"), dur)
	}

	ui.Row().Style(style.Gap(12), style.Align(style.Stretch)).Children(func() {
		d.renderAuditStageRail(k, pal, state, isLast)

		cardBg := pal.cardBg
		if isSkip {
			cardBg = pal.cardSubtleBg
		}
		border := func() style.Color {
			d.viewRevision().Get()
			if d.audit.highlightStage == stageKey && time.Now().Before(d.audit.highlightUntil) {
				return k.Color("accent-500")
			}
			return pal.cardBorder
		}
		card := ui.Column().Key("card").Role(ui.RoleRegion).Label(label).Style(
			style.Grow(1), style.MinWidth(0), style.Background(cardBg),
			style.Radius(10), style.Overflow(style.Clip), style.BorderWidth(1), style.BorderColor(border))

		if isSkip {
			card.Style(ui.LiveOpacity(0.76))
		}

		card.Children(func() {
			d.renderAuditStageHeader(k, pal, label, summary, dur, collapsed, func() {
				if d.audit.collapsedStages == nil {
					d.audit.collapsedStages = map[string]bool{}
				}
				d.audit.collapsedStages[cKey] = !collapsed()
				d.publishView()
			})
			ui.Show(func() bool { return !collapsed() }, func() {
				ui.Column().Key("body").Style(style.Padding(11, 14, 13, 14), style.Gap(10), style.Background(pal.cardBg),
					style.Shadow(style.BoxShadow{Y: 1, Color: pal.sep, Inset: true})).Children(func() {
					d.renderAuditStageBody(k, pal, stageKey, state, det, stageSteps, narrow)
				})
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

func (d *viewState) renderAuditStageBody(k desktopkit.Kit, pal auditPalette, stageKey, state string, det *engineapi.AuditTraceDetail, stageSteps []engineapi.AuditStep, narrow bool) {
	tr := det.Trace

	// Capture stage: Parent trace lineage banner at top
	if stageKey == "capture" && tr.ParentTraceID != "" {
		d.renderAuditLineageBanner(k, pal,
			fmt.Sprintf(d.tr("衍生自父追踪 #%s"), compactAuditID(tr.ParentTraceID)),
			d.tr("回到父追踪 →"),
			tr.ParentTraceID,
			det.ParentTraceAvailable,
		)
	}

	// 1. Key-value overview in 2-col (or 1-col narrow) grid
	kvs := d.auditStageKV(stageKey, det, stageSteps)
	if len(kvs) > 0 {
		d.renderAuditKVGrid(k, kvs, narrow)
	}

	// 1b. Remote receive chunked transfer breakdown surface
	hasReceiveTransfer := stageKey == "capture" && tr.Origin == "remote"
	if hasReceiveTransfer {
		d.renderAuditReceiveTransferBox(k, pal, auditReceiveTransfer(stageSteps), narrow)
		ui.Text(d.tr("ⓘ 归属规则：同一块经两条路径到达时，仅计入最先通过校验并写入组装的路径；各路径累计耗时与顶部「接收阶段耗时」口径独立。")).Key("recv-note").
			Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
	}

	// 2. Sync attempts grouped into Attempt Boxes with separate P2P & Relay route pills
	hasSyncAttempts := stageKey == "sync" && len(det.Attempts) > 0
	if hasSyncAttempts {
		for _, att := range det.Attempts {
			d.renderAuditAttemptBox(k, pal, att, stageSteps)
		}
		ui.Text(d.tr("ⓘ 证据边界：remote_received 仅证明对端已接收，不证明对端已写入系统剪贴板或粘贴；relay_stored 表示密文已存中转，对端接收尚未确认。")).Key("ev-note").
			Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
	}

	// 3. Processing / Use / fallback step sub-rows
	showSteps := stageKey == "processing" || stageKey == "use" || (stageKey == "sync" && !hasSyncAttempts)
	if showSteps {
		for _, st := range stageSteps {
			d.renderAuditSubRow(k, pal, st)
		}
	}

	// Empty state fallback if nothing rendered
	if len(kvs) == 0 && !hasReceiveTransfer && !hasSyncAttempts && (!showSteps || len(stageSteps) == 0) {
		ui.Text(d.auditStageEmptyMessage(state)).Key("empty").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")))
	}

	// 4. Commit stage: Jump to history entry link
	if stageKey == "commit" && tr.HistoryID != "" && d.audit.detailHistoryAvailable {
		ui.Row().Key("jump-hist").Style(style.Justify(style.End), style.Padding(2, 0, 0, 0)).Children(func() {
			d.renderAuditLinkButton(k, fmt.Sprintf(d.tr("跳转到历史条目 #%s →"), compactAuditID(tr.HistoryID)), func() {
				d.selectEntry(tr.HistoryID)
				d.setWorkspace("history")
				d.inspector = true
				d.publishView()
			})
		})
	}

	// 5. Use stage: Child trace lineage banners
	if stageKey == "use" && len(det.ChildTraceIDs) > 0 {
		for _, cid := range det.ChildTraceIDs {
			d.renderAuditLineageBanner(k, pal,
				fmt.Sprintf(d.tr("此操作产生了衍生追踪 #%s"), compactAuditID(cid)),
				d.tr("查看衍生追踪 →"),
				cid,
				true,
			)
		}
	}
}

func (d *viewState) renderAuditKVGrid(k desktopkit.Kit, rows [][2]string, narrow bool) {
	renderCell := func(key string, kv [2]string, grow bool) {
		col := ui.Column().Key(key).Style(style.Gap(2))
		if grow {
			col.Style(style.Grow(1)).Style(style.MinWidth(0))
		}
		col.Children(func() {
			ui.Text(kv[0]).Key("k").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
			ui.Text(kv[1]).Key("v").Style(style.FontSize(12), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")))
		})
	}
	if narrow || len(rows) == 1 {
		ui.Column().Style(style.Gap(7)).Children(func() {
			for i, kv := range rows {
				renderCell(fmt.Sprintf("r-%d", i), kv, false)
			}
		})
		return
	}
	ui.Column().Style(style.Gap(8)).Children(func() {
		for i := 0; i < len(rows); i += 2 {
			ui.Row().Key(fmt.Sprintf("row-%d", i)).Style(style.Gap(18), style.Align(style.Start)).Children(func() {
				for j := i; j < i+2 && j < len(rows); j++ {
					renderCell(fmt.Sprintf("c-%d", j), rows[j], true)
				}
			})
		}
	})
}

func (d *viewState) renderAuditAttemptBox(k desktopkit.Kit, pal auditPalette, att engineapi.AuditAttempt, stageSteps []engineapi.AuditStep) {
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

	ui.Column().Style(style.Radius(9), style.BorderWidth(1), style.BorderColor(pal.sep), style.Background(pal.cardSubtleBg), style.Overflow(style.Clip)).Children(func() {
		// Attempt Box Header
		ui.Row().Key("head").Style(style.Padding(7, 11), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Background(pal.insetBg), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
			ui.Row().Key("hl").Style(style.Gap(7), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Text(triggerLabel).Key("lbl").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				if att.AttemptID != "" {
					d.renderAuditNeutralChip(k, pal, shortID(att.AttemptID))
				}
			})
			if att.OperationID != "" {
				d.renderAuditNeutralChip(k, pal, "op="+shortID(att.OperationID))
			} else if att.InFlight {
				d.renderAuditStatusPill(k, d.tr("进行中"), desktopkit.StatusInfo)
			}
		})

		if len(att.Targets) == 0 {
			desc := d.auditReasonLabel(att.ReasonCode)
			if desc == "" {
				desc = att.Disposition
			}
			ui.Row().Key("empty").Style(style.Padding(9, 11), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(desc).Key("d").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.Grow(1))
				if att.Disposition != "" {
					d.renderAuditNeutralChip(k, pal, att.Disposition)
				}
			})
			return
		}

		for i, tg := range att.Targets {
			route, path := auditTargetRoute(stageSteps, att.AttemptID, tg.TargetID, tg.BackendID)
			d.renderAuditTargetRouteRow(k, pal, tg, route, path, i == len(att.Targets)-1)
		}
	})
}

func (d *viewState) renderAuditTargetRouteRow(k desktopkit.Kit, pal auditPalette, tg engineapi.AuditTarget, route, transportPath string, isLast bool) {
	targetName := d.auditTargetName(tg.TargetID)
	lanDirect := route == string(engineapi.RouteLANDirect)

	row := ui.Column().Style(style.Padding(9, 11), style.Gap(6))
	if !isLast {
		row.Style(style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true}))
	}
	row.Children(func() {
		ui.Row().Key("top").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Row().Key("name-row").Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Text(targetName).Key("name").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				if tg.BackendID != "" {
					d.renderAuditNeutralChip(k, pal, d.channelDisplayName(tg.BackendID))
				}
			})
			d.renderAuditStatusPill(k, d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
		})

		// Separate route evidence pills (P2P + Relay shown independently per 0047 §1)
		ui.Row().Key("routes").Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
			if lanDirect {
				d.renderAuditRoutePill(k, pal, d.tr("局域网直传"), d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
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
				d.renderAuditRoutePill(k, pal, p2pKind, d.auditRouteOutcomeLabel(tg.P2POutcome), p2pTone)
			}
			if tg.RelayOutcome != "" {
				d.renderAuditRoutePill(k, pal, d.tr("中转"), d.auditRouteOutcomeLabel(tg.RelayOutcome), desktopkit.StatusInfo)
			}
			if tg.ReasonCode != "" {
				d.renderAuditRoutePill(k, pal, d.tr("原因"), d.auditReasonLabel(tg.ReasonCode), desktopkit.StatusWarning)
			}
			if !lanDirect && tg.P2POutcome == "" && tg.RelayOutcome == "" && tg.ReasonCode == "" {
				d.renderAuditRoutePill(k, pal, d.auditTargetPhaseTag(tg), d.auditReceiptLabel(tg.ReceiptStage, tg.Status), receiptTone(tg.ReceiptStage, tg.Status))
			}
		})
	})
}

func (d *viewState) renderAuditRoutePill(k desktopkit.Kit, pal auditPalette, kind, text string, tone desktopkit.StatusTone) {
	bg, fg, _ := auditToneColors(k, tone)
	if tone == desktopkit.StatusNeutral {
		bg = pal.cardBg
		fg = k.Color("text-secondary")
	}
	ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(6), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(fg.Alpha(0.24)), style.NoShrink(true)).Children(func() {
		ui.Text(kind).Key("k").Style(style.FontSize(10.5), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(fg), style.SingleLine(true))
		ui.Text(text).Key("v").Style(style.FontSize(11), style.TextColor(fg), style.SingleLine(true))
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

func (d *viewState) renderAuditJSONPanel(k desktopkit.Kit, pal auditPalette, det *engineapi.AuditTraceDetail) {
	jsonStr := auditStructuredJSON(det)
	ui.Column().Style(style.Background(pal.cardBg), style.Radius(10), style.BorderWidth(1), style.BorderColor(pal.cardBorder), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Key("hdr").Style(style.Padding(9, 14), style.Gap(10), style.Align(style.Center), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
			ui.Text(d.tr("仅含白名单字段 · 零剪贴板正文 / 路径 / 设备地址 / 分享 URL")).Key("title").
				Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			k.Button(d.tr("复制 JSON"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle,
				Size:    desktopkit.SizeSmall,
			}).Key("copy").OnClick(func() { d.copyPreviewText(jsonStr, d.tr("已复制 Trace JSON")) })
		})
		ui.Box().Key("box").Style(style.Padding(12, 14), style.Background(pal.insetBg)).Children(func() {
			ui.Text(jsonStr).Key("code").Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")))
		})
	})
}

func (d *viewState) renderAuditLinkButton(k desktopkit.Kit, label string, click func()) {
	fg := k.Color("accent-600")
	if k.Dark {
		fg = k.Color("accent-400")
	}
	btn := ui.ButtonBase().Label(label).Style(style.Padding(3, 6), style.MinHeight(22), style.Radius(5), style.Align(style.Center), style.Cursor(style.CursorPointer)).Focusable()
	btn.Style(style.Hover(style.Background(k.Color("accent-500").Alpha(0.10)))).OnClick(click)
	btn.Children(func() {
		ui.Text(label).Key("t").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func (d *viewState) renderAuditLineageBanner(k desktopkit.Kit, pal auditPalette, text, btnLabel, targetTraceID string, available bool) {
	ui.Row().Style(style.Padding(8, 10), style.Gap(10), style.Align(style.Center), style.Background(pal.bannerBg), style.Radius(8), style.BorderWidth(1), style.BorderColor(pal.bannerBorder)).Children(func() {
		ui.Text(text).Key("txt").Style(style.FontSize(11.5), style.TextColor(pal.bannerFg), style.Grow(1), style.MinWidth(0))
		if !available {
			ui.Text(d.tr("已不可用")).Key("unavail").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
			return
		}
		d.renderAuditLinkButton(k, btnLabel, func() {
			if d.audit.returnTraceID == "" {
				d.audit.returnTraceID = d.audit.selectedID
			}
			d.selectAuditTrace(targetTraceID)
			d.live.loadAuditDetail(d, targetTraceID, false)
			d.publishView()
		})

	})
}

func (d *viewState) renderAuditSubRow(k desktopkit.Kit, pal auditPalette, st engineapi.AuditStep) {
	phase, title, desc := d.auditSubRowDetails(st)
	ui.Row().Style(style.Padding(7, 9), style.Gap(10), style.Align(style.Start), style.Background(pal.cardSubtleBg), style.Radius(8), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Column().Key("left").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Row().Key("title-row").Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				if phase != "" {
					d.renderAuditPhaseTag(k, pal, phase)
				}
				ui.Text(title).Key("title").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
			})
			if desc != "" {
				ui.Text(desc).Key("desc").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")))
			}
		})
		ui.Column().Key("right").Style(style.Gap(3), style.Align(style.End), style.NoShrink(true)).Children(func() {
			d.renderAuditStatusPill(k, d.auditStageStateLabel(st.Status), stageStateTone(st.Status))
			if st.DurationMs > 0 {
				ui.Textf("%d ms", st.DurationMs).Key("dur").
					Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")))
			}
		})
	})
}

func (d *viewState) renderAuditPhaseTag(k desktopkit.Kit, pal auditPalette, phase string) {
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
	box := ui.Box().Style(style.Padding(1, 5), style.Radius(4), style.Background(bg), style.NoShrink(true))
	if hasBorder {
		box.Style(style.BorderWidth(1), style.BorderColor(pal.cardBorder))
	}
	box.Children(func() {
		ui.Text(phase).Key("t").Style(style.FontSize(10), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func auditStructuredJSON(det *engineapi.AuditTraceDetail) string {
	b, err := json.MarshalIndent(det, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (d *viewState) renderImpactBadge(k desktopkit.Kit, impact, reason string) {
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
	d.renderAuditStatusPill(k, label, tone)
}

func auditToneColors(k desktopkit.Kit, tone desktopkit.StatusTone) (bg, fg, dot style.Color) {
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

func auditStageDotColor(k desktopkit.Kit, pal auditPalette, state string) style.Color {
	tone := stageMarkerTone(state)
	if tone == desktopkit.StatusNeutral {
		return pal.skipDot
	}
	_, _, dot := auditToneColors(k, tone)
	return dot
}

func auditMarkerColors(k desktopkit.Kit, pal auditPalette, state string) (bg, border, fg style.Color) {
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

func (d *viewState) auditTargetPhaseTag(tg engineapi.AuditTarget) string {
	if tg.TargetKind == "channel" {
		return "channel"
	}
	if tg.RelayOutcome != "" && tg.P2POutcome != "remote_received" {
		return "relay"
	}
	if tg.BackendID != "" {
		return d.channelDisplayName(tg.BackendID)
	}
	return "sync"
}

func (d *viewState) auditSourceDisplay(tr engineapi.AuditTraceSummary) string {
	if tr.SourceAppName != "" {
		return tr.SourceAppName
	}
	if tr.SourceAppID != "" {
		return tr.SourceAppID
	}
	return d.auditOriginLabel(tr.Origin)
}

func (d *viewState) auditTraceSubtitle(tr engineapi.AuditTraceSummary) string {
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

func (d *viewState) auditStageSummary(stageKey, state string, det *engineapi.AuditTraceDetail, steps []engineapi.AuditStep) string {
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
		return d.auditSyncSummary(state, det)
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

func (d *viewState) auditSyncSummary(state string, det *engineapi.AuditTraceDetail) string {
	if len(det.Attempts) > 0 {
		att := det.Attempts[len(det.Attempts)-1]
		if len(att.Targets) > 0 {
			return fmt.Sprintf(d.tr("%d 次尝试 · %d 个目标"), len(det.Attempts), len(att.Targets))
		}
		if att.ReasonCode != "" {
			return d.auditReasonLabel(att.ReasonCode)
		}
	}
	if det.Trace.Origin == "remote" || det.Trace.Origin == "external" {
		return d.tr("远端接收内容不二次转发")
	}
	if isAuditStageSkipped(state) {
		return d.tr("本次未发起同步")
	}
	return d.auditStageStateLabel(state)
}

func (d *viewState) auditStageDuration(stageKey, state string, steps []engineapi.AuditStep) string {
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

func auditReceiveTransfer(steps []engineapi.AuditStep) *engineapi.AuditReceiveTransfer {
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

func auditTargetRoute(steps []engineapi.AuditStep, attemptID, targetID, backendID string) (route, path string) {
	for _, st := range steps {
		if st.AttemptID != attemptID || st.Meta == nil {
			continue
		}
		if st.Meta.TargetID != targetID || st.Meta.BackendID != backendID {
			continue
		}
		if st.Meta.TransportPath == "" && st.Meta.Route != string(engineapi.RouteLANDirect) {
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

func auditReceiveP2PTransportPath(transfer *engineapi.AuditReceiveTransfer) string {
	if transfer == nil || transfer.P2P == nil {
		return ""
	}
	return transfer.P2P.TransportPath
}

func (d *viewState) auditReceiveRouteLabel(transfer *engineapi.AuditReceiveTransfer) string {
	if transfer != nil {
		tp := auditReceiveP2PTransportPath(transfer)
		switch transfer.Route {
		case string(engineapi.RouteLANDirect):
			return d.tr("局域网直传")
		case string(engineapi.RouteP2P):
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
		case string(engineapi.RouteRelay):
			return d.tr("仅中转")
		case string(engineapi.RouteHybrid):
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

func auditReceiveRouteColors(k desktopkit.Kit, transfer *engineapi.AuditReceiveTransfer) (bg, fg, dot style.Color, hybrid bool) {
	if transfer != nil {
		switch transfer.Route {
		case string(engineapi.RouteLANDirect):
			bg, fg, dot = auditToneColors(k, desktopkit.StatusPositive)
			return bg, fg, dot, false
		case string(engineapi.RouteP2P):
			bg, fg, dot = auditToneColors(k, auditTransportPathTone(auditReceiveP2PTransportPath(transfer)))
			return bg, fg, dot, false
		case string(engineapi.RouteRelay):
			bg, fg, dot = auditToneColors(k, desktopkit.StatusInfo)
			return bg, fg, dot, false
		case string(engineapi.RouteHybrid):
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

func (d *viewState) renderAuditReceiveRoutePill(k desktopkit.Kit, transfer *engineapi.AuditReceiveTransfer) {
	bg, fg, dot, hybrid := auditReceiveRouteColors(k, transfer)
	ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Align(style.Center), style.Radius(999), style.Background(bg), style.BorderWidth(1), style.BorderColor(fg.Alpha(0.24)), style.NoShrink(true)).Children(func() {
		if hybrid {
			_, _, p2pDot := auditToneColors(k, desktopkit.StatusPositive)
			_, _, relayDot := auditToneColors(k, desktopkit.StatusInfo)
			ui.Row().Key("split-dot").Style(style.Gap(1), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Box().Key("d1").Style(style.Width(5), style.Height(5), style.Radius(999), style.Background(p2pDot), style.NoShrink(true))
				ui.Box().Key("d2").Style(style.Width(5), style.Height(5), style.Radius(999), style.Background(relayDot), style.NoShrink(true))
			})
		} else {
			ui.Box().Key("dot").Style(style.Width(5.5), style.Height(5.5), style.Radius(999), style.Background(dot), style.NoShrink(true))
		}
		ui.Text(d.auditReceiveRouteLabel(transfer)).Key("lbl").
			Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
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

func computeAuditReceiveStats(transfer *engineapi.AuditReceiveTransfer) auditReceiveStats {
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

func (d *viewState) renderAuditReceiveTransferBox(k desktopkit.Kit, pal auditPalette, transfer *engineapi.AuditReceiveTransfer, narrow bool) {
	st := computeAuditReceiveStats(transfer)
	ui.Column().Style(style.Radius(9), style.BorderWidth(1), style.BorderColor(pal.sep), style.Background(pal.cardSubtleBg), style.Overflow(style.Clip)).Children(func() {
		d.renderAuditReceiveTransferHeader(k, pal, transfer, st)

		if transfer == nil {
			ui.Column().Key("legacy").Style(style.Padding(10, 11), style.Gap(4)).Children(func() {
				ui.Text(d.tr("传输路径")+" · "+d.tr("未记录")).Key("t").
					Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
				ui.Text(d.tr("旧记录未采集传输路径与分块明细。")).Key("desc").
					Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")))
			})
			return
		}
		if transfer.Route == string(engineapi.RouteLANDirect) {
			return
		}

		ui.Column().Key("inner").Style(style.Padding(10, 11), style.Gap(9)).Children(func() {
			d.renderAuditReceiveChunkBar(k, pal, transfer, st, narrow)
			d.renderAuditReceivePathCards(k, pal, transfer, st, narrow)
		})
	})
}

func (d *viewState) renderAuditReceiveTransferHeader(k desktopkit.Kit, pal auditPalette, transfer *engineapi.AuditReceiveTransfer, st auditReceiveStats) {
	ui.Row().Style(style.Padding(7, 11), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Background(pal.insetBg), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
		ui.Row().Key("left").Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0), style.Wrap(true)).Children(func() {
			d.renderAuditReceiveRoutePill(k, transfer)
			if transfer != nil {
				d.renderAuditReceiveDeliveryChip(k, pal, transfer.DeliveryMode)
			}
		})

		if transfer == nil {
			ui.Text(d.tr("传输路径")).Key("sum").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
			return
		}
		if transfer.Route == string(engineapi.RouteLANDirect) {
			return
		}
		summary := humanBytes(st.totalBytes())
		if st.chunked {
			summary = fmt.Sprintf(d.tr("共 %d 块"), st.totalChunks()) + " · " + summary
		}
		ui.Text(summary).Key("sum").Style(style.FontSize(11), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true), style.NoShrink(true))
	})
}

func (d *viewState) renderAuditReceiveDeliveryChip(k desktopkit.Kit, pal auditPalette, mode string) {
	switch mode {
	case string(engineapi.DeliveryLive):
		d.renderAuditNeutralChip(k, pal, d.tr("实时接收"))
	case string(engineapi.DeliveryCatchup):
		bg, fg, _ := auditToneColors(k, desktopkit.StatusWarning)
		ui.Box().Style(style.Padding(1.5, 6), style.Radius(5), style.Background(bg), style.BorderWidth(1), style.BorderColor(fg.Alpha(0.26)), style.NoShrink(true)).Children(func() {
			ui.Text(d.tr("补收")).Key("t").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
		})
	}
}

func (d *viewState) renderAuditReceiveChunkBar(k desktopkit.Kit, pal auditPalette, transfer *engineapi.AuditReceiveTransfer, st auditReceiveStats, narrow bool) {
	_, _, p2pBar := auditToneColors(k, desktopkit.StatusPositive)
	relayBg, relayFg, relayBar := auditToneColors(k, desktopkit.StatusInfo)
	totalBytes := st.totalBytes()

	if !st.chunked {
		var barBg, barFg style.Color
		var label string
		if transfer.Route == string(engineapi.RouteRelay) {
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
		ui.Row().Style(style.Height(24), style.Padding(0, 10), style.Gap(8), style.Align(style.Center), style.Radius(6), style.Background(barBg), style.BorderWidth(1), style.BorderColor(barFg.Alpha(0.24))).Children(func() {
			ui.Text(label).Key("lbl").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(barFg), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(humanBytes(totalBytes)).Key("sz").Style(style.FontSize(11), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(barFg), style.SingleLine(true), style.NoShrink(true))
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

	ui.Column().Style(style.Gap(5)).Children(func() {
		ui.Row().Key("hdr").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(d.tr("分块路径归属汇总")).Key("lbl").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			if len(shareParts) > 0 {
				ui.Text(strings.Join(shareParts, " · ")).Key("pct").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true), style.NoShrink(true))
			}
		})

		d.renderAuditReceiveChunkBlocks(k, st, narrow)

		if totalBytes > 0 {
			ui.Row().Key("ratio").Style(style.Height(4), style.Gap(2), style.Radius(999), style.Background(pal.insetBg), style.Overflow(style.Clip)).Children(func() {
				if st.p2pBytes > 0 {
					ui.Box().Key("p2p").Style(style.Grow(float32(st.p2pBytes)), style.MinWidth(4), style.Height(4), style.Radius(999), style.Background(p2pBar))
				}
				if st.relayBytes > 0 {
					ui.Box().Key("rly").Style(style.Grow(float32(st.relayBytes)), style.MinWidth(4), style.Height(4), style.Radius(999), style.Background(relayBar))
				}
			})
		}
	})
}

func (d *viewState) renderAuditReceiveChunkBlocks(k desktopkit.Kit, st auditReceiveStats, narrow bool) {
	p2pBg, p2pFg, p2pBar := auditToneColors(k, desktopkit.StatusPositive)
	relayBg, relayFg, relayBar := auditToneColors(k, desktopkit.StatusInfo)
	maxDiscrete := 12
	if narrow {
		maxDiscrete = 8
	}

	ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
		total := st.totalChunks()
		if total <= maxDiscrete {
			for i := 0; i < st.p2pChunks; i++ {
				ui.Row().Key(fmt.Sprintf("p2p-%d", i)).Style(style.Grow(1), style.MinWidth(0), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip), style.Background(p2pBg), style.BorderWidth(1), style.BorderColor(p2pBar.Alpha(0.45))).Children(func() {
					ui.Text("P2P").Key("t").Style(style.FontSize(9.5), style.FontWeight(700), style.TextColor(p2pFg), style.SingleLine(true))
				})
			}
			for i := 0; i < st.relayChunks; i++ {
				ui.Row().Key(fmt.Sprintf("rly-%d", i)).Style(style.Grow(1), style.MinWidth(0), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip), style.Background(relayBg), style.BorderWidth(1), style.BorderColor(relayBar.Alpha(0.45))).Children(func() {
					ui.Text(d.tr("中转")).Key("t").Style(style.FontSize(9.5), style.FontWeight(700), style.TextColor(relayFg), style.SingleLine(true))
				})
			}
			return
		}
		renderGroupedChunkSegment(st.p2pChunks, total, "P2P · "+fmt.Sprintf(d.tr("%d 块"), st.p2pChunks), p2pBg, p2pFg, p2pBar)
		renderGroupedChunkSegment(st.relayChunks, total, d.tr("中转")+" · "+fmt.Sprintf(d.tr("%d 块"), st.relayChunks), relayBg, relayFg, relayBar)
	})
}

func renderGroupedChunkSegment(count, total int, label string, bg, fg, bar style.Color) {
	if count <= 0 || total <= 0 {
		return
	}
	const minLabelRatio = 0.18
	showLabel := float64(count)/float64(total) >= minLabelRatio
	ui.Row().Style(style.Grow(float32(count)), style.MinWidth(8), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip), style.Background(bg), style.BorderWidth(1), style.BorderColor(bar.Alpha(0.45))).Children(func() {
		if showLabel {
			ui.Text(label).Key("t").Style(style.FontSize(9.5), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(fg), style.SingleLine(true))
		}
	})
}

func (d *viewState) renderAuditReceivePathCards(k desktopkit.Kit, pal auditPalette, transfer *engineapi.AuditReceiveTransfer, st auditReceiveStats, narrow bool) {
	totalBytes := st.totalBytes()
	p2pTitle := d.tr("P2P 接收")
	p2pTone := desktopkit.StatusPositive
	if tp := auditReceiveP2PTransportPath(transfer); tp != "" {
		if lbl := d.auditTransportPathLabel(tp); lbl != "" {
			p2pTitle = d.tr("P2P 接收") + " · " + lbl
		}
		p2pTone = auditTransportPathTone(tp)
	}
	renderBoth := func(grow bool) {
		d.renderAuditReceivePathCard(k, pal, p2pTitle, transfer.P2P, p2pTone, st.chunked, totalBytes, grow)
		d.renderAuditReceivePathCard(k, pal, d.tr("中转接收"), transfer.Relay, desktopkit.StatusInfo, st.chunked, totalBytes, grow)
	}
	if narrow {
		ui.Column().Style(style.Gap(8)).Children(func() {
			renderBoth(false)
		})
		return
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Stretch)).Children(func() {
		renderBoth(true)
	})
}

func (d *viewState) renderAuditReceivePathCard(k desktopkit.Kit, pal auditPalette, title string, path *engineapi.AuditReceivePath, tone desktopkit.StatusTone, chunked bool, totalBytes int64, grow bool) {
	toneBg, toneFg, toneDot := auditToneColors(k, tone)
	active := path != nil

	cardBg, borderCol, dotCol := pal.cardSubtleBg, pal.sep, pal.skipDot
	shareText, shareBg, shareFg := "0%", pal.insetBg, k.Color("text-tertiary")
	if active {
		cardBg, borderCol, dotCol = pal.cardBg, toneFg.Alpha(0.26), toneDot
		shareText = auditReceiveByteShare(path.Bytes, totalBytes)
		shareBg, shareFg = toneBg, toneFg
	}

	card := ui.Column().Style(style.Radius(8), style.BorderWidth(1), style.BorderColor(borderCol), style.Background(cardBg), style.Overflow(style.Clip))
	if grow {
		card.Style(style.Grow(1)).Style(style.MinWidth(0))
	}
	if !active {
		card.Style(ui.LiveOpacity(0.75))
	}

	card.Children(func() {
		if active {
			ui.Box().Key("bar").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(3), style.Background(toneDot))
		}

		ui.Column().Key("pad").Style(style.Padding(8, 10, 8, 12), style.Gap(6)).Children(func() {
			ui.Row().Key("top").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Row().Key("name").Style(style.Gap(5), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Box().Key("d").Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(dotCol), style.NoShrink(true))
					ui.Text(title).Key("t").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				})
				ui.Box().Key("share").Style(style.Padding(1, 6), style.Radius(999), style.Background(shareBg), style.NoShrink(true)).Children(func() {
					ui.Text(shareText).Key("t").Style(style.FontSize(10), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(shareFg), style.SingleLine(true))
				})
			})

			d.renderAuditReceivePathMetrics(k, path, chunked)

			ui.Row().Key("foot").Style(style.Padding(5, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
				ui.Text(d.tr("累计耗时")).Key("k").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				ui.Text(d.auditReceivePathDuration(path)).Key("v").Style(style.FontSize(11), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true), style.NoShrink(true))
			})
		})
	})
}

func (d *viewState) renderAuditReceivePathMetrics(k desktopkit.Kit, path *engineapi.AuditReceivePath, chunked bool) {
	if path == nil {
		unusedText := d.tr("未使用")
		if chunked {
			unusedText = fmt.Sprintf(d.tr("%d 块"), 0) + " · " + unusedText
		}
		ui.Text(unusedText).Key("unused").Style(style.FontSize(12), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		return
	}
	chunkLabel := d.tr("分块不适用")
	chunkFontSize := float32(12)
	if path.Chunks != nil {
		chunkLabel = fmt.Sprintf(d.tr("%d 块"), *path.Chunks)
		chunkFontSize = 14.5
	}
	ui.Row().Key("primary").Style(style.Gap(6), style.Align(style.Baseline), style.Wrap(true)).Children(func() {
		ui.Text(chunkLabel).Key("chunks").Style(style.FontSize(chunkFontSize), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		ui.Text(humanBytes(path.Bytes)).Key("bytes").Style(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
	})
}

func (d *viewState) auditReceivePathDuration(path *engineapi.AuditReceivePath) string {
	if path == nil {
		return "—"
	}
	if path.DurationMs == nil {
		return d.tr("未记录")
	}
	return auditDuration(*path.DurationMs)
}

func (d *viewState) auditStageKV(stageKey string, det *engineapi.AuditTraceDetail, steps []engineapi.AuditStep) [][2]string {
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

func (d *viewState) auditStepKV(st engineapi.AuditStep) [][2]string {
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

func (d *viewState) auditSubRowDetails(st engineapi.AuditStep) (phase, title, desc string) {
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

func (d *viewState) auditTraceTitle(tr engineapi.AuditTraceSummary) string {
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
	case "capture.echo":
		return d.tr("剪贴板回环已拦截")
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
	case "clipboard_echo":
		return d.tr("剪贴板回环已拦截")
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
	case "lan_unreachable":
		return d.tr("无法通过局域网连接对端")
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
