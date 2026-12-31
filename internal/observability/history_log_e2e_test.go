//go:build !unic_client

package observability

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistoryDecisionLocalLogEndToEnd(t *testing.T) {
	var control, leak atomic.Bool
	const marker = "private-marker"
	sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/logs" {
			t.Error("unexpected export")
		}
		if bytes.Contains(body, []byte("config.rejected")) {
			control.Store(true)
		}
		if bytes.Contains(body, []byte("clipboard.handoff")) || bytes.Contains(body, []byte("history.decision")) || bytes.Contains(body, []byte(marker)) {
			leak.Store(true)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer sink.Close()
	var local bytes.Buffer
	cfg := Config{Logging: Logging{Level: "info"}, Telemetry: Telemetry{Enabled: true, Endpoint: sink.URL, Logs: Logs{Enabled: true, Level: "debug"}}}
	c := New(Options{Dir: t.TempDir(), Config: cfg, LogInterval: time.Hour, LocalOutput: func(line []byte) { local.Write(line) }})
	defer c.Close(context.Background())
	if c.logs == nil {
		t.Fatal("missing exporter")
	}
	roots := x509.NewCertPool()
	roots.AddCert(sink.Certificate())
	c.logs.transport.TLSClientConfig.RootCAs = roots
	log := c.Logger().With("filename", marker, "content_kind", "image")
	h := log.Handler().(*handler)
	if h.LocalEnabled(slog.LevelDebug) || !log.Enabled(t.Context(), slog.LevelDebug) {
		t.Fatal("local level followed remote")
	}
	skip := func() {
		log.Debug("history.decision", "decision", "new", "origin", "local", "content_kind", "files", "group", "skipped", "reason", "previous_size", "name", marker)
	}
	skip()
	if _, err := c.SetLevel("local", "debug", 60, false); err != nil {
		t.Fatal(err)
	}
	skip()
	log.Info("history.decision", "decision", "new", "origin", "device", "content_kind", "image", "group", "joined", "elapsed_ms", int64(2999), "members", int64(3), "group_tag", uint64(42), "history_id", marker, "data", marker, "device", marker, "path", marker, "bytes", 123)
	log.Info("history.decision", "decision", "exact_reuse", "origin", "external", "content_kind", "text")
	log.Info("history.decision", "decision", "rich_echo", "origin", "local", "content_kind", "text")
	// Untrusted fields, inherited attributes, wrong levels and incomplete joins must not pass.
	log.Info("history.decision", "decision", marker, "origin", "local", "content_kind", "image")
	log.Info("history.decision", "decision", "exact_reuse", "origin", "device")
	log.Info("history.decision", "decision", "new", "origin", "device", "content_kind", "files", "group", "joined", "elapsed_ms", 3000, "members", 2, "group_tag", uint64(1))
	log.Info("history.decision", "decision", "new", "origin", "local", "content_kind", "image", "group", "skipped", "reason", "previous_window")
	log.Info("clipboard.handoff", "origin", "apple_handoff", "sync", "duplicate_suppressed", "filename", marker, "text", marker, "content_kind", "files")
	log.Info("clipboard.handoff", "origin", "apple_handoff", "sync", marker)
	log.Info("clipboard.handoff", "origin", "local", "sync", "queued")
	log.Warn("config.rejected", "code", "invalid_argument")
	if !c.FlushLocal(t.Context()) || c.logs.forceFlush(t.Context()) != nil {
		t.Fatal("flush failed")
	}
	c.Close(context.Background())
	if !control.Load() || leak.Load() || bytes.Contains(local.Bytes(), []byte(marker)) {
		t.Fatal("remote control absent or private data leaked")
	}
	var records []map[string]string
	for line := range bytes.Lines(local.Bytes()) {
		var r map[string]string
		if json.Unmarshal(line, &r) != nil {
			t.Fatal("invalid JSON")
		}
		if r["msg"] == "history.decision" || r["msg"] == "clipboard.handoff" {
			records = append(records, r)
		}
	}
	if len(records) != 5 || len(records[4]) != 5 || records[4]["sync"] != "duplicate_suppressed" || records[4]["origin"] != "apple_handoff" || len(records[0]) != 8 || records[0]["level"] != "DEBUG" || records[0]["reason"] != "previous_size" ||
		len(records[1]) != 10 || records[1]["level"] != "INFO" || records[1]["group_tag"] != "42" || records[1]["members"] != "3" || records[1]["elapsed_ms"] != "2999" ||
		records[2]["decision"] != "exact_reuse" || records[3]["decision"] != "rich_echo" {
		t.Fatal("incorrect local history log schema or filtering")
	}
}

// Measure the production local handler and enqueue path. Use -benchtime=100x
// to stay within the worker queue and report drops separately.
func BenchmarkHistoryDecision(b *testing.B) {
	for _, level := range []string{"warn", "info", "debug"} {
		b.Run(level, func(b *testing.B) {
			c := New(Options{Dir: b.TempDir(), Config: Config{Logging: Logging{Level: level}}})
			defer c.Close(context.Background())
			log := c.Logger()
			h := log.Handler().(*handler)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if h.LocalEnabled(slog.LevelInfo) {
					log.LogAttrs(b.Context(), slog.LevelInfo, "history.decision", slog.String("origin", "external"), slog.String("content_kind", "image"), slog.String("decision", "new"), slog.String("group", "joined"), slog.Int64("members", 3), slog.Int64("elapsed_ms", 123), slog.Uint64("group_tag", 456))
				}
			}
			b.StopTimer()
			if !c.FlushLocal(b.Context()) {
				b.Fatal("local logging unavailable")
			}
			b.ReportMetric(float64(c.Levels().Local.Dropped), "drops")
		})
	}
}
