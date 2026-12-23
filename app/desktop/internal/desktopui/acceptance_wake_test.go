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
	desktop := NewDesktop(ctx, client)
	defer desktop.Close()
	frames := 0
	view := ui.NewTester(func() { frames++; desktop.View() }, 1100, 720)
	defer view.Close()
	wait("initial async completion", func() bool {
		view.Advance(20 * time.Millisecond)
		return desktop.d.live.loaded && !desktop.d.live.loading && len(desktop.d.live.detailReads) == 0 && desktop.d.current() != nil && desktop.d.current().text == "wake initial text"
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
		current := desktop.d.current()
		return current != nil && current.text == eventText
	})
	checks = append(checks, "the new row's full content appears after selection without manual polling")
	checkSearchReplacement(ctx, t, home, eventText, wait, receipt)
	checks = append(checks, "a cancelled search releases its slot and only the new selection renders without more input or duplicate reads")

	quick := newLiveQuick(ctx, client, "system", nil)
	defer quick.live.d.live.cancel()
	quickFrames := 0
	panel := ui.NewTester(func() { quickFrames++; quick.panel() }, 380, 366)
	defer panel.Close()
	wait("quick-panel initial results", func() bool {
		panel.Advance(20 * time.Millisecond)
		return quick.live.d.live.loaded && !quick.live.d.live.loading && len(quick.live.d.live.detailReads) == 0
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
		for _, v := range quick.rows {
			if v.text == "wake quick-panel event" {
				return true
			}
		}
		return false
	})
	checks = append(checks, "quick panel settles and wakes for service events independently of its preview satellite")

	// Deadline-based recovery must wake a stopped renderer without After.
	live := desktop.d.live
	serial := live.appliedSerial
	live.nextRefresh = time.Now().Add(50 * time.Millisecond)
	live.scheduleWake(desktop.d)
	wait("recovery deadline", func() bool {
		view.Advance(20 * time.Millisecond)
		return !live.loading && live.nextRefresh.After(time.Now().Add(time.Second))
	})
	checks = append(checks, "independent recovery deadline runs while no heartbeat frames are scheduled")
	receipt["frames"] = frames
	receipt["quick_panel_frames"] = quickFrames
	receipt["recovery_serial_before"] = serial
	receipt["recovery_serial_after"] = live.appliedSerial
	checks = append(checks, fmt.Sprintf("real service and both production bindings completed; frames=%d quick_frames=%d", frames, quickFrames))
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
	desktop := NewDesktop(ctx, client)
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
		return len(d.entries) == 2 && !d.live.loading
	})
	receipt["cold_open_observed_ms"] = time.Since(started).Milliseconds()
	if reads.Load() != 1 || d.selected != d.entries[0].id {
		t.Fatalf("expected one search and the first row selected on open, got %d searches", reads.Load())
	}
	serial := d.live.appliedSerial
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
	if reads.Load() != 2 || d.live.appliedSerial != serial {
		t.Fatal("replacement overlapped the held request or accepted obsolete history")
	}
	released := time.Now()
	close(release)
	wait("replacement displayed without further input", func() bool {
		view.Advance(20 * time.Millisecond)
		_, visible := view.AccessByRole(ui.RoleListItem, want)
		return visible && !d.live.loading && len(d.entries) == 1 && d.selected == d.entries[0].id
	})
	receipt["replacement_after_release_ms"] = time.Since(released).Milliseconds()
	view.Resize(900, 600)
	view.Resize(1100, 720)
	view.Advance(2 * time.Second)
	if d.live.appliedSerial != serial+1 || reads.Load() != 3 || d.live.loading {
		t.Fatalf("expected one accepted replacement, got %d pages and %d total reads", d.live.appliedSerial-serial, reads.Load())
	}
}
