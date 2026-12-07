package desktopui

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
)

// Failure inventory: an exited Cue disappears or retains current usage;
// background totals include GUI or Cue; the on-demand section is lost;
// narrow layout clips the summary; translated labels or empty state vanish.
// This renders the production view with mygo's software tester only.
func scenarioAuditPerfView(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, language := range []struct {
			code, heading, completed, resident, onDemand, exited string
		}{
			{"zh-CN", "无 GUI 时的后台性能", "最近完整时段", "后台常驻进程", "期间按需运行的进程", "已退出"},
			{"en", "Background performance without GUI", "Latest completed period", "Resident background processes", "On-demand processes during this period", "Exited"},
			{"ru", "Производительность в фоне без GUI", "Последний завершённый период", "Постоянные фоновые процессы", "Процессы по запросу за этот период", "Завершён"},
		} {
			for _, size := range []struct {
				name          string
				width, height int
			}{
				{"wide", 1280, 820}, {"narrow", 760, 600},
			} {
				t.Run(theme+"/"+language.code+"/"+size.name, func(t *testing.T) {
					d := newDemo("audit", theme)
					d.language = language.code
					d.audit.nav.Value = "perf"
					d.audit.perf.loaded = true
					d.audit.perf.data = auditPerfViewFixture()
					view := ui.NewTesterWith(d.view, size.width, size.height, ui.TesterOptions{Dark: theme == "dark"})
					view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
					proof.Capture(t, view)

					if _, ok := view.AccessByRole(ui.RoleRegion, language.heading); !ok {
						t.Fatalf("background region missing for %s", language.code)
					}
					for _, want := range []string{language.completed, language.resident, language.onDemand, language.exited, "Cue"} {
						if !auditPerfViewHasText(view, want) {
							t.Fatalf("missing %q in %s/%s", want, language.code, size.name)
						}
					}
					if auditPerfViewHasText(view, "GUI · active") {
						t.Fatal("GUI appeared in background process summary")
					}
					view.Scroll(float32(size.width)/2, float32(size.height)/2, 0, 420)
				})
			}
		}
	}

	t.Run("empty", func(t *testing.T) {
		d := newDemo("audit", "light")
		d.audit.nav.Value = "perf"
		d.audit.perf.loaded = true
		d.audit.perf.data = engine.AuditPluginPerfResult{}
		view := ui.NewTesterWith(d.view, 760, 600, ui.TesterOptions{})
		proof.Capture(t, view)
		if !auditPerfViewHasText(view, "GUI 退出后，服务会采集后台进程。进入此页可查看最近一次后台时段。") {
			t.Fatal("background empty state missing")
		}
	})
	t.Run("cue-lifecycle-time-axis", scenarioAuditPerfCueTimeAxis)
}

// The Cue is active for nearly the whole plotted interval. The 1 ms startup
// and exit boundaries must draw as vertical steps at the two ends. An
// index-spaced chart or linear interpolation instead draws long ramps.
func scenarioAuditPerfCueTimeAxis(t *testing.T) {
	data := auditPerfViewFixture()
	start := data.TimestampsMs[0]
	data.TimestampsMs = []int64{start, start + 1, start + 10001, start + 10002}
	data.BackgroundWindow = nil
	data.Plugins = []engine.AuditPluginPerfSeries{{
		ID: "system.cue", Name: "cue", Runtime: "core", Running: false,
		PeakCPUPercent: 10, MemorySupported: true, PeakMemoryBytes: 19 * 1024 * 1024,
		CPUSeries:    []float64{0, 10, 10, 0},
		MemorySeries: []uint64{0, 19 * 1024 * 1024, 19 * 1024 * 1024, 0},
	}}
	d := newDemo("audit", "light")
	d.audit.nav.Value = "perf"
	d.audit.perf.loaded = true
	d.audit.perf.data = data
	view := ui.NewTesterWith(d.view, 1280, 820, ui.TesterOptions{})
	view.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	proof.Capture(t, view)

	var title ui.Rect
	for _, node := range view.AccessAll() {
		if node.Name == "CPU 占用趋势 (%)" {
			title = node.Bounds
			break
		}
	}
	if title.W <= 0 || title.H <= 0 {
		t.Fatal("CPU trend title is not visible")
	}
	// The production chart occupies the left card. Its plot starts 38 DIPs
	// after the card's 18 DIP inset and ends 12 DIPs before the right edge.
	region, ok := view.AccessByRole(ui.RoleRegion, "插件性能统计")
	if !ok || region.Bounds.W <= 0 {
		t.Fatal("performance chart region is not visible")
	}
	plotLeft := float64(title.X) + float64(perfChartPadL)
	plotWidth := float64(region.Bounds.W)/2 - 36 - float64(perfChartPadL) - float64(perfChartPadR)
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

func auditPerfViewFixture() engine.AuditPluginPerfResult {
	const mb = 1024 * 1024
	started := int64(1796600000000)
	return engine.AuditPluginPerfResult{
		Window: "1h", SampleIntervalMs: 5000, GeneratedMs: started + 120000,
		TimestampsMs:    []int64{started, started + 5000, started + 10000},
		TotalCPUPercent: 1.2, PeakCPUPercent: 4.0,
		TotalMemoryBytes: 34 * mb, PeakMemoryBytes: 41 * mb,
		TotalCPUSeries: []float64{2.0, 3.0, 1.2}, TotalMemorySeries: []uint64{32 * mb, 41 * mb, 34 * mb},
		Plugins: []engine.AuditPluginPerfSeries{
			{ID: "system.unicd", Name: "unicd", Runtime: "core", Running: true, PID: 1001,
				CurrentCPUPercent: 1.2, AvgCPUPercent: 1.0, PeakCPUPercent: 2.3,
				MemorySupported: true, CurrentMemoryBytes: 34 * mb, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 41 * mb,
				CPUSeries: []float64{1.0, 2.3, 1.2}, MemorySeries: []uint64{32 * mb, 41 * mb, 34 * mb}},
			{ID: "system.cue", Name: "cue", Runtime: "core", Running: false,
				CurrentCPUPercent: 0, AvgCPUPercent: 0.7, PeakCPUPercent: 3.5,
				MemorySupported: true, CurrentMemoryBytes: 0, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 19 * mb,
				CPUSeries: []float64{0, 3.5, 0}, MemorySeries: []uint64{0, 19 * mb, 0}},
		},
		BackgroundWindow: &engine.AuditBackgroundPerfWindow{
			Status: "completed", StartedAtMs: started, EndedAtMs: started + 60000,
			DurationMs: 60000, SampleCount: 12,
			TotalAvgCPUPercent: 2.3, TotalPeakCPUPercent: 4.1,
			TotalAvgMemoryBytes: 60 * mb, TotalPeakMemoryBytes: 72 * mb,
			Processes: []engine.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 12, AvgCPUPercent: 1.0, PeakCPUPercent: 2.1, MemorySupported: true, AvgMemoryBytes: 30 * mb, PeakMemoryBytes: 34 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 12, AvgCPUPercent: 0.8, PeakCPUPercent: 1.4, MemorySupported: true, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 19 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 12, AvgCPUPercent: 0.5, PeakCPUPercent: 0.6, MemorySupported: true, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 19 * mb},
			},
			OnDemand: []engine.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 1, Activations: 1, AvgCPUPercent: 1.6, PeakCPUPercent: 3.5, MemorySupported: true, AvgMemoryBytes: 18 * mb, PeakMemoryBytes: 19 * mb},
			},
		},
	}
}
