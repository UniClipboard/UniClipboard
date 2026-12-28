package desktopui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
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

// An offline outcome can be open by default, painted as critical, or confused
// with a refusal, a receipt timeout, or an unavailable external service.
func scenarioHistoryDeliveryStatus(t *testing.T) {
	ctx := t.Context()
	unavailable := &engine.Error{Code: engineapi.CodeUnavailable}
	op := engine.Operation{
		ID: "send", HistoryID: "history", Kind: engineapi.OperationSend,
		Phase: engineapi.PhaseCompleted, Outcome: engineapi.OutcomePartial, UpdatedAtMs: time.Now().UnixMilli(),
		Targets: []engine.TargetStatus{
			{TargetKind: engineapi.TargetDevice, TargetID: "phone", State: engineapi.TargetFailed, Error: unavailable},
			{TargetKind: engineapi.TargetGroup, TargetID: "channel", State: engineapi.TargetSent},
		},
	}
	client := api.NewClient("unused")
	client.WrapTransport(func(http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/operations" {
				return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			body, err := json.Marshal([]engine.Operation{op})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, err
		})
	})
	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{ctx: ctx, client: client, results: make(chan func(), 1)})})
	d.live.Browse.Language = "zh-CN"
	d.live.Browse.Sources = []browse.Source{{ID: "phone", Name: "Phone"}}
	fixtureSession(d.live).Devices.Accept(api.Status{Peers: []api.PeerStatus{{ID: "phone", Name: "Phone"}, {ID: "channel", Kind: "external", Name: "WeType"}}}, false)
	d.live.Delivery = delivery.New(ctx, client, d.live.Events.Post)
	d.bindHistory()
	d.live.Delivery.Update()
	select {
	case apply := <-fixtureSession(d.live).Results:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("operation refresh timed out")
	}
	k := desktopkit.Kit{}
	tt := ui.NewTester(func() {
		k.Apply()
		d.history.DeliveryCard(k, &browse.Entry{ID: "history"}, false, nil)
	}, 600, 400)
	tt.Frame()
	if !tt.HasText("明细") || tt.HasText("收起") || tt.HasText("重试") {
		t.Fatalf("delivery details should start collapsed, texts=%v", tt.Texts())
	}
	if err := tt.Click("已发送 1/2"); err != nil {
		t.Fatal(err)
	}
	if retry, ok := tt.AccessByRole(ui.RoleButton, "重试 Phone"); !ok || retry.Disabled || !tt.HasText("离线") || tt.HasText("发送失败") || !tt.HasText("WeType") {
		t.Fatalf("offline device should be retryable next to the sent channel, texts=%v", tt.Texts())
	}
	target, ok := fixtureDelivery(d.live).Operation("history")
	if !ok {
		t.Fatal("missing operation from the local API")
	}
	phone := target.Targets[0]
	if item := d.history.TargetItem("send", delivery.Target(phone)); item.Tone != desktopkit.StatusNeutral || item.Reason != "" {
		t.Fatalf("offline device should use neutral presentation without a raw error tooltip, item=%+v", item)
	}
	d.live.Browse.Sources[0].Online = true
	d.publishView()
	tt.Frame()
	if !tt.HasText("未送达") || tt.HasText("离线") || !tt.HasText("收起") {
		t.Fatalf("reconnection should update the label and respect the open disclosure, texts=%v", tt.Texts())
	}
	op.Targets[0].Error = &engine.Error{Code: engineapi.CodeSyncDisabled}
	fixtureDelivery(d.live).Observe([]engine.Operation{op})
	d.publishView()
	tt.Frame()
	if !tt.HasText("本机暂停同步，未发送") || tt.HasText("未送达") || tt.HasText("发送失败") {
		t.Fatalf("local sync pause should explain why the item was not sent, texts=%v", tt.Texts())
	}
	if item := d.history.TargetItem("send", delivery.Target(op.Targets[0])); item.Tone != desktopkit.StatusNeutral {
		t.Fatalf("local sync pause should use neutral styling, item=%+v", item)
	}
	op.Targets[0] = phone
	fixtureDelivery(d.live).Observe([]engine.Operation{op})
	phone.Error = &engine.Error{Code: engineapi.CodeSyncDisabled}
	phone.ReceiptStage = engineapi.ReceiptStageLocalWritten
	if item := d.history.TargetItem("send", delivery.Target(phone)); item.Status != "未收到对端确认" || item.Reason == "" {
		t.Fatalf("local write must retain receipt uncertainty, item=%+v", item)
	}
	phone.ReceiptStage = ""
	phone.Error = &engine.Error{Code: engineapi.CodeSourceChanged}
	if item := d.history.TargetItem("send", delivery.Target(phone)); item.Tone != desktopkit.StatusCritical || item.Reason != "源文件已变更或不存在" {
		t.Fatalf("explicit failure must retain its reason, item=%+v", item)
	}
	phone.Error = &engine.Error{Code: engineapi.CodeLANUnreachable}
	phone.TransportRoute = engineapi.RouteLANDirect
	if item := d.history.TargetItem("send", delivery.Target(phone)); item.Tone != desktopkit.StatusCritical || item.Reason != "无法通过局域网连接对端" {
		t.Fatalf("LAN Direct failure must retain its reason, item=%+v", item)
	}
	// Removing pairing disables a stale action without hiding its receipt.
	fixtureSession(d.live).Devices.Accept(api.Status{}, false)
	d.publishView()
	tt.Frame()
	if retry, ok := tt.AccessByRole(ui.RoleButton, "重试 Phone"); !ok || !retry.Disabled || !tt.HasText("收起") {
		t.Fatal("a forgotten device still exposes a live retry or lost its receipt")
	}
	if err := tt.Click("已发送 1/2"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("重试") || !tt.HasText("明细") {
		t.Fatalf("details should collapse on request, texts=%v", tt.Texts())
	}
	if t.Failed() {
		return
	}
	receipt := `{"offline_device":"neutral","reconnected_device":"not_delivered","channel":"sent","receipt_uncertainty":true,"explicit_failure":true,"lan_failure":true,"local_sync_pause":"not_sent","retry_button":true,"unpaired_retry_disabled":true,"initial_and_manual_collapse":true,"native_ui":false}`
	if path := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); path != "" {
		if err := os.WriteFile(path, []byte(receipt+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
