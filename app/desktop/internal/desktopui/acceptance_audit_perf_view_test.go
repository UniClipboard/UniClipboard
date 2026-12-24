package desktopui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Failure inventory: an exited Cue disappears or retains current usage;
// background totals include GUI or Cue; the on-demand section is lost;
// narrow layout clips the summary; translated labels or empty state vanish.
// This renders the production view with mygo's software tester only.
func scenarioAuditPerfView(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, language := range []struct {
			code, heading, completed, processes, onDemand, exited, stack string
		}{
			{"zh-CN", "无 GUI 时的后台性能", "最近完整时段", "后台进程", "单独统计的短时进程", "已退出", "悬浮模式"},
			{"en", "Background performance without GUI", "Latest completed period", "Background processes", "Separately tracked short-lived processes", "Exited", "Floating Stack"},
			{"ru", "Производительность в фоне без GUI", "Последний завершённый период", "Фоновые процессы", "Кратковременные процессы с отдельным учётом", "Завершён", "Плавающая стопка"},
		} {
			for _, size := range []struct {
				name          string
				width, height int
			}{
				{"wide", 1280, 820}, {"narrow", 760, 600},
			} {
				t.Run(theme+"/"+language.code+"/"+size.name, func(t *testing.T) {
					d := newFixtureDesktop(t, "audit", theme)
					setFixtureLanguage(&d.historyView, language.code)
					d.audit.nav.Value = "perf"
					d.live.Events.Close()
					d.audit.Performance.Loaded = true
					d.audit.Performance.Data = auditPerfViewFixture()
					view := ui.NewTesterWith(func() { d.view() }, float32(size.width), float32(size.height), ui.TesterOptions{Dark: theme == "dark"})
					t.Cleanup(view.Close)
					view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
					proof.Capture(t, view)

					if _, ok := view.AccessByRole(ui.RoleRegion, language.heading); !ok {
						t.Fatalf("background region missing for %s", language.code)
					}
					for _, want := range []string{language.completed, language.processes, language.onDemand, "Cue", language.stack,
						"system.cue · " + language.exited, "system.stack · " + language.exited} {
						if !auditPerfViewHasText(view, want) {
							t.Fatalf("missing %q in %s/%s", want, language.code, size.name)
						}
					}
					if !auditPerfTextFollowsBefore(view.Texts(), language.onDemand, language.stack, d.tr("CPU 占用趋势 (%)")) {
						t.Fatal("Stack is not displayed in the on-demand background group")
					}
					if auditPerfViewHasText(view, "GUI · active") {
						t.Fatal("GUI appeared in background process summary")
					}
					view.Scroll(ui.Point{X: float32(size.width) / 2, Y: float32(size.height) / 2}, 0, 420)
				})
			}
		}
	}

	t.Run("empty", func(t *testing.T) {
		d := newFixtureDesktop(t, "audit", "light")
		d.audit.nav.Value = "perf"
		d.live.Events.Close()
		d.audit.Performance.Loaded = true
		d.audit.Performance.Data = engineapi.AuditPluginPerfResult{}
		view := ui.NewTesterWith(func() { d.view() }, 760, 600, ui.TesterOptions{})
		t.Cleanup(view.Close)
		proof.Capture(t, view)
		if !auditPerfViewHasText(view, "GUI 退出后，服务会采集后台进程。进入此页可查看最近一次后台时段。") {
			t.Fatal("background empty state missing")
		}
	})
	t.Run("cue-lifecycle-time-axis", scenarioAuditPerfCueTimeAxis)
	t.Run("exact-1024-pulses", scenarioAuditPerfExact1024Pulses)
	t.Run("nonmonotonic-time-hover", scenarioAuditPerfNonmonotonicTimeHover)
	t.Run("persisted-history", scenarioAuditPerfPersistedHistoryView)
	t.Run("alignment-gate", scenarioAuditPerfAlignmentGate)
}

// This view case checks rendered pixels and section bounds at both display scales.
func scenarioAuditPerfAlignmentGate(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, width := range []int{760, 1280} {
			for _, scale := range []float32{1, 2} {
				t.Run(fmt.Sprintf("%s/%d/%.0fx", theme, width, scale), func(t *testing.T) {
					d := newFixtureDesktop(t, "audit", theme)
					d.audit.nav.Value = "perf"
					d.live.Events.Close()
					d.audit.Performance.Loaded = true
					d.audit.Performance.Data = auditPerfViewFixture()
					view := ui.NewTesterWith(func() { d.view() }, float32(width), 820, ui.TesterOptions{Dark: theme == "dark"})
					t.Cleanup(view.Close)
					view.SetScale(scale)
					view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
					proof.Capture(t, view)

					summary := perfVisibleRegion(t, view, d.tr("总 CPU 占用"), width, 820)
					summaryEnd := perfVisibleRegion(t, view, d.tr("内存占用最高"), width, 820)
					trend := perfVisibleRegion(t, view, d.tr("CPU 占用趋势 (%)"), width, 820)
					trendEnd := perfVisibleRegion(t, view, d.tr("内存占用趋势 (MB)"), width, 820)
					table := perfVisibleRegion(t, view, d.tr("进程与插件资源消耗排行"), width, 820)
					for name, edge := range map[string][2]float32{"trend": {trend.X, trendEnd.X + trendEnd.W}, "ranking": {table.X, table.X + table.W}} {
						if math.Abs(float64(edge[0]-summary.X))*float64(scale) > 1 || math.Abs(float64(edge[1]-summaryEnd.X-summaryEnd.W))*float64(scale) > 1 {
							t.Fatalf("%s edges differ from summary by more than one rendered pixel: summary-left=%+v summary-right=%+v section=%v scale=%.0f", name, summary, summaryEnd, edge, scale)
						}
					}

					y := int((table.Y + 60) * scale)
					x := int(table.X * scale)
					frame := view.Image()
					outside := frame.RGBAAt(x-int(4*scale), y)
					fill := frame.RGBAAt(x+int(5*scale), y)
					border := frame.RGBAAt(x, y)
					if theme == "dark" && perfMaxRGBDelta(outside, fill) < 7 {
						t.Fatalf("ranking fill blends into workspace: outside=%v fill=%v", outside, fill)
					}
					if perfMaxRGBDelta(outside, border) < 12 {
						t.Fatalf("ranking border blends into workspace: outside=%v border=%v", outside, border)
					}

					receipt := map[string]any{"theme": theme, "width_dip": width, "scale": scale,
						"summary_first": summary, "summary_last": summaryEnd, "trend_first": trend, "trend_last": trendEnd, "ranking": table,
						"workspace_pixel": outside, "ranking_fill_pixel": fill, "ranking_border_pixel": border}
					body, err := json.MarshalIndent(receipt, "", "  ")
					if err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"), fmt.Sprintf("alignment-%s-%d-%.0fx.json", theme, width, scale))
					if err := os.WriteFile(path, append(body, '\n'), 0o644); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func perfVisibleRegion(t *testing.T, view *ui.Tester, label string, width, height int) ui.Rect {
	t.Helper()
	for range 12 {
		if region, ok := view.AccessByRole(ui.RoleRegion, label); ok && !region.Offscreen && region.Bounds.W > 0 && region.Bounds.H > 80 {
			return region.Bounds
		}
		view.Scroll(ui.Point{X: float32(width - 40), Y: float32(height / 2)}, 0, 300)
	}
	t.Fatalf("visible performance region %q missing after scrolling", label)
	return ui.Rect{}
}

func perfMaxRGBDelta(a, b color.RGBA) int {
	return max(int(math.Abs(float64(a.R)-float64(b.R))), int(math.Abs(float64(a.G)-float64(b.G))), int(math.Abs(float64(a.B)-float64(b.B))))
}

func auditPerfCPUPlot(t *testing.T, view *ui.Tester) (ui.Rect, float64, float64) {
	t.Helper()
	scroll, ok := view.AccessByRole(ui.RoleRegion, "插件性能统计")
	if !ok {
		t.Fatal("performance scroll region is missing")
	}
	for range 12 {
		title, titleOK := view.AccessByRole(ui.RoleText, "CPU 占用趋势 (%)")
		chart, chartOK := view.AccessByRole(ui.RoleRegion, "CPU 占用趋势 (%)")
		if titleOK && chartOK && !title.Offscreen && title.Bounds.W > 0 && chart.Bounds.W > 0 &&
			title.Bounds.Y+240 <= scroll.Bounds.Y+scroll.Bounds.H {
			// The chart canvas has an 8 DIP margin inside the card on each side.
			const canvasMargin float64 = 8
			left := float64(chart.Bounds.X) + canvasMargin + float64(perfChartPadL)
			width := float64(chart.Bounds.W) - 2*canvasMargin - float64(perfChartPadL) - float64(perfChartPadR)
			return title.Bounds, left, width
		}
		view.Scroll(scroll.Bounds.Center(), 0, 180)
	}
	t.Fatal("CPU chart title or card is not visible after scrolling")
	return ui.Rect{}, 0, 0
}

// The software-rendered history view distinguishes stored aggregate points
// from exact samples and leaves service downtime disconnected in the chart.
func scenarioAuditPerfPersistedHistoryView(t *testing.T) {
	data := auditPerfViewFixture()
	data.ChartResolutionMs = 60_000
	data.ChartGaps = []bool{false, true, false}
	data.Availability = &engineapi.AuditAvailability{Degraded: true, Gaps: []engineapi.AuditGapWindow{{StartedMs: data.TimestampsMs[1], EndedMs: data.TimestampsMs[1]}}}
	data.TotalCPUSeries = []float64{10, 0, 10}
	data.TotalCPUPercent = 0
	data.TotalMemoryBytes = 0
	data.Plugins = []engineapi.AuditPluginPerfSeries{{
		ID: "system.unicd", Name: "unicd", Runtime: "core", Running: false,
		AvgCPUPercent: 10, PeakCPUPercent: 10, CurrentCPUPercent: 0, MemorySupported: true,
		AvgMemoryBytes: 32 * 1024 * 1024, PeakMemoryBytes: 34 * 1024 * 1024,
		CPUSeries: []float64{10, 0, 10}, MemorySeries: []uint64{32 * 1024 * 1024, 0, 34 * 1024 * 1024},
	}}
	data.BackgroundWindow = nil
	period := *auditPerfViewFixture().BackgroundWindow
	period.Status = "interrupted"
	d := newFixtureDesktop(t, "audit", "light")
	d.audit.nav.Value = "perf"
	d.live.Events.Close()
	d.audit.Performance.Loaded = true
	d.audit.perf.window = "custom"
	d.audit.Performance.SinceMs = period.StartedAtMs - time.Minute.Milliseconds()
	d.audit.Performance.UntilMs = period.EndedAtMs + time.Minute.Milliseconds()
	d.audit.perf.customFrom = time.UnixMilli(d.audit.Performance.SinceMs).Local().Format("2006-01-02 15:04")
	d.audit.perf.customUntil = time.UnixMilli(d.audit.Performance.UntilMs).Local().Format("2006-01-02 15:04")
	d.audit.Performance.Data = data
	d.audit.Performance.BackgroundLoaded = true
	d.audit.Performance.Background = engineapi.AuditBackgroundPerfResult{Summary: &period, Sessions: []engineapi.AuditBackgroundPerfWindow{period}}
	d.audit.perf.backgroundSelection = perfBackgroundSelectionKey(period)
	view := ui.NewTesterWith(func() { d.view() }, 1280, 820, ui.TesterOptions{})
	t.Cleanup(view.Close)
	view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	proof.Capture(t, view)
	for _, want := range []string{"采集中断", "性能采集存在缺口，所选时间段的统计可能不完整。", "图表按约 60 秒聚合。缩小时间范围可查看原始采样。", "时间轴存在未采集的数据空档。", "平均 CPU 10.00%"} {
		if !auditPerfViewHasText(view, want) {
			t.Fatalf("persisted history view missing %q", want)
		}
	}
	if _, ok := view.AccessByRole(ui.RoleTextField, "开始时间"); !ok {
		t.Fatal("custom start-time field is missing")
	}
	if _, ok := view.AccessByRole(ui.RoleTextField, "结束时间"); !ok {
		t.Fatal("custom end-time field is missing")
	}
	title, plotLeft, plotWidth := auditPerfCPUPlot(t, view)
	midX := int(math.Round(plotLeft + plotWidth/2))
	if y := auditPerfBlueLineY(view.Image(), midX, int(title.Y+45), int(title.Y+240)); y >= 0 {
		t.Fatalf("aggregated history drew a continuous CPU line across the data gap at x=%d, y=%d", midX, y)
	}
}

// Malformed descending timestamps are rendered by index. The right edge must
// still select the final zero point, never the middle active point.
func scenarioAuditPerfNonmonotonicTimeHover(t *testing.T) {
	data := auditPerfViewFixture()
	data.BackgroundWindow = nil
	data.TimestampsMs = []int64{1000, 2000, 1500}
	data.Plugins = []engineapi.AuditPluginPerfSeries{{
		ID: "system.cue", Name: "cue", Runtime: "core", Running: false,
		PeakCPUPercent: 10, MemorySupported: true, PeakMemoryBytes: 19 * 1024 * 1024,
		CPUSeries: []float64{0, 10, 0}, MemorySeries: []uint64{0, 19 * 1024 * 1024, 0},
	}}
	data.TotalCPUSeries = []float64{0, 10, 0}
	data.TotalMemorySeries = []uint64{0, 19 * 1024 * 1024, 0}
	d := newFixtureDesktop(t, "audit", "light")
	d.audit.nav.Value = "perf"
	d.live.Events.Close()
	d.audit.Performance.Loaded = true
	d.audit.Performance.Data = data
	view := ui.NewTesterWith(func() { d.view() }, 1280, 820, ui.TesterOptions{})
	t.Cleanup(view.Close)
	view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	proof.Capture(t, view)
	title, plotLeft, plotWidth := auditPerfCPUPlot(t, view)
	y := title.Y + 100
	view.MoveTo(ui.Point{X: float32(plotLeft + plotWidth/2), Y: y})
	if !auditPerfViewHasText(view, "10.00%") {
		t.Fatal("middle hover did not select the active Cue point")
	}
	view.MoveTo(ui.Point{X: float32(plotLeft + plotWidth + 10), Y: y})
	if !auditPerfViewHasText(view, "0.00%") || auditPerfViewHasText(view, "10.00%") {
		t.Fatal("descending-time right hover did not select the final zero Cue point")
	}
}

// The full Engine-sized response reaches the production renderer unchanged.
// Twelve short nonzero intervals must stay separate from their zero gaps.
func scenarioAuditPerfExact1024Pulses(t *testing.T) {
	data := auditPerf1024PulseFixture()
	for _, theme := range []string{"light", "dark"} {
		for _, language := range []struct{ code, stack string }{
			{"zh-CN", "悬浮模式"}, {"en", "Floating Stack"}, {"ru", "Плавающая стопка"},
		} {
			for _, size := range []struct {
				name          string
				width, height int
			}{
				{"wide", 1280, 820}, {"narrow", 760, 600},
			} {
				t.Run(theme+"/"+language.code+"/"+size.name, func(t *testing.T) {
					d := newFixtureDesktop(t, "audit", theme)
					setFixtureLanguage(&d.historyView, language.code)
					d.audit.nav.Value = "perf"
					d.live.Events.Close()
					d.audit.Performance.Loaded = true
					d.audit.Performance.Data = data
					view := ui.NewTesterWith(func() { d.view() }, float32(size.width), float32(size.height), ui.TesterOptions{Dark: theme == "dark"})
					t.Cleanup(view.Close)
					view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
					proof.Capture(t, view)
					if _, ok := view.AccessByRole(ui.RoleRegion, d.tr("插件性能统计")); !ok {
						t.Fatal("1024-point performance region missing")
					}
					for _, want := range []string{"Cue", language.stack, "system.cue · " + d.tr("已退出"), "system.stack · " + d.tr("已退出")} {
						if !auditPerfViewHasText(view, want) {
							t.Fatalf("1024-point view missing %q", want)
						}
					}
					if theme == "light" && language.code == "zh-CN" && size.name == "wide" {
						assertAuditPerf1024Chart(t, view, data)
					}
					if size.name == "narrow" {
						view.Scroll(ui.Point{X: float32(size.width) / 2, Y: float32(size.height) / 2}, 0, 280)
					}
				})
			}
		}
	}
}

func auditPerf1024PulseFixture() engineapi.AuditPluginPerfResult {
	const (
		points = 1024
		mb     = 1024 * 1024
	)
	start := int64(1796600000000)
	data := engineapi.AuditPluginPerfResult{
		Window: "1h", SampleIntervalMs: 5000, GeneratedMs: start + points*1000,
		TimestampsMs: make([]int64, points), TotalCPUSeries: make([]float64, points), TotalMemorySeries: make([]uint64, points),
		Plugins: []engineapi.AuditPluginPerfSeries{
			{ID: "system.cue", Name: "cue", Runtime: "core", Running: false, MemorySupported: true, PeakCPUPercent: 10, PeakMemoryBytes: 19 * mb,
				CPUSeries: make([]float64, points), MemorySeries: make([]uint64, points)},
			{ID: "system.stack", Name: "stack", Runtime: "core", Running: false, MemorySupported: true, PeakCPUPercent: 6, PeakMemoryBytes: 21 * mb,
				CPUSeries: make([]float64, points), MemorySeries: make([]uint64, points)},
		},
	}
	for i := range points {
		data.TimestampsMs[i] = start + int64(i)*1000
	}
	for pulse := range 6 {
		cueStart := 40 + pulse*160
		stackStart := 100 + pulse*160
		for i := range 12 {
			data.Plugins[0].CPUSeries[cueStart+i] = 10
			data.Plugins[0].MemorySeries[cueStart+i] = 19 * mb
			data.Plugins[1].CPUSeries[stackStart+i] = 6
			data.Plugins[1].MemorySeries[stackStart+i] = 21 * mb
		}
	}
	for i := range points {
		for _, row := range data.Plugins {
			data.TotalCPUSeries[i] += row.CPUSeries[i]
			data.TotalMemorySeries[i] += row.MemorySeries[i]
		}
	}
	return data
}

func assertAuditPerf1024Chart(t *testing.T, view *ui.Tester, data engineapi.AuditPluginPerfResult) {
	t.Helper()
	title, plotLeft, plotWidth := auditPerfCPUPlot(t, view)
	frame := view.Image()
	plotX := func(index int) int { return int(math.Round(plotLeft + float64(index)*plotWidth/1023)) }
	for _, check := range []struct {
		role       string
		pulse, gap int
	}{
		{"cue", 46, 76}, {"cue", 366, 396}, {"stack", 106, 136}, {"stack", 426, 456},
	} {
		probe := auditPerfBlueLineY
		if check.role == "stack" {
			probe = auditPerfRoseLineY
		}
		pulseY := probe(frame, plotX(check.pulse), int(title.Y+45), int(title.Y+240))
		gapY := probe(frame, plotX(check.gap), int(title.Y+45), int(title.Y+240))
		// At zero, the later Stack stroke can cover Cue's blue baseline.
		// Missing color is valid there; a high colored platform is not.
		if pulseY < 0 || (gapY >= 0 && gapY < pulseY+45) {
			t.Fatalf("%s pulse or zero gap was visually lost at indices %d/%d: y=%d/%d", check.role, check.pulse, check.gap, pulseY, gapY)
		}
	}
	// The pointer is inside the chart but outside its plot at both ends.
	// Hover must clamp to the first or final original timestamp.
	y := title.Y + 100
	view.MoveTo(ui.Point{X: float32(plotLeft - 30), Y: y})
	if !auditPerfViewHasText(view, "时间 "+formatPerfTimeLabel(data.TimestampsMs[0], data.Window)) {
		t.Fatal("left-edge hover did not clamp to the first original sample")
	}
	view.MoveTo(ui.Point{X: float32(plotLeft + plotWidth + 10), Y: y})
	if !auditPerfViewHasText(view, "时间 "+formatPerfTimeLabel(data.TimestampsMs[len(data.TimestampsMs)-1], data.Window)) {
		t.Fatal("right-edge hover did not clamp to the final original sample")
	}
}

func auditPerfRoseLineY(frame *image.RGBA, x, minY, maxY int) int {
	for y := max(minY, frame.Bounds().Min.Y); y < min(maxY, frame.Bounds().Max.Y); y++ {
		pixel := frame.RGBAAt(x, y)
		if pixel.R > 175 && pixel.G < 120 && pixel.B < 130 {
			return y
		}
	}
	return -1
}

// The Cue is active for nearly the whole plotted interval. The 1 ms startup
// and exit boundaries must draw as vertical steps at the two ends. An
// index-spaced chart or linear interpolation instead draws long ramps.
func scenarioAuditPerfCueTimeAxis(t *testing.T) {
	data := auditPerfViewFixture()
	start := data.TimestampsMs[0]
	data.TimestampsMs = []int64{start, start + 1, start + 10001, start + 10002}
	data.BackgroundWindow = nil
	data.Plugins = []engineapi.AuditPluginPerfSeries{{
		ID: "system.cue", Name: "cue", Runtime: "core", Running: false,
		PeakCPUPercent: 10, MemorySupported: true, PeakMemoryBytes: 19 * 1024 * 1024,
		CPUSeries:    []float64{0, 10, 10, 0},
		MemorySeries: []uint64{0, 19 * 1024 * 1024, 19 * 1024 * 1024, 0},
	}}
	d := newFixtureDesktop(t, "audit", "light")
	d.audit.nav.Value = "perf"
	d.live.Events.Close()
	d.audit.Performance.Loaded = true
	d.audit.Performance.Data = data
	view := ui.NewTesterWith(func() { d.view() }, 1280, 820, ui.TesterOptions{})
	t.Cleanup(view.Close)
	view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	proof.Capture(t, view)

	title, plotLeft, plotWidth := auditPerfCPUPlot(t, view)
	frame := view.Image()
	lineY := make([]int, 0, 3)
	for _, fraction := range []float64{0.2, 0.5, 0.8} {
		x := int(math.Round(plotLeft + fraction*plotWidth))
		y := auditPerfBlueLineY(frame, x, int(title.Y+45), int(title.Y+240))
		if y < 0 {
			t.Fatalf("Cue CPU line missing at time fraction %.1f, x=%d", fraction, x)
		}
		lineY = append(lineY, y)
	}
	if math.Abs(float64(lineY[0]-lineY[1])) > 4 || math.Abs(float64(lineY[2]-lineY[1])) > 4 {
		t.Fatalf("Cue CPU timeline is not a high plateau between 1 ms boundaries: y=%v", lineY)
	}
	lowY := lineY[1] + int(math.Round((10.0/11.5)*float64(perfChartH-perfChartPadT-perfChartPadB)))
	for _, edge := range []struct {
		name string
		x    int
	}{
		{"start", int(math.Round(plotLeft))},
		{"exit", int(math.Round(plotLeft + plotWidth))},
	} {
		if !auditPerfBlueAt(frame, edge.x, lineY[1]) || !auditPerfBlueAt(frame, edge.x, lowY) {
			t.Fatalf("Cue %s boundary has no vertical active-to-zero line at x=%d, y=%d..%d", edge.name, edge.x, lineY[1], lowY)
		}
	}
}

func auditPerfBlueLineY(frame *image.RGBA, x, minY, maxY int) int {
	for y := max(minY, frame.Bounds().Min.Y); y < min(maxY, frame.Bounds().Max.Y); y++ {
		pixel := frame.RGBAAt(x, y)
		if auditPerfIsBlue(pixel.R, pixel.G, pixel.B) {
			return y
		}
	}
	return -1
}

func auditPerfBlueAt(frame *image.RGBA, x, y int) bool {
	for dx := -2; dx <= 2; dx++ {
		for dy := -2; dy <= 2; dy++ {
			px, py := x+dx, y+dy
			if !image.Pt(px, py).In(frame.Bounds()) {
				continue
			}
			pixel := frame.RGBAAt(px, py)
			if auditPerfIsBlue(pixel.R, pixel.G, pixel.B) {
				return true
			}
		}
	}
	return false
}

func auditPerfIsBlue(red, green, blue uint8) bool {
	return int(blue)-int(red) > 90 && int(blue)-int(green) > 65
}

func auditPerfViewHasText(view *ui.Tester, fragment string) bool {
	for _, line := range view.Texts() {
		if strings.Contains(line, fragment) {
			return true
		}
	}
	return false
}

func auditPerfTextFollowsBefore(lines []string, start, middle, end string) bool {
	started := false
	for _, line := range lines {
		if strings.Contains(line, start) {
			started = true
			continue
		}
		if started && strings.Contains(line, end) {
			return false
		}
		if started && strings.Contains(line, middle) {
			return true
		}
	}
	return false
}

func auditPerfViewFixture() engineapi.AuditPluginPerfResult {
	const mb = 1024 * 1024
	started := int64(1796600000000)
	return engineapi.AuditPluginPerfResult{
		Window: "1h", SampleIntervalMs: 5000, GeneratedMs: started + 120000,
		TimestampsMs:    []int64{started, started + 5000, started + 10000},
		TotalCPUPercent: 1.2, PeakCPUPercent: 4.0,
		TotalMemoryBytes: 34 * mb, PeakMemoryBytes: 41 * mb,
		TotalCPUSeries: []float64{2.0, 3.0, 1.2}, TotalMemorySeries: []uint64{32 * mb, 41 * mb, 34 * mb},
		Plugins: []engineapi.AuditPluginPerfSeries{
			{ID: "system.unicd", Name: "unicd", Runtime: "core", Running: true, PID: 1001,
				CurrentCPUPercent: 1.2, AvgCPUPercent: 1.0, PeakCPUPercent: 2.3,
				MemorySupported: true, CurrentMemoryBytes: 34 * mb, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 41 * mb,
				CPUSeries: []float64{1.0, 2.3, 1.2}, MemorySeries: []uint64{32 * mb, 41 * mb, 34 * mb}},
			{ID: "system.cue", Name: "cue", Runtime: "core", Running: false,
				CurrentCPUPercent: 0, AvgCPUPercent: 0.7, PeakCPUPercent: 3.5,
				MemorySupported: true, CurrentMemoryBytes: 0, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 19 * mb,
				CPUSeries: []float64{0, 3.5, 0}, MemorySeries: []uint64{0, 19 * mb, 0}},
			{ID: "system.stack", Name: "stack", Runtime: "core", Running: false,
				CurrentCPUPercent: 0, AvgCPUPercent: 0.8, PeakCPUPercent: 2.8,
				MemorySupported: true, CurrentMemoryBytes: 0, AvgMemoryBytes: 17 * mb, PeakMemoryBytes: 21 * mb,
				CPUSeries: []float64{0, 2.8, 0}, MemorySeries: []uint64{0, 21 * mb, 0}},
		},
		BackgroundWindow: &engineapi.AuditBackgroundPerfWindow{
			Status: "completed", StartedAtMs: started, EndedAtMs: started + 60000,
			DurationMs: 60000, SampleCount: 12,
			TotalAvgCPUPercent: 2.3, TotalPeakCPUPercent: 4.1,
			TotalAvgMemoryBytes: 60 * mb, TotalPeakMemoryBytes: 72 * mb,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 12, AvgCPUPercent: 1.0, PeakCPUPercent: 2.1, MemorySupported: true, AvgMemoryBytes: 30 * mb, PeakMemoryBytes: 34 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 12, AvgCPUPercent: 0.8, PeakCPUPercent: 1.4, MemorySupported: true, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 19 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 12, AvgCPUPercent: 0.5, PeakCPUPercent: 0.6, MemorySupported: true, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 19 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 1, Activations: 1, AvgCPUPercent: 1.6, PeakCPUPercent: 3.5, MemorySupported: true, AvgMemoryBytes: 18 * mb, PeakMemoryBytes: 19 * mb},
				{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 1, Activations: 1, AvgCPUPercent: 1.2, PeakCPUPercent: 2.8, MemorySupported: true, AvgMemoryBytes: 20 * mb, PeakMemoryBytes: 21 * mb},
			},
		},
	}
}
