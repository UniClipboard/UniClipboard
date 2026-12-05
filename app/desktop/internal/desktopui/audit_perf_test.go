package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/engine"
)

func sampleAuditPerfData() engine.AuditPluginPerfResult {
	now := time.Now()
	const pts = 24
	ts := make([]int64, pts)
	for i := range pts {
		ts[i] = now.Add(-time.Duration((pts-1-i)*2) * time.Minute).UnixMilli()
	}
	ocrCPU := []float64{1.2, 1.8, 2.4, 1.9, 3.1, 4.8, 2.2, 1.7, 2.5, 6.2, 3.4, 2.1, 1.8, 2.0, 2.9, 5.4, 3.0, 2.3, 1.9, 2.7, 3.5, 2.6, 2.1, 2.4}
	ocrMem := make([]uint64, pts)
	wtCPU := []float64{0.6, 0.7, 0.8, 0.7, 0.9, 1.1, 0.8, 0.7, 0.8, 1.4, 1.0, 0.8, 0.7, 0.8, 0.9, 1.2, 0.9, 0.8, 0.7, 0.9, 1.0, 0.9, 0.8, 0.9}
	wtMem := make([]uint64, pts)
	prevCPU := []float64{0.8, 1.1, 1.5, 1.2, 1.8, 2.2, 1.4, 1.1, 1.6, 2.8, 1.9, 1.3, 1.2, 1.4, 1.7, 2.4, 1.6, 1.4, 1.2, 1.5, 1.8, 1.5, 1.4, 1.6}
	secCPU := []float64{0.4, 0.5, 0.6, 0.5, 0.7, 0.8, 0.5, 0.4, 0.6, 0.9, 0.7, 0.5, 0.5, 0.6, 0.7, 0.8, 0.6, 0.5, 0.5, 0.6, 0.7, 0.6, 0.5, 0.7}

	totCPU := make([]float64, pts)
	totMem := make([]uint64, pts)
	for i := range pts {
		ocrMem[i] = uint64((58 + i%8) * 1024 * 1024)
		wtMem[i] = uint64((36 + i%5) * 1024 * 1024)
		totCPU[i] = ocrCPU[i] + wtCPU[i] + prevCPU[i] + secCPU[i]
		totMem[i] = ocrMem[i] + wtMem[i]
	}

	return engine.AuditPluginPerfResult{
		Window:            "1h",
		SampleIntervalMs:  5000,
		GeneratedMs:       now.UnixMilli(),
		TimestampsMs:      ts,
		TotalCPUPercent:   5.6,
		PeakCPUPercent:    11.3,
		TotalMemoryBytes:  104 * 1024 * 1024,
		PeakMemoryBytes:   112 * 1024 * 1024,
		TotalCPUSeries:    totCPU,
		TotalMemorySeries: totMem,
		Plugins: []engine.AuditPluginPerfSeries{
			{
				ID: "system.gui", Name: "gui", Runtime: "core", PID: 48102, Running: true,
				CurrentCPUPercent: 2.1, AvgCPUPercent: 1.9, PeakCPUPercent: 4.5, CPUSharePercent: 25,
				MemorySupported: true, CurrentMemoryBytes: 56 * 1024 * 1024, AvgMemoryBytes: 54 * 1024 * 1024, PeakMemoryBytes: 60 * 1024 * 1024, MemorySharePercent: 28,
				CPUSeries: prevCPU, MemorySeries: ocrMem,
			},
			{
				ID: "system.unicd", Name: "unicd", Runtime: "core", PID: 48001, Running: true,
				CurrentCPUPercent: 1.4, AvgCPUPercent: 1.2, PeakCPUPercent: 3.2, CPUSharePercent: 17,
				MemorySupported: true, CurrentMemoryBytes: 32 * 1024 * 1024, AvgMemoryBytes: 30 * 1024 * 1024, PeakMemoryBytes: 35 * 1024 * 1024, MemorySharePercent: 16,
				CPUSeries: wtCPU, MemorySeries: wtMem,
			},
			{
				ID: "system.helper", Name: "helper", Runtime: "core", PID: 48050, Running: true,
				CurrentCPUPercent: 0.4, AvgCPUPercent: 0.3, PeakCPUPercent: 0.9, CPUSharePercent: 5,
				MemorySupported: true, CurrentMemoryBytes: 18 * 1024 * 1024, AvgMemoryBytes: 17 * 1024 * 1024, PeakMemoryBytes: 20 * 1024 * 1024, MemorySharePercent: 9,
				CPUSeries: secCPU, MemorySeries: wtMem,
			},
			{
				ID: "ext.ocr", Name: "OCR 文字识别", Runtime: "proc", PID: 48210, Running: true,
				CurrentCPUPercent: 2.4, AvgCPUPercent: 2.6, PeakCPUPercent: 6.2, CPUSharePercent: 29,
				MemorySupported: true, CurrentMemoryBytes: 64 * 1024 * 1024, AvgMemoryBytes: 62 * 1024 * 1024, PeakMemoryBytes: 66 * 1024 * 1024, MemorySharePercent: 32,
				Calls: 42, CPUSeries: ocrCPU, MemorySeries: ocrMem,
			},
			{
				ID: "builtin.preview", Name: "智能预览", Runtime: "builtin", Running: true,
				CurrentCPUPercent: 1.2, AvgCPUPercent: 1.1, PeakCPUPercent: 2.4, CPUSharePercent: 14,
				MemorySupported: false, Calls: 215, CPUSeries: prevCPU,
			},
			{
				ID: "ext.wetype", Name: "微信输入法同步", Runtime: "proc", PID: 48244, Running: true,
				CurrentCPUPercent: 0.8, AvgCPUPercent: 0.8, PeakCPUPercent: 1.4, CPUSharePercent: 10,
				MemorySupported: true, CurrentMemoryBytes: 30 * 1024 * 1024, AvgMemoryBytes: 29 * 1024 * 1024, PeakMemoryBytes: 32 * 1024 * 1024, MemorySharePercent: 15,
				Calls: 118, CPUSeries: wtCPU, MemorySeries: wtMem,
			},
		},
	}
}

func TestAuditPerfSchemeAView(t *testing.T) {
	shotDir := os.Getenv("UNIC_AUDIT_PERF_SCREENSHOT_DIR")
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDemo("audit", theme)
			d.audit.tabNav.Value = "perf"
			d.audit.nav.Value = "perf"
			d.audit.perf.loaded = true
			d.audit.perf.data = sampleAuditPerfData()

			tt := ui.NewTesterWith(d.view, 1280, 820, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			// Verify Scheme A header, KPI cards, trend charts, and ranking table render cleanly.
			if _, ok := tt.AccessByRole(ui.RoleRegion, "插件性能统计"); !ok {
				t.Fatal("expected 插件性能统计 region")
			}

			// Clicking a legend chip focuses that series; clicking again clears focus.
			if _, ok := tt.AccessByRole(ui.RoleButton, "聚焦 OCR 文字识别"); !ok {
				t.Fatal("expected 聚焦 OCR 文字识别 legend chip")
			}
			if err := tt.Click("聚焦 OCR 文字识别"); err != nil {
				t.Fatalf("click legend focus: %v", err)
			}
			if d.audit.perf.focusedSeries != "ext.ocr" {
				t.Fatalf("expected focusedSeries=ext.ocr, got %q", d.audit.perf.focusedSeries)
			}
			if err := tt.Click("聚焦 OCR 文字识别"); err != nil {
				t.Fatalf("click legend unfocus: %v", err)
			}
			if d.audit.perf.focusedSeries != "" {
				t.Fatalf("expected focusedSeries cleared, got %q", d.audit.perf.focusedSeries)
			}

			// Clicking a table sort header toggles sort column & direction.
			if _, ok := tt.AccessByRole(ui.RoleButton, "当前内存"); !ok {
				t.Fatal("expected 当前内存 sort header")
			}
			if err := tt.Click("当前内存"); err != nil {
				t.Fatalf("click mem sort header: %v", err)
			}
			if d.audit.perf.sortCol != "mem" || d.audit.perf.sortAsc {
				t.Fatalf("expected sortCol=mem desc, got col=%q asc=%v", d.audit.perf.sortCol, d.audit.perf.sortAsc)
			}
			// Reset sort back to default CPU desc before optional screenshot capture.
			if err := tt.Click("当前 CPU"); err != nil {
				t.Fatalf("click cpu sort header: %v", err)
			}

			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatal(err)
				}
				img := tt.Image()
				out := filepath.Join(shotDir, "audit-perf-"+theme+".png")
				f, err := os.Create(out)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
