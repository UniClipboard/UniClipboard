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

// AuditPerfSeededData gives the performance page and layout checks the same time series.
func AuditPerfSeededData(base time.Time) (engineapi.AuditPluginPerfResult, engineapi.AuditBackgroundPerfResult) {
	const mb = uint64(1024 * 1024)
	const pts = 25
	ts := make([]int64, pts)
	for i := range pts {
		ts[i] = base.Add(-time.Duration(pts-1-i) * time.Hour).UnixMilli()
	}

	guiCPU := []float64{3.4, 2.8, 0, 0, 0, 0, 2.1, 0, 0, 0, 0, 0, 0, 0, 0, 3.2, 4.1, 0, 0, 2.7, 3.5, 0, 0, 0, 2.9}
	guiMem := []uint64{122 * mb, 119 * mb, 0, 0, 0, 0, 115 * mb, 0, 0, 0, 0, 0, 0, 0, 0, 128 * mb, 136 * mb, 0, 0, 114 * mb, 121 * mb, 0, 0, 0, 118 * mb}
	unicdCPU := []float64{1.4, 1.1, 1.0, 1.6, 1.2, 0.9, 1.1, 0.6, 0.5, 0.5, 0.4, 0.5, 0.6, 0.5, 0.8, 1.5, 1.8, 1.4, 1.2, 1.1, 1.3, 0.9, 0.8, 1.0, 1.2}
	unicdMem := []uint64{39 * mb, 38 * mb, 37 * mb, 41 * mb, 38 * mb, 37 * mb, 37 * mb, 35 * mb, 35 * mb, 34 * mb, 34 * mb, 35 * mb, 35 * mb, 35 * mb, 36 * mb, 40 * mb, 42 * mb, 40 * mb, 39 * mb, 38 * mb, 39 * mb, 36 * mb, 36 * mb, 37 * mb, 39 * mb}
	helperCPU := []float64{0.5, 0.4, 0.3, 0.4, 0.3, 0.3, 0.4, 0.2, 0.2, 0.2, 0.1, 0.2, 0.2, 0.2, 0.3, 0.5, 0.6, 0.4, 0.4, 0.3, 0.4, 0.3, 0.3, 0.3, 0.4}
	helperMem := []uint64{16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 15 * mb, 15 * mb, 15 * mb, 15 * mb, 15 * mb, 15 * mb, 16 * mb, 16 * mb, 17 * mb, 17 * mb, 17 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb, 16 * mb}
	qpCPU := []float64{0.3, 0.2, 0.2, 0.3, 0.2, 0.2, 0.2, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.2, 0.3, 0.4, 0.3, 0.2, 0.2, 0.3, 0.2, 0.2, 0.2, 0.3}
	qpMem := []uint64{11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 10 * mb, 11 * mb, 11 * mb, 12 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb, 11 * mb}
	ocrCPU := []float64{0.8, 0.5, 0.2, 2.4, 0.4, 0.2, 0.6, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.2, 1.4, 3.8, 0.6, 0.4, 1.2, 0.9, 0.3, 0.2, 0.4, 0.7}
	ocrMem := []uint64{26 * mb, 24 * mb, 22 * mb, 34 * mb, 23 * mb, 22 * mb, 25 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 20 * mb, 21 * mb, 28 * mb, 42 * mb, 25 * mb, 24 * mb, 27 * mb, 26 * mb, 22 * mb, 22 * mb, 23 * mb, 25 * mb}
	stackCPU := []float64{0, 0, 0, 2.8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2.4, 0, 0, 0, 0, 0, 0, 0}
	stackMem := []uint64{0, 0, 0, 34 * mb, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 31 * mb, 0, 0, 0, 0, 0, 0, 0}
	luaCPU := []float64{0.2, 0.3, 0.1, 0.4, 0.1, 0.1, 0.2, 0, 0, 0, 0, 0, 0, 0, 0.1, 0.3, 0.5, 0.2, 0.1, 0.2, 0.3, 0.1, 0.1, 0.1, 0.2}
	biCPU := []float64{0.1, 0.1, 0.1, 0.2, 0.1, 0.1, 0.1, 0, 0, 0, 0, 0, 0, 0, 0.1, 0.2, 0.2, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1}

	totCPU := make([]float64, pts)
	totMem := make([]uint64, pts)
	for i := range pts {
		totCPU[i] = guiCPU[i] + unicdCPU[i] + helperCPU[i] + qpCPU[i] + ocrCPU[i] + stackCPU[i] + luaCPU[i] + biCPU[i]
		totMem[i] = guiMem[i] + unicdMem[i] + helperMem[i] + qpMem[i] + ocrMem[i] + stackMem[i]
	}

	s1Start := base.Add(-22*time.Hour - 50*time.Minute).UnixMilli()
	s1End := base.Add(-19 * time.Hour).UnixMilli()
	s2Start := base.Add(-17*time.Hour - 15*time.Minute).UnixMilli()
	s2End := base.Add(-9*time.Hour - 15*time.Minute).UnixMilli()
	s3Start := base.Add(-7*time.Hour - 40*time.Minute).UnixMilli()
	s3End := base.Add(-5*time.Hour - 58*time.Minute).UnixMilli()
	s4Start := base.Add(-3*time.Hour - 10*time.Minute).UnixMilli()
	s4End := base.Add(-20 * time.Minute).UnixMilli()

	sessions := []engineapi.AuditBackgroundPerfWindow{
		{
			Status: "completed", StartedAtMs: s1Start, EndedAtMs: s1End, DurationMs: s1End - s1Start, SampleCount: 2760,
			TotalAvgCPUPercent: 1.6, TotalPeakCPUPercent: 8.6, TotalAvgMemoryBytes: 64 * mb, TotalPeakMemoryBytes: 75 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 2760, AvgCPUPercent: 1.1, PeakCPUPercent: 6.4, MemorySupported: true, AvgMemoryBytes: 37 * mb, PeakMemoryBytes: 44 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 2760, AvgCPUPercent: 0.3, PeakCPUPercent: 1.5, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 2760, AvgCPUPercent: 0.2, PeakCPUPercent: 1.1, MemorySupported: true, AvgMemoryBytes: 11 * mb, PeakMemoryBytes: 14 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 27, Activations: 9, AvgCPUPercent: 2.1, PeakCPUPercent: 5.2, MemorySupported: true, AvgMemoryBytes: 20 * mb, PeakMemoryBytes: 23 * mb},
				{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 80, Activations: 2, AvgCPUPercent: 2.8, PeakCPUPercent: 7.4, MemorySupported: true, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 38 * mb},
			},
		},
		{
			Status: "completed", StartedAtMs: s2Start, EndedAtMs: s2End, DurationMs: s2End - s2Start, SampleCount: 5760,
			TotalAvgCPUPercent: 0.8, TotalPeakCPUPercent: 3.1, TotalAvgMemoryBytes: 60 * mb, TotalPeakMemoryBytes: 65 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 5760, AvgCPUPercent: 0.5, PeakCPUPercent: 2.2, MemorySupported: true, AvgMemoryBytes: 34 * mb, PeakMemoryBytes: 38 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 5760, AvgCPUPercent: 0.2, PeakCPUPercent: 0.6, MemorySupported: true, AvgMemoryBytes: 15 * mb, PeakMemoryBytes: 16 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 5760, AvgCPUPercent: 0.1, PeakCPUPercent: 0.4, MemorySupported: true, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 11 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 6, Activations: 2, AvgCPUPercent: 0.9, PeakCPUPercent: 1.6, MemorySupported: true, AvgMemoryBytes: 18 * mb, PeakMemoryBytes: 19 * mb},
			},
		},
		{
			Status: "interrupted", StartedAtMs: s3Start, EndedAtMs: s3End, DurationMs: s3End - s3Start, SampleCount: 1224,
			TotalAvgCPUPercent: 2.2, TotalPeakCPUPercent: 7.9, TotalAvgMemoryBytes: 66 * mb, TotalPeakMemoryBytes: 72 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 1224, AvgCPUPercent: 1.5, PeakCPUPercent: 5.8, MemorySupported: true, AvgMemoryBytes: 39 * mb, PeakMemoryBytes: 43 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 1224, AvgCPUPercent: 0.4, PeakCPUPercent: 1.3, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 1224, AvgCPUPercent: 0.3, PeakCPUPercent: 1.0, MemorySupported: true, AvgMemoryBytes: 11 * mb, PeakMemoryBytes: 12 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 15, Activations: 5, AvgCPUPercent: 1.7, PeakCPUPercent: 3.9, MemorySupported: true, AvgMemoryBytes: 19 * mb, PeakMemoryBytes: 22 * mb},
				{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 62, Activations: 2, AvgCPUPercent: 2.4, PeakCPUPercent: 6.1, MemorySupported: true, AvgMemoryBytes: 31 * mb, PeakMemoryBytes: 35 * mb},
			},
		},
		{
			Status: "completed", StartedAtMs: s4Start, EndedAtMs: s4End, DurationMs: s4End - s4Start, SampleCount: 2040,
			TotalAvgCPUPercent: 1.3, TotalPeakCPUPercent: 5.4, TotalAvgMemoryBytes: 62 * mb, TotalPeakMemoryBytes: 68 * mb, MemorySupported: true,
			Processes: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 2040, AvgCPUPercent: 0.8, PeakCPUPercent: 3.9, MemorySupported: true, AvgMemoryBytes: 36 * mb, PeakMemoryBytes: 40 * mb},
				{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 2040, AvgCPUPercent: 0.3, PeakCPUPercent: 0.9, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 17 * mb},
				{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 2040, AvgCPUPercent: 0.2, PeakCPUPercent: 0.8, MemorySupported: true, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 12 * mb},
			},
			OnDemand: []engineapi.AuditBackgroundPerfProcess{
				{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 6, Activations: 2, AvgCPUPercent: 1.5, PeakCPUPercent: 2.8, MemorySupported: true, AvgMemoryBytes: 19 * mb, PeakMemoryBytes: 21 * mb},
			},
		},
	}

	summary := engineapi.AuditBackgroundPerfWindow{
		Status: "summary", StartedAtMs: s1Start, EndedAtMs: s4End,
		DurationMs:  (s1End - s1Start) + (s2End - s2Start) + (s3End - s3Start) + (s4End - s4Start),
		SampleCount: 11784, TotalAvgCPUPercent: 1.3, TotalPeakCPUPercent: 8.6,
		TotalAvgMemoryBytes: 62 * mb, TotalPeakMemoryBytes: 75 * mb, MemorySupported: true,
		Processes: []engineapi.AuditBackgroundPerfProcess{
			{ID: "system.unicd", Name: "unicd", Runtime: "core", SampleCount: 11784, AvgCPUPercent: 0.8, PeakCPUPercent: 6.4, MemorySupported: true, AvgMemoryBytes: 36 * mb, PeakMemoryBytes: 44 * mb},
			{ID: "system.helper", Name: "helper", Runtime: "core", SampleCount: 11784, AvgCPUPercent: 0.3, PeakCPUPercent: 1.5, MemorySupported: true, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb},
			{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", SampleCount: 11784, AvgCPUPercent: 0.2, PeakCPUPercent: 1.1, MemorySupported: true, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 14 * mb},
		},
		OnDemand: []engineapi.AuditBackgroundPerfProcess{
			{ID: "system.cue", Name: "cue", Runtime: "core", SampleCount: 54, Activations: 18, AvgCPUPercent: 1.8, PeakCPUPercent: 5.2, MemorySupported: true, AvgMemoryBytes: 19 * mb, PeakMemoryBytes: 23 * mb},
			{ID: "system.stack", Name: "stack", Runtime: "core", SampleCount: 142, Activations: 4, AvgCPUPercent: 2.6, PeakCPUPercent: 7.4, MemorySupported: true, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 38 * mb},
		},
	}

	perf := engineapi.AuditPluginPerfResult{
		Window: "24h", SampleIntervalMs: 5000, GeneratedMs: base.UnixMilli(),
		TimestampsMs: ts, TotalCPUPercent: 5.8, PeakCPUPercent: 15.6,
		TotalMemoryBytes: 209 * mb, PeakMemoryBytes: 242 * mb,
		TotalCPUSeries: totCPU, TotalMemorySeries: totMem,
		Plugins: []engineapi.AuditPluginPerfSeries{
			{ID: "system.gui", Name: "gui", Runtime: "core", PID: 48210, Running: true, CurrentCPUPercent: 2.9, AvgCPUPercent: 2.4, PeakCPUPercent: 11.4, CPUSharePercent: 50, MemorySupported: true, CurrentMemoryBytes: 118 * mb, AvgMemoryBytes: 112 * mb, PeakMemoryBytes: 143 * mb, CPUSeries: guiCPU, MemorySeries: guiMem},
			{ID: "system.unicd", Name: "unicd", Runtime: "core", PID: 1024, Running: true, CurrentCPUPercent: 1.2, AvgCPUPercent: 0.9, PeakCPUPercent: 6.4, CPUSharePercent: 21, MemorySupported: true, CurrentMemoryBytes: 39 * mb, AvgMemoryBytes: 36 * mb, PeakMemoryBytes: 44 * mb, CPUSeries: unicdCPU, MemorySeries: unicdMem},
			{ID: "ext.ocr", Name: "OCR 文字识别", Runtime: "proc", PID: 29411, Running: true, CurrentCPUPercent: 0.7, AvgCPUPercent: 0.6, PeakCPUPercent: 9.2, CPUSharePercent: 12, MemorySupported: true, CurrentMemoryBytes: 25 * mb, AvgMemoryBytes: 22 * mb, PeakMemoryBytes: 51 * mb, CPUSeries: ocrCPU, MemorySeries: ocrMem},
			{ID: "system.helper", Name: "helper", Runtime: "core", PID: 1089, Running: true, CurrentCPUPercent: 0.4, AvgCPUPercent: 0.3, PeakCPUPercent: 1.5, CPUSharePercent: 7, MemorySupported: true, CurrentMemoryBytes: 16 * mb, AvgMemoryBytes: 16 * mb, PeakMemoryBytes: 18 * mb, CPUSeries: helperCPU, MemorySeries: helperMem},
			{ID: "system.quick_panel", Name: "quick_panel", Runtime: "core", PID: 1120, Running: true, CurrentCPUPercent: 0.3, AvgCPUPercent: 0.2, PeakCPUPercent: 1.1, CPUSharePercent: 5, MemorySupported: true, CurrentMemoryBytes: 11 * mb, AvgMemoryBytes: 10 * mb, PeakMemoryBytes: 14 * mb, CPUSeries: qpCPU, MemorySeries: qpMem},
			{ID: "system.stack", Name: "stack", Runtime: "core", Running: false, CurrentCPUPercent: 0, AvgCPUPercent: 0.4, PeakCPUPercent: 7.4, CPUSharePercent: 0, MemorySupported: true, CurrentMemoryBytes: 0, AvgMemoryBytes: 32 * mb, PeakMemoryBytes: 38 * mb, CPUSeries: stackCPU, MemorySeries: stackMem},
			{ID: "lua.linkpreview", Name: "链接预览增强", Runtime: "lua", Running: true, CurrentCPUPercent: 0.2, AvgCPUPercent: 0.15, PeakCPUPercent: 2.1, CPUSharePercent: 3, MemorySupported: false, CPUSeries: luaCPU},
			{ID: "builtin.code", Name: "代码片段识别", Runtime: "builtin", Running: true, CurrentCPUPercent: 0.1, AvgCPUPercent: 0.08, PeakCPUPercent: 0.9, CPUSharePercent: 2, MemorySupported: false, CPUSeries: biCPU},
		},
		BackgroundWindow: &sessions[len(sessions)-1],
	}
	return perf, engineapi.AuditBackgroundPerfResult{Summary: &summary, Sessions: sessions}
}
