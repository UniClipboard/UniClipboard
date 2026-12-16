package desktopui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// An offline outcome can be open by default, painted as critical, or confused
// with a refusal, a receipt timeout, or an unavailable external service.
// A failed transfer can repeat the failure label beside a specific reason.
// A transfer-center retry can leave its card hidden in the finished tab or
// add a second card when the operation feed reports the new attempt.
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
	submissions := make(chan api.SubmitInput, 1)
	admit := make(chan struct{})
	client := api.NewClient("unused")
	client.WrapTransport(func(http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			var payload any
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/submissions":
				var input api.SubmitInput
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					return nil, err
				}
				select {
				case submissions <- input:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				// Keep admission pending while the view receives the retry operation.
				select {
				case <-admit:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				payload = engine.SubmissionResult{RequestID: engineapi.RequestID(input.RequestID), Phase: engineapi.SubmissionCommitted, OperationID: "retry-attempt", SyncDisposition: engineapi.SyncQueued}
			case r.Method == http.MethodGet && r.URL.Path == "/v1/operations":
				payload = []engine.Operation{op}
			case r.Method == http.MethodGet && r.URL.Path == "/v1/operations/retry-attempt":
				payload = engine.Operation{ID: "retry-attempt", Phase: engineapi.PhaseCompleted, Outcome: engineapi.OutcomeFailed}
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/submissions/"):
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			default:
				return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			body, err := json.Marshal(payload)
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
	tt := ui.NewTester(func() {
		k.Apply()
		d.renderDeliverySection(k, &entry{id: "history"}, false, nil)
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
	d.publishView()
	tt.Frame()
	if !tt.HasText("未送达") || tt.HasText("离线") || !tt.HasText("收起") {
		t.Fatalf("reconnection should update the label and respect the open disclosure, texts=%v", tt.Texts())
	}
	original := target.Targets[0]
	target.Targets[0].Error = &engine.Error{Code: engineapi.CodeSyncDisabled}
	d.publishView()
	tt.Frame()
	if !tt.HasText("本机暂停同步，未发送") || tt.HasText("未送达") || tt.HasText("发送失败") {
		t.Fatalf("local sync pause should explain why the item was not sent, texts=%v", tt.Texts())
	}
	if item := d.deliveryTargetItem("send", target.Targets[0]); item.Tone != desktopkit.StatusNeutral {
		t.Fatalf("local sync pause should use neutral styling, item=%+v", item)
	}
	target.Targets[0] = original
	phone.Error = &engine.Error{Code: engineapi.CodeSyncDisabled}
	phone.ReceiptStage = engineapi.ReceiptStageLocalWritten
	if item := d.deliveryTargetItem("send", phone); item.Status != "未收到对端确认" || item.Reason == "" {
		t.Fatalf("local write must retain receipt uncertainty, item=%+v", item)
	}
	phone.ReceiptStage = ""
	phone.Error = &engine.Error{Code: engineapi.CodeSourceChanged}
	if item := d.deliveryTargetItem("send", phone); item.Tone != desktopkit.StatusCritical || item.Reason != "源文件已变更或不存在" {
		t.Fatalf("explicit failure must retain its reason, item=%+v", item)
	}
	if err := tt.Click("已发送 1/2"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("重试") || !tt.HasText("明细") {
		t.Fatalf("details should collapse on request, texts=%v", tt.Texts())
	}
	t.Run("transfer-center-failure-label", func(t *testing.T) {
		phone.Error = &engine.Error{Code: engineapi.CodeLANUnreachable}
		phone.TransportRoute = engineapi.RouteLANDirect
		failed := op
		failed.Outcome = engineapi.OutcomeFailed
		failed.Targets = []engine.TargetStatus{phone}
		failureView := &viewState{language: d.language, devices: d.devices, live: &liveState{}}
		failureView.live.applyOperations([]engine.Operation{failed})
		transfer := ui.NewTester(func() {
			k.Apply()
			ui.Row().Style(s.Padding(20)).Children(func() {
				failureView.sidebarTransferCenter(k, false)
			})
		}, 900, 600)
		transfer.Frame()
		if err := transfer.Click("传输任务"); err != nil {
			t.Fatal(err)
		}
		transfer.Frame()
		if _, ok := transfer.AccessByRole(ui.RoleButton, "重发"); !ok ||
			!transfer.HasText("无法通过局域网连接对端") {
			t.Fatalf("failed transfer should show the reason and resend action, texts=%v", transfer.Texts())
		}
		if transfer.HasText("发送失败") {
			t.Fatalf("failed transfer should omit duplicate failure labels, texts=%v", transfer.Texts())
		}
		if err := transfer.Click("关闭"); err != nil {
			t.Fatal(err)
		}
		transfer.Frame()
		if failureView.transferPopoverOpen {
			t.Fatal("Transfers popup should be closed")
		}
		now := time.Now()
		failureView.reconcileTransferAutoHide(now)
		failureView.reconcileTransferAutoHide(now.Add(transferRecentBannerWindow + time.Second))
		if err := transfer.Click("传输任务"); err != nil {
			t.Fatal(err)
		}
		transfer.Frame()
		if !transfer.HasText("未送达的传输仍会保留，可在此移除。") {
			t.Fatalf("failed transfer footer should explain retention and removal, texts=%v", transfer.Texts())
		}
		if err := transfer.Click("移除记录"); err != nil {
			t.Fatal(err)
		}
		if failureView.sidebarTransferVisible() {
			t.Fatal("removing the only transfer should hide the Transfers entry")
		}
	})
	t.Run("transfer-center-retry", func(t *testing.T) { checkTransferCenterRetry(t, d, op, submissions, admit) })
	if t.Failed() {
		return
	}
	receipt := `{"offline_device":"neutral","reconnected_device":"not_delivered","channel":"sent","receipt_uncertainty":true,"explicit_failure":true,"local_sync_pause":"not_sent","retry_button":true,"initial_and_manual_collapse":true,"transfer_center_no_duplicate_failure_labels":true,"transfer_retry_kept_card_id":true,"failed_retry_returned_to_original_card":true,"independent_send_remained_visible":true,"native_ui":false}`
	if path := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); path != "" {
		if err := os.WriteFile(path, []byte(receipt+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func checkTransferCenterRetry(t *testing.T, d *viewState, original engine.Operation, submissions <-chan api.SubmitInput, admit chan struct{}) {
	t.Helper()
	d.entries = []entry{{id: string(original.HistoryID), title: "unic-test.bin"}}
	kit := desktopkit.Kit{}
	view := ui.NewTester(func() {
		kit.Apply()
		ui.Row().Style(s.Padding(20)).Children(func() {
			d.sidebarTransferCenter(kit, false)
		})
	}, 650, 600)
	proof.Capture(t, view)
	view.Frame()
	for _, label := range []string{"传输任务", "重发"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	var input api.SubmitInput
	select {
	case input = <-submissions:
	case <-time.After(5 * time.Second):
		t.Fatal("transfer center retry did not submit")
	}
	if input.RequestID == "" || input.HistoryID != string(original.HistoryID) || !slices.Equal(input.DeviceIDs, []string{"phone"}) {
		t.Fatalf("transfer center retried a different history item or target: %+v", input)
	}
	waiting := d.collectTransferAggregate(true)
	if len(waiting.items) != 1 || waiting.items[0].ID != string(original.ID) || waiting.activeCount != 1 || !view.HasText("正在准备发送…") {
		t.Fatalf("preparation did not keep the original card visible after retry: cards=%+v view=%v", waiting.items, view.Texts())
	}

	retry := original
	retry.ID, retry.RequestID = "retry-attempt", engineapi.RequestID(input.RequestID)
	retry.Phase, retry.Outcome = engineapi.PhaseSending, ""
	retry.Targets = []engine.TargetStatus{original.Targets[0]}
	retry.Targets[0].State, retry.Targets[0].Error = engineapi.TargetSending, nil
	retry.Targets[0].Progress = &engineapi.TransferProgress{BytesSent: 42, TotalBytes: 100}
	independent := retry
	independent.ID, independent.RequestID = "independent-attempt", "independent-request"
	independent.Targets = slices.Clone(retry.Targets)
	independent.Targets[0].Progress = &engineapi.TransferProgress{BytesSent: 1 << 19, TotalBytes: 1 << 20}
	d.live.applyOperations([]engine.Operation{retry, independent, original})
	d.publishView()
	view.Frame()
	progress := d.collectTransferAggregate(false)
	if len(progress.items) != 2 || progress.activeCount != 2 || progress.doneCount != 0 ||
		!slices.ContainsFunc(progress.items, func(item desktopkit.TransferTaskItem) bool {
			return item.ID == string(original.ID) && item.StatusText == "42%"
		}) ||
		!slices.ContainsFunc(progress.items, func(item desktopkit.TransferTaskItem) bool {
			return item.ID == string(independent.ID) && item.StatusText == "50%"
		}) {
		t.Fatalf("retry progress duplicated, replaced, or merged transfer cards: %+v", progress.items)
	}
	if !view.HasText("42%") || !view.HasText("50%") || !view.HasText("WeType") {
		t.Fatalf("transfer center did not render both active cards and retain the other target: %v", view.Texts())
	}
	t.Run("progress", func(t *testing.T) { proof.Capture(t, view) })

	retry.Phase, retry.Outcome = engineapi.PhaseCompleted, engineapi.OutcomeFailed
	retry.Targets = []engine.TargetStatus{original.Targets[0]}
	d.live.applyOperations([]engine.Operation{retry, independent, original})
	close(admit)
	deadline := time.After(5 * time.Second)
	for d.live.sendCancel != nil {
		select {
		case apply := <-d.live.results:
			apply()
		case <-deadline:
			t.Fatal("failed retry did not finish")
		}
	}
	d.publishView()
	view.Frame()
	finished := d.collectTransferAggregate(false)
	if len(finished.items) != 2 || finished.activeCount != 1 || finished.failedCount != 1 ||
		!slices.ContainsFunc(finished.items, func(item desktopkit.TransferTaskItem) bool { return item.ID == string(original.ID) && item.CanRetry }) {
		t.Fatalf("failed retry did not restore the retry action on the original card: %+v", finished.items)
	}
	if !view.HasText("50%") || !view.HasText("重发") {
		t.Fatalf("failed retry did not remain visible beside the independent send: %v", view.Texts())
	}
}
