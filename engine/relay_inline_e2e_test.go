package engine_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/logarchive"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/sourceapp"
)

type inlineE2EProxy struct {
	mu                      sync.Mutex
	srv                     *relayserver.Server
	advertisedTTL           string
	signedMillis            atomic.Int64
	healthChecks            atomic.Int64
	stripCapHeader          bool
	stripSubIDHeader        bool
	rejectInlineAsLegacy    bool
	rejectInlineStatus      int
	rejectInlineBody        string
	dropNextAnnounceSSE     bool
	droppedAnnounceTransfer string
	corruptNextInlineSSE    bool
	raceCatchUpWithAnnounce bool
	chunkGetDelay           time.Duration
	listObservedCh          chan struct{}
	lastInlineTransferID    string
	lastJSONTransferID      string

	s3Puts           atomic.Int32
	s3Gets           atomic.Int32
	s3Deletes        atomic.Int32
	inlineCreateReqs atomic.Int32
	jsonCreateReqs   atomic.Int32
	chunkDirectGets  atomic.Int32
	deleteEventReqs  atomic.Int32
	sseOpened        atomic.Int32
	sseActive        atomic.Int32
	mailboxLists     atomic.Int32
}

func (p *inlineE2EProxy) resetCounts() {
	p.s3Puts.Store(0)
	p.s3Gets.Store(0)
	p.s3Deletes.Store(0)
	p.inlineCreateReqs.Store(0)
	p.jsonCreateReqs.Store(0)
	p.chunkDirectGets.Store(0)
	p.deleteEventReqs.Store(0)
}

func (p *inlineE2EProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		p.healthChecks.Add(1)
	}
	if p.advertisedTTL != "" && (strings.HasPrefix(r.URL.Path, "/v1/relay/mailboxes/") || r.URL.Path == "/healthz") {
		w.Header().Set("X-Unic-Relay-TTL", p.advertisedTTL)
	}
	if strings.HasPrefix(r.URL.Path, "/_s3/") {
		switch r.Method {
		case http.MethodPut:
			p.s3Puts.Add(1)
		case http.MethodGet:
			p.s3Gets.Add(1)
		case http.MethodDelete:
			p.s3Deletes.Add(1)
		}
		p.srv.ServeHTTP(w, r)
		return
	}

	p.mu.Lock()
	stripCap := p.stripCapHeader
	rejectLegacy := p.rejectInlineAsLegacy
	rejectStatus := p.rejectInlineStatus
	rejectBody := p.rejectInlineBody
	chunkDelay := p.chunkGetDelay
	p.mu.Unlock()

	isCreate := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers")
	isList := r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/transfers")
	isEvents := r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events")
	isDeleteEvents := r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/events")
	isChunkGet := r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/chunks/0")

	if isDeleteEvents {
		p.deleteEventReqs.Add(1)
	}

	if isCreate {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, relaycrypto.InlineContentType) {
			p.inlineCreateReqs.Add(1)
			if env, _, derr := relaycrypto.DecodeSingleFrame(body); derr == nil {
				p.mu.Lock()
				p.lastInlineTransferID = env.TransferID
				p.mu.Unlock()
			}
			if rejectStatus == http.StatusOK {
				if r.Header.Get("X-Unic-Relay-Accept-Direct") != "1" {
					http.Error(w, "direct response not negotiated", http.StatusBadRequest)
					return
				}
				w.Header().Set(relaycrypto.InlineCapabilityHeader, "65536")
			}
			if rejectStatus > 0 {
				if strings.HasPrefix(strings.TrimSpace(rejectBody), "{") {
					w.Header().Set("Content-Type", "application/json")
				}
				w.WriteHeader(rejectStatus)
				_, _ = w.Write([]byte(rejectBody))
				return
			}
			if rejectLegacy {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_json"}`))
				return
			}
		} else {
			var env struct {
				TransferID string `json:"transfer_id"`
			}
			if json.Unmarshal(body, &env) == nil && env.TransferID != "" {
				p.mu.Lock()
				p.lastJSONTransferID = env.TransferID
				p.mu.Unlock()
			}
			p.jsonCreateReqs.Add(1)
		}
	}

	if isEvents {
		iw := &inlineSSEInterceptWriter{
			ResponseWriter: w,
			proxy:          p,
		}
		p.sseActive.Add(1)
		defer p.sseActive.Add(-1)
		p.srv.ServeHTTP(iw, r)
		return
	}

	if isChunkGet {
		if chunkDelay > 0 {
			time.Sleep(chunkDelay)
		}
		rec := httptest.NewRecorder()
		p.srv.ServeHTTP(rec, r)
		if stripCap {
			rec.Header().Del(relaycrypto.InlineCapabilityHeader)
		}
		if rec.Code == http.StatusOK && strings.HasPrefix(strings.ToLower(rec.Header().Get("Content-Type")), "application/octet-stream") {
			p.chunkDirectGets.Add(1)
		}
		for k, vs := range rec.Header() {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
		return
	}

	if !stripCap {
		p.srv.ServeHTTP(w, r)
		if isList {
			p.mailboxLists.Add(1)
			p.mu.Lock()
			ch := p.listObservedCh
			p.mu.Unlock()
			if ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		}
		return
	}
	rec := httptest.NewRecorder()
	p.srv.ServeHTTP(rec, r)
	rec.Header().Del(relaycrypto.InlineCapabilityHeader)
	for k, vs := range rec.Header() {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func newInlineE2EProxy(cfg relayserver.Config) (*relayserver.Server, *inlineE2EProxy) {
	proxy := &inlineE2EProxy{}
	cfg.EventFrameHook = proxy.interceptEventFrame
	srv := relayserver.New(cfg)
	proxy.srv = srv
	return srv, proxy
}

func (p *inlineE2EProxy) interceptEventFrame(_ *http.Request, ev relayserver.SSEEvent, raw []byte, send func([]byte) bool) ([]byte, bool) {
	if ev.Event != "transfer_announced" {
		return raw, false
	}
	if ev.Envelope != nil {
		p.signedMillis.Store(ev.Envelope.ExpiresMs - ev.Envelope.CreatedMs)
	}
	p.mu.Lock()
	if p.droppedAnnounceTransfer != "" && ev.TransferID == p.droppedAnnounceTransfer {
		p.mu.Unlock()
		// Skip the replay while keeping the reconnected stream open for later transfers.
		return nil, false
	}
	drop := p.dropNextAnnounceSSE && ev.InlineChunk != ""
	corrupt := p.corruptNextInlineSSE
	raceCatchUp := p.raceCatchUpWithAnnounce
	var listCh chan struct{}
	if raceCatchUp {
		listCh = make(chan struct{}, 4)
		p.listObservedCh = listCh
	}
	if drop {
		p.dropNextAnnounceSSE = false
		p.droppedAnnounceTransfer = ev.TransferID
	}
	if corrupt {
		p.corruptNextInlineSSE = false
	}
	p.mu.Unlock()

	if raceCatchUp {
		// Inject a synthetic chunk_ready for an unknown transfer to force pollPending concurrently
		// with releasing transfer_announced on the live WebSocket stream.
		trigger := []byte(`{"id":"0","event":"chunk_ready","data":{"transfer_id":"catchup-race-trigger","chunk_index":0}}`)
		if !send(trigger) {
			return nil, true
		}
		select {
		case <-listCh:
		case <-time.After(1 * time.Second):
		}
	}

	if drop {
		// Close the live stream before delivering the inline announcement.
		return nil, true
	}
	if corrupt {
		var frame struct {
			ID    string                     `json:"id"`
			Event string                     `json:"event"`
			Data  map[string]json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &frame) == nil {
			if rawB64, has := frame.Data["inline_chunk_b64"]; has {
				var b64Str string
				if json.Unmarshal(rawB64, &b64Str) == nil {
					rawCT, err := base64.RawURLEncoding.DecodeString(b64Str)
					if err == nil && len(rawCT) > 0 {
						rawCT[0] ^= 0xff
						corruptB64, _ := json.Marshal(base64.RawURLEncoding.EncodeToString(rawCT))
						frame.Data["inline_chunk_b64"] = corruptB64
						if encoded, merr := json.Marshal(frame); merr == nil {
							return encoded, false
						}
					}
				}
			}
		}
	}
	return raw, false
}

type inlineSSEInterceptWriter struct {
	http.ResponseWriter
	proxy  *inlineE2EProxy
	opened bool
}

func (w *inlineSSEInterceptWriter) Header() http.Header { return w.ResponseWriter.Header() }

func (w *inlineSSEInterceptWriter) stripHeaders() {
	w.proxy.mu.Lock()
	stripCap := w.proxy.stripCapHeader
	stripSubID := w.proxy.stripSubIDHeader
	w.proxy.mu.Unlock()
	if stripCap {
		w.ResponseWriter.Header().Del(relaycrypto.InlineCapabilityHeader)
	}
	if stripSubID {
		w.ResponseWriter.Header().Del(relaycrypto.InlineSubscriptionHeader)
	}
}

func (w *inlineSSEInterceptWriter) WriteHeader(code int) {
	w.stripHeaders()
	w.ResponseWriter.WriteHeader(code)
}

func (w *inlineSSEInterceptWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.stripHeaders()
	conn, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil && !w.opened {
		w.opened = true
		w.proxy.sseOpened.Add(1)
	}
	return conn, rw, err
}

func (w *inlineSSEInterceptWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
	if !w.opened {
		w.opened = true
		w.proxy.sseOpened.Add(1)
	}
}

func makeSmallPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 17), G: uint8(y * 31), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func waitForHistoryText(t *testing.T, eng *engine.Engine, senderID, wantText string, wantCount int) engineapi.HistoryID {
	t.Helper()
	return waitForHistoryTextWithin(t, eng, senderID, wantText, wantCount, 5*time.Second)
}

func waitForHistoryTextWithin(t *testing.T, eng *engine.Engine, senderID, wantText string, wantCount int, timeout time.Duration) engineapi.HistoryID {
	t.Helper()
	ctx := context.Background()
	wantSum := sha256.Sum256([]byte(wantText))
	var historyID engineapi.HistoryID
	waitUntil(t, timeout, "receiver history "+wantText[:min(len(wantText), 16)], func() bool {
		page, err := eng.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
		if err != nil || len(page.Items) != wantCount {
			return false
		}
		for _, it := range page.Items {
			if it.Origin.Kind != engineapi.OriginKindRemoteDevice || it.Origin.DeviceID != engineapi.DeviceID(senderID) || it.Kind != engineapi.HistoryText {
				continue
			}
			ret, rerr := eng.RetainHistoryContent(ctx, it.ID)
			if rerr != nil || len(ret.Content.Parts) == 0 {
				continue
			}
			rc, oerr := eng.ReadContent(ctx, ret.LeaseID, ret.Content.Parts[0].ID)
			if oerr != nil {
				_ = eng.ReleaseContent(ctx, ret.LeaseID)
				continue
			}
			got, _ := io.ReadAll(rc)
			_ = rc.Close()
			_ = eng.ReleaseContent(ctx, ret.LeaseID)
			if sha256.Sum256(got) == wantSum {
				historyID = it.ID
				return true
			}
		}
		return false
	})
	return historyID
}

func verifyInlineReceiveAudit(t *testing.T, receiver *engine.Engine, historyID engineapi.HistoryID, mode engineapi.DeliveryMode) *engineapi.AuditReceiveTransfer {
	t.Helper()
	ctx := context.Background()
	if err := receiver.FlushAudit(ctx); err != nil {
		t.Fatal(err)
	}
	page, err := receiver.ListAuditTraces(ctx, engineapi.AuditListQuery{HistoryID: string(historyID), Origin: "remote"})
	if err != nil || len(page.Traces) != 1 {
		t.Fatalf("expected one receive audit trace: count=%d, error=%v", len(page.Traces), err)
	}
	detail, found, err := receiver.GetAuditTrace(ctx, page.Traces[0].TraceID)
	if err != nil || !found {
		t.Fatalf("receive trace detail unavailable: %v", err)
	}
	for _, step := range detail.Steps {
		if step.Type == "receive.admitted" && step.Meta != nil {
			transfer := step.Meta.ReceiveTransfer
			if transfer == nil || transfer.Route != string(engineapi.RouteRelay) || transfer.DeliveryMode != string(mode) ||
				transfer.P2P != nil || transfer.Relay == nil || transfer.Relay.Chunks == nil || *transfer.Relay.Chunks != 1 ||
				transfer.Relay.Bytes <= 0 || (transfer.Relay.DurationMs != nil) != (mode == engineapi.DeliveryCatchup) {
				t.Fatalf("unexpected Relay receive evidence for %s: %+v", mode, transfer)
			}
			return transfer
		}
	}
	t.Fatal("receive trace missing the admission step")
	return nil
}

func TestRelayShortTextInlineE2E(t *testing.T) {
	ctx := context.Background()
	const retention = 30 * 24 * time.Hour
	srv, proxy := newInlineE2EProxy(relayserver.Config{
		MaxTTL:           retention,
		MaxTransferBytes: relaycrypto.DefaultInlineMaxBytes * 20, // >= 1 MiB
		InlineMaxBytes:   relaycrypto.DefaultInlineMaxBytes,
	})
	proxy.advertisedTTL = strconv.FormatInt(int64(retention/time.Second), 10)
	ts := httptest.NewServer(proxy)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)

	diagDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := observability.Default()
	cfg.Logging.Level = "debug"
	cfg.Telemetry.Enabled = false
	diagnostics := observability.New(observability.Options{Dir: diagDir, Config: cfg, ServiceName: "unicd"})
	t.Cleanup(func() { diagnostics.Close(ctx) })

	phoneTr, macTr := newToggleTransport(), newToggleTransport()
	phone := startRelayTestEngineWithPlugin(t, "PhoneInline", ts.URL, true, 10<<20, tailcat.NewOn(phoneTr), engine.Options{
		DataDir: diagDir,
		Logger:  diagnostics.Logger(),
	})
	mac := startRelayTestEngine(t, "MacInline", ts.URL, true, 10<<20, macTr)
	phoneID, macID := pairAndConnect(t, phone, mac)

	// Both peers register a sender. A pending reverse registration would
	// otherwise be counted as a Relay request during the P2P measurement.
	routeReady := func(e *engine.Engine) bool {
		ds, err := e.ListDevices(ctx)
		return err == nil && len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].RelayRouteReady
	}
	waitUntil(t, 5*time.Second, "both relay routes, live SSE and startup mailbox scans", func() bool {
		return routeReady(phone) && routeReady(mac) && proxy.sseOpened.Load() >= 2 && proxy.mailboxLists.Load() >= 4
	})

	// 1. P2P online: zero relay requests.
	reqBeforeP2P := srv.RequestCount()
	sendP2PLease, err := phone.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{MIME: engine.MimeText, Size: 11, Reader: strings.NewReader("p2p-primary")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p2pRes, err := phone.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "inline-e2e-p2p",
		LeaseID:   sendP2PLease.LeaseID,
		DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(macID)},
	})
	if err != nil || p2pRes.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("p2p commit: %+v err=%v", p2pRes, err)
	}
	waitUntil(t, 5*time.Second, "p2p sent", func() bool {
		op, err := phone.GetOperation(ctx, p2pRes.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1 && op.Targets[0].State == engineapi.TargetSent && op.Targets[0].TransportRoute == engineapi.RouteP2P
	})
	if srv.RequestCount() != reqBeforeP2P {
		t.Fatalf("expected 0 new relay requests on P2P send, delta=%d", srv.RequestCount()-reqBeforeP2P)
	}
	waitForHistoryText(t, mac, phoneID, "p2p-primary", 1)

	// Block P2P so relay runs with zero-wait fallback.
	phoneTr.SetBlocked(true)
	macTr.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p disconnected", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].Connection != engineapi.Connected
	})

	// 2. Online short text + SourceApplication icon -> ZERO S3 PUT/GET/DELETE calls!
	proxy.resetCounts()
	const privateSecretText = "inline-secret-clipboard-marker-alpha"
	iconBytes := makeSmallPNG(t, 32, 32)
	leaseInline, err := phone.ImportContent(ctx, engineapi.ContentInput{
		SourceApplication: &sourceapp.Application{
			Platform:    "darwin",
			Identifier:  "com.example.Notes",
			Name:        "Notes",
			Attribution: "foreground",
			IconPNG:     iconBytes,
		},
		Representations: []engineapi.RepresentationInput{{
			MIME:   engine.MimeText,
			Size:   int64(len(privateSecretText)),
			Reader: strings.NewReader(privateSecretText),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resInline, err := phone.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "inline-e2e-online",
		LeaseID:   leaseInline.LeaseID,
		DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(macID)},
	})
	if err != nil || resInline.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("inline commit: %+v err=%v", resInline, err)
	}
	waitUntil(t, 5*time.Second, "inline op sent", func() bool {
		op, err := phone.GetOperation(ctx, resInline.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1 &&
			op.Targets[0].State == engineapi.TargetSent &&
			op.Targets[0].ReceiptStage == engineapi.ReceiptStageRelayStored &&
			op.Targets[0].TransportRoute == engineapi.RouteRelay
	})
	inlineHistoryID := waitForHistoryText(t, mac, phoneID, privateSecretText, 2)
	waitUntil(t, 5*time.Second, "inline ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.s3Puts.Load() != 0 || proxy.s3Gets.Load() != 0 || proxy.s3Deletes.Load() != 0 || proxy.inlineCreateReqs.Load() != 1 || proxy.chunkDirectGets.Load() != 0 {
		t.Fatalf("online inline expected 0 S3 ops & 1 inline create & 0 chunk GETs; got put=%d get=%d del=%d inline=%d directGet=%d",
			proxy.s3Puts.Load(), proxy.s3Gets.Load(), proxy.s3Deletes.Load(), proxy.inlineCreateReqs.Load(), proxy.chunkDirectGets.Load())
	}
	signedMillis, healthChecks := proxy.signedMillis.Load(), proxy.healthChecks.Load()
	if signedMillis != retention.Milliseconds() || healthChecks != 0 {
		t.Fatalf("signed lifetime = %d ms, health probes = %d", signedMillis, healthChecks)
	}
	inlineAudit := verifyInlineReceiveAudit(t, mac, inlineHistoryID, engineapi.DeliveryLive)

	// 3. Disconnected catch-up after successful inline commit -> 0 S3 ops, uses GET /chunks/0 direct octet-stream!
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.dropNextAnnounceSSE = true
	proxy.mu.Unlock()
	const catchUpText = "inline-secret-catch-up-after-commit"
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-catchup", catchUpText, engineapi.TargetSent)
	catchupHistoryID := waitForHistoryText(t, mac, phoneID, catchUpText, 3)
	waitUntil(t, 5*time.Second, "catch-up ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.s3Puts.Load() != 0 || proxy.s3Gets.Load() != 0 || proxy.s3Deletes.Load() != 0 || proxy.inlineCreateReqs.Load() != 1 || proxy.chunkDirectGets.Load() != 1 {
		t.Fatalf("catch-up expected 0 S3 ops, 1 inline create and 1 direct chunk GET; got put=%d get=%d del=%d inline=%d directGet=%d",
			proxy.s3Puts.Load(), proxy.s3Gets.Load(), proxy.s3Deletes.Load(), proxy.inlineCreateReqs.Load(), proxy.chunkDirectGets.Load())
	}
	proxy.mu.Lock()
	droppedCatchup := proxy.droppedAnnounceTransfer != "" && proxy.droppedAnnounceTransfer == proxy.lastInlineTransferID
	proxy.mu.Unlock()
	if !droppedCatchup {
		t.Fatal("expected the connection to drop before the catch-up transfer announcement")
	}
	catchupAudit := verifyInlineReceiveAudit(t, mac, catchupHistoryID, engineapi.DeliveryCatchup)

	// 4. Corrupted SSE inline_chunk_b64 -> falls back seamlessly to GET /chunks/0 direct octet-stream (0 S3 ops)!
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.corruptNextInlineSSE = true
	proxy.mu.Unlock()
	const corruptFallbackText = "inline-secret-corrupt-sse-fallback"
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-corrupt", corruptFallbackText, engineapi.TargetSent)
	waitForHistoryText(t, mac, phoneID, corruptFallbackText, 4)
	waitUntil(t, 5*time.Second, "corrupt fallback ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.s3Puts.Load() != 0 || proxy.s3Gets.Load() != 0 || proxy.s3Deletes.Load() != 0 || proxy.chunkDirectGets.Load() != 1 {
		t.Fatalf("corrupt SSE fallback expected 0 S3 ops and 1 direct chunk GET; got put=%d get=%d del=%d directGet=%d",
			proxy.s3Puts.Load(), proxy.s3Gets.Load(), proxy.s3Deletes.Load(), proxy.chunkDirectGets.Load())
	}

	// 5. Image (PNG) must use presigned S3 (never inline)!
	proxy.resetCounts()
	pngBytes := makeSmallPNG(t, 16, 16)
	leaseImg, err := phone.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{MIME: engine.MimePNG, Size: int64(len(pngBytes)), Reader: bytes.NewReader(pngBytes)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resImg, err := phone.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "inline-e2e-image",
		LeaseID:   leaseImg.LeaseID,
		DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(macID)},
	})
	if err != nil || resImg.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("image commit: %+v err=%v", resImg, err)
	}
	waitUntil(t, 5*time.Second, "image sent", func() bool {
		op, err := phone.GetOperation(ctx, resImg.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1 && op.Targets[0].State == engineapi.TargetSent
	})
	waitUntil(t, 5*time.Second, "image received on Mac", func() bool {
		page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
		return err == nil && len(page.Items) == 5
	})
	waitUntil(t, 5*time.Second, "image ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.inlineCreateReqs.Load() != 0 || proxy.s3Puts.Load() != 1 || proxy.s3Gets.Load() != 1 {
		t.Fatalf("image expected S3 presigned path (inline=0, put=1, get=1), got inline=%d put=%d get=%d",
			proxy.inlineCreateReqs.Load(), proxy.s3Puts.Load(), proxy.s3Gets.Load())
	}

	// 6. > 64 KiB text must use presigned S3 (never inline)!
	proxy.resetCounts()
	bigText := strings.Repeat("A", 70*1024)
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-bigtext", bigText, engineapi.TargetSent)
	waitForHistoryText(t, mac, phoneID, bigText, 6)
	waitUntil(t, 5*time.Second, "big text ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.inlineCreateReqs.Load() != 0 || proxy.s3Puts.Load() != 1 || proxy.s3Gets.Load() != 1 {
		t.Fatalf(">64KiB text expected S3 presigned path (inline=0, put=1, get=1), got inline=%d put=%d get=%d",
			proxy.inlineCreateReqs.Load(), proxy.s3Puts.Load(), proxy.s3Gets.Load())
	}

	// 6b. Single .txt PartFile must use presigned S3 (never inline)!
	proxy.resetCounts()
	txtFileBytes := []byte("hello-file-must-use-s3")
	txtFilePath := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(txtFilePath, txtFileBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	leaseFile, err := phone.ImportContent(ctx, engineapi.ContentInput{
		Files: []engineapi.FileInput{{Name: "note.txt", Size: int64(len(txtFileBytes)), Source: &memFileSource{path: txtFilePath, size: int64(len(txtFileBytes))}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resFile, err := phone.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "inline-e2e-txtfile",
		LeaseID:   leaseFile.LeaseID,
		DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(macID)},
	})
	if err != nil || resFile.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("txt file commit: %+v err=%v", resFile, err)
	}
	waitUntil(t, 5*time.Second, "txt file sent", func() bool {
		op, err := phone.GetOperation(ctx, resFile.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1 && op.Targets[0].State == engineapi.TargetSent
	})
	waitUntil(t, 5*time.Second, "txt file received on Mac", func() bool {
		page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
		return err == nil && len(page.Items) == 7
	})
	waitUntil(t, 5*time.Second, "txt file ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.inlineCreateReqs.Load() != 0 || proxy.s3Puts.Load() != 1 || proxy.s3Gets.Load() != 1 {
		t.Fatalf(".txt PartFile expected S3 presigned path (inline=0, put=1, get=1), got inline=%d put=%d get=%d",
			proxy.inlineCreateReqs.Load(), proxy.s3Puts.Load(), proxy.s3Gets.Load())
	}

	// 6c. Ambiguous / non-invalid_json 400 (empty, non-JSON, other JSON error), 403, and 500
	// without capability header MUST NOT resend a second POST /transfers or disable inline cache.
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"empty-400", http.StatusBadRequest, ""},
		{"plain-400", http.StatusBadRequest, "bad request"},
		{"other-json-400", http.StatusBadRequest, `{"error":"invalid_body"}`},
		{"empty-json-400", http.StatusBadRequest, `{}`},
		{"auth-403", http.StatusForbidden, `{"error":"forbidden"}`},
		{"server-500", http.StatusInternalServerError, `{"error":"internal_error"}`},
	} {
		proxy.resetCounts()
		proxy.mu.Lock()
		proxy.stripCapHeader = true
		proxy.rejectInlineStatus = tc.status
		proxy.rejectInlineBody = tc.body
		proxy.mu.Unlock()
		sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-ambiguous-"+tc.name, "no-resend-"+tc.name, engineapi.TargetFailed)
		if proxy.inlineCreateReqs.Load() != 1 || proxy.jsonCreateReqs.Load() != 0 || proxy.s3Puts.Load() != 0 {
			t.Fatalf("%s MUST NOT fallback/resend create: got inline=%d json=%d put=%d",
				tc.name, proxy.inlineCreateReqs.Load(), proxy.jsonCreateReqs.Load(), proxy.s3Puts.Load())
		}
	}

	// 7. Stale-cache legacy server rollback: strip capability header & return 400 invalid_json on inline frame ->
	// cold stale cache downgrades with 1 retry (same transfer_id) to presigned; warm send uses 0 inline probes!
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.stripCapHeader = true
	proxy.rejectInlineStatus = 0
	proxy.rejectInlineBody = ""
	proxy.rejectInlineAsLegacy = true
	proxy.lastInlineTransferID = ""
	proxy.lastJSONTransferID = ""
	proxy.mu.Unlock()
	const legacySrvText1 = "inline-secret-legacy-srv-cold-downgrade"
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-legsrv-1", legacySrvText1, engineapi.TargetSent)
	waitForHistoryText(t, mac, phoneID, legacySrvText1, 8)
	waitUntil(t, 5*time.Second, "legacy srv 1 ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	proxy.mu.Lock()
	inlineTID, jsonTID := proxy.lastInlineTransferID, proxy.lastJSONTransferID
	proxy.mu.Unlock()
	if inlineTID == "" || inlineTID != jsonTID {
		t.Fatalf("legacy 400 invalid_json fallback must reuse transfer_id: inline=%q json=%q", inlineTID, jsonTID)
	}
	if proxy.inlineCreateReqs.Load() != 1 || proxy.jsonCreateReqs.Load() != 1 || proxy.s3Puts.Load() != 1 {
		t.Fatalf("stale-cache legacy server expected 1 inline probe + 1 JSON fallback + 1 S3 PUT; got inline=%d json=%d put=%d",
			proxy.inlineCreateReqs.Load(), proxy.jsonCreateReqs.Load(), proxy.s3Puts.Load())
	}

	proxy.resetCounts()
	const legacySrvText2 = "inline-secret-legacy-srv-warm"
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-legsrv-2", legacySrvText2, engineapi.TargetSent)
	waitForHistoryText(t, mac, phoneID, legacySrvText2, 9)
	waitUntil(t, 5*time.Second, "legacy srv 2 ack cleaned", func() bool { return srv.ActiveTransferCount() == 0 })
	if proxy.inlineCreateReqs.Load() != 0 || proxy.jsonCreateReqs.Load() != 1 || proxy.s3Puts.Load() != 1 {
		t.Fatalf("warm legacy server expected 0 inline probes + 1 JSON + 1 S3 PUT; got inline=%d json=%d put=%d",
			proxy.inlineCreateReqs.Load(), proxy.jsonCreateReqs.Load(), proxy.s3Puts.Load())
	}

	// 7b. UnpairDevice revokes sender token; subsequent short text fails cleanly.
	dsB, _ := mac.ListDevices(ctx)
	var phoneDev engineapi.Device
	for _, d := range dsB {
		if d.ID == phoneID {
			phoneDev = d
		}
	}
	if err := mac.UnpairDevice(ctx, engineapi.UnpairDeviceRequest{ID: phoneDev.ID, ExpectedRevision: phoneDev.Revision}); err != nil {
		t.Fatalf("UnpairDevice: %v", err)
	}
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-unpaired", "after-unpair-inline", engineapi.TargetFailed)

	// 8. Debug log redaction: no plaintext, tokens, or mailbox IDs in exported logs.
	flushCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !diagnostics.FlushLocal(flushCtx) {
		t.Fatal("local log flush timed out")
	}
	archivePath, err := logarchive.Export(ctx, diagDir, filepath.Join(t.ArtifactDir(), "relay-short-text-inline-logs.zip"), "unicd", nil)
	if err != nil {
		t.Fatal(err)
	}
	records := readRelayDiagnosticArchive(t, archivePath, "sync.relay_send",
		privateSecretText, catchUpText, corruptFallbackText, legacySrvText1, legacySrvText2, phoneID, macID, ts.URL)

	modes := map[string]bool{}
	for _, record := range records {
		if record["relay_step"] == "transfer_create" {
			modes[record["inline_result"]] = true
		}
	}
	if !modes["inline"] {
		t.Fatal("missing inline outcome in exported send diagnostics")
	}

	// Write machine-readable E2E receipt.
	receipt := map[string]any{
		"scenario":                    "short_text_inline_e2e",
		"signed_lifetime_ms":          signedMillis,
		"warm_health_checks":          healthChecks,
		"online_zero_s3_verified":     true,
		"catchup_zero_s3_verified":    true,
		"inline_receive_audit":        inlineAudit,
		"catchup_receive_audit":       catchupAudit,
		"corrupt_fallback_verified":   true,
		"image_presigned_verified":    true,
		"oversize_presigned_verified": true,
		"legacy_server_downgrade":     true,
		"p2p_priority_verified":       true,
		"logs_redacted":               true,
		"server_url_scheme":           func() string { u, _ := url.Parse(ts.URL); return u.Scheme }(),
	}
	receiptBytes, _ := json.MarshalIndent(receipt, "", "  ")
	receiptPath := filepath.Join(t.ArtifactDir(), "relay-short-text-inline.json")
	if err := os.WriteFile(receiptPath, append(receiptBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("verification receipt: %s", receiptPath)
}

func TestRelayShortTextLegacySubscriberDowngradeE2E(t *testing.T) {
	ctx := context.Background()
	srv, proxy := newInlineE2EProxy(relayserver.Config{
		MaxTransferBytes: relaycrypto.DefaultInlineMaxBytes * 20,
		InlineMaxBytes:   relaycrypto.DefaultInlineMaxBytes,
	})
	ts := httptest.NewServer(proxy)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)

	phoneTr, macTr := newToggleTransport(), newToggleTransport()
	phone := startRelayTestEngine(t, "PhoneLegSub", ts.URL, true, 10<<20, phoneTr)
	mac := startRelayTestEngine(t, "MacLegSub", ts.URL, true, 10<<20, macTr)
	phoneID, macID := pairAndConnect(t, phone, mac)

	waitUntil(t, 5*time.Second, "relay route and live SSE", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 &&
			ds[0].Bindings[0].RelayRouteReady && proxy.sseOpened.Load() >= 2
	})

	// Simulate an offline/disconnected receiver by closing Mac before Phone sends -> must downgrade to presigned S3!
	phoneTr.SetBlocked(true)
	macTr.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p disconnected", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].Connection != engineapi.Connected
	})

	if err := mac.Close(ctx); err != nil {
		t.Fatalf("close mac: %v", err)
	}
	waitUntil(t, 5*time.Second, "mac SSE disconnected", func() bool {
		return proxy.sseActive.Load() == 1
	})

	proxy.resetCounts()
	const offlineText = "inline-downgrade-when-receiver-offline"
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-e2e-offline", offlineText, engineapi.TargetSent)
	if proxy.s3Puts.Load() != 1 {
		t.Fatalf("offline receiver expected 1 S3 PUT fallback, got %d", proxy.s3Puts.Load())
	}
	_ = phoneID
}

func TestRelayLegacyClientAndDisabledServerInlineE2E(t *testing.T) {
	ctx := context.Background()
	srv, proxy := newInlineE2EProxy(relayserver.Config{
		MaxTransferBytes: 10 << 20,
		InlineMaxBytes:   relaycrypto.DefaultInlineMaxBytes,
	})
	ts := httptest.NewServer(proxy)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)

	// 1. Legacy receiver (DisableInline: true -> SSE without ?inline=1) forces presigned S3.
	senderID, _ := identity.FromSeed(bytes.Repeat([]byte{0x11}, 32))
	recipientID, _ := identity.FromSeed(bytes.Repeat([]byte{0x22}, 32))

	newSenderCli, err := relayclient.New(relayclient.Config{BaseURL: ts.URL, HTTPClient: ts.Client(), SSEClient: ts.Client()})
	if err != nil {
		t.Fatal(err)
	}
	legacyRecvCli, err := relayclient.New(relayclient.Config{
		BaseURL:       ts.URL,
		HTTPClient:    ts.Client(),
		SSEClient:     ts.Client(),
		DisableInline: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	mb, err := relaycrypto.DeriveMailboxID(newSenderCli.Origin(), recipientID.Public())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := relaycrypto.NewDeliveryToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := legacyRecvCli.RegisterSender(ctx, recipientID, mb, relaycrypto.TokenHash(tok), 10<<20); err != nil {
		t.Fatal(err)
	}
	// Trigger capability discovery on newSenderCli via control call.
	if _, err := newSenderCli.ListTransfers(ctx, recipientID, mb); err != nil {
		t.Fatal(err)
	}
	if maxB, known := newSenderCli.InlineMaxBytes(); !known || maxB != relaycrypto.DefaultInlineMaxBytes {
		t.Fatalf("expected inline cap %d (known=true), got %d (known=%v)", relaycrypto.DefaultInlineMaxBytes, maxB, known)
	}

	sseCtx, sseCancel := context.WithCancel(ctx)
	defer sseCancel()
	evtCh := make(chan relayclient.SSEEvent, 8)
	go func() {
		_ = legacyRecvCli.SubscribeEvents(sseCtx, recipientID, mb, "", func(ev relayclient.SSEEvent) error {
			evtCh <- ev
			return nil
		})
	}()
	waitUntil(t, 3*time.Second, "legacy SSE active", func() bool { return proxy.sseActive.Load() == 1 })

	plain := []byte("legacy-receiver-must-get-presigned-s3")
	tid := "11112222333344445555666677778888"
	cek := bytes.Repeat([]byte{0x77}, 32)
	cc, _ := relaycrypto.NewChunkCipher(cek, tid, senderID.DeviceID(), recipientID.DeviceID(), 1)
	ct0, h0, err := cc.SealChunk(0, plain)
	if err != nil {
		t.Fatal(err)
	}
	env, err := relaycrypto.SealEnvelope(senderID, relaycrypto.SealEnvelopeInput{
		RelayOrigin:          newSenderCli.Origin(),
		TransferID:           tid,
		RecipientPK:          recipientID.Public(),
		CreatedMs:            time.Now().UnixMilli(),
		ExpiresMs:            time.Now().Add(relaycrypto.DefaultTTL).UnixMilli(),
		ChunkSize:            len(plain),
		TotalChunks:          1,
		TotalCiphertextBytes: int64(len(ct0)),
		ChunkHashes:          [][32]byte{h0},
		CEK:                  cek,
	})
	if err != nil {
		t.Fatal(err)
	}

	proxy.resetCounts()
	cr, err := newSenderCli.CreateTransferInline(ctx, mb, tok, env, ct0, nil)
	if err != nil {
		t.Fatalf("CreateTransferInline: %v", err)
	}
	if cr.UploadMode != "presigned" || len(cr.UploadURLs) != 1 {
		t.Fatalf("expected same-RTT presigned downgrade for legacy receiver, got %+v", cr)
	}
	if err := newSenderCli.UploadChunk(ctx, mb, tok, tid, 0, ct0, &cr.UploadURLs[0]); err != nil {
		t.Fatalf("UploadChunk: %v", err)
	}
	gotCT, err := legacyRecvCli.DownloadChunk(ctx, recipientID, mb, tid, 0, 1<<20)
	if err != nil || !bytes.Equal(gotCT, ct0) {
		t.Fatalf("legacy DownloadChunk: err=%v len=%d", err, len(gotCT))
	}
	if err := legacyRecvCli.AckTransfer(ctx, recipientID, mb, tid); err != nil {
		t.Fatal(err)
	}
	// The reference server removes stored objects from its in-memory map.
	if puts, gets, deletes := proxy.s3Puts.Load(), proxy.s3Gets.Load(), proxy.s3Deletes.Load(); puts != 1 || gets != 1 || deletes != 0 {
		t.Fatalf("legacy receiver object requests: PUT=%d GET=%d DELETE=%d, want 1, 1, 0", puts, gets, deletes)
	}

	// An upgraded Worker can commit the frame to object storage in the same request.
	proxy.mu.Lock()
	proxy.rejectInlineStatus = http.StatusOK
	proxy.rejectInlineBody = `{"upload_mode":"direct","transfer_id":"` + tid + `"}`
	proxy.mu.Unlock()
	proxy.resetCounts()
	direct, err := newSenderCli.CreateTransferInline(ctx, mb, tok, env, ct0, nil)
	if err != nil || direct.UploadMode != "direct" || proxy.inlineCreateReqs.Load() != 1 || proxy.s3Puts.Load() != 0 {
		t.Fatalf("negotiated direct response: mode=%q err=%v", direct.UploadMode, err)
	}

	// 2. Server with InlineMaxBytes: 0 downgrades Engine short text cleanly to presigned S3.
	srvDisabled, proxyDisabled := newInlineE2EProxy(relayserver.Config{
		MaxTransferBytes: 10 << 20,
		InlineMaxBytes:   0,
	})
	tsDisabled := httptest.NewServer(proxyDisabled)
	t.Cleanup(tsDisabled.Close)
	t.Cleanup(srvDisabled.Close)

	pTr, mTr := newToggleTransport(), newToggleTransport()
	pEng := startRelayTestEngine(t, "PhoneDis", tsDisabled.URL, true, 10<<20, pTr)
	mEng := startRelayTestEngine(t, "MacDis", tsDisabled.URL, true, 10<<20, mTr)
	pID, mID := pairAndConnect(t, pEng, mEng)
	waitUntil(t, 5*time.Second, "disabled server route", func() bool {
		ds, _ := pEng.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].RelayRouteReady && proxyDisabled.sseOpened.Load() >= 2
	})
	pTr.SetBlocked(true)
	mTr.SetBlocked(true)
	waitUntil(t, 5*time.Second, "disabled server p2p off", func() bool {
		ds, _ := pEng.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].Connection != engineapi.Connected
	})
	proxyDisabled.resetCounts()
	sendRelayDiagnosticText(ctx, t, pEng, mID, "disabled-srv-text", "disabled-server-presigned", engineapi.TargetSent)
	waitForHistoryText(t, mEng, pID, "disabled-server-presigned", 1)
	if proxyDisabled.inlineCreateReqs.Load() != 0 || proxyDisabled.s3Puts.Load() != 1 || proxyDisabled.s3Gets.Load() != 1 {
		t.Fatalf("disabled server expected 0 inline reqs & 1 S3 PUT/GET, got inline=%d put=%d get=%d",
			proxyDisabled.inlineCreateReqs.Load(), proxyDisabled.s3Puts.Load(), proxyDisabled.s3Gets.Load())
	}

	// 3. Explicit 415 Unsupported Media Type without capability header downgrades once preserving transfer_id.
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.stripCapHeader = true
	proxy.rejectInlineStatus = http.StatusUnsupportedMediaType
	proxy.rejectInlineBody = `{"error":"unsupported_media_type"}`
	proxy.lastInlineTransferID = ""
	proxy.lastJSONTransferID = ""
	proxy.mu.Unlock()
	tid415 := "aaaa2222333344445555666677778888"
	cc415, _ := relaycrypto.NewChunkCipher(cek, tid415, senderID.DeviceID(), recipientID.DeviceID(), 1)
	ct415, h415, err := cc415.SealChunk(0, plain)
	if err != nil {
		t.Fatal(err)
	}
	env415, err := relaycrypto.SealEnvelope(senderID, relaycrypto.SealEnvelopeInput{
		RelayOrigin:          newSenderCli.Origin(),
		TransferID:           tid415,
		RecipientPK:          recipientID.Public(),
		CreatedMs:            time.Now().UnixMilli(),
		ExpiresMs:            time.Now().Add(relaycrypto.DefaultTTL).UnixMilli(),
		ChunkSize:            len(plain),
		TotalChunks:          1,
		TotalCiphertextBytes: int64(len(ct415)),
		ChunkHashes:          [][32]byte{h415},
		CEK:                  cek,
	})
	if err != nil {
		t.Fatal(err)
	}
	cr415, err := newSenderCli.CreateTransferInline(ctx, mb, tok, env415, ct415, nil)
	if err != nil {
		t.Fatalf("CreateTransferInline 415 fallback: %v", err)
	}
	if cr415.UploadMode != "presigned" || cr415.TransferID != tid415 {
		t.Fatalf("expected same-transfer presigned downgrade on 415, got %+v", cr415)
	}
	proxy.mu.Lock()
	gotInline415, gotJSON415 := proxy.lastInlineTransferID, proxy.lastJSONTransferID
	proxy.mu.Unlock()
	if gotInline415 != tid415 || gotJSON415 != tid415 || proxy.inlineCreateReqs.Load() != 1 || proxy.jsonCreateReqs.Load() != 1 {
		t.Fatalf("expected single 415 fallback with same transfer_id %q, got inlineTID=%q jsonTID=%q counts=%d/%d",
			tid415, gotInline415, gotJSON415, proxy.inlineCreateReqs.Load(), proxy.jsonCreateReqs.Load())
	}
	if err := newSenderCli.DeleteTransferAsOwner(ctx, recipientID, mb, tid415); err != nil {
		t.Fatal(err)
	}
}

func TestRelayConcurrentCatchUpAndLiveInlineE2E(t *testing.T) {
	ctx := context.Background()
	srv, proxy := newInlineE2EProxy(relayserver.Config{
		MaxTransferBytes: 10 << 20,
		InlineMaxBytes:   relaycrypto.DefaultInlineMaxBytes,
	})
	ts := httptest.NewServer(proxy)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)

	phoneTr, macTr := newToggleTransport(), newToggleTransport()
	phone := startRelayTestEngine(t, "PhoneRace", ts.URL, true, 10<<20, phoneTr)
	mac := startRelayTestEngine(t, "MacRace", ts.URL, true, 10<<20, macTr)
	phoneID, macID := pairAndConnect(t, phone, mac)

	waitUntil(t, 5*time.Second, "route ready and sse subscribed", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].RelayRouteReady && proxy.sseOpened.Load() >= 2
	})

	// Force relay route by blocking P2P.
	phoneTr.SetBlocked(true)
	macTr.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p disconnected", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].Connection != engineapi.Connected
	})

	// 1. Corrupt SSE inline chunk falls back to HTTP GET /chunks/0 recovery once in runAssembly.
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.corruptNextInlineSSE = true
	proxy.mu.Unlock()
	const recoveredText = "inline-sse-corrupt-recovers-via-chunk-get"
	sendRelayDiagnosticText(ctx, t, phone, macID, "inline-race-recover", recoveredText, engineapi.TargetSent)
	waitForHistoryText(t, mac, phoneID, recoveredText, 1)
	if proxy.s3Puts.Load() != 0 || proxy.s3Gets.Load() != 0 || proxy.s3Deletes.Load() != 0 {
		t.Fatalf("expected 0 S3 ops during HTTP /chunks/0 recovery, got put=%d get=%d del=%d",
			proxy.s3Puts.Load(), proxy.s3Gets.Load(), proxy.s3Deletes.Load())
	}
	if proxy.chunkDirectGets.Load() < 1 {
		t.Fatalf("expected >= 1 direct GET /chunks/0 recovery call, got %d", proxy.chunkDirectGets.Load())
	}

	// 2. Concurrent catch-up (pollPending) and live SSE transfer_announced under -race.
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.raceCatchUpWithAnnounce = true
	proxy.chunkGetDelay = 25 * time.Millisecond
	proxy.mu.Unlock()
	for i := 0; i < 5; i++ {
		msg := strings.Repeat(string(rune('a'+i)), 12) + "-concurrent-inline"
		sendRelayDiagnosticText(ctx, t, phone, macID, "inline-race-"+string(rune('0'+i)), msg, engineapi.TargetSent)
		waitForHistoryText(t, mac, phoneID, msg, 2+i)
	}
	if proxy.s3Puts.Load() != 0 || proxy.s3Gets.Load() != 0 || proxy.s3Deletes.Load() != 0 {
		t.Fatalf("concurrent catch-up + live inline expected 0 S3 ops, got put=%d get=%d del=%d",
			proxy.s3Puts.Load(), proxy.s3Gets.Load(), proxy.s3Deletes.Load())
	}
}

func TestRelayGracefulUnsubscribeE2E(t *testing.T) {
	ctx := context.Background()
	srv, proxy := newInlineE2EProxy(relayserver.Config{
		MaxTransferBytes: 10 << 20,
		InlineMaxBytes:   relaycrypto.DefaultInlineMaxBytes,
	})
	ts := httptest.NewServer(proxy)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)

	phoneTr, macTr := newToggleTransport(), newToggleTransport()
	phone := startRelayTestEngine(t, "PhoneUnsub", ts.URL, true, 10<<20, phoneTr)
	mac := startRelayTestEngine(t, "MacUnsub", ts.URL, true, 10<<20, macTr)
	phoneID, macID := pairAndConnect(t, phone, mac)

	waitUntil(t, 5*time.Second, "route ready and sse subscribed", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].RelayRouteReady && proxy.sseOpened.Load() >= 2
	})
	phoneTr.SetBlocked(true)
	macTr.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p disconnected", func() bool {
		ds, _ := phone.ListDevices(ctx)
		return len(ds) == 1 && len(ds[0].Bindings) > 0 && ds[0].Bindings[0].Connection != engineapi.Connected
	})

	// 1. Sudden server-side SSE drop during active runtime does not issue DELETE .../events.
	proxy.resetCounts()
	proxy.mu.Lock()
	proxy.dropNextAnnounceSSE = true
	proxy.mu.Unlock()
	sendRelayDiagnosticText(ctx, t, phone, macID, "unsub-sudden-drop", "sudden-sse-drop-no-delete", engineapi.TargetSent)
	waitForHistoryText(t, mac, phoneID, "sudden-sse-drop-no-delete", 1)
	if proxy.deleteEventReqs.Load() != 0 {
		t.Fatalf("unexpected DELETE .../events on transient SSE drop: %d", proxy.deleteEventReqs.Load())
	}

	// 2. Graceful suspend sends exactly 1 DELETE .../events before SetRuntimeState returns, so immediate send uses S3 PUT=1 before resume.
	proxy.resetCounts()
	if err := mac.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
		t.Fatalf("suspend mac: %v", err)
	}
	if proxy.deleteEventReqs.Load() != 1 {
		t.Fatalf("expected 1 DELETE .../events on graceful suspend, got %d", proxy.deleteEventReqs.Load())
	}
	const offlineText = "offline-after-graceful-unsubscribe"
	sendRelayDiagnosticText(ctx, t, phone, macID, "unsub-offline", offlineText, engineapi.TargetSent)
	if proxy.s3Puts.Load() != 1 {
		t.Fatalf("expected PUT=1 immediately after graceful suspend before receiver wakes, got %d", proxy.s3Puts.Load())
	}
	if err := mac.SetRuntimeState(ctx, engineapi.RuntimeActive); err != nil {
		t.Fatalf("resume mac: %v", err)
	}
	waitForHistoryText(t, mac, phoneID, offlineText, 2)

	// 3. Old server without X-Unic-Relay-Subscription-ID sends zero DELETE .../events on suspend.
	proxy.mu.Lock()
	proxy.stripSubIDHeader = true
	proxy.mu.Unlock()
	if err := mac.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	proxy.resetCounts()
	if err := mac.SetRuntimeState(ctx, engineapi.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "mac resubscribed without sub id", func() bool {
		return proxy.sseActive.Load() >= 2
	})
	if err := mac.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	if proxy.deleteEventReqs.Load() != 0 {
		t.Fatalf("expected 0 DELETE .../events when server omitted %s, got %d",
			relaycrypto.InlineSubscriptionHeader, proxy.deleteEventReqs.Load())
	}
}

type syncErrorBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncErrorBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncErrorBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRelayServerShutdownDeleteRaceE2E(t *testing.T) {
	ctx := context.Background()
	owner, err := identity.FromSeed(bytes.Repeat([]byte{0x44}, 32))
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 12; round++ {
		srv := relayserver.New(relayserver.Config{
			MaxTransferBytes: 10 << 20,
			InlineMaxBytes:   relaycrypto.DefaultInlineMaxBytes,
		})
		var errBuf syncErrorBuffer
		ts := httptest.NewUnstartedServer(srv)
		ts.Config.ErrorLog = log.New(&errBuf, "", 0)
		ts.Start()

		cli, err := relayclient.New(relayclient.Config{
			BaseURL:    ts.URL,
			HTTPClient: ts.Client(),
			SSEClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		mb, err := relaycrypto.DeriveMailboxID(cli.Origin(), owner.Public())
		if err != nil {
			t.Fatal(err)
		}

		const streams = 4
		var wg sync.WaitGroup
		var cancels []context.CancelFunc
		for i := 0; i < streams; i++ {
			sctx, cancel := context.WithCancel(ctx)
			cancels = append(cancels, cancel)
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = cli.SubscribeEvents(sctx, owner, mb, "", nil)
			}()
		}

		// Race SubscribeEvents cancellation + DeleteSubscription + Server.Close + ts.Close concurrently.
		time.Sleep(5 * time.Millisecond)
		var raceWG sync.WaitGroup
		for _, c := range cancels {
			cancelFn := c
			raceWG.Add(1)
			go func() {
				defer raceWG.Done()
				cancelFn()
			}()
		}
		raceWG.Add(1)
		go func() {
			defer raceWG.Done()
			srv.Close()
		}()
		raceWG.Wait()
		ts.Close()
		wg.Wait()

		logs := errBuf.String()
		if strings.Contains(logs, "panic") || strings.Contains(logs, "close of closed channel") {
			t.Fatalf("round %d observed HTTP panic logs: %s", round, logs)
		}
	}
}
