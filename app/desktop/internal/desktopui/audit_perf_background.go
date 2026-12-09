package desktopui

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
)

type perfBgRange struct {
	startMs int64
	endMs   int64
}

func (d *viewState) renderAuditBackgroundView(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	totalMemBytes uint64,
	bodyW float32,
) {
	history := d.audit.perf.background
	bg = d.selectedAuditBackgroundWindow(bg)

	ui.Column(c).Padding(16, 18, 18, 18).Gap(12).InsetShadow(0, -1, 0, 0, pal.sep).
		Role(ui.RoleRegion).Label(d.tr("无 GUI 时的后台性能")).Children(func() {
		d.renderAuditBackgroundHeader(c.Key("hdr"), k, pal, bg, history)

		if bg == nil || bg.SampleCount == 0 {
			d.renderAuditBackgroundEmpty(c.Key("empty"), k, pal)
			return
		}

		sessions := history.Sessions
		if !d.audit.perf.backgroundLoaded && bg != nil {
			sessions = []engine.AuditBackgroundPerfWindow{*bg}
		}
		if len(sessions) > 0 {
			d.renderAuditBackgroundTimeline(c.Key("timeline"), k, pal, sessions, d.auditPerfTimelineRange(sessions))
		}

		d.renderAuditBackgroundStats(c.Key("stats"), k, pal, bg, totalMemBytes, bodyW)
		d.renderAuditBackgroundComposition(c.Key("comp"), k, pal, bg, bodyW)
		d.renderAuditBackgroundProcessList(c.Key("resident"), k, pal, bg, bodyW)
		if len(bg.OnDemand) > 0 {
			d.renderAuditBackgroundOnDemandList(c.Key("ondemand"), k, pal, bg, bodyW)
		}
	})
}

func (d *viewState) renderAuditBackgroundHeader(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	history engine.AuditBackgroundPerfResult,
) {
	ui.Row(c).AlignItems(ui.Start).Gap(12).Wrap().Children(func() {
		ui.Column(c.Key("left")).Grow(1).MinWidth(220).Gap(4).Children(func() {
			ui.Row(c.Key("title-row")).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				ui.Text(c.Key("title"), d.tr("无 GUI 时的后台性能")).FontSize(14.5).
					FontWeight(650).TextColor(k.Color("text-primary"))
				if bg != nil && bg.SampleCount > 0 {
					status, tone := d.backgroundStatusDisplay(bg.Status)
					renderPerfStatusPill(c.Key("pill"), k, pal, status, tone)
				}
			})
			if bg != nil && bg.SampleCount > 0 {
				status, _ := d.backgroundStatusDisplay(bg.Status)
				started := time.UnixMilli(bg.StartedAtMs).Local().Format("2006-01-02 15:04:05")
				ended := time.UnixMilli(bg.EndedAtMs).Local().Format("15:04:05")
				durText := formatPerfDuration(bg.DurationMs)
				meta := fmt.Sprintf(d.tr("%s · %s 至 %s · %d 个样本"), status, started, ended, bg.SampleCount)
				if durText != "" {
					meta = fmt.Sprintf(d.tr("%s · %s 至 %s · 累计 %s · %d 个样本"), status, started, ended, durText, bg.SampleCount)
				}
				ui.Text(c.Key("period"), meta).FontSize(11.5).FontFeatures("tnum").TextColor(k.Color("text-secondary"))
			}
			ui.Text(c.Key("scope"), d.tr("常驻合计不含 GUI 主窗口和按需进程。")).
				FontSize(11).TextColor(k.Color("text-tertiary"))
		})

		if d.audit.perf.backgroundLoaded && len(history.Sessions) > 0 {
			d.renderAuditBackgroundScopeToggle(c.Key("toggle"), k, pal, history.Sessions)
		}
	})
}

func (d *viewState) renderAuditBackgroundScopeToggle(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	sessions []engine.AuditBackgroundPerfWindow,
) {
	selected := d.audit.perf.backgroundSelection
	isSummary := selected == "" || selected == "summary"
	latestKey := perfBackgroundSelectionKey(sessions[len(sessions)-1])

	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		sumLabel := fmt.Sprintf(d.tr("全部汇总 (%d)"), len(sessions))
		if renderPerfSegButton(c.Key("sum"), k, pal, sumLabel, isSummary) {
			d.audit.perf.backgroundSelection = "summary"
		}
		if renderPerfSegButton(c.Key("latest"), k, pal, d.tr("最近时段"), !isSummary) {
			d.audit.perf.backgroundSelection = latestKey
		}
	})
}

func renderPerfSegButton(c *ui.Context, k desktopkit.Kit, pal auditPalette, label string, active bool) bool {
	btn := ui.Row(c).Padding(5, 10).Radius(7).AlignItems(ui.Center).
		Role(ui.RoleButton).Label(label)
	fg := k.Color("text-secondary")
	if active {
		btn.Background(k.Color("accent-500")).Border(1, k.Color("accent-500"))
		fg = ui.RGBA(0xFF, 0xFF, 0xFF, 0xFF)
	} else {
		btn.Background(pal.insetBg).Border(1, pal.sep)
		if btn.Hovered() {
			btn.Border(1, k.Color("border-button-hover"))
			fg = k.Color("text-primary")
		}
	}
	btn.Children(func() {
		ui.Text(c.Key("t"), label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
	})
	return btn.Clicked()
}

func (d *viewState) renderAuditBackgroundEmpty(c *ui.Context, k desktopkit.Kit, pal auditPalette) {
	message := d.tr("GUI 退出后，服务会采集后台进程。进入此页可查看最近一次后台时段。")
	if d.audit.perf.backgroundLoaded {
		message = d.tr("所选时间段暂无后台性能统计")
	}
	ui.Column(c).Padding(22, 16).Gap(4).Radius(10).Background(pal.insetBg).
		Border(1, pal.sep).AlignItems(ui.Center).Children(func() {
		ui.Text(c.Key("empty"), message).FontSize(12).TextColor(k.Color("text-secondary"))
	})
}

func (d *viewState) backgroundStatusDisplay(status string) (string, string) {
	if !d.audit.perf.backgroundLoaded {
		if status == "active" {
			return d.tr("正在采集"), "active"
		}
		return d.tr("最近完整时段"), "completed"
	}
	switch status {
	case "active":
		return d.tr("正在采集"), "active"
	case "interrupted":
		return d.tr("采集中断"), "interrupted"
	case "summary":
		return d.tr("所选时间段汇总"), "summary"
	default:
		return d.tr("最近完整时段"), "completed"
	}
}

func renderPerfStatusPill(c *ui.Context, k desktopkit.Kit, pal auditPalette, label, tone string) {
	var bg, fg, dot ui.Color
	hasBorder := false
	switch tone {
	case "completed", "ok":
		bg = k.Color("status-lime-background")
		fg = k.Color("status-lime-text")
		dot = perfHexColor(0x22C55E)
	case "active":
		bg = k.Color("status-blue-background")
		fg = k.Color("status-blue-text")
		dot = perfHexColor(0x2B7FFF)
	case "interrupted", "warn":
		bg = k.Color("status-orange-background")
		fg = k.Color("status-orange-text")
		dot = perfHexColor(0xF59E0B)
	default:
		bg = pal.insetBg
		fg = k.Color("text-secondary")
		dot = k.Color("text-tertiary")
		hasBorder = true
	}
	pill := ui.Row(c).Padding(2, 8).Gap(5).Radius(999).AlignItems(ui.Center).Background(bg)
	if hasBorder {
		pill.Border(1, pal.sep)
	}
	pill.Children(func() {
		ui.Box(c.Key("d")).Size(6, 6).Radius(999).Background(dot).Shrink(0)
		ui.Text(c.Key("t"), label).FontSize(10.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

func (d *viewState) auditPerfTimelineRange(sessions []engine.AuditBackgroundPerfWindow) perfBgRange {
	var startMs, endMs int64
	for _, s := range sessions {
		if s.StartedAtMs > 0 && (startMs == 0 || s.StartedAtMs < startMs) {
			startMs = s.StartedAtMs
		}
		if s.EndedAtMs > endMs {
			endMs = s.EndedAtMs
		}
	}
	if d.auditPerfWindow() == "custom" && d.audit.perf.sinceMs > 0 && d.audit.perf.untilMs > d.audit.perf.sinceMs {
		startMs = min(startMs, d.audit.perf.sinceMs)
		endMs = max(endMs, d.audit.perf.untilMs)
	} else if len(d.audit.perf.data.TimestampsMs) >= 2 {
		ts := d.audit.perf.data.TimestampsMs
		if ts[0] > 0 && (startMs == 0 || ts[0] < startMs) {
			startMs = ts[0]
		}
		if ts[len(ts)-1] > endMs {
			endMs = ts[len(ts)-1]
		}
	}
	if endMs <= startMs {
		endMs = startMs + int64(time.Minute/time.Millisecond)
	}
	return perfBgRange{startMs: startMs, endMs: endMs}
}

func (d *viewState) renderAuditBackgroundTimeline(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	sessions []engine.AuditBackgroundPerfWindow,
	rng perfBgRange,
) {
	selectedKey := d.audit.perf.backgroundSelection
	isSummary := selectedKey == "" || selectedKey == "summary"

	ui.Column(c).Padding(12, 14).Gap(8).Radius(10).Background(pal.insetBg).Border(1, pal.sep).Children(func() {
		ui.Row(c.Key("top")).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			ui.Text(c.Key("lbl"), d.tr("后台运行时段分布")).FontSize(11.5).FontWeight(600).
				TextColor(k.Color("text-secondary")).Grow(1)
			ui.Row(c.Key("lg")).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				renderPerfSwatchLegend(c.Key("ok"), k, perfHexColor(0x2B7FFF), d.tr("完整时段"))
				renderPerfSwatchLegend(c.Key("int"), k, perfHexColor(0xF59E0B), d.tr("采集中断"))
				renderPerfSwatchLegend(c.Key("gui"), k, k.Color("text-primary").Alpha(0.16), d.tr("GUI 运行中"))
			})
		})

		d.renderAuditBackgroundTrack(c.Key("track"), k, pal, sessions, rng, selectedKey, isSummary)
		d.renderAuditBackgroundTicks(c.Key("ticks"), k, rng)
	})
}

func renderPerfSwatchLegend(c *ui.Context, k desktopkit.Kit, col ui.Color, label string) {
	ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
		ui.Box(c.Key("sw")).Size(10, 6).Radius(2).Background(col).Shrink(0)
		ui.Text(c.Key("t"), label).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine()
	})
}

func (d *viewState) renderAuditBackgroundTrack(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	sessions []engine.AuditBackgroundPerfWindow,
	rng perfBgRange,
	selectedKey string,
	isSummary bool,
) {
	span := float64(max(rng.endMs-rng.startMs, 1))
	track := ui.Box(c).FillWidth().Height(28).Radius(7).Border(1, pal.sep).Clip()
	stripeCol := k.Color("text-primary").Alpha(0.05)
	if k.Dark {
		stripeCol = k.Color("text-primary").Alpha(0.08)
	}
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Clip(r, 7, func() {
			for x := r.X - r.H; x < r.X+r.W+r.H; x += 12 {
				p.Line(x, r.Y+r.H, x+r.H, r.Y, 3, stripeCol)
			}
		})
	})

	bounds := track.Bounds()
	trackW := bounds.W
	if trackW <= 20 {
		trackW = 680
	}

	var (
		hoveredSession *engine.AuditBackgroundPerfWindow
		hoveredAnchor  ui.Element
	)

	track.Children(func() {
		for i := range sessions {
			if el, ok := d.renderAuditBackgroundSessionBlock(c.Key(fmt.Sprintf("seg-%d", i)), k, sessions[i], rng, span, trackW, selectedKey, isSummary); ok {
				sc := sessions[i]
				hoveredSession = &sc
				hoveredAnchor = el
			}
		}
	})

	if hoveredSession != nil {
		d.renderAuditBackgroundHoverSummary(c.Key("hover"), k, pal, hoveredAnchor, *hoveredSession)
	}
}

func (d *viewState) renderAuditBackgroundSessionBlock(
	c *ui.Context,
	k desktopkit.Kit,
	s engine.AuditBackgroundPerfWindow,
	rng perfBgRange,
	span float64,
	trackW float32,
	selectedKey string,
	isSummary bool,
) (ui.Element, bool) {
	key := perfBackgroundSelectionKey(s)
	leftFrac := clamp01(float64(s.StartedAtMs-rng.startMs) / span)
	rightFrac := clamp01(float64(s.EndedAtMs-rng.startMs) / span)
	leftPx := float32(leftFrac) * trackW
	widthPx := max(float32(rightFrac-leftFrac)*trackW, 10)
	if leftPx+widthPx > trackW {
		leftPx = max(0, trackW-widthPx)
	}

	blockCol := perfHexColor(0x2B7FFF)
	textCol := ui.RGBA(0xFF, 0xFF, 0xFF, 0xFF)
	switch s.Status {
	case "interrupted":
		blockCol = perfHexColor(0xF59E0B)
		textCol = ui.RGBA(0x18, 0x18, 0x1B, 0xFF)
	case "active":
		blockCol = perfHexColor(0x0EA5E9)
	}

	selected := !isSummary && selectedKey == key
	dimmed := !isSummary && !selected
	label := fmt.Sprintf("%s · %s", time.UnixMilli(s.StartedAtMs).Local().Format("15:04"), d.backgroundStatusLabel(s.Status))
	block := ui.Row(c).Absolute().
		Left(leftPx).Top(3).Width(widthPx).Height(22).Radius(5).
		Background(blockCol).Center().Clip().
		Role(ui.RoleButton).Label(label)
	if selected {
		block.Border(2, k.Color("text-primary"))
	}
	if dimmed {
		block.Opacity(0.32)
	}
	if widthPx >= 42 {
		if dur := formatPerfDuration(s.DurationMs); dur != "" {
			block.Children(func() {
				ui.Text(c.Key("dur"), dur).FontSize(10).FontWeight(650).
					FontFeatures("tnum").TextColor(textCol).SingleLine()
			})
		}
	}
	if block.Clicked() {
		if selected {
			d.audit.perf.backgroundSelection = "summary"
		} else {
			d.audit.perf.backgroundSelection = key
		}
	}
	return block, block.Hovered()
}

func (d *viewState) renderAuditBackgroundHoverSummary(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	anchor ui.Element,
	s engine.AuditBackgroundPerfWindow,
) {
	startTxt := time.UnixMilli(s.StartedAtMs).Local().Format("15:04")
	endTxt := time.UnixMilli(s.EndedAtMs).Local().Format("15:04")
	status, _ := d.backgroundStatusDisplay(s.Status)
	memTxt := "—"
	if s.MemorySupported || s.TotalPeakMemoryBytes > 0 {
		memTxt = fmt.Sprintf("%.1f / %.1f MB", bytesToMB(s.TotalAvgMemoryBytes), bytesToMB(s.TotalPeakMemoryBytes))
	}
	summary := fmt.Sprintf(d.tr("%s–%s · %s · 时长 %s · CPU %.1f%% / 峰 %.1f%% · 内存 %s"),
		startTxt, endTxt, status, formatPerfDuration(s.DurationMs), s.TotalAvgCPUPercent, s.TotalPeakCPUPercent, memTxt)
	ui.Overlay(c, func() {
		tip := ui.Row(c.Key("tip")).
			AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).
			AttachEdgeMargin(8).
			MarginY(6).
			PassThrough().
			MaxWidthPercent(90).
			Padding(5, 10).Radius(7).
			Background(pal.cardBg).Border(1, k.Color("border-button-hover")).
			Shadow(0, 4, 14, 0, k.Color("shadow-dropdown-0")).
			Role(ui.RoleTooltip).Label(summary)
		tip.Children(func() {
			ui.Text(c.Key("t"), summary).FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-primary"))
		})
	})
}

func (d *viewState) renderAuditBackgroundTicks(c *ui.Context, k desktopkit.Kit, rng perfBgRange) {
	span := float64(max(rng.endMs-rng.startMs, 1))
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
		for i := range 5 {
			ts := rng.startMs + int64(span*float64(i)/4.0)
			lbl := formatPerfTimeLabel(ts, d.auditPerfWindow())
			ui.Text(c.Key(fmt.Sprintf("tk-%d", i)), lbl).FontSize(10).FontFeatures("tnum").
				TextColor(k.Color("text-tertiary")).SingleLine()
		}
	})
}

func (d *viewState) renderAuditBackgroundStats(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	totalMemBytes uint64,
	bodyW float32,
) {
	hasMemory := bg.MemorySupported || bg.TotalPeakMemoryBytes > 0
	memAvgVal, memPeakVal := "—", "—"
	memAvgRatio, memPeakRatio := float32(0), float32(0)
	memAvgSub := d.tr("暂无内存数据")
	memPeakSub := fmt.Sprintf(d.tr("共 %d 个常驻进程"), len(bg.Processes))

	if hasMemory {
		avgMB := bytesToMB(bg.TotalAvgMemoryBytes)
		peakMB := bytesToMB(bg.TotalPeakMemoryBytes)
		memAvgVal = fmt.Sprintf("%.1f MB", avgMB)
		memPeakVal = fmt.Sprintf("%.1f MB", peakMB)
		if peakMB > 0 {
			memAvgRatio = clamp01f(float32(avgMB / peakMB))
		}
		memPeakRatio = clamp01f(float32(peakMB / 120.0))
		totalMB := bytesToMB(totalMemBytes)
		if totalMB > avgMB+1 {
			memAvgSub = fmt.Sprintf(d.tr("较含 GUI 节省 %.1f MB"), totalMB-avgMB)
		} else {
			memAvgSub = fmt.Sprintf(d.tr("波动幅度 +%.1f MB"), max(0, peakMB-avgMB))
		}
	}

	cpuAvgRatio := float32(0)
	cpuPeakShare := 0
	if bg.TotalPeakCPUPercent > 0 {
		cpuAvgRatio = clamp01f(float32(bg.TotalAvgCPUPercent / bg.TotalPeakCPUPercent))
		cpuPeakShare = int(math.Round(bg.TotalAvgCPUPercent / bg.TotalPeakCPUPercent * 100))
	}
	cpuPeakRatio := clamp01f(float32(bg.TotalPeakCPUPercent / 25.0))

	c1 := func(cc *ui.Context) {
		renderAuditBackgroundStatCard(cc, k, pal, d.tr("后台平均 CPU"), d.tr("常驻合计"),
			fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent), perfHexColor(0x2B7FFF), cpuAvgRatio,
			fmt.Sprintf(d.tr("占峰值 %d%%"), cpuPeakShare))
	}
	c2 := func(cc *ui.Context) {
		renderAuditBackgroundStatCard(cc, k, pal, d.tr("后台峰值 CPU"), "Max",
			fmt.Sprintf("%.1f%%", bg.TotalPeakCPUPercent), perfHexColor(0x60A5FA), cpuPeakRatio,
			d.tr("健康阈值参考 < 25%"))
	}
	c3 := func(cc *ui.Context) {
		renderAuditBackgroundStatCard(cc, k, pal, d.tr("后台平均内存"), d.perfMemoryBasisLabel(),
			memAvgVal, perfHexColor(0x9810FA), memAvgRatio, memAvgSub)
	}
	c4 := func(cc *ui.Context) {
		renderAuditBackgroundStatCard(cc, k, pal, d.tr("后台峰值内存"), "Max",
			memPeakVal, perfHexColor(0xC084FC), memPeakRatio, memPeakSub)
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c.Key("r1")).Gap(8).Children(func() {
				c1(c.Key("avg"))
				c2(c.Key("peak"))
			})
			ui.Row(c.Key("r2")).Gap(8).Children(func() {
				c3(c.Key("avg"))
				c4(c.Key("peak"))
			})
		})
		return
	}
	ui.Row(c).Gap(10).Children(func() {
		c1(c.Key("cpu-avg"))
		c2(c.Key("cpu-peak"))
		c3(c.Key("mem-avg"))
		c4(c.Key("mem-peak"))
	})
}

func renderAuditBackgroundStatCard(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	label, badge, value string,
	barCol ui.Color,
	ratio float32,
	sub string,
) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(11, 13).Gap(6).Radius(10).
		Background(pal.insetBg).Border(1, pal.sep).Children(func() {
		ui.Row(c.Key("top")).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c.Key("label"), label).FontSize(11).TextColor(k.Color("text-secondary")).Grow(1).SingleLine()
			if badge != "" {
				ui.Text(c.Key("b"), badge).FontSize(10.5).TextColor(k.Color("text-tertiary")).SingleLine()
			}
		})
		ui.Text(c.Key("value"), value).FontSize(19).FontWeight(700).
			FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
		renderPerfGaugeTrack(c.Key("gauge"), pal.sep, barCol, ratio)
		ui.Text(c.Key("sub"), sub).FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
	})
}

func renderPerfGaugeTrack(c *ui.Context, trackCol, fillCol ui.Color, ratio float32) {
	ratio = clamp01f(ratio)
	ui.Row(c).FillWidth().Height(6).Radius(999).Background(trackCol).Clip().Children(func() {
		if ratio > 0 {
			ui.Box(c.Key("f")).Grow(max(ratio, 0.03)).Height(6).Radius(999).Background(fillCol)
		}
		if ratio < 1 {
			ui.Box(c.Key("r")).Grow(max(1-ratio, 0.001)).Height(6)
		}
	})
}

func (d *viewState) renderAuditBackgroundComposition(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	if len(bg.Processes) == 0 {
		return
	}
	type seg struct {
		color ui.Color
		val   float64
	}
	cpuSegs := make([]seg, 0, len(bg.Processes))
	memSegs := make([]seg, 0, len(bg.Processes))
	var cpuSum, memSum float64
	for i, p := range bg.Processes {
		m := d.perfBackgroundMeta(k, p, i)
		if p.AvgCPUPercent > 0 {
			cpuSegs = append(cpuSegs, seg{color: m.color, val: p.AvgCPUPercent})
			cpuSum += p.AvgCPUPercent
		}
		if p.MemorySupported && p.AvgMemoryBytes > 0 {
			mb := bytesToMB(p.AvgMemoryBytes)
			memSegs = append(memSegs, seg{color: m.color, val: mb})
			memSum += mb
		}
	}

	renderBarGroup := func(cc *ui.Context, title, total string, segs []seg, sum float64) {
		ui.Column(cc).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Row(cc.Key("hdr")).AlignItems(ui.Center).Children(func() {
				ui.Text(cc.Key("t"), title).FontSize(11).TextColor(k.Color("text-secondary")).Grow(1).SingleLine()
				ui.Text(cc.Key("v"), total).FontSize(11).FontWeight(650).FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
			})
			ui.Row(cc.Key("bar")).FillWidth().Height(9).Gap(2).Radius(999).Background(pal.sep).Clip().Children(func() {
				if sum <= 0 {
					return
				}
				for i, s := range segs {
					ui.Box(cc.Key(fmt.Sprintf("s-%d", i))).Grow(float32(s.val / sum)).Height(9).Background(s.color)
				}
			})
		})
	}

	ui.Column(c).Padding(12, 14).Gap(10).Radius(10).Background(pal.insetBg).Border(1, pal.sep).Children(func() {
		ui.Row(c.Key("top")).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
			ui.Text(c.Key("title"), d.tr("常驻资源构成占比")).FontSize(12).FontWeight(600).
				TextColor(k.Color("text-secondary")).Grow(1)
			ui.Row(c.Key("lg")).Gap(10).Wrap().Children(func() {
				for i, p := range bg.Processes {
					m := d.perfBackgroundMeta(k, p, i)
					ui.Row(c.Key(fmt.Sprintf("l-%d", i))).Gap(5).AlignItems(ui.Center).Children(func() {
						ui.Box(c.Key("d")).Size(7, 7).Radius(999).Background(m.color).Shrink(0)
						ui.Text(c.Key("n"), m.name).FontSize(11).TextColor(k.Color("text-secondary")).SingleLine()
					})
				}
			})
		})
		memTotal := "—"
		if bg.MemorySupported || bg.TotalAvgMemoryBytes > 0 {
			memTotal = fmt.Sprintf("%.1f MB", bytesToMB(bg.TotalAvgMemoryBytes))
		}
		if bodyW > 0 && bodyW < 760 {
			ui.Column(c.Key("bars")).Gap(10).Children(func() {
				renderBarGroup(c.Key("cpu"), d.tr("平均 CPU 分布"), fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent), cpuSegs, cpuSum)
				renderBarGroup(c.Key("mem"), d.tr("平均内存分布"), memTotal, memSegs, memSum)
			})
		} else {
			ui.Row(c.Key("bars")).Gap(16).Children(func() {
				renderBarGroup(c.Key("cpu"), d.tr("平均 CPU 分布"), fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent), cpuSegs, cpuSum)
				renderBarGroup(c.Key("mem"), d.tr("平均内存分布"), memTotal, memSegs, memSum)
			})
		}
	})
}

func (d *viewState) renderAuditBackgroundProcessList(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	maxCPU, maxMemMB := perfBackgroundMaxima(bg)
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c.Key("hdr")).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			ui.Row(c.Key("left")).AlignItems(ui.Center).Gap(6).Grow(1).Children(func() {
				ui.Text(c.Key("resident-label"), d.tr("后台常驻进程")).FontSize(12).
					FontWeight(650).TextColor(k.Color("text-primary"))
				renderPerfCountPill(c.Key("cnt"), k, pal, len(bg.Processes))
			})
			renderPerfRangeLegend(c.Key("lg"), k, d)
		})
		for i, p := range bg.Processes {
			d.renderAuditBackgroundProcessRow(c.Key(fmt.Sprintf("resident-%d", i)), k, pal, p, i, maxCPU, maxMemMB, bodyW)
		}
	})
}

func (d *viewState) renderAuditBackgroundProcessRow(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	p engine.AuditBackgroundPerfProcess,
	idx int,
	maxCPU, maxMemMB float64,
	bodyW float32,
) {
	m := d.perfBackgroundMeta(k, p, idx)
	idCol := func(cc *ui.Context, fixedW float32) {
		row := ui.Row(cc).Gap(10).AlignItems(ui.Center)
		if fixedW > 0 {
			row.Width(fixedW).Shrink(0)
		}
		row.Children(func() {
			renderPerfPluginTile(cc.Key("tile"), m, 28)
			ui.Column(cc.Key("txt")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(cc.Key("name"), m.name).FontSize(12).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
				ui.Text(cc.Key("samples"), fmt.Sprintf(d.tr("%d 个样本"), p.SampleCount)).
					FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
		})
	}
	cpuCol := func(cc *ui.Context) {
		ui.Column(cc).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Row(cc.Key("nums")).AlignItems(ui.Center).Children(func() {
				ui.Text(cc.Key("l"), "CPU").FontSize(11).TextColor(k.Color("text-tertiary")).Grow(1)
				ui.Text(cc.Key("v"), fmt.Sprintf(d.tr("均值 %.1f%% · 峰值 %.1f%%"), p.AvgCPUPercent, p.PeakCPUPercent)).
					FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
			})
			renderPerfRangeBar(cc.Key("bar"), k, m.color, p.AvgCPUPercent/maxCPU, p.PeakCPUPercent/maxCPU)
		})
	}
	memCol := func(cc *ui.Context) {
		ui.Column(cc).Grow(1).MinWidth(0).Gap(5).Children(func() {
			avgMB := bytesToMB(p.AvgMemoryBytes)
			peakMB := bytesToMB(p.PeakMemoryBytes)
			valTxt := "—"
			if p.MemorySupported {
				valTxt = fmt.Sprintf(d.tr("均值 %.1f MB · 峰值 %.1f MB"), avgMB, peakMB)
			}
			ui.Row(cc.Key("nums")).AlignItems(ui.Center).Children(func() {
				ui.Text(cc.Key("l"), d.tr("内存")).FontSize(11).TextColor(k.Color("text-tertiary")).Grow(1)
				ui.Text(cc.Key("v"), valTxt).FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
			})
			if p.MemorySupported {
				renderPerfRangeBar(cc.Key("bar"), k, m.color, avgMB/maxMemMB, peakMB/maxMemMB)
			} else {
				renderPerfRangeBar(cc.Key("bar"), k, k.Color("text-tertiary"), 0, 0)
			}
		})
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column(c).Padding(10, 14).Gap(9).Radius(10).Background(pal.insetBg).Border(1, pal.sep).Children(func() {
			idCol(c.Key("id"), 0)
			cpuCol(c.Key("cpu"))
			memCol(c.Key("mem"))
		})
		return
	}
	ui.Row(c).Padding(10, 14).Gap(16).Radius(10).Background(pal.insetBg).Border(1, pal.sep).AlignItems(ui.Center).Children(func() {
		idCol(c.Key("id"), 200)
		cpuCol(c.Key("cpu"))
		memCol(c.Key("mem"))
	})
}

func (d *viewState) renderAuditBackgroundOnDemandList(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	maxCPU, maxMemMB := perfBackgroundMaxima(bg)
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c.Key("hdr")).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			ui.Row(c.Key("left")).AlignItems(ui.Center).Gap(6).Grow(1).Children(func() {
				ui.Text(c.Key("demand-label"), d.tr("期间按需运行的进程")).FontSize(12).
					FontWeight(650).TextColor(k.Color("text-primary"))
				renderPerfCountPill(c.Key("cnt"), k, pal, len(bg.OnDemand))
			})
			ui.Text(c.Key("hint"), d.tr("短时唤醒，不计入常驻合计")).FontSize(11).TextColor(k.Color("text-tertiary"))
		})

		if bodyW > 0 && bodyW < 760 || len(bg.OnDemand) == 1 {
			ui.Column(c.Key("col")).Gap(8).Children(func() {
				for i, p := range bg.OnDemand {
					d.renderAuditBackgroundOnDemandCard(c.Key(fmt.Sprintf("demand-%d", i)), k, pal, p, i, maxCPU, maxMemMB)
				}
			})
			return
		}
		for i := 0; i < len(bg.OnDemand); i += 2 {
			ui.Row(c.Key(fmt.Sprintf("row-%d", i))).Gap(10).AlignItems(ui.Stretch).Children(func() {
				d.renderAuditBackgroundOnDemandCard(c.Key(fmt.Sprintf("demand-%d", i)), k, pal, bg.OnDemand[i], i, maxCPU, maxMemMB)
				if i+1 < len(bg.OnDemand) {
					d.renderAuditBackgroundOnDemandCard(c.Key(fmt.Sprintf("demand-%d", i+1)), k, pal, bg.OnDemand[i+1], i+1, maxCPU, maxMemMB)
				} else {
					ui.Box(c.Key("spacer")).Grow(1).MinWidth(0)
				}
			})
		}
	})
}

func (d *viewState) renderAuditBackgroundOnDemandCard(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	p engine.AuditBackgroundPerfProcess,
	idx int,
	maxCPU, maxMemMB float64,
) {
	m := d.perfBackgroundMeta(k, p, idx+4)
	card := ui.Column(c).Grow(1).MinWidth(0).Padding(11, 14).Gap(9).Radius(10).
		Background(pal.insetBg)
	dashCol := k.Color("border-button-hover")
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.StrokeDashed(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(r.W-1, 0), H: max(r.H-1, 0)}, dashCol, 10, 1)
	})
	card.Children(func() {
		ui.Row(c.Key("top")).AlignItems(ui.Center).Gap(8).Children(func() {
			renderPerfPluginTile(c.Key("tile"), m, 28)
			ui.Column(c.Key("txt")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c.Key("name"), m.name).FontSize(12).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
				ui.Text(c.Key("samples"), fmt.Sprintf(d.tr("%d 个样本"), p.SampleCount)).
					FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			if p.Activations > 0 {
				ui.Row(c.Key("act")).Padding(2, 8).Radius(999).Background(m.tileBg).Shrink(0).Children(func() {
					ui.Text(c.Key("t"), fmt.Sprintf(d.tr("活跃 %d 次"), p.Activations)).
						FontSize(10.5).FontWeight(650).FontFeatures("tnum").TextColor(m.tileFg).SingleLine()
				})
			}
		})

		ui.Row(c.Key("bars")).Gap(12).Children(func() {
			ui.Column(c.Key("cpu")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c.Key("nums")).Children(func() {
					ui.Text(c.Key("l"), "CPU").FontSize(10.5).TextColor(k.Color("text-tertiary")).Grow(1)
					ui.Text(c.Key("v"), fmt.Sprintf("%.1f%% / %.1f%%", p.AvgCPUPercent, p.PeakCPUPercent)).
						FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
				})
				renderPerfRangeBar(c.Key("bar"), k, m.color, p.AvgCPUPercent/maxCPU, p.PeakCPUPercent/maxCPU)
			})
			ui.Column(c.Key("mem")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				avgMB := bytesToMB(p.AvgMemoryBytes)
				peakMB := bytesToMB(p.PeakMemoryBytes)
				valTxt := "—"
				if p.MemorySupported {
					valTxt = fmt.Sprintf("%.1f / %.1f MB", avgMB, peakMB)
				}
				ui.Row(c.Key("nums")).Children(func() {
					ui.Text(c.Key("l"), d.tr("内存")).FontSize(10.5).TextColor(k.Color("text-tertiary")).Grow(1)
					ui.Text(c.Key("v"), valTxt).FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
				})
				if p.MemorySupported {
					renderPerfRangeBar(c.Key("bar"), k, m.color, avgMB/maxMemMB, peakMB/maxMemMB)
				} else {
					renderPerfRangeBar(c.Key("bar"), k, k.Color("text-tertiary"), 0, 0)
				}
			})
		})
	})
}

func renderPerfRangeBar(c *ui.Context, k desktopkit.Kit, col ui.Color, avgRatio, peakRatio float64) {
	avg := clamp01f(float32(avgRatio))
	peak := clamp01f(float32(peakRatio))
	if peak < avg {
		peak = avg
	}
	trackCol := k.Color("text-primary").Alpha(0.08)
	if k.Dark {
		trackCol = k.Color("text-primary").Alpha(0.12)
	}
	box := ui.Box(c).FillWidth().Height(11)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 4 {
			return
		}
		barY := r.Y + 2
		const barH float32 = 7
		p.Fill(ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}, trackCol, 3.5)
		if peak > 0 {
			pw := max(peak*r.W, 4)
			p.Fill(ui.Rect{X: r.X, Y: barY, W: pw, H: barH}, col.Alpha(0.25), 3.5)
		}
		if avg > 0 {
			aw := max(avg*r.W, 4)
			p.Fill(ui.Rect{X: r.X, Y: barY, W: aw, H: barH}, col, 3.5)
		}
		if peak > 0 {
			mx := min(max(r.X+peak*r.W-1.25, r.X), r.X+r.W-2.5)
			p.Fill(ui.Rect{X: mx, Y: r.Y, W: 2.5, H: 11}, col, 1.25)
		}
	})
}

func renderPerfCountPill(c *ui.Context, k desktopkit.Kit, pal auditPalette, n int) {
	ui.Row(c).Padding(1, 6).Radius(999).Background(pal.insetBg).Border(1, pal.sep).Children(func() {
		ui.Text(c.Key("t"), strconv.Itoa(n)).FontSize(10.5).FontWeight(600).
			FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()
	})
}

func renderPerfRangeLegend(c *ui.Context, k desktopkit.Kit, d *viewState) {
	accent := perfHexColor(0x2B7FFF)
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		renderPerfSwatchLegend(c.Key("avg"), k, accent, d.tr("均值"))
		renderPerfSwatchLegend(c.Key("pk"), k, accent.Alpha(0.32), d.tr("峰值区间"))
	})
}

func (d *viewState) perfBackgroundMeta(k desktopkit.Kit, p engine.AuditBackgroundPerfProcess, fallbackIdx int) perfSeriesMeta {
	idx := fallbackIdx
	switch p.ID {
	case "system.unicd":
		idx = 0
	case "system.helper":
		idx = 2
	case "system.quick_panel":
		idx = 1
	case "system.cue":
		idx = 4
	case "system.stack":
		idx = 5
	}
	return d.perfMetaFor(k, engine.AuditPluginPerfSeries{ID: p.ID, Name: p.Name, Runtime: p.Runtime}, idx)
}

func perfBackgroundMaxima(bg *engine.AuditBackgroundPerfWindow) (float64, float64) {
	maxCPU := 10.0
	maxMemMB := 50.0
	for _, p := range bg.Processes {
		maxCPU = max(maxCPU, p.PeakCPUPercent)
		if p.MemorySupported {
			maxMemMB = max(maxMemMB, bytesToMB(p.PeakMemoryBytes))
		}
	}
	for _, p := range bg.OnDemand {
		maxCPU = max(maxCPU, p.PeakCPUPercent)
		if p.MemorySupported {
			maxMemMB = max(maxMemMB, bytesToMB(p.PeakMemoryBytes))
		}
	}
	return maxCPU, maxMemMB
}

func formatPerfDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	totalSec := ms / 1000
	if totalSec < 60 {
		return fmt.Sprintf("%ds", max(totalSec, 1))
	}
	totalMin := totalSec / 60
	if totalMin < 60 {
		return fmt.Sprintf("%dm", totalMin)
	}
	hours := totalMin / 60
	mins := totalMin % 60
	if mins == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %dm", hours, mins)
}

func clamp01(v float64) float64 {
	return min(max(v, 0), 1)
}

func clamp01f(v float32) float32 {
	return min(max(v, 0), 1)
}
