package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
)

func TestOnlineRelaySendSlotsRetainAndReleaseContent(t *testing.T) {
	n := newContentNode(t, nil)
	handle := importText(t, n.e, "relay slot payload")
	content, err := n.e.contentOf(handle.LeaseID)
	if err != nil {
		t.Fatal(err)
	}
	for range maxOnlineRelaySends {
		if !n.e.relay.acquireOnlineSend(content) {
			t.Fatal("online send was denied before reaching the shared limit")
		}
	}
	if n.e.relay.acquireOnlineSend(content) {
		t.Fatal("online send exceeded the shared limit")
	}
	if err := n.e.ReleaseContent(bg, handle.LeaseID); err != nil {
		t.Fatal(err)
	}
	n.e.cs.mu.Lock()
	retained := n.e.cs.contents[content.id]
	n.e.cs.mu.Unlock()
	if retained != content {
		t.Fatal("online sends did not retain their content")
	}

	n.e.relay.releaseOnlineSend(content)
	if !n.e.relay.acquireOnlineSend(content) {
		t.Fatal("a freed online send slot was not reusable")
	}
	for range maxOnlineRelaySends {
		n.e.relay.releaseOnlineSend(content)
	}
	n.e.cs.mu.Lock()
	remaining := n.e.cs.contents[content.id]
	n.e.cs.mu.Unlock()
	if remaining != nil {
		t.Fatal("online sends leaked a content reference")
	}
}

func TestRelayContinuationParallelUploadAndDiagnostics(t *testing.T) {
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var logMu sync.Mutex
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&syncWriter{mu: &logMu, buf: &logBuf}, &slog.HandlerOptions{Level: slog.LevelDebug}))

	const (
		totalChunks = 4
		chunkSize   = 64
		mailboxID   = "mb-test"
		token       = "tok-test"
		transferID  = "0123456789abcdef0123456789abcdef"
		peerID      = "peer-1"
		instanceID  = "builtin.tailcat"
	)

	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		putCount    atomic.Int32
		commitMu    sync.Mutex
		committed   = make(map[int]bool)
		allArrived  = make(chan struct{})
		arrivedOnce sync.Once
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers"):
			grants := make([]relayclient.ChunkUploadGrant, totalChunks)
			for i := range totalChunks {
				grants[i] = relayclient.ChunkUploadGrant{
					Index:  i,
					Method: http.MethodPut,
					URL:    fmt.Sprintf("%s/_s3/%d", srv.URL, i),
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(relayclient.CreateTransferResponse{
				TransferID: transferID,
				UploadMode: "presigned",
				UploadURLs: grants,
			})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/"):
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur >= relayUploadConcurrency {
				arrivedOnce.Do(func() { close(allArrived) })
			}
			select {
			case <-allArrived:
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
				inFlight.Add(-1)
				return
			}
			inFlight.Add(-1)
			putCount.Add(1)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/commit"):
			_, rest, _ := strings.Cut(r.URL.Path, "/chunks/")
			idxStr, _, _ := strings.Cut(rest, "/")
			idx, _ := strconv.Atoi(idxStr)
			commitMu.Lock()
			committed[idx] = true
			commitMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli, err := relayclient.New(relayclient.Config{
		BaseURL:              srv.URL,
		AllowLoopbackStorage: true,
		Logger:               logger,
	})
	if err != nil {
		t.Fatal(err)
	}

	e, err := New(ctx, Options{DataDir: dir, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(ctx) }()

	dev, err := e.st.AddDevice(peerID, make([]byte, 32), "Peer 1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.TrustDevice(peerID, dev.Revision); err != nil {
		t.Fatal(err)
	}
	bd, err := e.st.AddBinding("bind-1", peerID, instanceID, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.AuthorizeBinding(bd.ID, bd.Revision); err != nil {
		t.Fatal(err)
	}
	route := store.RelayRoute{
		DeviceID:      peerID,
		RelayOrigin:   cli.Origin(),
		MailboxID:     mailboxID,
		DeliveryToken: token,
		MaxBytes:      1 << 20,
		Epoch:         1,
	}
	if err := e.st.UpsertRelayRoute(route); err != nil {
		t.Fatal(err)
	}
	e.relay.mu.Lock()
	e.relay.control.active = true
	e.relay.control.client = cli
	e.relay.control.maxBytes = 1 << 20
	e.relay.mu.Unlock()

	b := &peerProcBackend{
		id:        instanceID,
		sendHost:  e.peerSendHooks(instanceID),
		relaySend: e.peerRelayHooks(instanceID),
	}
	e.bindPeerAuthority(b)
	trustRev, ok := b.trustRevision(peerID)
	if !ok {
		t.Fatal("expected trusted peer")
	}

	spool, err := os.CreateTemp(dir, "spool-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = spool.Close() }()
	stride := chunkSize + relaycrypto.GCMTagSize
	if _, err := spool.Write(make([]byte, totalChunks*stride)); err != nil {
		t.Fatal(err)
	}

	remoteHave, _ := relaycrypto.NewBitmap(totalChunks)
	relaycrypto.SetBit(remoteHave, 0) // chunk 0 already delivered over P2P

	cont := relayContinuation{
		backend: b,
		initial: session{peerID: peerID, trustRev: trustRev},
		plan: relayPlan{
			peerID: peerID,
			route:  route,
			view: backendView{
				manual: true,
				set:    sendSet{total: int64(totalChunks * chunkSize)},
			},
		},
		client: cli,
		env: relaycrypto.Envelope{
			TransferID:           transferID,
			ChunkSize:            chunkSize,
			TotalChunks:          totalChunks,
			TotalCiphertextBytes: int64(totalChunks * stride),
		},
		spool:      spool,
		remoteHave: remoteHave,
	}

	progress := make(chan []byte, 1)
	res := cont.uploadMissing(ctx, nil, progress)
	if res.err != nil {
		t.Fatalf("uploadMissing failed: %v", res.err)
	}
	if !res.cleanup {
		t.Fatalf("expected cleanup=true")
	}
	if got := maxInFlight.Load(); got < relayUploadConcurrency {
		t.Fatalf("expected parallel PUT concurrency >= %d, got %d", relayUploadConcurrency, got)
	}
	if got := putCount.Load(); got != 3 {
		t.Fatalf("expected 3 PUTs for missing chunks 1..3, got %d", got)
	}
	for _, idx := range []int{1, 2, 3} {
		if !committed[idx] {
			t.Fatalf("missing commit for chunk %d", idx)
		}
	}
	if committed[0] {
		t.Fatalf("unexpected commit for already-delivered chunk 0")
	}

	logMu.Lock()
	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	logMu.Unlock()

	var sawPut, sawCommit, sawUpload bool
	for _, line := range lines {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec["msg"] != "sync.relay_send" || rec["result"] != "succeeded" || rec["level"] != "DEBUG" {
			continue
		}
		str := func(k string) string {
			v, _ := rec[k].(string)
			return v
		}
		switch str("relay_step") {
		case "object_put":
			if _, err := strconv.ParseUint(str("duration_us"), 10, 63); err != nil {
				t.Errorf("invalid duration_us on object_put: %v", rec)
			}
			sawPut = true
		case "chunk_commit":
			if _, err := strconv.ParseUint(str("duration_us"), 10, 63); err != nil {
				t.Errorf("invalid duration_us on chunk_commit: %v", rec)
			}
			sawCommit = true
		case "relay_upload":
			if str("workers") != strconv.Itoa(relayUploadConcurrency) || str("relay_chunks") != "3" || str("total_chunks") != "4" {
				t.Errorf("unexpected relay_upload attrs: %v", rec)
			}
			for _, f := range []string{"duration_us", "chunks_duration_us"} {
				if _, err := strconv.ParseUint(str(f), 10, 63); err != nil {
					t.Errorf("missing/invalid %s on relay_upload: %v", f, rec)
				}
			}
			sawUpload = true
		}
	}
	if !sawPut || !sawCommit || !sawUpload {
		t.Fatalf("missing expected continuation diagnostics: put=%t commit=%t upload=%t", sawPut, sawCommit, sawUpload)
	}
}

type syncWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
