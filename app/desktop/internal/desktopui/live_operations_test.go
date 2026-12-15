package desktopui

import (
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestTransferTargetRowStatesAndReceipts(t *testing.T) {
	d := &viewState{
		live:     &liveState{},
		language: "zh-CN",
		devices: []device{
			{id: "dev-mac", deviceID: "dev-mac", name: "MacBook Pro"},
			{id: "dev-win", deviceID: "dev-win", name: "Workstation"},
		},
	}

	sending := d.transferTargetRow("op1", "hist-1", engine.TargetStatus{
		BackendID: engineapi.BackendTailcat,
		TargetID:  "dev-mac",
		State:     engineapi.TargetSending,
		Progress:  &engineapi.TransferProgress{BytesSent: 50 * 1024 * 1024, TotalBytes: 100 * 1024 * 1024, PartCount: 1},
	})
	if sending.Name != "MacBook Pro" || sending.Tone != desktopkit.StatusInfo || sending.Progress != 50 {
		t.Fatalf("sending row = %+v", sending)
	}
	if !strings.Contains(sending.Status, "50%") {
		t.Fatalf("sending status = %q", sending.Status)
	}

	awaiting := d.transferTargetRow("op1", "hist-1", engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetID:     "dev-mac",
		State:        engineapi.TargetSending,
		ReceiptStage: engineapi.ReceiptStageLocalWritten,
		Progress:     &engineapi.TransferProgress{BytesSent: 100 * 1024 * 1024, TotalBytes: 100 * 1024 * 1024},
	})
	if awaiting.Tone != desktopkit.StatusInfo || awaiting.Status != "等待确认…" {
		t.Fatalf("awaiting row = %+v", awaiting)
	}

	received := d.transferTargetRow("op1", "hist-1", engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetID:     "dev-mac",
		State:        engineapi.TargetSent,
		ReceiptStage: engineapi.ReceiptStageRemoteReceived,
	})
	if received.Tone != desktopkit.StatusPositive || received.Status != "已接收" || !received.Muted {
		t.Fatalf("received row = %+v", received)
	}

	relayStored := d.transferTargetRow("op1", "hist-1", engine.TargetStatus{
		BackendID:      engineapi.BackendTailcat,
		TargetID:       "dev-mac",
		State:          engineapi.TargetSent,
		ReceiptStage:   engineapi.ReceiptStageRelayStored,
		TransportRoute: engineapi.RouteRelay,
	})
	if relayStored.Tone != desktopkit.StatusPositive || relayStored.Status != "已暂存中转" {
		t.Fatalf("relay stored row = %+v", relayStored)
	}

	discarded := d.transferTargetRow("op1", "hist-1", engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetID:     "dev-win",
		State:        engineapi.TargetDiscarded,
		ReceiptStage: engineapi.ReceiptStageRemoteDiscarded,
	})
	if discarded.Name != "Workstation" || discarded.Tone != desktopkit.StatusWarning || discarded.Status != "对端未接纳" || discarded.RetryTarget != "dev-win" {
		t.Fatalf("discarded row = %+v", discarded)
	}

	unconfirmed := d.transferTargetRow("op1", "hist-1", engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetID:     "dev-win",
		State:        engineapi.TargetFailed,
		ReceiptStage: engineapi.ReceiptStageLocalWritten,
		Error:        &engine.Error{Code: engineapi.CodeTimeout},
	})
	if unconfirmed.Tone != desktopkit.StatusWarning || unconfirmed.Status != "暂未响应" || unconfirmed.RetryTarget != "dev-win" {
		t.Fatalf("unconfirmed row = %+v", unconfirmed)
	}
}

func TestLiveDeliverySectionRendersPerDeviceProgressAndReceipt(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	d := &viewState{
		language: "zh-CN",
		devices:  []device{{id: "dev-mac", deviceID: "dev-mac", name: "MacBook Pro"}},
		live:     &liveState{opsByHistory: map[string]engine.Operation{}},
	}
	d.live.applyOperations([]engine.Operation{{
		ID:          "op-file-1",
		Kind:        engineapi.OperationSend,
		HistoryID:   "hist-file-1",
		Phase:       engineapi.PhaseSending,
		UpdatedAtMs: nowMs,
		Targets: []engine.TargetStatus{{
			BackendID: engineapi.BackendTailcat,
			TargetID:  "dev-mac",
			State:     engineapi.TargetSending,
			Progress:  &engineapi.TransferProgress{BytesSent: 40 << 20, TotalBytes: 100 << 20, PartCount: 1},
		}},
	}})

	if len(d.live.activeOps) != 1 {
		t.Fatalf("activeOps = %d, want 1", len(d.live.activeOps))
	}

	k := desktopkit.Kit{}
	detailEntry := &entry{
		id:        "hist-file-1",
		syncState: "pending",
	}
	tester := ui.NewTester(func() {
		k.Apply()
		ui.Row().Children(func() {
			d.sidebarTransferCenter(k, false)
			d.renderDeliverySection(k, detailEntry, false, nil)
		})
	}, 900, 600)
	tester.Frame()
	if err := tester.Click("正在传输到 1 台设备"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("MacBook Pro") || !tester.HasText("40%") {
		t.Fatalf("expected per-device 40%% transfer item in delivery section, texts=%v", tester.Texts())
	}
	if tester.HasText(string(engineapi.BackendTailcat)) {
		t.Fatalf("did not expect raw backend ID summary in delivery section, texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("传输任务"); !ok {
		t.Fatalf("expected active sidebar transfer trigger, texts=%v", tester.Texts())
	}
	if d.transferPopoverOpen {
		t.Fatal("transfer popover should remain closed by default during active send")
	}

	// Transition to remote_received and verify UI updates to "对端已接收" without collapsing.
	d.live.applyOperations([]engine.Operation{{
		ID:          "op-file-1",
		Kind:        engineapi.OperationSend,
		HistoryID:   "hist-file-1",
		Phase:       engineapi.PhaseCompleted,
		Outcome:     engineapi.OutcomeSuccess,
		UpdatedAtMs: nowMs,
		Targets: []engine.TargetStatus{{
			BackendID:    engineapi.BackendTailcat,
			TargetID:     "dev-mac",
			State:        engineapi.TargetSent,
			ReceiptStage: engineapi.ReceiptStageRemoteReceived,
			Progress:     &engineapi.TransferProgress{BytesSent: 100 << 20, TotalBytes: 100 << 20, PartCount: 1},
		}},
	}})
	d.publishView()
	tester.Frame()
	if !tester.HasText("对端已接收") {
		t.Fatalf("expected MacBook Pro receipt confirmation label after remote_received, texts=%v", tester.Texts())
	}
}

func TestHistoryDeliveryDisclosureSurvivesDetailRefresh(t *testing.T) {
	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "light")
			d.entries = []entry{{id: "first", text: "First"}, {id: "second", text: "Second"}}
			for _, item := range d.entries {
				d.live.opsByHistory[item.id] = engine.Operation{Targets: []engine.TargetStatus{{
					TargetKind: engineapi.TargetDevice, TargetID: "windows", State: engineapi.TargetFailed,
				}}}
			}
			d.selectEntry("first")
			k := desktopkit.Kit{}
			tt := ui.NewTesterWith(func() {
				k.Apply()
				if layout == "grid" {
					d.gridDetailDrawer(k, d.entries)
				} else {
					d.detail(k)
				}
			}, 900, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			defer tt.Close()
			const summary = "已送达 0/1 台设备"
			if err := tt.Click(summary); err != nil {
				t.Fatal(err)
			}
			// History reconciliation can replace the entry while the selection stays.
			d.entries = slices.Clone(d.entries)
			d.publishView()
			tt.Frame()
			if header, ok := tt.AccessByRole(ui.RoleButton, summary); !ok || !header.Expanded {
				t.Fatal("history refresh collapsed the selected entry's delivery details")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "重试 "+d.deviceByID("windows").name); !ok {
				t.Fatal("history refresh removed the revealed Retry button")
			}
			d.selectEntry("second")
			d.publishView()
			tt.Frame()
			if header, ok := tt.AccessByRole(ui.RoleButton, summary); !ok || header.Expanded {
				t.Fatal("newly selected history entry did not start collapsed")
			}
		})
	}
}

func TestDeliveryTargetMetaIconsExternalChannelAndRetryability(t *testing.T) {
	d := &viewState{
		language: "zh-CN",
		devices: []device{
			{id: "dev-iphone", deviceID: "dev-iphone", name: "iPhone", icon: desktopkit.IconDesktop, deviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSiOS}},
			{id: "dev-mac", deviceID: "dev-mac", name: "Mac-mini.local", icon: desktopkit.IconDesktop, deviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}},
		},
		channels: []externalChannel{
			{id: "ch-wetype", name: "WeType"},
		},
		live: &liveState{opsByHistory: map[string]engine.Operation{}},
	}

	iphone := d.deliveryTargetItem("op1", engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetKind:   engineapi.TargetDevice,
		TargetID:     "dev-iphone",
		PeerID:       "dev-iphone",
		State:        engineapi.TargetFailed,
		ReceiptStage: engineapi.ReceiptStageLocalWritten,
		Error:        &engine.Error{Code: engineapi.CodeTimeout},
	})
	if iphone.Icon != desktopkit.IconPhone || iphone.External || !iphone.Retryable || iphone.RetryTarget != "dev-iphone" || iphone.Reason == "" {
		t.Fatalf("iphone delivery item = %+v", iphone)
	}

	mac := d.deliveryTargetItem("op1", engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetKind:   engineapi.TargetDevice,
		TargetID:     "dev-mac",
		PeerID:       "dev-mac",
		State:        engineapi.TargetSent,
		ReceiptStage: engineapi.ReceiptStageRemoteReceived,
	})
	if mac.Icon != desktopkit.IconDesktop || !mac.Confirmed || mac.Retryable {
		t.Fatalf("mac delivery item = %+v", mac)
	}

	relay := d.deliveryTargetItem("op1", engine.TargetStatus{
		BackendID:      engineapi.BackendTailcat,
		TargetKind:     engineapi.TargetDevice,
		TargetID:       "dev-mac",
		PeerID:         "dev-mac",
		State:          engineapi.TargetSent,
		ReceiptStage:   engineapi.ReceiptStageRelayStored,
		TransportRoute: engineapi.RouteRelay,
	})
	if relay.Tone != desktopkit.StatusPositive || relay.Confirmed || relay.Status != "已暂存中转" {
		t.Fatalf("relay delivery item = %+v", relay)
	}

	wetype := d.deliveryTargetItem("op1", engine.TargetStatus{
		BackendID:  "unic.wxime",
		TargetKind: engineapi.TargetGroup,
		TargetID:   "ch-wetype",
		State:      engineapi.TargetFailed,
		Error:      &engine.Error{Code: engineapi.CodeTimeout},
	})
	if wetype.Icon != desktopkit.IconLink || !wetype.External || wetype.Retryable || wetype.Label != "WeType" {
		t.Fatalf("wetype delivery item = %+v", wetype)
	}
}

func TestSidebarTransferReceiveThresholdNoToastDiscardAndAutoHide(t *testing.T) {
	now := time.Now()
	nowMs := now.UnixMilli()
	d := &viewState{
		language: "zh-CN",
		devices:  []device{{id: "dev-mac", deviceID: "dev-mac", name: "macOS (MacBook)"}},
		live: &liveState{
			opsByHistory:       map[string]engine.Operation{},
			discardedReceives:  map[string]struct{}{},
			dismissedTransfers: map[string]struct{}{},
			transferSpeeds:     map[string]transferSpeedSample{},
		},
	}

	// Small fast text receive (< 256 KiB and < 300ms) must NOT trigger the sidebar widget.
	d.live.applyOperations([]engine.Operation{{
		ID:          "op-rx-small",
		Kind:        engineapi.OperationReceive,
		Phase:       engineapi.PhaseReceiving,
		CreatedAtMs: nowMs,
		UpdatedAtMs: nowMs,
		Receive: &engineapi.ReceiveOperation{
			BackendID:   engineapi.BackendTailcat,
			PeerID:      "dev-mac",
			State:       engineapi.ReceiveReceiving,
			ContentKind: "text",
			Progress:    engineapi.ReceiveProgress{BytesReceived: 64, TotalBytes: 128, PartCount: 1},
		},
	}})
	if d.sidebarTransferVisible() {
		t.Fatalf("small fast text should not show sidebar transfer widget: %+v", d.live.transferOps)
	}

	// File receive appears in the sidebar transfer widget (NOT as a toast) and stays collapsed by default.
	d.live.applyOperations([]engine.Operation{{
		ID:          "op-rx-file",
		Kind:        engineapi.OperationReceive,
		Phase:       engineapi.PhaseReceiving,
		CreatedAtMs: nowMs,
		UpdatedAtMs: nowMs,
		Receive: &engineapi.ReceiveOperation{
			BackendID:   engineapi.BackendTailcat,
			PeerID:      "dev-mac",
			State:       engineapi.ReceiveReceiving,
			ContentKind: "file",
			FileCount:   1,
			Progress:    engineapi.ReceiveProgress{BytesReceived: 40 << 20, TotalBytes: 100 << 20, PartCount: 1},
		},
	}})

	k := desktopkit.Kit{}
	tester := ui.NewTester(func() {
		k.Apply()
		ui.Row().Style(s.Padding(20)).Children(func() {
			d.sidebarTransferCenter(k, false)
			d.toasterOverlay(k)
		})
	}, 900, 600)
	tester.Frame()

	// Popover must stay closed by default during receiving; no receive toast should exist.
	if d.transferPopoverOpen {
		t.Fatal("transfer popover must not auto-open while receiving")
	}
	if tester.HasText("正在接收来自 macOS (MacBook) 的文件") {
		t.Fatalf("receive progress toast should be removed, texts=%v", tester.Texts())
	}
	if err := tester.Click("传输任务"); err != nil {
		t.Fatalf("click sidebar transfer trigger: %v", err)
	}
	tester.Frame()
	if !tester.HasText("来自 macOS (MacBook) 的文件") || !tester.HasText("40%") {
		t.Fatalf("expected receive task with 40%% in sidebar popover, texts=%v", tester.Texts())
	}

	// Natural completion transitions in place without marking local discard, and pauses auto-hide while popover is open.
	d.live.applyOperations([]engine.Operation{{
		ID:          "op-rx-file",
		Kind:        engineapi.OperationReceive,
		Phase:       engineapi.PhaseCompleted,
		CreatedAtMs: nowMs,
		UpdatedAtMs: nowMs,
		Receive: &engineapi.ReceiveOperation{
			BackendID:   engineapi.BackendTailcat,
			PeerID:      "dev-mac",
			State:       engineapi.ReceiveCommitted,
			ContentKind: "file",
			FileCount:   1,
			Progress:    engineapi.ReceiveProgress{BytesReceived: 100 << 20, TotalBytes: 100 << 20, PartCount: 1},
		},
	}})
	d.publishView()
	tester.Frame()
	if !tester.HasText("已保存到历史") {
		t.Fatalf("expected in-place completion status in popover, texts=%v", tester.Texts())
	}
	if _, discarded := d.live.discardedReceives["op-rx-file"]; discarded {
		t.Fatal("natural completion must NOT mark receive as discarded")
	}
	if !d.live.transferAutoHideAt.IsZero() {
		t.Fatal("auto-hide timer must pause while popover is open")
	}

	// Closing the popover starts the 8s auto-hide; once expired, old batch is dismissed so next task starts fresh.
	d.transferPopoverOpen = false
	d.reconcileTransferAutoHide(now)
	if d.live.transferAutoHideAt.IsZero() {
		t.Fatal("expected auto-hide timer to start once popover closes")
	}
	d.reconcileTransferAutoHide(now.Add(transferRecentBannerWindow + time.Second))
	if len(d.live.transferOps) != 0 {
		t.Fatalf("expected finished batch to auto-hide after 8s, got %d", len(d.live.transferOps))
	}
	if _, dismissed := d.live.dismissedTransfers["op-rx-file"]; !dismissed {
		t.Fatal("expired finished task should be dismissed so future batches only show new tasks")
	}

	// User clicking "放弃接收" inside popover discards the active receive immediately.
	d.live.applyOperations([]engine.Operation{{
		ID:          "op-rx-file-2",
		Kind:        engineapi.OperationReceive,
		Phase:       engineapi.PhaseReceiving,
		CreatedAtMs: nowMs + 1000,
		UpdatedAtMs: nowMs + 1000,
		Receive: &engineapi.ReceiveOperation{
			BackendID:   engineapi.BackendTailcat,
			PeerID:      "dev-mac",
			State:       engineapi.ReceiveReceiving,
			ContentKind: "file",
			FileCount:   1,
			Progress:    engineapi.ReceiveProgress{BytesReceived: 20 << 20, TotalBytes: 100 << 20, PartCount: 1},
		},
	}})
	d.publishView()
	tester.Frame()
	if err := tester.Click("传输任务"); err != nil {
		t.Fatalf("open transfer popover for second receive: %v", err)
	}
	tester.Frame()
	if !tester.HasText("20%") {
		t.Fatalf("expected second receive task at 20%%, texts=%v", tester.Texts())
	}
	if err := tester.Click("放弃接收"); err != nil {
		t.Fatalf("click discard button: %v", err)
	}
	tester.Frame()
	if _, discarded := d.live.discardedReceives["op-rx-file-2"]; !discarded {
		t.Fatal("clicking discard button must mark receive as discarded")
	}
	if len(d.live.transferOps) != 0 {
		t.Fatalf("discarded receive should disappear immediately, got %d", len(d.live.transferOps))
	}
}

func TestPersistedSyncTargetsRenderAfterRestartWithoutLiveOperation(t *testing.T) {
	d := &viewState{
		language: "zh-CN",
		devices: []device{
			{id: "dev-mac", deviceID: "dev-mac", name: "Mac-mini.local", icon: desktopkit.IconDesktop, deviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}},
			{id: "dev-phone", deviceID: "dev-phone", name: "M02 Physical", icon: desktopkit.IconPhone, deviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid}},
		},
		live: &liveState{
			opsByHistory: map[string]engine.Operation{}, // empty after restart
		},
	}
	v := &entry{
		id:        "hist-persisted-1",
		syncState: "sent",
		syncBackends: []api.HistoryBackendSync{
			{BackendID: string(engineapi.BackendTailcat), State: "sent", Disposition: string(engineapi.BackendQueued)},
		},
		syncTargets: []api.HistoryTargetSync{
			{BackendID: string(engineapi.BackendTailcat), TargetKind: string(engineapi.TargetDevice), TargetID: "dev-mac", PeerID: "dev-mac", State: string(engineapi.TargetSent), ReceiptStage: string(engineapi.ReceiptStageRemoteReceived)},
			{BackendID: string(engineapi.BackendTailcat), TargetKind: string(engineapi.TargetDevice), TargetID: "dev-phone", PeerID: "dev-phone", State: string(engineapi.TargetSent), ReceiptStage: string(engineapi.ReceiptStageRemoteReceived)},
		},
	}

	k := desktopkit.Kit{}
	tester := ui.NewTester(func() {
		k.Apply()
		d.renderDeliverySection(k, v, false, nil)
	}, 720, 480)
	tester.Frame()
	if !tester.HasText("已送达 2/2 台设备") {
		t.Fatalf("expected persisted per-device summary after restart, texts=%v", tester.Texts())
	}
	if err := tester.Click("已送达 2/2 台设备"); err != nil {
		t.Fatalf("expand persisted delivery card: %v", err)
	}
	tester.Frame()
	if !tester.HasText("Mac-mini.local") || !tester.HasText("M02 Physical") || !tester.HasText("对端已接收") {
		t.Fatalf("expected persisted target rows after expanding, texts=%v", tester.Texts())
	}
}
