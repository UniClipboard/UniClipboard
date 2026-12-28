package panel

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

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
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

	tt := ui.NewTesterWith(p.Draw, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	defer tt.Close()
	if scale != 1 {
		tt.SetScale(scale)
	}
	beforeImg := designspec.SettleIdleFrame(tt)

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
	// browse.View.LoadDetail runs tier upgrade (img-2: 256 -> 0) and downgrade
	// (img-1: 0 -> 256) while HTTP content fetches remain in flight.
	p.SelectRow(1)
	tt.Advance(200 * time.Millisecond)
	immediateImg := designspec.CloneRGBA(tt.Image())

	tt.Advance(40 * time.Millisecond)
	inFlightImg := designspec.CloneRGBA(tt.Image())

	releaseFetch()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(10 * time.Millisecond)
		if p.live.binding.Browse.Details.Pending() == 0 && p.live.binding.Browse.Selected == "img-2" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	tt.Frame()
	settledImg := designspec.CloneRGBA(tt.Image())

	// Verify tier upgrade/downgrade completed and retained thumbnail for instant demotion.
	if got := p.live.binding.Browse.Rows[1].Picture; got == nil || got.Edge != 0 || got.Thumbnail == nil || got.Thumbnail.Edge <= 0 {
		t.Fatalf("expected img-2 upgraded to edge=0 with retained thumbnail, got %+v", got)
	}
	if got := p.live.binding.Browse.Rows[0].Picture; got == nil || got.Edge <= 0 {
		t.Fatalf("expected img-1 downgraded to thumbnail tier (edge>0), got %+v", got)
	}

	// Switch back img-2 -> img-1: img-2 must demote instantly to its cached thumbnail
	// without dropping to shimmer or needing an IPC refetch.
	p.SelectRow(0)
	tt.Advance(200 * time.Millisecond)
	backImg := designspec.CloneRGBA(tt.Image())
	if got := p.live.binding.Browse.Rows[1].Picture; got == nil || got.Edge <= 0 {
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
	if designspec.ShouldSaveShot(shotDir, len(vs) > 0) {
		outImg := immediateImg
		if len(vs) > 0 {
			outImg = designspec.AnnotateImage(immediateImg, vs, scale)
		}
		scaleTag := fmt.Sprintf("%.0fx", scale)
		designspec.SaveShot(t, shotDir, "media-"+strings.ToLower(contract.ID)+"-"+theme+"-"+locale+"-"+scaleTag+".png", outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("selection media continuity violations:\n%s", designspec.FormatViolations(vs))
	}
}

func quickPanelMediaButtonLabel(p *View, imageGrid bool, title string) string {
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

func newQuickPanelMediaFixture(t *testing.T, theme, locale string, imageGrid bool) (*View, func()) {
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
		return panelMediaTransport(func(r *http.Request) (*http.Response, error) {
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

	session := win.NewPanel(ctx, client, config.State{}, previewhost.Originals)
	// The rows below are the settled search result. Only the content
	// transport should run while the selection changes.
	session.History = &historyapp.Session{}
	live := opening.New(session.Browser)
	setFixtureLanguage(live, locale)
	live.Browse.Loaded = true
	fixtureSession(live).Observer.Wake = live.Owner.Post
	t.Cleanup(live.Owner.Close)
	t.Cleanup(live.Events.Close)

	specs := []struct {
		id    string
		title string
		edge  int
	}{
		{id: "img-1", title: "Red.png", edge: 0},
		{id: "img-2", title: "Blue.png", edge: 256},
		{id: "img-3", title: "Green.png", edge: 256},
	}
	live.Browse.Rows = nil
	live.Browse.Selected = "img-1"
	for _, s := range specs {
		var media browse.Media
		decoder := media.Decoder()
		decoder.Originals = previewhost.Originals
		picture, problem := historyapp.ReadPreviewImage(ctx, bytes.NewReader(rawByID[s.id]), s.edge, decoder)
		media.Bind(history.Detail{Picture: picture}, browse.Media{}, false)
		pic, errMsg := media.Picture, browse.DetailMessage(problem)
		if errMsg != "" || pic == nil {
			t.Fatalf("readPreviewImage(%s, edge=%d) failed: %s", s.id, s.edge, errMsg)
		}
		live.Browse.Items[s.id] = api.HistoryItem{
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
		details := live.Browse.Details.(*historyapp.Details)
		if details.Content == nil {
			details.Content = map[string]historyapp.Detail{}
		}
		details.Content[e.ID] = historyapp.Detail{ID: e.ID, Picture: picture}
		live.Browse.InstallMedia(e.ID, media)
		live.Browse.Rows = append(live.Browse.Rows, e)
	}

	p := NewView(live, session.Queue, theme, nil)
	p.expanded = true
	if imageGrid {
		p.search().Types = []string{"image"}
	}
	live.Browse.RequestedKey = live.Browse.QueryKey()
	live.Browse.DisplayedKey = live.Browse.RequestedKey
	live.Browse.Details.(*historyapp.Details).Window = []string{"img-1", "img-2", "img-3"}
	live.Browse.Revision = 1
	live.Browse.ContentRevision = 1
	p.Poll()
	p.selected = 0
	p.previewID = "img-1"
	p.previewDue = time.Time{}
	for i := range live.Browse.Rows {
		if live.Browse.Rows[i].Picture == nil {
			t.Fatalf("fixture entry %q lost picture during setup", live.Browse.Rows[i].ID)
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

type panelMediaTransport func(*http.Request) (*http.Response, error)

func (f panelMediaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
