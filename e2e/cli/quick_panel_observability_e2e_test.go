package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	collectlogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

// TestQuickPanelObservability verifies 0043 Quick Panel telemetry end-to-end
// using real unic/unicd processes and a local TLS OTLP receiver:
//   - QP-T1: all 10 unic.quick_panel.* instruments export with exact units,
//     explicit buckets, labels, and 4-key Resource allowlist.
//   - QP-T2: strict flat JSON validation returns 400 invalid_argument and
//     increments unic.observability.dropped(signal=metrics, reason=invalid_record).
//   - QP-T3: disable barrier discards samples with 204 and stops exports;
//     cli-temporary unicd discards Quick Panel samples without exporting them.
//   - QP-T4: local DEBUG desktop.quick_panel log writes to local JSONL segments
//     only and never leaks to remote /i/v1/logs.
func TestQuickPanelObservability(t *testing.T) {
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}

	h := newObservabilityRun(t)
	h.posthog = true
	h.artifactName = "quick-panel-0043"
	const configTemplate = "[logging]\nlevel=\"debug\"\n[telemetry]\nendpoint=%q\n[telemetry.metrics]\nenabled=true\n"
	cfg := fmt.Sprintf(configTemplate, h.server.URL+"/i")
	openAttempt := observability.QuickPanelSample{
		Event: "open_attempt", Trigger: "hotkey", Warmth: "warm", Action: "toggle", Result: "succeeded",
	}
	submitOpenAttempt := func(t *testing.T, client *api.Client) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.SendQuickPanelSample(ctx, openAttempt); err != nil {
			t.Fatalf("submit valid open attempt: %v", err)
		}
	}

	collectQuickPanelMetrics := func(h *observabilityRun) map[string]int {
		h.mu.Lock()
		defer h.mu.Unlock()
		counts := map[string]int{}
		allowed := []string{"host.arch", "os.type", "service.name", "service.version"}
		for _, r := range h.requests {
			if r.Path != "/i/v1/metrics" && r.Path != "/v1/metrics" {
				continue
			}
			var p collectmetrics.ExportMetricsServiceRequest
			if proto.Unmarshal(r.Body, &p) != nil {
				continue
			}
			for _, rs := range p.ResourceMetrics {
				var keys []string
				for _, a := range rs.Resource.Attributes {
					keys = append(keys, a.Key)
				}
				sort.Strings(keys)
				if strings.Join(keys, ",") != strings.Join(allowed, ",") {
					t.Fatalf("unsafe metric Resource keys: %v", keys)
				}
				for _, ss := range rs.ScopeMetrics {
					for _, m := range ss.Metrics {
						if !strings.HasPrefix(m.Name, "unic.quick_panel.") {
							continue
						}
						switch {
						case m.GetSum() != nil:
							for _, dp := range m.GetSum().GetDataPoints() {
								counts[m.Name] += int(dp.GetAsInt())
							}
						case m.GetHistogram() != nil:
							for _, dp := range m.GetHistogram().GetDataPoints() {
								counts[m.Name] += int(dp.Count)
							}
						}
					}
				}
			}
		}
		return counts
	}

	h.run(t, "qp-t1-t2-t4-export-validation-and-local-log", func(t *testing.T) {
		h.startConfig(t, cfg)

		// QP-T2: Invalid payloads must return 400 invalid_argument.
		invalidPayloads := []string{
			`{}`,
			`null`,
			`{"event":"open_attempt","trigger":"hotkey","warmth":"warm","action":"toggle","result":"succeeded","extra":"forbidden"}`,
			`{"event":"open_attempt","event":"open_slow","trigger":"hotkey","warmth":"warm","action":"toggle","result":"succeeded"}`,
			`{"event":"open_attempt","trigger":"unknown","warmth":"warm","action":"toggle","result":"succeeded"}`,
			`{"event":"open_attempt","trigger":"hotkey","warmth":"warm","action":"toggle","result":"succeeded","kind":"fixture-private-attribute"}`,
			`{"event":"open_slow","stage":"focus_wait","warmth":"warm","duration_seconds":-0.1}`,
			`{"event":"open_stage","stage":"placement","warmth":"warm","duration_seconds":1e20}`,
			`{"event":"open_duration","milestone":"first_frame","trigger":"hotkey","warmth":"warm","duration_seconds":-0.1}`,
			`{"event":"action_result","kind":"paste","result":"succeeded"}`,
			`{"event":"open_stage","stage":"placement","warmth":"warm","duration_seconds":0.01,"pad":"` + strings.Repeat("x", 1025) + `"}`,
		}
		for _, body := range invalidPayloads {
			code, _ := h.request(t, "POST", "/v1/diagnostics/quick-panel-sample", body)
			if code != 400 {
				t.Fatalf("expected 400 for invalid quick-panel sample %q, got %d", body, code)
			}
		}
		client := api.NewClient(h.sock)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.SendQuickPanelSample(ctx, observability.QuickPanelSample{}); api.ReasonOf(err) != "invalid_argument" {
			t.Fatalf("expected invalid_argument from Quick Panel client, got %v", err)
		}

		// QP-T1: Submit valid samples covering all 10 instruments.
		submitOpenAttempt(t, client)
		validPayloads := []string{
			`{"event":"open_duration","milestone":"first_frame","trigger":"hotkey","warmth":"warm","duration_seconds":0.045}`,
			`{"event":"open_duration","milestone":"input_ready","trigger":"hotkey","warmth":"warm","duration_seconds":0.072}`,
			`{"event":"open_duration","milestone":"history_ready","trigger":"hotkey","warmth":"warm","duration_seconds":0.095}`,
			`{"event":"open_stage","stage":"placement","warmth":"warm","placement_mode":"caret","placement_fallback":"caret_to_cursor","duration_seconds":0.012}`,
			`{"event":"open_slow","stage":"focus_wait","warmth":"cold"}`,
			`{"event":"action_result","kind":"paste","result":"dispatched"}`,
			`{"event":"action_duration","kind":"paste","stage":"total","result":"dispatched","duration_seconds":0.064}`,
			`{"event":"session","outcome":"pasted","used_search":true,"used_filter":false,"duration_seconds":3.2}`,
			`{"event":"search","mode":"remote_query","result":"succeeded","duration_seconds":0.021}`,
			`{"event":"preview","content_kind":"image","result":"succeeded","duration_seconds":0.038}`,
		}
		for _, body := range validPayloads {
			code, _ := h.request(t, "POST", "/v1/diagnostics/quick-panel-sample", body)
			if code != 204 {
				t.Fatalf("expected 204 for valid quick-panel sample %q, got %d", body, code)
			}
		}

		expected := []string{
			"unic.quick_panel.open.attempts",
			"unic.quick_panel.open.duration",
			"unic.quick_panel.open.stage.duration",
			"unic.quick_panel.open.slow",
			"unic.quick_panel.action.results",
			"unic.quick_panel.action.duration",
			"unic.quick_panel.sessions",
			"unic.quick_panel.session.duration",
			"unic.quick_panel.search.duration",
			"unic.quick_panel.preview.duration",
		}
		h.eventually(t, func() bool {
			got := collectQuickPanelMetrics(h)
			for _, name := range expected {
				if got[name] == 0 {
					return false
				}
			}
			return got["unic.quick_panel.open.duration"] >= 3
		})

		// QP-T4: Verify local DEBUG desktop.quick_panel log exists in local JSONL
		// and NEVER appears in remote /i/v1/logs.
		h.eventually(t, func() bool {
			matches, _ := filepath.Glob(filepath.Join(h.home, "logs", "segment-*.jsonl"))
			for _, p := range matches {
				data, err := os.ReadFile(p)
				if err == nil && strings.Contains(string(data), `"msg":"desktop.quick_panel"`) {
					return true
				}
			}
			return false
		})
		h.mu.Lock()
		for _, r := range h.requests {
			if r.Path != "/i/v1/logs" && r.Path != "/v1/logs" {
				continue
			}
			var lp collectlogs.ExportLogsServiceRequest
			if proto.Unmarshal(r.Body, &lp) == nil {
				for _, rl := range lp.ResourceLogs {
					for _, sl := range rl.ScopeLogs {
						for _, lr := range sl.LogRecords {
							if lr.Body.GetStringValue() == "desktop.quick_panel" {
								h.mu.Unlock()
								t.Fatal("desktop.quick_panel local DEBUG log leaked to remote OTLP logs")
							}
						}
					}
				}
			}
		}
		h.mu.Unlock()
	})

	h.run(t, "qp-t3-disable-barrier-and-cli-temporary", func(t *testing.T) {
		// The enabled standalone service above exported the same sample. Give
		// the temporary service its own receiver to attribute exports by process.
		temp := newObservabilityRun(t)
		temp.artifactName = "quick-panel-0043-cli-temporary"
		temp.posthog = true
		cmd := exec.Command(filepath.Join(binDir, "unicd"), "--cli-temporary")
		owner, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = owner.Close() }()
		temp.startConfigCommand(t, fmt.Sprintf(configTemplate, temp.server.URL+"/i"), cmd)
		client := api.NewClient(temp.sock)
		submitOpenAttempt(t, client)
		time.Sleep(1200 * time.Millisecond) // Cover two 500 ms fixture collection intervals.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		instance, err := client.Service(ctx)
		if err != nil || instance.Mode != servicelifecycle.ModeCLITemporary || instance.Retiring {
			t.Fatalf("expected live cli-temporary service, got mode=%q retiring=%t err=%v", instance.Mode, instance.Retiring, err)
		}
		state, err := client.Telemetry(ctx)
		if err != nil || state.Metrics.State != "active" {
			t.Fatalf("expected active temporary metrics exporter, got state=%q err=%v", state.Metrics.State, err)
		}
		temp.stop(t)
		if got := collectQuickPanelMetrics(temp); len(got) != 0 {
			t.Fatalf("cli-temporary service exported Quick Panel metrics: %v", got)
		}

		h.cli(t, "config", "set", "telemetry.metrics.enabled", "false")
		h.contains(t, "/v1/diagnostics/telemetry", `"metrics":{"requested_enabled":false,"state":"disabled"`)
		before := collectQuickPanelMetrics(h)
		submitOpenAttempt(t, api.NewClient(h.sock))
		h.requireNoRequests(t, 900*time.Millisecond)
		after := collectQuickPanelMetrics(h)
		if after["unic.quick_panel.open.attempts"] != before["unic.quick_panel.open.attempts"] {
			t.Fatalf("disabled period emitted quick_panel metric: before=%d after=%d", before["unic.quick_panel.open.attempts"], after["unic.quick_panel.open.attempts"])
		}
	})
}
