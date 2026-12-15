package fixtures

import (
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// AuditTraces returns realistic synthetic audit traces covering local sync targets,
// hybrid P2P+Relay chunked receive, P2P ordinary stream, and relay catchup.
func AuditTraces() []engineapi.AuditTraceDetail {
	now := time.Now().UnixMilli()
	p2pChunks, relayChunks := 6, 2
	p2pMs, relayMs := int64(184), int64(312)
	ordinaryMs := int64(42)

	t1 := now - 2*60*1000
	t2 := now - 9*60*1000
	t3 := now - 25*60*1000
	t4 := now - 68*60*1000

	return []engineapi.AuditTraceDetail{
		{
			Trace: engineapi.AuditTraceSummary{
				TraceID:           "trace-sync-multi",
				Kind:              "clipboard_item",
				Origin:            "local",
				EntryType:         "text",
				HistoryID:         "sprint-review",
				SourceAppID:       "notion.id",
				SourceAppName:     "Notion",
				SourceAppPlatform: "macos",
				ContentType:       "text/plain",
				SizeBytes:         328,
				Impact:            "synced",
				CreatedMs:         t1,
				UpdatedMs:         t1 + 420,
				Stages: engineapi.AuditStageSummary{
					Capture:    "ok",
					Processing: "ok",
					Commit:     "ok",
					Sync:       "ok",
					Use:        "none",
					End:        "ok",
				},
				TargetIDs:    []string{"windows", "linux"},
				AttemptCount: 1,
				StepCount:    5,
			},
			Steps: []engineapi.AuditStep{
				{Seq: 1, Stage: "capture", Type: "clipboard_captured", Status: "ok", AtMs: t1, DurationMs: 4},
				{Seq: 2, Stage: "processing", Type: "processor_completed", Status: "ok", AtMs: t1 + 6, DurationMs: 12},
				{Seq: 3, Stage: "commit", Type: "history_committed", Status: "ok", AtMs: t1 + 20, DurationMs: 9},
				{Seq: 4, Stage: "sync", Type: "target_delivered", Status: "ok", AtMs: t1 + 95, DurationMs: 65, Meta: &engineapi.AuditStepMeta{TargetID: "windows", TargetKind: "peer", BackendID: "builtin.tailcat", Route: string(engineapi.RouteP2P), RouteOutcome: "sent", ReceiptStage: "applied"}},
				{Seq: 5, Stage: "sync", Type: "target_delivered", Status: "ok", AtMs: t1 + 380, DurationMs: 285, Meta: &engineapi.AuditStepMeta{TargetID: "linux", TargetKind: "peer", BackendID: "builtin.tailcat", Route: string(engineapi.RouteRelay), RouteOutcome: "stored", ReceiptStage: "received"}},
			},
			Attempts: []engineapi.AuditAttempt{
				{
					AttemptID:   "att-1",
					Trigger:     "auto",
					Disposition: "sent",
					StartedMs:   t1 + 30,
					FinishedMs:  t1 + 420,
					Targets: []engineapi.AuditTarget{
						{TargetID: "windows", TargetKind: "peer", BackendID: "builtin.tailcat", Status: "confirmed", ReceiptStage: "applied", P2POutcome: "sent", UpdatedMs: t1 + 95},
						{TargetID: "linux", TargetKind: "peer", BackendID: "builtin.tailcat", Status: "relay_stored", ReceiptStage: "received", P2POutcome: "timeout", RelayOutcome: "stored", UpdatedMs: t1 + 380},
					},
				},
			},
		},
		{
			Trace: engineapi.AuditTraceSummary{
				TraceID:           "trace-recv-hybrid",
				Kind:              "clipboard_item",
				Origin:            "remote",
				EntryType:         "image",
				HistoryID:         "figma-shot",
				SourceAppID:       "com.figma.Desktop",
				SourceAppName:     "Figma",
				SourceAppPlatform: "macos",
				ContentType:       "image/png",
				SizeBytes:         428032,
				Impact:            "synced",
				CreatedMs:         t2,
				UpdatedMs:         t2 + 520,
				Stages: engineapi.AuditStageSummary{
					Capture:    "ok",
					Processing: "ok",
					Commit:     "ok",
					Sync:       "ok",
					Use:        "ok",
					End:        "ok",
				},
				StepCount: 3,
			},
			Steps: []engineapi.AuditStep{
				{
					Seq: 1, Stage: "capture", Type: "remote_received", Status: "ok", AtMs: t2, DurationMs: 496,
					Meta: &engineapi.AuditStepMeta{
						ReceiveTransfer: &engineapi.AuditReceiveTransfer{
							Route:        string(engineapi.RouteHybrid),
							DeliveryMode: string(engineapi.DeliveryLive),
							P2P:          &engineapi.AuditReceivePath{Chunks: &p2pChunks, Bytes: 321024, DurationMs: &p2pMs},
							Relay:        &engineapi.AuditReceivePath{Chunks: &relayChunks, Bytes: 107008, DurationMs: &relayMs},
						},
					},
				},
				{Seq: 2, Stage: "commit", Type: "history_committed", Status: "ok", AtMs: t2 + 502, DurationMs: 11},
				{Seq: 3, Stage: "use", Type: "clipboard_applied", Status: "ok", AtMs: t2 + 516, DurationMs: 4},
			},
		},
		{
			Trace: engineapi.AuditTraceSummary{
				TraceID:           "trace-recv-p2p",
				Kind:              "clipboard_item",
				Origin:            "remote",
				EntryType:         "text",
				HistoryID:         "go-middleware",
				SourceAppID:       "com.microsoft.VSCode",
				SourceAppName:     "VS Code",
				SourceAppPlatform: "linux",
				ContentType:       "text/plain",
				SizeBytes:         264,
				Impact:            "synced",
				CreatedMs:         t3,
				UpdatedMs:         t3 + 58,
				Stages: engineapi.AuditStageSummary{
					Capture:    "ok",
					Processing: "ok",
					Commit:     "ok",
					Sync:       "ok",
					Use:        "ok",
					End:        "ok",
				},
				StepCount: 2,
			},
			Steps: []engineapi.AuditStep{
				{
					Seq: 1, Stage: "capture", Type: "remote_received", Status: "ok", AtMs: t3, DurationMs: 42,
					Meta: &engineapi.AuditStepMeta{
						ReceiveTransfer: &engineapi.AuditReceiveTransfer{
							Route:        string(engineapi.RouteP2P),
							DeliveryMode: string(engineapi.DeliveryLive),
							P2P:          &engineapi.AuditReceivePath{Bytes: 264, DurationMs: &ordinaryMs},
						},
					},
				},
				{Seq: 2, Stage: "commit", Type: "history_committed", Status: "ok", AtMs: t3 + 48, DurationMs: 10},
			},
		},
		{
			Trace: engineapi.AuditTraceSummary{
				TraceID:           "trace-recv-relay-catchup",
				Kind:              "clipboard_item",
				Origin:            "remote",
				EntryType:         "file",
				HistoryID:         "release-bundle",
				SourceAppID:       "com.apple.finder",
				SourceAppName:     "访达",
				SourceAppPlatform: "windows",
				ContentType:       "application/octet-stream",
				SizeBytes:         19503513,
				ItemCount:         4,
				Impact:            "synced",
				CreatedMs:         t4,
				UpdatedMs:         t4 + 640,
				Stages: engineapi.AuditStageSummary{
					Capture:    "ok",
					Processing: "ok",
					Commit:     "ok",
					Sync:       "ok",
					Use:        "none",
					End:        "ok",
				},
				StepCount: 2,
			},
			Steps: []engineapi.AuditStep{
				{
					Seq: 1, Stage: "capture", Type: "remote_received", Status: "ok", AtMs: t4, DurationMs: 620,
					Meta: &engineapi.AuditStepMeta{
						ReceiveTransfer: &engineapi.AuditReceiveTransfer{
							Route:        string(engineapi.RouteRelay),
							DeliveryMode: string(engineapi.DeliveryCatchup),
							Relay:        &engineapi.AuditReceivePath{Chunks: &relayChunks, Bytes: 19503513, DurationMs: &relayMs},
						},
					},
				},
				{Seq: 2, Stage: "commit", Type: "history_committed", Status: "ok", AtMs: t4 + 628, DurationMs: 12},
			},
		},
	}
}
