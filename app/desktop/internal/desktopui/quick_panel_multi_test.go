package desktopui

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestQuickPanelMultiSelectOrderSearchReorderAndMerge(t *testing.T) {
	entries := []qpEntry{
		{id: "a", title: "Alpha", text: "Alpha full", kind: "文本", source: "本机", age: "刚刚"},
		{id: "b", title: "Beta full", text: "Beta full", kind: "链接", source: "本机", age: "1m"},
		{id: "c", title: "Gamma", text: "Gamma full", kind: "代码", source: "本机", age: "2m"},
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	clipboard := bindFixtureQuick(t, p)

	// Select in custom order: c -> a -> b.
	p.toggleMultiSelect(entries[2])
	p.toggleMultiSelect(entries[0])
	p.toggleMultiSelect(entries[1])
	if !p.inMultiSelect() {
		t.Fatal("expected multi-select mode active")
	}
	if got := p.multiIDs; !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Fatalf("multiIDs = %v, want [c a b]", got)
	}

	// Filter rows so only "b" remains visible; selection must be preserved.
	editFixtureSearch(p.live.d, "Beta")
	p.applySearch()
	waitFixtureQuick(t, p, func() bool { return len(p.rows) == 1 })
	if len(p.rows) != 1 || p.rows[0].id != "b" {
		t.Fatalf("filtered rows = %v, want only b", p.rows)
	}
	if got := len(p.multiSelectedEntries()); got != 3 {
		t.Fatalf("selected entries after search = %d, want 3", got)
	}

	// Reorder: move index 2 ("b") up to index 1, then reverse -> [a, b, c].
	p.moveMultiSelect(2, -1)
	if got := p.multiIDs; !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("after move up: %v, want [c b a]", got)
	}
	p.reverseMultiSelect()
	if got := p.multiIDs; !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("after reverse: %v, want [a b c]", got)
	}

	// Switch separator to comma and verify preview.
	p.setMergeSeparator("comma")
	wantMerged := "Alpha full, Beta full, Gamma full"
	if got := p.mergedPreviewText(); got != wantMerged {
		t.Fatalf("mergedPreviewText = %q, want %q", got, wantMerged)
	}

	// Esc grading: first clears search filter while keeping selection.
	p.escape()
	if p.search().buffer != "" {
		t.Fatalf("expected Esc to clear query first, got %q", p.search().buffer)
	}
	if len(p.multiIDs) != 3 {
		t.Fatalf("expected Esc clearing filter to preserve selection, got %v", p.multiIDs)
	}

	// Merge and paste.
	p.queryDue = time.Time{}
	p.mergeAndApply(true, false)
	waitFixtureQuick(t, p, func() bool { return !p.mergeBusy && !p.visible })
	id, _ := fixtureClipboardResult(clipboard)
	item, err := p.live.d.live.client.GetHistory(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := p.live.d.live.client.HistoryPreview(t.Context(), item)
	if err != nil || merged != wantMerged {
		t.Fatalf("applied merged text = %q, %v, want %q", merged, err, wantMerged)
	}
	if p.visible || p.inMultiSelect() {
		t.Fatalf("expected panel hidden and multi-select reset after merge_paste")
	}
}

func TestQuickPanelMultiSelectNonTextDisablesMerge(t *testing.T) {
	entries := []qpEntry{
		{id: "t1", title: "Hello", text: "Hello", kind: "文本", source: "本机", age: "刚刚"},
		{id: "img1", title: "shot.png", text: "shot.png", kind: "图片", source: "本机", age: "1m"},
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	bindFixtureQuick(t, p)

	p.toggleMultiSelect(entries[0])
	if ok, _ := p.mergeEligibility(); ok {
		t.Fatal("expected single item not merge-eligible")
	}
	p.toggleMultiSelect(entries[1])
	ok, reason := p.mergeEligibility()
	if ok || reason == "" {
		t.Fatalf("expected mixed text+image not merge-eligible, got ok=%v reason=%q", ok, reason)
	}
	p.mergeAndApply(true, false)
	if p.mergeBusy {
		t.Fatal("non-text selection started a merge")
	}

	// Esc clears selection, then exits multi-select, then closes panel.
	p.escape()
	if len(p.multiIDs) != 0 || !p.multiMode {
		t.Fatalf("expected first Esc to clear items while staying in multiMode, got ids=%v multiMode=%v", p.multiIDs, p.multiMode)
	}
	p.escape()
	if p.inMultiSelect() || !p.visible {
		t.Fatalf("expected second Esc to exit multiMode while keeping panel visible")
	}
	p.escape()
	if p.visible {
		t.Fatal("expected third Esc to close panel")
	}
}

func TestQuickPanelMultiSelectStartFloatingStack(t *testing.T) {
	entries := []qpEntry{
		{id: "t1", title: "Hello", text: "Hello", kind: "文本", source: "本机", age: "刚刚"},
		{id: "img1", title: "shot.png", text: "shot.png", kind: "图片", source: "本机", age: "1m"},
	}
	var startedIDs []string
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
		onStartStack: func(ids []string) {
			startedIDs = slices.Clone(ids)
		},
	}
	bindFixtureQuick(t, p)

	// Non-text selection disables merge, but start_stack remains enabled.
	p.toggleMultiSelect(entries[1])
	p.toggleMultiSelect(entries[0])
	p.runAction("start_stack")
	if !slices.Equal(startedIDs, []string{"img1", "t1"}) {
		t.Fatalf("startedIDs = %v, want [img1 t1]", startedIDs)
	}
	if p.visible || p.inMultiSelect() {
		t.Fatal("expected panel hidden and multi-select reset after start_stack")
	}

	// Empty multi-select can also launch Floating Stack directly via Shift+Enter (0 items).
	startedIDs = nil
	p.visible = true
	p.enterMultiSelect()
	tt := ui.NewTester(p.panel, qpPanelWidth, qpPanelHeight)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyEnter)
	if len(startedIDs) != 0 {
		t.Fatalf("expected empty startedIDs, got %v", startedIDs)
	}
	if p.visible || p.inMultiSelect() {
		t.Fatal("expected panel hidden after Shift+Enter start_stack")
	}
}

func TestQuickPanelMultiSelectRenderUI(t *testing.T) {
	entries := []qpEntry{
		{id: "e1", title: "alice@example.com", text: "alice@example.com", kind: "文本", source: "本机", age: "刚刚"},
		{id: "e2", title: "https://unic.app/docs", text: "https://unic.app/docs", kind: "链接", source: "本机", age: "1m"},
		{id: "e3", title: "cover.png", text: "cover.png", kind: "图片", source: "iPhone", age: "2m"},
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	bindFixtureQuick(t, p)

	panelTester := ui.NewTester(p.panel, qpPanelWidth, qpPanelHeight)
	satTester := ui.NewTester(p.satellite, qpSatellitePreviewWidth, qpPanelHeight)

	// Enter empty multi-select and render both windows.
	p.enterMultiSelect()
	panelTester.Frame()
	satTester.Frame()

	// Select 2 text entries and verify satellite expands dynamically and stays top-aligned.
	p.toggleMultiSelect(entries[1])
	_, h1 := p.satelliteSize()
	p.toggleMultiSelect(entries[0])
	w2, h2 := p.satelliteSize()
	if w2 != qpSatellitePreviewWidth || h2 <= h1 || h2 > qpSatelliteMaxHeight {
		t.Fatalf("multi-select satellite size = %dx%d (h1=%d), want width=%d and h1 < h2 <= %d", w2, h2, h1, qpSatellitePreviewWidth, qpSatelliteMaxHeight)
	}
	satTester.Resize(float32(w2), float32(h2))
	panelTester.Frame()
	satTester.Frame()
	if b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight); b.Y != 0 || b.Height != qpPanelHeight {
		t.Fatalf("multi-select satellite anchor = %+v, want top-aligned Y=0 Height=%d", b, qpPanelHeight)
	}

	// Add image entry to exercise non-text warning box rendering.
	p.toggleMultiSelect(entries[2])
	panelTester.Frame()
	satTester.Frame()
}

func TestQuickPanelMultiSelectSatelliteCapScrollAndDragReorder(t *testing.T) {
	entries := make([]qpEntry, 0, 10)
	for i := range 10 {
		id := "item-" + string(rune('a'+i))
		entries = append(entries, qpEntry{
			id:     id,
			title:  "Row " + id,
			text:   "Row " + id,
			kind:   "文本",
			source: "本机",
			age:    "刚刚",
		})
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	bindFixtureQuick(t, p)

	// Select 3 items first: satellite should grow without hitting maxHeight yet.
	p.toggleMultiSelect(entries[0])
	_, h1 := p.satelliteSize()
	p.toggleMultiSelect(entries[1])
	_, h2 := p.satelliteSize()
	p.toggleMultiSelect(entries[2])
	w3, h3 := p.satelliteSize()
	if h1 >= h2 || h2 >= h3 || h3 > qpSatelliteMaxHeight {
		t.Fatalf("expected monotonic satellite height growth: h1=%d h2=%d h3=%d max=%d", h1, h2, h3, qpSatelliteMaxHeight)
	}

	sat := ui.NewTester(p.satellite, float32(w3), float32(h3))
	sat.Frame()

	// Drag row 2 ("Row item-c") onto row 0 ("Row item-a") to reorder [c, a, b].
	rFrom, okFrom := sat.Find("Row item-c")
	rTo, okTo := sat.Find("Row item-a")
	if !okFrom || !okTo {
		t.Fatalf("queue rows not found: okFrom=%v okTo=%v", okFrom, okTo)
	}
	sat.Press(ui.Point{X: rFrom.X + rFrom.W/2, Y: rFrom.Y + rFrom.H/2}, 0)
	sat.MoveTo(ui.Point{X: rFrom.X + rFrom.W/2, Y: rFrom.Y + rFrom.H/2 - 12})
	sat.MoveTo(ui.Point{X: rTo.X + rTo.W/2, Y: rTo.Y + rTo.H/2})
	sat.Release(ui.Point{X: rTo.X + rTo.W/2, Y: rTo.Y + rTo.H/2})
	if !slices.Equal(p.multiIDs, []string{"item-c", "item-a", "item-b"}) {
		t.Fatalf("after drag reorder: multiIDs = %v, want [item-c item-a item-b]", p.multiIDs)
	}

	// Select all 10 items: height caps at qpSatelliteMaxHeight, queue scrolls,
	// and pinned merge operation area stays fully visible inside the window.
	for i := 3; i < len(entries); i++ {
		p.toggleMultiSelect(entries[i])
	}
	wMax, hMax := p.satelliteSize()
	if hMax != qpSatelliteMaxHeight {
		t.Fatalf("with 10 items: satellite height = %d, want cap %d", hMax, qpSatelliteMaxHeight)
	}
	sat.Resize(float32(wMax), float32(hMax))
	sat.Frame()
	if p.satelliteScrollState().MaxY() <= 0 {
		t.Fatalf("expected queue scroll container to overflow at max height, MaxY=%v", p.satelliteScrollState().MaxY())
	}
	mergeHdr, ok := sat.Find("合并分隔符")
	if !ok {
		t.Fatal("expected pinned merge operation area ('合并分隔符') to be rendered")
	}
	if mergeHdr.Y+mergeHdr.H > float32(hMax) {
		t.Fatalf("pinned merge operation area overflowed satellite height %d: rect=%+v", hMax, mergeHdr)
	}
	stackBtn, ok := sat.Find("悬浮")
	if !ok {
		t.Fatal("expected multi-select action bar ('悬浮') in satellite footer")
	}
	if stackBtn.Y+stackBtn.H > float32(hMax) {
		t.Fatalf("satellite action bar overflowed satellite height %d: rect=%+v", hMax, stackBtn)
	}
}

func TestQuickPanelMultiSelectSpaceAndSearchInteraction(t *testing.T) {
	entries := []qpEntry{
		{id: "e1", title: "nginx config", text: "nginx config", kind: "文本", source: "本机", age: "刚刚"},
		{id: "e2", title: "nginx reload", text: "nginx reload", kind: "文本", source: "本机", age: "1m"},
		{id: "e3", title: "redis cli", text: "redis cli", kind: "文本", source: "本机", age: "2m"},
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	bindFixtureQuick(t, p)
	tt := ui.NewTester(p.panel, qpPanelWidth, qpPanelHeight)
	tt.Frame()

	// 1. Empty query: bare Space enters multi-select and toggles row 0.
	tt.KeyPress(0, ui.KeySpace)
	tt.Type(" ")
	tt.KeyRelease(0, ui.KeySpace)
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("after empty-query Space: multiIDs = %v, want [e1]", p.multiIDs)
	}
	if p.search().buffer != "" {
		t.Fatalf("after empty-query Space: query = %q, want empty", p.search().buffer)
	}

	// 2. Typing a search query switches back to typing mode so bare Space inserts a space.
	tt.Type("nginx")
	tt.Advance(350 * time.Millisecond)
	if p.listBrowsing {
		t.Fatal("expected listBrowsing=false while typing")
	}
	tt.KeyPress(0, ui.KeySpace)
	tt.Type(" ")
	tt.KeyRelease(0, ui.KeySpace)
	if p.search().buffer != "nginx " {
		t.Fatalf("bare Space while typing: query = %q, want %q", p.search().buffer, "nginx ")
	}
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("bare Space while typing should not toggle selection: multiIDs = %v", p.multiIDs)
	}

	// 3. Navigating the result list enters listBrowsing so bare Space toggles without modifying query.
	tt.Advance(350 * time.Millisecond)
	waitFixtureView(t, tt, func() bool { return p.queryDue.IsZero() && len(p.rows) == 2 })
	tt.Key(0, ui.KeyDown)
	if !p.listBrowsing || p.selected != 1 {
		t.Fatalf("after KeyDown: listBrowsing=%v selected=%d, want true, 1", p.listBrowsing, p.selected)
	}
	tt.KeyPress(0, ui.KeySpace)
	tt.Type(" ")
	tt.KeyRelease(0, ui.KeySpace)
	if !slices.Equal(p.multiIDs, []string{"e1", "e2"}) {
		t.Fatalf("after KeyDown + Space: multiIDs = %v, want [e1 e2]", p.multiIDs)
	}
	if p.search().buffer != "nginx " {
		t.Fatalf("after KeyDown + Space: query = %q, want %q", p.search().buffer, "nginx ")
	}

	// 4. Moving text caret with Left exits listBrowsing; Shift+Space still toggles unconditionally,
	// including when search text is selected (queryStart != queryEnd).
	tt.Key(0, ui.KeyLeft)
	if p.listBrowsing {
		t.Fatal("expected KeyLeft to exit listBrowsing")
	}
	p.search().start, p.search().end = 0, len([]rune(p.search().buffer))
	tt.Key(ui.Shift, ui.KeySpace)
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("after Shift+Space with text selection: multiIDs = %v, want [e1] (e2 toggled off)", p.multiIDs)
	}
	p.search().start, p.search().end = len([]rune(p.search().buffer)), len([]rune(p.search().buffer))

	// 5. In multi-select mode, Cmd+1 / Ctrl+1 toggles row 0 instead of pasting and closing.
	cmd := ui.Cmd
	if runtime.GOOS != "darwin" {
		cmd = ui.Ctrl
	}
	tt.Key(cmd, ui.Key2)
	if !p.visible || p.live.system.Busy {
		t.Fatal("Cmd+2 in multi-select should not paste or close the panel")
	}
	if !slices.Equal(p.multiIDs, []string{"e1", "e2"}) {
		t.Fatalf("after Cmd+2 in multi-select: multiIDs = %v, want [e1 e2]", p.multiIDs)
	}
}

type stubQuickPanelPlatform struct {
	target         quickpanel.Target
	ownsForeground bool
	checkErr       error
	pasteErr       error
}

func (s *stubQuickPanelPlatform) Capture() (quickpanel.Target, error)   { return s.target, nil }
func (s *stubQuickPanelPlatform) Check(quickpanel.Target) error         { return s.checkErr }
func (s *stubQuickPanelPlatform) Activate(quickpanel.Target) error      { return nil }
func (s *stubQuickPanelPlatform) Ready(quickpanel.Target) (bool, error) { return true, nil }
func (s *stubQuickPanelPlatform) Paste(quickpanel.Target) error         { return s.pasteErr }
func (s *stubQuickPanelPlatform) OwnsForeground() bool                  { return s.ownsForeground }

type stubQuickPanelClipboard struct {
	mu           sync.Mutex
	applied      []string
	appliedPlain []bool
	appliedLocal []bool
	restore      func(context.Context, string) error
}

func (s *stubQuickPanelClipboard) Apply(ctx context.Context, _ *api.Client, id string, plain bool) (string, error) {
	if s.restore != nil {
		if err := s.restore(ctx, id); err != nil {
			return "", err
		}
	}
	s.mu.Lock()
	s.applied = append(s.applied, id)
	s.appliedPlain = append(s.appliedPlain, plain)
	s.appliedLocal = append(s.appliedLocal, false)
	s.mu.Unlock()
	return "m-" + id, nil
}
func (s *stubQuickPanelClipboard) ApplyLocalOnly(ctx context.Context, _ *api.Client, id string, plain bool) (string, error) {
	if s.restore != nil {
		if err := s.restore(ctx, id); err != nil {
			return "", err
		}
	}
	s.mu.Lock()
	s.applied = append(s.applied, id)
	s.appliedPlain = append(s.appliedPlain, plain)
	s.appliedLocal = append(s.appliedLocal, true)
	s.mu.Unlock()
	return "m-" + id, nil
}
func (s *stubQuickPanelClipboard) Matches(_ string) bool { return true }

func TestQuickPanelLiveMergeFullTextAndSuppressCue(t *testing.T) {
	testPanelMergeText(t, true, false)
}

func TestQuickPanelCopyOnlyMergeWithoutTarget(t *testing.T) {
	testPanelMergeText(t, false, true)
}

func TestQuickPanelMergeWithoutTargetRequiresCopyOnly(t *testing.T) {
	testPanelMergeText(t, false, false)
}

func testPanelMergeText(t *testing.T, canPaste, copyOnly bool) {
	longA := strings.Repeat("A", 2400) + "-tailA"
	longB := strings.Repeat("B", 2400) + "-tailB"

	var mu sync.Mutex
	var gotSubmit api.SubmitInput
	submitCh := make(chan struct{}, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, _ *http.Request) {
		cfg := config.Default()
		cfg.Desktop.QuickPanelCopyOnly = copyOnly
		_ = json.NewEncoder(w).Encode(config.State{Config: cfg})
	})
	// h2 is intentionally omitted from l.items (simulating filtered-out entry)
	// and has HTML at part 0, text/plain at part 1.
	mux.HandleFunc("GET /v1/history/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "h2":
			_ = json.NewEncoder(w).Encode(api.HistoryItem{
				ID:   "h2",
				Kind: "text",
				Parts: []api.HistoryPart{
					{MIME: "text/html"},
					{MIME: engine.MimeText},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", engine.MimeText)
		switch r.PathValue("id") {
		case "h1":
			if r.URL.Query().Get("part") != "0" {
				http.Error(w, "wrong part for h1", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(longA))
		case "h2":
			if r.URL.Query().Get("part") != "1" {
				http.Error(w, "expected part=1 for h2 plain text", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(longB))
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("POST /v1/submissions", func(w http.ResponseWriter, r *http.Request) {
		var in api.SubmitInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		gotSubmit = in
		mu.Unlock()
		select {
		case submitCh <- struct{}{}:
		default:
		}
		_ = json.NewEncoder(w).Encode(engine.SubmissionResult{
			RequestID: engineapi.RequestID(in.RequestID),
			Phase:     engineapi.SubmissionCommitted,
			HistoryID: "h-merged",
		})
	})

	sock := filepath.Join(t.TempDir(), "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	client := api.NewClient(sock)
	p := newLiveQuick(ctx, client, "light", nil)
	clipStub := &stubQuickPanelClipboard{}
	platStub := &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1, PID: 100, Name: "Notes"}, ownsForeground: true}
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Client:    client,
		Clipboard: clipStub,
		Platform:  platStub,
		Dispatch: func(fn func()) {
			p.live.mergeDone <- fn
		},
		Visible: func(bool) {},
		Changed: func() {},
	})
	ctrl.Open()
	ctrl.CanPaste = canPaste
	p.live.system = ctrl
	// Only h1 is in l.items; h2 must be resolved via GET /v1/history/h2.
	p.live.d.live.items = map[string]api.HistoryItem{
		"h1": {ID: "h1", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
	}

	// Put truncated previews in entries to prove liveMergeAndApply reads full text.
	e1 := qpEntry{id: "h1", title: "AAA...", text: "AAA...", kind: "文本", source: "本机"}
	e2 := qpEntry{id: "h2", title: "BBB...", text: "BBB...", kind: "富文本", source: "本机"}
	p.entries = []qpEntry{e1, e2}
	p.rows = []qpEntry{e1, e2}
	p.toggleMultiSelect(e2)
	p.toggleMultiSelect(e1)
	p.setMergeSeparator("blank")

	p.mergeAndApply(true, false)
	if !canPaste && !copyOnly {
		for deadline := time.Now().Add(3 * time.Second); p.mergeBusy && time.Now().Before(deadline); {
			p.live.poll(p)
			time.Sleep(time.Millisecond)
		}
		if p.mergeBusy || ctrl.Busy || len(submitCh) != 0 || len(p.multiIDs) != 2 {
			t.Fatal("missing target must preserve selection without submitting a merge")
		}
		return
	}

	select {
	case <-submitCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for POST /v1/submissions")
	}

	// Drain mergeDone on UI loop.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.live.poll(p)
		clipStub.mu.Lock()
		n := len(clipStub.applied)
		clipStub.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	sub := gotSubmit
	mu.Unlock()
	if !sub.LocalOnly || !sub.SuppressCue {
		t.Fatalf("expected LocalOnly=true and SuppressCue=true, got LocalOnly=%v SuppressCue=%v", sub.LocalOnly, sub.SuppressCue)
	}
	if len(sub.Snapshot.Parts) != 1 || string(sub.Snapshot.Parts[0].Data) != longB+"\n\n"+longA {
		t.Fatalf("merged payload mismatch: len=%d", len(sub.Snapshot.Parts))
	}

	clipStub.mu.Lock()
	defer clipStub.mu.Unlock()
	if !slices.Equal(clipStub.applied, []string{"h-merged"}) {
		t.Fatalf("applied history IDs = %v, want [h-merged]", clipStub.applied)
	}
	if !slices.Equal(clipStub.appliedPlain, []bool{false}) {
		t.Fatalf("appliedPlain = %v, want [false] (must not re-trigger PreparePlainTextHistory)", clipStub.appliedPlain)
	}
	if !slices.Equal(clipStub.appliedLocal, []bool{true}) {
		t.Fatalf("appliedLocal = %v, want [true] (must skip restore-sync)", clipStub.appliedLocal)
	}
}

func TestQuickPanelLiveMergeFailurePreservesSelectionAndCancelDropsStale(t *testing.T) {
	var submitCount int
	var mu sync.Mutex
	releaseContent := make(chan struct{})
	inContent := make(chan struct{}, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		select {
		case inContent <- struct{}{}:
		default:
		}
		<-releaseContent
		w.Header().Set("Content-Type", engine.MimeText)
		_, _ = w.Write([]byte("body-" + r.PathValue("id")))
	})
	mux.HandleFunc("POST /v1/submissions", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		submitCount++
		mu.Unlock()
		var in api.SubmitInput
		_ = json.NewDecoder(r.Body).Decode(&in)
		_ = json.NewEncoder(w).Encode(engine.SubmissionResult{
			RequestID: engineapi.RequestID(in.RequestID),
			Phase:     engineapi.SubmissionCommitted,
			HistoryID: "h-merged-2",
		})
	})

	sock := filepath.Join(t.TempDir(), "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	client := api.NewClient(sock)
	p := newLiveQuick(ctx, client, "light", nil)
	clipStub := &stubQuickPanelClipboard{}
	platStub := &stubQuickPanelPlatform{
		target:         quickpanel.Target{ID: 1, PID: 100, Name: "Notes"},
		ownsForeground: true,
		checkErr:       quickpanel.ErrPermission,
	}
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Client:    client,
		Clipboard: clipStub,
		Platform:  platStub,
		Dispatch: func(fn func()) {
			p.live.mergeDone <- fn
		},
		Visible: func(bool) {},
		Changed: func() {},
	})
	ctrl.Open()
	p.live.system = ctrl
	p.live.d.live.items = map[string]api.HistoryItem{
		"h1": {ID: "h1", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
		"h2": {ID: "h2", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
	}

	e1 := qpEntry{id: "h1", title: "One", text: "One", kind: "文本", source: "本机"}
	e2 := qpEntry{id: "h2", title: "Two", text: "Two", kind: "文本", source: "本机"}
	p.entries = []qpEntry{e1, e2}
	p.rows = []qpEntry{e1, e2}
	p.toggleMultiSelect(e1)
	p.toggleMultiSelect(e2)

	// 1. Permission failure during apply must preserve selection & committed ID.
	close(releaseContent)
	p.mergeAndApply(true, false)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.live.poll(p)
		if !p.mergeBusy && !ctrl.Busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !slices.Equal(p.multiIDs, []string{"h1", "h2"}) {
		t.Fatalf("permission failure cleared selection: %v", p.multiIDs)
	}
	if p.mergeCommittedID != "h-merged-2" {
		t.Fatalf("expected mergeCommittedID preserved for retry, got %q", p.mergeCommittedID)
	}

	// 2. Retry after permission granted reuses committed HistoryID without re-submitting.
	platStub.checkErr = nil
	p.mergeAndApply(true, false)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.live.poll(p)
		if !ctrl.Busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotSubmits := submitCount
	mu.Unlock()
	if gotSubmits != 1 {
		t.Fatalf("retry re-submitted instead of reusing committed HistoryID: submitCount=%d", gotSubmits)
	}
	if p.inMultiSelect() {
		t.Fatalf("expected multi-select cleared after confirmed paste, got %v", p.multiIDs)
	}
	// Stale generation cancellation: invalidateMerge before callback must not apply.
	p.toggleMultiSelect(e1)
	p.toggleMultiSelect(e2)
	genBefore := p.mergeGen
	p.invalidateMerge()
	if p.mergeGen == genBefore {
		t.Fatal("expected invalidateMerge to advance mergeGen")
	}
	p.startMergedApply("h-stale", true, false, genBefore)
	clipStub.mu.Lock()
	for _, id := range clipStub.applied {
		if id == "h-stale" {
			t.Fatal("stale generation unexpectedly triggered clipboard apply")
		}
	}
	clipStub.mu.Unlock()
}

func TestQuickPanelMultiSelectHTMLOnlyRejected(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	p := newLiveQuick(ctx, api.NewClient("/nonexistent.sock"), "light", nil)
	p.live.d.live.items = map[string]api.HistoryItem{
		"t1":    {ID: "t1", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
		"html1": {ID: "html1", Kind: "text", Parts: []api.HistoryPart{{MIME: "text/html"}}},
	}
	e1 := qpEntry{id: "t1", title: "Plain", text: "Plain", kind: "文本", source: "本机"}
	e2 := qpEntry{id: "html1", title: "Rich", text: "<b>Rich</b>", kind: "富文本", source: "本机"}
	p.entries = []qpEntry{e1, e2}
	p.rows = []qpEntry{e1, e2}
	p.toggleMultiSelect(e1)
	p.toggleMultiSelect(e2)

	ok, reason := p.mergeEligibility()
	if ok || reason != "所选条目缺少纯文本表示，无法合并。" {
		t.Fatalf("HTML-only mergeEligibility = (%v, %q), want (false, missing plain text)", ok, reason)
	}
}

type qpNonLocalOnlyClipStub struct {
	mu      sync.Mutex
	applied []string
}

func (s *qpNonLocalOnlyClipStub) Apply(_ context.Context, _ *api.Client, id string, _ bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, id)
	return "mark-" + id, nil
}
func (s *qpNonLocalOnlyClipStub) Matches(string) bool { return true }

func TestQuickPanelStartLocalOnlyRejectsMissingAdapterAndPlain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	clipStub := &qpNonLocalOnlyClipStub{}
	platStub := &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1, Name: "Notes"}, ownsForeground: true}
	doneCh := make(chan bool, 1)
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Client:    api.NewClient("/nonexistent.sock"),
		Clipboard: clipStub,
		Platform:  platStub,
		Dispatch:  func(fn func()) { fn() },
		Visible:   func(bool) {},
		Changed:   func() {},
	})
	ctrl.Open()

	// 1. plain=true must be rejected immediately.
	if err := ctrl.StartLocalOnly("h1", true, false, false, nil); !errors.Is(err, quickpanel.ErrPlain) {
		t.Fatalf("StartLocalOnly(plain=true) err = %v, want ErrPlain", err)
	}

	// 2. Missing ApplyLocalOnly adapter must fail with ErrClipboard and NEVER call Apply.
	if err := ctrl.StartLocalOnly("h1", false, false, false, func(ok bool) {
		doneCh <- ok
	}); err != nil {
		t.Fatalf("StartLocalOnly unexpected sync err: %v", err)
	}
	select {
	case ok := <-doneCh:
		if ok {
			t.Fatal("expected StartLocalOnly to fail when adapter lacks ApplyLocalOnly")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for StartLocalOnly completion")
	}
	clipStub.mu.Lock()
	defer clipStub.mu.Unlock()
	if len(clipStub.applied) != 0 {
		t.Fatalf("StartLocalOnly fell back to syncing Apply: %v", clipStub.applied)
	}
}

func TestQuickPanelPostHidePasteFailurePreservesMergeQueueOnReopen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	pp := &ProcessPanel{
		ctx: ctx,
		// The service must confirm paste is enabled before the platform can fail.
		client:   api.NewClientWithHandler(demoapi.New(fixtures.Desktop("light"), "history")),
		native:   &capturedPlatform{},
		settings: config.Default,
	}
	q := pp.newOpenState(false)
	pp.state = q

	clipStub := &stubQuickPanelClipboard{}
	platStub := &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1, Name: "Notes"}, ownsForeground: true, pasteErr: quickpanel.ErrInput}
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Client:    pp.client,
		Clipboard: clipStub,
		Platform:  platStub,
		Dispatch:  func(fn func()) { q.live.mergeDone <- fn },
		Visible: func(v bool) {
			q.visible = v
		},
		Changed: func() {},
	})
	ctrl.Open()
	q.live.system = ctrl

	e1 := qpEntry{id: "h1", title: "One", text: "One", kind: "文本", source: "本机"}
	e2 := qpEntry{id: "h2", title: "Two", text: "Two", kind: "文本", source: "本机"}
	q.entries = []qpEntry{e1, e2}
	q.rows = []qpEntry{e1, e2}
	q.toggleMultiSelect(e1)
	q.toggleMultiSelect(e2)
	q.setMergeSeparator("comma")
	q.mergeReqKey = q.mergeSelectionKey()
	q.mergeReqID = "req-post-hide"
	q.mergeCommittedID = "h-merged-post-hide"

	// Trigger paste which hides the panel and then fails during Paste(target).
	q.startMergedApply("h-merged-post-hide", true, false, q.mergeGen)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		q.live.poll(q)
		if !ctrl.Busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if q.visible {
		t.Fatal("expected panel to have hidden before post-hide paste failure")
	}
	if ctrl.FailureMessage() == "" {
		t.Fatal("expected controller FailureMessage after post-hide paste error")
	}

	// Simulate ProcessPanel releasing the hidden window, then reopening.
	pp.release(q, false)
	reopened := pp.newOpenState(false)
	if !reopened.inMultiSelect() {
		t.Fatal("expected reopened panel to restore multi-select mode after post-hide failure")
	}
	if !slices.Equal(reopened.multiIDs, []string{"h1", "h2"}) {
		t.Fatalf("reopened multiIDs = %v, want [h1 h2]", reopened.multiIDs)
	}
	if reopened.mergeSepID != "comma" {
		t.Fatalf("reopened mergeSepID = %q, want comma", reopened.mergeSepID)
	}
	if reopened.mergeCommittedID != "h-merged-post-hide" {
		t.Fatalf("reopened mergeCommittedID = %q, want h-merged-post-hide", reopened.mergeCommittedID)
	}
	reopened.entries = []qpEntry{e1, e2}
	reopened.rows = []qpEntry{e1, e2}
	tt := ui.NewTester(reopened.panel, 460, 420)
	tt.Frame()
	if alert, ok := tt.AccessByRole(ui.RoleAlert, ""); ok {
		t.Fatalf("unexpected inline error alert rendered on reopened panel: %+v", alert)
	}

	// Normal release (no failure) must NOT preserve merge resume state.
	pp.state = reopened
	reopened.visible = true
	pp.release(reopened, false)
	clean := pp.newOpenState(false)
	if clean.inMultiSelect() || len(clean.multiIDs) != 0 || clean.mergeCommittedID != "" {
		t.Fatalf("normal dismiss should not preserve merge state: multi=%v ids=%v committed=%q", clean.inMultiSelect(), clean.multiIDs, clean.mergeCommittedID)
	}
}

func TestQuickPanelTerminalSubmitFailureRotatesRequestIDOnRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var (
		mu         sync.Mutex
		requestIDs []string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", engine.MimeText)
		_, _ = w.Write([]byte("content-" + r.PathValue("id")))
	})
	mux.HandleFunc("POST /v1/submissions", func(w http.ResponseWriter, r *http.Request) {
		var in api.SubmitInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requestIDs = append(requestIDs, in.RequestID)
		attempt := len(requestIDs)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if attempt == 1 {
			// Terminal failure (e.g. storage full): must rotate RequestID on next retry.
			w.WriteHeader(http.StatusInsufficientStorage)
			_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: "storage full", Reason: string(engineapi.CodeResourceExhausted)})
			return
		}
		_ = json.NewEncoder(w).Encode(engine.SubmissionResult{
			RequestID:       engineapi.RequestID(in.RequestID),
			Phase:           engineapi.SubmissionCommitted,
			HistoryID:       "h-merged-retry-ok",
			SyncDisposition: engineapi.SyncNotRequested,
		})
	})

	sock := filepath.Join(t.TempDir(), "u.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close(); _ = ln.Close() })

	client := api.NewClient(sock)
	p := newLiveQuick(ctx, client, "light", nil)
	clipStub := &stubQuickPanelClipboard{}
	platStub := &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1, Name: "Notes"}, ownsForeground: true}
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Client:    client,
		Clipboard: clipStub,
		Platform:  platStub,
		Dispatch:  func(fn func()) { p.live.mergeDone <- fn },
		Visible:   func(bool) {},
		Changed:   func() {},
	})
	ctrl.Open()
	p.live.system = ctrl
	p.live.d.live.items = map[string]api.HistoryItem{
		"h1": {ID: "h1", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
		"h2": {ID: "h2", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
	}
	e1 := qpEntry{id: "h1", title: "One", text: "One", kind: "文本", source: "本机"}
	e2 := qpEntry{id: "h2", title: "Two", text: "Two", kind: "文本", source: "本机"}
	p.entries = []qpEntry{e1, e2}
	p.rows = []qpEntry{e1, e2}
	p.toggleMultiSelect(e1)
	p.toggleMultiSelect(e2)

	// Attempt 1: terminal failure clears mergeReqID and preserves selection.
	p.mergeAndApply(false, false)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.live.poll(p)
		if !p.mergeBusy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p.mergeReqID != "" {
		t.Fatalf("expected mergeReqID cleared after terminal submit failure, got %q", p.mergeReqID)
	}
	if !slices.Equal(p.multiIDs, []string{"h1", "h2"}) {
		t.Fatalf("selection lost after submit failure: %v", p.multiIDs)
	}

	// Attempt 2: rotates to a new RequestID and succeeds.
	p.mergeAndApply(false, false)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.live.poll(p)
		if !p.mergeBusy && !ctrl.Busy && !p.inMultiSelect() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requestIDs) != 2 || requestIDs[0] == requestIDs[1] {
		t.Fatalf("expected 2 distinct RequestIDs across terminal failure retry, got %v", requestIDs)
	}
}

func TestQuickPanelMultiSelectIMECompositionProtectsSpace(t *testing.T) {
	entries := []qpEntry{
		{id: "e1", title: "你好世界", text: "你好世界", kind: "文本", source: "本机", age: "刚刚"},
		{id: "e2", title: "其他条目", text: "其他条目", kind: "文本", source: "本机", age: "1m"},
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	bindFixtureQuick(t, p)
	tt := ui.NewTester(p.panel, qpPanelWidth, qpPanelHeight)
	tt.Frame()

	// Start IME composition in search input: Space must NOT toggle multi-select.
	tt.Compose("ni", 2)
	if !p.composing {
		t.Fatal("expected ObserveInput to set p.composing=true during IME composition")
	}
	tt.Key(0, ui.KeySpace)
	if p.inMultiSelect() || len(p.multiIDs) != 0 {
		t.Fatalf("Space during IME composition must not toggle multi-select: multi=%v ids=%v", p.inMultiSelect(), p.multiIDs)
	}

	// Cancel composition with empty Compose, then Space resumes toggling multi-select.
	tt.Compose("", 0)
	if p.composing {
		t.Fatal("expected empty Compose to clear p.composing")
	}
	tt.Key(0, ui.KeySpace)
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("Space after IME cancel should toggle e1: multiIDs=%v", p.multiIDs)
	}

	// Compose again and commit text: p.composing clears on InputText.
	tt.Compose("hao", 3)
	if !p.composing {
		t.Fatal("expected second Compose to set p.composing=true")
	}
	tt.Type("好")
	if p.composing {
		t.Fatal("expected committed InputText to clear p.composing")
	}
}

func TestQuickPanelMultiSelectImageGridScrollsTwoRows(t *testing.T) {
	rows := make([]qpEntry, 9)
	for i := range rows {
		rows[i] = qpEntry{id: "img-" + string(rune('a'+i)), title: "img", kind: "图片", source: "本机"}
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: rows,
		rows:    rows,
		hovered: -1,
	}
	bindFixtureQuick(t, p)
	p.search().types = []string{"image"}
	// Starting in 3-row single-select at index 6 (row 2, gridTop=0), entering multi-select
	// must clamp gridTop to 1 so the active item stays inside the 2-row viewport.
	p.selectRow(6)
	if p.gridTop != 0 {
		t.Fatalf("single-select 3-row image grid: selectRow(6) gridTop = %d, want 0", p.gridTop)
	}
	p.enterMultiSelect()
	if p.gridTop != 1 {
		t.Fatalf("enterMultiSelect on row 2: gridTop = %d, want 1", p.gridTop)
	}

	// Re-adding an already-selected entry must not clear mergeCommittedID or mergeReqID.
	p.toggleMultiSelect(rows[0])
	p.toggleMultiSelect(rows[1])
	p.mergeReqID = "req-keep"
	p.mergeCommittedID = "h-keep"
	p.addMultiEntry(rows[0])
	if p.mergeCommittedID != "h-keep" || p.mergeReqID != "req-keep" {
		t.Fatalf("addMultiEntry on already-selected item cleared merge state: committed=%q req=%q", p.mergeCommittedID, p.mergeReqID)
	}
}

func TestQuickPanelMultiSelectToggleStackDisplayMode(t *testing.T) {
	entries := []qpEntry{
		{id: "a", title: "Alpha", text: "Alpha", kind: "文本", source: "本机", age: "刚刚"},
	}
	p := &quickPanelState{
		theme: "light",

		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	bindFixtureQuick(t, p)
	p.enterMultiSelect()

	findToggleLabel := func() string {
		for _, a := range p.actions() {
			if a.id == "toggle_stack_mode" {
				return a.label
			}
		}
		return ""
	}
	if got := findToggleLabel(); got != "悬浮形态：切换到底部固定胶囊" {
		t.Fatalf("initial toggle label = %q, want 悬浮形态：切换到底部固定胶囊", got)
	}

	p.runAction("toggle_stack_mode")
	if p.currentStackDisplayMode() != config.StackDisplayCue {
		t.Fatalf("after first toggle: stackDisplayMode = %q, want %q", p.currentStackDisplayMode(), config.StackDisplayCue)
	}
	if got := findToggleLabel(); got != "悬浮形态：切换到跟随光标" {
		t.Fatalf("after first toggle label = %q, want 悬浮形态：切换到跟随光标", got)
	}

	p.runAction("toggle_stack_mode")
	if p.currentStackDisplayMode() != config.StackDisplayCursor {
		t.Fatalf("after second toggle: stackDisplayMode = %q, want %q", p.currentStackDisplayMode(), config.StackDisplayCursor)
	}
	if got := findToggleLabel(); got != "悬浮形态：切换到底部固定胶囊" {
		t.Fatalf("after second toggle label = %q, want 悬浮形态：切换到底部固定胶囊", got)
	}
}

func TestMergeShortcutBindingMulti(t *testing.T) {
	base := []string{"shift+arrowleft", "shift+arrowup"}
	appended := mergeShortcutBinding(base, -1, "shift+p")
	if !slices.Equal(appended, []string{"shift+arrowleft", "shift+arrowup", "shift+p"}) {
		t.Fatalf("append = %v", appended)
	}
	// Duplicate chord is deduplicated.
	deduped := mergeShortcutBinding(appended, -1, "shift+arrowleft")
	if !slices.Equal(deduped, appended) {
		t.Fatalf("deduped = %v, want %v", deduped, appended)
	}
	// Edit specific index replaces only that slot.
	edited := mergeShortcutBinding(appended, 1, "shift+k")
	if !slices.Equal(edited, []string{"shift+arrowleft", "shift+k", "shift+p"}) {
		t.Fatalf("edited = %v", edited)
	}
}

func TestQuickPanelNeverRendersInlineErrorAlert(t *testing.T) {
	ctx := t.Context()

	pp := NewProcessPanelWithPlatform(ctx, api.NewClient("/nonexistent.sock"), &stubQuickPanelClipboard{}, config.Default, nil, &stubQuickPanelPlatform{})

	// 1. Missing paste target open -> dismiss -> reopen renders no alert.
	q := pp.newOpenState(false)
	pp.state = q
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Clipboard: &stubQuickPanelClipboard{},
		Platform:  &stubQuickPanelPlatform{},
		Dispatch:  func(fn func()) { fn() },
		Visible:   func(v bool) { q.visible = v },
		Changed:   func() {},
	})
	ctrl.Open()
	q.live.system = ctrl
	q.visible = false
	pp.release(q, false)

	reopened := pp.newOpenState(false)
	ctrl2 := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Clipboard: &stubQuickPanelClipboard{},
		Platform:  &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1, Name: "Notes"}, ownsForeground: true, checkErr: quickpanel.ErrPermission},
		Dispatch:  func(fn func()) { fn() },
		Visible:   func(v bool) { reopened.visible = v },
		Changed:   func() {},
	})
	ctrl2.Open()
	reopened.live.system = ctrl2
	reopened.entries = []qpEntry{{id: "h1", title: "Hello", text: "Hello", kind: "文本", source: "本机"}}
	reopened.rows = slices.Clone(reopened.entries)

	// 2. Even after an explicit visible paste failure (ErrPermission), no RoleAlert is rendered.
	if err := ctrl2.Start("h1", false, true, false); !errors.Is(err, quickpanel.ErrPermission) {
		t.Fatalf("Start expected ErrPermission, got %v", err)
	}
	if ctrl2.FailureMessage() == "" {
		t.Fatal("expected controller to record FailureMessage internally")
	}

	tt := ui.NewTester(reopened.panel, 460, 420)
	tt.Frame()
	if alert, ok := tt.AccessByRole(ui.RoleAlert, ""); ok {
		t.Fatalf("Quick Panel must never render an inline error alert: %+v", alert)
	}
}
