package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestLooksLikePath(t *testing.T) {
	yes := []string{"/tmp/foo.txt", "./report.pdf", "../notes.md", `.\file.txt`, `..\file.txt`, "~/doc.txt"}
	for _, s := range yes {
		if !looksLikePath(s) {
			t.Errorf("looksLikePath(%q) = false, want true", s)
		}
	}
	no := []string{"", "hello", "hello world", "https://example.com/a/b", "http://localhost:8080/x", "a/b", "line1\n/tmp/a"}
	for _, s := range no {
		if looksLikePath(s) {
			t.Errorf("looksLikePath(%q) = true, want false", s)
		}
	}
}

func TestClassifySendSnapshot(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "hello.txt")
	f2 := filepath.Join(dir, "second.txt")
	if err := os.WriteFile(f1, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("def"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("auto detects existing regular file", func(t *testing.T) {
		snap, hasDir, err := classifySendSnapshot([]string{f1}, false, false, "", nil, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if hasDir || len(snap.Files) != 1 || snap.Files[0].Path != f1 {
			t.Fatalf("got files=%+v hasDir=%v, want [%s]", snap.Files, hasDir, f1)
		}
	})

	t.Run("auto detects existing directory", func(t *testing.T) {
		snap, hasDir, err := classifySendSnapshot([]string{dir}, false, false, "", nil, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasDir || len(snap.Files) != 1 || !snap.Files[0].Directory {
			t.Fatalf("got files=%+v hasDir=%v, want directory", snap.Files, hasDir)
		}
	})

	t.Run("missing path-like arg returns helpful error", func(t *testing.T) {
		missing := filepath.Join(dir, "does-not-exist.pdf")
		_, _, err := classifySendSnapshot([]string{missing}, false, false, "", nil, true)
		if err == nil || !strings.Contains(err.Error(), "path does not exist") || !strings.Contains(err.Error(), "--text") {
			t.Fatalf("expected missing path error with --text hint, got: %v", err)
		}
	})

	t.Run("URL is sent as text not path", func(t *testing.T) {
		snap, _, err := classifySendSnapshot([]string{"https://example.com/foo/bar"}, false, false, "", nil, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(snap.Parts) != 1 || string(snap.Parts[0].Data) != "https://example.com/foo/bar" {
			t.Fatalf("got parts=%+v", snap.Parts)
		}
	})

	t.Run("--text overrides existing file path", func(t *testing.T) {
		snap, _, err := classifySendSnapshot([]string{f1}, false, true, "", nil, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(snap.Files) != 0 || len(snap.Parts) != 1 || string(snap.Parts[0].Data) != f1 {
			t.Fatalf("expected literal text %q, got %+v", f1, snap)
		}
	})

	t.Run("-f reads file paths from stdin with dedup and CRLF", func(t *testing.T) {
		in := strings.NewReader(f1 + "\r\n\n" + f2 + "\n" + f1 + "\n")
		snap, _, err := classifySendSnapshot(nil, true, false, "", in, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(snap.Files) != 2 || snap.Files[0].Path != f1 || snap.Files[1].Path != f2 {
			t.Fatalf("got files=%+v, want [%s, %s]", snap.Files, f1, f2)
		}
	})

	t.Run("-f with empty stdin returns usage error", func(t *testing.T) {
		_, _, err := classifySendSnapshot(nil, true, false, "", strings.NewReader(""), false)
		if err == nil {
			t.Fatal("expected error for empty stdin in -f mode")
		}
	})

	t.Run("-f with TTY stdin returns usage error", func(t *testing.T) {
		_, _, err := classifySendSnapshot(nil, true, false, "", strings.NewReader(""), true)
		if err == nil {
			t.Fatal("expected error for TTY stdin in -f mode")
		}
	})

	t.Run("stdin text trims single trailing newline", func(t *testing.T) {
		snap, _, err := classifySendSnapshot(nil, false, false, "", strings.NewReader("hello\r\n"), false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(snap.Parts) != 1 || string(snap.Parts[0].Data) != "hello" {
			t.Fatalf("got %q, want %q", string(snap.Parts[0].Data), "hello")
		}
	})

	t.Run("stdin rejects invalid UTF-8 and empty input", func(t *testing.T) {
		if _, _, err := classifySendSnapshot(nil, false, false, "", bytes.NewReader([]byte{0xff, 0xfe}), false); err == nil {
			t.Fatal("expected UTF-8 error")
		}
		if _, _, err := classifySendSnapshot(nil, false, false, "", strings.NewReader("\n"), false); err == nil {
			t.Fatal("expected empty input error")
		}
	})
}

func TestStringSliceFlag(t *testing.T) {
	var f stringSliceFlag
	_ = f.Set("dev1, dev2")
	_ = f.Set("dev3")
	if got := strings.Join(f, "|"); got != "dev1|dev2|dev3" {
		t.Fatalf("got %q, want dev1|dev2|dev3", got)
	}
}

func TestParseConnectTimeout(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"0", 0, false},
		{"15", 15 * time.Second, false},
		{"15s", 15 * time.Second, false},
		{"2m", 2 * time.Minute, false},
		{"-5", 0, true},
		{"-5s", 0, true},
		{"abc", 0, true},
	} {
		got, err := parseConnectTimeout(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseConnectTimeout(%q) succeeded (%v), want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("parseConnectTimeout(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestTargetReadiness(t *testing.T) {
	peers := []api.PeerStatus{
		{ID: "d1", Name: "Laptop", Connected: true},
		{ID: "d2", Name: "Phone", Connected: false},
		{ID: "ch1", Name: "WeChat", Kind: "external", Connected: false},
	}

	if ready, _ := targetReadiness(nil, nil); !ready {
		t.Error("no paired devices should be ready immediately")
	}
	if ready, _ := targetReadiness(peers, nil); !ready {
		t.Error("--to all with one connected paired device should be ready")
	}
	if ready, reason := targetReadiness([]api.PeerStatus{{ID: "d2", Name: "Phone", Connected: false}}, nil); ready || !strings.Contains(reason, "none of 1") {
		t.Errorf("expected waiting on 1 offline paired device, got ready=%v reason=%q", ready, reason)
	}
	if ready, _ := targetReadiness(peers, []string{"d1"}); !ready {
		t.Error("specific connected target d1 should be ready even when d2 is offline")
	}
	if ready, reason := targetReadiness(peers, []string{"d1", "d2"}); ready || !strings.Contains(reason, "Phone (offline)") {
		t.Errorf("expected waiting on Phone (offline), got ready=%v reason=%q", ready, reason)
	}
}

func TestAggregateSendProgressAndHumanBytes(t *testing.T) {
	targets := []engine.TargetStatus{
		{PeerID: "d1", Progress: &engineapi.TransferProgress{BytesSent: 512, TotalBytes: 1024}},
		{PeerID: "d2", Progress: &engineapi.TransferProgress{BytesSent: 2048, TotalBytes: 1024}},
	}
	sent, total := aggregateSendProgress(targets)
	if sent != 1536 || total != 2048 {
		t.Fatalf("aggregateSendProgress = (%d, %d), want (1536, 2048)", sent, total)
	}
	if got := humanBytes(1536); got != "1.50 KiB" {
		t.Fatalf("humanBytes(1536) = %q, want 1.50 KiB", got)
	}
}

func TestRecvHelpers(t *testing.T) {
	if !isRecvWaitInvocation([]string{"--wait"}) || !isRecvWaitInvocation([]string{"-w", "--type", "text"}) || !isRecvWaitInvocation([]string{"wait"}) {
		t.Error("expected wait invocations to be recognized")
	}
	if isRecvWaitInvocation([]string{"list"}) || isRecvWaitInvocation([]string{"123456"}) {
		t.Error("non-wait invocations should not match")
	}
	if !matchesRecvType("files", "file") || !matchesRecvType("directory", "file") || !matchesRecvType("text", "text") || matchesRecvType("image", "text") {
		t.Error("matchesRecvType mismatch")
	}
	if _, err := parseRecvType("bogus"); err == nil {
		t.Error("expected invalid --type error")
	}
	if d, err := parseWaitTimeout("30"); err != nil || d != 30*time.Second {
		t.Errorf("parseWaitTimeout(30) = (%v, %v)", d, err)
	}
	if _, err := parseWaitTimeout("0"); err == nil {
		t.Error("expected --timeout 0 to fail")
	}
}

func TestWriteOSC52(t *testing.T) {
	var buf bytes.Buffer
	if err := writeOSC52(&buf, false, "hello"); err == nil {
		t.Fatal("expected error when stderr is not a terminal")
	}
	if err := writeOSC52(&buf, true, "hello"); err != nil {
		t.Fatalf("writeOSC52 failed: %v", err)
	}
	want := "\x1b]52;c;aGVsbG8=\x07"
	if buf.String() != want {
		t.Fatalf("writeOSC52 wrote %q, want %q", buf.String(), want)
	}
}

// Body activity can advance while the receiver's verified byte count stays
// at the prior checkpoint. That must renew the LAN CLI wait. A stalled LAN
// target and an ordinary P2P send must still expire.
func TestSendObservationWithLANActivity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		route  engineapi.TransportRoute
		active bool
		want   string
	}{
		{"LAN Direct active without new verified bytes", engineapi.RouteLANDirect, true, "success"},
		{"LAN Direct stalled", engineapi.RouteLANDirect, false, "timeout"},
		{"ordinary P2P active", engineapi.RouteP2P, true, "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				client := api.NewClientWithHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					op := engine.Operation{
						ID: "op", Phase: engineapi.PhaseSending, UpdatedAtMs: start.UnixMilli(),
						Targets: []engine.TargetStatus{{
							State: engineapi.TargetSending, TransportRoute: tc.route,
							Progress: &engineapi.TransferProgress{BytesSent: 12 << 20, TotalBytes: 24 << 20},
						}},
					}
					if tc.active {
						op.UpdatedAtMs = time.Now().Truncate(time.Second).UnixMilli()
					}
					if time.Since(start) > sendDeadline+time.Second {
						op.Phase, op.Outcome = engineapi.PhaseCompleted, engineapi.OutcomeSuccess
					}
					_ = json.NewEncoder(w).Encode(op)
				}))
				got, _, err := awaitSend(t.Context(), client, "op")
				if err != nil || got != tc.want {
					t.Fatalf("observation outcome = %q, want %q, error = %v", got, tc.want, err)
				}
			})
		})
	}
}

func TestRunReceiveWaitMockServer(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		// Emit a local history event (should be ignored) followed by a remote text event.
		ev1, _ := json.Marshal(api.Event{Kind: "history", Info: "h-local", Time: time.Now().Unix()})
		ev2, _ := json.Marshal(api.Event{Kind: "history", Info: "h-remote", Time: time.Now().Unix()})
		_, _ = w.Write([]byte("data: " + string(ev1) + "\n\n"))
		_, _ = w.Write([]byte("data: " + string(ev2) + "\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/v1/history/h-local", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryItem{ID: "h-local", Kind: "text", Origin: "local_system"})
	})
	mux.HandleFunc("/v1/history/h-remote", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryItem{
			ID: "h-remote", Kind: "text", Origin: "remote_device",
			DeviceID: "dev-1", DeviceName: "Laptop",
			Parts: []api.HistoryPart{{Available: true, Kind: "representation", MIME: clip.Text, Size: 11}},
		})
	})
	mux.HandleFunc("/v1/history/h-remote/content", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("hello world"))
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	client := api.NewClient(sock)

	// Capture stdout for --json mode.
	oldStdout := os.Stdout
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wPipe
	defer func() { os.Stdout = oldStdout }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = runReceiveWait(ctx, client, []string{"--type", "text", "--json"})
	_ = wPipe.Close()
	os.Stdout = oldStdout
	if err != nil {
		t.Fatalf("runReceiveWait failed: %v", err)
	}
	var out recvWaitOutcome
	if err := json.NewDecoder(rPipe).Decode(&out); err != nil {
		t.Fatalf("decode JSON outcome: %v", err)
	}
	if out.HistoryID != "h-remote" || out.Text == nil || *out.Text != "hello world" || out.Outcome != "received" {
		t.Fatalf("unexpected recvWaitOutcome: %+v", out)
	}
}

func TestSendAnimation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf bytes.Buffer
		p := newSendProgress(true)
		p.w = &buf
		stop := p.Animate()
		defer stop()
		p.mu.Lock()
		first := buf.String()
		p.mu.Unlock()
		if !strings.HasSuffix(first, " Sending...") {
			t.Fatalf("expected Sending immediately, got %q", first)
		}
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if strings.Count(buf.String(), "Sending...") != 3 || !strings.Contains(buf.String(), spinFrames[1]) || !strings.Contains(buf.String(), spinFrames[2]) {
			t.Fatalf("expected continuing animation during a blocked request: %q", buf.String())
		}

		p.Update("Sending...", 1, 2)
		time.Sleep(200 * time.Millisecond)
		stop()
		before := buf.String()
		if !strings.Contains(before, "50%") || !strings.HasSuffix(before, "\r\x1b[2K") {
			t.Fatalf("missing byte progress or cleanup: %q", before)
		}
		time.Sleep(time.Second)
		stop()
		if buf.String() != before {
			t.Fatal("animation wrote after stop")
		}
	})
}

func TestDisabledSendAnimation(t *testing.T) {
	var buf bytes.Buffer
	p := newSendProgress(false)
	p.w = &buf
	stop := p.Animate()
	p.Update("Sending...", 1, 2)
	stop()
	if buf.Len() != 0 {
		t.Fatalf("unexpected progress output: %q", buf.String())
	}
}

func TestReceiveAnimationBeforeRequestAndCleanup(t *testing.T) {
	// The service can fail before returning any progress or content.
	oldErr, oldTTY := os.Stderr, errTTY
	f, err := os.CreateTemp(t.TempDir(), "progress")
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr, errTTY = f, true
	defer func() {
		os.Stderr, errTTY = oldErr, oldTTY
		_ = f.Close()
	}()

	client := api.NewClient(filepath.Join(t.TempDir(), "missing.sock"))
	for _, tc := range []struct {
		args  []string
		label string
	}{
		{[]string{"123456"}, "Receiving..."},
		{[]string{"--wait", "--type", "file"}, "Waiting for incoming file"},
		{[]string{"123456", "--json"}, ""},
		{[]string{"--wait", "--json"}, ""},
		{[]string{"invalid"}, ""},
	} {
		before, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if err := runReceive(t.Context(), client, tc.args); err == nil {
			t.Fatal("expected a validation or service error")
		}
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		got := string(data[before.Size():])
		if tc.label == "" {
			if got != "" {
				t.Errorf("%v: unexpected animation %q", tc.args, got)
			}
		} else if !strings.Contains(got, tc.label) || !strings.HasSuffix(got, "\r\x1b[2K") {
			t.Errorf("%v: missing first frame or cleanup: %q", tc.args, got)
		}
	}
}
