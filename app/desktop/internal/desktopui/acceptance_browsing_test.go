package desktopui

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type browsingTransport func(*http.Request) (*http.Response, error)

func (f browsingTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Gate the production SSE response to reproduce a missed notification while
// the connection itself remains alive. No replacement service is involved.
type browsingEvents struct {
	reader   *bufio.Reader
	closer   io.Closer
	suppress *atomic.Bool
	dropped  *atomic.Int64
	pending  []byte
}

func (b *browsingEvents) Close() error { return b.closer.Close() }
func (b *browsingEvents) Read(p []byte) (int, error) {
	for len(b.pending) == 0 {
		line, e := b.reader.ReadString('\n')
		if e != nil {
			return 0, e
		}
		if strings.HasPrefix(line, "data: ") && b.suppress.Load() {
			b.dropped.Add(1)
			continue
		}
		b.pending = []byte(line)
	}
	n := copy(p, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

// Failure inventory is recorded before implementation in the execution plan.
// Exercise real unicd and the production Desktop binding, without native UI.
func scenarioIncrementalBrowsing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	root, e := filepath.Abs("../../../..")
	if e != nil {
		t.Fatal(e)
	}
	private, e := os.MkdirTemp("/tmp", "unic-browsing-")
	if e != nil {
		t.Fatal(e)
	}
	private, e = filepath.EvalSymlinks(private)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := os.RemoveAll(private); e != nil {
			t.Error(e)
		}
	})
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
	receipt := map[string]any{"source_sha256": sources, "native_ui": false, "renderer": true}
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
	if e = os.WriteFile(filepath.Join(home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n"), 0600); e != nil {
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
	// A panic in a nested panel test unwinds the testing cleanups before
	// it reaches this function's stack. Stop the active generation first.
	t.Cleanup(stop)
	start()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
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

	ids := []string{}
	for n := range 618 {
		out, err := client.Submit(ctx, api.SubmitInput{RequestID: fmt.Sprintf("browse-%d", n), Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte(fmt.Sprintf("browsing row %03d", n))}}}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, string(out.HistoryID))
	}
	var suppress atomic.Bool
	var dropped atomic.Int64
	var mu sync.Mutex
	var timeline []map[string]any
	started := time.Now()
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			timeline = append(timeline, map[string]any{"ms": time.Since(started).Milliseconds(), "method": r.Method, "path": r.URL.Path})
			mu.Unlock()
			response, err := next.RoundTrip(r)
			if err == nil && r.URL.Path == "/v1/events" {
				response.Body = &browsingEvents{reader: bufio.NewReader(response.Body), closer: response.Body, suppress: &suppress, dropped: &dropped}
			}
			return response, err
		})
	})
	defer func() { mu.Lock(); receipt["request_timeline"] = slices.Clone(timeline); mu.Unlock() }()
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	spin := func(label string, ready func() bool) {
		t.Helper()
		wait(label, func() bool { d.applyLive(); return ready() })
	}
	spin("initial page", func() bool { return d.live.Browse.Loaded && !d.live.Browse.Loading && len(d.live.Browse.Rows) == 50 })
	tt := ui.NewTester(func() { d.view() }, 1100, 720)
	tt.Frame()
	for n := range 2 {
		text := fmt.Sprintf("top row %d", n)
		out, err := client.Submit(ctx, api.SubmitInput{RequestID: fmt.Sprintf("top-%d", n), Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte(text)}}}})
		if err != nil {
			t.Fatal(err)
		}
		id := string(out.HistoryID)
		ids = append(ids, id)
		spin("follow new first row and detail", func() bool {
			tt.Frame()
			first := d.live.Browse.Viewport().First
			return !d.live.Browse.Loading && first == 0 && d.live.Browse.Rows[0].ID == id && d.live.Browse.Selected == id &&
				d.live.Browse.Viewport().Single && d.live.Browse.Current().Text == text
		})
	}
	proof.Capture(t, tt)
	checks = append(checks, "two consecutive insertions keep the first row selected and update its detail")
	selected := d.live.Browse.Rows[20].ID
	d.history.Select(selected)
	d.history.OpenDetails()
	spin("selected detail", func() bool { return d.live.Browse.Current() != nil && d.live.Browse.Current().Text != "" })
	selectedText := d.live.Browse.Current().Text
	serial := d.live.Browse.Revision
	searches := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, r := range timeline {
			if r["path"] == "/v1/history/search" {
				n++
			}
		}
		return n
	}
	idleSearches := searches()
	idle := time.Now().Add(11500 * time.Millisecond)
	for time.Now().Before(idle) {
		d.applyLive()
		time.Sleep(20 * time.Millisecond)
	}
	if d.live.Browse.Revision != serial || searches() != idleSearches {
		t.Fatal("unchanged idle history reloaded on the five-second schedule")
	}
	checks = append(checks, "unchanged idle list: no search reapplication across 11.5 seconds")
	// Exercise the real list renderer and its scroll-triggered pager.
	tt.Frame()
	proof.Capture(t, tt)
	list, ok := tt.AccessByRole(ui.RoleList, "历史条目")
	if !ok {
		t.Fatal("history list missing")
	}
	box := list.Bounds
	tt.Scroll(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}, 0, 100000)
	tt.Frame()
	spin("automatic page", func() bool { tt.Frame(); return !d.live.Browse.Loading && len(d.live.Browse.Rows) > 50 })
	if _, ok := tt.AccessByRole(ui.RoleButton, "加载更早的历史"); ok {
		t.Fatal("manual pager remains")
	}
	checks = append(checks, "software renderer scroll requests the next page without a manual button")
	seen := map[string]bool{}
	for _, v := range d.live.Browse.Rows {
		seen[v.ID] = true
	}
	for attempts := 0; len(seen) < 621 && attempts < 20; attempts++ {
		serial := d.live.Browse.Revision
		for n := 0; n < 20; n++ {
			d.live.Browse.Browse(history.Older)
		}
		spin("coalesced page", func() bool { return !d.live.Browse.Loading && d.live.Browse.Revision > serial })
		window := map[string]bool{}
		for _, v := range d.live.Browse.Rows {
			if window[v.ID] {
				t.Fatal("duplicate history", v.ID)
			}
			window[v.ID] = true
			seen[v.ID] = true
		}
		if len(d.live.Browse.Rows) > 500 || len(d.live.Browse.Items) > 501 {
			t.Fatal("unbounded history window", len(d.live.Browse.Rows), len(d.live.Browse.Items))
		}
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatal("missing history", id)
		}
	}
	tt.Frame()
	_, detailShown := tt.AccessByRole(ui.RoleRegion, "历史详情")
	if d.live.Browse.Selected != selected || d.live.Browse.Current() == nil || d.live.Browse.Current().Text != selectedText || !detailShown {
		t.Fatal("paging lost selected detail")
	}
	checks = append(checks, "621 fixture records traversed exactly once per window; at most 500 rows plus one selected detail")
	d.live.Browse.Browse(history.Newer)
	spin("newer window", func() bool { return !d.live.Browse.Loading })
	if d.live.Browse.Current() == nil || d.live.Browse.Current().Text != selectedText {
		t.Fatal("backward paging lost selected detail")
	}
	checks = append(checks, "newer browsing reloads evicted rows while retaining selection")
	// Reconciliation must retain a surviving middle row after insertion.
	scrollID := d.live.Browse.Rows[200].ID
	d.history.ScrollTo(scrollID)
	first := 0
	spin("scroll to middle of history", func() bool {
		tt.Frame()
		first = d.live.Browse.Viewport().First
		title, _ := d.history.RowText(d.live.Browse.Rows[200])
		row, found := tt.AccessByRole(ui.RoleListItem, title)
		return first > 0 && first <= 200 && found && !row.Offscreen && row.Bounds.H > 0 && d.live.Browse.Rows[200].ID == scrollID
	})
	anchor := d.live.Browse.Rows[first].ID
	for n := range 60 {
		_, e := client.Submit(ctx, api.SubmitInput{RequestID: fmt.Sprintf("browse-new-%d", n), Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte(fmt.Sprintf("new browsing row %d", n))}}}})
		if e != nil {
			t.Fatal(e)
		}
	}
	serial = d.live.Browse.Revision
	spin("insert reconciliation", func() bool {
		tt.Frame()
		return !d.live.Browse.Loading && d.live.Browse.Revision > serial
	})
	spin("restore keyed scroll anchor", func() bool {
		tt.Frame()
		now := d.live.Browse.Viewport().First
		return now >= 0 && now < len(d.live.Browse.Rows) && d.live.Browse.Rows[now].ID == anchor
	})
	checks = append(checks, "sixty new history entries preserve the visible keyed scroll anchor")

	// Drop a real history notification and advance only the recovery deadline.
	suppress.Store(true)
	lost := d.live.Browse.Rows[100].ID
	lostItem, e := client.GetHistory(ctx, lost)
	if e != nil {
		t.Fatal(e)
	}
	serial = d.live.Browse.Revision
	beforeDropped := dropped.Load()
	if e = client.DeleteHistory(ctx, lost, lostItem.Revision); e != nil {
		t.Fatal(e)
	}
	wait("suppressed history event", func() bool { return dropped.Load() > beforeDropped })
	if d.live.Browse.Revision != serial {
		t.Fatal("missed-event test refreshed before recovery")
	}
	d.live.Browse.History.(*historyapp.Session).Schedule(time.Time{})
	spin("missed-event revision recovery", func() bool {
		_, ok := d.live.Browse.Items[lost]
		return !ok && !d.live.Browse.Loading && d.live.Browse.Revision > serial
	})
	if d.live.Browse.Selected != selected || d.live.Browse.Current() == nil || d.live.Browse.Current().Text != selectedText {
		t.Fatal("recovery lost selection")
	}
	suppress.Store(false)
	checks = append(checks, "dropped SSE notification recovers through the bounded revision probe and preserves selection")
	item, err := client.GetHistory(ctx, selected)
	if err != nil {
		t.Fatal(err)
	}
	if err = client.DeleteHistory(ctx, selected, item.Revision); err != nil {
		t.Fatal(err)
	}
	spin("selected deletion", func() bool { _, ok := d.live.Browse.Items[selected]; return !ok && !d.live.Browse.Loading })
	if d.live.Browse.Selected == selected || d.history.OwnsKeys() {
		t.Fatal("deleted selection remains active")
	}
	checks = append(checks, "history event removes deleted selection explicitly")
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	tt.Type("row 179")
	d.applyLive()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("row 001")
	if d.live.Browse.Search.Query != "row 001" {
		t.Fatalf("search input did not change query: %q", d.live.Browse.Search.Query)
	}
	spin("query cancellation", func() bool {
		return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 && strings.Contains(d.live.Browse.Rows[0].Preview, "row 001")
	})
	checks = append(checks, "query generation cancels obsolete searches")
	selected = d.live.Browse.Selected
	stop()
	start()
	spin("service restart", func() bool {
		return d.live.Browse.Connected && !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 && d.live.Browse.Selected == selected
	})
	// Force a post-disconnect recovery, including cursor instance renewal.
	serial = d.live.Browse.Revision
	fixtureSession(d.live).Changes.Notify(refresh.Recovery)
	spin("reconnect reconciliation", func() bool { return !d.live.Browse.Loading && d.live.Browse.Revision > serial })
	if d.live.Browse.Search.Query != "row 001" || len(d.live.Browse.Rows) != 1 || d.live.Browse.Selected != selected {
		t.Fatal("restart lost query or selection")
	}
	checks = append(checks, "real service restart and reconnect retain the query and selected result")
	d.live.Events.Close()
	if !t.Run("quick-panel-busy-content", func(t *testing.T) {
		checkQuickPanelBusyContent(ctx, t, client, private, selected, receipt)
	}) {
		return
	}
	checks = append(checks, "Quick Panel recovers a rejected preview without striking the row, reopening or pasting")
	succeeded = true
}

func checkQuickPanelBusyContent(ctx context.Context, t *testing.T, client *api.Client, dir, selected string, receipt map[string]any) {
	// Keep all four service readers busy with real, unconsumed responses.
	const size = 16 << 20
	path := filepath.Join(dir, "reader.bin")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	item, err := client.Submit(ctx, api.SubmitInput{RequestID: "reader", Snapshot: clip.Snapshot{
		Files: []clip.File{{Name: filepath.Base(path), Path: path, Size: size}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("short-burst", func(t *testing.T) {
		checkPanelPreviewRecovery(ctx, t, client, string(item.HistoryID), selected, receipt, false)
	})
	t.Run("sustained", func(t *testing.T) {
		checkPanelPreviewRecovery(ctx, t, client, string(item.HistoryID), selected, receipt, true)
	})
}

func checkPanelPreviewRecovery(ctx context.Context, t *testing.T, client *api.Client, fileID, selected string, receipt map[string]any, sustained bool) {
	var streams []api.HistoryContent
	release := sync.OnceFunc(func() {
		for _, stream := range streams {
			_ = stream.Close()
		}
	})
	defer release()
	for range 4 {
		stream, err := client.HistoryContent(ctx, fileID, 0)
		if err != nil {
			t.Fatal(err)
		}
		streams = append(streams, stream)
	}

	panelClient := api.NewClient(client.Path)
	var rejected, opened atomic.Int32
	panelClient.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			resp, err := next.RoundTrip(r)
			if err == nil && strings.HasSuffix(r.URL.Path, "/content") {
				switch resp.StatusCode {
				case http.StatusTooManyRequests:
					rejected.Add(1)
					if !sustained {
						release()
					}
				case http.StatusOK:
					opened.Add(1)
				}
			}
			return resp, err
		})
	})
	p := fixtureLiveQuick(ctx, panelClient, "dark")
	query := `"row 001"`
	if sustained {
		query = `"row 00"`
	}
	editFixtureSearch(p.binding.Browse, query)
	l := p.binding
	defer l.Events.Close()
	view := ui.NewTesterWith(p.Draw, 380, 366, ui.TesterOptions{Dark: true})
	proof.Capture(t, view)
	if sustained {
		waitLiveService(ctx, t, "neighbor reads paused", func() bool {
			view.Advance(20 * time.Millisecond)
			return len(l.Browse.Rows) == 10 && rejected.Load() > 0 && l.Browse.Details.Pending() == 0
		})
		// At most four jobs with one initial attempt and three retries each.
		receipt["quick_panel_busy_rejections"] = rejected.Load()
		if rejected.Load() > 16 || opened.Load() != 0 || slices.ContainsFunc(l.Browse.Rows, func(row browse.Entry) bool { return row.ContentLost }) {
			t.Fatalf("unexpected paused state (429=%d, 200=%d)", rejected.Load(), opened.Load())
		}
		release()
		view.Key(0, ui.KeyDown)
		waitLiveService(ctx, t, "selection resumes paused previews", func() bool {
			view.Advance(20 * time.Millisecond)
			return p.ActiveIndex() == 1 && len(l.Browse.Rows) == 10 && !slices.ContainsFunc(l.Browse.Rows, func(row browse.Entry) bool {
				return row.ContentLost || l.Browse.Details.(*historyapp.Details).Content[row.ID].Text == ""
			})
		})
		return
	}
	waitLiveService(ctx, t, "Quick Panel preview after reader contention", func() bool {
		view.Advance(20 * time.Millisecond)
		if len(l.Browse.Rows) != 1 || l.Browse.Rows[0].ID != selected {
			return false
		}
		if l.Browse.Rows[0].ContentLost {
			t.Fatalf("temporary contention marked a readable row lost (429=%d, 200=%d)", rejected.Load(), opened.Load())
		}
		return l.Browse.Details.(*historyapp.Details).Content[selected].Text == "browsing row 001" && l.Browse.Details.Pending() == 0
	})
	receipt["quick_panel_preview"] = map[string]int32{"rejected": rejected.Load(), "opened": opened.Load()}
	if rejected.Load() == 0 || rejected.Load() > 3 || opened.Load() != 1 {
		t.Fatalf("unexpected preview reads (429=%d, 200=%d)", rejected.Load(), opened.Load())
	}

	// Deliver the same recovery indication as a reconnected event stream.
	// A new result revision must preserve this panel's query and cursor.
	revision := l.Browse.Revision
	p.session.Changes.Notify(refresh.Recovery)
	p.session.Observer.Wake()
	waitLiveService(ctx, t, "Quick Panel reconnect", func() bool {
		view.Advance(20 * time.Millisecond)
		return l.Browse.Revision > revision && !l.Browse.Loading && l.Browse.Details.Pending() == 0 && p.displayedPreview() == selected
	})
	view.Frame()
	if len(l.Browse.Rows) != 1 || l.Browse.Rows[0].ID != selected || p.ActiveIndex() != 0 || l.Browse.History.ActiveID() != selected || l.Browse.Search.Buffer != query ||
		l.Browse.Rows[0].ContentLost || opened.Load() != 1 || l.Browse.Details.(*historyapp.Details).Content[selected].Text != "browsing row 001" {
		t.Fatalf("panel recovery lost the query, cursor or cached preview (rows=%d, reads=%d)", len(l.Browse.Rows), opened.Load())
	}
	receipt["quick_panel_recovery_content_reads"] = opened.Load()
}
