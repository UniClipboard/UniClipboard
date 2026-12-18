package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/testboard"
)

// TestLANDirectClipboardCutover uses the same directory-backed board as
// board-set and board-wait. The running adapter observes and applies each copy.
func TestLANDirectClipboardCutover(t *testing.T) {
	requireLANProcessFixture(t)
	a, b := newObservabilityRun(t), newObservabilityRun(t)
	a.artifactName, b.artifactName = "lan-clipboard-sender", "lan-clipboard-receiver"
	for _, h := range []*observabilityRun{a, b} {
		cfg := fmt.Sprintf("[audit]\nenabled=true\n[telemetry]\nendpoint=%q\n[telemetry.logs]\nenabled=false\n[telemetry.analytics]\nenabled=false\n", h.server.URL)
		h.startConfig(t, cfg)
	}
	t.Cleanup(func() { a.stop(t); b.stop(t) })
	pairSyncServices(t, a, b)
	target := lanFixturePeer(t, a).ID
	cutTailcat(t, a, b)
	pairLANServices(t, a.sock, b.sock)

	a.run(t, "automatic-text-and-image", func(t *testing.T) {
		text := []byte("new text after Tailcat cutover")
		setLANBoard(t, a, engine.MimeText, text)
		waitLANClipboard(t, a, b, engine.MimeText, "text", text, 0, 1, 1)
		a.cli(t, "config", "set", "sync.files", "false")
		b.cli(t, "config", "set", "sync.files", "false")
		image := makePNG()
		setLANBoard(t, a, engine.MimePNG, image)
		waitLANClipboard(t, a, b, engine.MimePNG, "image", image, 0, 2, 1)
		assertTailcatDisconnected(t, a, b)
		t.Logf("automatic fixtures SHA-256: text=%x png=%x", sha256.Sum256(text), sha256.Sum256(image))
		t.Log("one receiver commit and one clipboard apply per fixture, no sender echo")
	})
	if t.Failed() {
		return
	}

	const reverse = "send-only binding permits reverse text"
	const explicit = "explicit text while automatic sync is paused"
	a.run(t, "receive-direction-and-automatic-pause", func(t *testing.T) {
		setLANFixtureTextDirection(t, b, engineapi.SyncDirectionSendOnly)
		denied := []byte("text denied by receiver binding direction")
		setLANBoard(t, a, engine.MimeText, denied)
		waitLANLocalHistory(t, a, "text", len(denied))
		assertLANClipboardAbsent(t, b, engine.MimeText, denied, 2)
		allowed := []byte(reverse)
		setLANBoard(t, b, engine.MimeText, allowed)
		waitLANClipboard(t, b, a, engine.MimeText, "text", allowed, 2, 1, 1)
		setLANFixtureTextDirection(t, b, engineapi.SyncDirectionBidirectional)

		a.cli(t, "config", "set", "sync.automatic", "false")
		paused := []byte("automatic pause still records this local text")
		setLANBoard(t, a, engine.MimeText, paused)
		waitLANLocalHistory(t, a, "text", len(paused))
		assertLANClipboardAbsent(t, b, engine.MimeText, paused, 2)
		status, exit := lanFixtureSend(t, a, target, explicit)
		if exit != 0 || status.State != engineapi.TargetSent || status.TransportRoute != engineapi.RouteLANDirect || status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
			t.Fatalf("explicit send exit=%d state=%s route=%s receipt=%s", exit, status.State, status.TransportRoute, status.ReceiptStage)
		}
		waitLANClipboard(t, a, b, engine.MimeText, "text", []byte(explicit), 1, 3, 2)
		a.cli(t, "config", "set", "sync.automatic", "true")
		assertLANClipboardAbsent(t, b, engine.MimeText, paused, 3)
		assertTailcatDisconnected(t, a, b)
		t.Log("one-way binding, automatic pause, explicit delivery, and no replay verified")
	})
	if t.Failed() {
		return
	}

	a.run(t, "disable-and-reconnect", func(t *testing.T) {
		a.cli(t, "config", "set", "sync.lan_direct.enabled", "false")
		a.eventually(t, func() bool { return !lanConnected(t, a, target) })
		disabled := []byte("new clipboard content while LAN Direct is disabled")
		setLANBoard(t, a, engine.MimeText, disabled)
		waitLANLocalHistory(t, a, "text", len(disabled))
		assertLANClipboardAbsent(t, b, engine.MimeText, disabled, 3)
		assertTailcatDisconnected(t, a, b)
		original := lanTextHistoryID(t, a, "local_system", disabled)

		// A fresh authenticated LAN session must not replay clipboard history.
		a.cli(t, "config", "set", "sync.lan_direct.enabled", "true")
		assertLANClipboardAbsent(t, b, engine.MimeText, disabled, 3)
		assertTailcatDisconnected(t, a, b)
		a.eventually(t, func() bool { return lanConnected(t, a, target) })

		prior := lanTextHistoryID(t, a, "remote_device", []byte(reverse))
		if countLANRemoteHistory(t, a) != 1 {
			t.Fatal("unexpected reverse receive before cross-network reconnect")
		}
		// Restore one dialer at a time. A second interrupted session would
		// establish a new clipboard checkpoint before the catch-up request.
		for _, h := range []*observabilityRun{a, b} {
			syncControl(t, h, "dial-normal")
			if code, _ := h.request(t, "POST", "/v1/devices/refresh", "{}"); code != 200 {
				t.Fatalf("refresh devices returned %d", code)
			}
			h.eventually(t, func() bool {
				return bindingConnection(t, a, engineapi.Connected) && bindingConnection(t, b, engineapi.Connected)
			})
		}
		// Wait for the requested send before cutting its authorizing session.
		requireLANFixtureAuditStep(t, a, "history_id="+original, func(s engineapi.AuditStep) bool {
			return s.Type == "sync.target_result" && s.Meta != nil && s.Meta.ReceiptStage == string(engineapi.ReceiptStageRemoteReceived)
		})
		cutTailcat(t, a, b)
		assertLANClipboardAbsent(t, b, engine.MimeText, disabled, 4)
		requireLANCatchup(t, a, b, original, disabled)
		if !lanBoardMatches(b, engine.MimeText, []byte(explicit)) || b.syncMetric("unic.pipeline.operations", map[string]string{
			"stage": "apply", "result": "succeeded", "content_kind": "text",
		}) != 2 {
			t.Fatal("catch-up changed the intervening clipboard or applied text again")
		}
		// The opposite sender also advertises its last automatic copy on
		// reconnect. Its original LAN commit must suppress a second receive.
		if lanTextHistoryID(t, a, "remote_device", []byte(reverse)) != prior || countLANRemoteHistory(t, a) != 1 {
			t.Fatal("reverse history changed during cross-network reconnect")
		}
		restored := []byte("fresh reverse copy uses reconnected LAN Direct")
		setLANBoard(t, b, engine.MimeText, restored)
		waitLANClipboard(t, b, a, engine.MimeText, "text", restored, 4, 2, 2)
		assertTailcatDisconnected(t, a, b)
		t.Log("LAN re-enable sent nothing, authenticated reconnect committed one requested catch-up without applying it, fresh reverse LAN copy succeeded")
	})
}

func lanTextHistoryID(t *testing.T, h *observabilityRun, origin string, text []byte) string {
	t.Helper()
	var id string
	for _, item := range lanClipboardHistory(t, h) {
		if item.Origin != origin || item.Kind != "text" || item.TotalBytes != int64(len(text)) {
			continue
		}
		code, body := h.request(t, "GET", "/v1/history/"+item.ID+"/content?part=0", "")
		if code != 200 {
			t.Fatal("read text history item")
		}
		if !bytes.Equal(body, text) {
			continue
		}
		if id != "" {
			t.Fatal("duplicate text history item")
		}
		id = item.ID
	}
	if id == "" {
		t.Fatal("missing text history item")
	}
	return id
}

func lanHistoryTrace(t *testing.T, h *observabilityRun, id string) engineapi.AuditTraceDetail {
	t.Helper()
	var list engineapi.AuditListResult
	if json.Unmarshal(h.get(t, "/v1/audit/traces?history_id="+id), &list) != nil || len(list.Traces) != 1 || list.NextCursor != "" {
		t.Fatal("expected one audit trace for the history item")
	}
	var detail engineapi.AuditTraceDetail
	if json.Unmarshal(h.get(t, "/v1/audit/traces/"+list.Traces[0].TraceID), &detail) != nil {
		t.Fatal("read history audit steps")
	}
	return detail
}

func requireLANCatchup(t *testing.T, sender, receiver *observabilityRun, original string, text []byte) {
	t.Helper()
	const trigger = "reconnect_catchup"
	if lanTextHistoryID(t, sender, "local_system", text) != original {
		t.Fatal("catch-up replaced the original history item")
	}
	sent := lanHistoryTrace(t, sender, original)
	starts := 0
	for _, step := range sent.Steps {
		if step.Type == "sync.attempt_started" {
			starts++
			if step.Meta == nil || step.Meta.Trigger != trigger {
				t.Fatal("offline copy started an unsolicited send")
			}
		}
	}
	if starts != 1 || !slices.ContainsFunc(sent.Steps, func(s engineapi.AuditStep) bool {
		return s.Type == "sync.skipped" && s.Meta != nil && s.Meta.Trigger == "auto" && s.Meta.Disposition == "no_targets"
	}) {
		t.Fatal("expected one catch-up attempt on the original offline history item")
	}
	received := lanHistoryTrace(t, receiver, lanTextHistoryID(t, receiver, "remote_device", text))
	if received.Trace.ParentTraceID == "" || !slices.ContainsFunc(received.Steps, func(s engineapi.AuditStep) bool {
		return s.Type == "receive.admitted" && s.Meta != nil && s.Meta.Trigger == trigger
	}) || !slices.ContainsFunc(received.Steps, func(s engineapi.AuditStep) bool {
		return s.Type == "use.apply_deferred" && s.ReasonCode == "local_clipboard_changed"
	}) {
		t.Fatal("expected a requested catch-up deferred for the changed clipboard")
	}
	requireLANFixtureAuditStep(t, receiver, "trace_id="+received.Trace.ParentTraceID, func(s engineapi.AuditStep) bool {
		return s.Type == "sync.reconnect_catchup" && s.Meta != nil && s.Meta.Disposition == "requested"
	})
}

func setLANFixtureTextDirection(t *testing.T, node *observabilityRun, direction engineapi.SyncDirection) {
	t.Helper()
	var binding engineapi.DeviceBinding
	for _, b := range lanFixturePeer(t, node).Bindings {
		if b.InstanceID == engineapi.LANInstance {
			binding = b
		}
	}
	if binding.ID == "" {
		t.Fatal("missing LAN binding")
	}
	policy := binding.Policy
	policy.Text = direction
	input, err := json.Marshal(api.BindingEdit{Revision: binding.Revision, Policy: &policy})
	if err != nil {
		t.Fatal("encode binding policy")
	}
	if code, _ := node.request(t, "PATCH", "/v1/bindings/"+binding.ID, string(input)); code != 200 {
		t.Fatalf("binding policy update returned %d", code)
	}
}

func setLANBoard(t *testing.T, h *observabilityRun, format string, data []byte) {
	t.Helper()
	board := testboard.Dir(filepath.Join(h.home, "board"))
	if err := board.Write(clip.Snapshot{Parts: []clip.Part{{Format: format, Data: data}}}); err != nil {
		t.Fatal("write fixture clipboard")
	}
}

func lanBoardMatches(h *observabilityRun, format string, data []byte) bool {
	board := testboard.Dir(filepath.Join(h.home, "board"))
	got, err := board.Read()
	return err == nil && len(got.Parts) == 1 && got.Parts[0].Format == format && bytes.Equal(got.Parts[0].Data, data)
}

func lanClipboardHistory(t *testing.T, h *observabilityRun) []api.HistoryItem {
	t.Helper()
	var page api.HistoryPage
	if json.Unmarshal(h.get(t, "/v1/history"), &page) != nil || page.NextCursor != "" {
		t.Fatal("read all fixture history")
	}
	return page.Items
}

func waitLANLocalHistory(t *testing.T, h *observabilityRun, kind string, size int) {
	t.Helper()
	h.eventually(t, func() bool {
		return slices.ContainsFunc(lanClipboardHistory(t, h), func(item api.HistoryItem) bool {
			return item.Kind == kind && item.Origin == "local_system" && item.TotalBytes == int64(size)
		})
	})
}

func countLANRemoteHistory(t *testing.T, h *observabilityRun) int {
	t.Helper()
	count := 0
	for _, item := range lanClipboardHistory(t, h) {
		if item.Origin == "remote_device" {
			count++
		}
	}
	return count
}

func waitLANClipboard(t *testing.T, sender, receiver *observabilityRun, format, kind string, data []byte, senderCount, receiverCount, applyCount int) {
	t.Helper()
	receiver.eventually(t, func() bool { return lanBoardMatches(receiver, format, data) })
	receiver.eventually(t, func() bool {
		return receiver.syncMetric("unic.pipeline.operations", map[string]string{"stage": "apply", "result": "succeeded", "content_kind": kind}) >= float64(applyCount)
	})
	if got := countLANRemoteHistory(t, receiver); got != receiverCount {
		t.Fatalf("receiver has %d remote history rows, want %d", got, receiverCount)
	}
	if got := countLANRemoteHistory(t, sender); got != senderCount {
		t.Fatalf("sender has %d remote history rows, want %d", got, senderCount)
	}
	if got := receiver.syncMetric("unic.pipeline.operations", map[string]string{"stage": "apply", "result": "succeeded", "content_kind": kind}); got != float64(applyCount) {
		t.Fatalf("receiver applied %s content %.0f times, want %d", kind, got, applyCount)
	}
	sender.eventually(t, func() bool {
		return slices.ContainsFunc(lanClipboardHistory(t, sender), func(item api.HistoryItem) bool {
			return item.Kind == kind && item.TotalBytes == int64(len(data)) &&
				slices.ContainsFunc(item.SyncTargets, func(status api.HistoryTargetSync) bool {
					return status.TransportRoute == string(engineapi.RouteLANDirect) && status.ReceiptStage == string(engineapi.ReceiptStageRemoteReceived)
				})
		})
	})
}

func assertLANClipboardAbsent(t *testing.T, receiver *observabilityRun, format string, denied []byte, remoteCount int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if got := countLANRemoteHistory(t, receiver); got != remoteCount {
			t.Fatalf("receiver has %d remote history rows, want %d", got, remoteCount)
		}
		if lanBoardMatches(receiver, format, denied) {
			t.Fatal("unexpected clipboard application")
		}
	}
}
