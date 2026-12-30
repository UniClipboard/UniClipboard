package desktopui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// A real service, production bindings and the renderer exercise scheduling.
// Advancing the renderer's clock catches future After requests that the native
// automation idle endpoint intentionally does not consider pending yet.
func scenarioEventWakeup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	private, err := os.MkdirTemp("/tmp", "unic-wake-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.RemoveAll(private); err != nil {
			t.Error(err)
		}
	}()
	exe := filepath.Join(private, "unicd")
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "./app/service/cmd/unicd")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)
	receipt := map[string]any{"passed": false, "unicd_sha256": hex.EncodeToString(sum[:]), "native_ui": false, "renderer": true}
	checks := []string{}
	defer func() {
		receipt["passed"] = !t.Failed()
		receipt["checks"] = checks
		data, err := json.MarshalIndent(receipt, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"), data, 0600); err != nil {
			t.Error(err)
		}
	}()
	home := filepath.Join(private, "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	proc := exec.CommandContext(ctx, exe)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "UNIC_") {
			proc.Env = append(proc.Env, value)
		}
	}
	proc.Env = append(proc.Env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Process.Kill(); _ = proc.Wait() }()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	wait := func(label string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if ready() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	wait("service", func() bool { _, err := client.Status(ctx); return err == nil })
	submit := func(text string) {
		t.Helper()
		_, err := client.Submit(ctx, api.SubmitInput{RequestID: text, Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte(text)}}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	submit("wake initial text")
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	frames := 0
	view := ui.NewTester(func() { frames++; desktop.View() }, 1100, 720)
	defer view.Close()
	wait("initial async completion", func() bool {
		view.Advance(20 * time.Millisecond)
		return desktop.d.live.Browse.Loaded && !desktop.d.live.Browse.Loading && desktop.d.live.Browse.Details.Pending() == 0 && desktop.d.live.Browse.Current() != nil && desktop.d.live.Browse.Current().Text == "wake initial text"
	})
	// Let all initial query/count/catalogue completions and component motion end.
	for n := 0; n < 30; n++ {
		time.Sleep(10 * time.Millisecond)
		view.Advance(100 * time.Millisecond)
	}
	before := frames
	view.Advance(2 * time.Second)
	if frames != before {
		t.Fatalf("idle renderer rebuilt %d times without changes", frames-before)
	}
	checks = append(checks, "two seconds of future UI time produce no idle heartbeat frames")
	const eventText = "wake asynchronous event"
	submit(eventText)
	// The row is rendered from the history response before its detail is read.
	var row ui.AccessInfo
	wait("service event shows a new history row", func() bool {
		view.Advance(20 * time.Millisecond)
		var visible bool
		row, visible = view.AccessByRole(ui.RoleListItem, eventText)
		return visible
	})
	checks = append(checks, "new service history appears without user input or manual polling")
	view.ClickAt(row.Bounds.Center())
	wait("selected history detail completion wakes the renderer", func() bool {
		view.Advance(20 * time.Millisecond)
		current := desktop.d.live.Browse.Current()
		return current != nil && current.Text == eventText
	})
	checks = append(checks, "the new row's full content appears after selection without manual polling")
	checkSearchReplacement(ctx, t, home, eventText, wait, receipt)
	checks = append(checks, "a cancelled search releases its slot and only the new selection renders without more input or duplicate reads")
	checkFirstPageBarrier(ctx, t, home, "main", wait, receipt)
	checkFirstPageBarrier(ctx, t, home, "panel", wait, receipt)
	checks = append(checks, "a failed device lookup shows a retry action in the main window and preserves the panel page; automatic retry recovers after manual retry fails")

	quick := fixtureLiveQuick(ctx, client, "system")
	defer quick.binding.Events.Close()
	quickFrames := 0
	panel := ui.NewTester(func() { quickFrames++; quick.Draw() }, 380, 366)
	defer panel.Close()
	wait("quick-panel initial results", func() bool {
		panel.Advance(20 * time.Millisecond)
		return quick.binding.Browse.Loaded && !quick.binding.Browse.Loading && quick.binding.Browse.Details.Pending() == 0
	})
	for n := 0; n < 30; n++ {
		time.Sleep(10 * time.Millisecond)
		panel.Advance(100 * time.Millisecond)
	}
	panel.SetFocused(false)
	panel.Advance(time.Second)
	before = quickFrames
	panel.Advance(2 * time.Second)
	if quickFrames != before {
		t.Fatalf("idle quick panel rebuilt %d times", quickFrames-before)
	}
	submit("wake quick-panel event")
	wait("quick-panel event delivery", func() bool {
		panel.Advance(20 * time.Millisecond)
		for _, v := range quick.binding.Browse.Rows {
			if v.Text == "wake quick-panel event" || v.Text == "" && v.Preview == "wake quick-panel event" {
				return true
			}
		}
		return false
	})
	checks = append(checks, "quick panel settles and wakes for service events independently of its preview satellite")

	// Deadline-based recovery must wake a stopped renderer without After.
	live := desktop.d.live
	serial := live.Browse.Revision
	live.Browse.History.(*historyapp.Session).Schedule(time.Now().Add(50 * time.Millisecond))
	live.Schedule()
	wait("recovery deadline", func() bool {
		view.Advance(20 * time.Millisecond)
		return !live.Browse.Loading && live.Browse.History.Deadline().After(time.Now().Add(time.Second))
	})
	checks = append(checks, "independent recovery deadline runs while no heartbeat frames are scheduled")
	checkEventRouting(ctx, t, home, client, wait, receipt)
	checks = append(checks, "a new record leaves settings and device lookups idle, and changing color leaves history idle")
	receipt["frames"] = frames
	receipt["quick_panel_frames"] = quickFrames
	receipt["recovery_serial_before"] = serial
	receipt["recovery_serial_after"] = live.Browse.Revision
	checks = append(checks, fmt.Sprintf("real service and both production bindings completed; frames=%d quick_frames=%d", frames, quickFrames))
}

// Observe the user action separately from timer-driven page reads.
type firstPageRetryProbe struct {
	history.Session
	reloads int
}

func (p *firstPageRetryProbe) Reload() {
	p.reloads++
	p.Session.Reload()
}

// Hold only the final ancillary request. The service has already returned
// the real search response. The two bindings have different publication rules.
func checkFirstPageBarrier(ctx context.Context, t *testing.T, home, role string, wait func(string, func() bool), receipt map[string]any) {
	t.Helper()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	var searches, lookups, unused atomic.Int64
	finalRead := "/v1/candidates"
	if role == "panel" {
		finalRead = "/v1/history/tags"
	}
	release, retry := make(chan struct{}), make(chan struct{})
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/history/search":
				searches.Add(1)
			case finalRead:
				gate := release
				switch lookups.Add(1) {
				case 1:
				case 2:
					gate = retry
				default:
					return next.RoundTrip(r)
				}
				select {
				case <-gate:
					return nil, errors.New("fixture final metadata lookup failure")
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			if role == "panel" {
				switch r.URL.Path {
				case "/v1/actions", "/v1/plugins", "/v1/sync-backends", "/v1/candidates":
					unused.Add(1)
				}
			}
			return next.RoundTrip(r)
		})
	})
	var d *opening.Binding
	var draw func()
	if role == "main" {
		desktop := fixtureDesktop(ctx, client)
		defer desktop.Close()
		d, draw = desktop.d.live.Binding, desktop.View
	} else {
		panel := fixtureLiveQuick(ctx, client, "system")
		defer panel.binding.Events.Close()
		d, draw = panel.binding, func() { panel.Draw() }
	}
	view := ui.NewTester(draw, 1100, 720)
	defer view.Close()
	wait(role+" held metadata lookup", func() bool {
		view.Advance(20 * time.Millisecond)
		return lookups.Load() != 0 && (role == "main" || len(d.Browse.Rows) == 2)
	})
	dir := filepath.Dir(os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"))
	if role == "main" {
		wait("delayed first page", func() bool {
			view.Advance(20 * time.Millisecond)
			return d.Browse.ShowForegroundLoading()
		})
		proof.SavePNG(t, filepath.Join(dir, "history-loading.png"), view.Image())
		if view.HasText("还没有剪贴板历史") || view.HasText("复制示例试试") {
			t.Fatal("pending first page displayed empty history")
		}
	}
	before := len(d.Browse.Rows)
	close(release)
	wait(role+" metadata failure delivery", func() bool {
		view.Advance(20 * time.Millisecond)
		return !d.Browse.History.Busy() && !d.Browse.Loading
	})
	receipt[role+"_metadata_failure"] = map[string]any{"rows_before": before, "rows_after": len(d.Browse.Rows), "read_error": d.Browse.Problem != "", "searches": searches.Load(), "failed_read": finalRead, "metadata_reads": lookups.Load(), "unused_reads": unused.Load()}
	if unused.Load() != 0 || lookups.Load() != 1 || searches.Load() != 1 || before != len(d.Browse.Rows) ||
		(role == "main" && (before != 0 || d.Browse.Problem == "")) ||
		(role == "panel" && (before != 2 || d.Browse.Problem != "")) {
		t.Fatalf("%s changed first-page delivery around the metadata lookup failure", role)
	}
	if role == "main" {
		automatic := d.Browse.History.Deadline()
		failure := view.Image()
		if !view.HasText("无法加载历史记录") || view.HasText("还没有剪贴板历史") || view.HasText("复制示例试试") {
			t.Fatal("first-page failure must show a load error instead of empty history")
		}
		view.Resize(600, 480)
		view.SetDark(true)
		view.SetScale(2)
		view.Frame()
		narrow := view.Image()
		button, ok := view.AccessByRole(ui.RoleButton, "重试")
		if !ok || button.Offscreen {
			t.Fatal("retry is not reachable at the narrow width")
		}
		probe := &firstPageRetryProbe{Session: d.Browse.History}
		d.Browse.History = probe
		view.ClickAt(button.Bounds.Center())
		if probe.reloads != 1 {
			t.Fatalf("Retry click called Reload %d times, want one", probe.reloads)
		}
		// Drain the click's posted work without advancing the retry timer.
		view.Frame()
		if !d.Browse.History.Busy() || !time.Now().Before(automatic) {
			t.Fatal("Retry did not start a read before the automatic retry deadline")
		}
		proof.SavePNG(t, filepath.Join(dir, "history-failure.png"), failure)
		proof.SavePNG(t, filepath.Join(dir, "history-failure-narrow.png"), narrow)
		wait("retry reaches the held lookup", func() bool {
			view.Advance(20 * time.Millisecond)
			return lookups.Load() == 2 && d.Browse.ShowForegroundLoading()
		})
		proof.SavePNG(t, filepath.Join(dir, "history-retrying.png"), view.Image())
		held, ok := view.AccessByRole(ui.RoleButton, "重试")
		if !ok || held.Bounds != button.Bounds || !view.HasText("无法加载历史记录") {
			t.Fatal("retry moved the action or removed the error while reading")
		}
		close(retry)
		wait("automatic retry restores the real first page", func() bool {
			view.Advance(20 * time.Millisecond)
			return d.Browse.Loaded && len(d.Browse.Rows) == 2 && !view.HasText("无法加载历史记录")
		})
		if probe.reloads != 1 || searches.Load() != 3 || lookups.Load() != 3 {
			t.Fatal("expected one manual retry and one automatic retry")
		}
		proof.SavePNG(t, filepath.Join(dir, "history-recovered.png"), view.Image())
		receipt["main_manual_reloads"] = probe.reloads
		receipt["main_retry_rows"] = len(d.Browse.Rows)
	}
}

// Hold a real response across cancellation. A second read must wait for release,
// wake the idle view on its own and replace the original page exactly once.
func checkSearchReplacement(ctx context.Context, t *testing.T, home, want string, wait func(string, func() bool), receipt map[string]any) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	var reads, probes, status, candidates, counts, content atomic.Int64
	held, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/status":
				status.Add(1)
			case "/v1/history":
				probes.Add(1)
			case "/v1/history/search/candidates":
				candidates.Add(1)
			case "/v1/history/search/counts":
				counts.Add(1)
			default:
				if strings.HasSuffix(r.URL.Path, "/content") {
					content.Add(1)
				}
			}
			if r.URL.Path != "/v1/history/search" || reads.Add(1) != 2 {
				return next.RoundTrip(r)
			}
			res, err := next.RoundTrip(r)
			if err != nil {
				return nil, err
			}
			close(held)
			select {
			case <-r.Context().Done():
				if !errors.Is(r.Context().Err(), context.Canceled) {
					t.Error("search timed out instead of cancelling on edit")
				}
				close(cancelled)
			case <-ctx.Done():
			}
			select {
			case <-release:
			case <-ctx.Done():
			}
			return res, nil
		})
	})
	started := time.Now()
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	view := ui.NewTester(desktop.View, 1100, 720)
	defer view.Close()
	defer func() {
		receipt["replacement_result_reads"] = reads.Load()
		receipt["replacement_revision_probes"] = probes.Load()
		receipt["replacement_status_probes"] = status.Load()
		receipt["replacement_candidate_reads"] = candidates.Load()
		receipt["replacement_count_reads"] = counts.Load()
		receipt["replacement_content_reads"] = content.Load()
	}()
	d := desktop.d
	wait("cold history rows", func() bool {
		view.Advance(20 * time.Millisecond)
		return len(d.live.Browse.Rows) == 2 && !d.live.Browse.Loading
	})
	receipt["cold_open_observed_ms"] = time.Since(started).Milliseconds()
	if reads.Load() != 1 || d.live.Browse.Selected != d.live.Browse.Rows[0].ID {
		t.Fatalf("expected one search and the first row selected on open, got %d searches", reads.Load())
	}
	serial := d.live.Browse.Revision
	if err := view.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	view.Type("initial")
	await := func(label string, signal <-chan struct{}) {
		wait(label, func() bool {
			view.Advance(20 * time.Millisecond)
			select {
			case <-signal:
				return true
			default:
				return false
			}
		})
	}
	await("held history search", held)
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("asynchronous")
	await("superseded history search", cancelled)
	if reads.Load() != 2 || d.live.Browse.Revision != serial {
		t.Fatal("replacement overlapped the held request or accepted obsolete history")
	}
	released := time.Now()
	close(release)
	wait("replacement displayed without further input", func() bool {
		view.Advance(20 * time.Millisecond)
		_, visible := view.AccessByRole(ui.RoleListItem, want)
		return visible && !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 && d.live.Browse.Selected == d.live.Browse.Rows[0].ID
	})
	receipt["replacement_after_release_ms"] = time.Since(released).Milliseconds()
	view.Resize(900, 600)
	view.Resize(1100, 720)
	view.Advance(2 * time.Second)
	if d.live.Browse.Revision != serial+1 || reads.Load() != 3 || d.live.Browse.Loading {
		t.Fatalf("expected one accepted replacement, got %d pages and %d total reads", d.live.Browse.Revision-serial, reads.Load())
	}
}

// Use a client reserved for the main binding so setup and independent panel
// traffic cannot satisfy (or hide) an observed request.
func checkEventRouting(ctx context.Context, t *testing.T, home string, writer *api.Client, wait func(string, func() bool), receipt map[string]any) {
	t.Helper()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	var metadata, probes, searches, tags atomic.Int64
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/config", "/v1/actions", "/v1/plugins", "/v1/sync-backends", "/v1/candidates":
				metadata.Add(1)
			case "/v1/history":
				probes.Add(1)
			case "/v1/history/search":
				searches.Add(1)
			case "/v1/history/tags":
				tags.Add(1)
			}
			return next.RoundTrip(r)
		})
	})
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	view := ui.NewTester(desktop.View, 1100, 720)
	defer view.Close()
	wait("routing fixture ready", func() bool {
		view.Advance(20 * time.Millisecond)
		return d.live.Browse.Loaded && !d.live.Browse.Loading && len(d.live.Browse.Rows) == 3
	})
	start, rows, labels := metadata.Load(), searches.Load(), tags.Load()
	result, err := writer.Submit(ctx, api.SubmitInput{RequestID: "event-scope", Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte("event scope")}}}})
	if err != nil {
		t.Fatal(err)
	}
	wait("history event applied", func() bool {
		view.Advance(20 * time.Millisecond)
		return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 4 && d.live.Browse.Rows[0].ID == string(result.HistoryID) && tags.Load() > labels
	})
	receipt["history_event_unrelated_reads"] = metadata.Load() - start
	if metadata.Load() != start || searches.Load() != rows+1 {
		t.Fatalf("history event made %d unrelated reads and %d result reads", metadata.Load()-start, searches.Load()-rows)
	}
	active, before, rows, labels := d.live.Browse.Selected, probes.Load(), searches.Load(), tags.Load()
	state, err := writer.SaveConfig(ctx, fixtureSession(d.live).Settings.Current().Revision, []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n[desktop]\ncolor_mode=\"dark\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	wait("color event applied", func() bool {
		view.Advance(20 * time.Millisecond)
		return fixtureSession(d.live).Settings.Current().Revision == state.Revision && d.theme == "dark"
	})
	view.Resize(930, 646)
	view.Advance(2 * time.Second)
	receipt["color_event_history_reads"] = probes.Load() - before + searches.Load() - rows + tags.Load() - labels
	if d.live.Browse.Selected != active || probes.Load() != before || searches.Load() != rows || tags.Load() != labels {
		t.Fatal("a color change triggered history work or replaced the active row")
	}
}
