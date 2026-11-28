package engine_test

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/logarchive"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
)

func TestRelaySendDiagnosticsE2E(t *testing.T) {
	const privateContent = "private-relay-clipboard-marker"
	const privateURL = "private-relay-presign-marker"
	const privateResponse = "private-relay-response-marker"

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
		if create && (*step == "upload_grant" || *step == "storage_url") {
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
		return len(devices) == 1 && devices[0].Bindings[0].Connection != engine.Connected
	})

	send := func(label string, want engine.TargetState) {
		t.Helper()
		body := privateContent + "-" + label
		lease, err := phone.ImportContent(ctx, engine.ContentInput{Representations: []engine.RepresentationInput{{
			MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body),
		}}})
		if err != nil {
			t.Fatal(err)
		}
		result, err := phone.CommitContent(ctx, engine.CommitRequest{
			RequestID: engine.RequestID(label), LeaseID: lease.LeaseID, DeviceIDs: []engine.DeviceID{engine.DeviceID(macID)},
		})
		if err != nil || result.SyncDisposition != engine.SyncQueued {
			t.Fatalf("submit %s: %v, disposition %s", label, err, result.SyncDisposition)
		}
		var op engine.Operation
		waitUntil(t, 5*time.Second, "relay send "+label, func() bool {
			op, err = phone.GetOperation(ctx, result.OperationID)
			return err == nil && op.Done() && len(op.Targets) == 1
		})
		if op.Targets[0].State != want {
			t.Fatalf("send %s state = %s, want %s", label, op.Targets[0].State, want)
		}
		if want == engine.TargetSent && op.Targets[0].ReceiptStage != engine.ReceiptStageRelayStored {
			t.Fatalf("send %s receipt = %s", label, op.Targets[0].ReceiptStage)
		}
	}

	for i, step := range []string{"transfer_create", "upload_grant", "storage_url", "object_put", "chunk_commit"} {
		fault.Store(&step)
		send(step, engine.TargetFailed)
		if relay.ActiveTransferCount() != 0 || relay.StoredObjectCount() != 0 {
			t.Fatalf("relay retained a failed %s transfer", step)
		}
		if i == 0 {
			if _, err := diagnostics.SetLevel("local", "debug", 600, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err := mac.ListHistory(ctx, engine.ListHistoryRequest{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("failed transfers produced receiver history: count=%d err=%v", len(page.Items), err)
	}
	fault.Store(nil)
	send("success", engine.TargetSent)
	waitUntil(t, 5*time.Second, "successful receive", func() bool {
		page, err := mac.ListHistory(ctx, engine.ListHistoryRequest{Limit: 10})
		return err == nil && len(page.Items) == 1
	})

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
	records := readRelayDiagnosticArchive(t, archivePath, privateContent, privateURL, privateResponse, macID)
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
}

func readRelayDiagnosticArchive(t *testing.T, path string, privateMarkers ...string) []map[string]string {
	t.Helper()
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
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
			if record["msg"] == "sync.relay_send" {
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
