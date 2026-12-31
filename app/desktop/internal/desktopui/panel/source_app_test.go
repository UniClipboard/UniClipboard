package panel

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/sourceapp"
)

func qpBindStaticEntries(t *testing.T, p *View, entries []qpEntry) {
	t.Helper()
	p.entries = entries
	bindFixtureQuick(t, p)
	p.live.binding.Events.Close()
	byID := make(map[string]qpEntry, len(entries))
	for _, e := range entries {
		byID[e.id] = e
	}
	for i := range p.live.binding.Browse.Rows {
		if src, ok := byID[p.live.binding.Browse.Rows[i].ID]; ok {
			p.live.binding.Browse.Rows[i].SourceAppName = src.sourceAppName
			p.live.binding.Browse.Rows[i].SourceAppIcon = src.sourceAppIcon
		}
	}
	p.entries = entries
	p.rows = entries
	p.live.seen = p.live.binding.Browse.Revision
	p.live.contentSeen = p.live.binding.Browse.ContentRevision
}

func qpTestSolidIconSource(t *testing.T, fill color.RGBA) (ui.ImageSource, []byte) {
	t.Helper()
	raw := proof.SolidPNG(t, 24, 24, fill)
	src, err := ui.DecodeImage(raw)
	if err != nil {
		t.Fatalf("decode solid icon png: %v", err)
	}
	return src, raw
}

func qpHasNearColor(img *image.RGBA, rect ui.Rect, want color.RGBA, tol int) bool {
	b := img.Bounds()
	minX := max(b.Min.X, int(rect.X))
	minY := max(b.Min.Y, int(rect.Y))
	maxX := min(b.Max.X, int(rect.X+rect.W))
	maxY := min(b.Max.Y, int(rect.Y+rect.H))
	absDiff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	for y := minY; y < maxY; y++ {
		for x := minX; x < maxX; x++ {
			c := img.RGBAAt(x, y)
			if absDiff(c.R, want.R) <= tol && absDiff(c.G, want.G) <= tol && absDiff(c.B, want.B) <= tol {
				return true
			}
		}
	}
	return false
}

func TestQuickPanelProjectsSourceApplicationFromLiveEntries(t *testing.T) {
	_, iconPNG := qpTestSolidIconSource(t, color.RGBA{R: 220, G: 50, B: 47, A: 255})
	p := &View{queue: fixtureQueue(),
		theme:   "light",
		visible: true,
		hovered: -1,
	}
	bindFixtureQuick(t, p)
	l := p.live.binding
	now := time.Now().UnixMilli()
	l.Browse.Items = map[string]api.HistoryItem{
		"with-icon": {
			ID:        "with-icon",
			Kind:      "text",
			CreatedAt: now,
			SourceApplication: &sourceapp.Application{
				Platform:    "darwin",
				Identifier:  "com.microsoft.VSCode",
				Name:        "VS Code",
				Attribution: "source_marker",
				IconPNG:     iconPNG,
			},
		},
		"name-only": {
			ID:        "name-only",
			Kind:      "text",
			CreatedAt: now - 1000,
			SourceApplication: &sourceapp.Application{
				Platform:    "linux",
				Identifier:  "org.example.Tool",
				Name:        "InternalTool",
				Attribution: "source_marker",
			},
		},
		"no-app": {
			ID:        "no-app",
			Kind:      "text",
			CreatedAt: now - 2000,
		},
	}
	p.live.binding.Browse.Rows = []browse.Entry{
		browse.ProjectHistory(l.Browse.Items["with-icon"]),
		browse.ProjectHistory(l.Browse.Items["name-only"]),
		browse.ProjectHistory(l.Browse.Items["no-app"]),
	}
	l.Browse.Loaded = true
	l.Browse.DisplayedKey = p.live.binding.Browse.QueryKey()
	l.Browse.Revision++

	p.Poll()

	if len(p.rows) != 3 {
		t.Fatalf("expected 3 projected rows, got %d", len(p.rows))
	}
	if p.rows[0].sourceAppName != "VS Code" || p.rows[0].sourceAppIcon == nil {
		t.Fatalf("expected VS Code with decoded icon, got name=%q icon=%v", p.rows[0].sourceAppName, p.rows[0].sourceAppIcon != nil)
	}
	if p.rows[1].sourceAppName != "InternalTool" || p.rows[1].sourceAppIcon != nil {
		t.Fatalf("expected InternalTool without icon, got name=%q icon=%v", p.rows[1].sourceAppName, p.rows[1].sourceAppIcon != nil)
	}
	if p.rows[2].sourceAppName != "" || p.rows[2].sourceAppIcon != nil {
		t.Fatalf("expected empty source app for no-app entry, got name=%q icon=%v", p.rows[2].sourceAppName, p.rows[2].sourceAppIcon != nil)
	}
}

func TestQuickPanelPlanBSourceAppIconAndFallbackRendering(t *testing.T) {
	red := color.RGBA{R: 220, G: 38, B: 38, A: 255}
	green := color.RGBA{R: 22, G: 163, B: 74, A: 255}
	redIcon, _ := qpTestSolidIconSource(t, red)
	greenIcon, _ := qpTestSolidIconSource(t, green)

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run(theme, func(t *testing.T) {
			entries := []qpEntry{
				{id: "a1", title: "VS Code snippet", text: "func main() {}", kind: panelmodel.Code, source: "本机", age: "刚刚", sourceAppName: "VS Code", sourceAppIcon: redIcon},
				{id: "a2", title: "Chrome error log", text: "502 Bad Gateway", kind: panelmodel.Text, source: "本机", age: "2m", sourceAppName: "Google Chrome", sourceAppIcon: greenIcon},
				{id: "a3", title: "Name only fallback", text: "trace_id=1", kind: panelmodel.Text, source: "Linux", age: "5m", sourceAppName: "InternalTool"},
				{id: "a4", title: "No app fallback", text: "from phone", kind: panelmodel.Link, source: "iPhone", age: "10m"},
			}
			p := &View{queue: fixtureQueue(),
				theme:    theme,
				visible:  true,
				hovered:  -1,
				keyboard: true,
			}
			qpBindStaticEntries(t, p, entries)

			tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: dark})
			img := tt.Image()

			for _, title := range []string{"VS Code snippet", "Chrome error log", "Name only fallback", "No app fallback"} {
				row, ok := tt.AccessByRole(ui.RoleButton, "历史："+title)
				if !ok {
					t.Fatalf("missing row %q", title)
				}
				if row.Bounds.H != 30 {
					t.Fatalf("row %q height = %v, want 30", title, row.Bounds.H)
				}
			}

			// Selected row (VS Code) and unselected row (Chrome) must both paint their app icon pixels in the leading slot.
			r0, _ := tt.AccessByRole(ui.RoleButton, "历史：VS Code snippet")
			lead0 := ui.Rect{X: r0.Bounds.X, Y: r0.Bounds.Y, W: 36, H: r0.Bounds.H}
			if !qpHasNearColor(img, lead0, red, 35) {
				t.Fatalf("expected VS Code icon color in selected row leading slot")
			}

			r1, _ := tt.AccessByRole(ui.RoleButton, "历史：Chrome error log")
			lead1 := ui.Rect{X: r1.Bounds.X, Y: r1.Bounds.Y, W: 36, H: r1.Bounds.H}
			if !qpHasNearColor(img, lead1, green, 35) {
				t.Fatalf("expected Chrome icon color in unselected row leading slot")
			}
		})
	}
}

func TestQuickPanelSatelliteHeaderShowsSourceAppAndUpdatesSizeKey(t *testing.T) {
	blueIcon, _ := qpTestSolidIconSource(t, color.RGBA{R: 37, G: 99, B: 235, A: 255})
	entries := []qpEntry{
		{id: "s1", title: "Code item", text: "fmt.Println(\"hello\")", kind: panelmodel.Code, source: "本机", age: "刚刚", sourceAppName: "VS Code", sourceAppIcon: blueIcon},
		{id: "s2", title: "Fallback item", text: "plain text", kind: panelmodel.Text, source: "iPhone", age: "5m"},
	}
	p := &View{queue: fixtureQueue(),
		theme:     "light",
		visible:   true,
		hovered:   -1,
		keyboard:  true,
		previewID: "s1",
	}
	qpBindStaticEntries(t, p, entries)

	k1 := p.satelliteSizeKey()
	if k1.entryAppName != "VS Code" || !k1.entryHasAppIcon {
		t.Fatalf("unexpected satellite size key for s1: %+v", k1)
	}
	w, h := p.SatelliteSize()
	sat1 := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: false})
	if !sat1.HasText("VS Code") {
		t.Fatalf("expected satellite header to display source app name VS Code")
	}

	// Switching to an entry without source app must update the size key and omit the app header.
	p.selected = 1
	p.previewID = "s2"
	k2 := p.satelliteSizeKey()
	if k2.entryAppName != "" || k2.entryHasAppIcon {
		t.Fatalf("unexpected satellite size key for s2: %+v", k2)
	}
	w2, h2 := p.SatelliteSize()
	sat2 := ui.NewTesterWith(p.DrawSatellite, float32(w2), float32(h2), ui.TesterOptions{Dark: false})
	if sat2.HasText("VS Code") {
		t.Fatalf("did not expect stale source app name in fallback satellite header")
	}
	if !sat2.HasText("文本 · 5m · 来自 iPhone") {
		t.Fatalf("expected fallback satellite header text")
	}
}

func TestQuickPanelImageGridAndMultiSelectWithSourceApp(t *testing.T) {
	purple := color.RGBA{R: 147, G: 51, B: 234, A: 255}
	purpleIcon, _ := qpTestSolidIconSource(t, purple)
	entries := []qpEntry{
		{id: "i1", title: "Figma mockup.png", text: "Figma mockup.png", kind: panelmodel.Image, source: "本机", age: "1m", sourceAppName: "Figma", sourceAppIcon: purpleIcon},
		{id: "i2", title: "Phone photo.jpg", text: "Phone photo.jpg", kind: panelmodel.Image, source: "iPhone", age: "3m"},
	}
	p := &View{queue: fixtureQueue(),
		theme:    "dark",
		visible:  true,
		hovered:  -1,
		keyboard: true,
	}
	qpBindStaticEntries(t, p, entries)
	p.search().Types = []string{"image"}

	tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
	tt.Frame() // Resolve the scroll viewport before measuring flexible grid rows.
	cell, ok := tt.AccessByRole(ui.RoleButton, "图片：Figma mockup.png")
	if !ok {
		t.Fatalf("missing image grid cell")
	}
	// Bottom-left quadrant of cell should contain the Figma icon color.
	bottomLeft := ui.Rect{X: cell.Bounds.X, Y: cell.Bounds.Y + cell.Bounds.H - 30, W: 32, H: 30}
	if !qpHasNearColor(tt.Image(), bottomLeft, purple, 40) {
		t.Fatalf("expected source app icon in bottom-left of image grid cell")
	}

	// Multi-select satellite renders selected entries with source app icons cleanly.
	p.search().Types = nil
	p.multiMode = true
	for _, id := range []string{"i1", "i2"} {
		row, _ := p.entryByID(id)
		p.addMultiEntry(row)
	}
	w, h := p.SatelliteSize()
	sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: true})
	if !sat.HasText("Figma mockup.png") {
		t.Fatalf("expected multi-select satellite to list selected entry")
	}
}
