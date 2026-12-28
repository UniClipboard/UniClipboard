package audit

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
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
			d := performanceFixture(theme)
			d.nav.Value = "perf"

			d.data.Performance.Loaded = true
			d.data.Performance.Data = sampleAuditPerfData()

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
			if d.perf.focusedSeries != "ext.ocr" {
				t.Fatalf("expected focusedSeries=ext.ocr, got %q", d.perf.focusedSeries)
			}
			if err := tt.Click("聚焦 OCR 文字识别"); err != nil {
				t.Fatalf("click legend unfocus: %v", err)
			}
			if d.perf.focusedSeries != "" {
				t.Fatalf("expected focusedSeries cleared, got %q", d.perf.focusedSeries)
			}

			// Clicking a table sort header toggles sort column & direction.
			if _, ok := tt.AccessByRole(ui.RoleButton, "当前内存"); !ok {
				t.Fatal("expected 当前内存 sort header")
			}
			if err := tt.Click("当前内存"); err != nil {
				t.Fatalf("click mem sort header: %v", err)
			}
			if d.perf.sortCol != "mem" || d.perf.sortAsc {
				t.Fatalf("expected sortCol=mem desc, got col=%q asc=%v", d.perf.sortCol, d.perf.sortAsc)
			}
			if err := tt.Focus("当前内存"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			if !d.perf.sortAsc || !tt.Focused("当前内存") {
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

func TestAuditPerfSeededEvidence(t *testing.T) {
	base := time.Date(2026, 12, 8, 17, 0, 0, 0, time.Local)
	perf, bg := fixtures.AuditPerfSeededData(base)
	d := performanceFixture("light")
	d.nav.Value = "perf"
	d.perf.window = "24h"

	d.data.Performance.Loaded = true
	d.data.Performance.Data = perf
	d.data.Performance.BackgroundLoaded = true
	d.data.Performance.Background = bg
	d.perf.backgroundSelection = "summary"

	tt := ui.NewTesterWith(func() { d.view() }, 1360, 880, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

	// Verify seeded timeline blocks and summary toggle work interactively.
	if err := tt.Click("最近时段"); err != nil {
		t.Fatalf("click 最近时段: %v", err)
	}
	if d.perf.backgroundSelection == "summary" || d.perf.backgroundSelection == "" {
		t.Fatal("expected 最近时段 to select latest session")
	}
	if err := tt.Click("全部汇总 (4)"); err != nil {
		t.Fatalf("click 全部汇总: %v", err)
	}
	if d.perf.backgroundSelection != "summary" {
		t.Fatalf("expected summary selection, got %q", d.perf.backgroundSelection)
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
	dDark := performanceFixture("dark")
	dDark.nav.Value = "perf"
	dDark.perf.window = "24h"
	dDark.data.Performance.Loaded = true
	dDark.data.Performance.Data = perf
	dDark.data.Performance.BackgroundLoaded = true
	dDark.data.Performance.Background = bg
	dDark.perf.backgroundSelection = "summary"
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
