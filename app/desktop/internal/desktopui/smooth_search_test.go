package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func testBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 43, G: 127, B: 255, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func TestHistoryHighlightTermsCoverage(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	d.attachFixture(fixtureBinding(&fixtureOptions{}))
	// Span beyond the 90-rune title truncation must still be extracted from preview.
	longPreview := strings.Repeat("a", 100) + "TargetKeyword tail"
	v := browse.Entry{
		Title:      browse.ShortText(longPreview, 90),
		Preview:    longPreview,
		Highlights: []engineapi.HistorySearchRange{{Start: 100, End: 113}},
	}
	terms := d.live.read.RowTerms(v)
	if len(terms) != 1 || terms[0] != "TargetKeyword" {
		t.Fatalf("expected TargetKeyword from preview span, got %v", terms)
	}

	// Fallback to free-text query words while skipping filter tokens.
	d.live.read.Search.Query = "#work @mac /code Release alpha"
	fallback := d.live.read.RowTerms(browse.Entry{Title: "Release notes"})
	if len(fallback) != 2 || fallback[0] != "Release" || fallback[1] != "alpha" {
		t.Fatalf("expected free-text fallback [Release alpha], got %v", fallback)
	}
}

func newStaticLiveState() *viewBinding {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return fixtureBinding(&fixtureOptions{
		client: api.NewClient("/nonexistent-test-sock"),
		ctx:    ctx,

		results: make(chan func(), 4),

		items: map[string]api.HistoryItem{},

		loading: true, // keep poll() from launching a nil-client loadHistory

	})
}

func TestSmoothSearchSubtitleAndColdStartSkeleton(t *testing.T) {
	t.Run("stale-subtitle-preserved-during-pending-query", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		l := newStaticLiveState()
		l.read.Loaded = true
		l.read.ForegroundLoading = true
		l.read.LoadingSince = time.Now()
		l.read.RequestedKey = d.live.read.QueryKey()
		l.read.DisplayedKey = "old-key"
		d.attachFixture(l)
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
		wantCount := d.historyCountLabel()
		// Fast (<120ms) query keeps previous count visible without blanking to "".
		foundCount := false
		for _, txt := range tt.Texts() {
			if txt == wantCount {
				foundCount = true
				break
			}
		}
		if !foundCount {
			t.Fatalf("expected stale count %q preserved during fast pending query, texts=%v", wantCount, tt.Texts())
		}

		// Slow (>120ms) query still keeps previous results & subtitle while showing loading cues.
		d.live.read.LoadingSince = time.Now().Add(-300 * time.Millisecond)
		tt.Frame()
		_ = tt.Image()
		if !d.live.read.ShowForegroundLoading() {
			t.Fatal("expected showForegroundLoading after 120ms threshold")
		}
	})

	t.Run("cold-start-skeleton-keeps-split-geometry", func(t *testing.T) {
		for _, layout := range []string{"list", "grid"} {
			d := newFixtureDesktop(t, "history", "light")
			d.live.read.Layout = layout
			d.live.read.Rows = nil
			d.live.read.Selected = ""
			l := newStaticLiveState()
			l.read.Loaded = false
			l.read.ForegroundLoading = true
			l.read.LoadingSince = time.Now().Add(-250 * time.Millisecond)
			l.read.RequestedKey = d.live.read.QueryKey()
			d.attachFixture(l)
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
			_ = tt.Image()
			if tt.HasText("还没有剪贴板历史") || tt.HasText("正在读取历史…") {
				t.Fatalf("%s: cold start >120ms should render structural skeleton, not empty state or lone spinner text: %v", layout, tt.Texts())
			}
		}
	})
}

func TestProgressiveDetailAndHighlightViews(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		d := newFixtureDesktop(t, "history", theme)
		d.live.read.Search.Query = "release"
		l := newStaticLiveState()
		l.read.Loaded = true
		l.read.DetailBusy = true
		l.read.DetailLoadingSince = time.Now().Add(-250 * time.Millisecond)
		l.read.RequestedKey = d.live.read.QueryKey()
		l.read.DisplayedKey = l.read.RequestedKey
		d.attachFixture(l)

		// 1. Long text detail loading shows preview with highlights + streaming tail shimmer.
		longText := "Desktop Alpha release checklist: " + strings.Repeat("verify smooth search transition ", 4)
		d.live.read.Rows = []browse.Entry{
			{
				ID: "txt-long", Kind: desktopkit.KindText, Title: "Desktop Alpha release checklist",
				Preview: longText, Date: "今天 18:20", Source: "local",
				Highlights: []engineapi.HistorySearchRange{{Start: 14, End: 21}},
			},
			{
				ID: "img-up", Kind: desktopkit.KindImage, Title: "release_spec.png",
				Preview: "release_spec.png", Date: "今天 18:10", Source: "local",
				Image:   testBitmap(64, 40),
				Picture: &browse.Image{Edge: 256},
			},
			{
				ID: "img-nil", Kind: desktopkit.KindImage, Title: "pending_thumb.png",
				Preview: "pending_thumb.png", Date: "今天 18:05", Source: "local",
			},
			{
				ID: "folder-1", Kind: desktopkit.KindFolder, Title: "release-artifacts/",
				Preview: "release-artifacts/", Date: "今天 18:00", Source: "local",
			},
		}
		d.selectEntry("txt-long")
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: theme == "dark"})
		if !tt.HasText(longText) {
			t.Fatalf("%s: expected loading preview text visible, got %v", theme, tt.Texts())
		}
		_ = tt.Image()

		// 2. Image upgrading from cached thumbnail (edge > 0 -> 0) shows blur-up + HD badge after 120ms.
		d.live.read.DetailBusy = false
		d.selectEntry("img-up")
		d.publishView()
		tt.Frame()
		if !tt.HasText("正在加载原图…") {
			t.Fatalf("%s: expected full-image upgrade badge on cached thumbnail, got %v", theme, tt.Texts())
		}
		_ = tt.Image()

		// 3. Uncached image (img == nil) renders shimmer placeholder without panic.
		d.live.read.DetailBusy = true
		d.selectEntry("img-nil")
		d.publishView()
		tt.Frame()
		_ = tt.Image()

		// 4. Folder detail loading renders structured skeleton rather than plain loading text.
		d.selectEntry("folder-1")
		d.publishView()
		tt.Frame()
		if tt.HasText("正在读取内容…") {
			t.Fatalf("%s: folder loading should render structured skeleton instead of plain loading text", theme)
		}
		_ = tt.Image()

		// 5. Grid view + Grid Detail Drawer with search highlights & shimmer image card.
		d.live.read.Layout = "grid"
		d.inspector = true
		d.selectEntry("txt-long")
		d.publishView()
		tt.Frame()
		_ = tt.Image()
	}
}

func TestQuickPanelDebouncePreservesRows(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	d.attachFixture(newStaticLiveState())
	d.live.read.Loaded = true
	p := &quickPanelState{queue: fixtureQueue(),
		theme: "light",

		visible:  true,
		hovered:  -1,
		keyboard: true,
		live:     &quickLive{binding: d.live},
		rows: []qpEntry{
			{id: "q1", title: "docker compose up --build", kind: panelmodel.Code, source: "本机", age: "18:20"},
			{id: "q2", title: "Desktop Alpha release notes", kind: panelmodel.Text, source: "本机", age: "18:10"},
		},
	}
	p.now = time.Now()
	editFixtureSearch(d.live, "docker")
	p.queryDue = p.now.Add(300 * time.Millisecond)

	if len(p.rows) == 0 {
		t.Fatal("fixture quick panel rows unexpectedly empty")
	}
	firstTitle := p.rows[0].title

	tt := ui.NewTesterWith(p.panel, 600, 440, ui.TesterOptions{Now: p.now})
	if tt.HasText("正在搜索…") {
		t.Fatalf("quick panel must not wipe existing rows with 正在搜索… during 300ms debounce: %v", tt.Texts())
	}
	if !tt.HasText(firstTitle) {
		t.Fatalf("expected existing quick panel row %q preserved during debounce, got %v", firstTitle, tt.Texts())
	}

	// Only when rows are empty during pending debounce/load should 正在搜索… appear.
	p.rows = nil
	p.update()
	tt.Frame()
	if !tt.HasText("正在搜索…") {
		t.Fatalf("expected 正在搜索… when quick panel has zero rows during pending search, got %v", tt.Texts())
	}

	// Verify qpMarkedSpans uses live query while staleQuery is true.
	entryWithOldSpans := qpEntry{
		title:      "docker compose up",
		highlights: []engineapi.HistorySearchRange{{Start: 7, End: 14}}, // old span for "compose"
	}
	spans := qpMarkedSpans(entryWithOldSpans, "docker", false, true, s.RGB(20, 20, 20), s.RGB(100, 100, 100))
	if len(spans) != 2 || spans[0].Text != "docker" || s.Resolve(spans[0].Style).Background() == (s.Color{}) || spans[1].Text != " compose up" || s.Resolve(spans[1].Style).Background() != (s.Color{}) {
		t.Fatalf("expected coalesced live query 'docker' highlight instead of stale 'compose' span, got %+v", spans)
	}
}

func TestSelectionContinuityVsScopeSwitch(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "unic-smooth-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	makeHit := func(id, text string, pinned bool) api.HistorySearchHit {
		tags := []string{}
		if pinned {
			tags = []string{"favorite"}
		}
		return api.HistorySearchHit{
			Item: api.HistoryItem{
				ID:        id,
				Kind:      "text",
				Revision:  1,
				CreatedAt: time.Now().UnixMilli(),
				Tags:      tags,
			},
			Preview: engineapi.HistorySearchPreview{Text: text},
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-smooth", Name: "TestMac"})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.PluginInfo{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"parts": []map[string]any{{"kind": "text", "mime": "text/plain", "text": "body"}}})
	})
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /v1/history/search/counts", func(w http.ResponseWriter, r *http.Request) {
		var req engineapi.HistorySearchCountsRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		counts := make([]uint64, len(req.Queries))
		_ = json.NewEncoder(w).Encode(map[string]any{"counts": counts})
	})
	mux.HandleFunc("POST /v1/history/search/candidates", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []any{}})
	})
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}, Revision: 1})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		var req engineapi.HistorySearchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		q := req.Query
		var hits []api.HistorySearchHit
		if len(q.Tags) > 0 && q.Tags[0] == "favorite" {
			hits = []api.HistorySearchHit{makeHit("h3", "Favorite release", true), makeHit("h1", "Alpha release", true)}
		} else if len(q.TextTerms) > 0 && q.TextTerms[0] == "only-h1" {
			hits = []api.HistorySearchHit{makeHit("h1", "only-h1 release", true)}
		} else if len(q.TextTerms) > 0 && q.TextTerms[0] == "release" {
			hits = []api.HistorySearchHit{makeHit("h1", "Alpha release", true), makeHit("h2", "Beta release", false)}
		} else {
			hits = []api.HistorySearchHit{makeHit("h1", "Alpha release", true), makeHit("h2", "Beta release", false), makeHit("h3", "Favorite release", true)}
		}
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: hits, HistoryRevision: 1})
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := fixtureDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d

	spin := func(label string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			d.live.advance(d)
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s (loaded=%v loading=%v selected=%q kind=%q entries=%d)",
			label, d.live.read.Loaded, d.live.read.Loading, d.live.read.Selected, d.live.read.LastResultKind, len(d.live.read.Rows))
	}

	// 1. Cold start loads initial items and selects h1.
	spin("cold load", func() bool { return d.live.read.Loaded && !d.live.read.Loading && len(d.live.read.Rows) == 3 })
	if d.live.read.Selected != "h1" || d.live.read.LastResultKind != "cold" {
		t.Fatalf("cold load: selected=%q kind=%q, want h1/cold", d.live.read.Selected, d.live.read.LastResultKind)
	}

	// 2. User selects h2 and refines query in same scope; h2 remains in results -> stays selected!
	d.selectEntry("h2")
	d.live.read.Search.Query = "release"
	spin("refine keep selection", func() bool { return !d.live.read.Loading && d.live.read.DisplayedKey == d.live.read.QueryKey() })
	if d.live.read.Selected != "h2" {
		t.Fatalf("expected selection continuity to keep h2, got %q", d.live.read.Selected)
	}
	if d.live.read.LastResultKind != "refine" {
		t.Fatalf("expected lastResultKind=refine, got %q", d.live.read.LastResultKind)
	}

	// 3. Refine query so h2 is filtered out -> falls back to first result h1.
	d.live.read.Search.Query = "only-h1"
	spin("refine fallback", func() bool { return !d.live.read.Loading && d.live.read.DisplayedKey == d.live.read.QueryKey() })
	if d.live.read.Selected != "h1" || d.live.read.LastResultKind != "refine" {
		t.Fatalf("expected fallback to h1/refine, got %q/%q", d.live.read.Selected, d.live.read.LastResultKind)
	}

	// 4. Switch sidebar scope (all -> pinned): even though h1 is still in hits, scope switch selects first item h3.
	d.live.read.Search.Query = ""
	d.live.read.Scope.Value = "pinned"
	spin("scope switch", func() bool { return !d.live.read.Loading && d.live.read.DisplayedKey == d.live.read.QueryKey() })
	if d.live.read.Selected != "h3" || d.live.read.LastResultKind != "scope" {
		t.Fatalf("expected scope switch to select h3/scope, got %q/%q", d.live.read.Selected, d.live.read.LastResultKind)
	}
}

func makeShowcaseBitmap(w, h int, accent color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(1, h-1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(1, w-1))
			r := uint8(float64(accent.R)*(1-0.45*tx) + 20*ty)
			g := uint8(float64(accent.G)*(1-0.35*ty) + 60*tx)
			b := uint8(min(255, int(float64(accent.B)*(0.75+0.25*ty)+35*tx)))
			// Crisp geometric card grid inside the graphic so blur-up vs sharp is unmistakable.
			if x >= w/10 && x <= w*9/10 && y >= h/8 && y <= h*7/8 {
				r = uint8(min(255, int(r)/2+16))
				g = uint8(min(255, int(g)/2+20))
				b = uint8(min(255, int(b)/2+30))
				if (x-w/10 < 3) || (w*9/10-x < 3) || (y-h/8 < 3) || (h*7/8-y < 3) {
					r, g, b = 220, 234, 255
				}
				// High-contrast mock UI bars inside card.
				if y >= h*2/8 && y <= h*2/8+h/14 && x >= w*2/10 && x <= w*5/10 {
					r, g, b = 248, 250, 255
				}
				if y >= h*3/8 && y <= h*3/8+h/22 && x >= w*2/10 && x <= w*7/10 {
					r, g, b = 165, 200, 255
				}
				if y >= h*5/10 && y <= h*78/100 && x >= w*2/10 && x <= w*46/100 {
					r, g, b = 74, 152, 255
					if (x/12+y/12)%2 == 0 {
						r, g, b = 122, 184, 255
					}
				}
				if y >= h*5/10 && y <= h*62/100 && x >= w*50/100 && x <= w*82/100 {
					r, g, b = 56, 205, 165
				}
				if y >= h*66/100 && y <= h*78/100 && x >= w*50/100 && x <= w*82/100 {
					r, g, b = 250, 176, 68
				}
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	if bm, err := ui.DecodeBitmap(buf.Bytes()); err == nil {
		return bm
	}
	return ui.NewBitmap(img)
}

func savePNGFile(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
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

func makeEvidenceEntries(fullImg, thumbImg *ui.Bitmap) []browse.Entry {
	longText := "Desktop Alpha build 4 release checklist: verify BoardUI search smoothness, stale subtitle preservation, and Quick Panel debounce latency."
	longFull := longText + "\n\n1. Confirm 2px top hairline progress bar glides smoothly during >120ms queries.\n2. Verify search highlights cover List Title, Excerpt, Grid Cards, Detail & Quick Panel.\n3. Confirm selection continuity keeps the active item selected across same-scope refinements."
	return []browse.Entry{
		{
			ID: "e1", Kind: desktopkit.KindText, Title: "Desktop Alpha build 4 release checklist",
			Preview: longText, Text: longFull, Date: "今天 18:24", Source: "local",
			SourceAppName: "Cursor", Pinned: true, Tags: []string{"work"}, Size: "268 字符",
			Highlights: []engineapi.HistorySearchRange{{Start: 22, End: 29}},
		},
		{
			ID: "e2", Kind: desktopkit.KindCode, Title: "docker compose up -d --build && go test -race ./app/desktop/...",
			Preview: "docker compose up -d --build && go test -race ./app/desktop/... -run Release",
			Text:    "# Verify release build & desktop smoothness tests\ndocker compose up -d --build\ngo test -race ./app/desktop/internal/desktopui -run TestSelectionContinuity",
			Date:    "今天 18:10", Source: "local", SourceAppName: "WezTerm", Tags: []string{"work"}, Size: "152 字符",
			Highlights: []engineapi.HistorySearchRange{{Start: 69, End: 76}},
		},
		{
			ID: "e3", Kind: desktopkit.KindImage, Title: "BoardUI_Release_Spec.png",
			Preview: "BoardUI_Release_Spec.png", Date: "今天 17:52", Source: "local",
			SourceAppName: "Figma", Pinned: true, Tags: []string{"design"}, Size: "1600 × 1000 · 286 KB",
			Image: fullImg, Picture: &browse.Image{Bitmap: fullImg, Edge: 0, Width: 1600, Height: 1000, Released: true},
		},
		{
			ID: "e4", Kind: desktopkit.KindText, Title: "Unic · History Search Contract Release Spec",
			Preview: "https://github.com/UniClipboard/uniclipboard/blob/main/docs/contracts/history-search-contract.md",
			Text:    "https://github.com/UniClipboard/uniclipboard/blob/main/docs/contracts/history-search-contract.md",
			Date:    "今天 17:15", Source: "local", SourceAppName: "Safari", Size: "96 字符",
		},
		{
			ID: "e5", Kind: desktopkit.KindImage, Title: "QuickPanel_Release_Capture.png",
			Preview: "QuickPanel_Release_Capture.png", Date: "今天 16:40", Source: "local",
			SourceAppName: "CleanShot X", Size: "2560 × 1440 · 512 KB",
			// Intentionally uncached image thumbnail for shimmer proof.
			Image: nil,
		},
		{
			ID: "e6", Kind: desktopkit.KindFolder, Title: "release-alpha-4-artifacts/",
			Preview: "release-alpha-4-artifacts/", Date: "昨天 22:05", Source: "local",
			SourceAppName: "Finder", Size: "14 个文件 · 8.4 MB",
		},
	}
}

// TestCaptureSmoothSearchEvidence renders real mygo HiDPI screenshots and animation frame
// sequences when UNIC_SMOOTH_SEARCH_EVIDENCE is set to an output directory.
func TestCaptureSmoothSearchEvidence(t *testing.T) {
	dir := os.Getenv("UNIC_SMOOTH_SEARCH_EVIDENCE")
	if dir == "" {
		t.Skip("set UNIC_SMOOTH_SEARCH_EVIDENCE to generate visual evidence")
	}

	fullImg := makeShowcaseBitmap(640, 400, color.RGBA{R: 37, G: 99, B: 235, A: 255})
	thumbImg := makeShowcaseBitmap(128, 80, color.RGBA{R: 37, G: 99, B: 235, A: 255})

	// ---------------- 1. Static 2x HiDPI Screenshots ----------------
	// Shot 01: List + Detail search highlights (Light)
	{
		d := newFixtureDesktop(t, "history", "light")
		l := newStaticLiveState()
		l.read.Loaded = true
		d.live.read.Search.Query = "release"
		l.read.RequestedKey = d.live.read.QueryKey()
		l.read.DisplayedKey = l.read.RequestedKey
		d.attachFixture(l)
		d.live.read.Rows = makeEvidenceEntries(fullImg, thumbImg)
		d.selectEntry("e1")
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Advance(240 * time.Millisecond)
		savePNGFile(t, filepath.Join(dir, "01-search-highlights-list-light.png"), tt.Image())
	}

	// Shot 02: Grid + 436px Floating Detail Drawer + Shimmer uncached image card + Highlights (Dark)
	{
		d := newFixtureDesktop(t, "history", "dark")
		d.live.read.Layout = "grid"
		d.inspector = true
		d.live.read.Search.Query = "release"
		l := newStaticLiveState()
		l.read.Loaded = true
		l.read.RequestedKey = d.live.read.QueryKey()
		l.read.DisplayedKey = l.read.RequestedKey
		d.attachFixture(l)
		d.live.read.Rows = makeEvidenceEntries(fullImg, thumbImg)
		d.selectEntry("e2")
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: true})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Advance(320 * time.Millisecond)
		savePNGFile(t, filepath.Join(dir, "02-search-highlights-grid-drawer-dark.png"), tt.Image())
	}

	// Shot 03: Slow Query (>120ms) — 2px Top Hairline Progress + Inline Spinner + Muted Subtitle + Coordinated Dual-Pane Dim
	{
		d := newFixtureDesktop(t, "history", "light")
		d.live.read.Search.Query = "release"
		l := newStaticLiveState()
		l.read.Loaded = true
		l.read.ForegroundLoading = true
		l.read.LoadingSince = time.Now().Add(-360 * time.Millisecond)
		l.read.RequestedKey = d.live.read.QueryKey()
		l.read.DisplayedKey = "prev-query"
		d.attachFixture(l)
		d.live.read.Rows = makeEvidenceEntries(fullImg, thumbImg)
		d.selectEntry("e1")
		var now func() time.Time
		tt := ui.NewTesterWith(func() {
			now = ui.Current().Now
			d.view()
		}, 1120, 688, ui.TesterOptions{})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		// Land the 1050ms hairline sweep squarely across the center of the toolbar.
		for {
			tt.Advance(40 * time.Millisecond)
			phase := float32(now().UnixNano()%(1050*time.Millisecond).Nanoseconds()) / float32((1050 * time.Millisecond).Nanoseconds())
			if phase >= 0.42 && phase <= 0.58 {
				break
			}
		}
		savePNGFile(t, filepath.Join(dir, "03-slow-query-hairline-dual-dim.png"), tt.Image())
	}

	// Shot 04: Progressive Detail Image Blur-up (Cached Thumbnail -> Full-Res + "正在加载原图…" badge)
	{
		d := newFixtureDesktop(t, "history", "light")
		l := newStaticLiveState()
		l.read.Loaded = true
		l.read.DetailLoadingSince = time.Now().Add(-300 * time.Millisecond)
		l.read.RequestedKey = d.live.read.QueryKey()
		l.read.DisplayedKey = l.read.RequestedKey
		d.attachFixture(l)
		entries := makeEvidenceEntries(fullImg, thumbImg)
		entries[2].Image = thumbImg
		entries[2].Picture = &browse.Image{Bitmap: thumbImg, Edge: 256, Width: 1600, Height: 1000, Released: true}
		d.live.read.Rows = entries
		d.selectEntry("e3")
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Advance(200 * time.Millisecond)
		savePNGFile(t, filepath.Join(dir, "04-detail-blurup-hd-badge.png"), tt.Image())
	}

	// Shot 05: Cold-Start Structural Skeleton (>120ms, Split List + Detail preserved)
	{
		d := newFixtureDesktop(t, "history", "light")
		d.live.read.Rows = nil
		d.live.read.Selected = ""
		l := newStaticLiveState()
		l.read.Loaded = false
		l.read.ForegroundLoading = true
		l.read.LoadingSince = time.Now().Add(-350 * time.Millisecond)
		l.read.RequestedKey = d.live.read.QueryKey()
		d.attachFixture(l)
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Advance(200 * time.Millisecond)
		savePNGFile(t, filepath.Join(dir, "05-cold-start-structural-skeleton.png"), tt.Image())
	}

	// Shot 06: Quick Panel 300ms Debounce Stale-While-Revalidate (Rows preserved + Live Highlight + 2px Hairline)
	{
		d := newFixtureDesktop(t, "history", "light")
		l := newStaticLiveState()
		l.read.Loaded = true
		d.attachFixture(l)
		p := &quickPanelState{queue: fixtureQueue(),
			theme: "light", visible: true, hovered: -1, keyboard: true,
			live: &quickLive{binding: d.live},
			rows: []qpEntry{
				{id: "q1", title: "docker compose up -d --build && go test -race ./app/desktop/...", kind: panelmodel.Code, source: "MacBook Pro", age: "18:24", favorite: true},
				{id: "q2", title: "Desktop Alpha build 4 release checklist & docker verification", kind: panelmodel.Text, source: "MacBook Pro", age: "18:10"},
				{id: "q3", title: "BoardUI_Release_Spec.png", kind: panelmodel.Image, source: "MacBook Pro", age: "17:52"},
				{id: "q4", title: "https://github.com/UniClipboard/uniclipboard/blob/main/docs/contracts/history-search-contract.md", kind: panelmodel.Link, source: "iPhone", age: "17:15"},
				{id: "q5", title: "release-alpha-4-artifacts.pdf", kind: panelmodel.File, source: "Linux", age: "昨天"},
			},
		}
		editFixtureSearch(d.live, "docker")
		p.now = time.Now()
		p.queryDue = p.now.Add(2 * time.Second)
		tt := ui.NewTesterWith(p.panel, 600, 420, ui.TesterOptions{Now: p.now})
		tt.SetScale(2)
		for {
			tt.Advance(40 * time.Millisecond)
			p.queryDue = p.panelNow().Add(300 * time.Millisecond)
			p.update()
			phase := float32(p.panelNow().UnixNano()%(1050*time.Millisecond).Nanoseconds()) / float32((1050 * time.Millisecond).Nanoseconds())
			if phase >= 0.42 && phase <= 0.58 {
				break
			}
		}
		savePNGFile(t, filepath.Join(dir, "06-quick-panel-debounce-stale-keep.png"), tt.Image())
	}

	// ---------------- 2. Main Desktop Animation Frames (24 fps) ----------------
	{
		framesDir := filepath.Join(dir, "frames_main")
		frameIdx := 0
		const dt = 42 * time.Millisecond

		d := newFixtureDesktop(t, "history", "light")
		d.live.read.Rows = nil
		d.live.read.Selected = ""
		l := newStaticLiveState()
		l.read.Loaded = false
		l.read.ForegroundLoading = true
		l.read.LoadingSince = time.Now().Add(-300 * time.Millisecond)
		l.read.RequestedKey = d.live.read.QueryKey()
		d.attachFixture(l)

		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

		record := func(n int) {
			for i := 0; i < n; i++ {
				tt.Advance(dt)
				savePNGFile(t, filepath.Join(framesDir, fmt.Sprintf("f%04d.png", frameIdx)), tt.Image())
				frameIdx++
			}
		}

		// Phase A (1.4s): Cold-start structural skeleton with animated shimmer.
		record(34)

		// Phase B (1.4s): Cold load settles into List + Detail ("cold" transition).
		allEntries := makeEvidenceEntries(fullImg, thumbImg)
		l.read.Loaded = true
		l.read.ForegroundLoading = false
		l.read.LoadingSince = time.Time{}
		l.read.LastResultKind = "cold"
		l.read.DisplayedKey = d.live.read.QueryKey()
		l.read.ResultEpoch++
		d.live.read.Rows = allEntries
		d.selectEntry("e2") // User reading item #2 (code)
		record(32)

		// Phase C (1.8s): Slow search typing "release" (>120ms) — hairline glides, subtitle dims,
		// List+Detail dim in sync, NO blank wipe!
		d.live.read.Search.Query = "rel"
		l.read.ForegroundLoading = true
		l.read.LoadingSince = time.Now().Add(-200 * time.Millisecond)
		l.read.RequestedKey = d.live.read.QueryKey()
		record(14)
		d.live.read.Search.Query = "release"
		l.read.RequestedKey = d.live.read.QueryKey()
		record(30)

		// Phase D (1.6s): Refined results arrive — selection continuity keeps e2 selected!
		// Highlights update cleanly with ZERO vertical bounce.
		l.read.ForegroundLoading = false
		l.read.LoadingSince = time.Time{}
		l.read.LastResultKind = "refine"
		l.read.DisplayedKey = d.live.read.QueryKey()
		l.read.ResultEpoch++
		d.live.read.Rows = []browse.Entry{allEntries[0], allEntries[1], allEntries[2], allEntries[3]}
		// Keep e2 selected (same-scope continuity!)
		record(38)

		// Phase E (2.2s): Click image e3 -> Blur-up thumbnail + "正在加载原图…" badge -> sharpens!
		entriesBlur := make([]browse.Entry, len(d.live.read.Rows))
		copy(entriesBlur, d.live.read.Rows)
		entriesBlur[2].Image = thumbImg
		entriesBlur[2].Picture = &browse.Image{Bitmap: thumbImg, Edge: 256, Width: 1600, Height: 1000, Released: true}
		d.live.read.Rows = entriesBlur
		l.read.DetailLoadingSince = time.Now().Add(-250 * time.Millisecond)
		d.selectEntry("e3")
		record(28)

		// Full-res arrives -> smooth blur(6) -> blur(0) sharpening!
		entriesSharp := make([]browse.Entry, len(d.live.read.Rows))
		copy(entriesSharp, d.live.read.Rows)
		entriesSharp[2].Image = fullImg
		entriesSharp[2].Picture = &browse.Image{Bitmap: fullImg, Edge: 0, Width: 1600, Height: 1000, Released: true}
		d.live.read.Rows = entriesSharp
		l.read.DetailLoadingSince = time.Time{}
		record(26)

		// Phase F (2.2s): Switch to Grid View with highlights & shimmer card, then open 436px drawer!
		d.live.read.Rows = makeEvidenceEntries(fullImg, thumbImg)
		d.live.read.Layout = "grid"
		d.inspector = false
		record(26)
		d.selectEntry("e1")
		d.inspector = true
		record(28)
	}

	// ---------------- 3. Quick Panel Debounce Animation Frames (24 fps) ----------------
	{
		framesDir := filepath.Join(dir, "frames_qp")
		frameIdx := 0
		const dt = 42 * time.Millisecond

		d := newFixtureDesktop(t, "history", "light")
		l := newStaticLiveState()
		l.read.Loaded = true
		d.attachFixture(l)

		allRows := []qpEntry{
			{id: "q1", title: "Desktop Alpha build 4 release checklist", kind: panelmodel.Text, source: "MacBook Pro", age: "18:24", favorite: true},
			{id: "q2", title: "docker compose up -d --build && go test -race ./app/desktop/...", kind: panelmodel.Code, source: "Linux", age: "18:10"},
			{id: "q3", title: "BoardUI_Release_Spec.png", kind: panelmodel.Image, source: "MacBook Pro", age: "17:52"},
			{id: "q4", title: "https://github.com/UniClipboard/uniclipboard/blob/main/docs/contracts/history-search-contract.md", kind: panelmodel.Link, source: "iPhone", age: "17:15"},
			{id: "q5", title: "docker-release-checksums.txt", kind: panelmodel.File, source: "Linux", age: "昨天"},
		}
		p := &quickPanelState{queue: fixtureQueue(),
			theme: "light", visible: true, hovered: -1, keyboard: true,
			live: &quickLive{binding: d.live},
			rows: allRows,
		}
		tt := ui.NewTesterWith(p.panel, 600, 420, ui.TesterOptions{})

		record := func(n int) {
			for i := 0; i < n; i++ {
				tt.Advance(dt)
				savePNGFile(t, filepath.Join(framesDir, fmt.Sprintf("f%04d.png", frameIdx)), tt.Image())
				frameIdx++
			}
		}

		// Initial open
		record(16)
		// Typing "d" -> "do" -> "doc" -> "dock" -> "docker" across 300ms debounce (rows STAY visible!)
		for _, q := range []string{"d", "do", "doc", "dock", "docker"} {
			editFixtureSearch(d.live, q)
			p.queryChanged()
			record(10)
		}
		// Slow query completes after hairline sweep
		l.read.ForegroundLoading = true
		l.read.LoadingSince = time.Now().Add(-200 * time.Millisecond)
		p.queryDue = time.Time{}
		p.update()
		record(18)
		l.read.ForegroundLoading = false
		l.read.LoadingSince = time.Time{}
		p.rows = []qpEntry{allRows[1], allRows[4]}
		p.update()
		record(28)
	}
}

func TestSearchScrollsToTop(t *testing.T) {
	now := time.Now()
	day0 := now.UnixMilli()
	day2 := now.AddDate(0, 0, -2).UnixMilli()
	day4 := now.AddDate(0, 0, -4).UnixMilli()

	var allHits []api.HistorySearchHit
	var runHits []api.HistorySearchHit
	var runSubHits []api.HistorySearchHit
	addHit := func(id, text string, createdAt int64, matchRun, matchSub bool) {
		h := api.HistorySearchHit{
			Item: api.HistoryItem{
				ID:        id,
				Kind:      "text",
				Revision:  1,
				CreatedAt: createdAt,
			},
			Preview: engineapi.HistorySearchPreview{Text: text},
		}
		allHits = append(allHits, h)
		if matchRun {
			runHits = append(runHits, h)
		}
		if matchSub {
			runSubHits = append(runSubHits, h)
		}
	}
	// 15 recent items that do not match "run" so the first matching hit sits far
	// down in the unfiltered list (reproducing the stale-rowOf scroll jump).
	for i := range 15 {
		addHit(fmt.Sprintf("recent-%02d", i), fmt.Sprintf("recent note %02d", i), day0-int64(i*1000), false, false)
	}
	// 4 matching items on an older date; the first one is the top search hit.
	for i := range 4 {
		addHit(fmt.Sprintf("run-d2-%02d", i), fmt.Sprintf("local-runs top %02d", i), day2-int64(i*1000), true, true)
	}
	// 22 more matching items on an even older date so the search result list is scrollable.
	for i := range 22 {
		addHit(fmt.Sprintf("run-d4-%02d", i), fmt.Sprintf("local-runs older %02d", i), day4-int64(i*1000), true, i%2 == 0)
	}

	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			sock := filepath.Join(t.TempDir(), "s.sock")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()

			mux := http.NewServeMux()
			mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-scroll", Name: "TestMac"})
			})
			mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
			})
			mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
			mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.PluginInfo{}) })
			mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
			mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
			mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })
			mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"parts": []map[string]any{{"kind": "text", "mime": "text/plain", "text": "body"}}})
			})
			mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				<-r.Context().Done()
			})
			mux.HandleFunc("POST /v1/history/search/counts", func(w http.ResponseWriter, r *http.Request) {
				var req engineapi.HistorySearchCountsRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				_ = json.NewEncoder(w).Encode(map[string]any{"counts": make([]uint64, len(req.Queries))})
			})
			mux.HandleFunc("POST /v1/history/search/candidates", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []any{}})
			})
			mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}, Revision: 1})
			})
			mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
				var req engineapi.HistorySearchRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				hits := allHits
				if len(req.Query.TextTerms) > 0 {
					switch req.Query.TextTerms[0] {
					case "run":
						hits = runHits
					case "runs":
						hits = runSubHits
					}
				}
				_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: hits, HistoryRevision: 1})
			})

			srv := &http.Server{Handler: mux}
			go func() { _ = srv.Serve(ln) }()
			defer func() { _ = srv.Close() }()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			desktop := fixtureDesktop(ctx, api.NewClient(sock))
			defer desktop.Close()
			d := desktop.d
			d.live.read.Layout = layout

			tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
			spin := func(label string, cond func() bool) {
				t.Helper()
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					tt.Frame()
					if cond() {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("timeout: %s (loaded=%v loading=%v selected=%q entries=%d)",
					label, d.live.read.Loaded, d.live.read.Loading, d.live.read.Selected, len(d.live.read.Rows))
			}

			// 1. Cold load populates all 41 items; top item is recent-00.
			spin("cold load", func() bool {
				return d.live.read.Loaded && !d.live.read.Loading && len(d.live.read.Rows) == len(allHits)
			})
			tt.Frame()

			// 2. Search "run": first hit run-d2-00 was at index 15 in the previous list.
			// Results must be scrolled to the top so run-d2-00 is immediately visible.
			setQuery := func(q string) {
				d.live.read.Search.Query = q
				d.live.read.Search.Buffer = q
				d.live.read.Search.Start = len([]rune(q))
				d.live.read.Search.End = d.live.read.Search.Start
				d.applyLive()
			}
			setQuery("run")
			spin("search run", func() bool {
				return !d.live.read.Loading && d.live.read.DisplayedKey == d.live.read.QueryKey() && tt.HasText("local-runs top 00")
			})
			if d.live.read.Selected != "run-d2-00" {
				t.Fatalf("selected = %q, want run-d2-00", d.live.read.Selected)
			}
			if first, _ := d.list.VisibleRange(); first != 0 {
				t.Fatalf("after search run: VisibleRange first = %d, want 0", first)
			}
			if !tt.HasText("local-runs top 00") {
				t.Fatalf("after search run: top hit not visible in viewport, texts=%v", tt.Texts())
			}

			// 3. Scroll deep into the search results and select a surviving item, then refine to "runs".
			// Selection stays on run-d4-20 (sameScope continuity), and the list scrolls back to top.
			d.selectEntry("run-d4-20")
			d.list.ScrollTo("run-d4-20")
			spin("scroll away from top", func() bool {
				first, _ := d.list.VisibleRange()
				return first > 0
			})
			if first, _ := d.list.VisibleRange(); first == 0 {
				t.Fatalf("expected list to scroll away from top before refine, got first=%d", first)
			}
			setQuery("runs")
			spin("refine runs", func() bool {
				return !d.live.read.Loading && d.live.read.DisplayedKey == d.live.read.QueryKey() && tt.HasText("local-runs top 00")
			})
			if d.live.read.Selected != "run-d4-20" {
				t.Fatalf("refine selection continuity: selected = %q, want run-d4-20", d.live.read.Selected)
			}
			if first, _ := d.list.VisibleRange(); first != 0 {
				t.Fatalf("after refine runs: VisibleRange first = %d, want 0", first)
			}
			if !tt.HasText("local-runs top 00") {
				t.Fatalf("after refine runs: top hit not visible in viewport, texts=%v", tt.Texts())
			}
		})
	}
}
