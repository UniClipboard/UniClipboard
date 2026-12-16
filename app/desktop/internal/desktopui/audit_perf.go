package desktopui

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type auditPerfState struct {
	windowValue                       *ui.Signal[string]
	customFromValue, customUntilValue *ui.Signal[string]
	window                            string // "15m", "1h", "24h", "7d", "30d", "90d", "custom"
	runtimeFilter                     string // "all", "proc", "lua", "builtin"
	customFrom                        string
	customUntil                       string
	sinceMs                           int64
	untilMs                           int64
	rangeError                        bool
	background                        engineapi.AuditBackgroundPerfResult
	backgroundLoaded                  bool
	backgroundSelection               string
	sortCol                           string // "cpu", "cpuPeak", "mem", "memPeak"
	sortAsc                           bool
	focusedSeries                     string
	data                              engineapi.AuditPluginPerfResult
	loaded                            bool
	loading                           bool
	loadingSince                      time.Time
	failed                            bool
	lastQueryKey                      string
	lastLoadedAt                      time.Time
	requestSeq                        uint64
}

func (d *viewState) auditPerfWindow() string {
	switch d.audit.perf.window {
	case "15m", "1h", "24h", "7d", "30d", "90d", "custom":
		return d.audit.perf.window
	default:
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
		if d.audit.perf.customFromValue != nil {
			d.audit.perf.customFromValue.Set(d.audit.perf.customFrom)
			d.audit.perf.customUntilValue.Set(d.audit.perf.customUntil)
		}
		d.audit.perf.sinceMs = from.UnixMilli()
		d.audit.perf.untilMs = until.Add(time.Minute - time.Millisecond).UnixMilli()
	}
	d.audit.perf.backgroundSelection = ""
	d.refreshAuditPerf()
}

func (d *viewState) applyAuditPerfCustomRange() {
	defer d.publishView()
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
		return "all"
	}
}

func (d *viewState) auditPerfSortCol() string {
	switch d.audit.perf.sortCol {
	case "cpu", "cpuPeak", "mem", "memPeak":
		return d.audit.perf.sortCol
	default:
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
	d.live.loadAuditPerf(d, true)
	d.publishView()
}

func (l *liveState) loadAuditPerf(d *viewState, force bool) {
	if l == nil || d.audit.perf.loading {
		return
	}
	key := d.auditPerfQueryKey()
	if !force && key == d.audit.perf.lastQueryKey && time.Since(d.audit.perf.lastLoadedAt) < 5*time.Second {
		return
	}
	q := engineapi.AuditPluginPerfQuery{
		Window:  d.auditPerfWindow(),
		Runtime: d.auditPerfRuntime(),
	}
	if q.Window == "custom" {
		q.SinceMs, q.UntilMs = d.audit.perf.sinceMs, d.audit.perf.untilMs
		q.Window = ""
	}
	bgQuery := engineapi.AuditBackgroundPerfQuery{SinceMs: q.SinceMs, UntilMs: q.UntilMs, Limit: 100}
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

	if !d.enqueueAudit(func(ctx context.Context) func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := l.client.GetAuditPluginPerf(reqCtx, q)
		var background engineapi.AuditBackgroundPerfResult
		if err == nil {
			background, err = l.client.GetAuditBackgroundPerf(reqCtx, bgQuery)
		}
		return func() {
			if d.audit.perf.requestSeq != reqSeq {
				return
			}
			d.audit.perf.loading = false
			d.audit.perf.loadingSince = time.Time{}
			if d.auditPerfQueryKey() != key {
				if d.page == "audit" && d.auditTabValue() == "perf" {
					l.loadAuditPerf(d, false)
				}
				return
			}
			d.audit.perf.lastLoadedAt = time.Now()
			if err != nil {
				d.audit.perf.failed = true
				return
			}
			d.audit.perf.failed = false
			d.audit.perf.loaded = true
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

func (d *viewState) scheduleAuditPerfUpdates(c *ui.Context) {
	if d.live == nil || d.live.ctx.Err() != nil {
		return
	}
	var cancelRefresh func()
	var refresh func()
	refresh = func() {
		d.live.loadAuditPerf(d, false)
		d.publishView()
		cancelRefresh = c.After(5*time.Second, refresh)
	}
	cancelRefresh = c.After(5*time.Second, refresh)
	ui.OnCleanup(func() { cancelRefresh() })

	var cancelBusy func()
	ui.Watch(func() time.Time {
		d.viewRevision().Get()
		return d.audit.perf.loadingSince
	}, func(started, _ time.Time) {
		if cancelBusy != nil {
			cancelBusy()
			cancelBusy = nil
		}
		if !started.IsZero() {
			if remaining := time.Until(started.Add(foregroundLoadingIndicatorDelay)); remaining > 0 {
				cancelBusy = c.After(remaining, d.publishView)
			}
		}
	})
	ui.OnCleanup(func() {
		if cancelBusy != nil {
			cancelBusy()
		}
	})
}

func (d *viewState) renderAuditPerfToolbar(k desktopkit.Kit, controlH, controlR float32, narrow func() bool) {
	ui.Row().Key("audit-perf-tb").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Show(func() bool { return !narrow() }, func() {
			runtimeFilter := ui.NewSignal(d.auditPerfRuntime())
			ui.Watch(runtimeFilter.Get, func(value, _ string) {
				if value != d.auditPerfRuntime() {
					d.audit.perf.runtimeFilter = value
					d.audit.perf.focusedSeries = ""
					d.refreshAuditPerf()
				}
			})
			k.Select(desktopkit.SelectProps{
				Label: d.tr("按运行类型筛选"), Value: runtimeFilter, Filter: true,
				Items: []desktopkit.SelectItem{
					{Value: "all", Label: d.tr("全部运行类型")},
					{Value: "core", Label: d.tr("核心进程")},
					{Value: "proc", Label: d.tr("外部独立进程")},
					{Value: "lua", Label: d.tr("Lua 沙盒")},
					{Value: "builtin", Label: d.tr("内置插件")},
				},
			}).Key("perf-runtime").Style(style.Height(controlH), style.Radius(controlR))
			d.renderAuditPerfWindowSelect(k).Key("perf-window").Style(style.Height(controlH), style.Radius(controlR))
		})
		ui.DynamicOn(func() bool {
			d.viewRevision().Get()
			return d.auditPerfShowBusy()
		}, func(busy bool) {
			k.ToolbarIconButton(desktopkit.ToolbarIconButtonProps{
				Icon: desktopkit.IconRetry, Label: d.tr("刷新"), Tooltip: d.tr("刷新性能统计"), Busy: busy, Disabled: busy,
			}).Key("perf-refresh").OnClick(d.refreshAuditPerf)
		})
	})
}

func (d *viewState) renderAuditPerfWindowSelect(k desktopkit.Kit) ui.Element {
	if d.audit.perf.windowValue == nil {
		d.audit.perf.windowValue = ui.NewSignal(d.auditPerfWindow())
	}
	value := d.audit.perf.windowValue
	ui.Watch(value.Get, func(next, _ string) {
		if next != d.auditPerfWindow() {
			d.selectAuditPerfWindow(next)
		}
	})
	return k.Select(desktopkit.SelectProps{
		Label: d.tr("时间范围"), Value: value, Filter: true,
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
}

type perfSeriesMeta struct {
	id     string
	name   string
	short  string
	color  style.Color
	tileBg style.Color
	tileFg style.Color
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

func perfHexColor(hex uint32) style.Color {
	return style.RGBA(uint8(hex>>16), uint8(hex>>8), uint8(hex), 1)
}

func (d *viewState) perfPluginDisplayName(p engineapi.AuditPluginPerfSeries) string {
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

func (d *viewState) perfMetaFor(k desktopkit.Kit, p engineapi.AuditPluginPerfSeries, idx int) perfSeriesMeta {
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

func (d *viewState) renderAuditPerfViewResponsive(k desktopkit.Kit, pal auditPalette, width func() float32) {
	revision := d.viewRevision()
	bodyWidth := func() int {
		switch w := width(); {
		case w > 0 && w < 760:
			return 759
		case w > 0 && w < 820:
			return 819
		default:
			return 820
		}
	}
	ui.Show(func() bool {
		revision.Get()
		return d.audit.perf.failed && !d.audit.perf.loaded
	}, func() {
		d.renderAuditBannerBox(k, desktopkit.StatusCritical, d.tr("无法读取插件性能统计数据。请重试。"))
	})
	scroll := k.Scroll().Key("perf-scroll").Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Background(pal.workspaceBg)).
		Role(ui.RoleRegion).Label(d.tr("插件性能统计"))
	scroll.Children(func() {
		ui.Column().Key("perf-pad").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
			ui.Show(func() bool {
				revision.Get()
				av := d.audit.perf.data.Availability
				return av != nil && (av.Degraded || len(av.Gaps) > 0)
			}, func() {
				d.renderAuditBannerBox(k, desktopkit.StatusWarning, d.tr("性能采集存在缺口，所选时间段的统计可能不完整。"))
			})
			d.renderAuditPerfRangeControls(k, pal, func() bool { return bodyWidth() < 820 })
			ui.Show(func() bool {
				revision.Get()
				return !d.audit.perf.loaded && len(d.audit.perf.data.Plugins) == 0
			}, func() { d.renderAuditPerfEmpty(k, pal) }, func() {
				data := ui.NewMemoFunc(func() engineapi.AuditPluginPerfResult {
					revision.Get()
					return d.audit.perf.data
				}, func(a, b engineapi.AuditPluginPerfResult) bool { return reflect.DeepEqual(a, b) })
				type layout struct {
					width  int
					window string
					until  int64
				}
				ui.DynamicOn(func() layout {
					revision.Get()
					return layout{bodyWidth(), d.auditPerfWindow(), d.audit.perf.untilMs}
				}, func(l layout) {
					ui.Dynamic(func() {
						data := data.Get()
						metas := make(map[string]perfSeriesMeta, len(data.Plugins))
						for i, p := range data.Plugins {
							metas[p.ID] = d.perfMetaFor(k, p, i)
						}
						d.renderAuditPerfKPIRow(k, pal, data, metas, float32(l.width))
						d.renderAuditBackgroundView(k, pal, data.BackgroundWindow, data.TotalMemoryBytes, float32(l.width))
						d.renderAuditPerfTrendRow(k, pal, data, metas, float32(l.width))
						d.renderAuditPerfTable(k, pal, data, metas)
					})
				})
			})
		})
	})
}

func (d *viewState) renderAuditPerfRangeControls(k desktopkit.Kit, pal auditPalette, narrow func() bool) {
	custom := func() bool {
		d.viewRevision().Get()
		return d.auditPerfWindow() == "custom"
	}
	ui.Show(func() bool { return custom() || narrow() }, func() {
		ui.Column().Style(style.Padding(12, 18), style.Gap(8), style.Shadow(style.BoxShadow{Y: -1, Color: pal.sep, Inset: true})).Children(func() {
			ui.Show(narrow, func() { d.renderAuditPerfWindowSelect(k).Key("range-select") })
			ui.Show(custom, func() {
				perf := &d.audit.perf
				if perf.customFromValue == nil {
					perf.customFromValue = ui.NewSignal(perf.customFrom)
					perf.customUntilValue = ui.NewSignal(perf.customUntil)
				}
				fields := func() {
					for _, f := range []struct {
						key, label string
						value      *ui.Signal[string]
					}{
						{"from", d.tr("开始时间"), perf.customFromValue},
						{"until", d.tr("结束时间"), perf.customUntilValue},
					} {
						ui.Column().Key(f.key).Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
							ui.Text(f.label).Style(style.FontSize(11), style.TextColor(k.Color("text-secondary")))
							ui.DynamicOn(func() bool {
								d.viewRevision().Get()
								return perf.rangeError
							}, func(invalid bool) {
								var errorText string
								if invalid {
									errorText = d.tr("请输入有效的起止时间")
								}
								k.TextField(desktopkit.TextFieldProps{
									Label: f.label, Value: f.value, Placeholder: "YYYY-MM-DD HH:MM", Error: errorText,
								}).Element.Key(f.key + "-field")
							})
						})
					}
				}
				ui.Box().Key("fields").Style(style.Gap(8), style.Direction(func() style.Axis {
					if narrow() {
						return style.Vertical
					}
					return style.Horizontal
				})).Children(fields)
				k.Button(d.tr("查看时间段"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).
					Key("apply-range").OnClick(func() {
					perf.customFrom = perf.customFromValue.Peek()
					perf.customUntil = perf.customUntilValue.Peek()
					d.applyAuditPerfCustomRange()
				})
			})
		})
	})
}

func (d *viewState) renderAuditPerfEmpty(k desktopkit.Kit, pal auditPalette) {
	loading := func() bool { d.viewRevision().Get(); return d.audit.perf.loading }
	msg := func() string {
		if loading() {
			return d.tr("正在采样插件性能数据…")
		}
		return d.tr("暂无插件性能统计数据")
	}
	ui.Column().Style(style.Padding(56, 24), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Row().Key("ic-box").Style(style.Width(48), style.Height(48), style.Radius(14), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.insetBg)).Children(func() {
			k.Icon(desktopkit.IconQuickPanel, 22).Key("ic").Style(style.TextColor(k.Color("text-tertiary")))
		})
		ui.Text(msg).Key("msg").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
		ui.Show(func() bool { return !loading() }, func() {
			ui.Text(d.tr("启用插件后，系统会自动采样各插件的 CPU 与内存消耗。")).Key("hint").Style(style.FontSize(12), style.TextColor(k.Color("text-secondary")))
		})
	})
}

func (d *viewState) renderAuditPerfKPIRow(
	k desktopkit.Kit,
	pal auditPalette,
	data engineapi.AuditPluginPerfResult,
	metas map[string]perfSeriesMeta,
	bodyW float32,
) {
	historical := d.auditPerfWindow() == "custom" && d.audit.perf.untilMs > 0 && d.audit.perf.untilMs < time.Now().Add(-time.Minute).UnixMilli()
	var topCPU, topMem *engineapi.AuditPluginPerfSeries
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

	c1 := func() { d.renderPerfKPICPUCard(k, pal, data, historical) }
	c2 := func() { d.renderPerfKPIMemCard(k, pal, data, historical) }
	c3 := func() { d.renderPerfKPITopCPUCard(k, pal, topCPU, metas, historical) }
	c4 := func() {
		d.renderPerfKPITopMemCard(k, pal, topMem, data.TotalMemoryBytes, metas, historical)
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column().Style(style.Padding(14, 18), style.Gap(10), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
			ui.Row().Key("r1").Style(style.Gap(10), style.Align(style.Stretch)).Children(func() {
				c1()
				c2()
			})
			ui.Row().Key("r2").Style(style.Gap(10), style.Align(style.Stretch)).Children(func() {
				c3()
				c4()
			})
		})
		return
	}

	ui.Row().Style(style.Padding(14, 18), style.Gap(10), style.Align(style.Stretch), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
		c1()
		c2()
		c3()
		c4()
	})
}

func (d *viewState) selectedAuditBackgroundWindow(fallback *engineapi.AuditBackgroundPerfWindow) *engineapi.AuditBackgroundPerfWindow {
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

func perfBackgroundSelectionKey(session engineapi.AuditBackgroundPerfWindow) string {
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

func (d *viewState) renderPerfKPICPUCard(k desktopkit.Kit, pal auditPalette, data engineapi.AuditPluginPerfResult, historical bool) {
	label := d.tr("总 CPU 占用")
	if historical {
		label = d.tr("当前 CPU 占用")
	}
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(12, 14), style.Gap(6), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Role(ui.RoleRegion).Label(label).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(label).Key("lbl").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.SingleLine(true))
			pillText := d.tr("正常")
			pillTone := "ok"
			if data.TotalCPUPercent >= 25.0 {
				pillText = d.tr("偏高")
				pillTone = "warn"
			}
			renderPerfStatusPill(k, pal, pillText, pillTone)
		})
		ui.Row().Key("val-row").Style(style.Align(style.End), style.Gap(6)).Children(func() {
			ui.Column().Key("nums").Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Textf("%.1f%%", data.TotalCPUPercent).Key("v").
					Style(style.FontSize(22), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				ui.Textf(d.tr("窗口峰值 %.1f%%"), data.PeakCPUPercent).Key("sub").
					Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
			renderPerfSparkline(data.TotalCPUSeries, data.TimestampsMs, data.ChartGaps, data.ChartResolutionMs > 0, perfHexColor(0x2B7FFF), 68, 28, true, pal.sep)
		})
	})
}

func (d *viewState) renderPerfKPIMemCard(k desktopkit.Kit, pal auditPalette, data engineapi.AuditPluginPerfResult, historical bool) {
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
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(12, 14), style.Gap(6), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			label := d.tr("总内存占用")
			if historical {
				label = d.tr("当前内存占用")
			}
			ui.Text(label).Key("lbl").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.SingleLine(true))
			ui.Text(d.perfMemoryBasisLabel()).Key("meta").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
		ui.Row().Key("val-row").Style(style.Align(style.End), style.Gap(6)).Children(func() {
			ui.Column().Key("nums").Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Key("vrow").Style(style.Align(style.Baseline), style.Gap(4)).Children(func() {
					ui.Text(value).Key("v").
						Style(style.FontSize(22), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					ui.Text(unit).Key("u").
						Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(k.Color("text-secondary")), style.SingleLine(true))
				})
				ui.Text(peak).Key("sub").
					Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
			renderPerfSparkline(bytesSeriesToMB(data.TotalMemorySeries), data.TimestampsMs, perfMemoryChartGaps(data), data.ChartResolutionMs > 0, perfHexColor(0x9810FA), 68, 28, true, pal.sep)
		})
	})
}

func (d *viewState) renderPerfKPITopCPUCard(k desktopkit.Kit, pal auditPalette, topCPU *engineapi.AuditPluginPerfSeries, metas map[string]perfSeriesMeta, historical bool) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(12, 14), style.Gap(6), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(d.tr("CPU 消耗最高")).Key("lbl").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.SingleLine(true))
			ui.Text("Top 1").Key("meta").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
		name := "—"
		sub := d.tr("暂无数据")
		var meta *perfSeriesMeta
		shareRatio := float32(0)
		barCol := perfHexColor(0x2B7FFF)
		if topCPU != nil {
			m := metas[topCPU.ID]
			meta = &m
			barCol = m.color
			name = m.name
			shareRatio = clamp01f(float32(topCPU.CPUSharePercent) / 100.0)
			sub = fmt.Sprintf(d.tr("%.2f%%（占全部 %d%%）"), topCPU.CurrentCPUPercent, topCPU.CPUSharePercent)
			if historical {
				sub = fmt.Sprintf(d.tr("平均 CPU %.2f%% · 峰值 CPU %.2f%%"), topCPU.AvgCPUPercent, topCPU.PeakCPUPercent)
			}
		}
		ui.Row().Key("val-row").Style(style.Align(style.End), style.Gap(8)).Children(func() {
			ui.Column().Key("nums").Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(name).Key("v").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				ui.Text(sub).Key("sub").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
			if meta != nil {
				renderPerfPluginTile(*meta, 28)
			}
		})
		renderPerfGaugeTrack(pal.sep, barCol, shareRatio)
	})
}

func (d *viewState) renderPerfKPITopMemCard(k desktopkit.Kit, pal auditPalette, topMem *engineapi.AuditPluginPerfSeries, totalMemBytes uint64, metas map[string]perfSeriesMeta, historical bool) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(12, 14), style.Gap(6), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).Role(ui.RoleRegion).Label(d.tr("内存占用最高")).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(d.tr("内存占用最高")).Key("lbl").Style(style.FontSize(11.5), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.SingleLine(true))
			ui.Text("Top 1").Key("meta").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
		name := d.tr("均为共享宿主")
		sub := d.tr("无独立内存进程")
		var meta *perfSeriesMeta
		memRatio := float32(0)
		barCol := perfHexColor(0x9810FA)
		if topMem != nil {
			m := metas[topMem.ID]
			meta = &m
			barCol = m.color
			name = m.name
			if totalMemBytes > 0 {
				memRatio = clamp01f(float32(float64(topMem.CurrentMemoryBytes) / float64(totalMemBytes)))
			}
			sub = fmt.Sprintf(d.tr("%.1f MB（峰值 %.1f MB）"), bytesToMB(topMem.CurrentMemoryBytes), bytesToMB(topMem.PeakMemoryBytes))
			if historical {
				sub = fmt.Sprintf(d.tr("平均内存 %.1f MB · 峰值内存 %.1f MB"), bytesToMB(topMem.AvgMemoryBytes), bytesToMB(topMem.PeakMemoryBytes))
			}
		}
		ui.Row().Key("val-row").Style(style.Align(style.End), style.Gap(8)).Children(func() {
			ui.Column().Key("nums").Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(name).Key("v").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				ui.Text(sub).Key("sub").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
			if meta != nil {
				renderPerfPluginTile(*meta, 28)
			}
		})
		renderPerfGaugeTrack(pal.sep, barCol, memRatio)
	})
}

type perfChartSeries struct {
	id     string
	name   string
	color  style.Color
	values []float64
}

func (d *viewState) renderAuditPerfTrendRow(
	k desktopkit.Kit,
	pal auditPalette,
	data engineapi.AuditPluginPerfResult,
	metas map[string]perfSeriesMeta,
	bodyW float32,
) {
	byCPU := slices.Clone(data.Plugins)
	slices.SortFunc(byCPU, func(a, b engineapi.AuditPluginPerfSeries) int {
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

	renderCPUCard := func() {
		d.renderAuditPerfChartCard(k, pal,
			d.tr("CPU 占用趋势 (%)"), d.tr("点击图例聚焦单插件"), "%",
			cpuSeries, data.TimestampsMs, data.ChartGaps, d.auditPerfWindow(), data.ChartResolutionMs,
			d.tr("暂无 CPU 采样点"), d.tr("时间轴存在未采集的数据空档。"))
	}
	renderMemCard := func() {
		d.renderAuditPerfChartCard(k, pal,
			d.tr("内存占用趋势 (MB)"), d.tr("核心进程与独立插件内存")+" · "+d.perfMemoryBasisLabel(), " MB",
			memSeries, data.TimestampsMs, perfMemoryChartGaps(data), d.auditPerfWindow(), data.ChartResolutionMs,
			d.tr("当前筛选下没有可用内存样本"), d.tr("内存口径不同或未采样，图表中断。"))
	}

	if bodyW > 0 && bodyW < 820 {
		ui.Column().Style(style.Padding(14, 18, 16, 18), style.Gap(12), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
			renderCPUCard()
			renderMemCard()
		})
		return
	}
	ui.Row().Style(style.Padding(14, 18, 16, 18), style.Gap(12), style.Align(style.Stretch), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
		renderCPUCard()
		renderMemCard()
	})
}

func (d *viewState) renderAuditPerfChartCard(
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
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Radius(10), style.Background(pal.insetBg), style.BorderWidth(1), style.BorderColor(pal.sep)).
		Role(ui.RoleRegion).Label(title).Children(func() {
		ui.Row().Key("hdr").Style(style.Padding(12, 8, 8, 8), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(title).Key("t").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.Grow(1), style.SingleLine(true))
			ui.Text(meta).Key("m").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
		d.renderPerfLegendRow(k, pal, series, emptyHint)
		if resolutionMs > 0 {
			ui.Textf(d.tr("图表按约 %d 秒聚合。缩小时间范围可查看原始采样。"), max(resolutionMs/1000, 1)).Key("resolution").
				Style(style.Padding(0, 8, 6, 8), style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")))
		}
		if slices.Contains(gaps, true) {
			ui.Text(gapHint).Key("gaps").
				Style(style.Padding(0, 8, 6, 8), style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")))
		}
		d.renderAuditPerfMultiChart(k, pal, series, timestampsMs, gaps, window, unit, resolutionMs > 0)
	})
}

func (d *viewState) renderPerfLegendRow(k desktopkit.Kit, pal auditPalette, series []perfChartSeries, emptyHint string) {
	ui.Row().Style(style.Padding(0, 8, 8, 8), style.Gap(6), style.Wrap(true)).Children(func() {
		if len(series) == 0 {
			ui.Text(emptyHint).Key("none").Style(style.FontSize(11), style.TextColor(k.Color("text-tertiary")))
			return
		}
		for _, s := range series {
			d.renderPerfLegendChip(k, pal, s)
		}
	})
}

func (d *viewState) renderPerfLegendChip(k desktopkit.Kit, pal auditPalette, series perfChartSeries) {
	focused := func() bool { d.viewRevision().Get(); return d.audit.perf.focusedSeries == series.id }
	chip := ui.ButtonBase().Key(series.id).Label(fmt.Sprintf(d.tr("聚焦 %s"), series.name)).
		Style(style.Padding(3, 8), style.Gap(5), style.Radius(999), style.Align(style.Center),
			style.BorderWidth(1), style.Dynamic(func() style.Attr {
				if focused() {
					return style.Of(style.Background(pal.rowSelected), style.BorderColor(k.Color("accent-500")))
				}
				return style.Of(style.Background(pal.cardBg), style.BorderColor(pal.sep))
			}), style.Opacity(func() float32 {
				if !focused() && d.audit.perf.focusedSeries != "" {
					return .42
				}
				return 1
			}))
	chip.Children(func() {
		ui.Box().Key("dot").Style(style.Width(7), style.Height(7), style.Radius(999), style.Background(series.color), style.NoShrink(true))
		ui.Text(series.name).Key("n").Style(style.FontSize(11), style.TextColor(func() style.Color {
			if focused() {
				return k.Color("text-primary")
			}
			return k.Color("text-secondary")
		}), style.SingleLine(true))
	})
	chip.OnClick(func() {
		if focused() {
			d.audit.perf.focusedSeries = ""
		} else {
			d.audit.perf.focusedSeries = series.id
		}
		d.publishView()
	})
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

func perfChartHoverBucket(width, localX float32, axis perfTimeAxis) int {
	if len(axis.timestampsMs) == 0 {
		return -1
	}
	cw := width - perfChartPadL - perfChartPadR
	if cw <= 10 {
		return -1
	}
	ratio := min(max((localX-perfChartPadL)/cw, 0), 1)
	if len(axis.timestampsMs) == 1 {
		return 0
	}
	if !axis.ordered || axis.span <= 0 {
		index := int(float64(ratio) * float64(len(axis.timestampsMs)-1))
		return min(index, len(axis.timestampsMs)-1)
	}
	elapsed := float64(ratio) * axis.span
	index := sort.Search(len(axis.timestampsMs), func(i int) bool {
		return float64(axis.timestampsMs[i])-float64(axis.timestampsMs[0]) > elapsed
	})
	return max(index-1, 0)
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
	k desktopkit.Kit,
	pal auditPalette,
	series []perfChartSeries,
	timestampsMs []int64,
	gaps []bool,
	window, unit string,
	aggregated bool,
) {
	wrap := ui.Box().Style(style.Height(perfChartH), style.Margin(0, 8, 10, 8))
	axis := newPerfTimeAxis(timestampsMs)

	hoverIdx := ui.NewSignal(-1)
	hoverX := ui.NewSignal(float32(0))
	if len(series) > 0 {
		wrap.OnPointerMove(func(x, _ float32) {
			hoverX.Set(x)
			hoverIdx.Set(perfChartHoverBucket(wrap.Bounds().W, x, axis))
		}).OnHover(func(in bool) {
			if !in {
				hoverIdx.Set(-1)
			}
		})
	}
	gridCol := k.Color("text-primary").Alpha(0.06)
	if k.Dark {
		gridCol = k.Color("text-primary").Alpha(0.08)
	}
	axisCol := k.Color("text-tertiary")
	crossCol := k.Color("accent-500")
	maxVal := perfChartMaxVal(series)
	focused := ui.NewMemo(func() string {
		d.viewRevision().Get()
		return d.audit.perf.focusedSeries
	})
	c := ui.Current()
	wrap.Draw(func(p *ui.Painter, r ui.Rect) {
		paintPerfMultiChart(c, p, r, series, axis, gaps, window, unit, maxVal, focused.Peek(), hoverIdx.Peek(), aggregated, gridCol, axisCol, crossCol)
	})
	ui.Effect(func() {
		focused.Get()
		hoverIdx.Get()
		wrap.Repaint()
	})
	wrap.Children(func() {
		ui.DynamicOn(hoverIdx.Get, func(index int) {
			if index >= 0 && index < len(timestampsMs) {
				d.renderPerfChartTooltip(wrap, k, pal, series, timestampsMs[index], window, unit, index, hoverX, index < len(gaps) && gaps[index])
			}
		})
	})
}

func paintPerfMultiChart(
	c *ui.Context,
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
	gridCol, axisCol, crossCol style.Color,
) {
	cw := r.W - perfChartPadL - perfChartPadR
	ch := r.H - perfChartPadT - perfChartPadB
	if cw <= 10 || ch <= 10 {
		return
	}

	paintPerfAxes(c, p, r, cw, ch, axis, window, unit, maxVal, gridCol, axisCol)
	for _, s := range series {
		paintPerfSeries(p, r, cw, ch, s, axis, gaps, maxVal, focusedID, len(series) == 1, aggregated)
	}
	if hoverIdx >= 0 && hoverIdx < len(axis.timestampsMs) {
		paintPerfCrosshair(p, r, cw, ch, series, axis, gaps, hoverIdx, maxVal, focusedID, crossCol)
	}
}

func paintPerfAxes(c *ui.Context, p *ui.Painter, r ui.Rect, cw, ch float32, axis perfTimeAxis, window, unit string, maxVal float64, gridCol, axisCol style.Color) {
	for i := range 4 {
		y := r.Y + perfChartPadT + (ch/3.0)*float32(i)
		p.Line(r.X+perfChartPadL, y, r.X+r.W-perfChartPadR, y, 1, gridCol)
		val := maxVal * (1.0 - float64(i)/3.0)
		lbl := fmt.Sprintf("%.1f", val)
		if unit != "%" {
			lbl = fmt.Sprintf("%.0f", math.Round(val))
		}
		p.Text(c.ShapeText(lbl, style.FontSize(10), 0), r.X+2, y-6, axisCol)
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
		p.Text(c.ShapeText(lbl, style.FontSize(10), 0), tx, r.Y+r.H-14, axisCol)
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

func paintPerfCrosshair(p *ui.Painter, r ui.Rect, cw, ch float32, series []perfChartSeries, axis perfTimeAxis, gaps []bool, hoverIdx int, maxVal float64, focusedID string, crossCol style.Color) {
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
	wrap ui.Element,
	k desktopkit.Kit,
	pal auditPalette,
	series []perfChartSeries,
	tsMs int64,
	window, unit string,
	hoverIdx int,
	hoverX *ui.Signal[float32],
	gap bool,
) {
	type tipRow struct {
		name  string
		color style.Color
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

	const tipW float32 = 168
	tipLeft := func() float32 {
		x := hoverX.Get()
		if x+12+tipW > wrap.Size().Get().Width-6 {
			return max(x-tipW-12, 6)
		}
		return max(x+12, 6)
	}

	ui.Column().Key("tip").Style(style.Position(style.Absolute), style.Left(tipLeft), style.Top(8), style.Width(tipW), style.Padding(7, 9), style.Gap(4), style.Radius(9), style.Background(pal.cardBg), style.BorderWidth(1), style.BorderColor(k.Color("border-button-hover")), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: 0, Color: k.Color("shadow-dropdown-0")})).PassThrough(true).Role(ui.RoleTooltip).Children(func() {
		ui.Row().Key("th").Style(style.Align(style.Center), style.Gap(6), style.Padding(0, 0, 4, 0), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
			ui.Textf(d.tr("时间 %s"), formatPerfTimeLabel(tsMs, window)).Key("tm").
				Style(style.FontSize(10.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.Grow(1), style.SingleLine(true))
		})
		if gap {
			ui.Text(d.tr("数据空档")).Key("gap").Style(style.FontSize(11), style.TextColor(k.Color("text-secondary")))
			return
		}
		for i, row := range rows {
			valText := fmt.Sprintf("%.2f%%", row.val)
			if unit != "%" {
				valText = fmt.Sprintf("%.1f MB", row.val)
			}
			ui.Row().Key(fmt.Sprintf("tr-%d", i)).Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Box().Key("d").Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(row.color), style.NoShrink(true))
				ui.Text(row.name).Key("n").Style(style.FontSize(10.5), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				ui.Text(valText).Key("v").Style(style.FontSize(10.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.NoShrink(true), style.SingleLine(true))
			})
		}
	})
}

func sortPerfPlugins(plugins []engineapi.AuditPluginPerfSeries, sortCol string, asc bool) []engineapi.AuditPluginPerfSeries {
	sorted := slices.Clone(plugins)
	metricVal := func(p engineapi.AuditPluginPerfSeries) float64 {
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
	slices.SortFunc(sorted, func(a, b engineapi.AuditPluginPerfSeries) int {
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

func (d *viewState) renderAuditPerfTable(k desktopkit.Kit, pal auditPalette, data engineapi.AuditPluginPerfResult, metas map[string]perfSeriesMeta) {
	maxCPU := 5.0
	var maxMem uint64 = 40 * 1024 * 1024
	for _, p := range data.Plugins {
		maxCPU = max(maxCPU, max(p.CurrentCPUPercent, p.PeakCPUPercent))
		if p.MemorySupported {
			maxMem = max(maxMem, max(p.CurrentMemoryBytes, p.PeakMemoryBytes))
		}
	}
	ui.Column().Style(style.Padding(16, 18, 22, 18), style.Gap(10)).Children(func() {
		ui.Row().Key("hdr").Style(style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Key("left").Style(style.Align(style.Center), style.Gap(6), style.Grow(1)).Children(func() {
				ui.Text(d.tr("进程与插件资源消耗排行")).Key("t").Style(style.FontSize(13.5), style.FontWeight(650),
					style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				renderPerfCountPill(k, pal, len(data.Plugins))
			})
			ui.Text(d.tr("点击列头切换排序，点击行聚焦趋势图")).Key("m").Style(style.FontSize(11),
				style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
		})
		ui.Column().Key("card").Style(style.Radius(10), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")),
			style.Background(pal.cardBg), style.Overflow(style.Clip)).Role(ui.RoleRegion).Label(d.tr("进程与插件资源消耗排行")).Children(func() {
			d.renderAuditPerfTableHeader(k, pal)
			if len(data.Plugins) == 0 {
				ui.Row().Key("no-rows").Style(style.Padding(28, 18), style.Justify(style.Center)).Children(func() {
					ui.Text(d.tr("当前筛选条件下没有匹配的插件")).Key("t").Style(style.FontSize(12), style.TextColor(k.Color("text-tertiary")))
				})
				return
			}
			type sortOrder struct {
				column    string
				ascending bool
			}
			ui.DynamicOn(func() sortOrder {
				d.viewRevision().Get()
				return sortOrder{d.auditPerfSortCol(), d.audit.perf.sortAsc}
			}, func(order sortOrder) {
				sorted := sortPerfPlugins(data.Plugins, order.column, order.ascending)
				for i, p := range sorted {
					d.renderAuditPerfTableRow(k, pal, p, metas[p.ID], data.TimestampsMs, data.ChartGaps, data.ChartResolutionMs > 0, maxCPU, maxMem, i < len(sorted)-1)
				}
			})
		})
	})
}
func (d *viewState) renderAuditPerfTableHeader(k desktopkit.Kit, pal auditPalette) {
	ui.Row().Style(style.Padding(9, 14), style.Gap(12), style.Align(style.Center), style.Background(pal.insetBg), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true})).Children(func() {
		ui.Text(d.tr("进程 / 插件")).Key("h-plug").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.Grow(1), style.MinWidth(140), style.SingleLine(true))
		ui.Text(d.tr("运行类型")).Key("h-rt").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.Width(76), style.NoShrink(true), style.SingleLine(true))
		d.renderPerfSortHeader(k, "cpu", d.tr("当前 CPU"), d.tr("CPU（当前 / 峰值）"), 168)
		d.renderPerfSortHeader(k, "mem", d.tr("当前内存"), d.tr("内存（当前 / 峰值）"), 176)
		ui.Text(d.tr("CPU 走势")).Key("h-spark").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.Width(80), style.NoShrink(true), style.SingleLine(true))
	})
}

func (d *viewState) renderPerfSortHeader(k desktopkit.Kit, col, accessLabel, displayLabel string, w float32) {
	active := func() bool { d.viewRevision().Get(); return d.auditPerfSortCol() == col }
	accent := k.Color("accent-600")
	if k.Dark {
		accent = k.Color("accent-400")
	}
	btn := ui.ButtonBase().Key(col).Style(style.Width(w), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Start)).
		Label(accessLabel).Group()
	btn.Children(func() {
		ui.Text(func() string {
			if !active() {
				return displayLabel
			}
			if d.audit.perf.sortAsc {
				return displayLabel + " ↑"
			}
			return displayLabel + " ↓"
		}).Key("t").Style(style.FontSize(11), style.FontWeight(600), style.SingleLine(true), style.Dynamic(func() style.Attr {
			if active() {
				return style.TextColor(accent)
			}
			return style.Of(style.TextColor(k.Color("text-tertiary")), style.GroupHover(style.TextColor(k.Color("text-primary"))))
		}))
	})
	btn.OnClick(func() {
		if active() {
			d.audit.perf.sortAsc = !d.audit.perf.sortAsc
		} else {
			d.audit.perf.sortCol, d.audit.perf.sortAsc = col, false
		}
		d.publishView()
	})
}
func (d *viewState) renderAuditPerfTableRow(
	k desktopkit.Kit,
	pal auditPalette,
	p engineapi.AuditPluginPerfSeries,
	m perfSeriesMeta,
	timestampsMs []int64,
	gaps []bool,
	aggregated bool,
	maxCPU float64,
	maxMem uint64,
	hasBorder bool,
) {
	row := ui.ButtonBase().Key(p.ID).Label(m.name).Style(style.Padding(10, 14), style.Gap(12), style.Align(style.Center), style.Justify(style.Start),
		style.Dynamic(func() style.Attr {
			d.viewRevision().Get()
			if d.audit.perf.focusedSeries == p.ID {
				return style.Background(pal.rowSelected)
			}
			return style.Hover(style.Background(pal.rowHoverBg))
		}))
	if hasBorder {
		row.Style(style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: pal.sep, Inset: true}))
	}
	row.Children(func() {
		ui.Row().Key("id").Style(style.Grow(1), style.MinWidth(140), style.Gap(9), style.Align(style.Center)).Children(func() {
			renderPerfPluginTile(m, 26)
			ui.Column().Key("txt").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(m.name).Key("n").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				sub := p.ID
				if !p.Running && (p.Runtime == "core" || p.Runtime == "proc") {
					sub = fmt.Sprintf("%s · %s", p.ID, d.tr("已退出"))
				} else if p.PID > 0 {
					sub = fmt.Sprintf("%s · PID %d", p.ID, p.PID)
				}
				ui.Text(sub).Key("s").Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
		})

		ui.Row().Key("rt").Style(style.Width(76), style.NoShrink(true), style.Align(style.Center)).Children(func() {
			d.renderPerfRuntimePill(k, pal, p.Runtime)
		})

		ui.Column().Key("cpu").Style(style.Width(168), style.NoShrink(true), style.Gap(4)).Children(func() {
			ui.Row().Key("top").Style(style.Align(style.Center)).Children(func() {
				ui.Textf("%.2f%%", p.CurrentCPUPercent).Key("v").
					Style(style.FontSize(11.5), style.FontWeight(650), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.Grow(1), style.SingleLine(true))
				ui.Textf(d.tr("峰 %.1f%%"), p.PeakCPUPercent).Key("pk").
					Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			})
			renderPerfRangeBar(k, m.color, p.CurrentCPUPercent/maxCPU, p.PeakCPUPercent/maxCPU)
		})

		ui.Column().Key("mem").Style(style.Width(176), style.NoShrink(true), style.Gap(4)).Children(func() {
			if p.MemorySupported && (!p.Running || p.CurrentMemoryBytes > 0) {
				ui.Row().Key("top").Style(style.Align(style.Center)).Children(func() {
					ui.Textf("%.1f MB", bytesToMB(p.CurrentMemoryBytes)).Key("v").
						Style(style.FontSize(11.5), style.FontWeight(650), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.Grow(1), style.SingleLine(true))
					ui.Textf(d.tr("峰 %.1f MB"), bytesToMB(p.PeakMemoryBytes)).Key("pk").
						Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				})
				renderPerfRangeBar(k, m.color, float64(p.CurrentMemoryBytes)/float64(maxMem), float64(p.PeakMemoryBytes)/float64(maxMem))
			} else {
				label := d.tr("共享宿主进程")
				if p.Runtime == "core" || p.Runtime == "proc" {
					label = d.tr("暂无数据")
				}
				ui.Text(label).Key("shared").
					Style(style.FontSize(11.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			}
		})

		ui.Row().Key("sp-wrap").Style(style.Width(80), style.NoShrink(true), style.Align(style.Center)).Children(func() {
			renderPerfSparkline(p.CPUSeries, timestampsMs, gaps, aggregated, m.color, 76, 22, false, pal.sep)
		})
	})
	row.OnClick(func() {
		if d.audit.perf.focusedSeries == p.ID {
			d.audit.perf.focusedSeries = ""
		} else {
			d.audit.perf.focusedSeries = p.ID
		}
		d.publishView()
	})
}

func renderPerfPluginTile(m perfSeriesMeta, size float32) {
	ui.Row().Style(style.Width(size), style.Height(size), style.Radius(7), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(m.tileBg)).Children(func() {
		fs := float32(11.5)
		if len([]rune(m.short)) >= 3 {
			fs = 9.5
		}
		ui.Text(m.short).Key("t").Style(style.FontSize(fs), style.FontWeight(700), style.TextColor(m.tileFg), style.SingleLine(true))
	})
}

func (d *viewState) renderPerfRuntimePill(k desktopkit.Kit, pal auditPalette, runtimeKind string) {
	label := d.tr("内置")
	bg := pal.insetBg
	fg := k.Color("text-secondary")
	switch runtimeKind {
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
	ui.Row().Style(style.Padding(2, 7), style.Radius(999), style.Background(bg)).Children(func() {
		ui.Text(label).Key("t").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func renderPerfSparkline(values []float64, timestampsMs []int64, gaps []bool, aggregated bool, col style.Color, w, h float32, fill bool, emptyCol style.Color) {
	box := ui.Box().Style(style.Width(w), style.Height(h), style.NoShrink(true))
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

func perfMemoryChartGaps(data engineapi.AuditPluginPerfResult) []bool {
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
