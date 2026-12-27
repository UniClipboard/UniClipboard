package observability

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Drive the production log worker and OTLP exporter. A missing local warning,
// unfiltered context, a rejected control event or a remote LAN record fails.
func TestLANDiscoveryLocalLogEndToEnd(t *testing.T) {
	var exported, leaked atomic.Bool
	sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/logs" {
			t.Error("invalid log export")
			return
		}
		if bytes.Contains(body, []byte("config.rejected")) {
			exported.Store(true)
		}
		if bytes.Contains(body, []byte("sync.lan_discovery")) || bytes.Contains(body, []byte("private-marker")) {
			leaked.Store(true)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer sink.Close()
	var local bytes.Buffer
	cfg := Config{Logging: Logging{Level: "warn"}, Telemetry: Telemetry{Enabled: true, Endpoint: sink.URL, Logs: Logs{Enabled: true, Level: "warn"}}}
	c := New(Options{Dir: t.TempDir(), Config: cfg, LogInterval: time.Hour, LocalOutput: func(line []byte) { local.Write(line) }})
	defer c.Close(context.Background())
	if c.logs == nil {
		t.Fatal("missing log exporter")
	}
	roots := x509.NewCertPool()
	roots.AddCert(sink.Certificate())
	c.logs.transport.TLSClientConfig.RootCAs = roots
	log := c.Logger().With("address", "private-marker")
	log.Warn("sync.lan_discovery", "stage", "socket", "family", "ipv6", "reason", "in_use", "operation", "bind", "errno", "48", "error", "private-marker", "native_code", "private-marker")
	log.Warn("sync.lan_discovery", "stage", "private-marker", "family", "ipv4", "reason", "unavailable", "operation", "bind", "errno", "48")
	log.Warn("config.rejected", "code", "invalid_argument")
	if !c.FlushLocal(t.Context()) || c.logs.forceFlush(t.Context()) != nil {
		t.Fatal("log flush failed")
	}
	c.Close(context.Background())
	if !exported.Load() || leaked.Load() || bytes.Contains(local.Bytes(), []byte("private-marker")) {
		t.Fatal("control export missing or LAN diagnostics leaked")
	}
	count := 0
	for line := range bytes.Lines(local.Bytes()) {
		var entry map[string]string
		if json.Unmarshal(line, &entry) != nil {
			t.Fatal("invalid local JSON")
		}
		if entry["msg"] == "sync.lan_discovery" {
			count++
			if len(entry) != 8 || entry["operation"] != "bind" || entry["errno"] != "48" || entry["level"] != "WARN" || entry["stage"] != "socket" || entry["family"] != "ipv6" || entry["reason"] != "in_use" {
				t.Fatal("unexpected LAN warning")
			}
		}
	}
	if count != 1 {
		t.Fatalf("local LAN warnings=%d, want 1", count)
	}
	t.Log("local_warnings=1 invalid_dropped=true control_exported=true lan_exported=false")
}
