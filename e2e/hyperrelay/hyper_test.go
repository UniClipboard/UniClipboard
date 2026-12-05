// Package hyperrelay exercises the client against a separate Go Hyper process.
// Set UNIC_HYPER_E2E_BIN to a built hyper-relay binary to run with local storage.
// For an isolated deployment, set UNIC_HYPER_E2E_ORIGIN and UNIC_HYPER_E2E_ACCESS_KEY.
package hyperrelay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const fixturePayload = "UniClipboard Hyper process acceptance\n"

type relayFixture struct {
	client    *relayclient.Client
	http      *http.Client
	sender    *identity.Identity
	owner     *identity.Identity
	mailbox   string
	accessKey string
	token     string
}

func TestHyperRelay(t *testing.T) {
	binary := os.Getenv("UNIC_HYPER_E2E_BIN")
	origin := os.Getenv("UNIC_HYPER_E2E_ORIGIN")
	if binary == "" && origin == "" {
		t.Skip("set UNIC_HYPER_E2E_BIN or UNIC_HYPER_E2E_ORIGIN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	t.Cleanup(cancel)
	rawClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	accessKey := os.Getenv("UNIC_HYPER_E2E_ACCESS_KEY")
	if binary != "" {
		if origin != "" {
			t.Fatal("select either a local binary or an isolated deployment")
		}
		accessKey = hex.EncodeToString(randomBytes(t, 32))
		origin = startHyper(ctx, t, rawClient, binary, accessKey)
		t.Log("PASS process readiness with a loopback S3 HTTP fixture")
	}

	heartbeats := make(heartbeatSignal, 1)
	fixture := newRelayFixture(ctx, t, rawClient, origin, accessKey, heartbeats)
	live := fixture.subscribe(ctx, t, "")
	select {
	case <-heartbeats:
		t.Log("PASS current-client WebSocket upgrade and text heartbeat")
	case <-live.done:
		t.Fatal("WebSocket ended before its text heartbeat")
	case <-ctx.Done():
		t.Fatal("WebSocket heartbeat deadline exceeded")
	}
	if maxBytes, observed := fixture.client.InlineMaxBytes(); !observed || maxBytes != 0 {
		t.Fatal("Go Hyper advertised inline storage")
	}
	sse := fixture.openSSE(ctx, t)
	scanner := bufio.NewScanner(sse)
	firstID := fixture.send(ctx, t)
	announced := live.next(ctx, t, "transfer_announced", firstID)
	lastLiveID := live.next(ctx, t, "chunk_ready", firstID).ID
	checkSSE(t, scanner, announced.ID, "transfer_announced")
	checkSSE(t, scanner, lastLiveID, "chunk_ready")
	fixture.receiveAndAck(ctx, t, announced)
	t.Log("PASS current-client live WebSocket events and legacy SSE")
	_ = sse.Close()
	live.stop(ctx, t)

	secondID := fixture.send(ctx, t)
	reconnected := fixture.subscribe(ctx, t, lastLiveID)
	announced = reconnected.next(ctx, t, "transfer_announced", secondID)
	_ = reconnected.next(ctx, t, "chunk_ready", secondID)
	fixture.receiveAndAck(ctx, t, announced)
	reconnected.stop(ctx, t)
	t.Log("PASS offline delivery and ordered Last-Event-ID replay")
}

func newRelayFixture(ctx context.Context, t *testing.T, rawClient *http.Client, origin, accessKey string, signal heartbeatSignal) relayFixture {
	t.Helper()
	client, err := relayclient.New(relayclient.Config{
		BaseURL: origin, AccessKey: accessKey, HTTPClient: rawClient, SSEClient: rawClient,
		HeartbeatInterval: 200 * time.Millisecond, HeartbeatTimeout: 2 * time.Second,
		Logger: slog.New(slog.NewTextHandler(signal, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	require(t, "construct the relay client", err)
	sender, err := identity.FromSeed(randomBytes(t, 32))
	require(t, "create the sender identity", err)
	owner, err := identity.FromSeed(randomBytes(t, 32))
	require(t, "create the receiver identity", err)
	mailbox, err := relaycrypto.DeriveMailboxID(client.Origin(), owner.Public())
	require(t, "derive the mailbox", err)
	token, err := relaycrypto.NewDeliveryToken()
	require(t, "create a delivery token", err)
	tokenHash := relaycrypto.TokenHash(token)
	require(t, "register the sender", client.RegisterSender(ctx, owner, mailbox, tokenHash, 1<<20))
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := client.RevokeSender(cleanupCtx, owner, mailbox, tokenHash); err != nil {
			t.Errorf("revoke the temporary sender: %s", safeError(err))
		}
	})
	return relayFixture{client: client, http: rawClient, sender: sender, owner: owner, mailbox: mailbox, accessKey: accessKey, token: token}
}

func (f relayFixture) send(ctx context.Context, t *testing.T) string {
	t.Helper()
	id := hex.EncodeToString(randomBytes(t, 16))
	cek := randomBytes(t, relaycrypto.CEKSize)
	cipher, err := relaycrypto.NewChunkCipher(cek, id, f.sender.DeviceID(), f.owner.DeviceID(), 1)
	require(t, "create the sender cipher", err)
	ciphertext, hash, err := cipher.SealChunk(0, []byte(fixturePayload))
	require(t, "encrypt the fixture", err)
	now := time.Now()
	envelope, err := relaycrypto.SealEnvelope(f.sender, relaycrypto.SealEnvelopeInput{
		RelayOrigin: f.client.Origin(), TransferID: id, RecipientPK: f.owner.Public(),
		CreatedMs: now.UnixMilli(), ExpiresMs: now.Add(2 * time.Minute).UnixMilli(),
		ChunkSize: len(fixturePayload), TotalChunks: 1, TotalCiphertextBytes: int64(len(ciphertext)),
		ChunkHashes: [][32]byte{hash}, CEK: cek,
	})
	require(t, "sign the sender envelope", err)
	created, err := f.client.CreateTransfer(ctx, f.mailbox, f.token, envelope, nil)
	require(t, "announce the transfer", err)
	if created.UploadMode != "presigned" || len(created.UploadURLs) != 1 {
		t.Fatal("expected exactly one presigned upload grant")
	}
	require(t, "upload and commit the encrypted object", f.client.UploadChunk(ctx, f.mailbox, f.token, id, 0, ciphertext, &created.UploadURLs[0]))
	return id
}

func (f relayFixture) receiveAndAck(ctx context.Context, t *testing.T, event relayclient.SSEEvent) {
	t.Helper()
	if event.Envelope == nil {
		t.Fatal("the receiver event omitted the transfer envelope")
	}
	verified, err := relaycrypto.VerifyEnvelope(f.client.Origin(), *event.Envelope, f.owner.DeviceID(), f.sender.Public(), time.Now())
	require(t, "verify the received envelope", err)
	cek, err := relaycrypto.OpenCEK(f.owner, f.client.Origin(), verified)
	require(t, "unwrap the received content key", err)
	cipher, err := relaycrypto.NewChunkCipher(cek, event.TransferID, f.sender.DeviceID(), f.owner.DeviceID(), 1)
	require(t, "create the receiver cipher", err)
	ciphertext, err := f.client.DownloadChunk(ctx, f.owner, f.mailbox, event.TransferID, 0, 1<<20)
	require(t, "download the encrypted object", err)
	plaintext, err := cipher.OpenChunk(0, ciphertext, verified.ChunkHashes[0])
	require(t, "verify and decrypt the receiver payload", err)
	digest := sha256.Sum256(plaintext)
	if digest != sha256.Sum256([]byte(fixturePayload)) {
		t.Fatal("receiver payload digest mismatch")
	}
	grant := f.downloadGrant(ctx, t, event.TransferID)
	require(t, "acknowledge the verified transfer", f.client.AckTransfer(ctx, f.owner, f.mailbox, event.TransferID))
	_, err = f.client.DownloadGrantedChunk(ctx, &grant, 1<<20)
	var relayErr *relayclient.Error
	if !errors.As(err, &relayErr) || relayErr.Status != http.StatusNotFound {
		t.Fatalf("the granted object did not return 404 after ACK: %s", safeError(err))
	}
	mailbox, err := f.client.ListTransfers(ctx, f.owner, f.mailbox)
	require(t, "check the acknowledged mailbox", err)
	if len(mailbox) != 0 {
		t.Fatal("the mailbox still contains a transfer after ACK")
	}
	t.Logf("PASS verified receiver SHA-256=%x and ACK removed the object and mailbox transfer", digest)
}

func (f relayFixture) downloadGrant(ctx context.Context, t *testing.T, id string) relayclient.PresignedDownload {
	t.Helper()
	path := "/v1/relay/mailboxes/" + f.mailbox + "/transfers/" + id + "/chunks/0"
	resp := f.ownerGet(ctx, t, path, "application/json")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("request a download grant: HTTP %d", resp.StatusCode)
	}
	var grant relayclient.PresignedDownload
	require(t, "decode the download grant", json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&grant))
	return grant
}

func (f relayFixture) ownerGet(ctx context.Context, t *testing.T, path, accept string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.client.Origin()+path, http.NoBody)
	require(t, "create the owner request", err)
	h, err := relaycrypto.SignOwnerAuth(f.owner, f.client.Origin(), req.Method, req.URL.RequestURI(), nil, time.Now(), "")
	require(t, "sign the owner request", err)
	req.Header.Set("X-Unic-PubKey", h.PubKey)
	req.Header.Set("X-Unic-Timestamp", h.Timestamp)
	req.Header.Set("X-Unic-Nonce", h.Nonce)
	req.Header.Set("X-Unic-Sig", h.Sig)
	req.Header.Set("X-Unic-Relay-Key", f.accessKey)
	req.Header.Set("Accept", accept)
	resp, err := f.http.Do(req)
	require(t, "send the owner request", err)
	return resp
}

func (f relayFixture) openSSE(ctx context.Context, t *testing.T) io.ReadCloser {
	t.Helper()
	resp := f.ownerGet(ctx, t, "/v1/relay/mailboxes/"+f.mailbox+"/events", "text/event-stream")
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("legacy SSE subscription failed with HTTP %d", resp.StatusCode)
	}
	return resp.Body
}

func checkSSE(t *testing.T, scanner *bufio.Scanner, id, event string) {
	t.Helper()
	for scanner.Scan() {
		data, found := strings.CutPrefix(scanner.Text(), "data: ")
		if !found {
			continue
		}
		var ev relayclient.SSEEvent
		require(t, "decode a legacy SSE event", json.Unmarshal([]byte(data), &ev))
		if ev.ID != id || ev.Event != event {
			t.Fatalf("legacy SSE did not match the WebSocket %s event", event)
		}
		return
	}
	t.Fatalf("legacy SSE ended before %s: %s", event, safeError(scanner.Err()))
}

type heartbeatSignal chan struct{}

func (signal heartbeatSignal) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("relay_step=sse_heartbeat")) {
		select {
		case signal <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

type subscription struct {
	events chan relayclient.SSEEvent
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

func (f relayFixture) subscribe(ctx context.Context, t *testing.T, after string) *subscription {
	t.Helper()
	streamCtx, cancel := context.WithCancel(ctx)
	sub := &subscription{events: make(chan relayclient.SSEEvent, 8), done: make(chan struct{}), cancel: cancel}
	t.Cleanup(cancel)
	ready := make(chan struct{})
	go func() {
		defer close(sub.done)
		sub.err = f.client.SubscribeEventsWithReady(streamCtx, f.owner, f.mailbox, after, func() { close(ready) }, func(event relayclient.SSEEvent) error {
			select {
			case sub.events <- event:
				return nil
			case <-streamCtx.Done():
				return streamCtx.Err()
			}
		})
	}()
	select {
	case <-ready:
		return sub
	case <-sub.done:
		t.Fatalf("mailbox WebSocket upgrade failed: %s", safeError(sub.err))
	case <-ctx.Done():
		t.Fatal("mailbox WebSocket upgrade exceeded its deadline")
	}
	return nil
}

func (sub *subscription) next(ctx context.Context, t *testing.T, name, id string) relayclient.SSEEvent {
	t.Helper()
	select {
	case ev := <-sub.events:
		if ev.Event != name || ev.TransferID != id || ev.ID == "" {
			t.Fatalf("WebSocket did not deliver the expected %s event in order", name)
		}
		return ev
	case <-sub.done:
		t.Fatalf("WebSocket closed before %s: %s", name, safeError(sub.err))
	case <-ctx.Done():
		t.Fatalf("WebSocket event deadline exceeded for %s", name)
	}
	return relayclient.SSEEvent{}
}

func (sub *subscription) stop(ctx context.Context, t *testing.T) {
	t.Helper()
	sub.cancel()
	select {
	case <-sub.done:
		if !errors.Is(sub.err, context.Canceled) {
			t.Fatalf("the subscription failed before cancellation: %s", safeError(sub.err))
		}
	case <-ctx.Done():
		t.Fatal("WebSocket close exceeded its deadline")
	}
}

func startHyper(ctx context.Context, t *testing.T, client *http.Client, binary, key string) string {
	t.Helper()
	storage := httptest.NewServer(&objectFixture{objects: make(map[string][]byte)})
	t.Cleanup(storage.Close)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require(t, "reserve a local Hyper port", err)
	addr := listener.Addr().String()
	require(t, "release the Hyper port", listener.Close())
	origin := "http://" + addr
	cmd := exec.CommandContext(ctx, binary)
	cmd.Env = []string{
		"HYPER_ADDR=" + addr, "HYPER_ORIGIN=" + origin, "RELAY_ACCESS_KEY=" + key,
		"S3_ENDPOINT=" + storage.URL, "S3_REGION=us-east-1", "S3_BUCKET=hyper-e2e",
		"S3_ACCESS_KEY_ID=hyper-e2e", "S3_SECRET_ACCESS_KEY=" + hex.EncodeToString(randomBytes(t, 32)),
		"S3_FORCE_PATH_STYLE=true",
	}
	require(t, "start the Go Hyper process", cmd.Start())
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		killErr := cmd.Process.Kill()
		waitErr := <-exited
		if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			t.Errorf("stop Go Hyper: %s", safeError(killErr))
		}
		if errors.Is(killErr, os.ErrProcessDone) && waitErr != nil && ctx.Err() == nil && !t.Failed() {
			t.Errorf("Go Hyper exited before teardown: %s", safeError(waitErr))
		}
	})
	readyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, reqErr := http.NewRequestWithContext(readyCtx, http.MethodGet, origin+"/healthz", http.NoBody)
		require(t, "create the Hyper readiness request", reqErr)
		resp, healthErr := client.Do(req)
		if healthErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return origin
			}
		}
		select {
		case err := <-exited:
			exited <- err
			t.Fatalf("Go Hyper exited before readiness: %s", safeError(err))
		case <-readyCtx.Done():
			t.Fatal("Go Hyper readiness deadline exceeded")
		case <-ticker.C:
		}
	}
}

type objectFixture struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (f *objectFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Unic-Relay-Key") != "" || r.Header.Get("X-Unic-Sig") != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodPut {
		query := r.URL.Query()
		if r.Header.Get("Authorization") != "" || query.Get("X-Amz-Signature") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	} else if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	switch r.Method {
	case http.MethodPut:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.objects[path] = body
		w.WriteHeader(http.StatusOK)
	case http.MethodHead, http.MethodGet:
		body, found := f.objects[path]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	case http.MethodDelete:
		delete(f.objects, path)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func randomBytes(t *testing.T, size int) []byte {
	t.Helper()
	data := make([]byte, size)
	_, err := rand.Read(data)
	require(t, "generate synthetic fixture bytes", err)
	return data
}

func require(t *testing.T, operation string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %s", operation, safeError(err))
	}
}

func safeError(err error) string {
	var relayErr *relayclient.Error
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return "no error"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &relayErr):
		return relayErr.Error()
	case errors.As(err, &exitErr):
		return "process exit code " + strconv.Itoa(exitErr.ExitCode())
	default:
		return "unexpected error"
	}
}
