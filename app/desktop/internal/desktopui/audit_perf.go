package desktopui

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
)

type auditPerfState struct {
	window              string // "15m", "1h", "24h", "7d", "30d", "90d", "custom"
	runtimeFilter       string // "all", "proc", "lua", "builtin"
	customFrom          string
	customUntil         string
	sinceMs             int64
	untilMs             int64
	rangeError          bool
	background          engine.AuditBackgroundPerfResult
	backgroundLoaded    bool
	backgroundSelection string
	sortCol             string // "cpu", "cpuPeak", "mem", "memPeak"
	sortAsc             bool
	focusedSeries       string
	data                engine.AuditPluginPerfResult
	loaded              bool
	loading             bool
	loadingSince        time.Time
	failed              bool
	lastQueryKey        string
	lastLoadedAt        time.Time
	requestSeq          uint64
}

func (d *viewState) auditPerfWindow() string {
	switch d.audit.perf.window {
	case "15m", "1h", "24h", "7d", "30d", "90d", "custom":
		return d.audit.perf.window
	default:
		d.audit.perf.window = "1h"
		return "1h"
	}
}

func (d *viewState) selectAuditPerfWindow(window string) {
	d.audit.perf.window = window
	if window == "custom" && d.audit.perf.sinceMs == 0 {
		until := time.Now().Truncate(time.Minute)
		from := until.Add(-time.Hour)
		d.audit.perf.customFrom = from.Format("2006-01-02 15:04")
		d.audit.perf.customUntil = until.Format("2006-01-02 15:04")
		d.audit.perf.sinceMs = from.UnixMilli()
		d.audit.perf.untilMs = until.Add(time.Minute - time.Millisecond).UnixMilli()
	}
	d.audit.perf.backgroundSelection = ""
	d.refreshAuditPerf()
}

func (d *viewState) applyAuditPerfCustomRange() {
	from, fromErr := time.ParseInLocation("2006-01-02 15:04", strings.TrimSpace(d.audit.perf.customFrom), time.Local)
	until, untilErr := time.ParseInLocation("2006-01-02 15:04", strings.TrimSpace(d.audit.perf.customUntil), time.Local)
	if fromErr != nil || untilErr != nil || from.After(until) {
		d.audit.perf.rangeError = true
		return
	}
	d.audit.perf.rangeError = false
	d.audit.perf.sinceMs = from.UnixMilli()
	d.audit.perf.untilMs = until.Add(time.Minute - time.Millisecond).UnixMilli()
	d.audit.perf.backgroundSelection = ""
	d.refreshAuditPerf()
}

func (d *viewState) auditPerfRuntime() string {
	switch d.audit.perf.runtimeFilter {
	case "core", "proc", "lua", "builtin":
		return d.audit.perf.runtimeFilter
	default:
		d.audit.perf.runtimeFilter = "all"
		return "all"
	}
}

func (d *viewState) auditPerfSortCol() string {
	switch d.audit.perf.sortCol {
	case "cpu", "cpuPeak", "mem", "memPeak":
		return d.audit.perf.sortCol
	default:
		d.audit.perf.sortCol = "cpu"
		return "cpu"
	}
}

func (d *viewState) auditPerfQueryKey() string {
	if d.auditPerfWindow() == "custom" {
		return fmt.Sprintf("custom|%s|%d|%d", d.auditPerfRuntime(), d.audit.perf.sinceMs, d.audit.perf.untilMs)
	}
	return d.auditPerfWindow() + "|" + d.auditPerfRuntime()
}

func (d *viewState) auditPerfShowBusy() bool {
	return d.audit.perf.loading &&
		!d.audit.perf.loadingSince.IsZero() &&
		time.Since(d.audit.perf.loadingSince) >= foregroundLoadingIndicatorDelay
}

func (d *viewState) refreshAuditPerf() {
	if d.live == nil {
		return
	}
	d.live.loadAuditPerf(d, true)
}

func (l *liveState) loadAuditPerf(d *viewState, force bool) {
	if l == nil || d.audit.perf.loading {
		return
	}
	key := d.auditPerfQueryKey()
	if !force && d.audit.perf.loaded && key == d.audit.perf.lastQueryKey && time.Since(d.audit.perf.lastLoadedAt) < 5*time.Second {
		return
	}
	q := engine.AuditPluginPerfQuery{
		Window:  d.auditPerfWindow(),
		Runtime: d.auditPerfRuntime(),
	}
	if q.Window == "custom" {
		q.SinceMs, q.UntilMs = d.audit.perf.sinceMs, d.audit.perf.untilMs
		q.Window = ""
	}
	bgQuery := engine.AuditBackgroundPerfQuery{SinceMs: q.SinceMs, UntilMs: q.UntilMs, Limit: 100}
	if q.Window != "" {
		var duration time.Duration
		switch q.Window {
		case "15m":
			duration = 15 * time.Minute
		case "24h":
			duration = 24 * time.Hour
		case "7d":
			duration = 7 * 24 * time.Hour
		case "30d":
			duration = 30 * 24 * time.Hour
		case "90d":
			duration = 90 * 24 * time.Hour
		default:
			duration = time.Hour
		}
		bgQuery.UntilMs = time.Now().UnixMilli()
		bgQuery.SinceMs = bgQuery.UntilMs - duration.Milliseconds()
	}
	d.audit.perf.requestSeq++
	reqSeq := d.audit.perf.requestSeq
	d.audit.perf.loading = true
	d.audit.perf.loadingSince = time.Now()
	d.audit.perf.lastQueryKey = key
	l.scheduleWake(d)

	if !l.enqueue(func(ctx context.Context) func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := l.client.GetAuditPluginPerf(reqCtx, q)
		var background engine.AuditBackgroundPerfResult
		if err == nil {
			background, err = l.client.GetAuditBackgroundPerf(reqCtx, bgQuery)
		}
		return func() {
			if d.audit.perf.requestSeq != reqSeq {
				return
			}
			d.audit.perf.loading = false
			d.audit.perf.loadingSince = time.Time{}
			if err != nil {
				d.audit.perf.failed = true
				return
			}
			d.audit.perf.failed = false
			d.audit.perf.loaded = true
			d.audit.perf.lastLoadedAt = time.Now()
			d.audit.perf.data = res
			d.audit.perf.background = background
			d.audit.perf.backgroundLoaded = true
		}
	}) {
		if d.audit.perf.requestSeq == reqSeq {
			d.audit.perf.loading = false
			d.audit.perf.loadingSince = time.Time{}
		}
	}
}

func (d *viewState) renderAuditPerfToolbar(c *ui.Context, k desktopkit.Kit, controlH, controlR float32, narrowTB bool) {
	ui.Row(c.Key("audit-perf-tb")).Gap(6).AlignItems(ui.Center).Children(func() {
		if !narrowTB {
			rt := d.auditPerfRuntime()
			rtSel := k.Select(c.Key("perf-runtime"), desktopkit.SelectProps{
				Label:  d.tr("按运行类型筛选"),
				Value:  &rt,
				Filter: true,
				Items: []desktopkit.SelectItem{
					{Value: "all", Label: d.tr("全部运行类型")},
					{Value: "core", Label: d.tr("核心进程")},
					{Value: "proc", Label: d.tr("外部独立进程")},
					{Value: "lua", Label: d.tr("Lua 沙盒")},
					{Value: "builtin", Label: d.tr("内置插件")},
				},
			})
			rtSel.Element.Height(controlH).Radius(controlR)
			if rtSel.Changed {
				d.audit.perf.runtimeFilter = rt
				d.audit.perf.focusedSeries = ""
				d.refreshAuditPerf()
			}

			win := d.auditPerfWindow()
			winSel := k.Select(c.Key("perf-window"), desktopkit.SelectProps{
				Label:  d.tr("时间范围"),
				Value:  &win,
				Filter: true,
				Items: []desktopkit.SelectItem{
					{Value: "15m", Label: d.tr("最近 15 分钟")},
					{Value: "1h", Label: d.tr("最近 1 小时")},
					{Value: "24h", Label: d.tr("最近 24 小时")},
					{Value: "7d", Label: d.tr("最近 7 天")},
					{Value: "30d", Label: d.tr("最近 30 天")},
					{Value: "90d", Label: d.tr("最近 90 天")},
					{Value: "custom", Label: d.tr("自定义时间段")},
				},
			})
			winSel.Element.Height(controlH).Radius(controlR)
			if winSel.Changed {
				d.selectAuditPerfWindow(win)
			}
		}

		showBusy := d.auditPerfShowBusy()
		if k.ToolbarIconButton(c.Key("perf-refresh"), desktopkit.ToolbarIconButtonProps{
			Icon:     desktopkit.IconRetry,
			Label:    d.tr("刷新"),
			Tooltip:  d.tr("刷新性能统计"),
			Busy:     showBusy,
			Disabled: showBusy,
		}).Clicked() {
			d.refreshAuditPerf()
		}
	})
}

type perfSeriesMeta struct {
	id     string
	name   string
	short  string
	color  ui.Color
	tileBg ui.Color
	tileFg ui.Color
}

var perfSeriesHexColors = []uint32{
	0x2B7FFF, // Blue
	0x9810FA, // Purple
	0x00A6C2, // Cyan
	0x5EA500, // Lime
	0xF57C00, // Orange
	0xEC003F, // Rose
	0x6366F1, // Indigo
	0x64748B, // Slate
}

var perfSeriesHues = []string{"blue", "purple", "cyan", "lime", "orange", "rose", "blue", "blue"}

func perfHexColor(hex uint32) ui.Color {
	return ui.RGBA(uint8(hex>>16), uint8(hex>>8), uint8(hex), 0xFF)
}

func (d *viewState) perfPluginDisplayName(p engine.AuditPluginPerfSeries) string {
	switch p.ID {
	case "system.unicd":
		return d.tr("unicd 后台服务")
	case "system.gui":
		return d.tr("GUI 主窗口")
	case "system.helper":
		return d.tr("Helper 托盘助手")
	case "system.quick_panel":
		return d.tr("Quick Panel 快捷面板")
	case "system.cue":
		return d.tr("Cue 轻提示")
	case "system.stack":
		return d.tr("悬浮模式")
	}
	for _, b := range builtinPluginEntries {
		if b.id == p.ID {
			return d.tr(b.name)
		}
	}
	if strings.TrimSpace(p.Name) != "" {
		return p.Name
	}
	return p.ID
}

func perfPluginShortLabel(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "P"
	}
	runes := []rune(trimmed)
	if (runes[0] >= 'A' && runes[0] <= 'Z') || (runes[0] >= 'a' && runes[0] <= 'z') {
		if len(runes) >= 3 && runes[1] <= 127 && runes[2] <= 127 {
			return strings.ToUpper(string(runes[:3]))
		}
		if len(runes) >= 2 && runes[1] <= 127 {
			return strings.ToUpper(string(runes[:2]))
		}
		return strings.ToUpper(string(runes[:1]))
	}
	return string(runes[:1])
}

func (d *viewState) perfMetaFor(k desktopkit.Kit, p engine.AuditPluginPerfSeries, idx int) perfSeriesMeta {
	name := d.perfPluginDisplayName(p)
	ci := idx % len(perfSeriesHexColors)
	if p.ID == "system.stack" {
		ci = 5 // Keep Stack rose-colored when CPU sorting changes its row.
	}
	hue := perfSeriesHues[ci]
	bg := k.Color("status-" + hue + "-background")
	fg := k.Color("status-" + hue + "-text")
	if ci == 7 {
		bg = k.Color("background-secondary-default")
		fg = k.Color("text-secondary")
	}
	return perfSeriesMeta{
		id:     p.ID,
		name:   name,
		short:  perfPluginShortLabel(name),
		color:  perfHexColor(perfSeriesHexColors[ci]),
		tileBg: bg,
		tileFg: fg,
	}
}

func (d *viewState) renderAuditPerfView(c *ui.Context, k desktopkit.Kit, pal auditPalette, bodyW float32) {
	if d.audit.perf.failed && !d.audit.perf.loaded {
		d.renderAuditBannerBox(c.Key("perf-err"), k, desktopkit.StatusCritical, d.tr("无法读取插件性能统计数据。请重试。"))
	}

	scroll := k.Scroll(c.Key("perf-scroll")).Grow(1).MinHeight(0).MinWidth(0).Background(pal.cardBg).Role(ui.RoleRegion).Label(d.tr("插件性能统计"))
	scroll.Children(func() {
		ui.Column(c.Key("perf-pad")).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			if availability := d.audit.perf.data.Availability; availability != nil && (availability.Degraded || len(availability.Gaps) > 0) {
				d.renderAuditBannerBox(c.Key("perf-gap"), k, desktopkit.StatusWarning,
					d.tr("性能采集存在缺口，所选时间段的统计可能不完整。"))
			}
			d.renderAuditPerfRangeControls(c.Key("range"), k, pal, bodyW)
			data := d.audit.perf.data
			if !d.audit.perf.loaded && len(data.Plugins) == 0 {
				d.renderAuditPerfEmpty(c.Key("empty"), k, pal)
				return
			}

			metas := make(map[string]perfSeriesMeta, len(data.Plugins))
			for i, p := range data.Plugins {
				metas[p.ID] = d.perfMetaFor(k, p, i)
			}

			d.renderAuditPerfKPIRow(c.Key("kpi"), k, pal, data, metas, bodyW)
			d.renderAuditBackgroundView(c.Key("background"), k, pal, data.BackgroundWindow, bodyW)
			d.renderAuditPerfTrendRow(c.Key("trends"), k, pal, data, metas, bodyW)
			d.renderAuditPerfTable(c.Key("table"), k, pal, data, metas)
		})
	})
}

func (d *viewState) renderAuditPerfRangeControls(c *ui.Context, k desktopkit.Kit, pal auditPalette, bodyW float32) {
	if d.auditPerfWindow() != "custom" && bodyW >= 820 {
		return
	}
	ui.Column(c).Padding(12, 18).Gap(8).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
		if bodyW < 820 {
			window := d.auditPerfWindow()
			selection := k.Select(c.Key("range-select"), desktopkit.SelectProps{
				Label: d.tr("时间范围"), Value: &window, Filter: true,
				Items: []desktopkit.SelectItem{
					{Value: "15m", Label: d.tr("最近 15 分钟")},
					{Value: "1h", Label: d.tr("最近 1 小时")},
					{Value: "24h", Label: d.tr("最近 24 小时")},
					{Value: "7d", Label: d.tr("最近 7 天")},
					{Value: "30d", Label: d.tr("最近 30 天")},
					{Value: "90d", Label: d.tr("最近 90 天")},
					{Value: "custom", Label: d.tr("自定义时间段")},
				},
			})
			if selection.Changed {
				d.selectAuditPerfWindow(window)
			}
		}
		if d.auditPerfWindow() != "custom" {
			return
		}
		errText := ""
		if d.audit.perf.rangeError {
			errText = d.tr("请输入有效的起止时间")
		}
		fields := func(cc *ui.Context) {
			ui.Column(cc.Key("from")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(cc.Key("from-label"), d.tr("开始时间")).FontSize(11).TextColor(k.Color("text-secondary"))
				k.TextField(cc.Key("from-field"), desktopkit.TextFieldProps{
					Label: d.tr("开始时间"), Value: &d.audit.perf.customFrom,
					Placeholder: "YYYY-MM-DD HH:MM", Error: errText,
				})
			})
			ui.Column(cc.Key("until")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(cc.Key("until-label"), d.tr("结束时间")).FontSize(11).TextColor(k.Color("text-secondary"))
				k.TextField(cc.Key("until-field"), desktopkit.TextFieldProps{
					Label: d.tr("结束时间"), Value: &d.audit.perf.customUntil,
					Placeholder: "YYYY-MM-DD HH:MM", Error: errText,
				})
			})
		}
		if bodyW < 820 {
			ui.Column(c.Key("fields")).Gap(8).Children(func() { fields(c.Key("pair")) })
		} else {
			ui.Row(c.Key("fields")).Gap(8).Children(func() { fields(c.Key("pair")) })
		}
		if k.Button(c.Key("apply-range"), d.tr("查看时间段"), desktopkit.ButtonProps{
			Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall,
		}).Clicked() {
			d.applyAuditPerfCustomRange()
		}
	})
}

func (d *viewState) renderAuditPerfEmpty(c *ui.Context, k desktopkit.Kit, pal auditPalette) {
	msg := d.tr("暂无插件性能统计数据")
	hint := d.tr("启用插件后，系统会自动采样各插件的 CPU 与内存消耗。")
	if d.audit.perf.loading {
		msg = d.tr("正在采样插件性能数据…")
		hint = ""
	}
	ui.Column(c).Padding(56, 24).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("ic-box")).Size(48, 48).Radius(14).Center().Background(pal.insetBg).Children(func() {
			k.Icon(c.Key("ic"), desktopkit.IconQuickPanel, 22).TextColor(k.Color("text-tertiary"))
		})
		ui.Text(c.Key("msg"), msg).FontSize(14).FontWeight(600).TextColor(k.Color("text-primary"))
		if hint != "" {
			ui.Text(c.Key("hint"), hint).FontSize(12).TextColor(k.Color("text-secondary"))
		}
	})
}

func (d *viewState) renderAuditPerfKPIRow(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	data engine.AuditPluginPerfResult,
	metas map[string]perfSeriesMeta,
	bodyW float32,
) {
	historical := d.auditPerfWindow() == "custom" && d.audit.perf.untilMs > 0 && d.audit.perf.untilMs < time.Now().Add(-time.Minute).UnixMilli()
	var topCPU, topMem *engine.AuditPluginPerfSeries
	for i := range data.Plugins {
		p := &data.Plugins[i]
		if !historical && !p.Running {
			continue
		}
		cpu := p.CurrentCPUPercent
		memory := p.CurrentMemoryBytes
		if historical {
			cpu = p.AvgCPUPercent
			memory = p.AvgMemoryBytes
		}
		topCPUValue := float64(-1)
		if topCPU != nil {
			topCPUValue = topCPU.CurrentCPUPercent
			if historical {
				topCPUValue = topCPU.AvgCPUPercent
			}
		}
		if cpu > topCPUValue {
			topCPU = p
		}
		topMemValue := uint64(0)
		if topMem != nil {
			topMemValue = topMem.CurrentMemoryBytes
			if historical {
				topMemValue = topMem.AvgMemoryBytes
			}
		}
		if p.MemorySupported && (historical || p.CurrentMemoryBytes > 0) && (topMem == nil || memory > topMemValue) {
			topMem = p
		}
	}

	c1 := func(cc *ui.Context) { d.renderPerfKPICPUCard(cc, k, pal, data, historical) }
	c2 := func(cc *ui.Context) { d.renderPerfKPIMemCard(cc, k, pal, data, historical) }
	c3 := func(cc *ui.Context) { d.renderPerfKPITopCPUCard(cc, k, topCPU, metas, historical) }
	c4 := func(cc *ui.Context) { d.renderPerfKPITopMemCard(cc, k, topMem, metas, historical) }

	if bodyW > 0 && bodyW < 820 {
		ui.Column(c).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
			ui.Row(c.Key("r1")).AlignItems(ui.Stretch).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
				c1(c.Key("c1"))
				ui.Box(c.Key("d1")).Width(1).Shrink(0).Background(pal.sep)
				c2(c.Key("c2"))
			})
			ui.Row(c.Key("r2")).AlignItems(ui.Stretch).Children(func() {
				c3(c.Key("c3"))
				ui.Box(c.Key("d2")).Width(1).Shrink(0).Background(pal.sep)
				c4(c.Key("c4"))
			})
		})
		return
	}

	ui.Row(c).AlignItems(ui.Stretch).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
		c1(c.Key("c1"))
		ui.Box(c.Key("d1")).Width(1).Shrink(0).Background(pal.sep)
		c2(c.Key("c2"))
		ui.Box(c.Key("d2")).Width(1).Shrink(0).Background(pal.sep)
		c3(c.Key("c3"))
		ui.Box(c.Key("d3")).Width(1).Shrink(0).Background(pal.sep)
		c4(c.Key("c4"))
	})
}

func (d *viewState) backgroundProcessName(p engine.AuditBackgroundPerfProcess) string {
	return d.perfPluginDisplayName(engine.AuditPluginPerfSeries{ID: p.ID, Name: p.Name})
}

func (d *viewState) renderAuditBackgroundView(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	history := d.audit.perf.background
	bg = d.selectedAuditBackgroundWindow(bg)
	ui.Column(c).Padding(16, 18).Gap(12).InsetShadow(0, -1, 0, 0, pal.sep).
		Role(ui.RoleRegion).Label(d.tr("无 GUI 时的后台性能")).Children(func() {
		ui.Text(c.Key("title"), d.tr("无 GUI 时的后台性能")).FontSize(15).
			FontWeight(650).TextColor(k.Color("text-primary"))
		if d.audit.perf.backgroundLoaded && len(history.Sessions) > 0 {
			selected := d.audit.perf.backgroundSelection
			if selected == "" {
				selected = "summary"
			}
			items := make([]desktopkit.SelectItem, 0, len(history.Sessions)+1)
			items = append(items, desktopkit.SelectItem{Value: "summary", Label: d.tr("所选时间段汇总")})
			for _, session := range history.Sessions {
				label := fmt.Sprintf("%s · %s", time.UnixMilli(session.StartedAtMs).Local().Format("2006-01-02 15:04"), d.backgroundStatusLabel(session.Status))
				items = append(items, desktopkit.SelectItem{Value: perfBackgroundSelectionKey(session), Label: label})
			}
			picker := k.Select(c.Key("period-select"), desktopkit.SelectProps{
				Label: d.tr("后台时段"), Value: &selected, Items: items, Filter: true,
			})
			if picker.Changed {
				d.audit.perf.backgroundSelection = selected
			}
		}
		if bg == nil || bg.SampleCount == 0 {
			message := d.tr("GUI 退出后，服务会采集后台进程。进入此页可查看最近一次后台时段。")
			if d.audit.perf.backgroundLoaded {
				message = d.tr("所选时间段暂无后台性能统计")
			}
			ui.Text(c.Key("empty"), message).
				FontSize(12).TextColor(k.Color("text-secondary"))
			return
		}
		status := d.tr("最近完整时段")
		if d.audit.perf.backgroundLoaded {
			status = d.backgroundStatusLabel(bg.Status)
		} else if bg.Status == "active" {
			status = d.tr("正在采集")
		}
		started := time.UnixMilli(bg.StartedAtMs).Local().Format("2006-01-02 15:04:05")
		ended := time.UnixMilli(bg.EndedAtMs).Local().Format("15:04:05")
		ui.Text(c.Key("period"), fmt.Sprintf(d.tr("%s · %s 至 %s · %d 个样本"), status, started, ended, bg.SampleCount)).
			FontSize(11.5).FontFeatures("tnum").TextColor(k.Color("text-secondary"))
		ui.Text(c.Key("scope"), d.tr("常驻合计不含 GUI 主窗口和按需进程。")).
			FontSize(11.5).TextColor(k.Color("text-tertiary"))

		d.renderAuditBackgroundStats(c.Key("stats"), k, pal, bg, bodyW)

		ui.Text(c.Key("resident-label"), d.tr("后台常驻进程")).FontSize(12).
			FontWeight(600).TextColor(k.Color("text-secondary"))
		for i, p := range bg.Processes {
			d.renderAuditBackgroundProcess(c.Key(fmt.Sprintf("resident-%d", i)), k, pal, p)
		}
		if len(bg.OnDemand) > 0 {
			ui.Text(c.Key("demand-label"), d.tr("期间按需运行的进程")).FontSize(12).
				FontWeight(600).TextColor(k.Color("text-secondary"))
			for i, p := range bg.OnDemand {
				d.renderAuditBackgroundProcess(c.Key(fmt.Sprintf("demand-%d", i)), k, pal, p)
			}
		}
	})
}

func (d *viewState) selectedAuditBackgroundWindow(fallback *engine.AuditBackgroundPerfWindow) *engine.AuditBackgroundPerfWindow {
	if !d.audit.perf.backgroundLoaded {
		return fallback
	}
	history := d.audit.perf.background
	selected := d.audit.perf.backgroundSelection
	if selected == "" || selected == "summary" {
		return history.Summary
	}
	for i := range history.Sessions {
		session := &history.Sessions[i]
		if perfBackgroundSelectionKey(*session) == selected {
			return session
		}
	}
	return history.Summary
}

func (d *viewState) renderAuditBackgroundStats(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	bg *engine.AuditBackgroundPerfWindow,
	bodyW float32,
) {
	hasMemory := bg.MemorySupported || bg.TotalPeakMemoryBytes > 0
	memoryAverage, memoryPeak := "—", "—"
	if hasMemory {
		memoryAverage = fmt.Sprintf("%.1f MB", bytesToMB(bg.TotalAvgMemoryBytes))
		memoryPeak = fmt.Sprintf("%.1f MB", bytesToMB(bg.TotalPeakMemoryBytes))
	}
	cpuAverage := func(cc *ui.Context) {
		renderAuditBackgroundStat(cc, k, pal, d.tr("后台平均 CPU"), fmt.Sprintf("%.1f%%", bg.TotalAvgCPUPercent))
	}
	cpuPeak := func(cc *ui.Context) {
		renderAuditBackgroundStat(cc, k, pal, d.tr("后台峰值 CPU"), fmt.Sprintf("%.1f%%", bg.TotalPeakCPUPercent))
	}
	memAverage := func(cc *ui.Context) {
		renderAuditBackgroundStat(cc, k, pal, d.tr("后台平均内存"), memoryAverage)
	}
	memPeak := func(cc *ui.Context) {
		renderAuditBackgroundStat(cc, k, pal, d.tr("后台峰值内存"), memoryPeak)
	}
	if bodyW > 0 && bodyW < 820 {
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c.Key("cpu")).Gap(8).Children(func() {
				cpuAverage(c.Key("avg"))
				cpuPeak(c.Key("peak"))
			})
			ui.Row(c.Key("mem")).Gap(8).Children(func() {
				memAverage(c.Key("avg"))
				memPeak(c.Key("peak"))
			})
		})
		return
	}
	ui.Row(c).Gap(8).Children(func() {
		cpuAverage(c.Key("cpu-avg"))
		cpuPeak(c.Key("cpu-peak"))
		memAverage(c.Key("mem-avg"))
		memPeak(c.Key("mem-peak"))
	})
}

func perfBackgroundSelectionKey(session engine.AuditBackgroundPerfWindow) string {
	return fmt.Sprintf("%d:%d:%s", session.StartedAtMs, session.EndedAtMs, session.Status)
}

func (d *viewState) backgroundStatusLabel(status string) string {
	switch status {
	case "active":
		return d.tr("正在采集")
	case "interrupted":
		return d.tr("采集中断")
	case "summary":
		return d.tr("所选时间段汇总")
	default:
		return d.tr("最近完整时段")
	}
}

func renderAuditBackgroundStat(c *ui.Context, k desktopkit.Kit, pal auditPalette, label, value string) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(10, 12).Gap(5).Radius(8).Background(pal.insetBg).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(11).TextColor(k.Color("text-secondary")).SingleLine()
		ui.Text(c.Key("value"), value).FontSize(16).FontWeight(650).
			FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
	})
}

func (d *viewState) renderAuditBackgroundProcess(c *ui.Context, k desktopkit.Kit, pal auditPalette, p engine.AuditBackgroundPerfProcess) {
	ui.Column(c).Padding(10, 12).Gap(4).Radius(8).Background(pal.insetBg).Children(func() {
		name := d.backgroundProcessName(p)
		if p.Activations > 0 {
			name = fmt.Sprintf(d.tr("%s · 活跃 %d 次"), name, p.Activations)
		}
		ui.Text(c.Key("name"), name).FontSize(12).FontWeight(600).TextColor(k.Color("text-primary"))
		ui.Text(c.Key("cpu"), fmt.Sprintf(d.tr("%d 个样本 · 平均 CPU %.1f%% · 峰值 CPU %.1f%%"), p.SampleCount, p.AvgCPUPercent, p.PeakCPUPercent)).
			FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-secondary"))
		if p.MemorySupported {
			ui.Text(c.Key("memory"), fmt.Sprintf(d.tr("平均内存 %.1f MB · 峰值内存 %.1f MB"), bytesToMB(p.AvgMemoryBytes), bytesToMB(p.PeakMemoryBytes))).
				FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-secondary"))
		}
	})
}

func (d *viewState) renderPerfKPICPUCard(c *ui.Context, k desktopkit.Kit, pal auditPalette, data engine.AuditPluginPerfResult, historical bool) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(14, 16).Gap(6).Children(func() {
		ui.Row(c.Key("hdr")).AlignItems(ui.Center).Gap(6).Children(func() {
			label := d.tr("总 CPU 占用")
			if historical {
				label = d.tr("当前 CPU 占用")
			}
			ui.Text(c.Key("lbl"), label).FontSize(11.5).TextColor(k.Color("text-secondary")).Grow(1).SingleLine()
			pillText := d.tr("正常")
			pillBg := k.Color("status-lime-background")
			pillFg := k.Color("status-lime-text")
			if data.TotalCPUPercent >= 25.0 {
				pillText = d.tr("偏高")
				pillBg = k.Color("status-orange-background")
				pillFg = k.Color("status-orange-text")
			}
			ui.Row(c.Key("pill")).Padding(2, 7).Radius(999).Background(pillBg).Children(func() {
				ui.Text(c.Key("t"), pillText).FontSize(10.5).FontWeight(600).TextColor(pillFg).SingleLine()
			})
		})
		ui.Row(c.Key("val-row")).AlignItems(ui.End).Gap(6).Children(func() {
			ui.Column(c.Key("nums")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c.Key("v"), fmt.Sprintf("%.1f%%", data.TotalCPUPercent)).
					FontSize(22).FontWeight(700).FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
				ui.Text(c.Key("sub"), fmt.Sprintf(d.tr("窗口峰值 %.1f%%"), data.PeakCPUPercent)).
					FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			renderPerfSparkline(c.Key("spark"), data.TotalCPUSeries, data.TimestampsMs, data.ChartGaps, data.ChartResolutionMs > 0, perfHexColor(0x2B7FFF), 68, 28, true, pal.sep)
		})
	})
}

func (d *viewState) renderPerfKPIMemCard(c *ui.Context, k desktopkit.Kit, pal auditPalette, data engine.AuditPluginPerfResult, historical bool) {
	hasMemory := false
	for _, p := range data.Plugins {
		if !p.Running || (p.Runtime != "core" && p.Runtime != "proc") {
			continue
		}
		hasMemory = true
		if p.CurrentMemoryBytes == 0 {
			hasMemory = false
			break
		}
	}
	value, unit, peak := "—", "", d.tr("暂无数据")
	if hasMemory {
		value = fmt.Sprintf("%.1f", bytesToMB(data.TotalMemoryBytes))
		unit = "MB"
		peak = fmt.Sprintf(d.tr("窗口峰值 %.1f MB"), bytesToMB(data.PeakMemoryBytes))
	}
	ui.Column(c).Grow(1).MinWidth(0).Padding(14, 16).Gap(6).Children(func() {
		ui.Row(c.Key("hdr")).AlignItems(ui.Center).Gap(6).Children(func() {
			label := d.tr("总内存占用")
			if historical {
				label = d.tr("当前内存占用")
			}
			ui.Text(c.Key("lbl"), label).FontSize(11.5).TextColor(k.Color("text-secondary")).Grow(1).SingleLine()
			ui.Text(c.Key("meta"), d.perfMemoryBasisLabel()).FontSize(11).TextColor(k.Color("text-tertiary")).SingleLine()
		})
		ui.Row(c.Key("val-row")).AlignItems(ui.End).Gap(6).Children(func() {
			ui.Column(c.Key("nums")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c.Key("vrow")).AlignItems(ui.Baseline).Gap(4).Children(func() {
					ui.Text(c.Key("v"), value).
						FontSize(22).FontWeight(700).FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
					ui.Text(c.Key("u"), unit).
						FontSize(12.5).FontWeight(500).TextColor(k.Color("text-secondary")).SingleLine()
				})
				ui.Text(c.Key("sub"), peak).
					FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			renderPerfSparkline(c.Key("spark"), bytesSeriesToMB(data.TotalMemorySeries), data.TimestampsMs, perfMemoryChartGaps(data), data.ChartResolutionMs > 0, perfHexColor(0x9810FA), 68, 28, true, pal.sep)
		})
	})
}

func (d *viewState) renderPerfKPITopCPUCard(c *ui.Context, k desktopkit.Kit, topCPU *engine.AuditPluginPerfSeries, metas map[string]perfSeriesMeta, historical bool) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(14, 16).Gap(6).Children(func() {
		ui.Row(c.Key("hdr")).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c.Key("lbl"), d.tr("CPU 消耗最高")).FontSize(11.5).TextColor(k.Color("text-secondary")).Grow(1).SingleLine()
			ui.Text(c.Key("meta"), "Top 1").FontSize(11).TextColor(k.Color("text-tertiary")).SingleLine()
		})
		ui.Row(c.Key("val-row")).AlignItems(ui.End).Gap(8).Children(func() {
			name := "—"
			sub := d.tr("暂无数据")
			var meta *perfSeriesMeta
			if topCPU != nil {
				m := metas[topCPU.ID]
				meta = &m
				name = m.name
				sub = fmt.Sprintf(d.tr("%.2f%%（占全部 %d%%）"), topCPU.CurrentCPUPercent, topCPU.CPUSharePercent)
				if historical {
					sub = fmt.Sprintf(d.tr("平均 CPU %.2f%% · 峰值 CPU %.2f%%"), topCPU.AvgCPUPercent, topCPU.PeakCPUPercent)
				}
			}
			ui.Column(c.Key("nums")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c.Key("v"), name).FontSize(16).FontWeight(700).TextColor(k.Color("text-primary")).SingleLine()
				ui.Text(c.Key("sub"), sub).FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			if meta != nil {
				renderPerfPluginTile(c.Key("tile"), *meta, 28)
			}
		})
	})
}

func (d *viewState) renderPerfKPITopMemCard(c *ui.Context, k desktopkit.Kit, topMem *engine.AuditPluginPerfSeries, metas map[string]perfSeriesMeta, historical bool) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(14, 16).Gap(6).Children(func() {
		ui.Row(c.Key("hdr")).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c.Key("lbl"), d.tr("内存占用最高")).FontSize(11.5).TextColor(k.Color("text-secondary")).Grow(1).SingleLine()
			ui.Text(c.Key("meta"), "Top 1").FontSize(11).TextColor(k.Color("text-tertiary")).SingleLine()
		})
		ui.Row(c.Key("val-row")).AlignItems(ui.End).Gap(8).Children(func() {
			name := d.tr("均为共享宿主")
			sub := d.tr("无独立内存进程")
			var meta *perfSeriesMeta
			if topMem != nil {
				m := metas[topMem.ID]
				meta = &m
				name = m.name
				sub = fmt.Sprintf(d.tr("%.1f MB（峰值 %.1f MB）"), bytesToMB(topMem.CurrentMemoryBytes), bytesToMB(topMem.PeakMemoryBytes))
				if historical {
					sub = fmt.Sprintf(d.tr("平均内存 %.1f MB · 峰值内存 %.1f MB"), bytesToMB(topMem.AvgMemoryBytes), bytesToMB(topMem.PeakMemoryBytes))
				}
			}
			ui.Column(c.Key("nums")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c.Key("v"), name).FontSize(16).FontWeight(700).TextColor(k.Color("text-primary")).SingleLine()
				ui.Text(c.Key("sub"), sub).FontSize(11).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			if meta != nil {
				renderPerfPluginTile(c.Key("tile"), *meta, 28)
			}
		})
	})
}

type perfChartSeries struct {
	id     string
	name   string
	color  ui.Color
	values []float64
}

func (d *viewState) renderAuditPerfTrendRow(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	data engine.AuditPluginPerfResult,
	metas map[string]perfSeriesMeta,
	bodyW float32,
) {
	byCPU := slices.Clone(data.Plugins)
	slices.SortFunc(byCPU, func(a, b engine.AuditPluginPerfSeries) int {
		if a.AvgCPUPercent != b.AvgCPUPercent {
			if a.AvgCPUPercent > b.AvgCPUPercent {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(byCPU) > 5 {
		byCPU = byCPU[:5]
	}
	cpuSeries := make([]perfChartSeries, 0, len(byCPU))
	for _, p := range byCPU {
		m := metas[p.ID]
		cpuSeries = append(cpuSeries, perfChartSeries{id: p.ID, name: m.name, color: m.color, values: p.CPUSeries})
	}

	var memSeries []perfChartSeries
	for _, p := range data.Plugins {
		if !p.MemorySupported {
			continue
		}
		m := metas[p.ID]
		memSeries = append(memSeries, perfChartSeries{id: p.ID, name: m.name, color: m.color, values: bytesSeriesToMB(p.MemorySeries)})
	}

	renderCPUCard := func(cc *ui.Context) {
		d.renderAuditPerfChartCard(cc, k, pal,
			d.tr("CPU 占用趋势 (%)"), d.tr("点击图例聚焦单插件"), "%",
			cpuSeries, data.TimestampsMs, data.ChartGaps, d.auditPerfWindow(), data.ChartResolutionMs,
			d.tr("暂无 CPU 采样点"), d.tr("时间轴存在未采集的数据空档。"))
	}
	renderMemCard := func(cc *ui.Context) {
		d.renderAuditPerfChartCard(cc, k, pal,
			d.tr("内存占用趋势 (MB)"), d.tr("核心进程与独立插件内存")+" · "+d.perfMemoryBasisLabel(), " MB",
			memSeries, data.TimestampsMs, perfMemoryChartGaps(data), d.auditPerfWindow(), data.ChartResolutionMs,
			d.tr("当前筛选下没有可用内存样本"), d.tr("内存口径不同或未采样，图表中断。"))
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column(c).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
			ui.Column(c.Key("cpu-wrap")).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
				renderCPUCard(c.Key("cpu"))
			})
			renderMemCard(c.Key("mem"))
		})
		return
	}
	ui.Row(c).AlignItems(ui.Stretch).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
		renderCPUCard(c.Key("cpu"))
		ui.Box(c.Key("div")).Width(1).Shrink(0).Background(pal.sep)
		renderMemCard(c.Key("mem"))
	})
}

func (d *viewState) renderAuditPerfChartCard(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	title, meta, unit string,
	series []perfChartSeries,
	timestampsMs []int64,
	gaps []bool,
	window string,
	resolutionMs int64,
	emptyHint, gapHint string,
) {
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.Row(c.Key("hdr")).Padding(14, 18, 8, 18).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c.Key("t"), title).FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1).SingleLine()
			ui.Text(c.Key("m"), meta).FontSize(11).TextColor(k.Color("text-tertiary")).SingleLine()
		})
		d.renderPerfLegendRow(c.Key("legend"), k, pal, series, emptyHint)
		if resolutionMs > 0 {
			ui.Text(c.Key("resolution"), fmt.Sprintf(d.tr("图表按约 %d 秒聚合。缩小时间范围可查看原始采样。"), max(resolutionMs/1000, 1))).
				Padding(0, 18, 6, 18).FontSize(10.5).TextColor(k.Color("text-tertiary"))
		}
		if slices.Contains(gaps, true) {
			ui.Text(c.Key("gaps"), gapHint).
				Padding(0, 18, 6, 18).FontSize(10.5).TextColor(k.Color("text-tertiary"))
		}
		d.renderAuditPerfMultiChart(c.Key("chart"), k, pal, series, timestampsMs, gaps, window, unit, resolutionMs > 0)
	})
}

func (d *viewState) renderPerfLegendRow(c *ui.Context, k desktopkit.Kit, pal auditPalette, series []perfChartSeries, emptyHint string) {
	ui.Row(c).Padding(0, 18, 10, 18).Gap(6).Wrap().Children(func() {
		if len(series) == 0 {
			ui.Text(c.Key("none"), emptyHint).FontSize(11).TextColor(k.Color("text-tertiary"))
			return
		}
		for _, s := range series {
			d.renderPerfLegendChip(c.Key("lg-"+s.id), k, pal, s)
		}
	})
}

func (d *viewState) renderPerfLegendChip(c *ui.Context, k desktopkit.Kit, pal auditPalette, s perfChartSeries) {
	focused := d.audit.perf.focusedSeries == s.id
	dimmed := d.audit.perf.focusedSeries != "" && !focused
	chip := ui.Row(c).Padding(3, 8).Gap(5).Radius(999).AlignItems(ui.Center).
		Role(ui.RoleButton).Label(fmt.Sprintf(d.tr("聚焦 %s"), s.name))
	if focused {
		chip.Background(pal.rowSelected).Border(1, k.Color("accent-500"))
	} else {
		chip.Background(pal.insetBg).Border(1, pal.sep)
	}
	if dimmed {
		chip.Opacity(0.42)
	}
	chip.Children(func() {
		ui.Box(c.Key("dot")).Size(7, 7).Radius(999).Background(s.color).Shrink(0)
		txtColor := k.Color("text-secondary")
		if focused {
			txtColor = k.Color("text-primary")
		}
		ui.Text(c.Key("n"), s.name).FontSize(11).TextColor(txtColor).SingleLine()
	})
	if chip.Clicked() {
		if focused {
			d.audit.perf.focusedSeries = ""
		} else {
			d.audit.perf.focusedSeries = s.id
		}
	}
}

const (
	perfChartH    float32 = 170
	perfChartPadL float32 = 38
	perfChartPadR float32 = 12
	perfChartPadT float32 = 10
	perfChartPadB float32 = 22
)

type perfTimeAxis struct {
	timestampsMs []int64
	ordered      bool
	span         float64
}

func newPerfTimeAxis(timestampsMs []int64) perfTimeAxis {
	axis := perfTimeAxis{timestampsMs: timestampsMs, ordered: true}
	for i := 1; i < len(timestampsMs); i++ {
		if timestampsMs[i] < timestampsMs[i-1] {
			axis.ordered = false
			break
		}
	}
	if len(timestampsMs) > 1 {
		axis.span = float64(timestampsMs[len(timestampsMs)-1]) - float64(timestampsMs[0])
	}
	return axis
}

func perfTimeFraction(axis perfTimeAxis, index int) float32 {
	if index < 0 || index >= len(axis.timestampsMs) || len(axis.timestampsMs) < 2 {
		return 0
	}
	if !axis.ordered || axis.span <= 0 {
		return float32(index) / float32(len(axis.timestampsMs)-1)
	}
	elapsed := float64(axis.timestampsMs[index]) - float64(axis.timestampsMs[0])
	return min(max(float32(elapsed/axis.span), 0), 1)
}

func perfChartHoverBucket(wrap ui.Element, axis perfTimeAxis) (int, float32) {
	if len(axis.timestampsMs) == 0 {
		return -1, 0
	}
	px, _, ok := wrap.PointerPosition()
	if !ok {
		return -1, 0
	}
	b := wrap.Bounds()
	cw := b.W - perfChartPadL - perfChartPadR
	if cw <= 10 {
		return -1, 0
	}
	localX := px
	ratio := min(max((localX-perfChartPadL)/cw, 0), 1)
	if len(axis.timestampsMs) == 1 {
		return 0, localX
	}
	if !axis.ordered || axis.span <= 0 {
		index := int(float64(ratio) * float64(len(axis.timestampsMs)-1))
		return min(index, len(axis.timestampsMs)-1), localX
	}
	elapsed := float64(ratio) * axis.span
	index := sort.Search(len(axis.timestampsMs), func(i int) bool {
		return float64(axis.timestampsMs[i])-float64(axis.timestampsMs[0]) > elapsed
	})
	return max(index-1, 0), localX
}

func perfChartMaxVal(series []perfChartSeries) float64 {
	maxVal := 1.0
	for _, s := range series {
		for _, v := range s.values {
			if v > maxVal {
				maxVal = v
			}
		}
	}
	return maxVal * 1.15
}

func (d *viewState) renderAuditPerfMultiChart(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	series []perfChartSeries,
	timestampsMs []int64,
	gaps []bool,
	window, unit string,
	aggregated bool,
) {
	wrap := ui.Box(c).Height(perfChartH).Margin(0, 18, 14, 18)
	axis := newPerfTimeAxis(timestampsMs)

	hoverIdx := -1
	var hoverX float32
	if len(series) > 0 {
		hoverIdx, hoverX = perfChartHoverBucket(wrap, axis)
	}

	gridCol := k.Color("text-primary").Alpha(0.06)
	if k.Dark {
		gridCol = k.Color("text-primary").Alpha(0.08)
	}
	axisCol := k.Color("text-tertiary")
	crossCol := k.Color("accent-500")
	focusedID := d.audit.perf.focusedSeries
	maxVal := perfChartMaxVal(series)

	wrap.Draw(func(p *ui.Painter, r ui.Rect) {
		paintPerfMultiChart(p, r, series, axis, gaps, window, unit, maxVal, focusedID, hoverIdx, aggregated, gridCol, axisCol, crossCol)
	})

	if hoverIdx >= 0 && hoverIdx < len(timestampsMs) {
		d.renderPerfChartTooltip(c, wrap, k, pal, series, timestampsMs[hoverIdx], window, unit, hoverIdx, hoverX, hoverIdx < len(gaps) && gaps[hoverIdx])
	}
}

func paintPerfMultiChart(
	p *ui.Painter,
	r ui.Rect,
	series []perfChartSeries,
	axis perfTimeAxis,
	gaps []bool,
	window, unit string,
	maxVal float64,
	focusedID string,
	hoverIdx int,
	aggregated bool,
	gridCol, axisCol, crossCol ui.Color,
) {
	cw := r.W - perfChartPadL - perfChartPadR
	ch := r.H - perfChartPadT - perfChartPadB
	if cw <= 10 || ch <= 10 {
		return
	}

	paintPerfAxes(p, r, cw, ch, axis, window, unit, maxVal, gridCol, axisCol)
	for _, s := range series {
		paintPerfSeries(p, r, cw, ch, s, axis, gaps, maxVal, focusedID, len(series) == 1, aggregated)
	}
	if hoverIdx >= 0 && hoverIdx < len(axis.timestampsMs) {
		paintPerfCrosshair(p, r, cw, ch, series, axis, gaps, hoverIdx, maxVal, focusedID, crossCol)
	}
}

func paintPerfAxes(p *ui.Painter, r ui.Rect, cw, ch float32, axis perfTimeAxis, window, unit string, maxVal float64, gridCol, axisCol ui.Color) {
	for i := range 4 {
		y := r.Y + perfChartPadT + (ch/3.0)*float32(i)
		p.Line(r.X+perfChartPadL, y, r.X+r.W-perfChartPadR, y, 1, gridCol)
		val := maxVal * (1.0 - float64(i)/3.0)
		lbl := fmt.Sprintf("%.1f", val)
		if unit != "%" {
			lbl = fmt.Sprintf("%.0f", math.Round(val))
		}
		p.Text(r.X+2, y-6, lbl, 10, axisCol)
	}

	timestampsMs := axis.timestampsMs
	n := len(timestampsMs)
	if n == 0 {
		return
	}
	tickCount := 1
	if n >= 4 {
		tickCount = 4
	} else if n > 1 {
		tickCount = 2
	}
	if axis.ordered && axis.span <= 0 {
		tickCount = 1
	}
	for tick := range tickCount {
		frac := float32(0)
		if tickCount > 1 {
			frac = float32(tick) / float32(tickCount-1)
		}
		var tickTime int64
		if axis.ordered && axis.span > 0 {
			tickTime = int64(float64(timestampsMs[0]) + axis.span*float64(frac))
		} else {
			index := int(math.Round(float64(frac) * float64(n-1)))
			frac = perfTimeFraction(axis, index)
			tickTime = timestampsMs[index]
		}
		x := r.X + perfChartPadL + frac*cw
		lbl := formatPerfTimeLabel(tickTime, window)
		tx := x - 14
		switch tick {
		case 0:
			tx = x
		case tickCount - 1:
			tx = x - 30
		}
		p.Text(tx, r.Y+r.H-14, lbl, 10, axisCol)
	}
}

func paintPerfSeries(p *ui.Painter, r ui.Rect, cw, ch float32, s perfChartSeries, axis perfTimeAxis, gaps []bool, maxVal float64, focusedID string, singleSeries, aggregated bool) {
	n := min(len(s.values), len(axis.timestampsMs))
	if n == 0 {
		return
	}
	lineCol := s.color
	strokeW := float32(1.7)
	if focusedID != "" && focusedID != s.id {
		lineCol = s.color.Alpha(0.18)
	} else if focusedID == s.id {
		strokeW = 2.4
	}
	if aggregated {
		baseline := r.Y + perfChartPadT + ch
		for i := range n {
			if s.values[i] <= 0 || i < len(gaps) && gaps[i] {
				continue
			}
			x := r.X + perfChartPadL + perfTimeFraction(axis, i)*cw
			y := baseline - float32(s.values[i]/maxVal)*ch
			p.Line(x, baseline, x, y, strokeW, lineCol)
		}
		return
	}

	firstX := r.X + perfChartPadL
	firstY := r.Y + perfChartPadT + ch - float32(s.values[0]/maxVal)*ch
	if n == 1 {
		if len(gaps) > 0 && gaps[0] {
			return
		}
		var dot ui.Path
		dot.Circle(firstX, firstY, 3)
		p.FillPath(&dot, lineCol)
		return
	}

	var linePath ui.Path
	linePath.Join(ui.RoundJoin).Cap(ui.RoundCap)
	lastX, lastY := firstX, firstY
	started := false
	for i := range n {
		if i < len(gaps) && gaps[i] {
			started = false
			continue
		}
		x := r.X + perfChartPadL + perfTimeFraction(axis, i)*cw
		y := r.Y + perfChartPadT + ch - float32(s.values[i]/maxVal)*ch
		if !started {
			linePath.MoveTo(x, y)
			lastX, lastY = x, y
			started = true
			continue
		}
		linePath.LineTo(x, lastY)
		linePath.LineTo(x, y)
		lastX, lastY = x, y
	}

	if !slices.Contains(gaps, true) && (focusedID == s.id || singleSeries) {
		var areaPath ui.Path
		areaPath.MoveTo(firstX, firstY)
		previousY := firstY
		for i := 1; i < n; i++ {
			x := r.X + perfChartPadL + perfTimeFraction(axis, i)*cw
			y := r.Y + perfChartPadT + ch - float32(s.values[i]/maxVal)*ch
			areaPath.LineTo(x, previousY)
			areaPath.LineTo(x, y)
			previousY = y
		}
		areaPath.LineTo(lastX, r.Y+perfChartPadT+ch)
		areaPath.LineTo(firstX, r.Y+perfChartPadT+ch)
		areaPath.Close()
		p.FillPathGradient(&areaPath, ui.LinearGradient{
			Angle: 180,
			From:  s.color.Alpha(0.22),
			To:    s.color.Alpha(0.02),
		})
	}
	p.StrokePath(&linePath, strokeW, lineCol)
}

func paintPerfCrosshair(p *ui.Painter, r ui.Rect, cw, ch float32, series []perfChartSeries, axis perfTimeAxis, gaps []bool, hoverIdx int, maxVal float64, focusedID string, crossCol ui.Color) {
	cx := r.X + perfChartPadL + perfTimeFraction(axis, hoverIdx)*cw
	var chPath ui.Path
	chPath.Dash(0, 3, 3)
	chPath.MoveTo(cx, r.Y+perfChartPadT)
	chPath.LineTo(cx, r.Y+perfChartPadT+ch)
	p.StrokePath(&chPath, 1, crossCol)
	if hoverIdx < len(gaps) && gaps[hoverIdx] {
		return
	}

	for _, s := range series {
		if hoverIdx >= len(s.values) || (focusedID != "" && focusedID != s.id) {
			continue
		}
		cy := r.Y + perfChartPadT + ch - float32(s.values[hoverIdx]/maxVal)*ch
		var dot ui.Path
		dot.Circle(cx, cy, 3)
		p.FillPath(&dot, s.color)
	}
}

func (d *viewState) renderPerfChartTooltip(
	c *ui.Context,
	wrap ui.Element,
	k desktopkit.Kit,
	pal auditPalette,
	series []perfChartSeries,
	tsMs int64,
	window, unit string,
	hoverIdx int,
	hoverX float32,
	gap bool,
) {
	type tipRow struct {
		name  string
		color ui.Color
		val   float64
	}
	rows := make([]tipRow, 0, len(series))
	for _, s := range series {
		if hoverIdx < len(s.values) {
			rows = append(rows, tipRow{name: s.name, color: s.color, val: s.values[hoverIdx]})
		}
	}
	slices.SortFunc(rows, func(a, b tipRow) int {
		if a.val != b.val {
			if a.val > b.val {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})

	wrap.Children(func() {
		b := wrap.Bounds()
		const tipW float32 = 168
		tipLeft := hoverX + 12
		if tipLeft+tipW > b.W-6 {
			tipLeft = hoverX - tipW - 12
		}
		tipLeft = max(tipLeft, 6)
		ui.Column(c.Key("tip")).Absolute().Left(tipLeft).Top(8).Width(tipW).
			Padding(7, 9).Gap(4).Radius(9).
			Background(pal.cardBg).Border(1, k.Color("border-button-hover")).
			Shadow(0, 6, 18, 0, k.Color("shadow-dropdown-0")).Children(func() {
			ui.Row(c.Key("th")).AlignItems(ui.Center).Gap(6).Padding(0, 0, 4, 0).
				InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
				ui.Text(c.Key("tm"), fmt.Sprintf(d.tr("时间 %s"), formatPerfTimeLabel(tsMs, window))).
					FontSize(10.5).FontWeight(600).FontFeatures("tnum").TextColor(k.Color("text-primary")).Grow(1).SingleLine()
			})
			if gap {
				ui.Text(c.Key("gap"), d.tr("数据空档")).FontSize(11).TextColor(k.Color("text-secondary"))
				return
			}
			for i, row := range rows {
				valText := fmt.Sprintf("%.2f%%", row.val)
				if unit != "%" {
					valText = fmt.Sprintf("%.1f MB", row.val)
				}
				ui.Row(c.Key(fmt.Sprintf("tr-%d", i))).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c.Key("d")).Size(6, 6).Radius(999).Background(row.color).Shrink(0)
					ui.Text(c.Key("n"), row.name).FontSize(10.5).TextColor(k.Color("text-secondary")).Grow(1).MinWidth(0).SingleLine()
					ui.Text(c.Key("v"), valText).FontSize(10.5).FontWeight(600).FontFeatures("tnum").TextColor(k.Color("text-primary")).Shrink(0).SingleLine()
				})
			}
		})
	})
}

func sortPerfPlugins(plugins []engine.AuditPluginPerfSeries, sortCol string, asc bool) []engine.AuditPluginPerfSeries {
	sorted := slices.Clone(plugins)
	metricVal := func(p engine.AuditPluginPerfSeries) float64 {
		switch sortCol {
		case "cpuPeak":
			return p.PeakCPUPercent
		case "mem":
			if !p.MemorySupported {
				return -1
			}
			return float64(p.CurrentMemoryBytes)
		case "memPeak":
			if !p.MemorySupported {
				return -1
			}
			return float64(p.PeakMemoryBytes)
		default:
			return p.CurrentCPUPercent
		}
	}
	slices.SortFunc(sorted, func(a, b engine.AuditPluginPerfSeries) int {
		va, vb := metricVal(a), metricVal(b)
		if va != vb {
			if asc {
				if va < vb {
					return -1
				}
				return 1
			}
			if va > vb {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return sorted
}

func (d *viewState) renderAuditPerfTable(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	data engine.AuditPluginPerfResult,
	metas map[string]perfSeriesMeta,
) {
	sortCol := d.auditPerfSortCol()
	asc := d.audit.perf.sortAsc
	sorted := sortPerfPlugins(data.Plugins, sortCol, asc)

	maxCPU := 1.0
	var maxMem uint64 = 1
	for _, p := range sorted {
		maxCPU = max(maxCPU, p.CurrentCPUPercent)
		if p.MemorySupported {
			maxMem = max(maxMem, p.CurrentMemoryBytes)
		}
	}

	ui.Column(c).Children(func() {
		ui.Row(c.Key("hdr")).Padding(14, 18, 10, 18).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c.Key("t"), d.tr("进程与插件资源消耗排行")).FontSize(12.5).FontWeight(600).TextColor(k.Color("text-primary")).Grow(1).SingleLine()
			ui.Text(c.Key("m"), d.tr("点击列头切换排序")).FontSize(11).TextColor(k.Color("text-tertiary")).SingleLine()
		})

		d.renderAuditPerfTableHeader(c.Key("thead"), k, pal, sortCol, asc)

		if len(sorted) == 0 {
			ui.Row(c.Key("no-rows")).Padding(28, 18).Justify(ui.Center).Children(func() {
				ui.Text(c.Key("t"), d.tr("当前筛选条件下没有匹配的插件")).FontSize(12).TextColor(k.Color("text-tertiary"))
			})
			return
		}

		for _, p := range sorted {
			d.renderAuditPerfTableRow(c.Key("row-"+p.ID), k, pal, p, metas[p.ID], data.TimestampsMs, data.ChartGaps, data.ChartResolutionMs > 0, maxCPU, maxMem, true)
		}
	})
}

func (d *viewState) renderAuditPerfTableHeader(c *ui.Context, k desktopkit.Kit, pal auditPalette, sortCol string, asc bool) {
	ui.Row(c).Padding(9, 18).Gap(10).AlignItems(ui.Center).Background(pal.cardSubtleBg).
		InsetShadow(0, 1, 0, 0, pal.sep).InsetShadow(0, -1, 0, 0, pal.sep).Children(func() {
		ui.Text(c.Key("h-plug"), d.tr("进程 / 插件")).FontSize(11).FontWeight(600).TextColor(k.Color("text-tertiary")).Grow(1).MinWidth(140).SingleLine()
		ui.Text(c.Key("h-rt"), d.tr("运行类型")).FontSize(11).FontWeight(600).TextColor(k.Color("text-tertiary")).Width(76).Shrink(0).SingleLine()
		d.renderPerfSortHeader(c.Key("h-cpu"), k, "cpu", d.tr("当前 CPU"), 128, sortCol, asc)
		d.renderPerfSortHeader(c.Key("h-cpup"), k, "cpuPeak", d.tr("峰值 CPU"), 74, sortCol, asc)
		d.renderPerfSortHeader(c.Key("h-mem"), k, "mem", d.tr("当前内存"), 138, sortCol, asc)
		d.renderPerfSortHeader(c.Key("h-memp"), k, "memPeak", d.tr("峰值内存"), 78, sortCol, asc)
		ui.Text(c.Key("h-spark"), d.tr("CPU 走势")).FontSize(11).FontWeight(600).TextColor(k.Color("text-tertiary")).Width(80).Shrink(0).SingleLine()
	})
}

func (d *viewState) renderPerfSortHeader(c *ui.Context, k desktopkit.Kit, col, label string, w float32, sortCol string, asc bool) {
	active := sortCol == col
	txt := label
	if active {
		if asc {
			txt += " ↑"
		} else {
			txt += " ↓"
		}
	}
	btn := ui.Row(c).Width(w).Shrink(0).AlignItems(ui.Center).Role(ui.RoleButton).Label(label)
	colFg := k.Color("text-tertiary")
	if active {
		colFg = k.Color("accent-600")
		if k.Dark {
			colFg = k.Color("accent-400")
		}
	} else if btn.Hovered() {
		colFg = k.Color("text-primary")
	}
	btn.Children(func() {
		ui.Text(c.Key("t"), txt).FontSize(11).FontWeight(600).TextColor(colFg).SingleLine()
	})
	if btn.Clicked() {
		if active {
			d.audit.perf.sortAsc = !d.audit.perf.sortAsc
		} else {
			d.audit.perf.sortCol = col
			d.audit.perf.sortAsc = false
		}
	}
}

func (d *viewState) renderAuditPerfTableRow(
	c *ui.Context,
	k desktopkit.Kit,
	pal auditPalette,
	p engine.AuditPluginPerfSeries,
	m perfSeriesMeta,
	timestampsMs []int64,
	gaps []bool,
	aggregated bool,
	maxCPU float64,
	maxMem uint64,
	hasBorder bool,
) {
	row := ui.Row(c).Padding(10, 18).Gap(10).AlignItems(ui.Center)
	if hasBorder {
		row.InsetShadow(0, -1, 0, 0, pal.sep)
	}
	if row.Hovered() {
		row.Background(pal.rowHoverBg)
	}
	row.Children(func() {
		ui.Row(c.Key("id")).Grow(1).MinWidth(140).Gap(9).AlignItems(ui.Center).Children(func() {
			renderPerfPluginTile(c.Key("tile"), m, 26)
			ui.Column(c.Key("txt")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c.Key("n"), m.name).FontSize(12).FontWeight(600).TextColor(k.Color("text-primary")).SingleLine()
				sub := p.ID
				if !p.Running && (p.Runtime == "core" || p.Runtime == "proc") {
					sub = fmt.Sprintf("%s · %s", p.ID, d.tr("已退出"))
				} else if p.PID > 0 {
					sub = fmt.Sprintf("%s · PID %d", p.ID, p.PID)
				}
				ui.Text(c.Key("s"), sub).FontSize(10.5).FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
		})

		ui.Row(c.Key("rt")).Width(76).Shrink(0).AlignItems(ui.Center).Children(func() {
			d.renderPerfRuntimePill(c.Key("pill"), k, pal, p.Runtime)
		})

		ui.Row(c.Key("cpu")).Width(128).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			ratio := float32(p.CurrentCPUPercent / maxCPU)
			if ratio < 0.05 && p.CurrentCPUPercent > 0 {
				ratio = 0.05
			}
			renderPerfMiniBar(c.Key("bar"), pal.insetBg, perfHexColor(0x2B7FFF), ratio, 62)
			ui.Text(c.Key("v"), fmt.Sprintf("%.2f%%", p.CurrentCPUPercent)).
				FontSize(12).FontWeight(600).FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
		})

		ui.Text(c.Key("cpup"), fmt.Sprintf("%.1f%%", p.PeakCPUPercent)).
			Width(74).Shrink(0).FontSize(12).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()

		ui.Row(c.Key("mem")).Width(138).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			if p.MemorySupported && (!p.Running || p.CurrentMemoryBytes > 0) {
				ratio := float32(float64(p.CurrentMemoryBytes) / float64(maxMem))
				if ratio < 0.06 && p.CurrentMemoryBytes > 0 {
					ratio = 0.06
				}
				renderPerfMiniBar(c.Key("bar"), pal.insetBg, perfHexColor(0x9810FA), ratio, 62)
				ui.Text(c.Key("v"), fmt.Sprintf("%.1f MB", bytesToMB(p.CurrentMemoryBytes))).
					FontSize(12).FontWeight(600).FontFeatures("tnum").TextColor(k.Color("text-primary")).SingleLine()
			} else {
				label := d.tr("共享宿主进程")
				if p.Runtime == "core" || p.Runtime == "proc" {
					label = d.tr("暂无数据")
				}
				ui.Text(c.Key("shared"), label).
					FontSize(11.5).TextColor(k.Color("text-tertiary")).SingleLine()
			}
		})

		peakMemTxt := "—"
		if p.MemorySupported {
			peakMemTxt = fmt.Sprintf("%.1f MB", bytesToMB(p.PeakMemoryBytes))
		}
		ui.Text(c.Key("memp"), peakMemTxt).
			Width(78).Shrink(0).FontSize(12).FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine()

		ui.Row(c.Key("sp-wrap")).Width(80).Shrink(0).AlignItems(ui.Center).Children(func() {
			renderPerfSparkline(c.Key("sp"), p.CPUSeries, timestampsMs, gaps, aggregated, m.color, 76, 22, false, pal.sep)
		})
	})
}

func renderPerfPluginTile(c *ui.Context, m perfSeriesMeta, size float32) {
	ui.Row(c).Size(size, size).Radius(7).Center().Shrink(0).Background(m.tileBg).Children(func() {
		fs := float32(11.5)
		if len([]rune(m.short)) >= 3 {
			fs = 9.5
		}
		ui.Text(c.Key("t"), m.short).FontSize(fs).FontWeight(700).TextColor(m.tileFg).SingleLine()
	})
}

func (d *viewState) renderPerfRuntimePill(c *ui.Context, k desktopkit.Kit, pal auditPalette, runtime string) {
	label := d.tr("内置")
	bg := pal.insetBg
	fg := k.Color("text-secondary")
	switch runtime {
	case "core":
		label = d.tr("核心进程")
		bg = k.Color("status-cyan-background")
		fg = k.Color("status-cyan-text")
	case "proc":
		label = d.tr("独立进程")
		bg = k.Color("status-blue-background")
		fg = k.Color("status-blue-text")
	case "lua":
		label = d.tr("Lua 沙盒")
		bg = k.Color("status-purple-background")
		fg = k.Color("status-purple-text")
	}
	ui.Row(c).Padding(2, 7).Radius(999).Background(bg).Children(func() {
		ui.Text(c.Key("t"), label).FontSize(10.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

func renderPerfMiniBar(c *ui.Context, trackBg, fillCol ui.Color, ratio, width float32) {
	ratio = min(max(ratio, 0), 1)
	ui.Row(c).Width(width).Height(5).Radius(999).Background(trackBg).Clip().Shrink(0).Children(func() {
		if ratio > 0 {
			ui.Box(c.Key("f")).Grow(ratio).Height(5).Radius(999).Background(fillCol)
		}
		if ratio < 1 {
			ui.Box(c.Key("r")).Grow(1 - ratio).Height(5)
		}
	})
}

func renderPerfSparkline(c *ui.Context, values []float64, timestampsMs []int64, gaps []bool, aggregated bool, col ui.Color, w, h float32, fill bool, emptyCol ui.Color) {
	box := ui.Box(c).Size(w, h).Shrink(0)
	axis := newPerfTimeAxis(timestampsMs)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		n := min(len(values), len(timestampsMs))
		if n < 2 {
			y := r.Y + r.H/2
			var dash ui.Path
			dash.Dash(0, 3, 3)
			dash.MoveTo(r.X+2, y)
			dash.LineTo(r.X+r.W-2, y)
			p.StrokePath(&dash, 1.2, emptyCol)
			return
		}
		maxV := 0.1
		for _, v := range values[:n] {
			maxV = max(maxV, v)
		}
		maxV *= 1.12
		if aggregated {
			baseline := r.Y + r.H - 3
			for i := range n {
				if values[i] <= 0 || i < len(gaps) && gaps[i] {
					continue
				}
				x := r.X + 2 + perfTimeFraction(axis, i)*(r.W-4)
				y := baseline - float32(values[i]/maxV)*(r.H-6)
				p.Line(x, baseline, x, y, 1.6, col)
			}
			return
		}
		firstX := r.X + 2
		firstY := r.Y + r.H - 3 - float32(values[0]/maxV)*(r.H-6)
		var line ui.Path
		line.Join(ui.RoundJoin).Cap(ui.RoundCap)
		lastX, lastY := firstX, firstY
		started := false
		for i := range n {
			if i < len(gaps) && gaps[i] {
				started = false
				continue
			}
			x := r.X + 2 + perfTimeFraction(axis, i)*(r.W-4)
			y := r.Y + r.H - 3 - float32(values[i]/maxV)*(r.H-6)
			if !started {
				line.MoveTo(x, y)
				lastX, lastY = x, y
				started = true
				continue
			}
			line.LineTo(x, lastY)
			line.LineTo(x, y)
			lastX, lastY = x, y
		}
		if fill && !slices.Contains(gaps, true) {
			var area ui.Path
			area.MoveTo(firstX, firstY)
			previousY := firstY
			for i := 1; i < n; i++ {
				x := r.X + 2 + perfTimeFraction(axis, i)*(r.W-4)
				y := r.Y + r.H - 3 - float32(values[i]/maxV)*(r.H-6)
				area.LineTo(x, previousY)
				area.LineTo(x, y)
				previousY = y
			}
			area.LineTo(lastX, r.Y+r.H)
			area.LineTo(firstX, r.Y+r.H)
			area.Close()
			p.FillPathGradient(&area, ui.LinearGradient{
				Angle: 180,
				From:  col.Alpha(0.28),
				To:    col.Alpha(0.02),
			})
		}
		p.StrokePath(&line, 1.6, col)
	})
}

func (d *viewState) perfMemoryBasisLabel() string {
	switch runtime.GOOS {
	case "windows":
		return d.tr("独占工作集")
	case "darwin":
		return d.tr("内存足迹")
	case "linux":
		return "PSS"
	default:
		return ""
	}
}

func perfMemoryChartGaps(data engine.AuditPluginPerfResult) []bool {
	if len(data.MemoryChartGaps) == len(data.TimestampsMs) && len(data.MemoryChartGaps) > 0 {
		return data.MemoryChartGaps
	}
	return data.ChartGaps
}

func bytesToMB(b uint64) float64 {
	return float64(b) / (1024.0 * 1024.0)
}

func bytesSeriesToMB(series []uint64) []float64 {
	if len(series) == 0 {
		return nil
	}
	out := make([]float64, len(series))
	for i, b := range series {
		out[i] = math.Round(bytesToMB(b)*10) / 10
	}
	return out
}

func formatPerfTimeLabel(ms int64, window string) string {
	if ms <= 0 {
		return "--:--"
	}
	t := time.UnixMilli(ms).Local()
	if window == "7d" || window == "30d" || window == "90d" {
		return t.Format("1/2")
	}
	if window == "custom" {
		return t.Format("1/2 15")
	}
	return t.Format("15:04")
}
