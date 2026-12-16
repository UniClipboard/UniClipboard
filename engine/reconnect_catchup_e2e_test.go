package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/testboard"
)

func TestReconnectCatchupPreservesOfflineClipboardE2E(t *testing.T) {
	ctx := t.Context()
	var checks []string
	var latestApply []string
	t.Cleanup(func() {
		evidence, err := json.MarshalIndent(map[string]any{
			"passed":       !t.Failed(),
			"go":           runtime.Version(),
			"os":           runtime.GOOS,
			"arch":         runtime.GOARCH,
			"checks":       checks,
			"latest_apply": latestApply,
			"scope":        "two paired engines, authenticated loopback sessions, directory boards, Relay and LAN Direct disabled",
			"replay":       "go test -race ./engine -run '^TestReconnectCatchupPreservesOfflineClipboardE2E$' -count=1 -v -artifacts",
		}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "reconnect-catchup-clipboard.json"), evidence, 0o600); err != nil {
			t.Error(err)
		}
	})

	left, right := startCatchupClipboardNode(t, "Left"), startCatchupClipboardNode(t, "Right")
	leftID, rightID := pairAndConnect(t, left.engine, right.engine)
	waitCatchupPeer(t, right.engine, leftID, true)
	setBlocked := func(blocked bool) {
		t.Helper()
		left.network.SetBlocked(blocked)
		right.network.SetBlocked(blocked)
		if !blocked {
			for _, eng := range []*engine.Engine{left.engine, right.engine} {
				if err := eng.NotifyNetworkChanged(ctx); err != nil {
					t.Fatal(err)
				}
			}
		}
		waitCatchupPeer(t, left.engine, rightID, !blocked)
		waitCatchupPeer(t, right.engine, leftID, !blocked)
	}

	const leftCopy, rightCopy, newestCopy = "synthetic-left", "synthetic-right", "synthetic-right-next"
	setBlocked(true)
	left.copy(t, leftCopy, 1)
	right.copy(t, rightCopy, 1)
	setBlocked(false)
	leftReceived := waitForHistoryText(t, left.engine, rightID, rightCopy, 2)
	rightReceived := waitForHistoryText(t, right.engine, leftID, leftCopy, 2)
	left.assertManualOnly(t, leftReceived, leftCopy)
	right.assertManualOnly(t, rightReceived, rightCopy)
	checks = append(checks, "both offline copies entered the opposite history and each board kept its local copy")

	setBlocked(true)
	right.copy(t, newestCopy, 2)
	setBlocked(false)
	newest := waitForHistoryText(t, left.engine, rightID, newestCopy, 3)
	t.Cleanup(func() {
		inspectCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		latestApply = catchupApplyEvidence(inspectCtx, left.engine, newest)
		if t.Failed() {
			t.Logf("newest catch-up audit: %v", latestApply)
		}
	})
	waitUntil(t, 5*time.Second, "unchanged recipient board applies the newest catch-up", func() bool {
		rows, err := left.engine.ListReceived(ctx)
		if err != nil {
			return false
		}
		for _, row := range rows {
			if row.HistoryID == newest {
				return false
			}
		}
		return left.text(t) == newestCopy
	})
	if got := right.text(t); got != newestCopy {
		t.Fatal("the already-received peer copy displaced the sender's clipboard")
	}
	checks = append(checks, "an unchanged board automatically applied the newer catch-up while the already-received peer copy was skipped")
}

func catchupApplyEvidence(ctx context.Context, eng *engine.Engine, id engineapi.HistoryID) []string {
	result, err := eng.ListAuditTraces(ctx, engineapi.AuditListQuery{HistoryID: string(id)})
	if err != nil {
		return nil
	}
	var steps []string
	for _, summary := range result.Traces {
		trace, found, err := eng.GetAuditTrace(ctx, summary.TraceID)
		if err != nil || !found {
			continue
		}
		for _, step := range trace.Steps {
			steps = append(steps, step.Type+":"+step.Status+":"+step.ReasonCode)
		}
	}
	return steps
}

type catchupClipboardNode struct {
	engine  *engine.Engine
	network *toggleTransport
	board   testboard.Dir
}

func startCatchupClipboardNode(t *testing.T, name string) catchupClipboardNode {
	t.Helper()
	ctx := t.Context()
	network := newToggleTransport()
	eng := startRelayTestEngineWithPlugin(t, name, "", false, 10<<20, tailcat.NewOn(network), engine.Options{
		HostCapabilities: engineapi.HostCapabilities{
			ReadFormats: []string{engine.MimeText}, WriteFormats: []string{engine.MimeText},
			Observe: engineapi.AbilityAvailable, Apply: engineapi.AbilityAvailable,
		},
	})
	board := testboard.Dir(t.TempDir())
	adapter := clipboardintegration.New(clipboardintegration.Local{Engine: eng}, board, 25*time.Millisecond, nil)
	adapter.Initialize(ctx)
	if !adapter.Ready() {
		t.Fatal("clipboard observation baseline is unavailable")
	}
	finished := make(chan struct{})
	go func() { defer close(finished); adapter.Run(ctx) }()
	t.Cleanup(func() { <-finished })
	return catchupClipboardNode{engine: eng, network: network, board: board}
}

func waitCatchupPeer(t *testing.T, eng *engine.Engine, peer string, connected bool) {
	t.Helper()
	ctx := t.Context()
	waitUntil(t, 5*time.Second, "paired peer connection state", func() bool {
		devices, err := eng.ListDevices(ctx)
		if err != nil || len(devices) != 1 || devices[0].ID != peer || len(devices[0].Bindings) != 1 {
			return false
		}
		return (devices[0].Bindings[0].Connection == engineapi.Connected) == connected
	})
}

func (n catchupClipboardNode) copy(t *testing.T, value string, wantCount int) {
	t.Helper()
	ctx := t.Context()
	if err := n.board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(value)}}}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "local clipboard capture commits while the peer is offline", func() bool {
		page, err := n.engine.ListHistory(ctx, engineapi.ListHistoryRequest{
			Filter: engineapi.HistoryFilter{OriginKinds: []engineapi.HistoryOriginKind{engineapi.OriginKindLocalSystem}},
		})
		return err == nil && len(page.Items) == wantCount && n.finishedOfflineDispatch(ctx, page.Items[0].ID)
	})
}

func (n catchupClipboardNode) finishedOfflineDispatch(ctx context.Context, id engineapi.HistoryID) bool {
	page, err := n.engine.ListAuditTraces(ctx, engineapi.AuditListQuery{HistoryID: string(id)})
	if err != nil {
		return false
	}
	for _, summary := range page.Traces {
		trace, found, err := n.engine.GetAuditTrace(ctx, summary.TraceID)
		if err != nil || !found {
			continue
		}
		for _, step := range trace.Steps {
			if step.Type == "sync.skipped" && step.Meta != nil && step.Meta.Disposition == string(engineapi.SyncNoTargets) {
				return true
			}
		}
	}
	return false
}

func (n catchupClipboardNode) text(t *testing.T) string {
	t.Helper()
	contents, err := n.board.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range contents.Parts {
		if part.Format == clip.Text {
			return string(part.Data)
		}
	}
	return ""
}

func (n catchupClipboardNode) assertManualOnly(t *testing.T, id engineapi.HistoryID, wantClipboard string) {
	t.Helper()
	ctx := t.Context()
	waitUntil(t, 5*time.Second, "competing local copy makes the receipt manual-only", func() bool {
		rows, err := n.engine.ListReceived(ctx)
		if err != nil {
			return false
		}
		for _, row := range rows {
			if row.HistoryID == id {
				return row.ApplyState == engineapi.ApplyAvailable && row.AutoApplySuperseded
			}
		}
		return false
	})
	if got := n.text(t); got != wantClipboard {
		t.Fatal("reconnect catch-up overwrote the recipient's offline copy")
	}
}
