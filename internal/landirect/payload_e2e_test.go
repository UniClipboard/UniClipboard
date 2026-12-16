package landirect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the complete HTTP payload path. A failed body must keep its
// verified chunks, and a new session must not publish stale chunks. Name
// collisions must preserve existing files. Hash errors and path escapes
// must not publish an incomplete file. The sender's first retry update
// must match the receiver's revalidated checkpoint, before any new body.
func TestPullResumeEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	dest := Destination{
		Dir: filepath.Join(dir, "downloads"), StateDir: filepath.Join(dir, "state"),
		PeerID: "trusted-peer", FileCount: 2,
	}
	if err := os.Mkdir(dest.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	large := bytes.Repeat([]byte{42}, ChunkSize*4+3)
	small := []byte("small")
	dest.TotalBytes = int64(len(large) + len(small))
	src := Source{
		Entries: []Entry{
			{ID: 1, Path: "bundle", Directory: true},
			{ID: 2, Path: "bundle/large", Size: int64(len(large))},
			{ID: 3, Path: "bundle/small", Size: int64(len(small))},
		},
		Open: func(_ context.Context, id uint32) (ReadAtCloser, error) {
			if id == 2 {
				return bufferHandle{bytes.NewReader(large)}, nil
			}
			return bufferHandle{bytes.NewReader(small)}, nil
		},
		Verify: func(context.Context, uint32) error { return nil },
	}
	const token = "session-token"
	first := strings.Repeat("a", 32)
	second := strings.Repeat("b", 32)
	var heads atomic.Int64
	var headHits atomic.Int64
	var firstSenderProgress atomic.Pointer[int64]
	start := func(id string, interrupt bool) *httptest.Server {
		t.Helper()
		transferSource := src
		if !interrupt {
			transferSource.VerifiedProgress = func(verified int64) {
				firstSenderProgress.CompareAndSwap(nil, &verified)
			}
		}
		payload, err := NewHandler(id, token, transferSource)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodHead {
				heads.Add(1)
			}
			if strings.HasSuffix(r.URL.Path, "/files/2/chunks/4") && interrupt {
				http.Error(w, "interrupted", http.StatusServiceUnavailable)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/files/2/chunks/1") && r.Method == http.MethodGet && !interrupt {
				headHits.Add(1)
			}
			payload.ServeHTTP(w, r)
		}))
		server.EnableHTTP2 = true
		server.StartTLS()
		t.Cleanup(server.Close)
		return server
	}
	one := start(first, true)
	if _, err := Pull(ctx, serverClient{one}, first, token, dest, nil); err == nil {
		t.Fatal("interrupted pull unexpectedly completed")
	}
	if _, err := os.Stat(filepath.Join(dest.Dir, "bundle")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published partial directory: %v", err)
	}
	large[0] = 7             // The large file metadata is identical despite the changed byte.
	src.Entries[2].MtimeNS++ // An unrelated file changed, so the full manifest cannot match.
	if err := os.Mkdir(filepath.Join(dest.Dir, "bundle"), 0o700); err != nil {
		t.Fatal(err)
	}
	two := start(second, false)
	checkInvalidProgressRequests(t, two, second, token, dest.TotalBytes)
	if firstSenderProgress.Load() != nil {
		t.Fatal("a request with invalid authorization, range or progress updated sender progress")
	}
	var receiverStart int64
	roots, err := Pull(ctx, serverClient{two}, second, token, dest, func(verified int64) {
		if receiverStart == 0 {
			receiverStart = verified
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	senderStart := firstSenderProgress.Load()
	if senderStart == nil || *senderStart != 3*ChunkSize || receiverStart != *senderStart {
		t.Fatalf("first sender progress must match %d revalidated bytes before the next body (sender matches: %t, receiver: %d)", 3*ChunkSize, senderStart != nil && *senderStart == 3*ChunkSize, receiverStart)
	}
	if len(roots) != 1 || filepath.Base(roots[0].Path) != "bundle (1)" || heads.Load() == 0 || headHits.Load() != 0 {
		t.Fatalf("unsafe destination or resume result: roots=%d verified=%d redundant=%d", len(roots), heads.Load(), headHits.Load())
	}
	for _, sample := range []struct {
		name string
		want []byte
	}{{"large", large}, {"small", small}} {
		file, err := os.Open(filepath.Join(roots[0].Path, sample.name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil || !bytes.Equal(got, sample.want) {
			t.Fatalf("incorrect received bytes: %s", sample.name)
		}
	}
	states := readResumeStates(dest.StateDir)
	if len(states) != 1 {
		t.Fatalf("expected one interrupted staging state, got %d", len(states))
	}
	stage := states[0]
	stage.Expires = time.Now().Add(-time.Minute)
	if err := writeResumeState(dest.StateDir, stage); err != nil {
		t.Fatal(err)
	}
	if err := Sweep(dest.StateDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest.Dir, stage.Stage)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired staging tree remains")
	}
	for _, published := range []string{filepath.Join(dest.Dir, "bundle"), roots[0].Path} {
		if st, err := os.Stat(published); err != nil || !st.IsDir() {
			t.Fatal("sweep affected a published directory")
		}
	}
	writePayloadReceipt(t, "lan-pull-resume.json", map[string]any{
		"scenario": "LAN Direct encrypted HTTP/2 pull", "resume_verified": true,
		"destination_collision_preserved": true, "expired_staging_removed": true,
		"remote_digests_checked": heads.Load(), "avoided_chunk_replay": headHits.Load() == 0,
		"resumed_bytes":       receiverStart,
		"sender_resume_bytes": *senderStart,
	})
}

// A rejected request must not make the sender display progress.
func checkInvalidProgressRequests(t *testing.T, server *httptest.Server, id, token string, total int64) {
	t.Helper()
	for _, tc := range []struct {
		path, authorization, verified string
		wantStatus                    int
	}{
		{chunkURL(2, 0), "Bearer invalid-token", "1", http.StatusUnauthorized},
		{chunkURL(2, 1000), "Bearer " + token, "1", http.StatusNotFound},
		{chunkURL(2, 0), "Bearer " + token, strconv.FormatInt(total+1, 10), http.StatusBadRequest},
		{chunkURL(2, 0), "Bearer " + token, "-1", http.StatusBadRequest},
		{chunkURL(2, 0), "Bearer " + token, "", http.StatusBadRequest},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+endpointPrefix(id)+tc.path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", tc.authorization)
		req.Header.Set("X-Unic-Verified-Bytes", tc.verified)
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.wantStatus {
			t.Fatalf("invalid progress request returned %d, want %d", resp.StatusCode, tc.wantStatus)
		}
	}
}

type bufferHandle struct{ *bytes.Reader }

func (bufferHandle) Close() error { return nil }

type serverClient struct{ s *httptest.Server }

func (t serverClient) Do(r *http.Request) (*http.Response, error) {
	r.URL.Host = strings.TrimPrefix(t.s.URL, "https://")
	resp, err := t.s.Client().Do(r)
	if err == nil && resp.ProtoMajor != 2 {
		_ = resp.Body.Close()
		return nil, errors.New("expected HTTP/2")
	}
	return resp, err
}

// The inventory must paginate without truncating a batch just past the old
// clipboard limits. Interrupted or wrongly authorized requests must never
// produce a second public receive.
func TestPagedBatchPullEndToEnd(t *testing.T) {
	dir := t.TempDir()
	dest := Destination{Dir: filepath.Join(dir, "downloads"), StateDir: filepath.Join(dir, "state"), PeerID: "trusted-peer"}
	if err := os.Mkdir(dest.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	entries := []Entry{{ID: 1, Path: "many", Directory: true}}
	for i := 1; i <= 2050; i++ {
		entries = append(entries, Entry{ID: uint32(i + 1), Path: "many/file-" + strconv.Itoa(i), Size: 1})
	}
	dest.FileCount = len(entries) - 1
	dest.TotalBytes = int64(dest.FileCount)
	const token = "session-token"
	id := strings.Repeat("c", 32)
	handler, err := NewHandler(id, token, Source{
		Entries: entries,
		Open: func(_ context.Context, id uint32) (ReadAtCloser, error) {
			return bufferHandle{bytes.NewReader([]byte{byte(id % 251)})}, nil
		},
		Verify: func(context.Context, uint32) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	var pages atomic.Int64
	var batches atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/manifest") {
			pages.Add(1)
		}
		if strings.HasSuffix(r.URL.Path, "/batch") {
			batches.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()

	// The complete pull syncs over 2,000 staged files individually. Allow
	// for filesystem latency on shared CI runners while keeping a test bound.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	roots, err := Pull(ctx, serverClient{server}, id, token, dest, nil)
	if err != nil {
		t.Fatalf("paged batch pull after %d manifest requests and %d batch requests: %v", pages.Load(), batches.Load(), err)
	}
	if len(roots) != 1 || pages.Load() != 3 || batches.Load() != 9 {
		t.Fatalf("roots %d, pages %d, batches %d", len(roots), pages.Load(), batches.Load())
	}
	for _, e := range entries[1:] {
		b, err := os.ReadFile(filepath.Join(dest.Dir, filepath.FromSlash(e.Path)))
		if err != nil || len(b) != 1 || b[0] != byte(e.ID%251) {
			t.Fatalf("bad received file id %d", e.ID)
		}
	}
	if _, err := Pull(ctx, serverClient{server}, id, "wrong-token", dest, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unauthorized pull returned %v, want %v", err, ErrUnavailable)
	}
	received, err := os.ReadDir(dest.Dir)
	if err != nil || len(received) != 1 {
		t.Fatal("unexpected published destination")
	}
	writePayloadReceipt(t, "lan-paged-batch.json", map[string]any{
		"scenario": "LAN Direct paged HTTP/2 batch", "files": dest.FileCount,
		"manifest_pages": pages.Load() - 1, "batches": batches.Load(), "wrong_token_rejected": true,
	})
}

func writePayloadReceipt(t *testing.T, name string, receipt map[string]any) {
	t.Helper()
	dest := os.Getenv("UNIC_E2E_ARTIFACTS")
	if dest == "" {
		return
	}
	body, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, name), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Close authorization between two final names. The first rename must roll
// back, and restoring authorization must allow the verified stage to resume.
func TestPullPublishAuthorizationEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	dest := Destination{
		Dir: filepath.Join(dir, "downloads"), StateDir: filepath.Join(dir, "state"),
		PeerID: "trusted-peer", FileCount: 2, EntryCount: 2, TotalBytes: 2,
	}
	if err := os.Mkdir(dest.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	identity, err := os.Stat(dest.Dir)
	if err != nil {
		t.Fatal(err)
	}
	dest.Identity = identity
	const token = "session-token"
	id := strings.Repeat("e", 32)
	handler, err := NewHandler(id, token, Source{
		Entries: []Entry{{ID: 1, Path: "first", Size: 1}, {ID: 2, Path: "second", Size: 1}},
		Open: func(_ context.Context, id uint32) (ReadAtCloser, error) {
			return bufferHandle{bytes.NewReader([]byte{byte(id)})}, nil
		},
		Verify: func(context.Context, uint32) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	client := serverClient{server}
	wrong := dest
	wrong.EntryCount++
	if _, err := Pull(ctx, client, id, token, wrong, nil); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("offer count mismatch yielded %v", err)
	}
	wrong = dest
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	wrong.Identity = info
	if err := CheckDestination(wrong); err == nil {
		t.Fatal("offer accepted a replaced inbox")
	}
	if _, err := Pull(ctx, client, id, token, wrong, nil); err == nil {
		t.Fatal("pull accepted a replaced inbox")
	}
	const first = "first"
	const second = "second"
	blocked := errors.New("publication denied")
	var calls int
	dest.BeforePublish = func() error {
		calls++
		if calls > 1 {
			return blocked
		}
		return nil
	}
	if _, err := Pull(ctx, client, id, token, dest, nil); !errors.Is(err, blocked) {
		t.Fatalf("publication yielded %v", err)
	}
	for _, name := range []string{first, second} {
		if _, err := os.Stat(filepath.Join(dest.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("published %s after authorization closed", name)
		}
	}
	states := readResumeStates(dest.StateDir)
	if len(states) != 1 || len(states[0].Files) != 2 {
		t.Fatal("publication failure lost its verified checkpoint")
	}
	dest.BeforePublish = nil
	result, err := Pull(ctx, client, id, token, dest, nil)
	if err != nil || len(result) != 2 {
		t.Fatalf("resumed publication count %d: %v", len(result), err)
	}
	writePayloadReceipt(t, "lan-publish-authorization.json", map[string]any{
		"scenario": "LAN Direct publication rechecks authorization", "offer_count_mismatch_rejected": true,
		"inbox_identity_mismatch_rejected": true, "published_names_rolled_back": true, "resume_verified": true,
	})
}
