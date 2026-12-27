package browse

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
)

func TestLinkCoverLongTitleContrast(t *testing.T) {
	cover := designspec.SyntheticBitmap(t, 320, 240, color.RGBA{255, 255, 255, 255})
	lp := &Link{Thumbnail: &Image{Bitmap: cover, Width: 320, Height: 240}, Title: "A long article heading with several lines of text over a bright image that also contains text"}
	tt := ui.NewTester(func() {
		k := desktopkit.Kit{}
		k.Apply()
		renderLinkPreviewCover(k, lp, "https://example.org", "Example", "A description that wraps onto multiple lines and pushes the title higher.", nil, k.CardSurface())
	}, 260, 440)
	t.Cleanup(tt.Close)
	title, ok := tt.AccessByRole(ui.RoleText, lp.Title)
	if !ok {
		t.Fatal("missing title")
	}
	// Sample the clear left gutter at the first line, where white text
	// needs a background no brighter than approximately #767676.
	c := tt.Image().RGBAAt(8, int(title.Bounds.Y)+4)
	if c.R > 118 || c.G > 118 || c.B > 118 {
		t.Fatalf("bright cover behind wrapped heading: %v", c)
	}
}
