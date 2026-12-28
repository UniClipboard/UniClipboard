package panel

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/plugin"
)

func newSmartPreviewQuickPanel(t *testing.T, seed browse.Entry, qp qpEntry, imagePNG ...[]byte) (*View, *string, *string) {
	t.Helper()
	p := &View{queue: fixtureQueue(),
		theme:    "light",
		visible:  true,
		keyboard: true,
		hovered:  -1,
		entries:  []qpEntry{qp},
		rows:     []qpEntry{qp},
	}
	bindFixtureQuick(t, p, imagePNG...)
	// Replace the projected live entry directly so tests are deterministic and do not race background detail reads.
	p.live.binding.Browse.Rows = []browse.Entry{seed}
	var copied, opened string
	p.live.binding.Browse.CopyText = func(text string) error {
		copied = text
		return nil
	}
	p.live.binding.Browse.OpenURL = func(raw string) error {
		opened = raw
		return nil
	}
	title, badge, swatch, favicon, mono := p.live.projectQuickSmartRow(seed)
	qp.title = title
	qp.smartBadge = badge
	qp.colorSwatch = swatch
	qp.linkFavicon = favicon
	qp.monospaceTitle = mono
	p.entries = []qpEntry{qp}
	p.rows = []qpEntry{qp}
	p.previewID = qp.id
	p.pendingPreview = qp.id
	p.expanded = true
	return p, &copied, &opened
}

func TestQuickPanelSmartPreviewCardsRenderAndActions(t *testing.T) {
	col := builtinpreview.RGBColor{59, 130, 246}
	hasAudio := false
	rawJSON := `{"service":"unic","enabled":true}`
	pngBytes := proof.SolidPNG(t, 32, 32, color.RGBA{R: 59, G: 130, B: 246, A: 255})
	imgSrc, err := ui.DecodeImage(pngBytes)
	if err != nil {
		t.Fatalf("decode test png: %v", err)
	}

	cases := []struct {
		name         string
		seed         browse.Entry
		qp           qpEntry
		imagePNG     []byte
		wantTexts    []string
		actionID     string
		wantCopied   string
		wantOpened   string
		expectClosed bool
	}{
		{
			name: "otp",
			seed: browse.Entry{
				ID:               "otp-1",
				Kind:             desktopkit.KindText,
				Text:             "【示例】验证码为 004217，10 分钟内有效。",
				VerificationCode: "004217",
				PreviewRevision:  1,
			},
			qp:         qpEntry{id: "otp-1", text: "【示例】验证码为 004217，10 分钟内有效。", kind: panelmodel.Text, source: "本机", age: "刚刚"},
			wantTexts:  []string{"验证码", "004217", "复制验证码"},
			actionID:   "smart_copy_otp",
			wantCopied: "004217",
		},
		{
			name: "color",
			seed: browse.Entry{
				ID:              "col-1",
				Kind:            desktopkit.KindText,
				Text:            "#3b82f6",
				ColorPreview:    &col,
				PreviewRevision: 1,
			},
			qp:         qpEntry{id: "col-1", text: "#3b82f6", kind: panelmodel.Text, source: "本机", age: "刚刚"},
			wantTexts:  []string{"#3B82F6", "rgb(59, 130, 246)", "HEX", "RGB", "HSL"},
			actionID:   "smart_copy_hex",
			wantCopied: "#3B82F6",
		},
		{
			name: "json",
			seed: browse.Entry{
				ID:              "json-1",
				Kind:            desktopkit.KindText,
				Text:            rawJSON,
				JSONPreview:     &builtinpreview.JSONSummary{Kind: "object", Count: 2},
				PreviewRevision: 1,
			},
			qp:         qpEntry{id: "json-1", text: rawJSON, kind: panelmodel.Text, source: "本机", age: "刚刚"},
			wantTexts:  []string{"JSON 对象 · 2 个字段", "格式化复制", "JSON 原文"},
			actionID:   "smart_copy_json",
			wantCopied: browse.PrettyJSONText(rawJSON),
		},
		{
			name: "link",
			seed: browse.Entry{
				ID:   "link-1",
				Kind: desktopkit.KindText,
				Text: "https://example.com/docs/quick-panel",
				LinkPreview: &browse.Link{
					SiteName:    "Example Docs",
					Title:       "Quick Panel Guide",
					Description: "Share smart previews in Quick Panel.",
					Canonical:   "https://example.com/docs/quick-panel",
				},
				PreviewRevision: 1,
			},
			qp:        qpEntry{id: "link-1", text: "https://example.com/docs/quick-panel", kind: panelmodel.Link, source: "本机", age: "刚刚"},
			wantTexts: []string{"Example Docs", "Quick Panel Guide", "Share smart previews in Quick Panel."},
		},
		{
			name: "video",
			seed: browse.Entry{
				ID:   "vid-1",
				Kind: desktopkit.KindFile,
				Text: "demo-clip.mp4",
				VideoPreview: &builtinpreview.VideoPreview{
					Filename:   "demo-clip.mp4",
					Container:  "MP4",
					DurationMS: 83000,
					Width:      1920,
					Height:     1080,
					FPS:        60,
					VideoCodec: "H.264",
					HasAudio:   &hasAudio,
				},
				PreviewRevision: 1,
			},
			qp:         qpEntry{id: "vid-1", text: "demo-clip.mp4", kind: panelmodel.File, source: "本机", age: "刚刚"},
			wantTexts:  []string{"demo-clip.mp4", "MP4", "H.264", "无音轨", "复制视频信息"},
			actionID:   "smart_copy_video",
			wantCopied: "demo-clip.mp4 (MP4 · 01:23 · 1920x1080 · 60fps · H.264 · 无音轨)",
		},
		{
			name: "archive",
			seed: browse.Entry{
				ID:   "arch-1",
				Kind: desktopkit.KindFile,
				Text: "release.zip",
				ArchivePreview: &builtinpreview.ArchivePreview{
					Filename:   "release.zip",
					Format:     "ZIP",
					TotalFiles: 2,
					TotalDirs:  1,
					Entries: []builtinpreview.ArchiveEntry{
						{Name: "docs", IsDir: true, ChildCount: 2},
						{Name: "README.md", Size: 1024},
					},
				},
				PreviewRevision: 1,
			},
			qp:        qpEntry{id: "arch-1", text: "release.zip", kind: panelmodel.File, source: "本机", age: "刚刚"},
			wantTexts: []string{"release.zip", "ZIP", "docs/", "README.md"},
		},
		{
			name: "table",
			seed: browse.Entry{
				ID:   "tbl-1",
				Kind: desktopkit.KindFile,
				Text: "metrics.csv",
				TablePreview: &builtinpreview.TablePreview{
					Filename:  "metrics.csv",
					Format:    "CSV",
					Delimiter: ",",
					Headers:   []string{"name", "score"},
					Rows:      [][]string{{"alpha", "98"}},
					TotalRows: 1,
					TotalCols: 2,
				},
				PreviewRevision: 1,
			},
			qp:        qpEntry{id: "tbl-1", text: "metrics.csv", kind: panelmodel.File, source: "本机", age: "刚刚"},
			wantTexts: []string{"metrics.csv", "CSV", "name", "score", "alpha", "98"},
		},
		{
			name: "qr-on-image",
			seed: browse.Entry{
				ID:              "qr-1",
				Kind:            desktopkit.KindImage,
				Image:           imgSrc,
				QRPreview:       "https://example.com/invite",
				PreviewRevision: 1,
			},
			qp:           qpEntry{id: "qr-1", kind: panelmodel.Image, source: "本机", age: "刚刚"},
			imagePNG:     pngBytes,
			wantTexts:    []string{"二维码链接", "https://example.com/invite", "打开链接", "复制内容"},
			actionID:     "smart_open_qr",
			wantOpened:   "https://example.com/invite",
			expectClosed: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p *View
			var copied, opened *string
			if len(tc.imagePNG) > 0 {
				p, copied, opened = newSmartPreviewQuickPanel(t, tc.seed, tc.qp, tc.imagePNG)
			} else {
				p, copied, opened = newSmartPreviewQuickPanel(t, tc.seed, tc.qp)
			}

			w, h := p.SatelliteSize()
			if w != qpSatellitePreviewWidth || h < qpSatelliteMinHeight || h > qpSatelliteMaxHeight {
				t.Fatalf("unexpected satellite size %dx%d", w, h)
			}
			if tc.name == "qr-on-image" && h != qpSatelliteMaxHeight {
				t.Fatalf("qr image satellite height = %d, want %d", h, qpSatelliteMaxHeight)
			}

			sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: false})
			sat.Frame()
			for _, want := range tc.wantTexts {
				if _, ok := sat.Find(want); !ok {
					t.Fatalf("satellite missing expected text %q", want)
				}
			}

			if tc.actionID != "" {
				found := false
				for _, act := range p.actions() {
					if act.id == tc.actionID && act.enabled {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected action %q in quick panel action menu", tc.actionID)
				}
				p.RunAction(tc.actionID)
				if tc.wantCopied != "" && *copied != tc.wantCopied {
					t.Fatalf("copied = %q, want %q", *copied, tc.wantCopied)
				}
				if tc.wantOpened != "" && *opened != tc.wantOpened {
					t.Fatalf("opened = %q, want %q", *opened, tc.wantOpened)
				}
				if tc.expectClosed && p.visible {
					t.Fatalf("expected quick panel to dismiss after opening external URL")
				}
				if !tc.expectClosed && !p.visible {
					t.Fatalf("expected quick panel to remain visible after copying preview text")
				}
			}
		})
	}
}

func TestQuickPanelSmartPreviewRowProjectionAndAsyncUpgrade(t *testing.T) {
	seed := browse.Entry{
		ID:   "async-otp",
		Kind: desktopkit.KindText,
		Text: "Your login code is 849201",
	}
	qp := qpEntry{id: "async-otp", text: seed.Text, kind: panelmodel.Text, source: "本机", age: "刚刚"}
	p, copied, _ := newSmartPreviewQuickPanel(t, seed, qp)

	w0, h0 := p.SatelliteSize()
	sat := ui.NewTesterWith(p.DrawSatellite, float32(w0), float32(h0), ui.TesterOptions{Dark: false})
	sat.Frame()
	if _, ok := sat.Find("复制验证码"); ok {
		t.Fatal("unexpected OTP card before annotation arrives")
	}

	// Simulate async smart preview annotation arriving from unicd.
	p.live.binding.Browse.Rows[0].VerificationCode = "849201"
	p.live.binding.Browse.Rows[0].PreviewRevision = 2
	p.update()

	w1, h1 := p.SatelliteSize()
	if h1 <= h0 {
		t.Fatalf("expected satellite height to grow after OTP annotation arrives: before=%d after=%d", h0, h1)
	}
	sat.Resize(float32(w1), float32(h1))
	sat.Advance(20 * time.Millisecond)

	if _, ok := sat.Find("849201"); !ok {
		t.Fatal("missing OTP code after async annotation upgrade")
	}
	if _, ok := sat.Find("复制验证码"); !ok {
		t.Fatal("missing Copy Code button after async annotation upgrade")
	}
	if err := sat.Click("复制验证码"); err != nil {
		t.Fatalf("click Copy Code button: %v", err)
	}
	sat.Frame()
	if *copied != "849201" {
		t.Fatalf("clicking satellite OTP copy button copied %q, want %q", *copied, "849201")
	}
	if !p.visible {
		t.Fatal("clicking satellite copy button must not dismiss quick panel")
	}

	// Verify list row projection includes smart title & badge.
	title, badge, _, _, mono := p.live.projectQuickSmartRow(p.live.binding.Browse.Rows[0])
	if title != "849201" || badge != "验证码" || !mono {
		t.Fatalf("unexpected OTP row projection: title=%q badge=%q mono=%v", title, badge, mono)
	}
	if !strings.Contains(p.live.binding.Browse.Tr("验证码"), "验证码") {
		t.Fatal("unexpected zh translation")
	}
}

func TestQuickPanelSatelliteDisplaysTags(t *testing.T) {
	t.Run("text-entry-tags-and-dynamic-update", func(t *testing.T) {
		seed := browse.Entry{
			ID:   "tagged-text",
			Kind: desktopkit.KindText,
			Text: "Release checklist for v2.5",
			Tags: []string{"work", plugin.TagVersion, plugin.TagFavorite},
		}
		qp := qpEntry{
			id:     "tagged-text",
			text:   seed.Text,
			kind:   panelmodel.Text,
			source: "本机",
			age:    "刚刚",
			tags:   []string{"work", plugin.TagVersion, plugin.TagFavorite},
		}
		p, _, _ := newSmartPreviewQuickPanel(t, seed, qp)

		w, h := p.SatelliteSize()
		sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: false})
		sat.Frame()
		for _, want := range []string{"#work", "#版本号"} {
			if _, ok := sat.Find(want); !ok {
				t.Fatalf("satellite missing expected tag %q", want)
			}
		}
		if _, ok := sat.Find("#favorite"); ok {
			t.Fatal("satellite should not render internal favorite tag as a pill")
		}

		// Removing tags updates size key and hides the tag strip.
		p.entries[0].tags = nil
		p.rows[0].tags = nil
		p.live.binding.Browse.Rows[0].Tags = nil
		p.update()
		w2, h2 := p.SatelliteSize()
		if h2 >= h {
			t.Fatalf("expected satellite height to shrink after removing tags: before=%d after=%d", h, h2)
		}
		sat.Resize(float32(w2), float32(h2))
		sat.Frame()
		if _, ok := sat.Find("#work"); ok {
			t.Fatal("expected tag #work to disappear after clearing tags")
		}
	})

	t.Run("image-entry-tags", func(t *testing.T) {
		pngBytes := proof.SolidPNG(t, 32, 32, color.RGBA{R: 59, G: 130, B: 246, A: 255})
		imgSrc, err := ui.DecodeImage(pngBytes)
		if err != nil {
			t.Fatalf("decode test png: %v", err)
		}
		seed := browse.Entry{
			ID:    "tagged-img",
			Kind:  desktopkit.KindImage,
			Image: imgSrc,
			Tags:  []string{"design", plugin.TagImage},
		}
		qp := qpEntry{
			id:     "tagged-img",
			kind:   panelmodel.Image,
			source: "本机",
			age:    "刚刚",
			tags:   []string{"design", plugin.TagImage},
		}
		p, _, _ := newSmartPreviewQuickPanel(t, seed, qp, pngBytes)

		w, h := p.SatelliteSize()
		if h <= qpSatelliteImageHeight {
			t.Fatalf("expected tagged image satellite height > %d, got %d", qpSatelliteImageHeight, h)
		}
		sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: false})
		sat.Frame()
		for _, want := range []string{"#design", "#图片"} {
			if _, ok := sat.Find(want); !ok {
				t.Fatalf("image satellite missing expected tag %q", want)
			}
		}
	})
}

func TestQuickPanelPreviewPaletteHasContrastInBothThemes(t *testing.T) {
	p := &View{queue: fixtureQueue()}
	for _, dark := range []bool{false, true} {
		k := desktopkit.Kit{Dark: dark}
		canvas := k.Color("background-primary-default")
		pal := p.quickPreviewPalette(k)
		if pal.CardBg == canvas {
			t.Fatalf("dark=%v: cardBg equals satellite canvas %+v", dark, canvas)
		}
		if pal.Border == canvas {
			t.Fatalf("dark=%v: border equals satellite canvas %+v", dark, canvas)
		}
		if pal.CardBg == pal.InsetBg || pal.CardBg == pal.FooterBg {
			t.Fatalf("dark=%v: cardBg (%+v) lacks separation from inset (%+v) / footer (%+v)", dark, pal.CardBg, pal.InsetBg, pal.FooterBg)
		}
		if dark && (pal.InsetBg == canvas || pal.FooterBg == canvas) {
			t.Fatalf("dark=true: inset/footer must not blend into satellite canvas %+v", canvas)
		}
	}
}
