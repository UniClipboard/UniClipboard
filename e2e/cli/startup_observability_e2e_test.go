package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	collectmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/uniclipboard/unic/internal/observability"
)

// Exercise the journal across a producer crash and the real unicd exporter.
// A process fixture replaces the graphical launcher and the native UI clock.
func TestStartupObservability(t *testing.T) {
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}
	h := newObservabilityRun(t)
	h.artifactName = "startup-metrics"
	cfg := fmt.Sprintf("[telemetry]\nenabled=true\nendpoint=%q\n[telemetry.logs]\nenabled=false\n[telemetry.analytics]\nenabled=false\n", h.server.URL)
	start := func(mode string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestStartupProducerProcess$")
		cmd.Env = append(h.env(), "UNIC_E2E=", "UNIC_E2E_STARTUP_PRODUCER="+mode)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd
	}
	complete := func(mode string) {
		t.Helper()
		if err := start(mode).Wait(); err != nil {
			t.Fatal(err)
		}
	}
	type startupCounts struct{ Cold, Reused, Interrupted, Slow, Total, Stages uint64 }
	latest := func(t *testing.T) (startupCounts, int) {
		t.Helper()
		h.mu.Lock()
		defer h.mu.Unlock()
		var out startupCounts
		var requests int
		for _, req := range h.requests {
			if req.Path != "/v1/metrics" {
				continue
			}
			requests++
			out = startupCounts{}
			var p collectmetrics.ExportMetricsServiceRequest
			if err := proto.Unmarshal(req.Body, &p); err != nil {
				t.Fatal(err)
			}
			for _, r := range p.ResourceMetrics {
				for _, scope := range r.ScopeMetrics {
					for _, m := range scope.Metrics {
						if !strings.HasPrefix(m.Name, "unic.startup.") {
							continue
						}
						for _, dp := range m.GetSum().GetDataPoints() {
							for _, attr := range dp.Attributes {
								switch attr.Key {
								case "product", "product_version", "launch_kind", "service_state", "result", "phase", "code":
								default:
									t.Fatalf("unexpected startup attribute %s", attr.Key)
								}
							}
							if ver := resourceAttrVal(dp.Attributes, "product_version"); ver != "2.0-test" {
								t.Fatalf("startup version = %s", ver)
							}
							n := uint64(dp.GetAsInt())
							if m.Name == "unic.startup.slow" && resourceAttrVal(dp.Attributes, "phase") == "service" {
								out.Slow += n
							}
							if m.Name == "unic.startup.attempts" {
								switch resourceAttrVal(dp.Attributes, "result") {
								case "interrupted":
									out.Interrupted += n
								case "succeeded":
									switch resourceAttrVal(dp.Attributes, "service_state") {
									case "cold":
										out.Cold += n
									case "reused":
										out.Reused += n
									}
								}
							}
						}
						for _, dp := range m.GetHistogram().GetDataPoints() {
							if m.Name == "unic.startup.duration" {
								out.Total += dp.Count
							}
							if m.Name == "unic.startup.stage.duration" {
								out.Stages += dp.Count
							}
						}
					}
				}
			}
		}
		return out, requests
	}

	h.run(t, "replay-slow-and-interrupted", func(t *testing.T) {
		crashing := start("crash")
		states := filepath.Join(h.home, "startup-metrics", "desktop", "attempt-*", "state")
		h.eventually(t, func() bool {
			files, _ := filepath.Glob(states)
			return len(files) == 1
		})
		if err := crashing.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = crashing.Wait()
		complete("cold")
		complete("reused")
		h.startConfig(t, cfg)
		want := startupCounts{Cold: 1, Reused: 1, Interrupted: 1, Slow: 1, Total: 2, Stages: 8}
		h.eventually(t, func() bool {
			_, requests := latest(t)
			return requests >= 2
		})
		if got, _ := latest(t); got != want {
			t.Fatalf("startup counts %+v; want %+v", got, want)
		}
	})

	h.run(t, "initially-disabled-clears-journal", func(t *testing.T) {
		h.stop(t)
		complete("reused")
		h.startConfig(t, cfg+"\n[telemetry.metrics]\nenabled=false\n")
		h.contains(t, "/v1/diagnostics/telemetry", `"metrics":{"requested_enabled":false,"state":"disabled"`)
		if remaining, _ := filepath.Glob(filepath.Join(h.home, "startup-metrics", "desktop", "attempt-*")); len(remaining) != 0 {
			t.Fatalf("disabled metrics retained %d attempts", len(remaining))
		}
		_, before := latest(t)
		h.cli(t, "config", "set", "telemetry.metrics.enabled", "true")
		h.eventually(t, func() bool {
			_, requests := latest(t)
			return requests > before
		})
		if got, _ := latest(t); got != (startupCounts{}) {
			t.Fatalf("disabled generation replayed startup telemetry: %+v", got)
		}
	})

	h.run(t, "opt-out-invalidates-active-attempt", func(t *testing.T) {
		paused := start("pause")
		states := filepath.Join(h.home, "startup-metrics", "desktop", "attempt-*", "state")
		h.eventually(t, func() bool {
			files, _ := filepath.Glob(states)
			return len(files) == 1
		})
		h.cli(t, "config", "set", "telemetry.metrics.enabled", "false")
		h.contains(t, "/v1/diagnostics/telemetry", `"metrics":{"requested_enabled":false,"state":"disabled"`)
		h.cli(t, "config", "set", "telemetry.metrics.enabled", "true")
		if err := os.WriteFile(filepath.Join(h.home, "startup-producer-resume"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := paused.Wait(); err != nil {
			t.Fatal(err)
		}
		complete("reused")
		want := startupCounts{Reused: 1, Total: 1, Stages: 4}
		h.eventually(t, func() bool {
			got, _ := latest(t)
			return got.Reused >= 1
		})
		if got, _ := latest(t); got != want {
			t.Fatalf("old generation contributed to startup metrics: got %+v; want %+v", got, want)
		}
	})
}

func TestStartupProducerProcess(t *testing.T) {
	mode := os.Getenv("UNIC_E2E_STARTUP_PRODUCER")
	if mode == "" {
		t.Skip("producer subprocess only")
	}
	elapsed := time.Duration(0)
	if mode == "cold" {
		elapsed = 29750 * time.Millisecond
	}
	a := observability.BeginStartup(os.Getenv("UNIC_HOME"), "desktop", "2.0-test", elapsed, func() bool { return true })
	a.Phase("service")
	if mode == "crash" {
		time.Sleep(time.Minute)
		t.Fatal("expected parent to terminate producer")
	}
	if mode == "pause" {
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(os.Getenv("UNIC_HOME"), "startup-producer-resume")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("parent did not resume producer")
			}
			time.Sleep(10 * time.Millisecond)
		}
		mode = "reused"
	}
	a.Service(mode)
	if mode == "cold" {
		time.Sleep(300 * time.Millisecond)
	}
	a.Phase("window")
	a.Phase("history")
	a.Finish(nil)
	a.Finish(context.Canceled)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.Wait(ctx)
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}
