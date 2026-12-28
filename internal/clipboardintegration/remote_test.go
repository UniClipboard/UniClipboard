package clipboardintegration

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type fakeAdapterServer struct {
	mu               sync.Mutex
	registers        int
	capabilities     int
	failCapabilities bool
	nextBlock        chan struct{}
	observed         chan engineapi.Observation
}

func startFakeAdapterServer(t *testing.T, failCapabilities bool) (*api.Client, *fakeAdapterServer) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &fakeAdapterServer{
		failCapabilities: failCapabilities,
		nextBlock:        make(chan struct{}),
		observed:         make(chan engineapi.Observation, 8),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/adapter", func(w http.ResponseWriter, r *http.Request) {
		var req api.AdapterRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var reply api.AdapterReply
		writeVal := func(v any) {
			b, _ := json.Marshal(v)
			reply.Value = b
		}
		switch req.Method {
		case "register":
			srv.mu.Lock()
			srv.registers++
			srv.mu.Unlock()
			writeVal("session-1")
		case "capabilities":
			srv.mu.Lock()
			srv.capabilities++
			fail := srv.failCapabilities
			srv.mu.Unlock()
			if fail {
				reply.Error = &engine.Error{Code: engineapi.CodeUnavailable, Message: "unavailable"}
			}
		case "received":
			writeVal([]engineapi.ReceivedContent{})
		case "reconcile", "heartbeat", "close":
		case "import":
			writeVal(engineapi.ContentHandle{LeaseID: "lease-1"})
		case "release":
		case "observe":
			var o engineapi.Observation
			_ = json.Unmarshal(req.Value, &o)
			select {
			case srv.observed <- o:
			default:
			}
			writeVal(engineapi.ObservationResult{})
		case "ready":
			writeVal([]engineapi.ReceiptID{})
		case "next":
			select {
			case <-r.Context().Done():
			case <-srv.nextBlock:
			}
			writeVal(api.DesktopCommand{})
		default:
			reply.Error = &engine.Error{Code: engineapi.CodeUnsupported, Message: "unsupported"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(reply)
	})
	httpSrv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = httpSrv.Serve(ln) }()
	t.Cleanup(func() {
		close(srv.nextBlock)
		_ = httpSrv.Close()
		_ = ln.Close()
	})
	return api.NewClient(sock), srv
}

type remoteTestBoard struct {
	mu      sync.Mutex
	gen     string
	snap    clip.Snapshot
	err     error
	reads   atomic.Int32
	changes chan struct{}
}

func (b *remoteTestBoard) Read() (clip.Snapshot, error) {
	b.reads.Add(1)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return clip.Snapshot{}, b.err
	}
	return b.snap, nil
}

func (*remoteTestBoard) Write(clip.Snapshot) error { return nil }

func (b *remoteTestBoard) ClipboardGeneration() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gen
}

func (b *remoteTestBoard) ClipboardChanges(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-b.changes:
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

func withFastRemoteTimings(t *testing.T, poll, retryBase, retryMax time.Duration) {
	t.Helper()
	origPoll, origBase, origMax := remotePoll, remoteRetryBase, remoteRetryMax
	remotePoll, remoteRetryBase, remoteRetryMax = poll, retryBase, retryMax
	t.Cleanup(func() {
		remotePoll, remoteRetryBase, remoteRetryMax = origPoll, origBase, origMax
	})
}

func TestRunRemoteStartsWithoutUnreadableImage(t *testing.T) {
	withFastRemoteTimings(t, 20*time.Millisecond, 20*time.Millisecond, 80*time.Millisecond)
	client, srv := startFakeAdapterServer(t, false)
	board := &remoteTestBoard{
		gen:     "bad-gen-1",
		err:     &imagecapture.Error{Code: imagecapture.InvalidArgument},
		changes: make(chan struct{}, 1),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = RunRemoteReady(ctx, client, board, ready, nil, nil, false)
	}()

	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("an unreadable image kept the clipboard from becoming ready")
	}
	if o := <-srv.observed; o.Mode != engineapi.ObserveBaseline || o.LeaseID != "" {
		t.Fatalf("first observation = %+v, want an empty baseline", o)
	}

	time.Sleep(120 * time.Millisecond)
	if reads := board.reads.Load(); reads != 1 {
		t.Fatalf("board.Read called %d times for same terminal failed generation, want 1", reads)
	}
	srv.mu.Lock()
	regs := srv.registers
	srv.mu.Unlock()
	if regs != 1 {
		t.Fatalf("register called %d times, want 1", regs)
	}

	// The next copy is a change, not another baseline.
	board.mu.Lock()
	board.gen = "good-gen-2"
	board.err = nil
	board.snap = clip.Snapshot{CopyID: "good-gen-2", Parts: []clip.Part{{Format: clip.Text, Data: []byte("hello")}}}
	board.mu.Unlock()
	board.changes <- struct{}{}

	select {
	case o := <-srv.observed:
		if o.Mode != engineapi.ObserveChange || o.LeaseID == "" {
			t.Fatalf("next observation = %+v, want the new copy as a change", o)
		}
	case <-time.After(time.Second):
		t.Fatal("the next copy was not observed")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunRemoteReady did not exit after cancel")
	}
}

func TestRunRemoteRecoversFromTransientBaselineReadFailureWithoutSpinning(t *testing.T) {
	withFastRemoteTimings(t, 25*time.Millisecond, 25*time.Millisecond, 100*time.Millisecond)
	client, srv := startFakeAdapterServer(t, false)
	board := &remoteTestBoard{
		gen:     "gen-1",
		err:     errors.New("clipboard locked"),
		changes: make(chan struct{}, 1),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = RunRemoteReady(ctx, client, board, ready, nil, nil, false)
	}()

	time.Sleep(110 * time.Millisecond)
	reads := board.reads.Load()
	if reads < 2 || reads > 10 {
		t.Fatalf("unexpected transient baseline read count=%d (expected bounded polling, not tight spin)", reads)
	}
	srv.mu.Lock()
	regs := srv.registers
	srv.mu.Unlock()
	if regs != 1 {
		t.Fatalf("register called %d times during transient baseline retry, want 1", regs)
	}

	board.mu.Lock()
	board.err = nil
	board.snap = clip.Snapshot{CopyID: "gen-1", Parts: []clip.Part{{Format: clip.Text, Data: []byte("ok")}}}
	board.mu.Unlock()

	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for ready after transient lock cleared")
	}

	cancel()
	<-done
}

func TestRunRemoteBacksOffWhenCapabilitiesFails(t *testing.T) {
	withFastRemoteTimings(t, 20*time.Millisecond, 30*time.Millisecond, 120*time.Millisecond)
	client, srv := startFakeAdapterServer(t, true)
	board := &remoteTestBoard{gen: "gen-1", changes: make(chan struct{}, 1)}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_ = RunRemote(ctx, client, board, nil)

	srv.mu.Lock()
	caps := srv.capabilities
	srv.mu.Unlock()
	// With 30ms -> 60ms -> 120ms backoff over 150ms, capabilities should be called ~3 times, never hundreds.
	if caps < 1 || caps > 5 {
		t.Fatalf("capabilities called %d times over 150ms, want bounded backoff (1..5)", caps)
	}
}
