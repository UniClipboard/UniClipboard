package landirect_test

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

type transportEvidence struct {
	Protocol                  string `json:"protocol"`
	ForwardSockets            int    `json:"forward_tcp_connections"`
	ForwardReplacementSockets int    `json:"same_offer_replacement_tcp_connections"`
	ReverseSockets            int    `json:"reverse_tcp_connections"`
	CertificatePins           string `json:"certificate_pins"`
	ReverseToken              string `json:"reverse_token"`
	LoopbackAddress           string `json:"loopback_address"`
}

func TestLANDirectTransportEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("set UNIC_LAN_E2E=1 on a host with a private LAN address")
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	forward, replacement := testTransportDirection(t, token, false)
	reverse, _ := testTransportDirection(t, token, true)
	report := transportEvidence{
		Protocol:                  "HTTP/2 over TLS 1.3 with peer pins",
		ForwardSockets:            forward,
		ForwardReplacementSockets: replacement,
		ReverseSockets:            reverse,
	}
	testInvalidTransportBinding(t, token, &report)
	t.Log("four independent TLS sockets, response bodies, and HTTP/2 trailers verified in each direction")
	t.Log("four replacement TLS sockets verified using the original forward offer")
	if dir := os.Getenv("UNIC_E2E_ARTIFACTS"); dir != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "lan-direct-transport.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func testLANEndpoints(t *testing.T) (sender, receiver *landirect.Endpoint) {
	t.Helper()
	sender, err := landirect.NewEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sender.Close() })
	receiver, err = landirect.NewEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = receiver.Close() })
	return sender, receiver
}

func testTransportDirection(t *testing.T, token string, reverse bool) (initial, replacement int) {
	t.Helper()
	sender, receiver := testLANEndpoints(t)
	transferID := wire.NewID()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var mu sync.Mutex
	connections := make(map[[32]byte]bool)
	countConnections := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(connections)
	}
	handler := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if req.TLS == nil || req.TLS.Version != tls.VersionTLS13 || req.ProtoMajor != 2 ||
			subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		// In reverse mode all four peer sockets use the same listener port.
		// TLS exporter values distinguish the individual connections.
		key, err := req.TLS.ExportKeyingMaterial("EXPORTER-unic-lan-test", nil, 32)
		if err != nil {
			rw.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		connections[sha256.Sum256(key)] = true
		mu.Unlock()
		rw.Header().Set("Trailer", "X-Chunk-Blake3")
		_, _ = io.WriteString(rw, "fixture bytes")
		rw.Header().Set("X-Chunk-Blake3", "fixture trailer")
	})
	senderPin, receiverPin := sender.Fingerprint(), receiver.Fingerprint()
	senderAddrs, receiverAddrs := sender.Addrs(), receiver.Addrs()
	serve := func() error { return sender.Serve(ctx, receiverPin, transferID, token, handler) }
	dial := func() (*landirect.Client, error) { return receiver.Dial(ctx, senderAddrs, senderPin) }
	if reverse {
		serve = func() error { return sender.ReverseServe(ctx, receiverAddrs, receiverPin, transferID, token, handler) }
		dial = func() (*landirect.Client, error) { return receiver.AcceptReverse(ctx, senderPin, transferID, token) }
	}
	testTransportGroup(ctx, t, token, serve, dial)
	initial = countConnections()
	if initial != 4 {
		t.Fatalf("got %d distinct initial TCP connections, want 4", initial)
	}
	if !reverse {
		// Both closures still use the original endpoints, certificate pins,
		// addresses, token, and transfer ID after the first set has closed.
		testTransportGroup(ctx, t, token, serve, dial)
		replacement = countConnections() - initial
		if replacement != 4 {
			t.Fatalf("got %d distinct replacement TCP connections, want 4", replacement)
		}
	}
	return initial, replacement
}

func testTransportGroup(ctx context.Context, t *testing.T, token string, serve func() error, dial func() (*landirect.Client, error)) {
	t.Helper()
	served := make(chan error, 1)
	go func() { served <- serve() }()
	client, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	for range 4 {
		testTransportRequest(ctx, t, client, token)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("LAN HTTP/2 server did not finish after the client closed")
	}
}

func testTransportRequest(ctx context.Context, t *testing.T, client *landirect.Client, token string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://lan-direct.example/verify", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "fixture bytes" || resp.Trailer.Get("X-Chunk-Blake3") != "fixture trailer" {
		t.Fatal("unexpected HTTP/2 status, body, or trailer")
	}
}

func testInvalidTransportBinding(t *testing.T, token string, report *transportEvidence) {
	t.Helper()
	sender, receiver := testLANEndpoints(t)
	transferID := wire.NewID()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("failed binding reached the handler")
	})
	ctxForward, stopForward := context.WithCancel(ctx)
	defer stopForward()
	served := make(chan error, 1)
	go func() { served <- sender.Serve(ctxForward, receiver.Fingerprint(), transferID, token, handler) }()
	if _, err := receiver.Dial(ctx, sender.Addrs(), receiver.Fingerprint()); !errors.Is(err, landirect.ErrUnreachable) {
		t.Fatal("incorrect certificate pin did not reject the connection")
	}
	report.CertificatePins = "wrong pin rejected"
	if _, err := receiver.Dial(ctx, []string{"127.0.0.1:1"}, sender.Fingerprint()); !errors.Is(err, landirect.ErrUnreachable) {
		t.Fatal("loopback address was eligible for LAN dial")
	}
	report.LoopbackAddress = "rejected"
	stopForward()
	if err := <-served; !errors.Is(err, landirect.ErrUnreachable) {
		t.Fatal("forward serving accepted an invalid candidate")
	}

	other := make([]byte, 32)
	other[0] = 1
	otherToken := base64.RawURLEncoding.EncodeToString(other)
	go func() {
		served <- sender.ReverseServe(ctx, receiver.Addrs(), receiver.Fingerprint(), transferID, otherToken, handler)
	}()
	if _, err := receiver.AcceptReverse(ctx, sender.Fingerprint(), transferID, token); !errors.Is(err, landirect.ErrUnreachable) {
		t.Fatal("incorrect reverse binding token did not reject the connection")
	}
	cancel()
	if err := <-served; err != nil && !errors.Is(err, landirect.ErrUnreachable) {
		t.Fatal("reverse serving returned an unexpected error")
	}
	report.ReverseToken = "wrong token rejected"
}
