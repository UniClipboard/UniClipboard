package desktopui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	catalog "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func newSmartPreviewTestDesktop(t *testing.T) (*Desktop, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d := fixtureView(&viewState{page: "plugins",
		theme:  "light",
		layout: "list", settings: desktopkit.NavState{Value: "general"},
		deviceList: desktopkit.SourceState{Value: "local"},
	})
	d.live = fixtureBinding(&fixtureOptions{
		ctx: ctx,

		client:  api.NewClient(filepath.Join(t.TempDir(), "unused.sock")),
		loaded:  true,
		loading: true, // suppress background refresh in unit test

		results: make(chan func(), 32),
		jobs:    make(chan func(context.Context) func(), 16),
		items:   map[string]api.HistoryItem{},

		config: settings.New(config.State{Revision: "rev-1", Config: config.Default()}),
		market: marketplace.Session{SessionState: catalog.SessionState{Loaded: true}},
	})
	return &Desktop{d: d}, cancel
}

func TestSmartPreviewSettingsListAndDetailRender(t *testing.T) {
	desk, cancel := newSmartPreviewTestDesktop(t)
	defer cancel()

	snapDir := os.Getenv("UNIC_SMART_PREVIEW_SNAP_DIR")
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

	// Built-in list displays Smart Preview in both zh-CN and en locales.
	tt := ui.NewTesterWith(desk.View, 1100, 820, ui.TesterOptions{})
	if !tt.HasText("智能预览") {
		t.Fatalf("expected Smart Preview entry in zh-CN built-in plugin list; texts=%v", tt.Texts())
	}
	saveSnap("smart-preview-list-light.png", tt)

	desk.d.live.Settings.View().Config.Desktop.Language = "en"
	ttEn := ui.NewTesterWith(desk.View, 1100, 820, ui.TesterOptions{})
	if !ttEn.HasText("Smart Preview") {
		t.Fatalf("expected Smart Preview entry in en built-in plugin list; texts=%v", ttEn.Texts())
	}

	// Open Smart Preview detail page in zh-CN (light & dark) and en (light) and verify dedicated controls.
	desk.d.live.Settings.View().Config.Desktop.Language = "zh-CN"
	desk.d.pluginSettings.id = builtinpreview.ID
	ttDetail := ui.NewTesterWith(desk.View, 1100, 820, ui.TesterOptions{})
	for _, want := range []string{
		"智能预览", "启用智能预览",
		"网页链接预览", "抓取网站图标", "抓取网页封面图", "排除域名",
		"文本与图片智能预览", "验证码识别", "颜色值预览", "JSON 结构化预览", "图片二维码识别",
		"文件智能预览", "视频文件元数据预览", "压缩包第一层预览", "CSV / TSV 表格预览", "电子表格预览 (XLSX)",
	} {
		if !ttDetail.HasText(want) {
			t.Fatalf("expected %q on Smart Preview detail page; texts=%v", want, ttDetail.Texts())
		}
	}
	if ttDetail.HasText("处理失败时") {
		t.Fatal("Smart Preview enricher detail must not render processor on_error selector")
	}
	saveSnap("smart-preview-detail-light.png", ttDetail)
	if snapDir != "" {
		ttTall := ui.NewTesterWith(desk.View, 1100, 1280, ui.TesterOptions{})
		saveSnap("smart-preview-detail-full-light.png", ttTall)
	}

	desk.d.theme = "dark"
	ttDetailDark := ui.NewTesterWith(desk.View, 1100, 820, ui.TesterOptions{Dark: true})
	if !ttDetailDark.HasText("启用智能预览") {
		t.Fatalf("expected Smart Preview controls in dark mode")
	}
	saveSnap("smart-preview-detail-dark.png", ttDetailDark)

	desk.d.theme = "light"
	desk.d.live.Settings.View().Config.Desktop.Language = "en"
	ttDetailEn := ui.NewTesterWith(desk.View, 1100, 820, ui.TesterOptions{})
	for _, want := range []string{
		"Smart Preview", "Enable Smart Preview",
		"Web link previews", "Fetch site icons", "Fetch link cover images", "Excluded domains",
		"Text & image smart previews", "Verification code detection", "Color swatch previews", "Structured JSON previews", "Image QR code decoding",
		"File smart previews", "Video metadata previews", "Archive top-level previews", "CSV / TSV table previews", "Spreadsheet previews (XLSX)",
	} {
		if !ttDetailEn.HasText(want) {
			t.Fatalf("expected %q on English Smart Preview detail page; texts=%v", want, ttDetailEn.Texts())
		}
	}
	saveSnap("smart-preview-detail-en.png", ttDetailEn)
}

func TestParseExcludedDomainsDraft(t *testing.T) {
	got := plugins.ExcludedDomains(" intranet.example , corp.local，, internal.test ")
	want := []string{"intranet.example", "corp.local", "internal.test"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
