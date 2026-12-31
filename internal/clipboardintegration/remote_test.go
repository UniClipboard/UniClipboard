package clipboardintegration

import (
	"context"
	"crypto/rand"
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
	ready            chan struct{} // one value for each session
	observed         chan engineapi.Observation
	receive          chan struct{} // offers one received item
	applied          chan engineapi.ApplyResult
	disconnect       chan struct{} // ends the session
	refuseReady      func() bool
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
		ready:            make(chan struct{}, 8),
		observed:         make(chan engineapi.Observation, 64),
		receive:          make(chan struct{}, 1),
		applied:          make(chan engineapi.ApplyResult, 64),
		disconnect:       make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/adapter/content", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("sent")) })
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
			received := []engineapi.ReceivedContent{}
			select {
			case <-srv.receive:
				received = append(received, engineapi.ReceivedContent{ReceiptID: engineapi.ReceiptID(rand.Text()), ApplyState: engineapi.ApplyAvailable})
			default:
			}
			writeVal(received)
		case "apply":
			writeVal(engineapi.ApplyTicket{Token: "token-1", ContentID: "content-1", LeaseID: "lease-2"})
		case "retain":
			writeVal(engineapi.ContentHandle{LeaseID: "lease-2", Content: engineapi.ContentDescriptor{Parts: []engineapi.PartDescriptor{{ID: "part-1", Kind: engineapi.PartRepresentation, MIME: engine.MimeText, Size: 4}}}})
		case "report":
			var result engineapi.ApplyResult
			_ = json.Unmarshal(req.Value, &result)
			srv.applied <- result
		case "reconcile", "heartbeat", "close":
		case "import":
			writeVal(engineapi.ContentHandle{LeaseID: "lease-1"})
		case "release":
		case "observe":
			var o engineapi.Observation
			_ = json.Unmarshal(req.Value, &o)
			srv.observed <- o
			writeVal(engineapi.ObservationResult{})
		case "ready":
			if srv.refuseReady != nil && srv.refuseReady() {
				reply.Error = &engine.Error{Code: engineapi.CodeUnavailable, Message: "unavailable"}
				break
			}
			srv.ready <- struct{}{}
			writeVal([]engineapi.ReceiptID{})
		case "next":
			select {
			case <-r.Context().Done():
			case <-srv.nextBlock:
			case <-srv.disconnect:
				reply.Error = &engine.Error{Code: engineapi.CodeInvalidState, Message: "session ended"}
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
	writes  atomic.Int32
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

func (b *remoteTestBoard) Write(clip.Snapshot) error { b.writes.Add(1); return nil }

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

// waitRemote returns the next value, or fails after a second.
func waitRemote[T any](t *testing.T, what string, values <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-values:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for " + what)
	}
	return v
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
	ready, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = RunRemoteReady(ctx, client, board, ready, nil, nil, false)
	}()
	waitRemote(t, "ready", ready)
	if o := waitRemote(t, "baseline", srv.observed); o.Mode != engineapi.ObserveBaseline || o.LeaseID != "" {
		t.Fatalf("first observation = %+v, want an empty baseline", o)
	}

	board.mu.Lock()
	board.gen, board.err = "good-gen-2", nil
	board.snap = clip.Snapshot{CopyID: "good-gen-2", Parts: []clip.Part{{Format: clip.Text, Data: []byte("hello")}}}
	board.mu.Unlock()
	board.changes <- struct{}{}
	if o := waitRemote(t, "the next copy", srv.observed); o.Mode != engineapi.ObserveChange || o.LeaseID == "" {
		t.Fatalf("second observation = %+v, want the new copy", o)
	}
	if reads := board.reads.Load(); reads != 2 {
		t.Fatalf("read the clipboard %d times, want once for each copy", reads)
	}
	srv.mu.Lock()
	regs := srv.registers
	srv.mu.Unlock()
	if regs != 1 {
		t.Fatalf("registered %d times, want once", regs)
	}
	cancel()
	waitRemote(t, "exit", done)
}

// Received content can replace the unreadable item that was there when Unic
// started, but not one that the user copied before a reconnect.
func TestRunRemoteReplacesUnreadableItemOnlyAtLaunch(t *testing.T) {
	withFastRemoteTimings(t, 20*time.Millisecond, 20*time.Millisecond, 80*time.Millisecond)
	client, srv := startFakeAdapterServer(t, false)
	board := &remoteTestBoard{gen: "1", err: &imagecapture.Error{Code: imagecapture.InvalidArgument}, changes: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = RunRemoteReady(ctx, client, board, make(chan struct{}), nil, nil, false)
	}()
	receive := func() engineapi.ApplyOutcome {
		t.Helper()
		srv.receive <- struct{}{}
		return waitRemote(t, "a received item", srv.applied).Outcome
	}
	waitRemote(t, "launch", srv.ready)
	// The fake write leaves the item in place, so a write is not confirmed.
	if got := receive(); got != engineapi.ApplyOutcomeFailed || board.writes.Load() != 1 {
		t.Fatalf("at launch: outcome=%s after %d writes, want one write", got, board.writes.Load())
	}
	board.mu.Lock()
	board.gen = "2"
	board.mu.Unlock()
	srv.disconnect <- struct{}{}
	waitRemote(t, "reconnect", srv.ready)
	if got := receive(); got != engineapi.ApplyOutcomeDeferred || board.writes.Load() != 1 {
		t.Fatalf("after a reconnect: outcome=%s after %d writes, want no other write", got, board.writes.Load())
	}
	cancel()
	waitRemote(t, "exit", done)
}

// The first session can fail after its baseline. A copy made before the next
// one is not the item from startup.
func TestRunRemoteKeepsCopyMadeBetweenFirstSessions(t *testing.T) {
	withFastRemoteTimings(t, 20*time.Millisecond, 20*time.Millisecond, 80*time.Millisecond)
	client, srv := startFakeAdapterServer(t, false)
	board := &remoteTestBoard{gen: "1", err: &imagecapture.Error{Code: imagecapture.InvalidArgument}, changes: make(chan struct{})}
	refused := false
	srv.refuseReady = func() bool {
		if refused {
			return false
		}
		refused = true
		board.mu.Lock()
		board.gen = "2"
		board.mu.Unlock()
		return true
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = RunRemoteReady(ctx, client, board, make(chan struct{}), nil, nil, false)
	}()
	waitRemote(t, "the second session", srv.ready)
	srv.receive <- struct{}{}
	if got := waitRemote(t, "a received item", srv.applied).Outcome; got != engineapi.ApplyOutcomeDeferred || board.writes.Load() != 0 {
		t.Fatalf("outcome=%s after %d writes, want no write", got, board.writes.Load())
	}
	cancel()
	waitRemote(t, "exit", done)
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
