package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/texttoolsfixture"
)

// Process scenarios and failure modes precede implementation in the search contract.
// The disconnected replay uses a software renderer. No native window or system clipboard is started.
func scenarioHistorySearchProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	root, e := filepath.Abs("../../../..")
	if e != nil {
		t.Fatal(e)
	}
	private, e := os.MkdirTemp("/tmp", "unic-search-")
	if e != nil {
		t.Fatal(e)
	}
	private, e = filepath.EvalSymlinks(private)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := os.RemoveAll(private); e != nil {
			t.Error(e)
		}
	}()
	hash := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	sources := map[string]string{}
	for _, dir := range []string{"engine", "internal/store", "internal/localapi", "app/service", "app/desktop"} {
		if e = filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") {
				return nil
			}
			b, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			rel, _ := filepath.Rel(root, p)
			sources[rel] = hash(b)
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	checks := []string{}
	succeeded := false
	receipt := map[string]any{"source_sha256": sources, "native_ui": false, "renderer": false}
	defer func() {
		receipt["passed"] = succeeded && !t.Failed()
		receipt["checks"] = checks
		if path := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); path != "" {
			b, _ := json.MarshalIndent(receipt, "", "  ")
			if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
				t.Error(e)
			}
			if e := os.WriteFile(path, b, 0600); e != nil {
				t.Error(e)
			}
		}
	}()
	exe := filepath.Join(private, "unicd")
	build := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "./app/service/cmd/unicd")
	build.Dir = root
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build: %v\n%s", e, out)
	}
	binary, e := os.ReadFile(exe)
	if e != nil {
		t.Fatal(e)
	}
	receipt["unicd_sha256"] = hash(binary)
	home := filepath.Join(private, "home")
	if e = os.MkdirAll(filepath.Join(home, "inbox", "file-cache"), 0700); e != nil {
		t.Fatal(e)
	}
	// Offline import is a distinct production insertion path; reopen the same profile afterwards.
	importer, e := engine.New(ctx, engine.Options{DataDir: home, MigrationMode: true})
	if e != nil {
		t.Fatal(e)
	}
	imported := "Imported migration marker"
	_, e = importer.ImportHistory(ctx, engineapi.HistoryImportRequest{Source: "acceptance", RecordID: "1", CreatedAtMs: time.Now().Add(-48 * time.Hour).UnixMilli(), Content: engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: "text/plain", Size: int64(len(imported)), Reader: strings.NewReader(imported)}}}})
	if e != nil {
		t.Fatal(e)
	}
	if e = importer.Close(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = texttoolsfixture.Install(ctx, root, home); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n[plugins]\norder=[\"example.texttools\"]\n"), 0600); e != nil {
		t.Fatal(e)
	}
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "UNIC_") {
			env = append(env, v)
		}
	}
	var proc *exec.Cmd
	var logs bytes.Buffer
	start := func() {
		t.Helper()
		proc = exec.CommandContext(ctx, exe)
		proc.Env = append(env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
		proc.Stdout = &logs
		proc.Stderr = &logs
		if e := proc.Start(); e != nil {
			t.Fatal(e)
		}
	}
	stop := func() {
		if proc != nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
			proc = nil
		}
	}
	defer stop()
	start()
	var resultReads, catalogueReads, panelCounts atomic.Int64
	searchClient := func(panel bool) *api.Client {
		client := api.NewClient(filepath.Join(home, "unic.sock"))
		client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
			return browsingTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/v1/history/search":
					resultReads.Add(1)
				case "/v1/history/search/candidates":
					catalogueReads.Add(1)
				case "/v1/history/search/counts":
					if panel {
						panelCounts.Add(1)
					}
				}
				return next.RoundTrip(r)
			})
		})
		return client
	}
	client := searchClient(false)
	wait := func(label string, f func() bool) {
		t.Helper()
		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) {
			if f() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	wait("service", func() bool { _, e := client.Status(ctx); return e == nil })
	submit := func(key, text, format string) string {
		t.Helper()
		out, e := client.Submit(ctx, api.SubmitInput{RequestID: key, Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: format, Data: []byte(text)}}}})
		if e != nil {
			t.Fatal(e)
		}
		return string(out.HistoryID)
	}
	search := func(q engineapi.HistorySearchQuery) api.HistorySearchPage {
		t.Helper()
		page, e := client.SearchHistory(ctx, engineapi.HistorySearchRequest{Query: q, Limit: 200})
		if e != nil {
			t.Fatal(e)
		}
		return page
	}
	requireIDs := func(q engineapi.HistorySearchQuery, want ...string) {
		t.Helper()
		page := search(q)
		got := []string{}
		for _, h := range page.Hits {
			got = append(got, h.Item.ID)
		}
		if len(got) != len(want) {
			t.Fatalf("result count: got %d want %d", len(got), len(want))
		}
		for _, id := range want {
			found := false
			for _, g := range got {
				found = found || g == id
			}
			if !found {
				t.Fatal("expected record missing")
			}
		}
	}
	long := strings.Repeat("padding ", 40000) + "终点产品讨论 CAFÉ 😀 100% _tag AND a\"b"
	longID := submit("long", long, "text/plain")
	separated := submit("separated", "foo ... bar", "text/plain")
	phrase := submit("phrase", "foo bar", "text/plain")
	// Keep all positive and single-term negative controls beyond the first page.
	adjacent := submit("adjacent", "Hi 你好", "text/plain")
	apart := submit("apart", "Hi ... 你好", "text/plain")
	reversed := submit("reversed", "你好，HI", "text/plain")
	literalAnd := submit("literal-and", "Hi and 你好", "text/plain")
	submit("english-only", "Hi", "text/plain")
	submit("chinese-only", "你好", "text/plain")
	htmlID := submit("html", "<html><head><title>head-only-secret</title></head><body><script>hidden-script-secret</script><style>hidden-style-secret</style><p>HTML visible product</p></body></html>", "text/html")
	for n := 0; n < 55; n++ {
		submit(fmt.Sprintf("page-%d", n), fmt.Sprintf("unrelated row %d", n), "text/plain")
	}
	for _, term := range []string{"产", "产品", "产品讨", "café", "😀", "100%", "_tag", "a\"b"} {
		requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{term}}, longID)
	}
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"AND"}}, longID, literalAnd)
	var full bytes.Buffer
	if e = client.CopyHistoryContent(ctx, longID, 0, &full); e != nil {
		t.Fatal(e)
	}
	if hash(full.Bytes()) != hash([]byte(long)) {
		t.Fatal("payload hash mismatch")
	}
	checks = append(checks, "global short-CJK/literal/Unicode search finds long old content beyond previews; exact payload hash verified")
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"foo", "bar"}}, separated, phrase)
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"foo bar"}}, phrase)
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"HTML visible"}, Types: []engineapi.HistorySearchType{"richtext"}}, htmlID)
	for _, term := range []string{"hidden-script-secret", "hidden-style-secret", "head-only-secret"} {
		requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{term}})
	}
	migrationPage := search(engineapi.HistorySearchQuery{TextTerms: []string{"migration marker"}})
	if len(migrationPage.Hits) != 1 {
		t.Fatal("offline import missing")
	}
	requireIDs(engineapi.HistorySearchQuery{Sources: []engineapi.HistorySearchSource{{Kind: "migration"}}, TextTerms: []string{"migration marker"}}, migrationPage.Hits[0].Item.ID)
	malformedID := submit("html-fragment", "<head><title>hidden-fragment-title</title><body><p>fixed-fragment-needle</p>", "text/html")
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"fixed-fragment-needle"}}, malformedID)
	inlineID := submit("html-inline", "<p>spanjoin<strong>case</strong></p>", "text/html")
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"spanjoincase"}}, inlineID)
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"hidden-fragment-title"}})
	checks = append(checks, "phrases and terms differ; HTML fallback omits scripts/styles/head; offline imports are indexed")
	// Tag-mode differences must be explicit and counts must use exactly the same predicate.
	for id, tags := range map[string][]string{longID: {"work", "design"}, phrase: {"work"}, separated: {"design"}} {
		it, e := client.GetHistory(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = client.UpdateHistory(ctx, id, api.HistoryUpdate{Revision: it.Revision, Tags: &tags}); e != nil {
			t.Fatal(e)
		}
	}
	all := engineapi.HistorySearchQuery{Tags: []string{"work", "design"}, TagMatch: "all"}
	any := all
	any.TagMatch = "any"
	requireIDs(all, longID)
	requireIDs(any, longID, phrase, separated)
	counts, e := client.CountHistorySearches(ctx, engineapi.HistorySearchCountsRequest{Queries: []engineapi.HistorySearchQuery{all, any, {TextTerms: []string{"foo bar"}}}})
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(counts.Counts, []uint64{1, 3, 1}) {
		t.Fatal("prospective counts differ", counts.Counts)
	}
	checks = append(checks, "all/any tags and batch counts match complete prospective queries")
	// A bundle matches once, and a phrase cannot span two stored names.
	path1 := filepath.Join(private, "alpha.txt")
	path2 := filepath.Join(private, "beta.png")
	for _, p := range []string{path1, path2} {
		if e = os.WriteFile(p, []byte("not-searchable-file-body"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	sent, e := client.Submit(ctx, api.SubmitInput{RequestID: "files", Snapshot: clip.Snapshot{Files: []clip.File{{Name: "alpha.txt", Path: path1, Size: 24}, {Name: "beta.png", Path: path2, Size: 24}}}})
	if e != nil {
		t.Fatal(e)
	}
	fileID := string(sent.HistoryID)
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"alpha", "beta"}}, fileID)
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"alpha.txt\nbeta.png"}})
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"not-searchable-file-body"}})
	requireIDs(engineapi.HistorySearchQuery{Extensions: []string{"txt", "png"}}, fileID)
	candidates, e := client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: "extension", Limit: 200})
	if e != nil || len(candidates.Candidates) != 2 {
		t.Fatal("extension catalogue", e)
	}
	candidates, e = client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: "tag", Prefix: "wor", Limit: 200})
	if e != nil || len(candidates.Candidates) != 1 || candidates.Candidates[0].Value != "work" {
		t.Fatal("tag catalogue", e)
	}
	checks = append(checks, "file-name/extension search uses stored basenames without body search; catalogues contain real values")
	page := search(engineapi.HistorySearchQuery{TextTerms: []string{"产品"}})
	for _, hit := range page.Hits {
		rr := []rune(hit.Preview.Text)
		if len(rr) > 512 || len(hit.Preview.Highlights) == 0 {
			t.Fatal("preview bounds/highlights")
		}
		for _, r := range hit.Preview.Highlights {
			if r.Start < 0 || r.End > len(rr) || r.Start >= r.End {
				t.Fatal("bad rune range")
			}
		}
	}
	checks = append(checks, "bounded previews carry valid rune highlight ranges")
	first, e := client.SearchHistory(ctx, engineapi.HistorySearchRequest{Limit: 10})
	if e != nil || first.NextCursor == "" {
		t.Fatal("missing cursor", e)
	}
	if _, e = client.SearchHistory(ctx, engineapi.HistorySearchRequest{Query: all, Cursor: first.NextCursor}); api.ReasonOf(e) != "conflict" {
		t.Fatal("cursor not bound to full query", e)
	}
	if _, e = client.SearchHistory(ctx, engineapi.HistorySearchRequest{Cursor: first.NextCursor + "x"}); api.ReasonOf(e) != "invalid_argument" {
		t.Fatal("tampered cursor accepted", e)
	}
	cancelled, cc := context.WithCancel(ctx)
	cc()
	if _, e = client.SearchHistory(cancelled, engineapi.HistorySearchRequest{}); e == nil {
		t.Fatal("cancelled search succeeded")
	}
	checks = append(checks, "signed cursors reject changed queries and tampering; cancellation is visible")
	// Search projection changes must reach both existing desktop editor models without rendering.
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	// Exercise production content reads through the real service without a renderer.
	wait("prefetch metadata", func() bool {
		d.live.advance(d)
		return d.live.Browse.Loaded && !d.live.Browse.Loading && len(d.live.Browse.Rows) == 50
	})
	l := d.live
	window := func(first, last int) {
		t.Helper()
		d.history.Select(d.live.Browse.Rows[first].ID)
		l.Browse.Prefetch(d.live.Browse.Rows, first, last)
		wait("prefetch window", func() bool {
			l.advance(d)
			if l.Browse.Details.Pending() > history.DetailReadLimit {
				t.Fatal("content read concurrency exceeds bound")
			}
			for i := max(0, first-10); i <= min(len(d.live.Browse.Rows)-1, last+10); i++ {
				if _, ok := l.Browse.Details.Cached(d.live.Browse.Rows[i].ID); !ok {
					return false
				}
			}
			return l.Browse.Details.Pending() == 0
		})
	}
	window(20, 39)
	if l.Browse.Details.CacheSize() != 40 {
		t.Fatalf("20 visible plus ten each side: got %d", l.Browse.Details.CacheSize())
	}
	serialBefore := l.Browse.ContentRevision
	for i := 20; i <= 39; i++ {
		d.history.Select(d.live.Browse.Rows[i].ID)
		l.Browse.LoadDetail()
		if l.Browse.DetailBusy || d.live.Browse.Current().Text == "" {
			t.Fatal("prefetched selection is not immediately ready")
		}
	}
	if l.Browse.ContentRevision != serialBefore || l.Browse.Details.Pending() != 0 {
		t.Fatal("cached selection reread content")
	}
	window(40, 49)
	if l.Browse.Details.CacheSize() != 20 {
		t.Fatalf("bottom window retained %d details", l.Browse.Details.CacheSize())
	}
	for i := 0; i < 30; i++ {
		v := d.live.Browse.Rows[i]
		if v.Text != "" || v.Image != nil || v.Rich != nil || v.Folder != nil {
			t.Fatal("evicted entry retains payload")
		}
	}
	window(0, 19)
	if l.Browse.Details.CacheSize() != 30 {
		t.Fatal("reverse scroll did not refill top window")
	}
	// Keep the active detail while its list row leaves the prefetch window.
	d.history.Select(d.live.Browse.Rows[0].ID)
	l.Browse.Prefetch(d.live.Browse.Rows, 40, 49)
	wait("active detail retained", func() bool {
		l.advance(d)
		return l.Browse.Details.Pending() == 0 && l.Browse.Details.CacheSize() == 21
	})
	if d.live.Browse.Current().Text == "" {
		t.Fatal("scrolling removed the active detail")
	}
	// Reconciliation must preserve ready content and must not refetch it.
	serialBefore = l.Browse.ContentRevision
	appliedBefore := l.Browse.Revision
	l.Browse.History.(*historyapp.Session).Schedule(time.Time{})
	wait("prefetch reconciliation", func() bool { l.advance(d); return !l.Browse.History.Deadline().IsZero() && !l.Browse.Loading })
	if l.Browse.Revision != appliedBefore || l.Browse.ContentRevision != serialBefore || l.Browse.Details.Pending() != 0 {
		t.Fatal("unchanged reconciliation reread details")
	}
	// Leave active reads outstanding before replacing the search generation.
	l.Browse.Prefetch(d.live.Browse.Rows, 40, 49)
	checks = append(checks, "20 visible details plus ten per side are prefetched; cached selection is immediate without rereads; scrolling evicts and reverse scrolling refills payloads")
	wait("desktop query", func() bool {
		d.live.Browse.Search.Query = "产品"
		d.live.Browse.Search.Buffer = "产品"
		d.live.advance(d)
		return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 && d.live.Browse.Rows[0].ID == longID
	})
	for id := range l.Browse.Details.(*historyapp.Details).Content {
		if id != longID {
			t.Fatal("obsolete query payload survived")
		}
	}
	l.Browse.Prefetch(d.live.Browse.Rows, 0, 0)
	wait("search detail prefetch", func() bool {
		l.advance(d)
		_, ok := l.Browse.Details.Cached(longID)
		return ok && l.Browse.Details.Pending() == 0
	})
	serialBefore = l.Browse.ContentRevision
	l.Browse.LoadDetail()
	if l.Browse.DetailBusy || l.Browse.ContentRevision != serialBefore {
		t.Fatal("search result reread prefetched detail")
	}
	checks = append(checks, "search results reuse viewport prefetch and reject prior-query completions")
	checks = append(checks, "main desktop uses global content search rather than page filtering")
	quick := fixtureLiveQuick(ctx, searchClient(true), "system")
	defer quick.binding.Events.Close()
	ql := quick.binding
	wait("quick prefetch metadata", func() bool {
		quick.Poll()
		return len(ql.Browse.Rows) == 50 && !quick.binding.Browse.Loading
	})
	const quickFirst, quickLast, quickNeighbors = 20, 39, 3
	ql.Browse.Prefetch(ql.Browse.Rows, quickFirst, quickLast)
	wait("quick prefetch", func() bool {
		quick.Poll()
		return ql.Browse.DetailCached(ql.Browse.Rows[quickFirst].ID) && ql.Browse.Details.Pending() == 0
	})
	for index := range ql.Browse.Rows {
		id := ql.Browse.Rows[index].ID
		want := id == ql.Browse.Selected || (index >= quickFirst-quickNeighbors && index <= quickLast+quickNeighbors)
		if cached := ql.Browse.DetailCached(id); cached != want {
			t.Fatalf("quick prefetch row %d: cached=%t, want %t", index, cached, want)
		}
	}
	quick.HoverRow(22)
	if quick.displayedPreview() != "" {
		quick.TogglePreview()
	}
	quick.TogglePreview()
	quick.Poll()
	if ql.Browse.DetailBusy || quick.binding.Browse.Current().Text == "" || quick.ActiveIndex() != 22 || quick.displayedPreview() != ql.Browse.Rows[22].ID {
		t.Fatal("quick prefetched preview was not immediately ready")
	}
	checks = append(checks, "Quick Panel caches only visible rows, three neighbors per side and the selection. Hover previews are immediately ready.")
	// Exercise both production editors against one immutable corpus. Wait for the
	// requested generation, then compare actual IDs in order, including misses.
	allTerms := []string{literalAnd, reversed, apart, adjacent}
	type observation struct {
		Case                        string
		MainHits, PanelHits         int
		MainReadyMS, PanelReadyMS   int64
		MainRequests, PanelRequests int64
	}
	var observed []observation
	var replay []historyObservation
	var unsolicitedCounts int64
	wait("both base catalogues", func() bool {
		l.advance(d)
		quick.Poll()
		return l.Browse.History.(*historyapp.Session).CatalogueComplete("tag") && ql.Browse.History.(*historyapp.Session).CatalogueComplete("tag")
	})
	warmed := catalogueReads.Load()
	d.live.Browse.Search.Refresh(d.live.Browse)
	for _, tc := range []struct {
		name, input string
		want        []string
		relax       string
	}{
		{"two terms", "Hi 你好", allTerms, ""},
		{"quoted phrase", `"Hi 你好"`, []string{adjacent}, ""},
		{"reordered terms", "你好 hi", allTerms, ""},
		{"escaped space", `Hi\ 你好`, []string{adjacent}, ""},
		{"literal conjunction", "Hi and 你好", []string{literalAnd}, ""},
		{"whitespace", "  Hi\t 你好  ", allTerms, ""},
		{"no match", "Hi missingtoken 你好", nil, ""},
		{"filtered phrase", "/text \"Hi 你好\"", []string{adjacent}, ""},
		{"tag intersection", "#work #design 产品", []string{longID}, ""},
		{"extension and filename", "ext:txt alpha beta", []string{fileID}, ""},
		{"tag miss", "#work Hi 你好", nil, "tag"},
		{"filtered miss", "/image Hi 你好", nil, "type"},
		{"pending completion", "/image Hi 你好 /te", nil, "type"},
	} {
		obs := observation{Case: tc.name}
		d.live.Browse.Search.Clear(d.live.Browse)
		ql.Browse.Search.Clear(quick.binding.Browse)
		before := resultReads.Load()
		started := time.Now()
		editFixtureSearch(d.live.Browse, tc.input)
		wait("main "+tc.name, func() bool {
			l.advance(d)
			return !l.Browse.Loading && l.Browse.DisplayedKey == d.live.Browse.QueryKey()
		})
		obs.MainReadyMS = time.Since(started).Milliseconds()
		obs.MainRequests = resultReads.Load() - before
		main := observeHistory(d)
		var panelIDs []string
		before = resultReads.Load()
		started = time.Now()
		editFixtureSearch(quick.binding.Browse, tc.input)
		quick.ApplySearch()
		wait("panel "+tc.name, func() bool {
			quick.Poll()
			return !ql.Browse.Loading && ql.Browse.DisplayedKey == quick.binding.Browse.QueryKey()
		})
		obs.PanelReadyMS = time.Since(started).Milliseconds()
		obs.PanelRequests = resultReads.Load() - before
		for _, row := range ql.Browse.Rows {
			panelIDs = append(panelIDs, row.ID)
		}
		replay = append(replay, main)
		obs.MainHits, obs.PanelHits = len(main.ids), len(panelIDs)
		observed = append(observed, obs)
		receipt["editor_search"] = observed
		if obs.MainRequests != 1 || obs.PanelRequests != 1 {
			t.Fatalf("%s: expected a single result request per settled edit (main %d, panel %d)", tc.name, obs.MainRequests, obs.PanelRequests)
		}
		if !slices.Equal(main.ids, tc.want) || !slices.Equal(panelIDs, tc.want) {
			t.Fatalf("%s: unexpected result IDs or order (main %d, panel %d)", tc.name, len(main.ids), len(panelIDs))
		}
		// Predict the removal of a filter with zero hits. The action must
		// preserve both terms and produce exactly the predicted rows.
		dim := tc.relax
		if dim == "" {
			continue
		}
		if dim == "tag" {
			unsolicitedCounts = panelCounts.Load()
		}
		if tc.name == "pending completion" && (!d.live.Browse.Search.Open || len(quick.Suggestions()) == 0) {
			t.Fatal("both editors must offer the unfinished type before relaxation")
		}
		matches := func(r browse.Relaxation) bool { return r.ID == dim && r.Count == len(allTerms) }
		wait("same "+dim+" relaxation count", func() bool {
			l.advance(d)
			quick.Poll()
			_, trials := d.live.Browse.Filters().RelaxationTrials()
			l.Browse.History.RequestCounts(trials)
			mainOptions, panelOptions := d.live.Browse.ActiveRelaxations(), quick.Relaxations()
			return slices.ContainsFunc(mainOptions, matches) && slices.ContainsFunc(panelOptions, matches)
		})
		d.live.Browse.RelaxSearch(dim)
		quick.RelaxSearch(dim)
		quick.ApplySearch()
		wait(dim+" relaxation applied", func() bool {
			l.advance(d)
			quick.Poll()
			return !l.Browse.Loading && !ql.Browse.Loading && l.Browse.DisplayedKey == d.live.Browse.QueryKey() && ql.Browse.DisplayedKey == quick.binding.Browse.QueryKey()
		})
		// Removing a filter is also a settled edit. Omitting this step
		// would turn the next unfinished prefix into a duplicate query.
		replay = append(replay, observeHistory(d))
		if len(d.live.Browse.Rows) != len(allTerms) || len(ql.Browse.Rows) != len(allTerms) {
			t.Fatalf("%s: predicted %d results, got main %d and panel %d", tc.name, len(allTerms), len(d.live.Browse.Rows), len(ql.Browse.Rows))
		}
		for i, id := range allTerms {
			if d.live.Browse.Rows[i].ID != id || ql.Browse.Rows[i].ID != id {
				t.Fatalf("unexpected %s relaxation result order", dim)
			}
		}
		if tc.name == "pending completion" {
			if !d.live.Browse.Search.Open || len(quick.Suggestions()) == 0 {
				t.Fatal("removing a filter lost the pending suggestion")
			}
			receipt["pending_completion_relaxation_hits"] = len(allTerms)
		}
		receipt[dim+"_relaxation_hits"] = len(allTerms)
	}
	replayHistorySearch(ctx, t, root, private, home, replay, receipt)
	checks = append(checks, "standalone session and disconnected software list match the accepted main-window searches and selections")
	extra := catalogueReads.Load() - warmed
	receipt["panel_counts_before_relaxation"] = unsolicitedCounts
	receipt["candidate_reads_after_warmup"] = extra
	if extra != 0 || unsolicitedCounts != 0 {
		t.Fatalf("unchanged search metadata caused %d more candidate reads and %d unrequested panel count reads", extra, unsolicitedCounts)
	}
	checks = append(checks, "both editors require one result read per settled edit and agree on terms, phrases, filters, relaxation counts and misses beyond the first page")
	editFixtureSearch(quick.binding.Browse, `"foo bar"`)
	quick.ApplySearch()
	wait("quick phrase", func() bool {
		quick.Poll()
		return !quick.binding.Browse.Loading && len(ql.Browse.Rows) == 1 && ql.Browse.Rows[0].ID == phrase
	})
	editFixtureSearch(quick.binding.Browse, "")
	ql.Browse.Search.Tags = []string{"work", "design"}
	quick.ApplySearch()
	wait("quick intersection", func() bool {
		quick.Poll()
		return !quick.binding.Browse.Loading && len(ql.Browse.Rows) == 1 && ql.Browse.Rows[0].ID == longID
	})
	ql.Browse.Search.Tags = nil
	editFixtureSearch(quick.binding.Browse, "no-such-content")
	quick.ApplySearch()
	editFixtureSearch(quick.binding.Browse, `"foo bar"`)
	quick.ApplySearch()
	wait("quick stale generation", func() bool {
		quick.Poll()
		return !quick.binding.Browse.Loading && len(ql.Browse.Rows) == 1 && ql.Browse.Rows[0].ID == phrase
	})
	checks = append(checks, "quick-panel phrase/intersection queries use real global search and discard obsolete generations")
	serial := quick.binding.Browse.Revision
	readsBeforeProbe := resultReads.Load()
	quick.binding.Browse.History.(*historyapp.Session).Schedule(time.Time{})
	quick.Poll()
	if quick.binding.Browse.ForegroundLoading || len(ql.Browse.Rows) != 1 || ql.Browse.Rows[0].ID != phrase {
		t.Fatal("quick-panel background reconciliation replaced existing search results")
	}
	wait("quick silent reconciliation", func() bool {
		quick.Poll()
		return !quick.binding.Browse.History.Deadline().IsZero() && !quick.binding.Browse.Loading
	})
	receipt["panel_probe_result_reads"] = resultReads.Load() - readsBeforeProbe
	if quick.binding.Browse.Revision != serial || resultReads.Load() != readsBeforeProbe {
		t.Fatal("unchanged quick-panel probe reloaded history")
	}
	checks = append(checks, "quick-panel revision probe preserves results without reloading unchanged history")
	// Fresh candidate pages, limit validation, expiry and Action commits use the same read surface.
	catalogueFirst, e := client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: "tag", Limit: 1})
	if e != nil || catalogueFirst.NextCursor == "" {
		t.Fatal("catalogue pagination", e)
	}
	if _, e = client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: "source", Cursor: catalogueFirst.NextCursor}); api.ReasonOf(e) != "conflict" {
		t.Fatal("catalogue cursor not scoped", e)
	}
	invalid := engineapi.HistorySearchQuery{TextTerms: make([]string, 17)}
	if _, e = client.SearchHistory(ctx, engineapi.HistorySearchRequest{Query: invalid}); api.ReasonOf(e) != "invalid_argument" {
		t.Fatal("term limit not enforced", e)
	}
	expiringID := submit("expires", "expiring-specific-needle", "text/plain")
	expiring, e := client.GetHistory(ctx, expiringID)
	if e != nil {
		t.Fatal(e)
	}
	expires := time.Now().Add(500 * time.Millisecond).UnixMilli()
	if _, e = client.UpdateHistory(ctx, expiringID, api.HistoryUpdate{Revision: expiring.Revision, ExpiresAtMs: &expires}); e != nil {
		t.Fatal(e)
	}
	wait("expiry search", func() bool {
		return len(search(engineapi.HistorySearchQuery{TextTerms: []string{"expiring-specific-needle"}}).Hits) == 0
	})
	actionSource := submit("action-source", "action-specific-needle", "text/plain")
	action, e := client.ExecuteAction(ctx, actionSource, "example.texttools/upper", api.ActionInput{RequestID: "search-action"})
	if e != nil {
		t.Fatal(e)
	}
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"action-specific-needle"}}, actionSource, action.Item.ID)
	checks = append(checks, "catalogue cursors/limits, immediate expiry visibility and Action indexing verified")
	// Inject a transaction failure through a private profile, never a user database.
	inspect, e := sql.Open("sqlite", "file:"+filepath.Join(home, "unic.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = inspect.Close() }()
	if _, e = inspect.Exec(`CREATE TRIGGER reject_search_fixture BEFORE INSERT ON history_search_docs WHEN new.body='rollback-specific-needle' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); e != nil {
		t.Fatal(e)
	}
	_, e = client.Submit(ctx, api.SubmitInput{RequestID: "rollback", Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte("rollback-specific-needle")}}}})
	if e == nil || strings.Contains(e.Error(), "rollback-specific-needle") {
		t.Fatal("failed commit was accepted or leaked content", e)
	}
	if _, e = inspect.Exec(`DROP TRIGGER reject_search_fixture`); e != nil {
		t.Fatal(e)
	}
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"rollback-specific-needle"}})
	checks = append(checks, "search-index insertion failure rolls back history and redacts private data")
	// Counts use a read connection while an ordinary production submission writes.
	batch := make([]engineapi.HistorySearchQuery, 32)
	for i := range batch {
		batch[i].TextTerms = []string{string(rune(0x4e00 + i))}
	}
	began := make(chan struct{})
	finished := make(chan error, 1)
	countStart := time.Now()
	go func() {
		close(began)
		_, err := client.CountHistorySearches(ctx, engineapi.HistorySearchCountsRequest{Queries: batch})
		finished <- err
	}()
	<-began
	time.Sleep(time.Millisecond)
	writeStart := time.Now()
	submit("during-count", "writer-specific-needle", "text/plain")
	writeDuration := time.Since(writeStart)
	if e = <-finished; e != nil {
		t.Fatal(e)
	}
	receipt["concurrent_count_ms"] = time.Since(countStart).Milliseconds()
	receipt["concurrent_write_ms"] = writeDuration.Milliseconds()
	if writeDuration > time.Second {
		t.Fatal("count blocked submission beyond the fixture budget")
	}
	checks = append(checks, "batch count and submission run concurrently; small-fixture write stays below one second")
	// A deliberate low derived-index budget preserves history and reports incompleteness.
	quotaHome := filepath.Join(private, "quota")
	if e = os.MkdirAll(filepath.Join(quotaHome, "inbox", "file-cache"), 0700); e != nil {
		t.Fatal(e)
	}
	quota, e := engine.New(ctx, engine.Options{DataDir: quotaHome, MigrationMode: true, History: engineapi.HistoryOptions{MaxBytes: 1024}})
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = quota.Close(context.Background()) }()
	quotaText := strings.Repeat("q", 128)
	if _, e = quota.ImportHistory(ctx, engineapi.HistoryImportRequest{Source: "quota", RecordID: "1", Content: engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: "text/plain", Size: 128, Reader: strings.NewReader(quotaText)}}}}); e != nil {
		t.Fatal(e)
	}
	if _, e = quota.SearchHistory(ctx, engineapi.HistorySearchRequest{Query: engineapi.HistorySearchQuery{TextTerms: []string{"q"}}}); api.ReasonOf(e) != "unavailable" {
		t.Fatal("incomplete index returned partial search", e)
	}
	quotaPage, e := quota.ListHistory(ctx, engineapi.ListHistoryRequest{})
	if e != nil || len(quotaPage.Items) != 1 {
		t.Fatal("index quota lost history", e)
	}
	if e = quota.Close(ctx); e != nil {
		t.Fatal(e)
	}
	checks = append(checks, "derived-index quota preserves history and rejects incomplete text search")

	it, e := client.GetHistory(ctx, longID)
	if e != nil {
		t.Fatal(e)
	}
	if e = client.DeleteHistory(ctx, longID, it.Revision); e != nil {
		t.Fatal(e)
	}
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"产品"}})
	stop()
	// Rebuild only missing derived state from persisted authoritative content.
	if _, e = inspect.Exec(`DELETE FROM history_search_docs WHERE item_seq=(SELECT seq FROM clip_items WHERE id=?)`, phrase); e != nil {
		t.Fatal(e)
	}
	if _, e = inspect.Exec(`DELETE FROM history_search_state WHERE item_seq=(SELECT seq FROM clip_items WHERE id=?)`, phrase); e != nil {
		t.Fatal(e)
	}
	start()
	wait("restart", func() bool { _, e := client.Status(ctx); return e == nil })
	requireIDs(engineapi.HistorySearchQuery{TextTerms: []string{"foo bar"}}, phrase)
	if _, e = client.SearchHistory(ctx, engineapi.HistorySearchRequest{Cursor: first.NextCursor}); api.ReasonOf(e) != "resource_expired" {
		t.Fatal("cursor survived instance change", e)
	}
	checks = append(checks, "deletion removes search hits; missing projection repairs on reopen; old-instance cursors expire")
	favoriteID := submit("favorite-record", "favorite acceptance marker", "text/plain")
	unmarkedID := submit("unmarked-record", "favorite acceptance unmarked", "text/plain")
	favoriteDesktop := fixtureDesktop(ctx, client)
	defer favoriteDesktop.Close()
	favoriteView := favoriteDesktop.d
	spin := func(label string, ready func() bool) {
		t.Helper()
		wait(label, func() bool { favoriteView.live.advance(favoriteView); return ready() })
	}
	spin("production history", func() bool { return favoriteView.live.Browse.Loaded && !favoriteView.live.Browse.Loading })
	favoriteView.history.Select(favoriteID)
	favoriteView.history.TogglePin()
	spin("favorite saved", func() bool {
		return !favoriteView.live.Busy && !favoriteView.live.Browse.Loading && favoriteView.live.Browse.Current() != nil && favoriteView.live.Browse.Current().Pinned
	})
	favoriteIndex := slices.IndexFunc(favoriteView.live.Browse.Rows, func(e browse.Entry) bool { return e.ID == favoriteID })
	unmarkedIndex := slices.IndexFunc(favoriteView.live.Browse.Rows, func(e browse.Entry) bool { return e.ID == unmarkedID })
	if unmarkedIndex < 0 || favoriteIndex <= unmarkedIndex {
		t.Fatal("favoriting changed chronological history order")
	}
	favorite, err := client.GetHistory(ctx, favoriteID)
	if err != nil || !slices.Contains(favorite.Tags, "favorite") {
		t.Fatal("favorite must persist as the reserved history tag", err)
	}
	favoriteView.history.SetTags(favoriteID, []string{"acceptance-visible"})
	spin("ordinary tag edit preserves favorite", func() bool {
		entry := favoriteView.live.Browse.Current()
		return !favoriteView.live.Busy && !favoriteView.live.Browse.Loading && entry != nil && entry.Pinned && slices.Contains(entry.Tags, "acceptance-visible")
	})
	if slices.Contains(favoriteView.live.Browse.Current().Tags, "favorite") || favoriteView.live.Browse.TagByID("favorite") != nil {
		t.Fatal("favorite appears as an ordinary desktop tag")
	}
	names, err := client.HistoryTags(ctx)
	if err != nil || slices.Contains(names, "favorite") || !slices.Contains(names, "acceptance-visible") {
		t.Fatal("reserved tag leaked into the history tag list", names, err)
	}
	choices, err := client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: "tag", Prefix: "favorite"})
	if err != nil || len(choices.Candidates) != 0 {
		t.Fatal("reserved tag leaked into search suggestions", choices, err)
	}
	requireIDs(engineapi.HistorySearchQuery{Tags: []string{"favorite"}}, favoriteID)
	favoriteCounts, err := client.CountHistorySearches(ctx, engineapi.HistorySearchCountsRequest{
		Queries: []engineapi.HistorySearchQuery{{Tags: []string{"favorite"}}},
	})
	if err != nil || !slices.Equal(favoriteCounts.Counts, []uint64{1}) {
		t.Fatal("global favorite count is incorrect", favoriteCounts, err)
	}
	editFixtureSearch(favoriteView.live.Browse, "#favorite acceptance")
	spin("explicit favorite token", func() bool {
		items := favoriteView.live.Browse.VisibleRows()
		return !favoriteView.live.Browse.Loading && len(items) == 1 && items[0].ID == favoriteID
	})
	// A pending exact token must not re-add the favorite filter when
	// previewing removal of the already selected suggestion.
	editFixtureSearch(favoriteView.live.Browse, "favorite acceptance #favorite")
	spin("favorite suggestion count", func() bool {
		presentation := favoriteView.history.SearchPresentation()
		return len(presentation.Suggestions) == 1 && presentation.Suggestions[0].Selected && presentation.Suggestions[0].Detail == fmt.Sprintf(favoriteView.tr("%d 项"), 2)
	})
	favoriteView.live.Browse.Search.Apply(favoriteView.live.Browse, 0)
	spin("favorite suggestion removal", func() bool {
		return !favoriteView.live.Browse.Loading && len(favoriteView.live.Browse.VisibleRows()) == 2
	})
	checks = append(checks, "removing a selected favorite suggestion matches the prospective count")
	favoriteDesktop.Close()
	stop()
	start()
	wait("favorite service restart", func() bool { _, e := client.Status(ctx); return e == nil })
	reopened := fixtureDesktop(ctx, client)
	defer reopened.Close()
	favoriteView = reopened.d
	favoriteView.live.Browse.Scope.Value = "pinned"
	favoriteView.live.Browse.Search.Query = "favorite acceptance"
	spin("favorite filter after restart", func() bool {
		items := favoriteView.live.Browse.VisibleRows()
		return favoriteView.live.Browse.Loaded && !favoriteView.live.Browse.Loading && len(items) == 1 && items[0].ID == favoriteID && items[0].Pinned
	})
	favoriteView.history.Select(favoriteID)
	favoriteView.history.TogglePin()
	spin("removed favorite disappears from scope", func() bool {
		return !favoriteView.live.Busy && !favoriteView.live.Browse.Loading && len(favoriteView.live.Browse.VisibleRows()) == 0 && favoriteView.live.Browse.Current() == nil
	})
	favorite, err = client.GetHistory(ctx, favoriteID)
	if err != nil || slices.Contains(favorite.Tags, "favorite") || !slices.Contains(favorite.Tags, "acceptance-visible") {
		t.Fatal("removing a favorite changed ordinary tag membership", err)
	}
	requireIDs(engineapi.HistorySearchQuery{Tags: []string{"favorite"}})
	favoriteQuick := fixtureLiveQuick(ctx, client, "light")
	defer favoriteQuick.binding.Events.Close()
	editFixtureSearch(favoriteQuick.binding.Browse, "favorite acceptance marker")
	b := favoriteQuick.binding.Browse
	wait("quick panel record", func() bool {
		favoriteQuick.Poll()
		i := favoriteQuick.ActiveIndex()
		return i >= 0 && b.Rows[i].ID == favoriteID
	})
	editor := ui.NewTester(favoriteQuick.Draw, 380, 366)
	defer editor.Close()
	editor.Key(panelCommandKey(), ui.KeyK)
	width, height := favoriteQuick.SatelliteSize()
	menu := ui.NewTester(favoriteQuick.DrawSatellite, float32(width), float32(height))
	defer menu.Close()
	if err := menu.Click(b.Tr("收藏")); err != nil {
		t.Fatalf("quick panel favorite action is unavailable: %v", err)
	}
	wait("quick panel favorite", func() bool {
		favoriteQuick.Poll()
		i := favoriteQuick.ActiveIndex()
		return i >= 0 && b.Rows[i].ID == favoriteID && b.Rows[i].Pinned
	})
	requireIDs(engineapi.HistorySearchQuery{Tags: []string{"favorite"}}, favoriteID)
	checks = append(checks, "history and Quick Panel favorites use a hidden history tag, survive restart, combine with text filters, and preserve order and user tags")

	// Keep the search buffer and selection unchanged while the service replaces
	// a tag. A cached list must forget the old tag and show the replacement.
	editFixtureSearch(favoriteQuick.binding.Browse, "#acceptance-")
	hasSuggestion := func(tag string) bool {
		return slices.ContainsFunc(favoriteQuick.Suggestions(), func(f browse.Candidate) bool {
			return f.Dimension == "tag" && f.Value == tag
		})
	}
	wait("original Quick Panel suggestion", func() bool {
		favoriteQuick.Poll()
		return hasSuggestion("acceptance-visible")
	})
	favorite, err = client.GetHistory(ctx, favoriteID)
	if err != nil {
		t.Fatal(err)
	}
	tags := []string{"favorite", "acceptance-replacement"}
	if _, err = client.UpdateHistory(ctx, favoriteID, api.HistoryUpdate{Revision: favorite.Revision, Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	wait("updated Quick Panel suggestions for the same query", func() bool {
		favoriteQuick.Poll()
		return hasSuggestion("acceptance-replacement") && !hasSuggestion("acceptance-visible")
	})
	checks = append(checks, "Quick Panel suggestions reflect a replaced service tag with the same search buffer and selection")

	stop()
	for _, secret := range []string{"rollback-specific-needle", "hidden-script-secret", "writer-specific-needle", "alpha.txt"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("search content leaked into service logs")
		}
	}
	checks = append(checks, "service logs omit query/body/file-name sentinels")
	var dbBytes int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, e := os.Stat(filepath.Join(home, "unic.db") + suffix); e == nil {
			dbBytes += st.Size()
		}
	}
	receipt["database_and_wal_bytes"] = dbBytes
	succeeded = true
	// Keep stdout/log content private. Only the receipt survives the test.
}
