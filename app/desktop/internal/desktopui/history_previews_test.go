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
