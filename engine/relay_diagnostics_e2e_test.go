package engine_test

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/logarchive"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
)

func TestRelaySendDiagnosticsE2E(t *testing.T) {
	const privateContent = "private-relay-clipboard-marker"
	const privateURL = "private-relay-presign-marker"
	const privateResponse = "private-relay-response-marker"
	const privateZone = "private-relay-zone-marker"
	const blockedIP = "fe80::1234"

	ctx := context.Background()
	relay := relayserver.New(relayserver.Config{})
	var fault atomic.Pointer[string]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := fault.Load()
		if step == nil {
			relay.ServeHTTP(w, r)
			return
		}
		create := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers")
		if *step == "transfer_create" && create ||
			*step == "upload_grant" && strings.HasSuffix(r.URL.Path, "/upload-url") ||
			*step == "object_put" && r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") ||
			*step == "chunk_commit" && strings.HasSuffix(r.URL.Path, "/commit") {
			http.Error(w, privateResponse, http.StatusServiceUnavailable)
			return
		}
		if create && (*step == "upload_grant" || *step == "storage_url" || *step == "address_blocked") {
			response := httptest.NewRecorder()
			relay.ServeHTTP(response, r)
			var body map[string]json.RawMessage
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil {
				w.WriteHeader(response.Code)
				_, _ = w.Write(response.Body.Bytes())
				return
			}
			delete(body, "upload_urls")
			if *step == "storage_url" {
				body["upload_urls"] = json.RawMessage(`[{"index":0,"method":"PUT","url":"http://invalid.example/` + privateURL + `"}]`)
			}
			if *step == "address_blocked" {
				body["upload_urls"] = json.RawMessage(`[{"index":0,"method":"PUT","url":"https://[` + blockedIP + `%25` + privateZone + `]/object?signature=` + privateURL + `"}]`)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		relay.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer relay.Close()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := observability.Default()
	cfg.Telemetry.Enabled = false
	diagnostics := observability.New(observability.Options{Dir: dir, Config: cfg, ServiceName: "unic-mobile"})
	t.Cleanup(func() { diagnostics.Close(ctx) })
	phoneTransport, macTransport := newToggleTransport(), newToggleTransport()
	phone := startRelayTestEngineWithPlugin(t, "Phone", server.URL, true, 10<<20, tailcat.NewOn(phoneTransport), engine.Options{
		DataDir: dir,
		Logger:  diagnostics.Logger(),
	})
	mac := startRelayTestEngine(t, "Mac", server.URL, true, 10<<20, macTransport)
	_, macID := pairAndConnect(t, phone, mac)
	waitUntil(t, 5*time.Second, "relay delivery route", func() bool {
		devices, _ := phone.ListDevices(ctx)
		for _, device := range devices {
			if string(device.ID) == macID && len(device.Bindings) > 0 && device.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})
	phoneTransport.SetBlocked(true)
	macTransport.SetBlocked(true)
	waitUntil(t, 5*time.Second, "P2P disconnected", func() bool {
		devices, _ := phone.ListDevices(ctx)
		return len(devices) == 1 && devices[0].Bindings[0].Connection != engineapi.Connected
	})

	for i, step := range []string{"address_blocked", "transfer_create", "upload_grant", "storage_url", "object_put", "chunk_commit"} {
		fault.Store(&step)
		sendRelayDiagnosticText(ctx, t, phone, macID, step, privateContent+"-"+step, engineapi.TargetFailed)
		if relay.ActiveTransferCount() != 0 || relay.StoredObjectCount() != 0 {
			t.Fatalf("relay retained a failed %s transfer", step)
		}
		if i == 0 {
			if _, err := diagnostics.SetLevel("local", "debug", 600, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("failed transfers produced receiver history: count=%d err=%v", len(page.Items), err)
	}
	fault.Store(nil)
	sendRelayDiagnosticText(ctx, t, phone, macID, "success", privateContent+"-success", engineapi.TargetSent)
	waitUntil(t, 5*time.Second, "successful receive", func() bool {
		page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
		return err == nil && len(page.Items) == 1
	})
	phoneTransport.SetBlocked(false)
	macTransport.SetBlocked(false)
	if _, err := phone.RefreshConnections(ctx, macID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "reconnected peer", func() bool {
		devices, _ := phone.ListDevices(ctx)
		return len(devices) == 1 && devices[0].Bindings[0].Connection == engineapi.Connected
	})
	// Enable LAN without adding a LAN grant. A P2P target has no candidate.
	state, err := phone.GetState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state.Settings.Value.Sync.LanDirect.Enabled = true
	if _, err = phone.UpdateSettings(ctx, engine.UpdateSettingsRequest{ExpectedRevision: state.Settings.Revision, Value: state.Settings.Value}); err != nil {
		t.Fatal(err)
	}
	sendDiagnosticText(ctx, t, phone, macID, "online", privateContent+"-online", engineapi.TargetSent, engineapi.ReceiptStageRemoteReceived)

	// The worker starts, but a LAN-only send without a LAN grant cannot select a route.
	if err := updateRelayEngineSettings(t, phone, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, LanDirect: true}
	}); err != nil {
		t.Fatal(err)
	}
	_, op := commitTextAndWait(t, phone, "diagnostic-lan-only", privateContent+"-lan", engineapi.DeviceID(macID))
	if len(op.Targets) != 1 || op.Targets[0].Error == nil || op.Targets[0].Error.Code != engineapi.CodeLANUnreachable {
		t.Fatal("expected an unreachable LAN target")
	}

	flushCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !diagnostics.FlushLocal(flushCtx) {
		t.Fatal("local log flush timed out")
	}
	archivePath, err := logarchive.Export(ctx, dir, filepath.Join(t.ArtifactDir(), "relay-send-diagnostics.zip"), "unic-mobile", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("diagnostic artifact: %s", archivePath)
	records := readRelayDiagnosticArchive(t, archivePath, "sync.relay_send", privateContent, privateURL, privateResponse, privateZone, macID)
	blockedRecords := 0
	for _, record := range records {
		if record["relay_code"] == "address_blocked" {
			if record["relay_step"] != "storage_url" || record["level"] != "WARN" ||
				record["result"] != "failed" || record["blocked_ip"] != blockedIP {
				t.Error("blocked storage URL diagnostic did not contain the normalized IP")
			}
			blockedRecords++
		} else if _, ok := record["blocked_ip"]; ok {
			t.Error("found a blocked IP on an unrelated relay diagnostic")
		}
	}
	if blockedRecords != 1 {
		t.Errorf("got %d blocked address diagnostics, want 1", blockedRecords)
	}
	for _, step := range []string{"transfer_create", "upload_grant", "storage_url", "object_put", "chunk_commit"} {
		code, status := "unavailable", "503"
		if step == "storage_url" {
			code, status = "invalid_storage_url", ""
		}
		if !hasRelayDiagnostic(records, step, "failed", "WARN", code, status) {
			t.Errorf("missing failed %s diagnostic (%s, %q)", step, code, status)
		}
	}
	for _, step := range []string{"transfer_create", "upload_grant", "storage_url", "object_put", "chunk_commit", "transfer_cleanup"} {
		if !hasRelayDiagnostic(records, step, "succeeded", "DEBUG", "", "") {
			t.Errorf("missing successful %s diagnostic", step)
		}
	}
	var prepared, httpMeasured, putMeasured, commitMeasured bool
	for _, record := range records {
		if record["result"] != "succeeded" || record["level"] != "DEBUG" {
			continue
		}
		var fields []string
		switch record["relay_step"] {
		case "transfer_create":
			fields = []string{"queue_us", "prepare_checks_us", "prepare_open_us", "prepare_encrypt_us", "request_build_us", "request_http_us", "response_decode_us", "duration_us"}
			prepared = true
		case "transfer_create_http":
			fields = []string{"duration_us", "get_conn_us", "request_write_us", "response_wait_us", "response_headers_us"}
			httpMeasured = true
			if record["http_attempt"] != "1" || record["http_status"] != "200" {
				t.Errorf("unexpected create HTTP attempt: %v", record)
			}
		case "object_put":
			fields = []string{"duration_us"}
			putMeasured = true
		case "chunk_commit":
			fields = []string{"duration_us"}
			commitMeasured = true
		}
		for _, field := range fields {
			if _, err := strconv.ParseUint(record[field], 10, 63); err != nil {
				t.Errorf("missing or invalid %s on %s: %q", field, record["relay_step"], record[field])
			}
		}
	}
	if !prepared || !httpMeasured || !putMeasured || !commitMeasured {
		t.Errorf("missing local prepare or HTTP timing: prepared=%t http=%t put=%t commit=%t", prepared, httpMeasured, putMeasured, commitMeasured)
	}
	peerSends := readRelayDiagnosticArchive(t, archivePath, "sync.peer_send", privateContent, privateURL, privateResponse, macID)
	var queue, offlineRoute, onlineRoute, firstProgress, lanFailure bool
	for _, record := range peerSends {
		if _, err := strconv.ParseUint(record["duration_ms"], 10, 63); err != nil || record["level"] != "INFO" {
			t.Fatalf("invalid send timing: %v", record)
		}
		switch record["stage"] {
		case "queue":
			queue = queue || record["result"] == "started"
		case "route":
			wantLAN := "disabled"
			if record["route"] == "p2p" {
				wantLAN = "no_candidate"
			}
			if record["lan_result"] != wantLAN || record["lan_ms"] != "0" {
				t.Errorf("expected %s without a LAN probe, got %s in %s ms", wantLAN, record["lan_result"], record["lan_ms"])
			}
			offlineRoute = offlineRoute || (record["route"] == "relay" && record["reason"] == "no_session")
			onlineRoute = onlineRoute || (record["route"] == "p2p" && record["reason"] == "small_payload")
		case "failure":
			if record["result"] == "failed" && record["code"] == string(engineapi.CodeLANUnreachable) {
				lanFailure = true
			}
		case "first_progress":
			firstProgress = firstProgress || (record["route"] == "p2p" && record["reason"] == "remote_receipt")
		}
	}
	if !lanFailure {
		t.Error("missing local lan_unreachable diagnostic before route selection")
	}
	if !queue || !offlineRoute || !onlineRoute || !firstProgress {
		t.Fatalf("missing local queue, route or receiver timing: %v", peerSends)
	}
}

func TestRelayReceiveDiagnosticsE2E(t *testing.T) {
	const clipboard = "private-receive-clipboard"
	const rawError = "private-receive-response"
	const malformedEvent = "private-receive-event"
	const eventID = "private-receive-event-id"

	ctx := context.Background()
	relay := relayserver.New(relayserver.Config{})
	var failedOpen, privateRequestValues sync.Map
	var mutedStreams, liveStreams atomic.Int32
	release := make(chan struct{})
	releaseMutedStreams := sync.OnceFunc(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/relay/mailboxes/") {
			parts := strings.Split(r.URL.Path, "/")
			privateRequestValues.Store(parts[4], struct{}{})
			if len(parts) > 6 && parts[5] == "transfers" {
				privateRequestValues.Store(parts[6], struct{}{})
			}
			if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && token != "" {
				privateRequestValues.Store(token, struct{}{})
			}
		}
		if !strings.HasSuffix(r.URL.Path, "/events") {
			relay.ServeHTTP(w, r)
			return
		}
		select {
		case <-release:
			relay.ServeHTTP(&relayDiagnosticStreamWriter{ResponseWriter: w, opened: &liveStreams}, r)
		default:
			if _, seen := failedOpen.LoadOrStore(r.URL.Path, struct{}{}); !seen {
				http.Error(w, rawError, http.StatusServiceUnavailable)
				return
			}
			conn, aerr := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if aerr != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte("pong"))
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(malformedEvent))
			mutedStreams.Add(1)
			select {
			case <-release:
				_ = conn.Close(websocket.StatusNormalClosure, "")
			case <-r.Context().Done():
			}
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)
	t.Cleanup(releaseMutedStreams)

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := observability.Default()
	cfg.Logging.Level = "debug"
	cfg.Telemetry.Enabled = false
	diagnostics := observability.New(observability.Options{Dir: dir, Config: cfg, ServiceName: "unicd"})
	t.Cleanup(func() { diagnostics.Close(ctx) })
	phoneTransport, macTransport := newToggleTransport(), newToggleTransport()
	phone := startRelayTestEngine(t, "Phone", server.URL, true, 10<<20, phoneTransport)
	mac := startRelayTestEngineWithPlugin(t, "Mac", server.URL, true, 10<<20, tailcat.NewOn(macTransport), engine.Options{
		DataDir: dir,
		Logger:  diagnostics.Logger(),
	})
	phoneID, macID := pairAndConnect(t, phone, mac)
	waitUntil(t, 5*time.Second, "relay delivery route and muted subscriptions", func() bool {
		devices, _ := phone.ListDevices(ctx)
		return len(devices) == 1 && len(devices[0].Bindings) > 0 &&
			devices[0].Bindings[0].RelayRouteReady && mutedStreams.Load() >= 2
	})
	phoneTransport.SetBlocked(true)
	macTransport.SetBlocked(true)
	waitUntil(t, 5*time.Second, "P2P disconnected", func() bool {
		devices, _ := phone.ListDevices(ctx)
		return len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].Connection != engineapi.Connected
	})

	sendRelayDiagnosticText(ctx, t, phone, macID, "waiting", clipboard+"-waiting", engineapi.TargetSent)
	page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
	if err != nil || len(page.Items) != 0 || relay.ActiveTransferCount() != 1 {
		t.Fatalf("muted stream: receiver history %d, relay pending %d, error %v", len(page.Items), relay.ActiveTransferCount(), err)
	}
	releaseMutedStreams()
	waitUntil(t, 5*time.Second, "reconnect catch-up commits history", func() bool {
		page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
		return err == nil && len(page.Items) == 1
	})
	waitUntil(t, 5*time.Second, "live subscriptions", func() bool { return liveStreams.Load() >= 2 })

	sendRelayDiagnosticText(ctx, t, phone, macID, "live", clipboard+"-live", engineapi.TargetSent)
	waitUntil(t, 5*time.Second, "live notification commits history", func() bool {
		page, err := mac.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
		return err == nil && len(page.Items) == 2
	})

	flushCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !diagnostics.FlushLocal(flushCtx) {
		t.Fatal("local log flush timed out")
	}
	path, err := logarchive.Export(ctx, dir, filepath.Join(t.ArtifactDir(), "relay-receive-diagnostics.zip"), "unicd", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("diagnostic artifact: %s", path)
	privateValues := []string{clipboard, rawError, malformedEvent, eventID, phoneID, macID, server.URL}
	privateRequestValues.Range(func(key, _ any) bool {
		privateValues = append(privateValues, key.(string))
		return true
	})
	records := readRelayDiagnosticArchive(t, path, "sync.relay_receive", privateValues...)
	for _, record := range []struct{ step, result, level, code, status string }{
		{"sse_connect", "started", "DEBUG", "", ""},
		{"sse_connect", "failed", "WARN", "unavailable", "503"},
		{"sse_connect", "succeeded", "DEBUG", "", ""},
		{"sse_heartbeat", "succeeded", "DEBUG", "", ""},
		{"sse_disconnect", "closed", "DEBUG", "eof", ""},
		{"sse_decode", "failed", "WARN", "invalid_response", ""},
		{"transfer_announced", "succeeded", "DEBUG", "", ""},
		{"assembly_admit", "accepted", "DEBUG", "", ""},
		{"download_chunk", "started", "DEBUG", "", ""},
		{"download_chunk", "succeeded", "DEBUG", "", ""},
	} {
		if !hasRelayDiagnostic(records, record.step, record.result, record.level, record.code, record.status) {
			t.Errorf("missing %v diagnostic", record)
		}
	}
	disconnect, catchUp, download := -1, -1, -1
	sawChunkReady := false
	for i, record := range records {
		switch record["relay_step"] {
		case "sse_disconnect":
			age, err := strconv.ParseInt(record["heartbeat_age_ms"], 10, 64)
			if record["result"] == "closed" && record["relay_code"] == "eof" && err == nil && age >= 0 {
				disconnect = i
			}
		case "mailbox_poll":
			if disconnect >= 0 && catchUp < 0 && record["result"] == "succeeded" && record["relay_trigger"] == "reconnect" && record["transfer_count"] == "1" {
				catchUp = i
			}
		case "download_chunk":
			if download < 0 && record["result"] == "started" {
				download = i
			}
		case "chunk_ready":
			sawChunkReady = true
		}
	}
	if disconnect < 0 || catchUp <= disconnect || download <= catchUp {
		t.Errorf("want EOF with heartbeat age, reconnect poll and first download in order, got %d %d %d", disconnect, catchUp, download)
	}
	if !sawChunkReady {
		t.Error("missing live chunk-ready notification diagnostic")
	}
}

type relayDiagnosticStreamWriter struct {
	http.ResponseWriter
	opened *atomic.Int32
	seen   bool
}

func (w *relayDiagnosticStreamWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil && !w.seen {
		w.seen = true
		w.opened.Add(1)
	}
	return conn, rw, err
}

func (w *relayDiagnosticStreamWriter) Flush() {
	w.ResponseWriter.(http.Flusher).Flush()
	if !w.seen {
		w.seen = true
		w.opened.Add(1)
	}
}

func sendRelayDiagnosticText(ctx context.Context, t *testing.T, sender *engine.Engine, deviceID, label, body string, want engineapi.TargetState) {
	t.Helper()
	sendDiagnosticText(ctx, t, sender, deviceID, label, body, want, engineapi.ReceiptStageRelayStored)
}

func sendDiagnosticText(ctx context.Context, t *testing.T, sender *engine.Engine, deviceID, label, body string, want engineapi.TargetState, wantReceipt engineapi.ReceiptStage) {
	t.Helper()
	lease, err := sender.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{
		MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := sender.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: engineapi.RequestID(label), LeaseID: lease.LeaseID, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(deviceID)},
	})
	if err != nil || result.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("submit %s: %v, disposition %s", label, err, result.SyncDisposition)
	}
	var op engine.Operation
	waitUntil(t, 5*time.Second, "relay send "+label, func() bool {
		op, err = sender.GetOperation(ctx, result.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1
	})
	if op.Targets[0].State != want {
		t.Fatalf("send %s state = %s, want %s", label, op.Targets[0].State, want)
	}
	if want == engineapi.TargetSent && op.Targets[0].ReceiptStage != wantReceipt {
		t.Fatalf("send %s receipt = %s, want %s", label, op.Targets[0].ReceiptStage, wantReceipt)
	}
}

func readRelayDiagnosticArchive(t *testing.T, path, event string, privateMarkers ...string) []map[string]string {
	t.Helper()
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := archive.Close(); err != nil {
			t.Errorf("close relay diagnostic archive: %v", err)
		}
	}()
	var records []map[string]string
	for _, file := range archive.File {
		if !strings.HasSuffix(file.Name, ".jsonl") {
			continue
		}
		contents, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(contents)
		for scanner.Scan() {
			for _, marker := range privateMarkers {
				if strings.Contains(scanner.Text(), marker) {
					_ = contents.Close()
					t.Fatal("private data found in relay diagnostic archive")
				}
			}
			var record map[string]string
			if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
				_ = contents.Close()
				t.Fatal(err)
			}
			if record["msg"] == event {
				records = append(records, record)
			}
		}
		_ = contents.Close()
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return records
}

func hasRelayDiagnostic(records []map[string]string, step, result, level, code, status string) bool {
	for _, record := range records {
		if record["relay_step"] == step && record["result"] == result && record["level"] == level &&
			record["relay_code"] == code && record["http_status"] == status {
			return true
		}
	}
	return false
}
