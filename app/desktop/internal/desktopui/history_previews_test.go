package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/preview"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func TestSmartPreviewDetailSurfaces(t *testing.T) {
	qrPNG, err := qrcode.Encode("https://example.invalid/share", qrcode.Medium, 256)
	if err != nil {
		t.Fatal(err)
	}
	qrImg, err := ui.DecodeBitmap(qrPNG)
	if err != nil {
		t.Fatal(err)
	}
	blue := builtinpreview.RGBColor{59, 130, 246}
	pale := builtinpreview.RGBColor{245, 245, 244}
	jsonDoc := `{"items":[{"id":9007199254740993,"active":true,"note":null}],"label":"demo"}`
	jsonSummary, ok := builtinpreview.ReadJSONPreview(jsonDoc, nil)
	if !ok {
		t.Fatal("invalid test json")
	}

	data := preview.Desktop{
		Page:     "history",
		Theme:    "light",
		Layout:   "list",
		Selected: "otp-msg",
		Entries: []preview.Entry{
			{
				ID:     "otp-msg",
				Title:  "【示例】验证码为 004217，10 分钟内有效。",
				Text:   "【示例】验证码为 004217，10 分钟内有效。",
				Kind:   desktopkit.KindText,
				Source: "local",
				Date:   "今天 15:40",
			},
			{
				ID:     "otp-bare",
				Title:  "004318",
				Text:   " 004318 ",
				Kind:   desktopkit.KindText,
				Source: "local",
				Date:   "今天 15:39",
			},
			{
				ID:     "color-rgb",
				Title:  "rgb(59, 130, 246)",
				Text:   "rgb(59, 130, 246)",
				Kind:   desktopkit.KindText,
				Source: "local",
				Date:   "今天 15:38",
			},
			{
				ID:     "color-light",
				Title:  "#f5f5f4",
				Text:   "#f5f5f4",
				Kind:   desktopkit.KindText,
				Source: "local",
				Date:   "今天 15:37",
			},
			{
				ID:     "json-obj",
				Title:  jsonDoc,
				Text:   jsonDoc,
				Kind:   desktopkit.KindText,
				Source: "local",
				Date:   "今天 15:36",
			},
			{
				ID:     "qr-url",
				Title:  "qr-url.png",
				Kind:   desktopkit.KindImage,
				Source: "local",
				Date:   "今天 15:35",
			},
			{
				ID:     "qr-text",
				Title:  "qr-text.png",
				Kind:   desktopkit.KindImage,
				Source: "local",
				Date:   "今天 15:34",
			},
		},
	}

	desk := NewPreview(data)
	desk.d.entries[0].verificationCode = "004217"
	desk.d.entries[1].verificationCode = "004318"
	desk.d.entries[2].colorPreview = &blue
	desk.d.entries[3].colorPreview = &pale
	desk.d.entries[4].jsonPreview = &jsonSummary
	desk.d.entries[5].image = qrImg
	desk.d.entries[5].qrPreview = "https://example.invalid/share"
	desk.d.entries[6].image = qrImg
	desk.d.entries[6].qrPreview = "WIFI:T:WPA;S:Studio;P:secret;;"
	desk.d.previewImage = qrImg

	var copied []string
	var opened string
	desk.d.copyText = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	desk.d.openURL = func(u string) error {
		opened = u
		return nil
	}

	view := ui.NewTester(desk.View, 1180, 760)

	// 1. Verification code (with surrounding text)
	desk.d.selectEntry("otp-msg")
	view.Frame()
	if !view.HasText("004217") || !view.HasText("6 位") || !view.HasText("原文") || !view.HasText("【示例】验证码为 004217，10 分钟内有效。") {
		t.Fatalf("verification code detail missing expected elements: %v", view.Texts())
	}
	if err := view.Click("复制验证码"); err != nil {
		t.Fatal(err)
	}
	if len(copied) == 0 || copied[len(copied)-1] != "004217" {
		t.Fatalf("expected copy code to copy only digits, got %v", copied)
	}

	// Standalone verification code omits redundant Original strip.
	desk.d.selectEntry("otp-bare")
	view.Frame()
	if !view.HasText("004318") || view.HasText("原文") {
		t.Fatalf("standalone verification code should omit original strip: %v", view.Texts())
	}

	// 2. Color (dark-ish blue copied as rgb(), and pale light swatch)
	desk.d.selectEntry("color-rgb")
	view.Frame()
	if !view.HasText("#3B82F6") || !view.HasText("rgb(59, 130, 246)") || !view.HasText("HSL") || !view.HasText("深色") {
		t.Fatalf("color detail missing expected elements: %v", view.Texts())
	}
	for _, tc := range []struct {
		btn  string
		want string
	}{
		{"复制 HEX", "#3B82F6"},
		{"复制 RGB", "rgb(59, 130, 246)"},
		{"复制 HSL", "hsl(217, 91%, 60%)"},
	} {
		if err := view.Click(tc.btn); err != nil {
			t.Fatalf("click %s: %v", tc.btn, err)
		}
		if got := copied[len(copied)-1]; got != tc.want {
			t.Fatalf("%s copied %q, want %q", tc.btn, got, tc.want)
		}
	}

	desk.d.selectEntry("color-light")
	view.Frame()
	if !view.HasText("#F5F5F4") || !view.HasText("浅色") {
		t.Fatalf("light color detail should report light tone: %v", view.Texts())
	}

	// 3. JSON inspector: expand nested nodes, copy formatted JSON, reveal original JSON.
	desk.d.selectEntry("json-obj")
	view.Frame()
	if !view.HasText("JSON 对象 · 2 个字段") || !view.HasText("[1]") || !view.HasText("格式化复制") {
		t.Fatalf("json detail missing expected header/badges: %v", view.Texts())
	}
	if err := view.Click("格式化复制"); err != nil {
		t.Fatal(err)
	}
	if got := copied[len(copied)-1]; !strings.Contains(got, "\n  \"items\": [") {
		t.Fatalf("expected pretty-printed JSON, got %q", got)
	}
	for _, label := range []string{`"items": […]`, `"0": {…}`} {
		if err := view.Click(label); err != nil {
			t.Fatalf("expand %s: %v", label, err)
		}
	}
	if !view.HasText("9007199254740993") || !view.HasText("true") || !view.HasText("null") {
		t.Fatalf("expanded json tree missing leaf values: %v", view.Texts())
	}
	if err := view.Click("JSON 原文"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText(jsonDoc) {
		t.Fatalf("original json disclosure did not reveal raw text")
	}

	// 4. QR code (URL and plain text)
	desk.d.selectEntry("qr-url")
	view.Frame()
	if !view.HasText("二维码链接") || !view.HasText("example.invalid") || !view.HasText("https://example.invalid/share") {
		t.Fatalf("qr url detail missing expected elements: %v", view.Texts())
	}
	if err := view.Click("打开链接"); err != nil {
		t.Fatal(err)
	}
	if opened != "https://example.invalid/share" {
		t.Fatalf("opened = %q, want qr url", opened)
	}
	if err := view.Click("复制内容"); err != nil {
		t.Fatal(err)
	}
	if got := copied[len(copied)-1]; got != "https://example.invalid/share" {
		t.Fatalf("copied qr url = %q", got)
	}

	desk.d.selectEntry("qr-text")
	view.Frame()
	if !view.HasText("二维码文本") || !view.HasText("WIFI:T:WPA;S:Studio;P:secret;;") || view.HasText("打开链接") {
		t.Fatalf("qr text detail mismatch: %v", view.Texts())
	}
	if err := view.Click("复制内容"); err != nil {
		t.Fatal(err)
	}
	if got := copied[len(copied)-1]; got != "WIFI:T:WPA;S:Studio;P:secret;;" {
		t.Fatalf("copied qr text = %q", got)
	}

	// Verify grid drawer rendering in both light and dark themes across all 4 types.
	snapDir := os.Getenv("UNIC_SMART_PREVIEW_SNAP_DIR")
	saveSnap := func(name string, tester *ui.Tester) {
		if snapDir == "" {
			return
		}
		_ = os.MkdirAll(snapDir, 0o755)
		img := tester.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(snapDir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if snapDir != "" {
		desk.d.toasts = desktopkit.ToastStore{}
		desk.d.jsonDetail = jsonDetailState{}
		// Capture light split-detail views for all 4 enrichment types (with JSON expanded).
		for _, tc := range []struct {
			id   string
			name string
		}{
			{"otp-msg", "01-otp-light"},
			{"color-rgb", "02-color-light"},
			{"json-obj", "03-json-light"},
			{"qr-url", "04-qr-light"},
		} {
			desk.d.theme = "light"
			desk.d.layout = "list"
			desk.d.inspector = false
			desk.d.selectEntry(tc.id)
			tt := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{Dark: false})
			if tc.id == "json-obj" {
				desk.d.jsonDetail = jsonDetailState{}
				tt.Frame()
				_ = tt.Click(`"items": […]`)
				_ = tt.Click(`"0": {…}`)
			}
			saveSnap(tc.name, tt)
		}
		// Capture dark mode (split detail + grid drawer) for visual check.
		for _, tc := range []struct {
			id     string
			layout string
			name   string
		}{
			{"otp-msg", "list", "05-otp-dark"},
			{"color-rgb", "list", "06-color-dark"},
			{"json-obj", "grid", "07-json-drawer-dark"},
			{"qr-url", "grid", "08-qr-drawer-dark"},
		} {
			desk.d.theme = "dark"
			desk.d.layout = tc.layout
			desk.d.inspector = tc.layout == "grid"
			desk.d.selectEntry(tc.id)
			tt := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{Dark: true})
			if tc.id == "json-obj" {
				desk.d.jsonDetail = jsonDetailState{}
				tt.Frame()
				_ = tt.Click(`"items": […]`)
				_ = tt.Click(`"0": {…}`)
			}
			saveSnap(tc.name, tt)
		}
	}

	for _, theme := range []string{"light", "dark"} {
		desk.d.theme = theme
		desk.d.layout = "grid"
		desk.d.inspector = true
		for _, id := range []string{"otp-msg", "color-rgb", "json-obj", "qr-url"} {
			desk.d.selectEntry(id)
			view.Frame()
		}
	}
}

func TestVideoPreviewLiteSurfaces(t *testing.T) {
	hasAudio := true
	muted := false
	vp4K := builtinpreview.VideoPreview{
		Filename:   "unic-demo-4k.mp4",
		Container:  "MP4",
		DurationMS: 102000,
		Width:      3840,
		Height:     2160,
		FPS:        60,
		VideoCodec: "HEVC",
		AudioCodec: "AAC",
		HasAudio:   &hasAudio,
		BitrateBPS: 18_400_000,
		FileCount:  1,
		VideoCount: 1,
	}
	vpPortrait := builtinpreview.VideoPreview{
		Filename:   "IMG_4821.MOV",
		Container:  "MOV",
		DurationMS: 28000,
		Width:      1170,
		Height:     2532,
		FPS:        60,
		VideoCodec: "HEVC",
		AudioCodec: "AAC",
		HasAudio:   &hasAudio,
		FileCount:  1,
		VideoCount: 1,
	}
	vpMuted := builtinpreview.VideoPreview{
		Filename:   "bug-repro.webm",
		Container:  "WebM",
		DurationMS: 14000,
		Width:      1920,
		Height:     1080,
		FPS:        30,
		VideoCodec: "VP9",
		HasAudio:   &muted,
		FileCount:  1,
		VideoCount: 1,
	}
	vpMulti := builtinpreview.VideoPreview{
		Filename:   "teaser-zh.mp4",
		Container:  "MP4",
		DurationMS: 54000,
		Width:      2560,
		Height:     1440,
		FPS:        60,
		VideoCodec: "H.264",
		AudioCodec: "AAC",
		HasAudio:   &hasAudio,
		FileCount:  2,
		VideoCount: 1,
	}

	desk := NewPreview(preview.Desktop{
		Page:     "history",
		Theme:    "light",
		Layout:   "list",
		Selected: "vid-4k",
		Entries: []preview.Entry{
			{ID: "vid-4k", Title: "unic-demo-4k.mp4", Text: "unic-demo-4k.mp4", Kind: desktopkit.KindFile, Source: "local", Size: "184.2 MB", Date: "今天 14:26"},
			{ID: "vid-portrait", Title: "IMG_4821.MOV", Text: "IMG_4821.MOV", Kind: desktopkit.KindFile, Source: "local", Size: "41.2 MB", Date: "今天 11:08"},
			{ID: "vid-muted", Title: "bug-repro.webm", Text: "bug-repro.webm", Kind: desktopkit.KindFile, Source: "local", Size: "4.8 MB", Date: "今天 09:42"},
			{ID: "vid-multi", Title: "teaser-zh.mp4", Text: "teaser-zh.mp4\nsubtitles.srt", Kind: desktopkit.KindFile, Source: "local", Size: "78.4 MB", Date: "昨天 19:15"},
		},
	})
	desk.d.entries[0].videoPreview = &vp4K
	desk.d.entries[1].videoPreview = &vpPortrait
	desk.d.entries[2].videoPreview = &vpMuted
	desk.d.entries[3].videoPreview = &vpMulti

	var copied []string
	desk.d.copyText = func(text string) error {
		copied = append(copied, text)
		return nil
	}

	tt := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{})
	for _, want := range []string{"unic-demo-4k.mp4", "01:42", "3840 × 2160 · 60 fps", "HEVC", "AAC", "18.4 Mbps", "复制视频信息"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in 4K video detail; texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("复制视频信息"); err != nil {
		t.Fatalf("click 复制视频信息: %v", err)
	}
	if len(copied) != 1 || !strings.Contains(copied[0], "unic-demo-4k.mp4") || !strings.Contains(copied[0], "HEVC") {
		t.Fatalf("unexpected copied video info: %v", copied)
	}

	desk.d.selectEntry("vid-portrait")
	tt.Frame()
	for _, want := range []string{"IMG_4821.MOV", "00:28", "竖屏", "9:16"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in portrait video detail; texts=%v", want, tt.Texts())
		}
	}

	desk.d.selectEntry("vid-muted")
	tt.Frame()
	for _, want := range []string{"bug-repro.webm", "00:14", "VP9", "无音轨"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in muted video detail; texts=%v", want, tt.Texts())
		}
	}

	desk.d.selectEntry("vid-multi")
	tt.Frame()
	for _, want := range []string{"teaser-zh.mp4", "subtitles.srt", "2 个文件"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in multi-file video detail; texts=%v", want, tt.Texts())
		}
	}

	// Verify Grid view + D1-b floating drawer in both light and dark themes.
	for _, theme := range []string{"light", "dark"} {
		desk.d.theme = theme
		desk.d.layout = "grid"
		desk.d.inspector = true
		for _, id := range []string{"vid-4k", "vid-portrait", "vid-muted", "vid-multi"} {
			desk.d.selectEntry(id)
			tt.Frame()
		}
	}

	if snapDir := os.Getenv("UNIC_SMART_PREVIEW_SNAP_DIR"); snapDir != "" {
		saveSnap := func(name string, tester *ui.Tester) {
			_ = os.MkdirAll(snapDir, 0o755)
			img := tester.Image()
			if img == nil {
				t.Fatalf("nil image for %s", name)
			}
			f, err := os.Create(filepath.Join(snapDir, name+".png"))
			if err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatalf("encode %s: %v", name, err)
			}
			_ = f.Close()
		}
		desk.d.toasts = desktopkit.ToastStore{}
		for _, tc := range []struct {
			id     string
			layout string
			theme  string
			name   string
		}{
			{"vid-4k", "list", "light", "video-01-4k-split-light"},
			{"vid-portrait", "list", "light", "video-02-portrait-split-light"},
			{"vid-muted", "list", "dark", "video-03-muted-split-dark"},
			{"vid-4k", "grid", "light", "video-04-grid-drawer-light"},
			{"vid-multi", "grid", "dark", "video-05-multi-grid-drawer-dark"},
		} {
			desk.d.theme = tc.theme
			desk.d.layout = tc.layout
			desk.d.inspector = tc.layout == "grid"
			desk.d.selectEntry(tc.id)
			snapTT := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{Dark: tc.theme == "dark"})
			saveSnap(tc.name, snapTT)
		}
	}
}

func TestGridLinkAndSparseVideoCardDisplay(t *testing.T) {
	desk := NewPreview(preview.Desktop{
		Page:     "history",
		Theme:    "light",
		Layout:   "grid",
		Selected: "link-text",
		Entries: []preview.Entry{
			{
				ID:            "link-text",
				Title:         "https://preview.docs.uniclipboard.app/guide/audit",
				Text:          "https://preview.docs.uniclipboard.app/guide/audit",
				Kind:          desktopkit.KindText,
				Source:        "local",
				SourceAppName: "Google Chrome",
				Size:          "64 B",
				Date:          "今天 09:58",
				Tags:          []string{"builtin:link"},
			},
			{
				ID:     "vid-sparse",
				Title:  "ScreenRecording_12-02-2026 10.32.45.mp4",
				Text:   "ScreenRecording_12-02-2026 10.32.45.mp4",
				Kind:   desktopkit.KindFile,
				Source: "M02 Physical",
				Size:   "1.5 MB",
				Date:   "今天 09:56",
			},
			{
				ID:     "vid-rich",
				Title:  "unic-demo-4k.mp4",
				Text:   "unic-demo-4k.mp4",
				Kind:   desktopkit.KindFile,
				Source: "local",
				Size:   "184.2 MB",
				Date:   "今天 09:50",
			},
			{
				ID:     "link-no-app",
				Title:  "https://docs.uniclipboard.app/architecture",
				Text:   "https://docs.uniclipboard.app/architecture",
				Kind:   desktopkit.KindText,
				Source: "local",
				Size:   "48 B",
				Date:   "今天 09:45",
				Tags:   []string{"builtin:link"},
			},
		},
	})
	desk.d.entries[0].linkPreview = &linkPreviewInfo{
		siteName:    "preview.docs.uniclipboard.app",
		title:       "本地审计日志 - Unic",
		description: "在桌面端查看剪贴板追踪，解读传输回执与设备同步状态。",
		canonical:   "https://preview.docs.uniclipboard.app/guide/audit",
	}
	desk.d.entries[1].videoPreview = &builtinpreview.VideoPreview{
		Filename:   "ScreenRecording_12-02-2026 10.32.45.mp4",
		Container:  "MP4",
		FileCount:  1,
		VideoCount: 1,
	}
	hasAudio := true
	desk.d.entries[2].videoPreview = &builtinpreview.VideoPreview{
		Filename:   "unic-demo-4k.mp4",
		Container:  "MP4",
		DurationMS: 102000,
		Width:      3840,
		Height:     2160,
		FPS:        60,
		VideoCodec: "HEVC",
		AudioCodec: "AAC",
		HasAudio:   &hasAudio,
		FileCount:  1,
		VideoCount: 1,
	}
	desk.d.entries[3].linkPreview = &linkPreviewInfo{
		siteName:    "docs.uniclipboard.app",
		title:       "系统架构总览",
		description: "了解 Unic 跨设备同步引擎、插件宿主边界与安全模型。",
		canonical:   "https://docs.uniclipboard.app/architecture",
	}
	desk.d.inspector = false

	for _, theme := range []string{"light", "dark"} {
		for _, gridSize := range []float64{0, 0.5, 1.0} {
			desk.d.theme = theme
			desk.d.gridSize = gridSize
			tt := ui.NewTesterWith(desk.d.view, 920, 520, ui.TesterOptions{Dark: theme == "dark"})
			for _, want := range []string{"preview.docs.uniclipboard.app", "本地审计日志 - Unic", "ScreenRecording_12-02-2026 10.32.45.mp4", "MP4", "01:42", "4K"} {
				if !tt.HasText(want) {
					t.Fatalf("theme=%s size=%.1f: missing %q; texts=%v", theme, gridSize, want, tt.Texts())
				}
			}
			if snapDir := os.Getenv("UNIC_CARD_POLISH_SNAP_DIR"); snapDir != "" && gridSize == 0.5 {
				_ = os.MkdirAll(snapDir, 0o755)
				// Hover the first card so we can inspect the hover quick-action pill alignment too.
				if rect, ok := tt.Find("本地审计日志 - Unic"); ok {
					tt.Move(rect.X+10, rect.Y+10)
					tt.Frame()
				}
				img := tt.Image()
				if img == nil {
					t.Fatalf("nil image for theme=%s", theme)
				}
				f, err := os.Create(filepath.Join(snapDir, "card-polish-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, img); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				_ = f.Close()
			}
		}
	}
}

func TestArchiveAndTablePreviewsRender(t *testing.T) {
	desk := NewPreview(preview.Desktop{
		Page:     "history",
		Layout:   "list",
		Theme:    "light",
		Selected: "arch",
		Entries: []preview.Entry{
			{ID: "arch", Title: "unic-diagnostics-20261208T015328Z.zip", Text: "unic-diagnostics-20261208T015328Z.zip", Source: "iPhone", Date: "今天 09:58", Size: "25.4 KB", Kind: desktopkit.KindFile},
			{ID: "tbl", Title: "sync-latency-benchmark.csv", Text: "sync-latency-benchmark.csv", Source: "MacBook Pro", Date: "今天 09:50", Size: "12.8 KB", Kind: desktopkit.KindFile},
			{ID: "xlsx", Title: "Q4-release-metrics.xlsx", Text: "Q4-release-metrics.xlsx", Source: "Mac Studio", Date: "今天 09:42", Size: "84.2 KB", Kind: desktopkit.KindFile},
		},
	})
	desk.d.entries[0].archivePreview = &builtinpreview.ArchivePreview{
		Filename:          "unic-diagnostics-20261208T015328Z.zip",
		Format:            "ZIP",
		TotalFiles:        14,
		TotalDirs:         2,
		CompressedBytes:   26000,
		UncompressedBytes: 120000,
		Entries: []builtinpreview.ArchiveEntry{
			{Name: "logs", IsDir: true, ChildCount: 8, Size: 84000},
			{Name: "traces", IsDir: true, ChildCount: 4, Size: 29100},
			{Name: "environment-redacted.toml", IsDir: false, Size: 4800},
			{Name: "manifest.json", IsDir: false, Size: 2100},
		},
	}
	desk.d.entries[1].tablePreview = &builtinpreview.TablePreview{
		Filename:  "sync-latency-benchmark.csv",
		Format:    "CSV",
		Delimiter: ",",
		Headers:   []string{"transport", "p50_ms", "p95_ms", "throughput"},
		Rows: [][]string{
			{"lan_direct", "14.2", "28.6", "94.2 MB/s"},
			{"quic_relay", "62.8", "141.0", "18.5 MB/s"},
			{"tailscale_p2p", "21.5", "44.3", "61.8 MB/s"},
		},
		TotalRows: 248,
		TotalCols: 4,
		Truncated: true,
	}
	desk.d.entries[2].tablePreview = &builtinpreview.TablePreview{
		Filename:    "Q4-release-metrics.xlsx",
		Format:      "XLSX",
		Sheets:      []string{"Summary", "Latency", "Errors"},
		ActiveSheet: "Summary",
		Headers:     []string{"Platform", "DAU", "CrashFree", "P95Sync"},
		Rows: [][]string{
			{"macOS", "18,420", "99.94%", "42 ms"},
			{"iOS", "12,180", "99.89%", "68 ms"},
			{"Windows", "9,640", "99.82%", "54 ms"},
		},
		TotalRows:     3,
		TotalCols:     4,
		EstimatedRows: false,
	}

	snapDir := os.Getenv("UNIC_FILE_PREVIEW_SNAP_DIR")
	saveSnap := func(name string, tt *ui.Tester) {
		if snapDir == "" {
			return
		}
		_ = os.MkdirAll(snapDir, 0o755)
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(snapDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode %s: %v", name, err)
		}
		_ = f.Close()
	}

	ttArch := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{})
	for _, want := range []string{"unic-diagnostics-20261208T015328Z.zip", "ZIP", "logs/", "manifest.json"} {
		if !ttArch.HasText(want) {
			t.Fatalf("archive detail missing %q; texts=%v", want, ttArch.Texts())
		}
	}
	saveSnap("archive-zip-light.png", ttArch)

	desk.d.selectEntry("tbl")
	ttCSV := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{})
	for _, want := range []string{"sync-latency-benchmark.csv", "CSV", "transport", "lan_direct", "14.2"} {
		if !ttCSV.HasText(want) {
			t.Fatalf("table detail missing %q; texts=%v", want, ttCSV.Texts())
		}
	}
	saveSnap("table-csv-light.png", ttCSV)

	desk.d.selectEntry("xlsx")
	ttXLSX := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{})
	for _, want := range []string{"Q4-release-metrics.xlsx", "XLSX", "Summary", "macOS", "99.94%"} {
		if !ttXLSX.HasText(want) {
			t.Fatalf("xlsx detail missing %q; texts=%v", want, ttXLSX.Texts())
		}
	}
	saveSnap("table-xlsx-light.png", ttXLSX)

	desk.d.theme = "dark"
	desk.d.selectEntry("arch")
	ttDark := ui.NewTesterWith(desk.d.view, 1120, 720, ui.TesterOptions{Dark: true})
	saveSnap("archive-zip-dark.png", ttDark)
}
