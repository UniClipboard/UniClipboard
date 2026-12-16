package observability

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/syncdiag"
)

// Drive real Relay control requests through the production worker and TLS OTLP
// exporter. Fixtures never contact an official service or touch the clipboard.
func TestRelayQualityExportE2E(t *testing.T) {
	for _, service := range []string{"unicd", "unic-mobile"} {
		t.Run(service, func(t *testing.T) {
			var reject atomic.Bool
			payloads := make(chan []byte, 8)
			sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if reject.Load() {
					w.WriteHeader(503)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || r.URL.Path != "/v1/metrics" {
					t.Error("unexpected export")
					return
				}
				payloads <- body
				w.Header().Set("Content-Type", "application/x-protobuf")
			}))
			defer sink.Close()
			var mode atomic.Int32
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode.Load() {
				case 1:
					w.WriteHeader(403)
					return
				case 2:
					w.WriteHeader(504)
					return
				case 3:
					if r.Header.Get("X-Unic-Relay-Key") == "fixture-old" {
						w.WriteHeader(401)
						return
					}
					time.Sleep(25 * time.Millisecond)
				}
				w.WriteHeader(204)
			}))
			defer relay.Close()
			cfg := Config{Telemetry: Telemetry{Enabled: true, Endpoint: sink.URL, Metrics: Metrics{Enabled: true}}}
			c := New(Options{Dir: t.TempDir(), Config: cfg, ServiceName: service, MetricsInterval: time.Hour})
			defer c.Close(context.Background())
			if c.RelayEpoch() == 0 {
				t.Fatal("missing local metrics generation")
			}
			g := c.metrics
			roots := x509.NewCertPool()
			roots.AddCert(sink.Certificate())
			g.transport.TLSClientConfig.RootCAs = roots
			key := "fixture-old"
			cli, err := relayclient.New(relayclient.Config{BaseURL: relay.URL, Quality: syncdiag.Relay{Observer: c, Node: "cn"},
				AccessKeyProvider: func() (string, bool) { return key, true },
				OnAuthFailure:     func(context.Context, string) bool { key = "fixture-new"; return true }})
			if err != nil {
				t.Fatal(err)
			}
			commit := func(ctx context.Context, index int) error {
				return cli.CommitChunk(ctx, "fixture-mailbox", "fixture-token", "fixture-id", index)
			}
			for n, want := range []string{"succeeded", "auth", "timeout", "succeeded", "cancelled"} {
				mode.Store(int32(n))
				ctx, cancel := context.WithCancel(t.Context())
				if n == 4 {
					cancel()
				}
				got := relayclient.Result(commit(ctx, n))
				cancel()
				if got != want {
					t.Fatalf("commit %d: %s", n, got)
				}
			}
			if err := g.ForceFlush(t.Context()); err != nil {
				t.Fatal(err)
			}
			var raw []byte
			select {
			case raw = <-payloads:
			case <-time.After(3 * time.Second):
				t.Fatal("no metric payload")
			}
			if bytes.Contains(raw, []byte("fixture-")) || bytes.Contains(raw, []byte("127.0.0.1")) {
				t.Fatal("unexpected private data")
			}
			var req collector.ExportMetricsServiceRequest
			if err := proto.Unmarshal(raw, &req); err != nil {
				t.Fatal(err)
			}
			counts := map[string]int64{}
			var duration float64
			for _, resource := range req.ResourceMetrics {
				for _, scope := range resource.ScopeMetrics {
					for _, m := range scope.Metrics {
						if m.Name == "unic.relay.duration" {
							for _, p := range m.GetHistogram().GetDataPoints() {
								for _, a := range p.Attributes {
									if a.Key == "phase" && a.Value.GetStringValue() == "commit" {
										duration += p.GetSum()
									}
								}
							}
						}
						if m.Name != "unic.relay.operations" {
							continue
						}
						for _, p := range m.GetSum().GetDataPoints() {
							a := map[string]string{}
							for _, kv := range p.Attributes {
								a[kv.Key] = kv.Value.GetStringValue()
							}
							if a["node"] != "cn" || a["platform"] == "" || len(a) != 4 {
								t.Fatal("unexpected dimensions")
							}
							counts[a["phase"]+"/"+a["result"]] += p.GetAsInt()
						}
					}
				}
			}
			for key, want := range map[string]int64{"commit/succeeded": 2, "commit/auth": 1, "commit/timeout": 1, "commit/cancelled": 1, "refresh/succeeded": 1, "retry/succeeded": 1} {
				if counts[key] != want {
					t.Errorf("%s: got %d, want %d", key, counts[key], want)
				}
			}
			if duration < .025 {
				t.Error("slow request missing")
			}
			reject.Store(true)
			if err := g.ForceFlush(t.Context()); err != nil {
				t.Fatal(err)
			}
			if g.wire.status.Load() != 503 || commit(t.Context(), 5) != nil {
				t.Fatal("export failure affected Relay")
			}
			// Compare the same warmed loopback connection. Keep export and
			// generation shutdown outside the request timing.
			measure := func() int64 {
				if err := commit(t.Context(), 7); err != nil {
					t.Fatal(err)
				}
				started := time.Now()
				for n := range 200 {
					if err := commit(t.Context(), n+8); err != nil {
						t.Fatal(err)
					}
				}
				return time.Since(started).Nanoseconds() / 200
			}
			enabled := measure()
			cfg.Telemetry.Enabled = false
			c.Apply(cfg)
			if c.RelayEpoch() != 0 || commit(t.Context(), 6) != nil {
				t.Fatal("disabled metrics affected Relay")
			}
			data, err := json.MarshalIndent(map[string]any{
				"operations": counts, "requests_per_run": 200,
				"enabled_ns_per_commit": enabled, "disabled_ns_per_commit": measure(),
			}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "relay-otlp.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
