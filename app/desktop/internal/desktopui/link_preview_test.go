package desktopui

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
)

func TestLinkPreviewDetailAndGridCardsRender(t *testing.T) {
	fav := designspec.SyntheticBitmap(t, 32, 32, color.RGBA{R: 37, G: 99, B: 235, A: 255})
	og := designspec.SyntheticBitmap(t, 640, 360, color.RGBA{R: 16, G: 135, B: 129, A: 255})

	desk := newFixtureHistory(t, "list", "l-og", []fixtures.EntrySeed{
		{
			ID:     "l-og",
			Title:  "https://docs.unic.example/guide/enricher",
			Text:   "https://docs.unic.example/guide/enricher",
			Kind:   "text",
			Source: "local",
			Date:   "今天 17:40",
			Tags:   []string{"builtin:link"},
		},
		{
			ID:     "l-text-only",
			Title:  "https://blog.unic.example/notes",
			Text:   "https://blog.unic.example/notes",
			Kind:   "text",
			Source: "local",
			Date:   "今天 17:39",
			Tags:   []string{"builtin:link"},
		},
		{
			ID:     "l-fallback",
			Title:  "https://plain.unic.example/raw",
			Text:   "https://plain.unic.example/raw",
			Kind:   "text",
			Source: "local",
			Date:   "今天 17:38",
			Tags:   []string{"builtin:link"},
		},
	})
	desk.d.live.Browse.Rows[0].LinkPreview = &browse.Link{
		SiteName:    "Unic Docs",
		Title:       "异步历史富化能力（Enricher）指南",
		Description: "了解如何基于 OG 封面图构建语义链接卡片与派生搜索索引。",
		Canonical:   "https://docs.unic.example/guide/enricher",
		Favicon:     fav,
		Thumbnail:   &browse.Image{Bitmap: og, Width: 640, Height: 360},
	}
	desk.d.live.Browse.Rows[1].LinkPreview = &browse.Link{
		SiteName:    "Unic Blog",
		Title:       "无封面图链接预览卡片",
		Description: "仅展示站点图标、标题、简介与集成 URL 尾栏。",
		Favicon:     fav,
	}

	snapDir := os.Getenv("UNIC_LINK_PREVIEW_SNAP_DIR")
	for _, layout := range []string{"list", "grid"} {
		for _, theme := range []string{"light", "dark"} {
			desk.d.live.Browse.Layout = layout
			desk.d.theme = theme
			desk.d.detailOpen = true
			desk.d.inspector = true
			for _, tc := range []struct {
				id       string
				wantText string
			}{
				{id: "l-og", wantText: "异步历史富化能力（Enricher）指南"},
				{id: "l-text-only", wantText: "无封面图链接预览卡片"},
				{id: "l-fallback", wantText: "https://plain.unic.example/raw"},
			} {
				desk.d.live.Browse.Selected = tc.id
				desk.d.list.Select(tc.id)
				tt := ui.NewTesterWith(desk.View, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
				if !tt.HasText(tc.wantText) {
					t.Fatalf("layout=%s theme=%s id=%s: expected text %q", layout, theme, tc.id, tc.wantText)
				}
				img := tt.Image()
				if img == nil || img.Bounds().Dx() != 1100 || img.Bounds().Dy() != 720 {
					t.Fatalf("unexpected render output for layout=%s theme=%s id=%s", layout, theme, tc.id)
				}
				if snapDir != "" && tc.id == "l-og" {
					_ = os.MkdirAll(snapDir, 0o755)
					f, err := os.Create(filepath.Join(snapDir, "link-preview-"+layout+"-"+theme+".png"))
					if err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
				tt.Close()
			}
		}
	}
}
