package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestAuditRemoteReceiveTimeline(t *testing.T) {
	shotDir := os.Getenv("UNIC_AUDIT_SCREENSHOT_DIR")
	p2pChunks, relayChunks, manyP2P, manyRelay, skewP2P, skewRelay := 2, 1, 14, 6, 998, 2
	p2pTime, relayTime := int64(245), int64(0)
	for _, tc := range []struct {
		name     string
		theme    string
		width    int
		transfer *engineapi.AuditReceiveTransfer
		want     []string
	}{
		{
			name:  "mixed",
			theme: "light",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteHybrid), DeliveryMode: string(engineapi.DeliveryLive),
				P2P:   &engineapi.AuditReceivePath{Chunks: &p2pChunks, Bytes: 2048, DurationMs: &p2pTime},
				Relay: &engineapi.AuditReceivePath{Chunks: &relayChunks, Bytes: 1024, DurationMs: &relayTime},
			},
			want: []string{
				"P2P + 中转", "实时接收", "共 3 块 · 3.0 KB", "分块路径归属汇总",
				"P2P 接收", "2 块", "2.0 KB", "66.7%", "245 ms",
				"中转接收", "1 块", "1.0 KB", "33.3%", "0 ms",
			},
		},
		{
			name:  "p2p_chunked_dark_narrow",
			theme: "dark",
			width: 720,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteP2P), DeliveryMode: string(engineapi.DeliveryLive),
				P2P: &engineapi.AuditReceivePath{Chunks: &p2pChunks, Bytes: 2048, DurationMs: &p2pTime},
			},
			want: []string{
				"仅 P2P", "实时接收", "共 2 块 · 2.0 KB",
				"P2P 接收", "2 块", "100%", "245 ms",
				"中转接收", "0 块 · 未使用",
			},
		},
		{
			name:  "ordinary_stream",
			theme: "light",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteP2P), DeliveryMode: string(engineapi.DeliveryLive),
				P2P: &engineapi.AuditReceivePath{Bytes: 512, DurationMs: &p2pTime},
			},
			want: []string{
				"仅 P2P", "普通 P2P 流（未启用分块）",
				"分块不适用", "512 B", "245 ms", "未使用",
			},
		},
		{
			name:  "ordinary_stream_udp_direct",
			theme: "light",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteP2P), DeliveryMode: string(engineapi.DeliveryLive),
				P2P: &engineapi.AuditReceivePath{Bytes: 512, DurationMs: &p2pTime, TransportPath: "direct"},
			},
			want: []string{
				"仅 P2P（UDP 直连）", "P2P 直连流（UDP，未启用分块）",
				"P2P 接收 · UDP 直连", "512 B", "245 ms",
			},
		},
		{
			name:  "ordinary_stream_derp_relay",
			theme: "dark",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteP2P), DeliveryMode: string(engineapi.DeliveryLive),
				P2P: &engineapi.AuditReceivePath{Bytes: 512, DurationMs: &p2pTime, TransportPath: "derp"},
			},
			want: []string{
				"仅 P2P（DERP 中继）", "P2P 中继流（DERP，未启用分块）",
				"P2P 接收 · DERP 中继", "512 B", "245 ms",
			},
		},
		{
			name:  "hybrid_with_peer_relay",
			theme: "light",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteHybrid), DeliveryMode: string(engineapi.DeliveryLive),
				P2P:   &engineapi.AuditReceivePath{Chunks: &p2pChunks, Bytes: 2048, DurationMs: &p2pTime, TransportPath: "peer_relay"},
				Relay: &engineapi.AuditReceivePath{Chunks: &relayChunks, Bytes: 1024, DurationMs: &relayTime},
			},
			want: []string{
				"P2P（对等中继）+ 中转", "P2P 接收 · 对等中继", "中转接收",
			},
		},
		{
			name:  "relay_catchup",
			theme: "light",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteRelay), DeliveryMode: string(engineapi.DeliveryCatchup),
				Relay: &engineapi.AuditReceivePath{Chunks: &relayChunks, Bytes: 1024},
			},
			want: []string{
				"仅中转", "补收", "共 1 块 · 1.0 KB",
				"0 块 · 未使用", "1 块", "1.0 KB", "未记录",
			},
		},
		{
			name:  "high_chunk_count",
			theme: "dark",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteHybrid), DeliveryMode: string(engineapi.DeliveryLive),
				P2P:   &engineapi.AuditReceivePath{Chunks: &manyP2P, Bytes: 14336, DurationMs: &p2pTime},
				Relay: &engineapi.AuditReceivePath{Chunks: &manyRelay, Bytes: 6144, DurationMs: &relayTime},
			},
			want: []string{
				"P2P + 中转", "共 20 块 · 20.0 KB",
				"P2P · 14 块", "中转 · 6 块",
			},
		},
		{
			name:  "extreme_skew_1000_chunks",
			theme: "light",
			width: 1320,
			transfer: &engineapi.AuditReceiveTransfer{
				Route: string(engineapi.RouteHybrid), DeliveryMode: string(engineapi.DeliveryLive),
				P2P:   &engineapi.AuditReceivePath{Chunks: &skewP2P, Bytes: 998 * 1024, DurationMs: &p2pTime},
				Relay: &engineapi.AuditReceivePath{Chunks: &skewRelay, Bytes: 2 * 1024, DurationMs: &relayTime},
			},
			want: []string{
				"P2P + 中转", "共 1000 块 · 1000.0 KB",
				"P2P · 998 块", "99.8%", "0.2%", "998 块", "2 块",
			},
		},
		{
			name:  "old_record",
			theme: "light",
			width: 1320,
			want:  []string{"传输路径", "未记录", "旧记录未采集传输路径与分块明细。"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", tc.theme)
			d.page = "audit"
			trace := engineapi.AuditTraceSummary{
				TraceID: "trc_receive", Kind: "copy", Origin: "remote", EntryType: "receive",
				ContentType: "image", SizeBytes: 3072, Impact: "received",
				Stages: engineapi.AuditStageSummary{
					Capture: "ok", Processing: "ok", Commit: "ok", Sync: "skipped", Use: "unavailable", End: "active",
				},
			}
			d.live.Events.Close()
			fixtureAudit(d.live).Page.Loaded = true
			fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{trace}
			fixtureAudit(d.live).Page.SelectedID = trace.TraceID

			d.audit.ShowDetail()
			fixtureAudit(d.live).Page.Detail = &engineapi.AuditTraceDetail{Trace: trace, Steps: []engineapi.AuditStep{{
				Seq: 1, Stage: "capture", Type: "receive.admitted", Status: "ok", DurationMs: 7310,
				Meta: &engineapi.AuditStepMeta{ReceiveTransfer: tc.transfer},
			}}}
			d.audit.Observe(fixtureAudit(d.live).Page)
			tt := ui.NewTesterWith(func() { d.view() }, float32(tc.width), 820, ui.TesterOptions{})
			t.Cleanup(tt.Close)
			tt.Frame()
			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(shotDir, "receive-"+tc.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			for _, want := range append(tc.want, "接收阶段耗时 7.31 s") {
				if !tt.HasText(want) {
					t.Errorf("receive timeline missing %q", want)
				}
			}
		})
	}
}

func TestAuditSyncTargetTransportPathPills(t *testing.T) {
	shotDir := os.Getenv("UNIC_AUDIT_SCREENSHOT_DIR")
	for _, tc := range []struct {
		name          string
		transportPath string
		wantPrefix    string
		lanFailed     bool
	}{
		{name: "udp_direct", transportPath: "direct", wantPrefix: "P2P · UDP 直连"},
		{name: "derp_relay", transportPath: "derp", wantPrefix: "P2P · DERP 中继"},
		{name: "peer_relay", transportPath: "peer_relay", wantPrefix: "P2P · 对等中继"},
		{name: "unknown", transportPath: "unknown", wantPrefix: "P2P · 路径未知"},
		{name: "legacy_empty", transportPath: "", wantPrefix: "P2P"},
		{name: "lan_failed", wantPrefix: "局域网直传", lanFailed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "light")
			d.page = "audit"
			trace := engineapi.AuditTraceSummary{
				TraceID: "trc_sync", Kind: "copy", Origin: "local_system", EntryType: "observe",
				ContentType: "text", SizeBytes: 128, Impact: "synced",
				Stages: engineapi.AuditStageSummary{
					Capture: "ok", Processing: "ok", Commit: "ok", Sync: "ok", Use: "unavailable", End: "active",
				},
			}
			d.live.Events.Close()
			fixtureAudit(d.live).Page.Loaded = true
			fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{trace}
			fixtureAudit(d.live).Page.SelectedID = trace.TraceID

			d.audit.ShowDetail()
			fixtureAudit(d.live).Page.Detail = &engineapi.AuditTraceDetail{
				Trace: trace,
				Steps: []engineapi.AuditStep{
					{
						Seq: 1, Stage: "sync", Type: "sync.target_route", Status: "in_flight",
						AttemptID: "att_1",
						Meta: &engineapi.AuditStepMeta{
							TargetID: "dev-1", BackendID: "builtin.tailcat", Route: "p2p", TransportPath: "unknown",
						},
					},
					{
						Seq: 2, Stage: "sync", Type: "sync.target_result", Status: "ok",
						AttemptID: "att_1",
						Meta: &engineapi.AuditStepMeta{
							TargetID: "dev-1", BackendID: "builtin.tailcat", Route: "p2p", TransportPath: tc.transportPath,
						},
					},
				},
				Attempts: []engineapi.AuditAttempt{{
					AttemptID:   "att_1",
					Trigger:     "auto",
					Disposition: "queued",
					Targets: []engineapi.AuditTarget{{
						TargetID:     "dev-1",
						TargetKind:   "device",
						BackendID:    "builtin.tailcat",
						Status:       "sent",
						ReceiptStage: "remote_received",
						P2POutcome:   "remote_received",
					}},
				}},
			}
			if tc.transportPath == "" {
				fixtureAudit(d.live).Page.Detail.Steps[0].Meta.TransportPath = ""
			}
			if tc.lanFailed {
				for i := range fixtureAudit(d.live).Page.Detail.Steps {
					fixtureAudit(d.live).Page.Detail.Steps[i].Meta.Route = string(engineapi.RouteLANDirect)
				}
				result := &fixtureAudit(d.live).Page.Detail.Steps[1]
				result.Status = "failed"
				result.ReasonCode = "transport_error"
				target := &fixtureAudit(d.live).Page.Detail.Attempts[0].Targets[0]
				target.Status = "failed"
				target.ReceiptStage = ""
				target.P2POutcome = ""
				target.ReasonCode = result.ReasonCode
			}
			d.audit.Observe(fixtureAudit(d.live).Page)
			tt := ui.NewTesterWith(func() { d.view() }, 1320, 820, ui.TesterOptions{})
			t.Cleanup(tt.Close)
			tt.Frame()
			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(shotDir, "sync-"+tc.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if !tt.HasText(tc.wantPrefix) {
				t.Errorf("sync target pill missing %q", tc.wantPrefix)
			}
			if tc.lanFailed && (!tt.HasText("原因") || !tt.HasText("传输错误") || tt.HasText("transport_error")) {
				t.Error("LAN failure must show a localized transport error as a reason")
			}
		})
	}
}

func TestAuditWorkspaceReadOnlyView(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", theme)
			d.live.Events.Close()
			fixtureAudit(d.live).Page.Loaded = true
			fixtureAudit(d.live).Page.Availability = engineapi.AuditAvailability{
				Status:        "degraded",
				Degraded:      true,
				DroppedCount:  3,
				RetentionDays: 30,
			}
			fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{
				{
					TraceID:       "trc_blocked_1",
					Kind:          "copy",
					Origin:        "local_system",
					SourceAppID:   "com.agilebits.onepassword7",
					SourceAppName: "1Password",
					ContentType:   "text",
					SizeBytes:     32,
					Impact:        "blocked",
					PrimaryReason: "api_token",
					CreatedMs:     nowMs,
					UpdatedMs:     nowMs,
					Stages: engineapi.AuditStageSummary{
						Capture:    "ok",
						Processing: "blocked",
						Commit:     "blocked",
						Sync:       "blocked",
						Use:        "unavailable",
						End:        "terminated",
					},
				},
				{
					TraceID:          "trc_restart_2",
					Kind:             "copy",
					Origin:           "explicit",
					HistoryID:        "hist_deleted_1",
					ContentType:      "image",
					SizeBytes:        4096,
					Impact:           "unknown",
					Incomplete:       true,
					IncompleteReason: "service_restart",
					CreatedMs:        nowMs - 1000,
					UpdatedMs:        nowMs - 1000,
					Stages: engineapi.AuditStageSummary{
						Capture:    "ok",
						Processing: "ok",
						Commit:     "ok",
						Sync:       "unknown",
						Use:        "unavailable",
						End:        "deleted",
					},
				},
			}
			fixtureAudit(d.live).Page.SelectedID = "trc_restart_2"

			fixtureAudit(d.live).Page.DetailHistoryAvailable = false

			fixtureAudit(d.live).Page.Detail = &engineapi.AuditTraceDetail{
				Trace: fixtureAudit(d.live).Page.Traces[1],
				Steps: []engineapi.AuditStep{
					{Seq: 1, Stage: "capture", Type: "capture.admitted", Status: "ok", AtMs: nowMs - 1000, DurationMs: 1},
					{Seq: 2, Stage: "commit", Type: "commit.stored", Status: "ok", AtMs: nowMs - 995, DurationMs: 2},
					{Seq: 3, Stage: "sync", Type: "sync.attempt_started", Status: "unknown", AtMs: nowMs - 990, DurationMs: 0, ReasonCode: "service_restart"},
					{Seq: 4, Stage: "end", Type: "end.history_deleted", Status: "ok", AtMs: nowMs - 500, DurationMs: 0},
				},
				Attempts: []engineapi.AuditAttempt{
					{
						AttemptID:   "att_1",
						OperationID: "op_1",
						Trigger:     "explicit",
						Disposition: "unknown",
						ReasonCode:  "service_restart",
						StartedMs:   nowMs - 990,
						InFlight:    false,
						Targets: []engineapi.AuditTarget{
							{
								TargetID:     "peer-alpha",
								TargetKind:   "device",
								BackendID:    "builtin.tailcat",
								Status:       "sent",
								ReceiptStage: "remote_received",
								P2POutcome:   "remote_received",
								RelayOutcome: "relay_stored",
								UpdatedMs:    nowMs - 950,
							},
						},
					},
				},
			}

			d.audit.Observe(fixtureAudit(d.live).Page)
			tt := ui.NewTesterWith(func() { d.view() }, 1200, 820, ui.TesterOptions{Dark: theme == "dark"})
			t.Cleanup(tt.Close)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			// Activity Rail must expose "审计日志" and switch to the audit workspace.
			if _, ok := tt.AccessByRole(ui.RoleTab, "审计日志"); !ok {
				if _, ok2 := tt.AccessByRole(ui.RoleButton, "审计日志"); !ok2 {
					t.Fatalf("Activity Rail missing 审计日志 item")
				}
			}
			if err := tt.Click("审计日志"); err != nil {
				t.Fatalf("switch to audit workspace: %v", err)
			}
			if d.page != "audit" {
				t.Fatalf("expected page=audit after clicking rail item, got %q", d.page)
			}

			if err := tt.Click("白名单 JSON"); err != nil {
				t.Fatal(err)
			}
			// Verify resend is disabled when original history is unavailable.
			btn, ok := tt.AccessByRole(ui.RoleButton, "重新发送不可用")
			if !ok {
				t.Fatalf("expected disabled resend button when original history is unavailable")
			}
			if !btn.Disabled {
				t.Fatalf("expected resend button to be disabled when history is unavailable")
			}
		})
	}
}

func TestAuditWorkspaceRefreshesOnServiceEvent(t *testing.T) {
	d := newFixtureDesktop(t, "audit", "light")
	desktop := &Desktop{d: d}
	view := ui.NewTester(desktop.View, 1280, 820)
	t.Cleanup(view.Close)
	proof.WaitView(t, view, func() bool { return fixtureAudit(d.live).Page.Loaded && !fixtureAudit(d.live).Page.ListFailed })
	days := 7
	if fixtureAudit(d.live).Page.Availability.RetentionDays == days {
		days = 90
	}
	if err := fixtureSession(d.live).Client.SetAuditRetention(t.Context(), days); err != nil {
		t.Fatal(err)
	}
	proof.WaitView(t, view, func() bool {
		return fixtureAudit(d.live).Page.Availability.RetentionDays == days && view.HasText(fmt.Sprintf("保留 %d 天", days))
	})
}

// Hold the first real list response at the client boundary. Leaving the
// workspace must cancel its request before the service read timeout.
type auditVisitProbe struct {
	reads           atomic.Int32
	held, cancelled atomic.Bool
}

func (p *auditVisitProbe) wrap(next http.RoundTripper) http.RoundTripper {
	return browsingTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/audit/traces" || p.reads.Add(1) != 1 {
			return next.RoundTrip(r)
		}
		res, err := next.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		defer func() { _ = res.Body.Close() }()
		p.held.Store(true)
		<-r.Context().Done()
		err = r.Context().Err()
		p.cancelled.Store(errors.Is(err, context.Canceled))
		return nil, err
	})
}

// Exercise the production audit workspace and local API with an isolated unicd.
// The export destination stands in for the native save dialog.
// Audit management needs one trace and a service restart. Its fixture has its
// own deadline so earlier history, preview, and send work cannot expire it.
func scenarioAuditManagement(t *testing.T) {
	t.Run("history-actions", checkAuditHistoryActions)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	private, err := os.MkdirTemp("/tmp", "uaudit-")
	if err != nil {
		t.Fatal(err)
	}
	checks := []string{"Software fixture checked the original history ID, single delivery action, disabled resend, inspector and return paths"}
	receipt := map[string]any{"native_ui": false, "renderer": "software", "system_clipboard": false}
	defer func() {
		if err := os.RemoveAll(private); err != nil {
			t.Error(err)
		}
		writeLiveServiceReceipt(t, receipt, checks)
	}()

	exe := filepath.Join(private, "unicd")
	buildLiveDaemon(ctx, t, exe)
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(binary)
	receipt["unicd_sha256"] = hex.EncodeToString(hash[:])
	home := filepath.Join(private, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	const config = "[audit]\nenabled=true\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n[desktop]\nlanguage=\"zh-CN\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	serviceReady := func() bool {
		_, err := client.Status(ctx)
		return err == nil
	}
	stop := startLiveDaemon(ctx, t, exe, home)
	defer stop()
	waitLiveService(ctx, t, "Audit Log service startup", serviceReady)
	if _, err := client.Submit(ctx, api.SubmitInput{
		RequestID: "audit-management",
		Snapshot:  clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte("Audit Log acceptance")}}},
	}); err != nil {
		t.Fatal(err)
	}

	var visit auditVisitProbe
	desktopClient := api.NewClient(client.Path)
	desktopClient.WrapTransport(visit.wrap)
	defer func() {
		receipt["desktop_audit_list_reads"] = visit.reads.Load()
		receipt["first_audit_read_cancelled"] = visit.cancelled.Load()
	}()
	desktop := fixtureDesktopWithAudit(ctx, desktopClient, true)
	defer desktop.Close()
	spin := func(label string, ready func() bool) {
		t.Helper()
		waitLiveService(ctx, t, label, func() bool {
			desktop.d.live.advance(desktop.d)
			return ready()
		})
	}
	spin("Audit Log Desktop settings", func() bool {
		return desktop.d.live.Browse.Loaded && desktop.d.live.Browse.CurrentLanguage() == "zh-CN"
	})
	auditClearID, auditCSV := checkAuditManagement(ctx, t, desktop, client, &visit, spin)
	checks = append(checks,
		"Leaving Audit Log cancels its first list request and reopening reads the trace from the service",
		"Diagnostics and privacy toggles audit and performance in the running daemon, preserving the original trace")
	exportHash := sha256.Sum256(auditCSV)
	receipt["audit_export_sha256"] = hex.EncodeToString(exportHash[:])
	receipt["audit_clear_trace_id"] = auditClearID
	checks = append(checks, "Audit Log exports the selected trace as CSV; retention updates in place; cancel preserves audit data; confirm clears audit and shows its receipt")

	stop()
	stopRestarted := startLiveDaemon(ctx, t, exe, home)
	defer stopRestarted()
	waitLiveService(ctx, t, "Audit Log service restart", serviceReady)
	retainedAudit, err := client.ListAuditTraces(ctx, engineapi.AuditListQuery{TraceID: auditClearID})
	if err != nil || retainedAudit.Availability.RetentionDays != 7 || len(retainedAudit.Traces) != 1 || retainedAudit.Traces[0].TraceID != auditClearID {
		t.Fatalf("clear receipt or retention missing after restart: %v", err)
	}
	checks = append(checks, "audit retention and clear receipt survive service restart")
}

func checkAuditManagement(ctx context.Context, t *testing.T, desktop *Desktop, client *api.Client, visit *auditVisitProbe, spin func(string, func() bool)) (string, []byte) {
	t.Helper()
	d := desktop.d
	type exportResult struct {
		data []byte
		err  error
	}
	exports := make(chan exportResult, 1)
	desktop.SetAuditExporter(func(_ context.Context, _ string, write func(io.Writer) error) (string, error) {
		var output bytes.Buffer
		err := write(&output)
		exports <- exportResult{output.Bytes(), err}
		return "audit.csv", err
	})
	tt := ui.NewTesterWith(desktop.View, 1200, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	t.Cleanup(tt.Close)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	choose := func(role ui.AccessRole, trigger, option string) {
		t.Helper()
		control, ok := tt.AccessByRole(role, trigger)
		if !ok || control.Disabled || control.Offscreen {
			t.Fatalf("audit control %q unavailable", trigger)
		}
		tt.ClickAt(control.Bounds.Center())
		if err := boarduiChooseMenu(tt, option); err != nil {
			t.Fatal(err)
		}
	}
	click("设置")
	click("诊断与隐私")
	for _, enabled := range []bool{false, true} {
		sw, ok := tt.AccessByRole(ui.RoleSwitch, "本地审计与性能统计")
		if !ok || sw.Offscreen {
			t.Fatal("local audit switch missing")
		}
		tt.Advance(500 * time.Millisecond)
		tt.ClickAt(sw.Bounds.Center())
		spin("apply audit switch", func() bool {
			tt.Frame()
			return !d.live.Busy && (d.audit != nil) == enabled && fixtureSession(d.live).Settings.Current().Config.Audit.Enabled == enabled
		})
		_, err := client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{Window: "1h"})
		if (err == nil) != enabled || fixtureSession(d.live).Settings.Current().Config.Telemetry.Enabled || len(fixtureSession(d.live).Settings.Current().RestartRequired) > 0 {
			t.Fatalf("unexpected performance or config state after toggle to %t: %v", enabled, err)
		}
	}
	if visit.reads.Load() != 0 {
		t.Fatal("the hidden Audit Log workspace read traces")
	}
	click("审计日志")
	spin("hold first Audit Log response", func() bool {
		tt.Frame()
		return visit.held.Load() && fixtureAudit(d.live).Page.Loading
	})
	click("历史")
	spin("cancel Audit Log read on leaving", func() bool {
		tt.Frame()
		return visit.cancelled.Load()
	})
	if d.page != "history" || fixtureAudit(d.live).Page.Loading || fixtureAudit(d.live).Page.Loaded || fixtureAudit(d.live).Page.ListFailed || visit.reads.Load() != 1 {
		t.Fatal("the cancelled Audit Log visit accepted a result or started another read")
	}
	click("审计日志")
	spin("audit workspace loaded", func() bool {
		tt.Frame()
		return fixtureAudit(d.live).Page.Detail != nil && !fixtureAudit(d.live).Page.Loading
	})
	if visit.reads.Load() < 2 || fixtureAudit(d.live).Page.ListFailed || fixtureAudit(d.live).Page.Detail.Trace.TraceID != fixtureAudit(d.live).Page.SelectedID {
		t.Fatal("reopening Audit Log did not fetch the selected trace")
	}
	selected := fixtureAudit(d.live).Page.SelectedID
	choose(ui.RoleMenuButton, "管理审计日志", "导出审计日志…")
	choose(ui.RolePopUpButton, "导出范围", "当前追踪")
	choose(ui.RolePopUpButton, "文件格式", "CSV")
	click("选择保存位置…")
	spin("audit export completed", func() bool {
		tt.Frame()
		return len(exports) == 1 && fixtureAudit(d.live).Page.ExportSince.IsZero()
	})
	exported := <-exports
	if exported.err != nil {
		t.Fatal(exported.err)
	}
	rows, err := csv.NewReader(bytes.NewReader(exported.data)).ReadAll()
	if err != nil || len(rows) != 2 || len(rows[1]) != 7 || rows[1][0] != selected {
		t.Fatalf("CSV export did not contain just the selected trace: %v", err)
	}
	var exportedDetail engineapi.AuditTraceDetail
	if err := json.Unmarshal([]byte(rows[1][6]), &exportedDetail); err != nil || exportedDetail.Trace.TraceID != selected {
		t.Fatalf("CSV step evidence missing: %v", err)
	}

	choose(ui.RoleMenuButton, "管理审计日志", "审计日志保留期…")
	choose(ui.RolePopUpButton, "审计日志保留期", "7 天")
	click("保存")
	spin("retention visible", func() bool {
		tt.Frame()
		return !d.audit.DialogOpen() && fixtureAudit(d.live).Page.Availability.RetentionDays == 7 && !fixtureAudit(d.live).Page.Loading
	})
	choose(ui.RoleMenuButton, "管理审计日志", "清空审计日志…")
	click("取消")
	if _, err := client.GetAuditTrace(ctx, selected); err != nil {
		t.Fatalf("cancel changed an audit record: %v", err)
	}
	choose(ui.RoleMenuButton, "管理审计日志", "清空审计日志…")
	click("清空")
	spin("clear receipt visible", func() bool {
		tt.Frame()
		return !d.audit.DialogOpen() && !fixtureAudit(d.live).Page.Loading && fixtureAudit(d.live).Page.Detail != nil && fixtureAudit(d.live).Page.Detail.Trace.EntryType == "audit.cleared"
	})
	if len(fixtureAudit(d.live).Page.Traces) != 1 || fixtureAudit(d.live).Page.SelectedID == selected {
		t.Fatal("cleared audit records are still visible")
	}
	receiptID := fixtureAudit(d.live).Page.SelectedID
	click("历史")
	return receiptID, exported.data
}

func TestAuditWorkspacePrototypeVisualParity(t *testing.T) {
	now := time.Now()
	nowMs := now.UnixMilli()
	yestMs := now.Add(-26 * time.Hour).UnixMilli()
	boolTrue := true
	boolFalse := false
	shotDir := os.Getenv("UNIC_AUDIT_SCREENSHOT_DIR")

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "audit", theme)
			d.live.Events.Close()
			fixtureAudit(d.live).Page.Loaded = true
			fixtureAudit(d.live).Page.Availability = engineapi.AuditAvailability{
				Status:        "ok",
				RetentionDays: 30,
			}
			d.live.Browse.Sources = []browse.Source{
				{ID: "dev-iphone", Name: "iPhone 16 Pro"},
				{ID: "dev-win", Name: "Windows 台式机"},
			}
			fixtureSession(d.live).Devices.Accept(api.Status{Peers: []api.PeerStatus{{ID: "external:wetype", Name: "微信输入法", Kind: "external"}}}, false)
			fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{
				{
					TraceID:           "trc_89214_abcdef01",
					Kind:              "copy",
					Origin:            "local_system",
					HistoryID:         "hist_89214",
					SourceAppID:       "pl.maketheweb.cleanshotx",
					SourceAppName:     "CleanShot X",
					SourceAppPlatform: "macOS",
					ContentType:       "image",
					SizeBytes:         1908408,
					Impact:            "synced",
					CreatedMs:         nowMs - 120000,
					UpdatedMs:         nowMs - 118000,
					TargetIDs:         []string{"dev-iphone", "dev-win", "external:wetype"},
					AttemptCount:      1,
					Stages: engineapi.AuditStageSummary{
						Capture:    "ok",
						Processing: "ok",
						Commit:     "ok",
						Sync:       "pending",
						Use:        "ok",
						End:        "active",
					},
				},
				{
					TraceID:       "trc_block_01_998877",
					Kind:          "copy",
					Origin:        "host_block",
					SourceAppID:   "com.1password.1password",
					SourceAppName: "1Password",
					OSMarker:      "org.nspasteboard.ConcealedType",
					ContentType:   "text",
					SizeBytes:     -1,
					Impact:        "blocked",
					PrimaryReason: "concealed_type",
					CreatedMs:     nowMs - 300000,
					UpdatedMs:     nowMs - 300000,
					Stages: engineapi.AuditStageSummary{
						Capture:    "blocked",
						Processing: "skipped",
						Commit:     "skipped",
						Sync:       "skipped",
						Use:        "skipped",
						End:        "terminated",
					},
				},
				{
					TraceID:       "trc_89195_token001",
					Kind:          "copy",
					Origin:        "local_system",
					HistoryID:     "hist_89195",
					SourceAppID:   "com.apple.Terminal",
					SourceAppName: "Terminal",
					ContentType:   "text",
					SizeBytes:     56,
					Impact:        "blocked",
					PrimaryReason: "api_token",
					CreatedMs:     nowMs - 3600000,
					UpdatedMs:     nowMs - 3600000,
					Stages: engineapi.AuditStageSummary{
						Capture:    "ok",
						Processing: "blocked",
						Commit:     "ok",
						Sync:       "blocked",
						Use:        "skipped",
						End:        "active",
					},
				},
				{
					TraceID:          "trc_89132_timeout",
					Kind:             "copy",
					Origin:           "local_system",
					HistoryID:        "hist_89132",
					SourceAppID:      "company.thebrowser.Browser",
					SourceAppName:    "Arc",
					ContentType:      "text",
					SizeBytes:        146,
					Impact:           "failed",
					Incomplete:       true,
					IncompleteReason: "service_restart",
					CreatedMs:        yestMs,
					UpdatedMs:        yestMs,
					TargetIDs:        []string{"dev-iphone", "dev-win"},
					AttemptCount:     2,
					Stages: engineapi.AuditStageSummary{
						Capture:    "ok",
						Processing: "failed",
						Commit:     "ok",
						Sync:       "unknown",
						Use:        "skipped",
						End:        "active",
					},
				},
			}
			fixtureAudit(d.live).Page.SelectedID = fixtureAudit(d.live).Page.Traces[0].TraceID

			fixtureAudit(d.live).Page.DetailHistoryAvailable = true
			fixtureAudit(d.live).Page.Detail = &engineapi.AuditTraceDetail{
				Trace: fixtureAudit(d.live).Page.Traces[0],
				Steps: []engineapi.AuditStep{
					{Seq: 1, Stage: "capture", Type: "capture.admitted", Status: "ok", AtMs: nowMs - 120000, DurationMs: 2},
					{Seq: 2, Stage: "processing", Type: "processor.guard", Status: "ok", AtMs: nowMs - 119998, DurationMs: 1, ActorID: "builtin.security", Meta: &engineapi.AuditStepMeta{Persist: &boolTrue, Sync: &boolTrue}},
					{Seq: 3, Stage: "processing", Type: "processor.annotate", Status: "ok", AtMs: nowMs - 119997, DurationMs: 3, ActorID: "builtin.classify", Meta: &engineapi.AuditStepMeta{AddedTags: []string{"#截图", "#图片"}}},
					{Seq: 4, Stage: "processing", Type: "enrich.completed", Status: "ok", AtMs: nowMs - 119980, DurationMs: 14, ActorID: "builtin.preview"},
					{Seq: 5, Stage: "commit", Type: "commit.stored", Status: "ok", AtMs: nowMs - 119990, DurationMs: 5},
					{Seq: 6, Stage: "use", Type: "use.action_finished", Status: "ok", AtMs: nowMs - 60000, DurationMs: 420, ActorID: "unic.wenshushu", Meta: &engineapi.AuditStepMeta{ActionKey: "share.temp_link", ExternalEffect: "confirmed"}},
				},
				Attempts: []engineapi.AuditAttempt{
					{
						AttemptID:   "att_89214_1",
						OperationID: "op_89214_1",
						Trigger:     "auto",
						Disposition: "partial",
						StartedMs:   nowMs - 119985,
						FinishedMs:  nowMs - 118565,
						Targets: []engineapi.AuditTarget{
							{TargetID: "dev-iphone", TargetKind: "device", BackendID: "builtin.tailcat", Status: "sent", ReceiptStage: "remote_received", P2POutcome: "remote_received", UpdatedMs: nowMs - 119967},
							{TargetID: "dev-win", TargetKind: "device", BackendID: "builtin.tailcat", Status: "sent", ReceiptStage: "relay_stored", P2POutcome: "timeout", RelayOutcome: "relay_stored", UpdatedMs: nowMs - 118565},
							{TargetID: "external:wetype", TargetKind: "channel", BackendID: "external.wetype", Status: "skipped", ReasonCode: "policy_filtered", UpdatedMs: nowMs - 119985},
						},
					},
				},
				ChildTraceIDs: []string{"trc_89215_child"},
			}
			_ = boolFalse
			d.audit.Observe(fixtureAudit(d.live).Page)

			var copied string
			d.live.Browse.CopyText = func(s string) error { copied = s; return nil }

			tt := ui.NewTesterWith(func() { d.view() }, 1320, 820, ui.TesterOptions{Dark: theme == "dark"})
			t.Cleanup(tt.Close)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			tt.Frame()

			if !tt.HasText("复制生命周期追踪") {
				t.Fatalf("missing workspace header title")
			}
			if !tt.HasText("捕获") || !tt.HasText("同步") || !tt.HasText("终结") {
				t.Fatalf("missing 6-stage interactive ribbon")
			}
			if !tt.HasText("时间线") || !tt.HasText("白名单 JSON") {
				t.Fatalf("missing inspector view mode segmented control")
			}
			if !tt.HasText("本机存储") {
				t.Fatalf("missing sidebar storage card")
			}

			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(shotDir, "audit-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}

			// Test Copy Trace ID pill
			if err := tt.Click("复制 Trace ID"); err != nil {
				t.Fatalf("click copy trace ID: %v", err)
			}
			if copied != fixtureAudit(d.live).Page.Traces[0].TraceID {
				t.Fatalf("copied=%q, want %q", copied, fixtureAudit(d.live).Page.Traces[0].TraceID)
			}

			// Test switching to Allowlisted JSON view
			if err := tt.Click("白名单 JSON"); err != nil {
				t.Fatalf("click json mode: %v", err)
			}
			if !tt.HasText("白名单结构化字段") {
				t.Fatalf("expected JSON view after clicking 白名单 JSON")
			}
			if !tt.HasText("复制 JSON") {
				t.Fatalf("missing copy JSON button in structured view")
			}

			// Verify medium split width (1080x760) & narrow single-pane (920x760)
			if theme == "dark" {
				if err := tt.Focus("时间线"); err != nil {
					t.Fatal(err)
				}
				tt.Key(0, ui.KeySpace)
				if !tt.HasText("阶段证据时间线") {
					t.Fatal("keyboard selection did not restore the timeline")
				}
				tt1080 := ui.NewTesterWith(func() { d.view() }, 1080, 760, ui.TesterOptions{Dark: true})
				t.Cleanup(tt1080.Close)
				tt1080.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
				tt1080.Frame()
				tt1080.Frame()
				if shotDir != "" {
					f, err := os.Create(filepath.Join(shotDir, "audit-1080-split.png"))
					if err == nil {
						_ = png.Encode(f, tt1080.Image())
						_ = f.Close()
					}
				}

				tt920 := ui.NewTesterWith(func() { d.view() }, 920, 760, ui.TesterOptions{Dark: true})

				t.Cleanup(tt920.Close)
				tt920.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
				tt920.Frame()
				tt920.Frame()
				if shotDir != "" {
					f, err := os.Create(filepath.Join(shotDir, "audit-920-list.png"))
					if err == nil {
						_ = png.Encode(f, tt920.Image())
						_ = f.Close()
					}
				}
				// Click first trace to enter full-width detail view
				if err := tt920.Click("CleanShot X 复制图片 · 1.8 MB"); err != nil {
					t.Fatalf("click trace in 920px single pane: %v", err)
				}
				tt920.Frame()
				if !tt920.HasText("← 返回追踪列表") {
					t.Fatalf("expected single-pane detail view with back button at 920px")
				}
				if shotDir != "" {
					f, err := os.Create(filepath.Join(shotDir, "audit-920-detail.png"))
					if err == nil {
						_ = png.Encode(f, tt920.Image())
						_ = f.Close()
					}
				}
			}
		})
	}
}

func TestAuditDetailSwitchStabilityAndMotion(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	traceA := engineapi.AuditTraceSummary{
		TraceID:       "trc_switch_a",
		Kind:          "copy",
		Origin:        "local_system",
		SourceAppName: "AlphaApp",
		ContentType:   "text",
		SizeBytes:     42,
		Impact:        "synced",
		CreatedMs:     nowMs - 2000,
		UpdatedMs:     nowMs - 2000,
		Stages: engineapi.AuditStageSummary{
			Capture: "ok", Processing: "ok", Commit: "ok", Sync: "ok", Use: "skipped", End: "active",
		},
	}
	traceB := engineapi.AuditTraceSummary{
		TraceID:       "trc_switch_b",
		Kind:          "copy",
		Origin:        "local_system",
		SourceAppName: "BetaApp",
		ContentType:   "image",
		SizeBytes:     2048,
		Impact:        "blocked",
		PrimaryReason: "api_token",
		CreatedMs:     nowMs - 1000,
		UpdatedMs:     nowMs - 1000,
		Stages: engineapi.AuditStageSummary{
			Capture: "ok", Processing: "blocked", Commit: "skipped", Sync: "blocked", Use: "skipped", End: "terminated",
		},
	}
	detailA := engineapi.AuditTraceDetail{
		Trace: traceA,
		Steps: []engineapi.AuditStep{{Seq: 1, Stage: "capture", Type: "capture.admitted", Status: "ok", AtMs: nowMs - 2000}},
	}
	detailB := engineapi.AuditTraceDetail{
		Trace: traceB,
		Steps: []engineapi.AuditStep{{Seq: 1, Stage: "capture", Type: "capture.admitted", Status: "ok", AtMs: nowMs - 1000}},
	}

	t.Run("cached-switch-animates-without-loading-flash", func(t *testing.T) {
		d := newFixtureDesktop(t, "audit", "dark")
		d.live.Events.Close()
		fixtureAudit(d.live).Page.Loaded = true
		fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{traceA, traceB}
		fixtureAudit(d.live).Page.SelectedID = traceA.TraceID
		fixtureAudit(d.live).Page.Detail = &detailA

		d.audit.Observe(fixtureAudit(d.live).Page)
		fixtureAudit(d.live).CacheDetail(detailA, true)
		fixtureAudit(d.live).CacheDetail(detailB, false)

		tt := ui.NewTesterWith(func() { d.view() }, 1280, 800, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Frame()

		regBefore, ok := tt.AccessByRole(ui.RoleRegion, "追踪详情")
		if !ok {
			t.Fatal("missing inspector region before switch")
		}

		// Switch A -> B: cached detail appears immediately without a loading placeholder,
		// and uses stationary fade-in without shifting horizontally away from the divider.
		if err := tt.Click(d.audit.TraceTitle(traceB)); err != nil {
			t.Fatalf("click trace B: %v", err)
		}
		if tt.HasText("正在加载追踪详情…") {
			t.Fatal("unexpected loading flash when switching to cached audit trace")
		}
		if fixtureAudit(d.live).Page.Detail == nil || fixtureAudit(d.live).Page.Detail.Trace.TraceID != traceB.TraceID {
			t.Fatalf("expected detail B immediately, got %+v", fixtureAudit(d.live).Page.Detail)
		}
		regMid, ok := tt.AccessByRole(ui.RoleRegion, "追踪详情")
		if !ok {
			t.Fatal("missing inspector region mid-switch")
		}
		if regMid.Bounds.X != regBefore.Bounds.X {
			t.Fatalf("expected stationary inspector without horizontal gap: before.X=%v mid.X=%v", regBefore.Bounds.X, regMid.Bounds.X)
		}

		tt.Advance(300 * time.Millisecond)
		regAfter, ok := tt.AccessByRole(ui.RoleRegion, "追踪详情")
		if !ok {
			t.Fatal("missing inspector region after switch")
		}
		if regAfter.Bounds.X != regBefore.Bounds.X {
			t.Fatalf("expected inspector to settle at X=%v, got %v", regBefore.Bounds.X, regAfter.Bounds.X)
		}

		// Switch B -> A back and forth: still no loading flash.
		if err := tt.Click(d.audit.TraceTitle(traceA)); err != nil {
			t.Fatalf("click trace A: %v", err)
		}
		if tt.HasText("正在加载追踪详情…") {
			t.Fatal("unexpected loading flash when switching back to trace A")
		}
		if fixtureAudit(d.live).Page.Detail == nil || fixtureAudit(d.live).Page.Detail.Trace.TraceID != traceA.TraceID {
			t.Fatalf("expected detail A immediately, got %+v", fixtureAudit(d.live).Page.Detail)
		}
	})

	t.Run("uncached-live-switch-keeps-previous-detail-until-loaded", func(t *testing.T) {
		d := newFixtureDesktop(t, "audit", "dark")
		d.live.Events.Close()
		fixtureAudit(d.live).Page.Loaded = true
		fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{traceA, traceB}
		fixtureAudit(d.live).Page.SelectedID = traceA.TraceID
		fixtureAudit(d.live).Page.Detail = &detailA

		d.audit.Observe(fixtureAudit(d.live).Page)
		fixtureAudit(d.live).CacheDetail(detailA, true)

		// Select uncached traceB in live mode: previous detail stays visible (no blank flash).
		fixtureAudit(d.live).Select(traceB.TraceID, false)
		if fixtureAudit(d.live).Page.Detail == nil || fixtureAudit(d.live).Page.Detail.Trace.TraceID != traceA.TraceID {
			t.Fatalf("expected previous detail A to stay visible while B loads, got %+v", fixtureAudit(d.live).Page.Detail)
		}
		d.live.Events.Close()

		tt := ui.NewTesterWith(func() { d.view() }, 1280, 800, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Frame()
		if tt.HasText("正在加载追踪详情…") {
			t.Fatal("unexpected loading placeholder while previous detail is kept visible")
		}
		if !tt.HasText("AlphaApp") {
			t.Fatal("expected previous trace detail content to remain stable while loading")
		}
	})

	t.Run("reduce-motion-disables-slide", func(t *testing.T) {
		d := newFixtureDesktop(t, "audit", "dark")
		d.live.Events.Close()
		fixtureAudit(d.live).Page.Loaded = true
		fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{traceA, traceB}
		fixtureAudit(d.live).Page.SelectedID = traceA.TraceID
		fixtureAudit(d.live).Page.Detail = &detailA

		d.audit.Observe(fixtureAudit(d.live).Page)
		fixtureAudit(d.live).CacheDetail(detailA, true)
		fixtureAudit(d.live).CacheDetail(detailB, false)

		tt := ui.NewTesterWith(func() { d.view() }, 1280, 800, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Frame()
		regBefore, _ := tt.AccessByRole(ui.RoleRegion, "追踪详情")

		if err := tt.Click(d.audit.TraceTitle(traceB)); err != nil {
			t.Fatalf("click trace B: %v", err)
		}
		regAfter, _ := tt.AccessByRole(ui.RoleRegion, "追踪详情")
		if regAfter.Bounds.X != regBefore.Bounds.X {
			t.Fatalf("expected no horizontal slide under ReduceMotion: before.X=%v after.X=%v", regBefore.Bounds.X, regAfter.Bounds.X)
		}
	})

	t.Run("header-height-stays-fixed-across-long-and-short-sources", func(t *testing.T) {
		shortTrace := traceA
		shortTrace.TraceID = "trc_short_src"
		shortTrace.HistoryID = "50ed40e7f32fd77"
		shortTrace.SourceAppName = "ai.lody.desktop"
		longTrace := traceB
		longTrace.TraceID = "trc_long_src"
		longTrace.HistoryID = "99ab12cd34ef56"
		longTrace.SourceAppName = "com.parallels.desktop.console.very.long.bundle.identifier"

		shortDet := engineapi.AuditTraceDetail{Trace: shortTrace, Steps: detailA.Steps}
		longDet := engineapi.AuditTraceDetail{Trace: longTrace, Steps: detailB.Steps}

		d := newFixtureDesktop(t, "audit", "dark")
		d.live.Events.Close()
		fixtureAudit(d.live).Page.Loaded = true
		fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{shortTrace, longTrace}
		fixtureAudit(d.live).Page.SelectedID = shortTrace.TraceID
		fixtureAudit(d.live).Page.Detail = &shortDet

		fixtureAudit(d.live).Page.DetailHistoryAvailable = true
		d.audit.Observe(fixtureAudit(d.live).Page)
		fixtureAudit(d.live).CacheDetail(shortDet, true)
		fixtureAudit(d.live).CacheDetail(longDet, true)

		tt := ui.NewTesterWith(func() { d.view() }, 1080, 760, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		tt.Frame()

		segBefore, ok := tt.AccessByRole(ui.RoleToggleButton, "时间线")
		if !ok {
			t.Fatal("missing timeline toggle before switch")
		}
		if err := tt.Click(d.audit.TraceTitle(longTrace)); err != nil {
			t.Fatalf("click long-source trace: %v", err)
		}
		segAfter, ok := tt.AccessByRole(ui.RoleToggleButton, "时间线")
		if !ok {
			t.Fatal("missing timeline toggle after switch")
		}
		if segAfter.Bounds.Y != segBefore.Bounds.Y {
			t.Fatalf("inspector header height shifted on long source name: before.Y=%v after.Y=%v", segBefore.Bounds.Y, segAfter.Bounds.Y)
		}
	})
}

func TestAuditSidebarMatchesStandardSidebarGrid(t *testing.T) {
	d := newFixtureDesktop(t, "settings", "dark")
	tt := ui.NewTesterWith(func() { d.view() }, 1200, 820, ui.TesterOptions{Dark: true})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	tt.Frame()

	pluginHeading, ok := tt.AccessByRole(ui.RoleHeading, "常规与体验")
	if !ok {
		t.Fatal("missing standard sidebar heading")
	}
	pluginItem, ok := tt.AccessByRole(ui.RoleListItem, "通用")
	if !ok {
		t.Fatal("missing standard sidebar item")
	}

	if err := tt.Click("审计日志"); err != nil {
		t.Fatalf("switch to audit workspace: %v", err)
	}
	tt.Frame()

	auditHeading, ok := tt.AccessByRole(ui.RoleHeading, "复制追踪")
	if !ok {
		t.Fatal("missing audit copy sidebar heading")
	}
	auditSystemHeading, ok := tt.AccessByRole(ui.RoleHeading, "系统与诊断")
	if !ok {
		t.Fatal("missing audit system sidebar heading")
	}
	auditImpactItem, ok := tt.AccessByRole(ui.RoleListItem, "全部追踪")
	if !ok {
		t.Fatal("missing audit impact sidebar item")
	}
	auditSystemItem, ok := tt.AccessByRole(ui.RoleListItem, "系统与信任")
	if !ok {
		t.Fatal("missing audit system sidebar item")
	}
	auditPerfItem, ok := tt.AccessByRole(ui.RoleListItem, "性能统计")
	if !ok {
		t.Fatal("missing audit perf sidebar item")
	}
	clearBtn, ok := tt.AccessByRole(ui.RoleButton, "清空本地审计")
	if !ok {
		t.Fatal("missing audit clear button in footer")
	}

	if auditHeading.Bounds.X != pluginHeading.Bounds.X || auditHeading.Bounds.Y != pluginHeading.Bounds.Y {
		t.Fatalf("audit sidebar heading mismatch: audit=(%v,%v) plugins=(%v,%v)",
			auditHeading.Bounds.X, auditHeading.Bounds.Y, pluginHeading.Bounds.X, pluginHeading.Bounds.Y)
	}
	if auditSystemHeading.Bounds.X != pluginHeading.Bounds.X {
		t.Fatalf("audit system heading x mismatch: audit=%v plugins=%v",
			auditSystemHeading.Bounds.X, pluginHeading.Bounds.X)
	}
	if auditImpactItem.Bounds.X != pluginItem.Bounds.X || auditImpactItem.Bounds.W != pluginItem.Bounds.W {
		t.Fatalf("audit impact item geometry mismatch: audit=(x=%v,w=%v) plugins=(x=%v,w=%v)",
			auditImpactItem.Bounds.X, auditImpactItem.Bounds.W, pluginItem.Bounds.X, pluginItem.Bounds.W)
	}
	if auditSystemItem.Bounds.X != pluginItem.Bounds.X || auditSystemItem.Bounds.W != pluginItem.Bounds.W {
		t.Fatalf("audit system item geometry mismatch: audit=(x=%v,w=%v) plugins=(x=%v,w=%v)",
			auditSystemItem.Bounds.X, auditSystemItem.Bounds.W, pluginItem.Bounds.X, pluginItem.Bounds.W)
	}
	if clearBtn.Bounds.X != pluginItem.Bounds.X || clearBtn.Bounds.W != pluginItem.Bounds.W {
		t.Fatalf("audit footer button geometry mismatch: footer=(x=%v,w=%v) nav=(x=%v,w=%v)",
			clearBtn.Bounds.X, clearBtn.Bounds.W, pluginItem.Bounds.X, pluginItem.Bounds.W)
	}

	// Switching between copy traces, system & trust, and perf keeps all sidebar items mounted at identical bounds.
	baselineImpactBounds := auditImpactItem.Bounds
	baselineSystemBounds := auditSystemItem.Bounds
	baselinePerfBounds := auditPerfItem.Bounds
	for _, target := range []string{"系统与信任", "性能统计", "发送失败", "全部追踪"} {
		if err := tt.Click(target); err != nil {
			t.Fatalf("click audit nav %q: %v", target, err)
		}
		tt.Frame()
		gotImpact, ok := tt.AccessByRole(ui.RoleListItem, "全部追踪")
		if !ok {
			t.Fatalf("after switching to %q, missing 全部追踪 item", target)
		}
		gotSystem, ok := tt.AccessByRole(ui.RoleListItem, "系统与信任")
		if !ok {
			t.Fatalf("after switching to %q, missing 系统与信任 item", target)
		}
		gotPerf, ok := tt.AccessByRole(ui.RoleListItem, "性能统计")
		if !ok {
			t.Fatalf("after switching to %q, missing 性能统计 item", target)
		}
		if gotImpact.Bounds != baselineImpactBounds {
			t.Fatalf("after switching to %q, 全部追踪 bounds shifted: got %+v want %+v", target, gotImpact.Bounds, baselineImpactBounds)
		}
		if gotSystem.Bounds != baselineSystemBounds {
			t.Fatalf("after switching to %q, 系统与信任 bounds shifted: got %+v want %+v", target, gotSystem.Bounds, baselineSystemBounds)
		}
		if gotPerf.Bounds != baselinePerfBounds {
			t.Fatalf("after switching to %q, 性能统计 bounds shifted: got %+v want %+v", target, gotPerf.Bounds, baselinePerfBounds)
		}
	}
}

// Audit must use the displayed record, deliver one all-target action, keep
// the page on resend and never act on a removed history item. No OS send.
type auditDeliveryProbe struct {
	delivery.Session
	calls          int
	record, target string
}

func (p *auditDeliveryProbe) Send(_ []desktopmodel.Peer, id, target string, _ func(delivery.Result)) {
	p.calls++
	p.record, p.target = id, target
}

func checkAuditHistoryActions(t *testing.T) {
	for _, available := range []bool{false, true} {
		d := newFixtureDesktop(t, "audit", "light")
		d.live.Events.Close()
		probe := &auditDeliveryProbe{Session: d.live.Delivery}
		d.live.Delivery = probe
		d.bindHistory()
		d.live.Browse.Layout = "grid"
		if len(d.live.Browse.Rows) < 2 {
			t.Fatal("fixture needs two history records")
		}
		id := d.live.Browse.Rows[1].ID
		trace := engineapi.AuditTraceSummary{
			TraceID: "trc_audit_action", HistoryID: id, Kind: "copy", ContentType: "text",
			Stages: engineapi.AuditStageSummary{Capture: "ok", Processing: "ok", Commit: "ok", Sync: "skipped", Use: "unavailable", End: "active"},
		}
		fixtureAudit(d.live).Page.Loaded = true
		fixtureAudit(d.live).Page.Traces = []engineapi.AuditTraceSummary{trace}
		fixtureAudit(d.live).Page.SelectedID = trace.TraceID
		fixtureAudit(d.live).Page.Detail = &engineapi.AuditTraceDetail{Trace: trace}
		fixtureAudit(d.live).Page.DetailHistoryAvailable = available
		d.audit.Observe(fixtureAudit(d.live).Page)
		view := ui.NewTester(func() { d.view() }, 1420, 1280)
		t.Cleanup(view.Close)
		view.Frame()
		if !available {
			control, ok := view.AccessByRole(ui.RoleButton, "重新发送不可用")
			if !ok || !control.Disabled {
				t.Fatal("missing disabled action for deleted history")
			}
			view.ClickAt(control.Bounds.Center())
			if probe.calls != 0 || d.page != "audit" {
				t.Fatal("deleted history produced a delivery action")
			}
			d.prevWorkspace = "audit"
			d.shortcutReturnPage = "audit"
			d.setAuditEnabled(false)
			if d.audit != nil || d.page != "history" || d.prevWorkspace == "audit" || d.shortcutReturnPage == "audit" {
				t.Fatal("disabled audit kept an active or return route")
			}
			continue
		}
		if err := view.Click("重新发送"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if probe.calls != 1 || probe.record != id || probe.target != "all" || d.page != "audit" {
			t.Fatal("resend did not emit a single all-target action for the original record")
		}
		key := strings.TrimPrefix(id, "hist_")
		if err := view.Click("跳转到历史条目 #" + key[:min(len(key), 8)] + " →"); err != nil {
			t.Fatal(err)
		}
		view.Advance(350 * time.Millisecond)
		_, drawer := view.AccessByRole(ui.RoleRegion, "历史详情")
		_, hasClose := view.AccessByRole(ui.RoleButton, "关闭详情")
		if d.page != "history" || d.live.Browse.Selected != id || !drawer || !hasClose || probe.calls != 1 {
			t.Fatal("history jump did not reveal the original record exactly once")
		}
	}
}
