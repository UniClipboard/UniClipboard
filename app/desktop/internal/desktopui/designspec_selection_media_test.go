package desktopui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func runQuickPanelSelectionMediaSpec(t *testing.T, spec *designspec.CompiledSpec, contract designspec.SelectionMediaInteractionSpec, imageGrid bool) {
	t.Helper()
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	themes := spec.Laws.Matrix.Themes
	locales := []string{"zh-CN"}
	scales := spec.Laws.Matrix.Scales
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		themes = spec.Laws.FullMatrix.Themes
		locales = spec.Laws.FullMatrix.Locales
		scales = spec.Laws.FullMatrix.Scales
	}
	vp := designspec.Viewport{Name: "default", Width: 560, Height: 420}

	for _, theme := range themes {
		for _, locale := range locales {
			for _, scale := range scales {
				scaleTag := fmt.Sprintf("%.0fx", scale)
				name := theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
				t.Run(name, func(t *testing.T) {
					runQuickPanelSelectionMediaCell(t, contract, imageGrid, theme, locale, vp, scale, shotDir)
				})
			}
		}
	}
}

func runQuickPanelSelectionMediaCell(
	t *testing.T,
	contract designspec.SelectionMediaInteractionSpec,
	imageGrid bool,
	theme, locale string,
	vp designspec.Viewport,
	scale float32,
	shotDir string,
) {
	t.Helper()
	p, releaseFetch := newQuickPanelMediaFixture(t, theme, locale, imageGrid)
	defer releaseFetch()

	tt := ui.NewTesterWith(p.panel, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	defer tt.Close()
	if scale != 1 {
		tt.SetScale(scale)
	}
	beforeImg := settleIdleFrame(tt)

	prevLabel, nextLabel := quickPanelMediaButtonLabel(p, imageGrid, "Red.png"), quickPanelMediaButtonLabel(p, imageGrid, "Blue.png")
	prevNode, ok := tt.AccessByRole(ui.RoleButton, prevLabel)
	if !ok {
		t.Fatalf("baseline previous button %q not found", prevLabel)
	}
	nextNode, ok := tt.AccessByRole(ui.RoleButton, nextLabel)
	if !ok {
		t.Fatalf("baseline next button %q not found", nextLabel)
	}
	targets := []designspec.SelectionMediaTarget{
		{
			Role:        "previous_selected",
			Label:       prevLabel,
			ControlRect: prevNode.Bounds,
			SampleRect:  quickPanelMediaSampleRect(prevNode.Bounds, imageGrid),
		},
		{
			Role:        "new_selected",
			Label:       nextLabel,
			ControlRect: nextNode.Bounds,
			SampleRect:  quickPanelMediaSampleRect(nextNode.Bounds, imageGrid),
		},
	}

	// Switch selection from img-1 -> img-2 and trigger previewID update so
	// viewBinding.loadDetail runs tier upgrade (img-2: 256 -> 0) and downgrade
	// (img-1: 0 -> 256) while HTTP content fetches remain in flight.
	p.selectRow(1)
	tt.Advance(200 * time.Millisecond)
	immediateImg := cloneRGBA(tt.Image())

	tt.Advance(40 * time.Millisecond)
	inFlightImg := cloneRGBA(tt.Image())

	releaseFetch()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(10 * time.Millisecond)
		if p.live.binding.read.Details.Pending() == 0 && p.live.binding.read.Selected == "img-2" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	tt.Frame()
	settledImg := cloneRGBA(tt.Image())

	// Verify tier upgrade/downgrade completed and retained thumbnail for instant demotion.
	if got := fixturePicture(p.live.binding, "img-2"); got == nil || got.Edge != 0 || got.Thumbnail == nil || got.Thumbnail.Edge <= 0 {
		t.Fatalf("expected img-2 upgraded to edge=0 with retained thumbnail, got %+v", got)
	}
	if got := fixturePicture(p.live.binding, "img-1"); got == nil || got.Edge <= 0 {
		t.Fatalf("expected img-1 downgraded to thumbnail tier (edge>0), got %+v", got)
	}

	// Switch back img-2 -> img-1: img-2 must demote instantly to its cached thumbnail
	// without dropping to shimmer or needing an IPC refetch.
	p.selectRow(0)
	tt.Advance(200 * time.Millisecond)
	backImg := cloneRGBA(tt.Image())
	if got := fixturePicture(p.live.binding, "img-2"); got == nil || got.Edge <= 0 {
		t.Fatalf("expected img-2 to demote instantly to thumbnail tier on switch back, got %+v", got)
	}

	evalCtx := designspec.EvalContext{
		Scene:    contract.Scene,
		Theme:    theme,
		Locale:   locale,
		Viewport: vp,
		Scale:    scale,
	}
	vs := designspec.EvaluateSelectionMediaContinuity(designspec.SelectionMediaInput{
		Contract:  contract,
		Context:   evalCtx,
		BeforeImg: beforeImg,
		Targets:   targets,
		Frames: []designspec.SelectionMediaFrame{
			{Name: "switch-immediate", Img: immediateImg},
			{Name: "switch-inflight", Img: inFlightImg},
			{Name: "switch-settled", Img: settledImg},
			{Name: "switch-back", Img: backImg},
		},
	})
	if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
		outImg := immediateImg
		if len(vs) > 0 {
			outImg = designspec.AnnotateImage(immediateImg, vs, scale)
		}
		scaleTag := fmt.Sprintf("%.0fx", scale)
		saveDesignSpecShot(t, shotDir, "media-"+strings.ToLower(contract.ID)+"-"+theme+"-"+locale+"-"+scaleTag+".png", outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("selection media continuity violations:\n%s", designspec.FormatViolations(vs))
	}
}

func quickPanelMediaButtonLabel(p *quickPanelState, imageGrid bool, title string) string {
	if imageGrid {
		return p.tr("图片：") + title
	}
	return p.tr("历史：") + title
}

func quickPanelMediaSampleRect(b ui.Rect, imageGrid bool) ui.Rect {
	if imageGrid {
		return ui.Rect{
			X: b.X + b.W*0.25,
			Y: b.Y + b.H*0.20,
			W: b.W * 0.50,
			H: b.H * 0.45,
		}
	}
	// List row leading thumbnail is 24x16 at (row.X+6, row.Y+7) with Radius(3).
	return ui.Rect{
		X: b.X + 9,
		Y: b.Y + 10,
		W: 18,
		H: 10,
	}
}

func newQuickPanelMediaFixture(t *testing.T, theme, locale string, imageGrid bool) (*quickPanelState, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	rawByID := map[string][]byte{
		"img-1": encodeSolidTestPNG(t, 320, 320, color.RGBA{220, 48, 48, 255}),
		"img-2": encodeSolidTestPNG(t, 320, 320, color.RGBA{36, 108, 230, 255}),
		"img-3": encodeSolidTestPNG(t, 320, 320, color.RGBA{30, 168, 92, 255}),
	}
	release := make(chan struct{})
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(release)
		}
	}
	t.Cleanup(releaseOnce)

	client := api.NewClient("/nonexistent-test-sock")
	client.WrapTransport(func(_ http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			for id, raw := range rawByID {
				if strings.Contains(r.URL.Path, "/"+id+"/content") {
					hdr := make(http.Header)
					hdr.Set("Content-Type", "image/png")
					return &http.Response{
						StatusCode:    http.StatusOK,
						Header:        hdr,
						ContentLength: int64(len(raw)),
						Body:          io.NopCloser(bytes.NewReader(raw)),
						Request:       r,
					}, nil
				}
			}
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"error":"not found"}`)),
				Request:    r,
			}, nil
		})
	})

	d := newFixtureDesktop(t, "history", theme)
	d.page = ""
	setFixtureLanguage(d.live, locale)
	live := designFixtureBinding(ctx, d, client, make(chan func(), 16))
	d.attachFixture(live)
	t.Cleanup(live.owner.Close)

	specs := []struct {
		id    string
		title string
		edge  int
	}{
		{id: "img-1", title: "Red.png", edge: 0},
		{id: "img-2", title: "Blue.png", edge: 256},
		{id: "img-3", title: "Green.png", edge: 256},
	}
	d.live.read.Rows = nil
	d.live.read.Selected = "img-1"
	for _, s := range specs {
		var media browse.Media
		picture, problem := historyapp.ReadPreviewImage(ctx, bytes.NewReader(rawByID[s.id]), s.edge, fixtureDecoder(&media))
		media.Bind(history.Detail{Picture: picture}, browse.Media{}, false)
		pic, errMsg := media.Picture, browse.DetailMessage(problem)
		if errMsg != "" || pic == nil {
			t.Fatalf("readPreviewImage(%s, edge=%d) failed: %s", s.id, s.edge, errMsg)
		}
		live.read.Items[s.id] = api.HistoryItem{
			ID:       s.id,
			Kind:     "image",
			Revision: 1,
			Parts:    []api.HistoryPart{{Available: true, Kind: "representation", MIME: "image/png", Size: int64(len(rawByID[s.id]))}},
		}
		e := browse.Entry{
			ID:      s.id,
			Kind:    desktopkit.KindImage,
			Title:   s.title,
			Preview: s.title,
			Source:  "本机",
			Date:    "今天 10:46",
			Picture: pic,
		}
		seedFixtureDetail(live, e)
		d.live.read.Rows = append(d.live.read.Rows, e)
	}

	p := &quickPanelState{queue: fixtureQueue(),
		theme:    theme,
		visible:  true,
		hovered:  -1,
		keyboard: true,
		expanded: true,
		live:     &quickLive{binding: d.live, mergeDone: make(chan func(), 4)},
	}
	if imageGrid {
		p.search().Types = []string{"image"}
	}
	d.live.read.Multiple = true
	live.read.RequestedKey = d.live.read.QueryKey()
	live.read.DisplayedKey = live.read.RequestedKey
	live.read.Details.(*historyapp.Details).Window = []string{"img-1", "img-2", "img-3"}
	live.read.Revision = 1
	live.read.ContentRevision = 1
	p.live.poll(p)
	p.selected = 0
	p.previewID = "img-1"
	p.previewDue = time.Time{}
	for i := range d.live.read.Rows {
		if d.live.read.Rows[i].Picture == nil {
			t.Fatalf("fixture entry %q lost picture during setup", d.live.read.Rows[i].ID)
		}
	}
	return p, releaseOnce
}

func encodeSolidTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = c.R
		img.Pix[i+1] = c.G
		img.Pix[i+2] = c.B
		img.Pix[i+3] = c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}
