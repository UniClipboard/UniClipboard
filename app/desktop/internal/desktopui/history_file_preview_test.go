package desktopui

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func TestMainWindowImageFilePreviews(t *testing.T) {
	sentinel := color.RGBA{R: 230, G: 44, B: 145, A: 255}
	img := proof.SolidPNG(t, 64, 48, sentinel)

	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			app := newFixtureHistory(t, layout, "pdf", []fixtures.EntrySeed{
				{
					ID:     "png-file",
					Title:  "PixPin_2026-11-24_10-31-22.png",
					Text:   "PixPin_2026-11-24_10-31-22.png",
					Source: "local",
					Date:   "今天 10:31",
					Size:   "128 KB",
					Kind:   "file",
				},
				{
					ID:     "pdf",
					Title:  "spec.pdf",
					Text:   "spec.pdf",
					Source: "local",
					Date:   "今天 10:20",
					Size:   "2.4 MB",
					Kind:   "file",
				},
			})
			file := &app.d.live.Browse.Rows[0]
			src, err := ui.DecodeBitmap(img)
			if err != nil {
				t.Fatal(err)
			}
			file.Image = src
			file.Picture = &browse.Image{Bitmap: src, Width: 64, Height: 48}
			file.Text = "PixPin_2026-11-24_10-31-22.png"
			seedFixtureDetail(app.d.live, *file)
			tt := ui.NewTesterWith(func() { app.d.view() }, 960, 640, ui.TesterOptions{})
			if !proof.HasPixelColor(tt.Image(), sentinel, 8) {
				t.Fatalf("expected %s layout to render preview image for single .png file entry", layout)
			}
		})
	}
}
