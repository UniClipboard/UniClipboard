package history

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestDeliveryCardHiddenUntilSyncRequested(t *testing.T) {
	d := historyFixture(t, nil)
	entry := &browse.Entry{ID: "local"}
	k := desktopkit.Kit{}
	tt := ui.NewTester(func() {
		k.Apply()
		ui.Column().Children(func() {
			d.DeliveryCard(k, entry, false, nil)
			ui.Text("after")
		})
	}, 600, 300)
	defer tt.Close()

	assertHidden := func() {
		t.Helper()
		d.publish()
		tt.Frame()
		if after, ok := tt.Find("after"); !ok || after.Y != 0 || tt.HasText("未请求同步") {
			t.Fatalf("unrequested delivery took up space: after=%v texts=%v", after, tt.Texts())
		}
	}
	assertHidden()
	entry.SyncState = string(engineapi.HistorySyncPending)
	d.publish()
	tt.Frame()
	if !tt.HasText("正在发送") {
		t.Fatalf("missing pending status: %v", tt.Texts())
	}
	entry.SyncState = string(engineapi.HistorySyncNotRequested)
	assertHidden()
	entry.SyncBackends = []api.HistoryBackendSync{{
		BackendID: string(engineapi.BackendTailcat), State: entry.SyncState, Disposition: string(engineapi.BackendDisabled),
	}}
	assertHidden()
}

func TestLiveDeliverySectionRendersPerDeviceProgressAndReceipt(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	d := historyFixture(t, nil)
	d.browser.Language = "zh-CN"
	d.browser.Sources = []browse.Source{{ID: "dev-mac", DeviceID: "dev-mac", Name: "MacBook Pro"}}
	d.app.Delivery.Observe([]engine.Operation{{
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

	if d.app.Delivery.ActiveCount() != 1 {
		t.Fatalf("activeOps = %d, want 1", d.app.Delivery.ActiveCount())
	}

	k := desktopkit.Kit{}
	detailEntry := &browse.Entry{
		ID:        "hist-file-1",
		SyncState: "pending",
	}
	tester := ui.NewTester(func() {
		k.Apply()
		d.DeliveryCard(k, detailEntry, false, nil)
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

	// Transition to remote_received and verify UI updates to "对端已接收" without collapsing.
	d.app.Delivery.Observe([]engine.Operation{{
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
	d.publish()
	tester.Frame()
	if !tester.HasText("对端已接收") {
		t.Fatalf("expected MacBook Pro receipt confirmation label after remote_received, texts=%v", tester.Texts())
	}
}

func TestHistoryDeliveryDisclosureSurvivesDetailRefresh(t *testing.T) {
	for _, layout := range []string{"list", "grid"} {
		t.Run(layout, func(t *testing.T) {
			d := historyFixture(t, nil)
			d.browser.Sources = []browse.Source{{ID: "windows", DeviceID: "windows", Name: "Windows"}}
			d.browser.Rows = []browse.Entry{{ID: "first", Text: "First"}, {ID: "second", Text: "Second"}}
			var ops []engine.Operation
			for _, item := range d.browser.Rows {
				ops = append(ops, engine.Operation{Kind: engineapi.OperationSend, HistoryID: engineapi.HistoryID(item.ID), Targets: []engine.TargetStatus{{
					TargetKind: engineapi.TargetDevice, TargetID: "windows", State: engineapi.TargetFailed,
				}}})
			}
			d.app.Delivery.Observe(ops)
			d.Select("first")
			k := desktopkit.Kit{}
			tt := ui.NewTesterWith(func() {
				k.Apply()
				if layout == "grid" {
					d.gridDetailDrawer(k, d.browser.Rows)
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
			d.browser.Rows = slices.Clone(d.browser.Rows)
			d.publish()
			tt.Frame()
			if header, ok := tt.AccessByRole(ui.RoleButton, summary); !ok || !header.Expanded {
				t.Fatal("history refresh collapsed the selected entry's delivery details")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "重试 "+d.browser.Sources[0].Name); !ok {
				t.Fatal("history refresh removed the revealed Retry button")
			}
			d.Select("second")
			d.publish()
			tt.Frame()
			if header, ok := tt.AccessByRole(ui.RoleButton, summary); !ok || header.Expanded {
				t.Fatal("newly selected history entry did not start collapsed")
			}
		})
	}
}

func TestDeliveryTargetMetaIconsExternalChannelAndRetryability(t *testing.T) {
	d := historyFixture(t, nil)
	d.browser.Language = "zh-CN"
	d.browser.Sources = []browse.Source{
		{ID: "dev-iphone", DeviceID: "dev-iphone", Name: "iPhone", Icon: desktopkit.IconDesktop, DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSiOS}},
		{ID: "dev-mac", DeviceID: "dev-mac", Name: "Mac-mini.local", Icon: desktopkit.IconDesktop, DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}},
	}
	d.app.Devices.Accept(api.Status{Peers: []api.PeerStatus{{ID: "ch-wetype", Name: "WeType", Kind: "external"}}}, false)
	iphone := d.TargetItem("op1", delivery.Target(engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetKind:   engineapi.TargetDevice,
		TargetID:     "dev-iphone",
		PeerID:       "dev-iphone",
		State:        engineapi.TargetFailed,
		ReceiptStage: engineapi.ReceiptStageLocalWritten,
		Error:        &engine.Error{Code: engineapi.CodeTimeout},
	}))
	if iphone.Icon != desktopkit.IconPhone || iphone.External || !iphone.Retryable || iphone.RetryTarget != "dev-iphone" || iphone.Reason == "" {
		t.Fatalf("iphone delivery item = %+v", iphone)
	}

	mac := d.TargetItem("op1", delivery.Target(engine.TargetStatus{
		BackendID:    engineapi.BackendTailcat,
		TargetKind:   engineapi.TargetDevice,
		TargetID:     "dev-mac",
		PeerID:       "dev-mac",
		State:        engineapi.TargetSent,
		ReceiptStage: engineapi.ReceiptStageRemoteReceived,
	}))
	if mac.Icon != desktopkit.IconDesktop || !mac.Confirmed || mac.Retryable {
		t.Fatalf("mac delivery item = %+v", mac)
	}

	relay := d.TargetItem("op1", delivery.Target(engine.TargetStatus{
		BackendID:      engineapi.BackendTailcat,
		TargetKind:     engineapi.TargetDevice,
		TargetID:       "dev-mac",
		PeerID:         "dev-mac",
		State:          engineapi.TargetSent,
		ReceiptStage:   engineapi.ReceiptStageRelayStored,
		TransportRoute: engineapi.RouteRelay,
	}))
	if relay.Tone != desktopkit.StatusPositive || relay.Confirmed || relay.Status != "已暂存中转" {
		t.Fatalf("relay delivery item = %+v", relay)
	}

	wetype := d.TargetItem("op1", delivery.Target(engine.TargetStatus{
		BackendID:  "unic.wxime",
		TargetKind: engineapi.TargetGroup,
		TargetID:   "ch-wetype",
		State:      engineapi.TargetFailed,
		Error:      &engine.Error{Code: engineapi.CodeTimeout},
	}))
	if wetype.Icon != desktopkit.IconLink || !wetype.External || wetype.Retryable || wetype.Label != "WeType" {
		t.Fatalf("wetype delivery item = %+v", wetype)
	}
}

func TestPersistedSyncTargetsRenderAfterRestartWithoutLiveOperation(t *testing.T) {
	d := historyFixture(t, nil)
	d.browser.Language = "zh-CN"
	d.browser.Sources = []browse.Source{
		{ID: "dev-mac", DeviceID: "dev-mac", Name: "Mac-mini.local", Icon: desktopkit.IconDesktop, DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}},
		{ID: "dev-phone", DeviceID: "dev-phone", Name: "M02 Physical", Icon: desktopkit.IconPhone, DeviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid}},
	}
	v := &browse.Entry{
		ID:        "hist-persisted-1",
		SyncState: "sent",
		SyncBackends: []api.HistoryBackendSync{
			{BackendID: string(engineapi.BackendTailcat), State: "sent", Disposition: string(engineapi.BackendQueued)},
		},
		SyncTargets: []api.HistoryTargetSync{
			{BackendID: string(engineapi.BackendTailcat), TargetKind: string(engineapi.TargetDevice), TargetID: "dev-mac", PeerID: "dev-mac", State: string(engineapi.TargetSent), ReceiptStage: string(engineapi.ReceiptStageRemoteReceived)},
			{BackendID: string(engineapi.BackendTailcat), TargetKind: string(engineapi.TargetDevice), TargetID: "dev-phone", PeerID: "dev-phone", State: string(engineapi.TargetSent), ReceiptStage: string(engineapi.ReceiptStageRemoteReceived)},
		},
	}

	k := desktopkit.Kit{}
	tester := ui.NewTester(func() {
		k.Apply()
		d.DeliveryCard(k, v, false, nil)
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
