package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/engine"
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
