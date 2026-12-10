package desktopui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// An offline outcome can be open by default, painted as critical, or confused
// with a refusal, a receipt timeout, or an unavailable external service.
func scenarioHistoryDeliveryStatus(t *testing.T) {
	ctx := t.Context()
	unavailable := &engine.Error{Code: engine.CodeUnavailable}
	op := engine.Operation{
		ID: "send", HistoryID: "history", Kind: engine.OperationSend,
		Phase: engine.PhaseCompleted, Outcome: engine.OutcomePartial, UpdatedAtMs: time.Now().UnixMilli(),
		Targets: []engine.TargetStatus{
			{TargetKind: engine.TargetDevice, TargetID: "phone", State: engine.TargetFailed, Error: unavailable},
			{TargetKind: engine.TargetGroup, TargetID: "channel", State: engine.TargetSent},
		},
	}
	client := api.NewClient("unused")
	client.WrapTransport(func(http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/operations" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
			}
			body, err := json.Marshal([]engine.Operation{op})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, err
		})
	})
	d := &viewState{
		language: "zh-CN",
		devices:  []device{{id: "phone", name: "Phone"}},
		channels: []externalChannel{{id: "channel", name: "WeType"}},
		live:     &liveState{ctx: ctx, client: client, opsDirty: true, results: make(chan func(), 1)},
	}
	d.live.loadOperations(d)
	select {
	case apply := <-d.live.results:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("operation refresh timed out")
	}
	k := desktopkit.Kit{}
	tt := ui.NewTester(func(c *ui.Context) {
		k.Apply(c)
		d.renderDeliverySection(c, k, &entry{id: "history"}, false)
	}, 600, 400)
	tt.Frame()
	if !tt.HasText("明细") || tt.HasText("收起") || tt.HasText("重试") {
		t.Fatalf("delivery details should start collapsed, texts=%v", tt.Texts())
	}
	if err := tt.Click("已发送 1/2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "重试 Phone"); !ok || !tt.HasText("离线") || tt.HasText("发送失败") || !tt.HasText("WeType") {
		t.Fatalf("offline device should be retryable next to the sent channel, texts=%v", tt.Texts())
	}
	target, ok := d.live.operationForHistory("history")
	if !ok {
		t.Fatal("missing operation from the local API")
	}
	phone := target.Targets[0]
	if item := d.deliveryTargetItem("send", phone); item.Tone != desktopkit.StatusNeutral || item.Reason != "" {
		t.Fatalf("offline device should use neutral presentation without a raw error tooltip, item=%+v", item)
	}
	d.devices[0].online = true
	tt.Frame()
	if !tt.HasText("未送达") || tt.HasText("离线") || !tt.HasText("收起") {
		t.Fatalf("reconnection should update the label and respect the open disclosure, texts=%v", tt.Texts())
	}
	original := target.Targets[0]
	target.Targets[0].Error = &engine.Error{Code: engine.CodeSyncDisabled}
	tt.Frame()
	if !tt.HasText("本机暂停同步，未发送") || tt.HasText("未送达") || tt.HasText("发送失败") {
		t.Fatalf("local sync pause should explain why the item was not sent, texts=%v", tt.Texts())
	}
	if item := d.deliveryTargetItem("send", target.Targets[0]); item.Tone != desktopkit.StatusNeutral {
		t.Fatalf("local sync pause should use neutral styling, item=%+v", item)
	}
	target.Targets[0] = original
	phone.Error = &engine.Error{Code: engine.CodeSyncDisabled}
	phone.ReceiptStage = engine.ReceiptStageLocalWritten
	if item := d.deliveryTargetItem("send", phone); item.Status != "未收到对端确认" || item.Reason == "" {
		t.Fatalf("local write must retain receipt uncertainty, item=%+v", item)
	}
	phone.ReceiptStage = ""
	phone.Error = &engine.Error{Code: engine.CodeSourceChanged}
	if item := d.deliveryTargetItem("send", phone); item.Tone != desktopkit.StatusCritical || item.Reason != "源文件已变更或不存在" {
		t.Fatalf("explicit failure must retain its reason, item=%+v", item)
	}
	if err := tt.Click("已发送 1/2"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("重试") || !tt.HasText("明细") {
		t.Fatalf("details should collapse on request, texts=%v", tt.Texts())
	}
	phone.Error = &engine.Error{Code: engine.CodeLANUnreachable}
	phone.TransportRoute = engine.RouteLANDirect
	op.Outcome = engine.OutcomeFailed
	op.Targets = []engine.TargetStatus{phone}
	d.live.applyOperations([]engine.Operation{op})
	transfer := ui.NewTester(func(c *ui.Context) {
		k.Apply(c)
		ui.Row(c).Padding(20).Children(func() {
			d.sidebarTransferCenter(c.Key("transfer"), k, false)
		})
	}, 900, 600)
	transfer.Frame()
	if err := transfer.Click("传输任务"); err != nil {
		t.Fatal(err)
	}
	transfer.Frame()
	if _, ok := transfer.AccessByRole(ui.RoleButton, "重试"); !ok ||
		!transfer.HasText("无法通过局域网连接对端") || !transfer.HasText("1 项存在未送达目标") {
		t.Fatalf("failed transfer should retain the reason, retry action, and failure count, texts=%v", transfer.Texts())
	}
	if transfer.HasText("发送失败") {
		t.Fatalf("failed transfer should omit duplicate failure labels, texts=%v", transfer.Texts())
	}
	receipt := `{"offline_device":"neutral","reconnected_device":"not_delivered","channel":"sent","receipt_uncertainty":true,"explicit_failure":true,"local_sync_pause":"not_sent","retry_button":true,"initial_and_manual_collapse":true,"transfer_center_no_duplicate_failure_labels":true,"native_ui":false}`
	if path := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); path != "" {
		if err := os.WriteFile(path, []byte(receipt+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
