package desktopui

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestAuditWorkspaceReadOnlyView(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDemo("history", theme)
			d.audit.loaded = true
			d.audit.availability = engine.AuditAvailability{
				Status:        "degraded",
				Degraded:      true,
				DroppedCount:  3,
				RetentionDays: 30,
			}
			d.audit.traces = []engine.AuditTraceSummary{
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
					Stages: engine.AuditStageSummary{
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
					Stages: engine.AuditStageSummary{
						Capture:    "ok",
						Processing: "ok",
						Commit:     "ok",
						Sync:       "unknown",
						Use:        "unavailable",
						End:        "deleted",
					},
				},
			}
			d.audit.selectedID = "trc_restart_2"
			d.audit.detailLoadedID = "trc_restart_2"
			d.audit.detailHistoryAvailable = false
			d.audit.showStructured = true
			d.audit.detail = &engine.AuditTraceDetail{
				Trace: d.audit.traces[1],
				Steps: []engine.AuditStep{
					{Seq: 1, Stage: "capture", Type: "capture.admitted", Status: "ok", AtMs: nowMs - 1000, DurationMs: 1},
					{Seq: 2, Stage: "commit", Type: "commit.stored", Status: "ok", AtMs: nowMs - 995, DurationMs: 2},
					{Seq: 3, Stage: "sync", Type: "sync.attempt_started", Status: "unknown", AtMs: nowMs - 990, DurationMs: 0, ReasonCode: "service_restart"},
					{Seq: 4, Stage: "end", Type: "end.history_deleted", Status: "ok", AtMs: nowMs - 500, DurationMs: 0},
				},
				Attempts: []engine.AuditAttempt{
					{
						AttemptID:   "att_1",
						OperationID: "op_1",
						Trigger:     "explicit",
						Disposition: "unknown",
						ReasonCode:  "service_restart",
						StartedMs:   nowMs - 990,
						InFlight:    false,
						Targets: []engine.AuditTarget{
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

			tt := ui.NewTesterWith(d.view, 1200, 820, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			// Activity Rail must expose "审计日志" and switch to the audit workspace.
			if _, ok := tt.AccessByRole(ui.RoleTab, "审计日志"); !ok {
				if _, ok2 := tt.AccessByRole(ui.RoleButton, "审计日志"); !ok2 {
					t.Fatalf("Activity Rail missing 审计日志 item")
				}
			}
			tt.Click("审计日志")
			if d.page != "audit" {
				t.Fatalf("expected page=audit after clicking rail item, got %q", d.page)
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

// Exercise the production audit workspace and local API with an isolated unicd.
// The export destination stands in for the native save dialog.
func checkAuditManagement(t *testing.T, ctx context.Context, desktop *Desktop, client *api.Client, spin func(string, func() bool)) (string, []byte) {
	t.Helper()
	d := desktop.d
	type exportResult struct {
		data []byte
		err  error
	}
	exports := make(chan exportResult, 1)
	desktop.SetAuditExporter(func(ctx context.Context, format string, q engine.AuditListQuery) (string, error) {
		var output bytes.Buffer
		err := client.ExportAudit(ctx, format, q, &output)
		exports <- exportResult{output.Bytes(), err}
		return "audit.csv", err
	})
	tt := ui.NewTesterWith(d.view, 1200, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	choose := func(role ui.Role, trigger, option string) {
		t.Helper()
		control, ok := tt.AccessByRole(role, trigger)
		if !ok || control.Disabled || control.Offscreen {
			t.Fatalf("audit control %q unavailable", trigger)
		}
		tt.ClickAt(control.Bounds.X+control.Bounds.W/2, control.Bounds.Y+control.Bounds.H/2)
		if err := boarduiChooseMenu(tt, option); err != nil {
			t.Fatal(err)
		}
	}
	click("审计日志")
	spin("audit workspace loaded", func() bool {
		tt.Frame()
		return d.audit.detail != nil && !d.audit.loading
	})
	selected := d.audit.selectedID
	choose(ui.RoleMenuButton, "管理审计日志", "导出审计日志…")
	choose(ui.RolePopUpButton, "导出范围", "当前追踪")
	choose(ui.RolePopUpButton, "文件格式", "CSV")
	click("选择保存位置…")
	spin("audit export completed", func() bool {
		tt.Frame()
		return len(exports) == 1 && d.audit.management.exportSince.IsZero()
	})
	exported := <-exports
	if exported.err != nil {
		t.Fatal(exported.err)
	}
	rows, err := csv.NewReader(bytes.NewReader(exported.data)).ReadAll()
	if err != nil || len(rows) != 2 || len(rows[1]) != 7 || rows[1][0] != selected {
		t.Fatalf("CSV export did not contain just the selected trace: %v", err)
	}
	var exportedDetail engine.AuditTraceDetail
	if err := json.Unmarshal([]byte(rows[1][6]), &exportedDetail); err != nil || exportedDetail.Trace.TraceID != selected {
		t.Fatalf("CSV step evidence missing: %v", err)
	}

	choose(ui.RoleMenuButton, "管理审计日志", "审计日志保留期…")
	choose(ui.RolePopUpButton, "审计日志保留期", "7 天")
	click("保存")
	spin("retention visible", func() bool {
		tt.Frame()
		return !d.audit.management.retentionOpen && d.audit.availability.RetentionDays == 7 && !d.audit.loading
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
		return !d.audit.management.clearOpen && !d.audit.loading && d.audit.detail != nil && d.audit.detail.Trace.EntryType == "audit.cleared"
	})
	if len(d.audit.traces) != 1 || d.audit.selectedID == selected {
		t.Fatal("cleared audit records are still visible")
	}
	receiptID := d.audit.selectedID
	click("历史")
	return receiptID, exported.data
}
