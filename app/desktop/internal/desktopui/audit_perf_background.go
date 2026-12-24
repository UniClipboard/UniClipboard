package desktopui

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type perfBgRange struct {
	startMs int64
	endMs   int64
}

func (d *viewState) renderAuditBackgroundView(k desktopkit.Kit, pal auditPalette, fallback *engineapi.AuditBackgroundPerfWindow, totalMemBytes uint64, bodyW float32) {
	rev := d.updates.audit.signal()
	type backgroundResult struct {
		data   engineapi.AuditBackgroundPerfResult
		loaded bool
	}
	history := ui.NewMemoFunc(func() backgroundResult {
		rev.Get()
		return backgroundResult{d.audit.Performance.Background, d.audit.Performance.BackgroundLoaded}
	}, func(a, b backgroundResult) bool {
		return a.loaded == b.loaded && reflect.DeepEqual(a.data, b.data)
	})
	ui.Column().Style(style.Padding(16, 18, 18, 18), style.Gap(12), style.Shadow(style.BoxShadow{Y: -1, Color: pal.sep, Inset: true})).
		Role(ui.RoleRegion).Label(d.tr("无 GUI 时的后台性能")).Children(func() {
		ui.Dynamic(func() {
			result := history.Get()
			selected := func() string {
				rev.Get()
				return d.audit.perf.backgroundSelection
			}
			ui.DynamicOn(selected, func(_ string) {
				bg := d.selectedAuditBackgroundWindow(fallback)
				d.renderAuditBackgroundHeader(k, pal, bg, result.data)
				if bg == nil || bg.SampleCount == 0 {
					d.renderAuditBackgroundEmpty(k, pal)
				}
			})
			sessions := result.data.Sessions
			if len(sessions) == 0 && !result.loaded && fallback != nil && fallback.SampleCount > 0 {
				sessions = []engineapi.AuditBackgroundPerfWindow{*fallback}
			}
			if len(sessions) > 0 {
				d.renderAuditBackgroundTimeline(k, pal, sessions, d.auditPerfTimelineRange(sessions))
			}
			ui.DynamicOn(selected, func(_ string) {
				bg := d.selectedAuditBackgroundWindow(fallback)
				if bg == nil || bg.SampleCount == 0 {
					return
				}
				d.renderAuditBackgroundStats(k, pal, bg, totalMemBytes, bodyW)
				d.renderAuditBackgroundComposition(k, pal, bg, bodyW)
				d.renderAuditBackgroundProcessList(k, pal, bg, bodyW)
				if len(bg.OnDemand) > 0 {
					d.renderAuditBackgroundOnDemandList(k, pal, bg, bodyW)
				}
			})
		})
	})
}
func (d *viewState) renderAuditBackgroundHeader(
	k desktopkit.Kit,
	pal auditPalette,
	bg *engineapi.AuditBackgroundPerfWindow,
	history engineapi.AuditBackgroundPerfResult,
) {
	ui.Row().Style(style.Align(style.Start), style.Gap(12), style.Wrap(true)).Children(func() {
		ui.Column().Key("left").Style(style.Grow(1), style.MinWidth(220), style.Gap(4)).Children(func() {
			ui.Row().Key("title-row").Style(style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Text(d.tr("无 GUI 时的后台性能")).Key("title").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(k.Color("text-primary")))
				if bg != nil && bg.SampleCount > 0 {
					status, tone := d.backgroundStatusDisplay(bg.Status)
					renderPerfStatusPill(k, pal, status, tone)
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
				ui.Text(meta).Key("period").Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")))
			}
			ui.Text(d.tr("Quick Panel 退出后按零计入后台平均值。")).Key("scope").
				Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
		})

		if d.audit.Performance.BackgroundLoaded && len(history.Sessions) > 0 {
			d.renderAuditBackgroundScopeToggle(k, pal, history.Sessions)
		}
	})
}

func (d *viewState) renderAuditBackgroundScopeToggle(k desktopkit.Kit, pal auditPalette, sessions []engineapi.AuditBackgroundPerfWindow) {
	selected := d.audit.perf.backgroundSelection
	isSummary := selected == "" || selected == "summary"
	latestKey := perfBackgroundSelectionKey(sessions[len(sessions)-1])
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		renderPerfSegButton(k, pal, fmt.Sprintf(d.tr("全部汇总 (%d)"), len(sessions)), isSummary, func() {
			d.audit.perf.backgroundSelection = "summary"
			d.publishView()
		})
		renderPerfSegButton(k, pal, d.tr("最近时段"), !isSummary, func() {
			d.audit.perf.backgroundSelection = latestKey
			d.publishView()
		})
	})
}

func renderPerfSegButton(k desktopkit.Kit, pal auditPalette, label string, active bool, click func()) {
	btn := ui.ButtonBase().Style(style.Padding(5, 10), style.Radius(7), style.Align(style.Center), style.BorderWidth(1)).
		Label(label).Group().OnClick(click)
	fg := k.Color("text-secondary")
	if active {
		accent := k.Color("accent-500")
		btn.Style(style.Background(accent), style.BorderColor(accent))
		fg = style.RGB(255, 255, 255)
	} else {
		btn.Style(style.Background(pal.insetBg), style.BorderColor(pal.sep), style.Hover(style.BorderColor(k.Color("border-button-hover"))))
	}
	btn.Children(func() {
		text := ui.Text(label).Key("t").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
		if !active {
			text.Style(style.GroupHover(style.TextColor(k.Color("text-primary"))))
		}
	})
}

func (d *viewState) renderAuditBackgroundEmpty(k desktopkit.Kit, pal auditPalette) {
	message := d.tr("GUI 退出后，服务会采集后台进程。进入此页可查看最近一次后台时段。")
	if d.audit.Performance.BackgroundLoaded {
		message = d.tr("所选时间段暂无后台性能统计")
	}
	ui.Column().Style(style.Padding(22, 16), style.Gap(4), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep), style.Align(style.Center)).Children(func() {
		ui.Text(message).Key("empty").Style(style.FontSize(12), style.TextColor(k.Color("text-secondary")))
	})
}

func (d *viewState) backgroundStatusDisplay(status string) (string, string) {
	if !d.audit.Performance.BackgroundLoaded {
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

func renderPerfStatusPill(k desktopkit.Kit, pal auditPalette, label, tone string) {
	var bg, fg, dot style.Color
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
	pill := ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(999), style.Align(style.Center), style.Background(bg))
	if hasBorder {
		pill.Style(style.BorderWidth(1), style.BorderColor(pal.sep))
	}
	pill.Children(func() {
		ui.Box().Key("d").Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(dot), style.NoShrink(true))
		ui.Text(label).Key("t").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func (d *viewState) auditPerfTimelineRange(sessions []engineapi.AuditBackgroundPerfWindow) perfBgRange {
	var startMs, endMs int64
	for _, s := range sessions {
		if s.StartedAtMs > 0 && (startMs == 0 || s.StartedAtMs < startMs) {
			startMs = s.StartedAtMs
		}
		if s.EndedAtMs > endMs {
			endMs = s.EndedAtMs
		}
	}
	if d.auditPerfWindow() == "custom" && d.audit.Performance.SinceMs > 0 && d.audit.Performance.UntilMs > d.audit.Performance.SinceMs {
		startMs = min(startMs, d.audit.Performance.SinceMs)
		endMs = max(endMs, d.audit.Performance.UntilMs)
	} else if len(d.audit.Performance.Data.TimestampsMs) >= 2 {
		ts := d.audit.Performance.Data.TimestampsMs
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
	k desktopkit.Kit,
	pal auditPalette,
	sessions []engineapi.AuditBackgroundPerfWindow,
	rng perfBgRange,
) {
	ui.Column().Style(style.Padding(12, 14), style.Gap(8), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Row().Key("top").Style(style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Text(d.tr("后台运行时段分布")).Key("lbl").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(k.Color("text-secondary")), style.Grow(1))
			ui.Row().Key("lg").Style(style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
				renderPerfSwatchLegend(k, perfHexColor(0x2B7FFF), d.tr("完整时段"))
				renderPerfSwatchLegend(k, perfHexColor(0xF59E0B), d.tr("采集中断"))
				renderPerfSwatchLegend(k, k.Color("text-primary").Alpha(0.16), d.tr("GUI 运行中"))
			})
		})

		d.renderAuditBackgroundTrack(k, pal, sessions, rng)
		d.renderAuditBackgroundTicks(k, rng)
	})
}

func renderPerfSwatchLegend(k desktopkit.Kit, col style.Color, label string) {
	ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
		ui.Box().Key("sw").Style(style.Width(10), style.Height(6), style.Radius(2), style.Background(col), style.NoShrink(true))
		ui.Text(label).Key("t").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
	})
}

func (d *viewState) renderAuditBackgroundTrack(k desktopkit.Kit, pal auditPalette, sessions []engineapi.AuditBackgroundPerfWindow, rng perfBgRange) {
	span := float64(max(rng.endMs-rng.startMs, 1))
	track := ui.Box().Style(style.Width(style.Fill), style.Height(28), style.Radius(7), style.BorderWidth(1), style.BorderColor(pal.sep), style.Overflow(style.Clip))
	stripe := k.Color("text-primary").Alpha(.05)
	if k.Dark {
		stripe = k.Color("text-primary").Alpha(.08)
	}
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Clip(r, 7, func() {
			for x := r.X - r.H; x < r.X+r.W+r.H; x += 12 {
				p.Line(x, r.Y+r.H, x+r.H, r.Y, 3, stripe)
			}
		})
	})
	track.Children(func() {
		for _, session := range sessions {
			d.renderAuditBackgroundSessionBlock(k, pal, track, session, rng, span)
		}
	})
}

func (d *viewState) renderAuditBackgroundSessionBlock(k desktopkit.Kit, pal auditPalette, track ui.Element, session engineapi.AuditBackgroundPerfWindow, rng perfBgRange, span float64) {
	key := perfBackgroundSelectionKey(session)
	leftFrac := clamp01(float64(session.StartedAtMs-rng.startMs) / span)
	rightFrac := clamp01(float64(session.EndedAtMs-rng.startMs) / span)
	width := func() float32 { return max(float32(rightFrac-leftFrac)*track.Size().Get().Width, 10) }
	left := func() float32 {
		w := track.Size().Get().Width
		return min(float32(leftFrac)*w, max(0, w-width()))
	}
	selected := func() bool {
		d.updates.audit.signal().Get()
		return d.audit.perf.backgroundSelection == key
	}
	blockColor, textColor := perfHexColor(0x2B7FFF), style.RGB(255, 255, 255)
	switch session.Status {
	case "interrupted":
		blockColor, textColor = perfHexColor(0xF59E0B), style.RGB(0x18, 0x18, 0x1B)
	case "active":
		blockColor = perfHexColor(0x0EA5E9)
	}
	label := fmt.Sprintf("%s · %s", time.UnixMilli(session.StartedAtMs).Local().Format("15:04"), d.backgroundStatusLabel(session.Status))
	hover := ui.NewSignal(false)
	block := ui.ButtonBase().Key(key).Label(label).
		Style(style.Position(style.Absolute), style.Left(left), style.Top(3), style.Width(width), style.Height(22),
			style.Radius(5), style.Background(blockColor), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				if selected() {
					return style.Of(style.BorderWidth(2), style.BorderColor(k.Color("text-primary")))
				}
				return style.Attr{}
			}), style.Opacity(func() float32 {
				if !selected() && d.audit.perf.backgroundSelection != "" && d.audit.perf.backgroundSelection != "summary" {
					return .32
				}
				return 1
			})).OnHover(hover.Set)
	if duration := formatPerfDuration(session.DurationMs); duration != "" {
		block.Children(func() {
			ui.Show(func() bool { return width() >= 42 }, func() {
				ui.Text(duration).Key("dur").Style(style.FontSize(10), style.FontWeight(650), style.FontFeatures("tnum"), style.TextColor(textColor), style.SingleLine(true))
			})
		})
	}
	block.OnClick(func() {
		if selected() {
			d.audit.perf.backgroundSelection = "summary"
		} else {
			d.audit.perf.backgroundSelection = key
		}
		d.publishView()
	})
	ui.Show(hover, func() { d.renderAuditBackgroundHoverSummary(k, pal, block, session) })
}

func (d *viewState) renderAuditBackgroundHoverSummary(
	k desktopkit.Kit,
	pal auditPalette,
	anchor ui.Element,
	s engineapi.AuditBackgroundPerfWindow,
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
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: style.Center, Offset: 6, EdgeMargin: 8}, func(panel ui.Element) {
		panel.Key("tip").Style(style.MaxWidth(style.Percent(90)), style.Padding(5, 10), style.Radius(7), style.Background(pal.cardBg),
			style.BorderWidth(1), style.BorderColor(k.Color("border-button-hover")), style.Shadow(style.BoxShadow{Y: 4, Blur: 14, Color: k.Color("shadow-dropdown-0")})).
			PassThrough(true).Role(ui.RoleTooltip).Label(summary)
		ui.Text(summary).Key("t").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")))
	})
}

func (d *viewState) renderAuditBackgroundTicks(k desktopkit.Kit, rng perfBgRange) {
	span := float64(max(rng.endMs-rng.startMs, 1))
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
		for i := range 5 {
			ts := rng.startMs + int64(span*float64(i)/4.0)
			lbl := formatPerfTimeLabel(ts, d.auditPerfWindow())
			ui.Text(lbl).Key(fmt.Sprintf("tk-%d", i)).Style(style.FontSize(10), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		}
	})
}

func (d *viewState) renderAuditBackgroundStats(
	k desktopkit.Kit,
	pal auditPalette,
	bg *engineapi.AuditBackgroundPerfWindow,
	totalMemBytes uint64,
	bodyW float32,
) {
	hasMemory := bg.MemorySupported || bg.TotalPeakMemoryBytes > 0
	memAvgVal, memPeakVal := "—", "—"
	memAvgRatio, memPeakRatio := float32(0), float32(0)
	memAvgSub := d.tr("暂无内存数据")
	memPeakSub := fmt.Sprintf(d.tr("共 %d 个后台进程"), len(bg.Processes))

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

	c1 := func() {
		renderAuditBackgroundStatCard(k, pal, d.tr("后台平均 CPU"), d.tr("后台合计"),
			fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent), perfHexColor(0x2B7FFF), cpuAvgRatio,
			fmt.Sprintf(d.tr("占峰值 %d%%"), cpuPeakShare))
	}
	c2 := func() {
		renderAuditBackgroundStatCard(k, pal, d.tr("后台峰值 CPU"), "Max",
			fmt.Sprintf("%.1f%%", bg.TotalPeakCPUPercent), perfHexColor(0x60A5FA), cpuPeakRatio,
			d.tr("健康阈值参考 < 25%"))
	}
	c3 := func() {
		renderAuditBackgroundStatCard(k, pal, d.tr("后台平均内存"), d.perfMemoryBasisLabel(),
			memAvgVal, perfHexColor(0x9810FA), memAvgRatio, memAvgSub)
	}
	c4 := func() {
		renderAuditBackgroundStatCard(k, pal, d.tr("后台峰值内存"), "Max",
			memPeakVal, perfHexColor(0xC084FC), memPeakRatio, memPeakSub)
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column().Style(style.Gap(8)).Children(func() {
			ui.Row().Key("r1").Style(style.Gap(8)).Children(func() {
				c1()
				c2()
			})
			ui.Row().Key("r2").Style(style.Gap(8)).Children(func() {
				c3()
				c4()
			})
		})
		return
	}
	ui.Row().Style(style.Gap(10)).Children(func() {
		c1()
		c2()
		c3()
		c4()
	})
}

func renderAuditBackgroundStatCard(
	k desktopkit.Kit,
	pal auditPalette,
	label, badge, value string,
	barCol style.Color,
	ratio float32,
	sub string,
) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(11, 13), style.Gap(6), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Row().Key("top").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(label).Key("label").Style(style.FontSize(11), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.SingleLine(true))
			if badge != "" {
				ui.Text(badge).Key("b").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			}
		})
		ui.Text(value).Key("value").Style(style.FontSize(19), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		renderPerfGaugeTrack(pal.sep, barCol, ratio)
		ui.Text(sub).Key("sub").Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
	})
}

func renderPerfGaugeTrack(trackCol, fillCol style.Color, ratio float32) {
	ratio = clamp01f(ratio)
	ui.Row().Style(style.Width(style.Fill), style.Height(6), style.Radius(999), style.Background(trackCol), style.Overflow(style.Clip)).Children(func() {
		if ratio > 0 {
			ui.Box().Key("f").Style(style.Grow(max(ratio, 0.03)), style.Height(6), style.Radius(999), style.Background(fillCol))
		}
		if ratio < 1 {
			ui.Box().Key("r").Style(style.Grow(max(1-ratio, 0.001)), style.Height(6))
		}
	})
}

func (d *viewState) renderAuditBackgroundComposition(
	k desktopkit.Kit,
	pal auditPalette,
	bg *engineapi.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	if len(bg.Processes) == 0 {
		return
	}
	type seg struct {
		color style.Color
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

	renderBarGroup := func(title, total string, segs []seg, sum float64) {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
			ui.Row().Key("hdr").Style(style.Align(style.Center)).Children(func() {
				ui.Text(title).Key("t").Style(style.FontSize(11), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.SingleLine(true))
				ui.Text(total).Key("v").Style(style.FontSize(11), style.FontWeight(650), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
			ui.Row().Key("bar").Style(style.Width(style.Fill), style.Height(9), style.Gap(2), style.Radius(999), style.Background(pal.sep), style.Overflow(style.Clip)).Children(func() {
				if sum <= 0 {
					return
				}
				for i, s := range segs {
					ui.Box().Key(fmt.Sprintf("s-%d", i)).Style(style.Grow(float32(s.val/sum)), style.Height(9), style.Background(s.color))
				}
			})
		})
	}

	ui.Column().Style(style.Padding(12, 14), style.Gap(10), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Row().Key("top").Style(style.Align(style.Center), style.Gap(10), style.Wrap(true)).Children(func() {
			ui.Text(d.tr("后台资源构成占比")).Key("title").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-secondary")), style.Grow(1))
			ui.Row().Key("lg").Style(style.Gap(10), style.Wrap(true)).Children(func() {
				for i, p := range bg.Processes {
					m := d.perfBackgroundMeta(k, p, i)
					ui.Row().Key(fmt.Sprintf("l-%d", i)).Style(style.Gap(5), style.Align(style.Center)).Children(func() {
						ui.Box().Key("d").Style(style.Width(7), style.Height(7), style.Radius(999), style.Background(m.color), style.NoShrink(true))
						ui.Text(m.name).Key("n").Style(style.FontSize(11), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
					})
				}
			})
		})
		memTotal := "—"
		if bg.MemorySupported || bg.TotalAvgMemoryBytes > 0 {
			memTotal = fmt.Sprintf("%.1f MB", bytesToMB(bg.TotalAvgMemoryBytes))
		}
		if bodyW > 0 && bodyW < 760 {
			ui.Column().Key("bars").Style(style.Gap(10)).Children(func() {
				renderBarGroup(d.tr("平均 CPU 分布"), fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent), cpuSegs, cpuSum)
				renderBarGroup(d.tr("平均内存分布"), memTotal, memSegs, memSum)
			})
		} else {
			ui.Row().Key("bars").Style(style.Gap(16)).Children(func() {
				renderBarGroup(d.tr("平均 CPU 分布"), fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent), cpuSegs, cpuSum)
				renderBarGroup(d.tr("平均内存分布"), memTotal, memSegs, memSum)
			})
		}
	})
}

func (d *viewState) renderAuditBackgroundProcessList(
	k desktopkit.Kit,
	pal auditPalette,
	bg *engineapi.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	maxCPU, maxMemMB := perfBackgroundMaxima(bg)
	ui.Column().Style(style.Gap(8)).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Key("left").Style(style.Align(style.Center), style.Gap(6), style.Grow(1)).Children(func() {
				ui.Text(d.tr("后台进程")).Key("resident-label").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(k.Color("text-primary")))
				renderPerfCountPill(k, pal, len(bg.Processes))
			})
			renderPerfRangeLegend(k, d)
		})
		for i, p := range bg.Processes {
			d.renderAuditBackgroundProcessRow(k, pal, p, i, maxCPU, maxMemMB, bodyW)
		}
	})
}

func (d *viewState) renderAuditBackgroundProcessRow(
	k desktopkit.Kit,
	pal auditPalette,
	p engineapi.AuditBackgroundPerfProcess,
	idx int,
	maxCPU, maxMemMB float64,
	bodyW float32,
) {
	m := d.perfBackgroundMeta(k, p, idx)
	idCol := func(fixedW float32) {
		row := ui.Row().Style(style.Gap(10), style.Align(style.Center))
		if fixedW > 0 {
			row.Style(style.Width(fixedW)).Style(style.Shrink(0))
		}
		row.Children(func() {
			renderPerfPluginTile(m, 28)
			ui.Column().Key("txt").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(m.name).Key("name").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				ui.Textf(d.tr("%d 个样本"), p.SampleCount).Key("samples").
					Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
		})
	}
	cpuCol := func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			ui.Row().Key("nums").Style(style.Align(style.Center)).Children(func() {
				ui.Text("CPU").Key("l").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.Grow(1))
				ui.Textf(d.tr("均值 %.1f%% · 峰值 %.1f%%"), p.AvgCPUPercent, p.PeakCPUPercent).Key("v").
					Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
			})
			renderPerfRangeBar(k, m.color, p.AvgCPUPercent/maxCPU, p.PeakCPUPercent/maxCPU)
		})
	}
	memCol := func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			avgMB := bytesToMB(p.AvgMemoryBytes)
			peakMB := bytesToMB(p.PeakMemoryBytes)
			valTxt := "—"
			if p.MemorySupported {
				valTxt = fmt.Sprintf(d.tr("均值 %.1f MB · 峰值 %.1f MB"), avgMB, peakMB)
			}
			ui.Row().Key("nums").Style(style.Align(style.Center)).Children(func() {
				ui.Text(d.tr("内存")).Key("l").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.Grow(1))
				ui.Text(valTxt).Key("v").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
			})
			if p.MemorySupported {
				renderPerfRangeBar(k, m.color, avgMB/maxMemMB, peakMB/maxMemMB)
			} else {
				renderPerfRangeBar(k, k.Color("text-tertiary"), 0, 0)
			}
		})
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column().Style(style.Padding(10, 14), style.Gap(9), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
			idCol(0)
			cpuCol()
			memCol()
		})
		return
	}
	ui.Row().Style(style.Padding(10, 14), style.Gap(16), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep), style.Align(style.Center)).Children(func() {
		idCol(200)
		cpuCol()
		memCol()
	})
}

func (d *viewState) renderAuditBackgroundOnDemandList(
	k desktopkit.Kit,
	pal auditPalette,
	bg *engineapi.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	maxCPU, maxMemMB := perfBackgroundMaxima(bg)
	ui.Column().Style(style.Gap(8)).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Key("left").Style(style.Align(style.Center), style.Gap(6), style.Grow(1)).Children(func() {
				ui.Text(d.tr("单独统计的短时进程")).Key("demand-label").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(k.Color("text-primary")))
				renderPerfCountPill(k, pal, len(bg.OnDemand))
			})
			ui.Text(d.tr("不计入后台合计")).Key("hint").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
		})

		if bodyW > 0 && bodyW < 760 || len(bg.OnDemand) == 1 {
			ui.Column().Key("col").Style(style.Gap(8)).Children(func() {
				for i, p := range bg.OnDemand {
					d.renderAuditBackgroundOnDemandCard(k, pal, p, i, maxCPU, maxMemMB)
				}
			})
			return
		}
		for i := 0; i < len(bg.OnDemand); i += 2 {
			ui.Row().Key(fmt.Sprintf("row-%d", i)).Style(style.Gap(10), style.Align(style.Stretch)).Children(func() {
				d.renderAuditBackgroundOnDemandCard(k, pal, bg.OnDemand[i], i, maxCPU, maxMemMB)
				if i+1 < len(bg.OnDemand) {
					d.renderAuditBackgroundOnDemandCard(k, pal, bg.OnDemand[i+1], i+1, maxCPU, maxMemMB)
				} else {
					ui.Box().Key("spacer").Style(style.Grow(1), style.MinWidth(0))
				}
			})
		}
	})
}

func (d *viewState) renderAuditBackgroundOnDemandCard(
	k desktopkit.Kit,
	pal auditPalette,
	p engineapi.AuditBackgroundPerfProcess,
	idx int,
	maxCPU, maxMemMB float64,
) {
	m := d.perfBackgroundMeta(k, p, idx+4)
	card := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(11, 14), style.Gap(9), style.Radius(10), style.Background(pal.insetBg))
	dashCol := k.Color("border-button-hover")
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.StrokeDashed(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(r.W-1, 0), H: max(r.H-1, 0)}, dashCol, 10, 1)
	})
	card.Children(func() {
		ui.Row().Key("top").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			renderPerfPluginTile(m, 28)
			ui.Column().Key("txt").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(m.name).Key("name").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				ui.Textf(d.tr("%d 个样本"), p.SampleCount).Key("samples").
					Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
			if p.Activations > 0 {
				ui.Row().Key("act").Style(style.Padding(2, 8), style.Radius(999), style.Background(m.tileBg), style.NoShrink(true)).Children(func() {
					ui.Textf(d.tr("活跃 %d 次"), p.Activations).Key("t").
						Style(style.FontSize(10.5), style.FontWeight(650), style.FontFeatures("tnum"), style.TextColor(m.tileFg), style.SingleLine(true))
				})
			}
		})

		ui.Row().Key("bars").Style(style.Gap(12)).Children(func() {
			ui.Column().Key("cpu").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Row().Key("nums").Children(func() {
					ui.Text("CPU").Key("l").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.Grow(1))
					ui.Textf("%.1f%% / %.1f%%", p.AvgCPUPercent, p.PeakCPUPercent).Key("v").
						Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
				})
				renderPerfRangeBar(k, m.color, p.AvgCPUPercent/maxCPU, p.PeakCPUPercent/maxCPU)
			})
			ui.Column().Key("mem").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				avgMB := bytesToMB(p.AvgMemoryBytes)
				peakMB := bytesToMB(p.PeakMemoryBytes)
				valTxt := "—"
				if p.MemorySupported {
					valTxt = fmt.Sprintf("%.1f / %.1f MB", avgMB, peakMB)
				}
				ui.Row().Key("nums").Children(func() {
					ui.Text(d.tr("内存")).Key("l").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.Grow(1))
					ui.Text(valTxt).Key("v").Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
				})
				if p.MemorySupported {
					renderPerfRangeBar(k, m.color, avgMB/maxMemMB, peakMB/maxMemMB)
				} else {
					renderPerfRangeBar(k, k.Color("text-tertiary"), 0, 0)
				}
			})
		})
	})
}

func renderPerfRangeBar(k desktopkit.Kit, col style.Color, avgRatio, peakRatio float64) {
	avg := clamp01f(float32(avgRatio))
	peak := clamp01f(float32(peakRatio))
	if peak < avg {
		peak = avg
	}
	trackCol := k.Color("text-primary").Alpha(0.08)
	if k.Dark {
		trackCol = k.Color("text-primary").Alpha(0.12)
	}
	box := ui.Box().Style(style.Width(style.Fill), style.Height(11))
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

func renderPerfCountPill(k desktopkit.Kit, pal auditPalette, n int) {
	ui.Row().Style(style.Padding(1, 6), style.Radius(999), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Text(strconv.Itoa(n)).Key("t").Style(style.FontSize(10.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
	})
}

func renderPerfRangeLegend(k desktopkit.Kit, d *viewState) {
	accent := perfHexColor(0x2B7FFF)
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		renderPerfSwatchLegend(k, accent, d.tr("均值"))
		renderPerfSwatchLegend(k, accent.Alpha(0.32), d.tr("峰值区间"))
	})
}

func (d *viewState) perfBackgroundMeta(k desktopkit.Kit, p engineapi.AuditBackgroundPerfProcess, fallbackIdx int) perfSeriesMeta {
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
	return d.perfMetaFor(k, engineapi.AuditPluginPerfSeries{ID: p.ID, Name: p.Name, Runtime: p.Runtime}, idx)
}

func perfBackgroundMaxima(bg *engineapi.AuditBackgroundPerfWindow) (float64, float64) {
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
