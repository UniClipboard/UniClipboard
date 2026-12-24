package desktopui

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func sampleAuditPerfData() engineapi.AuditPluginPerfResult {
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

	return engineapi.AuditPluginPerfResult{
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
		Plugins: []engineapi.AuditPluginPerfSeries{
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
			d := newFixtureDesktop(t, "audit", theme)
			d.audit.nav.Value = "perf"
			d.live.Events.Close()
			d.audit.Performance.Loaded = true
			d.audit.Performance.Data = sampleAuditPerfData()

			tt := ui.NewTesterWith(func() { d.view() }, 1280, 820, ui.TesterOptions{Dark: theme == "dark"})

			t.Cleanup(tt.Close)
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
			if err := tt.Focus("当前内存"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			if !d.audit.perf.sortAsc || !tt.Focused("当前内存") {
				t.Fatal("keyboard sort did not change order while retaining focus")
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

func sampleAuditPerfSeededData(base time.Time) (engineapi.AuditPluginPerfResult, engineapi.AuditBackgroundPerfResult) {
	const mb = uint64(1024 * 1024)
	const pts = 25
	ts := make([]int64, pts)
	for i := range pts {
		ts[i] = base.Add(-time.Duration(pts-1-i) * time.Hour).UnixMilli()
	}

	guiCPU := []float64{3.4, 2.8, 0, 0, 0, 0, 2.1, 0, 0, 0, 0, 0, 0, 0, 0, 3.2, 4.1, 0, 0, 2.7, 3.5, 0, 0, 0, 2.9}
	guiMem := []uint64{122 * mb, 119 * mb, 0, 0, 0, 0, 115 * mb, 0, 0, 0, 0, 0, 0, 0, 0, 128 * mb, 136 * mb, 0, 0, 114 * mb, 121 * mb, 0, 0, 0, 118 * mb}
	unicdCPU := []float64{1.4, 1.1, 1.0, 1.6, 1.2, 0.9, 1.1, 0.6, 0.5, 0.5, 0.4, 0.5, 0.6, 0.5, 0.8, 1.5, 1.8, 1.4, 1.2, 1.1, 1.3, 0.9, 0.8, 1.0, 1.2}
	unicdMem := []uint64{39 * mb, 38 * mb, 37 * mb, 41 * mb, 38 * mb, 37 * mb, 37 * mb, 35 * mb, 35 * mb, 34 * mb, 34 * mb, 35 * mb, 35 * mb, 35 * mb, 36 * mb, 40 * mb, 42 * mb, 40 * mb, 39 * mb, 38 * mb, 39 * mb, 36 * mb, 36 * mb, 37 * mb, 39 * mb}
	helperCPU := []float64{0.5, 0.4, 0.3, 0.4, 0.3, 0.3, 0.4, 0.2, 0.2, 0.2, 0.1, 0.2, 0.2, 0.2, 0.3, 0.5, 0.6, 0.4, 0.4, 0.3, 0.4, 0.3, 0.3, 0.3, 0.4}
	helperMem := []uint64{16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 15 * mb, 15 * mb, 15 * mb, 15 * mb, 15 * mb, 15 * mb, 16 * mb, 16 * mb, 17 * mb, 17 * mb, 17 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb}
	qpCPU := []float64{0.3, 0.2, 0.2, 0.3, 0.2, 0.2, 0.2, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.2, 0.3, 0.4, 0.3, 0.2, 0.2, 0.3, 0.2, 0.2, 0.2, 0.3}
	qpMem := []uint64{11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 11 * mb, 11 * mb, 12 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb}
	ocrCPU := []float64{0.8, 0.5, 0.2, 2.4, 0.4, 0.2, 0.6, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.2, 1.4, 3.8, 0.6, 0.4, 1.2, 0.9, 0.3, 0.2, 0.4, 0.7}
	ocrMem := []uint64{26 * mb, 24 * mb, 22 * mb, 34 * mb, 23 * mb, 22 * mb, 25 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 21 * mb, 28 * mb, 42 * mb, 25 * mb, 24 * mb, 27 * mb, 26 * mb, 22 * mb, 22 * mb, 23 * mb, 25 * mb}
	stackCPU := []float64{0, 0, 0, 2.8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2.4, 0, 0, 0, 0, 0, 0, 0}
	stackMem := []uint64{0, 0, 0, 34 * mb, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 31 * mb, 0, 0, 0, 0, 0, 0, 0}
	luaCPU := []float64{0.2, 0.3, 0.1, 0.4, 0.1, 0.1, 0.2, 0, 0, 0, 0, 0, 0, 0, 0.1, 0.3, 0.5, 0.2, 0.1, 0.2, 0.3, 0.1, 0.1, 0.1, 0.2}
	biCPU := []float64{0.1, 0.1, 0.1, 0.2, 0.1, 0.1, 0.1, 0, 0, 0, 0, 0, 0, 0, 0.1, 0.2, 0.2, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1}

	totCPU := make([]float64, pts)
	totMem := make([]uint64, pts)
	for i := range pts {
		totCPU[i] = guiCPU[i] + unicdCPU[i] + helperCPU[i] + qpCPU[i] + ocrCPU[i] + stackCPU[i] + luaCPU[i] + biCPU[i]
		totMem[i] = guiMem[i] + unicdMem[i] + helperMem[i] + qpMem[i] + ocrMem[i] + stackMem[i]
	}

	s1Start := base.Add(-22*time.Hour - 50*time.Minute).UnixMilli()
	s1End := base.Add(-19 * time.Hour).UnixMilli()
	s2Start := base.Add(-17*time.Hour - 15*time.Minute).UnixMilli()
	s2End := base.Add(-9*time.Hour - 15*time.Minute).UnixMilli()
	s3Start := base.Add(-7*time.Hour - 40*time.Minute).UnixMilli()
	s3End := base.Add(-5*time.Hour - 58*time.Minute).UnixMilli()
	s4Start := base.Add(-3*time.Hour - 10*time.Minute).UnixMilli()
	s4End := base.Add(-20 * time.Minute).UnixMilli()

	sessions := []engineapi.AuditBackgroundPerfWindow{
		{
			Status: "completed", StartedAtMs: s1Start, EndedAtMs: s1End, DurationMs: s1End - s1Start, SampleCount: 2760,
			TotalAvgCPUPercent: 1.6, TotalPeakCPUPercent: 8.6, TotalAvgMemoryBytes: 64 * mb, TotalPeakMemoryBytes: 75 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 2760, AvgCPUPercent: 1.1, PeakCPUPercent: 6.4, MemorySupported: true, AvgMemoryBytes: 37 * mb, PeakMemoryBytes: 44 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 2760, AvgCPUPercent: 0.3, PeakCPUPercent: 1.5, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 2760, AvgCPUPercent: 0.2, PeakCPUPercent: 1.1, MemorySupported: true, AvgMemoryBytes: 11 * mb, PeakMemoryBytes: 14 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 27, Activations: 9, AvgCPUPercent: 2.1, PeakCPUPercent: 5.2, MemorySupported: true, AvgMemoryBytes: 20 * mb, PeakMemoryBytes: 23 * mb},
				{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 80, Activations: 2, AvgCPUPercent: 2.8, PeakCPUPercent: 7.4, MemorySupported: true, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 38 * mb},
			},
		},
		{
			Status: "completed", StartedAtMs: s2Start, EndedAtMs: s2End, DurationMs: s2End - s2Start, SampleCount: 5760,
			TotalAvgCPUPercent: 0.8, TotalPeakCPUPercent: 3.1, TotalAvgMemoryBytes: 60 * mb, TotalPeakMemoryBytes: 65 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 5760, AvgCPUPercent: 0.5, PeakCPUPercent: 2.2, MemorySupported: true, AvgMemoryBytes: 34 * mb, PeakMemoryBytes: 38 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 5760, AvgCPUPercent: 0.2, PeakCPUPercent: 0.6, MemorySupported: true, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 16 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 5760, AvgCPUPercent: 0.1, PeakCPUPercent: 0.4, MemorySupported: true, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 11 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 6, Activations: 2, AvgCPUPercent: 0.9, PeakCPUPercent: 1.6, MemorySupported: true, AvgMemoryBytes: 18 * mb, PeakMemoryBytes: 19 * mb},
			},
		},
		{
			Status: "interrupted", StartedAtMs: s3Start, EndedAtMs: s3End, DurationMs: s3End - s3Start, SampleCount: 1224,
			TotalAvgCPUPercent: 2.2, TotalPeakCPUPercent: 7.9, TotalAvgMemoryBytes: 66 * mb, TotalPeakMemoryBytes: 72 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 1224, AvgCPUPercent: 1.5, PeakCPUPercent: 5.8, MemorySupported: true, AvgMemoryBytes: 39 * mb, PeakMemoryBytes: 43 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 1224, AvgCPUPercent: 0.4, PeakCPUPercent: 1.3, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 1224, AvgCPUPercent: 0.3, PeakCPUPercent: 1.0, MemorySupported: true, AvgMemoryBytes: 11 * mb, PeakMemoryBytes: 12 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 15, Activations: 5, AvgCPUPercent: 1.7, PeakCPUPercent: 3.9, MemorySupported: true, AvgMemoryBytes: 19 * mb, PeakMemoryBytes: 22 * mb},
				{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 62, Activations: 2, AvgCPUPercent: 2.4, PeakCPUPercent: 6.1, MemorySupported: true, AvgMemoryBytes: 31 * mb, PeakMemoryBytes: 35 * mb},
			},
		},
		{
			Status: "completed", StartedAtMs: s4Start, EndedAtMs: s4End, DurationMs: s4End - s4Start, SampleCount: 2040,
			TotalAvgCPUPercent: 1.3, TotalPeakCPUPercent: 5.4, TotalAvgMemoryBytes: 62 * mb, TotalPeakMemoryBytes: 68 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 2040, AvgCPUPercent: 0.8, PeakCPUPercent: 3.9, MemorySupported: true, AvgMemoryBytes: 36 * mb, PeakMemoryBytes: 40 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 2040, AvgCPUPercent: 0.3, PeakCPUPercent: 0.9, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 17 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 2040, AvgCPUPercent: 0.2, PeakCPUPercent: 0.8, MemorySupported: true, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 12 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 6, Activations: 2, AvgCPUPercent: 1.5, PeakCPUPercent: 2.8, MemorySupported: true, AvgMemoryBytes: 19 * mb, PeakMemoryBytes: 21 * mb},
			},
		},
	}

	summary := engineapi.AuditBackgroundPerfWindow{
		Status: "summary", StartedAtMs: s1Start, EndedAtMs: s4End,
		DurationMs:  (s1End - s1Start) + (s2End - s2Start) + (s3End - s3Start) + (s4End - s4Start),
		SampleCount: 11784, TotalAvgCPUPercent: 1.3, TotalPeakCPUPercent: 8.6,
		TotalAvgMemoryBytes: 62 * mb, TotalPeakMemoryBytes: 75 * mb, MemorySupported: true,
		Processes: []engineapi.AuditBackgroundPerfProcess{
			{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 11784, AvgCPUPercent: 0.8, PeakCPUPercent: 6.4, MemorySupported: true, AvgMemoryBytes: 36 * mb, PeakMemoryBytes: 44 * mb},
			{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 11784, AvgCPUPercent: 0.3, PeakCPUPercent: 1.5, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb},
			{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 11784, AvgCPUPercent: 0.2, PeakCPUPercent: 1.1, MemorySupported: true, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 14 * mb},
		},
		OnDemand: []engineapi.AuditBackgroundPerfProcess{
			{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 54, Activations: 18, AvgCPUPercent: 1.8, PeakCPUPercent: 5.2, MemorySupported: true, AvgMemoryBytes: 19 * mb, PeakMemoryBytes: 23 * mb},
			{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 142, Activations: 4, AvgCPUPercent: 2.6, PeakCPUPercent: 7.4, MemorySupported: true, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 38 * mb},
		},
	}

	perf := engineapi.AuditPluginPerfResult{
		Window: "24h", SampleIntervalMs: 5000, GeneratedMs: base.UnixMilli(),
		TimestampsMs: ts, TotalCPUPercent: 5.8, PeakCPUPercent: 15.6,
		TotalMemoryBytes: 209 * mb, PeakMemoryBytes: 242 * mb,
		TotalCPUSeries: totCPU, TotalMemorySeries: totMem,
		Plugins: []engineapi.AuditPluginPerfSeries{
			{ID: "system.gui", Name: "gui", Runtime: "core", PID: 48210, Running: true, CurrentCPUPercent: 2.9, AvgCPUPercent: 2.4, PeakCPUPercent: 11.4, CPUSharePercent: 50, MemorySupported: true, CurrentMemoryBytes: 118 * mb, AvgMemoryBytes: 112 * mb, PeakMemoryBytes: 143 * mb, CPUSeries: guiCPU, MemorySeries: guiMem},
			{ID: "system.unicd", Name: "unicd", Runtime: "core", PID: 1024, Running: true, CurrentCPUPercent: 1.2, AvgCPUPercent: 0.9, PeakCPUPercent: 6.4, CPUSharePercent: 21, MemorySupported: true, CurrentMemoryBytes: 39 * mb, AvgMemoryBytes: 36 * mb, PeakMemoryBytes: 44 * mb, CPUSeries: unicdCPU, MemorySeries: unicdMem},
			{ID: "ext.ocr", Name: "OCR 文字识别", Runtime: "proc", PID: 29411, Running: true, CurrentCPUPercent: 0.7, AvgCPUPercent: 0.6, PeakCPUPercent: 9.2, CPUSharePercent: 12, MemorySupported: true, CurrentMemoryBytes: 25 * mb, AvgMemoryBytes: 22 * mb, PeakMemoryBytes: 51 * mb, CPUSeries: ocrCPU, MemorySeries: ocrMem},
			{ID: "system.helper", Name: "helper", Runtime: "core", PID: 1089, Running: true, CurrentCPUPercent: 0.4, AvgCPUPercent: 0.3, PeakCPUPercent: 1.5, CPUSharePercent: 7, MemorySupported: true, CurrentMemoryBytes: 16 * mb, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb, CPUSeries: helperCPU, MemorySeries: helperMem},
			{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", PID: 1120, Running: true, CurrentCPUPercent: 0.3, AvgCPUPercent: 0.2, PeakCPUPercent: 1.1, CPUSharePercent: 5, MemorySupported: true, CurrentMemoryBytes: 11 * mb, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 14 * mb, CPUSeries: qpCPU, MemorySeries: qpMem},
			{ID: "system.stack", Name: "stack", Runtime: "core", Running: false, CurrentCPUPercent: 0, AvgCPUPercent: 0.4, PeakCPUPercent: 7.4, CPUSharePercent: 0, MemorySupported: true, CurrentMemoryBytes: 0, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 38 * mb, CPUSeries: stackCPU, MemorySeries: stackMem},
			{ID: "lua.linkpreview", Name: "链接预览增强", Runtime: "lua", Running: true, CurrentCPUPercent: 0.2, AvgCPUPercent: 0.15, PeakCPUPercent: 2.1, CPUSharePercent: 3, MemorySupported: false, CPUSeries: luaCPU},
			{ID: "builtin.code", Name: "代码片段识别", Runtime: "builtin", Running: true, CurrentCPUPercent: 0.1, AvgCPUPercent: 0.08, PeakCPUPercent: 0.9, CPUSharePercent: 2, MemorySupported: false, CPUSeries: biCPU},
		},
		BackgroundWindow: &sessions[len(sessions)-1],
	}
	return perf, engineapi.AuditBackgroundPerfResult{Summary: &summary, Sessions: sessions}
}

func TestAuditPerfSeededEvidence(t *testing.T) {
	base := time.Date(2026, 12, 8, 17, 0, 0, 0, time.Local)
	perf, bg := sampleAuditPerfSeededData(base)
	d := newFixtureDesktop(t, "audit", "light")
	d.audit.nav.Value = "perf"
	d.audit.perf.window = "24h"
	d.live.Events.Close()
	d.audit.Performance.Loaded = true
	d.audit.Performance.Data = perf
	d.audit.Performance.BackgroundLoaded = true
	d.audit.Performance.Background = bg
	d.audit.perf.backgroundSelection = "summary"

	tt := ui.NewTesterWith(func() { d.view() }, 1360, 880, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

	// Verify seeded timeline blocks and summary toggle work interactively.
	if err := tt.Click("最近时段"); err != nil {
		t.Fatalf("click 最近时段: %v", err)
	}
	if d.audit.perf.backgroundSelection == "summary" || d.audit.perf.backgroundSelection == "" {
		t.Fatal("expected 最近时段 to select latest session")
	}
	if err := tt.Click("全部汇总 (4)"); err != nil {
		t.Fatalf("click 全部汇总: %v", err)
	}
	if d.audit.perf.backgroundSelection != "summary" {
		t.Fatalf("expected summary selection, got %q", d.audit.perf.backgroundSelection)
	}

	// The timeline tooltip must float without moving the hovered session.
	const completed = "23:45 · 最近完整时段"
	target, ok := tt.AccessByRole(ui.RoleButton, completed)
	if !ok || target.Offscreen {
		t.Fatal("completed timeline session is missing")
	}
	idle := tt.Image()
	tt.MoveTo(target.Bounds.Center())
	var tooltip bool
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleTooltip && !node.Offscreen {
			tooltip = true
			break
		}
	}
	after, _ := tt.AccessByRole(ui.RoleButton, completed)
	if !tooltip || after.Bounds != target.Bounds {
		t.Fatal("hover must show a tooltip without moving the timeline session")
	}
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	if !bytes.Equal(idle.Pix, tt.Image().Pix) {
		t.Fatal("moving off the timeline did not restore the original pixels")
	}

	outDir := os.Getenv("UNIC_AUDIT_PERF_EVIDENCE_DIR")
	if outDir == "" {
		return
	}
	framesDir := filepath.Join(outDir, "frames")
	if err := os.MkdirAll(framesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	savePNG := func(path string, v *ui.Tester) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, v.Image()); err != nil {
			t.Fatal(err)
		}
	}

	frameIdx := 0
	capture := func(v *ui.Tester, count int) {
		for range count {
			savePNG(filepath.Join(framesDir, fmt.Sprintf("frame_%04d.png", frameIdx)), v)
			frameIdx++
		}
	}

	// 1. Light mode top screenshot + hold frames
	savePNG(filepath.Join(outDir, "audit-perf-light-top.png"), tt)
	capture(tt, 28)

	// 2. Hover & click overnight session (23:45 · 最近完整时段) on timeline
	if node, ok := tt.AccessByRole(ui.RoleButton, "23:45 · 最近完整时段"); ok {
		cx := node.Bounds.X + node.Bounds.W/2
		cy := node.Bounds.Y + node.Bounds.H/2
		tt.MoveTo(ui.Point{X: cx, Y: cy})
		capture(tt, 20)
		_ = tt.Click("23:45 · 最近完整时段")
		capture(tt, 28)
	}

	// 3. Hover & click interrupted session (09:20 · 采集中断)
	if node, ok := tt.AccessByRole(ui.RoleButton, "09:20 · 采集中断"); ok {
		cx := node.Bounds.X + node.Bounds.W/2
		cy := node.Bounds.Y + node.Bounds.H/2
		tt.MoveTo(ui.Point{X: cx, Y: cy})
		capture(tt, 18)
		_ = tt.Click("09:20 · 采集中断")
		capture(tt, 26)
	}

	// 4. Return to all-periods summary
	_ = tt.Click("全部汇总 (4)")
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	capture(tt, 20)

	// 5. Smooth scroll down to Trend Charts + Ranking Table
	for range 20 {
		tt.Scroll(ui.Point{X: 760, Y: 440}, 0, 48)
		capture(tt, 2)
	}
	savePNG(filepath.Join(outDir, "audit-perf-light-bottom.png"), tt)
	capture(tt, 24)

	// 6. Hover across CPU Trend Chart to show crosshair & tooltip
	var cpuTitle ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Name == "CPU 占用趋势 (%)" {
			cpuTitle = n.Bounds
			break
		}
	}
	if cpuTitle.W > 0 {
		for step := range 10 {
			x := cpuTitle.X + 60 + float32(step)*38
			y := cpuTitle.Y + 115
			tt.MoveTo(ui.Point{X: x, Y: y})
			capture(tt, 4)
		}
	}

	// 7. Click legend chip to focus OCR 文字识别
	_ = tt.Click("聚焦 OCR 文字识别")
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	capture(tt, 24)
	_ = tt.Click("聚焦 OCR 文字识别")
	capture(tt, 14)

	// 8. Click 当前内存 sort header
	_ = tt.Click("当前内存")
	capture(tt, 24)

	// 9. Dark mode top & bottom screenshots + video pan
	dDark := newFixtureDesktop(t, "audit", "dark")
	dDark.audit.nav.Value = "perf"
	dDark.audit.perf.window = "24h"
	dDark.audit.Performance.Loaded = true
	dDark.audit.Performance.Data = perf
	dDark.audit.Performance.BackgroundLoaded = true
	dDark.audit.Performance.Background = bg
	dDark.audit.perf.backgroundSelection = "summary"
	ttDark := ui.NewTesterWith(func() { dDark.view() }, 1360, 880, ui.TesterOptions{Dark: true})
	t.Cleanup(ttDark.Close)
	ttDark.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

	savePNG(filepath.Join(outDir, "audit-perf-dark-top.png"), ttDark)
	capture(ttDark, 28)
	for range 20 {
		ttDark.Scroll(ui.Point{X: 760, Y: 440}, 0, 48)
		capture(ttDark, 2)
	}
	savePNG(filepath.Join(outDir, "audit-perf-dark-bottom.png"), ttDark)
	capture(ttDark, 28)
}
