package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

func TestCopyMutationPreservesLayoutAndAvoidsFastBusyFlash(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	d.live.Notice = "已复制"
	selected := d.live.Browse.Current()
	if selected == nil {
		t.Fatal("expected selected demo entry")
	}
	// Ensure the selected entry has a removable custom tag so tag-row stability is covered too.
	d.live.Browse.Tags = append(d.live.Browse.Tags, browse.Tag{ID: "custom-tag", Name: "custom-tag", Color: "blue"})
	for i := range d.live.Browse.Rows {
		if d.live.Browse.Rows[i].ID == selected.ID {
			d.live.Browse.Rows[i].Tags = append(d.live.Browse.Rows[i].Tags, "custom-tag")
			break
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	live := fixtureBinding(&fixtureOptions{
		client: api.NewClient("/nonexistent-test-sock"),
		ctx:    ctx,

		jobs:    make(chan func(context.Context) func(), 4),
		results: make(chan func(), 4),

		items:   map[string]api.HistoryItem{selected.ID: {ID: selected.ID, Kind: "text"}},
		details: &historyapp.Details{Content: map[string]historyapp.Detail{selected.ID: {ID: selected.ID, Text: d.live.Browse.Current().Text}}},

		loaded: true,
		key:    d.live.Browse.QueryKey(),

		actions: []api.Action{{
			Key:         "example.texttools/upper",
			PluginID:    "example.texttools",
			Title:       "转大写",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryToolbar},
			PostActions: []string{plugin.ActionPostCopy},
		}},
	})
	d.attachFixture(live)
	defer live.Owner.Close()

	tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Advance(600 * time.Millisecond)
	baselineImg := designspec.CloneRGBA(tt.Image())

	moreBtnBefore, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作")
	if !ok {
		t.Fatal("expected 更多动作 dock button before copy")
	}
	searchBefore, ok := tt.AccessByRole(ui.RoleSearch, "")
	if !ok {
		t.Fatal("expected search field before copy")
	}
	addTagBefore, ok := tt.AccessByRole(ui.RoleButton, "添加标签")
	if !ok {
		t.Fatal("expected 添加标签 button before copy")
	}
	removeTagBefore, ok := tt.AccessByRole(ui.RoleButton, "移除 #custom-tag")
	if !ok {
		t.Fatal("expected custom tag remove button before copy")
	}

	// Start a fast copy mutation (worker has not completed yet, elapsed < 120ms).
	d.history.Copy()
	if !live.Busy || live.BusySince.IsZero() {
		t.Fatal("expected live.busy and busySince during in-flight copy")
	}
	if live.ShowBusy() {
		t.Fatal("expected live.showBusy() to stay false before delay threshold")
	}
	// Pin busySince slightly ahead so slow -race software frames stay deterministically within the <120ms window.
	live.BusySince = time.Now().Add(5 * time.Second)

	tt.Frame()
	fastBusyImg := designspec.CloneRGBA(tt.Image())

	// 1. No controls unmount or shift, and no "正在处理…" flash occurs while < 120ms.
	if tt.HasText("正在处理…") {
		t.Fatal("fast copy flashed 正在处理… status pill")
	}
	moreBtnFast, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作")
	if !ok {
		t.Fatal("更多动作 dock button unmounted during fast copy")
	}
	if moreBtnFast.Bounds != moreBtnBefore.Bounds {
		t.Fatalf("更多动作 button moved during fast copy: before=%+v after=%+v", moreBtnBefore.Bounds, moreBtnFast.Bounds)
	}
	searchFast, ok := tt.AccessByRole(ui.RoleSearch, "")
	if !ok || searchFast.Bounds != searchBefore.Bounds {
		t.Fatalf("search field moved during fast copy: ok=%v before=%+v after=%+v", ok, searchBefore.Bounds, searchFast.Bounds)
	}
	addTagFast, ok := tt.AccessByRole(ui.RoleButton, "添加标签")
	if !ok || addTagFast.Bounds != addTagBefore.Bounds {
		t.Fatalf("添加标签 button moved during fast copy: ok=%v before=%+v after=%+v", ok, addTagBefore.Bounds, addTagFast.Bounds)
	}
	removeTagFast, ok := tt.AccessByRole(ui.RoleButton, "移除 #custom-tag")
	if !ok || removeTagFast.Bounds != removeTagBefore.Bounds {
		t.Fatalf("custom tag remove button changed during fast copy: ok=%v before=%+v after=%+v", ok, removeTagBefore.Bounds, removeTagFast.Bounds)
	}
	if !imagesEqual(baselineImg, fastBusyImg) {
		bounds := baselineImg.Bounds().Intersect(fastBusyImg.Bounds())
		var changed image.Rectangle
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				if baselineImg.RGBAAt(x, y) != fastBusyImg.RGBAAt(x, y) {
					changed = changed.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		t.Fatalf("fast in-flight copy changed pixels in %v", changed)
	}

	// 2. Functional guard still blocks concurrent mutations while live.busy is true.
	if len(fixtureSession(live).Jobs) != 1 {
		t.Fatalf("expected 1 queued job, got %d", len(fixtureSession(live).Jobs))
	}
	d.history.Copy()
	d.history.TogglePin()
	d.history.OpenTagEditor()
	if len(fixtureSession(live).Jobs) != 1 || d.history.OwnsKeys() {
		t.Fatalf("busy guard failed: jobs=%d tagEditorOpen=%v", len(fixtureSession(live).Jobs), d.history.OwnsKeys())
	}

	// 3. Once busy exceeds the delay threshold (> 120ms), busy cues appear WITHOUT shifting layout.
	live.BusySince = time.Now().Add(-250 * time.Millisecond)
	d.publishView()
	tt.Frame()
	if !live.ShowBusy() {
		t.Fatal("expected live.showBusy() after delay threshold")
	}
	moreBtnSlow, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作")
	if !ok {
		t.Fatal("更多动作 dock button unmounted during slow mutation")
	}
	if moreBtnSlow.Bounds != moreBtnBefore.Bounds {
		t.Fatalf("更多动作 button shifted during slow mutation: before=%+v after=%+v", moreBtnBefore.Bounds, moreBtnSlow.Bounds)
	}
	searchSlow, ok := tt.AccessByRole(ui.RoleSearch, "")
	if !ok || searchSlow.Bounds != searchBefore.Bounds {
		t.Fatalf("search field shifted during slow mutation: ok=%v before=%+v after=%+v", ok, searchBefore.Bounds, searchSlow.Bounds)
	}
	if !moreBtnSlow.Disabled {
		t.Fatal("expected 更多动作 button to be disabled during slow mutation")
	}
	addTagSlow, ok := tt.AccessByRole(ui.RoleButton, "添加标签")
	if !ok || addTagSlow.Bounds != addTagBefore.Bounds || !addTagSlow.Disabled {
		t.Fatalf("添加标签 button shifted or not disabled during slow mutation: ok=%v bounds=%+v disabled=%v", ok, addTagSlow.Bounds, addTagSlow.Disabled)
	}
	removeTagSlow, ok := tt.AccessByRole(ui.RoleButton, "移除 #custom-tag")
	if !ok || removeTagSlow.Bounds != removeTagBefore.Bounds {
		t.Fatalf("custom tag remove button shifted during slow mutation: ok=%v before=%+v after=%+v", ok, removeTagBefore.Bounds, removeTagSlow.Bounds)
	}

	// 4. Completing the mutation restores idle state cleanly.
	live.StopBusy()
	d.live.Notice = "已复制"
	d.publishView()
	tt.Frame()
	if tt.HasText("正在处理…") {
		t.Fatal("expected busy status to clear after completion")
	}
	if moreBtnAfter, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作"); !ok || moreBtnAfter.Disabled {
		t.Fatalf("expected 更多动作 button to re-enable after completion: ok=%v disabled=%v", ok, moreBtnAfter.Disabled)
	}
}

func TestFavoriteAndTagMutationPreservesLayoutAndDetailCache(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "unic-fav-stable-")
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

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.SetRGBA(0, 0, color.RGBA{R: 43, G: 127, B: 255, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	historyRev := uint64(1)
	items := map[string]*api.HistoryItem{
		"text-1": {
			ID:         "text-1",
			Kind:       "text",
			Origin:     "local_system",
			Revision:   1,
			CreatedAt:  time.Now().UnixMilli(),
			Tags:       []string{"custom-tag"},
			TotalBytes: 42,
			Parts:      []api.HistoryPart{{Available: true, Kind: "representation", MIME: "text/plain", Size: 42}},
		},
		"img-1": {
			ID:         "img-1",
			Kind:       "image",
			Origin:     "local_system",
			Revision:   1,
			CreatedAt:  time.Now().UnixMilli() - 1000,
			Tags:       []string{},
			TotalBytes: int64(pngBuf.Len()),
			Parts:      []api.HistoryPart{{Available: true, Kind: "representation", MIME: "image/png", Size: int64(pngBuf.Len())}},
		},
	}
	var textContentFetches, imgContentFetches atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/history/img-1/use", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(map[string]string{"reason": "unsupported", "error": "unsupported"})
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-fav", Name: "TestMac"})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"actions": []api.Action{{
			Key:         "example.texttools/upper",
			PluginID:    "example.texttools",
			Title:       "转大写",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryToolbar},
			PostActions: []string{plugin.ActionPostCopy},
		}}})
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.PluginInfo{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]string{"custom-tag", "extra-tag"})
	})
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })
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
		mu.Lock()
		rev := historyRev
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}, Revision: rev})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rev := historyRev
		t1 := *items["text-1"]
		t1.Tags = slices.Clone(t1.Tags)
		t1.Parts = slices.Clone(t1.Parts)
		i1 := *items["img-1"]
		i1.Tags = slices.Clone(i1.Tags)
		i1.Parts = slices.Clone(i1.Parts)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{
			Hits: []api.HistorySearchHit{
				{Item: t1, Preview: engineapi.HistorySearchPreview{Text: "https://github.com/UniClipboard/UniClipboard"}},
				{Item: i1, Preview: engineapi.HistorySearchPreview{Text: "图片"}},
			},
			HistoryRevision: rev,
		})
	})
	mux.HandleFunc("GET /v1/history/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		it := *items[r.PathValue("id")]
		it.Tags = slices.Clone(it.Tags)
		it.Parts = slices.Clone(it.Parts)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(it)
	})
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "img-1" {
			imgContentFetches.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBuf.Bytes())
			return
		}
		textContentFetches.Add(1)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("https://github.com/UniClipboard/UniClipboard/releases"))
	})
	mux.HandleFunc("PATCH /v1/history/{id}", func(w http.ResponseWriter, r *http.Request) {
		var u api.HistoryUpdate
		_ = json.NewDecoder(r.Body).Decode(&u)
		mu.Lock()
		it := items[r.PathValue("id")]
		if u.Tags != nil {
			it.Tags = slices.Clone(*u.Tags)
		}
		it.Revision++
		historyRev++
		out := *it
		out.Tags = slices.Clone(out.Tags)
		out.Parts = slices.Clone(out.Parts)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := fixtureDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	live := d.live

	tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{})
	waitFor := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s (page=%q loaded=%v loading=%v detailBusy=%v readErr=%q msg=%q selected=%q entries=%d actions=%d cur=%+v)",
			desc, d.page, live.Browse.Loaded, live.Browse.Loading, live.Browse.DetailBusy, live.Browse.Problem, live.Message, d.live.Browse.Selected, len(d.live.Browse.Rows), len(live.actions), d.live.Browse.Current())
	}

	// Wait for initial load and detail hydration of text-1.
	waitFor("initial text-1 detail", func() bool {
		return live.Browse.Loaded && !live.Browse.Loading && !live.Browse.DetailBusy &&
			d.live.Browse.Current() != nil && d.live.Browse.Current().ID == "text-1" &&
			d.live.Browse.Current().Text == "https://github.com/UniClipboard/UniClipboard/releases" &&
			len(live.actions) == 1 && live.Browse.Details.Pending() == 0 && fixturePicture(live, "img-1") != nil
	})

	moreBefore, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作")
	if !ok {
		t.Fatal("expected 更多动作 button before favorite")
	}
	searchBefore, ok := tt.AccessByRole(ui.RoleSearch, "")
	if !ok {
		t.Fatal("expected search field before favorite")
	}
	addTagBefore, ok := tt.AccessByRole(ui.RoleButton, "添加标签")
	if !ok {
		t.Fatal("expected 添加标签 button before favorite")
	}
	removeTagBefore, ok := tt.AccessByRole(ui.RoleButton, "移除 #custom-tag")
	if !ok {
		t.Fatal("expected custom tag remove button before favorite")
	}
	initialTextFetches := textContentFetches.Load()
	initialSerial := live.Browse.ContentRevision

	// Toggle favorite ON and observe every frame until reconciliation completes.
	d.history.TogglePin()
	assertStable := func(stage string) {
		t.Helper()
		if live.Browse.DetailBusy {
			t.Fatalf("%s: detailBusy flashed true during metadata-only revision bump", stage)
		}
		if d.live.Browse.Current() == nil || d.live.Browse.Current().Text != "https://github.com/UniClipboard/UniClipboard/releases" {
			t.Fatalf("%s: text detail was wiped during favorite: %+v", stage, d.live.Browse.Current())
		}
		if a, ok := tt.AccessByRole(ui.RoleMenuButton, "更多动作"); !ok || a.Bounds != moreBefore.Bounds {
			t.Fatalf("%s: 更多动作 button shifted or unmounted: ok=%v before=%+v got=%+v", stage, ok, moreBefore.Bounds, a.Bounds)
		}
		if s, ok := tt.AccessByRole(ui.RoleSearch, ""); !ok || s.Bounds != searchBefore.Bounds {
			t.Fatalf("%s: search field shifted: ok=%v before=%+v got=%+v", stage, ok, searchBefore.Bounds, s.Bounds)
		}
		if r, ok := tt.AccessByRole(ui.RoleButton, "移除 #custom-tag"); !ok || r.Bounds != removeTagBefore.Bounds {
			t.Fatalf("%s: custom tag remove button shifted: ok=%v before=%+v got=%+v", stage, ok, removeTagBefore.Bounds, r.Bounds)
		}
		if add, ok := tt.AccessByRole(ui.RoleButton, "添加标签"); !ok || add.Bounds != addTagBefore.Bounds {
			t.Fatalf("%s: 添加标签 shifted: ok=%v before=%+v got=%+v", stage, ok, addTagBefore.Bounds, add.Bounds)
		}
	}

	waitFor("favorite applied and reconciled", func() bool {
		assertStable("favorite-on")
		return !live.Busy && !live.Browse.Loading && d.live.Browse.Current() != nil && d.live.Browse.Current().Pinned && live.Browse.Items["text-1"].Revision == 2
	})
	if textContentFetches.Load() != initialTextFetches {
		t.Fatalf("favorite triggered redundant content reload: before=%d after=%d", initialTextFetches, textContentFetches.Load())
	}
	if live.Browse.ContentRevision != initialSerial {
		t.Fatalf("favorite dropped detail cache (contentSerial %d -> %d)", initialSerial, live.Browse.ContentRevision)
	}

	// Add another custom tag — must also preserve detail cache without dropping preview.
	d.history.SetTags("text-1", []string{"custom-tag", "extra-tag"})
	waitFor("tag edit reconciled", func() bool {
		if live.Browse.DetailBusy {
			t.Fatal("tag edit flashed detailBusy")
		}
		return !live.Busy && !live.Browse.Loading && live.Browse.Items["text-1"].Revision == 3
	})
	if textContentFetches.Load() != initialTextFetches {
		t.Fatalf("tag edit triggered redundant content reload: before=%d after=%d", initialTextFetches, textContentFetches.Load())
	}

	// Now select the image entry and favorite it: image preview and quick-look button must stay intact with 0 re-fetches!
	d.history.Select("img-1")
	waitFor("img-1 original preview loaded", func() bool {
		current := d.live.Browse.Current()
		return !live.Browse.DetailBusy && live.Browse.Details.Pending() == 0 && current != nil &&
			current.ID == "img-1" && current.Picture != nil && current.Picture.Edge == 0
	})
	imageBefore := d.live.Browse.Current().Picture
	imgFetchesBefore := imgContentFetches.Load()
	imgSerialBefore := live.Browse.ContentRevision

	d.history.TogglePin()
	waitFor("img-1 favorite reconciled", func() bool {
		if live.Browse.DetailBusy {
			t.Fatal("favoriting image flashed detailBusy")
		}
		if current := d.live.Browse.Current(); current == nil || current.Picture != imageBefore {
			t.Fatal("favoriting image replaced its cached original preview")
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, "快速查看"); !ok {
			t.Fatal("favoriting image hid 快速查看 button")
		}
		return !live.Busy && !live.Browse.Loading && d.live.Browse.Current().Pinned && live.Browse.Items["img-1"].Revision == 2
	})
	if imgContentFetches.Load() != imgFetchesBefore {
		t.Fatalf("favoriting image re-fetched PNG: before=%d after=%d", imgFetchesBefore, imgContentFetches.Load())
	}
	if live.Browse.ContentRevision != imgSerialBefore {
		t.Fatalf("favoriting image dropped cached image (contentSerial %d -> %d)", imgSerialBefore, live.Browse.ContentRevision)
	}

	t.Run("unsupported image copy", func(t *testing.T) {
		if err := tt.Click("复制"); err != nil {
			t.Fatal(err)
		}
		proof.WaitView(t, tt, func() bool { return !live.Busy && live.Message != "" })
		tt.Advance(300 * time.Millisecond)
		captureLiveFrame(t, tt, "unsupported-copy")
		if !tt.HasText("此设备不支持复制该内容。") || tt.HasText("已复制") || tt.HasText("当前选择的本地同步渠道与该票据不兼容，请切换为对应的同步渠道。") {
			t.Fatalf("unexpected image copy feedback: %q", live.Message)
		}
	})

	// Sanity check: an actual Parts availability change MUST still invalidate cached detail.
	oldItem := api.HistoryItem{Kind: "image", TotalBytes: 100, Parts: []api.HistoryPart{{Available: false, Kind: "representation", MIME: "image/png", Size: 100}}}
	newItem := api.HistoryItem{Kind: "image", TotalBytes: 100, Parts: []api.HistoryPart{{Available: true, Kind: "representation", MIME: "image/png", Size: 100}}}
	if !history.ContentChanged(oldItem, newItem) {
		t.Fatal("expected Parts.Available change to count as content change")
	}
	sameContent := newItem
	sameContent.Revision++
	sameContent.Tags = []string{plugin.TagFavorite}
	if history.ContentChanged(newItem, sameContent) {
		t.Fatal("expected metadata-only favorite change not to count as content change")
	}
}

func TestEnterCopyTriggersDockButtonFeedback(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	settleFixtureHistory(t, tt, d)
	first := d.live.Browse.Rows[0]
	row, ok := tt.AccessByRole(ui.RoleListItem, first.Title)
	if !ok {
		// Fall back to clicking the first history entry via list focus + Enter.
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleListItem && n.Bounds.X > 260 && n.Bounds.Y > 60 {
				row = n
				ok = true
				break
			}
		}
	}
	if !ok {
		t.Fatal("first history list item missing")
	}
	tt.ClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
	if tt.HasText("已复制") {
		t.Fatal("expected Copy button to start in idle state before pressing Enter")
	}
	tt.Key(0, ui.KeyEnter)
	proof.WaitView(t, tt, func() bool {
		return d.live.Browse.Selected == first.ID && tt.HasText("已复制")
	})
	// Advance past the scheduled redraw without waiting on the wall clock.
	tt.Advance(1516 * time.Millisecond)
	if tt.HasText("已复制") {
		t.Fatal("expected Copy button to return to idle state after feedback timeout")
	}
}

func imagesEqual(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	bounds := a.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				return false
			}
		}
	}
	return true
}
