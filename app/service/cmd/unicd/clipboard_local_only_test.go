//go:build darwin || linux || windows

package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/app/service/internal/server"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
	"github.com/uniclipboard/unic/internal/testboard"
)

func startClipboardHTTP(t *testing.T, cancelAdapter *atomic.Bool) (*api.Client, testboard.Dir) {
	t.Helper()
	client, board := serveClipboardHTTP(t, cancelAdapter)
	if err := client.EnableDesktopClipboard(t.Context()); err != nil {
		t.Fatalf("EnableDesktopClipboard: %v", err)
	}
	return client, board
}

// serveClipboardHTTP starts a service before Desktop asks for the clipboard.
func serveClipboardHTTP(t *testing.T, cancelAdapter *atomic.Bool) (*api.Client, testboard.Dir) {
	t.Helper()
	dir, err := os.MkdirTemp("", "uc-local-apply-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	boardDir := filepath.Join(dir, "board")
	board := testboard.Dir(boardDir)
	origOpen := openDesktopBoard
	openDesktopBoard = func() (clipboardintegration.Board, error) { return board, nil }
	t.Cleanup(func() { openDesktopBoard = origOpen })

	cfgPath := filepath.Join(dir, "config.toml")
	cfgData := "[telemetry]\nenabled=false\n[history]\nauto_cleanup=false\n[sync]\nenabled=true\non_restore=true\n[desktop.cue]\nenabled=true\nallow_local_copy=true\n"
	if err := os.WriteFile(cfgPath, []byte(cfgData), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err := config.Open(cfgPath, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	lc := servicelifecycle.New(servicelifecycle.Instance{
		ID:        "gen-local-apply-test",
		PID:       os.Getpid(),
		Directory: dir,
		Mode:      servicelifecycle.ModeStandalone,
	}, cancel)
	node, err := host.Open(ctx, host.Options{Dir: dir, Settings: settings, ServiceInfo: lc.Info})
	if err != nil {
		t.Fatal(err)
	}
	if err := node.Start(ctx); err != nil {
		_ = node.Close(context.Background())
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = node.Close(closeCtx)
	})

	sock := filepath.Join(dir, "unic.sock")
	ln, err := server.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	mux := http.NewServeMux()
	lc.Register(mux)
	mux.Handle("/", server.Handler(node, settings))
	waitClip := registerDesktopClipboard(ctx, mux, lc, node)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cancelAdapter != nil && cancelAdapter.Load() && r.URL.Path == "/v1/adapter" {
			request, stop := context.WithCancel(r.Context())
			stop()
			r = r.WithContext(request)
		}
		mux.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		waitClip()
	})

	return api.NewClient(sock), board
}

func TestDesktopClipboardCaptureSurvivesSocketCancellation(t *testing.T) {
	var cancelAdapter atomic.Bool
	client, board := startClipboardHTTP(t, &cancelAdapter)
	// Cancel socket requests only after the initial baseline. The daemon
	// and the clipboard owner both remain live throughout the copy.
	cancelAdapter.Store(true)
	var want bytes.Buffer
	if err := png.Encode(&want, image.NewRGBA(image.Rect(0, 0, 8, 6))); err != nil {
		t.Fatal(err)
	}
	if err := board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: want.Bytes()}}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		page, err := client.ListHistory(ctx, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) > 0 {
			if len(page.Items) != 1 || page.Items[0].Kind != "image" {
				t.Fatal("expected one captured image")
			}
			var got bytes.Buffer
			if err := client.CopyHistoryContent(ctx, page.Items[0].ID, 0, &got); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want.Bytes()) {
				t.Fatal("captured PNG differs from the clipboard")
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("clipboard image missing from history during socket cancellation")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestDesktopClipboardApplyLocalOnlyHTTP(t *testing.T) {
	client, board := startClipboardHTTP(t, nil)
	ctx := t.Context()

	// Empty non-nil DeviceIDs slice must serialize as "device_ids":[] over HTTP and be rejected with LocalOnly=true.
	if _, err := client.Submit(ctx, api.SubmitInput{
		RequestID: "http-merge-empty-devs",
		LocalOnly: true,
		DeviceIDs: []string{},
		Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: engine.MimeText, Data: []byte("blocked")}},
		},
	}); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("HTTP Submit(LocalOnly=true, DeviceIDs=[]): err=%v, want invalid_argument", err)
	}

	sub, err := client.Submit(ctx, api.SubmitInput{
		RequestID:   "http-merge-1",
		LocalOnly:   true,
		SuppressCue: true,
		Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: engine.MimeText, Data: []byte("https://a.example\nhttps://b.example")}},
		},
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if sub.HistoryID == "" {
		t.Fatal("expected non-empty HistoryID")
	}

	// Reject mutually exclusive local_only=true + plain=true over HTTP before any history/clipboard side effect.
	if _, err := client.ApplyDesktopClipboardLocalOnly(ctx, string(sub.HistoryID), true); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("ApplyDesktopClipboardLocalOnly(plain=true): err=%v, want invalid_argument", err)
	}
	if cur, err := board.Read(); err == nil && len(cur.Parts) > 0 {
		t.Fatalf("expected empty clipboard after rejected apply, got %d parts", len(cur.Parts))
	}

	// Valid local_only=true + plain=false writes merged text locally without creating a 2nd history or Cue.
	applied, err := client.ApplyDesktopClipboardLocalOnly(ctx, string(sub.HistoryID), false)
	if err != nil {
		t.Fatalf("ApplyDesktopClipboardLocalOnly(plain=false): %v", err)
	}
	if applied.Mark == "" || applied.Failure != "" {
		t.Fatalf("unexpected apply result: %+v", applied)
	}
	gotSnap, err := board.Read()
	if err != nil {
		t.Fatalf("board.Read: %v", err)
	}
	if len(gotSnap.Parts) != 1 || string(gotSnap.Parts[0].Data) != "https://a.example\nhttps://b.example" {
		t.Fatalf("clipboard content mismatch: %+v", gotSnap.Parts)
	}

	hist, err := client.ListHistory(ctx, "", "")
	if err != nil {
		t.Fatalf("ListHistory: %v", err)
	}
	if len(hist.Items) != 1 {
		t.Fatalf("history count = %d, want 1", len(hist.Items))
	}
	ops, err := client.Operations(ctx, api.OperationsFilter{})
	if err != nil {
		t.Fatalf("Operations: %v", err)
	}
	if len(ops) != 0 {
		t.Fatalf("expected 0 sync operations, got %d", len(ops))
	}
	cueState, err := client.Cue(ctx)
	if err != nil {
		t.Fatalf("Cue: %v", err)
	}
	if cueState.Slot != nil {
		t.Fatalf("expected no Action Cue slot, got %+v", cueState.Slot)
	}
}
