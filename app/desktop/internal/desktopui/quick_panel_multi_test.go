package desktopui

import (
	"context"
	"encoding/json"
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

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestQuickPanelMultiSelectOrderSearchReorderAndMerge(t *testing.T) {
	entries := []qpEntry{
		{id: "a", title: "Alpha", text: "Alpha full", kind: "文本", source: "本机", age: "刚刚"},
		{id: "b", title: "Beta", text: "Beta full", kind: "链接", source: "本机", age: "1m"},
		{id: "c", title: "Gamma", text: "Gamma full", kind: "代码", source: "本机", age: "2m"},
	}
	p := &quickPanelState{
		theme:   "light",
		mode:    "history",
		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}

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
	p.query = "Beta"
	p.applySearch()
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
	if p.query != "" {
		t.Fatalf("expected Esc to clear query first, got %q", p.query)
	}
	if len(p.multiIDs) != 3 {
		t.Fatalf("expected Esc clearing filter to preserve selection, got %v", p.multiIDs)
	}

	// Merge and paste.
	p.queryDue = time.Time{}
	p.mergeAndApply(true, false)
	if len(p.effects) != 1 {
		t.Fatalf("effects = %v, want 1 merge_paste effect", p.effects)
	}
	eff := p.effects[0]
	if eff.Action != "merge_paste" || eff.Text != wantMerged || eff.Entry != "a,b,c" {
		t.Fatalf("unexpected effect: %+v", eff)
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
		theme:   "light",
		mode:    "history",
		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}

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
	if len(p.effects) != 0 {
		t.Fatalf("expected no merge effect for non-text selection, got %+v", p.effects)
	}
	if p.pasteFailure == "" {
		t.Fatal("expected pasteFailure hint when attempting non-text merge")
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

func TestQuickPanelMultiSelectRenderUI(t *testing.T) {
	entries := []qpEntry{
		{id: "e1", title: "alice@example.com", text: "alice@example.com", kind: "文本", source: "本机", age: "刚刚"},
		{id: "e2", title: "https://unic.app/docs", text: "https://unic.app/docs", kind: "链接", source: "本机", age: "1m"},
		{id: "e3", title: "cover.png", text: "cover.png", kind: "图片", source: "iPhone", age: "2m"},
	}
	p := &quickPanelState{
		theme:   "light",
		mode:    "history",
		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}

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
	satTester.SetSize(w2, h2)
	panelTester.Frame()
	satTester.Frame()
	if b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight); b.Y != 0 || b.Height != qpPanelHeight {
		t.Fatalf("multi-select satellite anchor = %+v, want top-aligned full height", b)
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
		theme:   "light",
		mode:    "history",
		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}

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

	sat := ui.NewTester(p.satellite, w3, h3)
	sat.Frame()

	// Drag row 2 ("Row item-c") onto row 0 ("Row item-a") to reorder [c, a, b].
	rFrom, okFrom := sat.Find("Row item-c")
	rTo, okTo := sat.Find("Row item-a")
	if !okFrom || !okTo {
		t.Fatalf("queue rows not found: okFrom=%v okTo=%v", okFrom, okTo)
	}
	sat.Press(rFrom.X+rFrom.W/2, rFrom.Y+rFrom.H/2)
	sat.Move(rFrom.X+rFrom.W/2, rFrom.Y+rFrom.H/2-12)
	sat.Move(rTo.X+rTo.W/2, rTo.Y+rTo.H/2)
	sat.Release(rTo.X+rTo.W/2, rTo.Y+rTo.H/2)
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
	sat.SetSize(wMax, hMax)
	sat.Frame()
	if p.satelliteScroll.MaxY <= 0 {
		t.Fatalf("expected queue scroll container to overflow at max height, MaxY=%v", p.satelliteScroll.MaxY)
	}
	mergeHdr, ok := sat.Find("合并分隔符")
	if !ok {
		t.Fatal("expected pinned merge operation area ('合并分隔符') to be rendered")
	}
	if mergeHdr.Y+mergeHdr.H > float32(hMax) {
		t.Fatalf("pinned merge operation area overflowed satellite height %d: rect=%+v", hMax, mergeHdr)
	}
}

func TestQuickPanelMultiSelectSpaceAndSearchInteraction(t *testing.T) {
	entries := []qpEntry{
		{id: "e1", title: "nginx config", text: "nginx config", kind: "文本", source: "本机", age: "刚刚"},
		{id: "e2", title: "nginx reload", text: "nginx reload", kind: "文本", source: "本机", age: "1m"},
		{id: "e3", title: "redis cli", text: "redis cli", kind: "文本", source: "本机", age: "2m"},
	}
	p := &quickPanelState{
		theme:   "light",
		mode:    "history",
		visible: true,
		entries: slices.Clone(entries),
		rows:    slices.Clone(entries),
		hovered: -1,
	}
	tt := ui.NewTester(p.panel, qpPanelWidth, qpPanelHeight)
	tt.Frame()

	// 1. Empty query: bare Space enters multi-select and toggles row 0.
	tt.TypeKey(0, ui.KeySpace, " ")
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("after empty-query Space: multiIDs = %v, want [e1]", p.multiIDs)
	}
	if p.query != "" {
		t.Fatalf("after empty-query Space: query = %q, want empty", p.query)
	}

	// 2. Typing a search query switches back to typing mode so bare Space inserts a space.
	tt.Type("nginx")
	tt.Advance(350 * time.Millisecond)
	if p.listBrowsing {
		t.Fatal("expected listBrowsing=false while typing")
	}
	tt.TypeKey(0, ui.KeySpace, " ")
	if p.query != "nginx " {
		t.Fatalf("bare Space while typing: query = %q, want %q", p.query, "nginx ")
	}
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("bare Space while typing should not toggle selection: multiIDs = %v", p.multiIDs)
	}

	// 3. Navigating the result list enters listBrowsing so bare Space toggles without modifying query.
	tt.Advance(350 * time.Millisecond)
	tt.Key(0, ui.KeyDown)
	if !p.listBrowsing || p.selected != 1 {
		t.Fatalf("after KeyDown: listBrowsing=%v selected=%d, want true, 1", p.listBrowsing, p.selected)
	}
	tt.TypeKey(0, ui.KeySpace, " ")
	if !slices.Equal(p.multiIDs, []string{"e1", "e2"}) {
		t.Fatalf("after KeyDown + Space: multiIDs = %v, want [e1 e2]", p.multiIDs)
	}
	if p.query != "nginx " {
		t.Fatalf("after KeyDown + Space: query = %q, want %q", p.query, "nginx ")
	}

	// 4. Moving text caret with Left exits listBrowsing; Shift+Space still toggles unconditionally.
	tt.Key(0, ui.KeyLeft)
	if p.listBrowsing {
		t.Fatal("expected KeyLeft to exit listBrowsing")
	}
	tt.Key(ui.Shift, ui.KeySpace)
	if !slices.Equal(p.multiIDs, []string{"e1"}) {
		t.Fatalf("after Shift+Space: multiIDs = %v, want [e1] (e2 toggled off)", p.multiIDs)
	}

	// 5. In multi-select mode, Cmd+1 / Ctrl+1 toggles row 0 instead of pasting and closing.
	cmd := ui.Cmd
	if runtime.GOOS != "darwin" {
		cmd = ui.Ctrl
	}
	tt.Key(cmd, ui.Key2)
	if !p.visible || len(p.effects) != 0 {
		t.Fatalf("Cmd+2 in multi-select should not paste/close: visible=%v effects=%v", p.visible, p.effects)
	}
	if !slices.Equal(p.multiIDs, []string{"e1", "e2"}) {
		t.Fatalf("after Cmd+2 in multi-select: multiIDs = %v, want [e1 e2]", p.multiIDs)
	}
}

type stubQuickPanelPlatform struct {
	target quickpanel.Target
}

func (s *stubQuickPanelPlatform) Capture() (quickpanel.Target, error)   { return s.target, nil }
func (s *stubQuickPanelPlatform) Check(quickpanel.Target) error         { return nil }
func (s *stubQuickPanelPlatform) Activate(quickpanel.Target) error      { return nil }
func (s *stubQuickPanelPlatform) Ready(quickpanel.Target) (bool, error) { return true, nil }
func (s *stubQuickPanelPlatform) Paste(quickpanel.Target) error         { return nil }
func (s *stubQuickPanelPlatform) OwnsForeground() bool                  { return false }

type stubQuickPanelClipboard struct {
	mu      sync.Mutex
	applied []string
}

func (s *stubQuickPanelClipboard) Apply(_ context.Context, _ *api.Client, id string, _ bool) (string, error) {
	s.mu.Lock()
	s.applied = append(s.applied, id)
	s.mu.Unlock()
	return "m-" + id, nil
}
func (s *stubQuickPanelClipboard) Matches(_ string) bool { return true }

func TestQuickPanelLiveMergeFullTextAndSuppressCue(t *testing.T) {
	longA := strings.Repeat("A", 2400) + "-tailA"
	longB := strings.Repeat("B", 2400) + "-tailB"

	var mu sync.Mutex
	var gotSubmit api.SubmitInput
	submitCh := make(chan struct{}, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "h1":
			_, _ = w.Write([]byte(longA))
		case "h2":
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
			RequestID: engine.RequestID(in.RequestID),
			Phase:     engine.SubmissionCommitted,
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
	platStub := &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1, PID: 100, Name: "Notes"}}
	ctrl := quickpanel.New(quickpanel.Options{
		Context:   ctx,
		Client:    client,
		Clipboard: clipStub,
		Platform:  platStub,
		Dispatch:  func(fn func()) { fn() },
		Visible:   func(bool) {},
		Changed:   func() {},
	})
	ctrl.Open()
	p.live.system = ctrl
	p.live.d.live.items = map[string]api.HistoryItem{
		"h1": {ID: "h1", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
		"h2": {ID: "h2", Kind: "text", Parts: []api.HistoryPart{{MIME: engine.MimeText}}},
	}

	// Put truncated previews in entries to prove liveMergeAndApply reads full text.
	e1 := qpEntry{id: "h1", title: "AAA...", text: "AAA...", kind: "文本", source: "本机"}
	e2 := qpEntry{id: "h2", title: "BBB...", text: "BBB...", kind: "文本", source: "本机"}
	p.entries = []qpEntry{e1, e2}
	p.rows = []qpEntry{e1, e2}
	p.toggleMultiSelect(e2)
	p.toggleMultiSelect(e1)
	p.setMergeSeparator("blank")

	p.mergeAndApply(true, false)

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
}
