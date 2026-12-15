package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/plugin"
)

// silentCatchupOffer lets the real session reader keep running while the
// other peer waits for a catch-up offer that never arrives.
type silentCatchupOffer struct {
	*tailcat.Plugin
	started chan struct{}
}

func (p *silentCatchupOffer) SetPeerCatchupCallbacks(callbacks plugin.PeerCatchupCallbacks) {
	callbacks.Offer = func(ctx context.Context, _, _, _ string) (plugin.PeerCatchupCandidate, string) {
		select {
		case p.started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return plugin.PeerCatchupCandidate{}, "timeout"
	}
	p.Plugin.SetPeerCatchupCallbacks(callbacks)
}

func TestReconnectCatchupLookupTimeoutE2E(t *testing.T) {
	ctx := t.Context()
	trA, trB := newDeviceInfoTestTransport(t), newDeviceInfoTestTransport(t)
	offerStarted := make(chan struct{}, 1)
	a := newDeviceInfoNode(t, t.TempDir(), trA, api.DeviceInfo{}, nil)
	b := newDeviceInfoNode(t, t.TempDir(), trB, api.DeviceInfo{}, func(p *tailcat.Plugin) plugin.Plugin {
		return &silentCatchupOffer{Plugin: p, started: offerStarted}
	})
	var result, reason string
	var liveTextVerified bool
	t.Cleanup(func() {
		data, err := json.MarshalIndent(map[string]any{
			"passed":             !t.Failed(),
			"lookup_result":      result,
			"lookup_reason":      reason,
			"live_text_verified": liveTextVerified,
			"replay":             "go test -race ./engine -run '^TestReconnectCatchupLookupTimeoutE2E$' -count=1 -v -artifacts",
		}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "reconnect-catchup-timeout.json"), data, 0o600); err != nil {
			t.Error(err)
		}
	})
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	trA.SetBlocked(true)
	trB.SetBlocked(true)
	eventually(t, "both peer sessions closed", func() bool { return !linked(a, b) && !linked(b, a) })
	trA.SetBlocked(false)
	trB.SetBlocked(false)
	for _, n := range []node{a, b} {
		if err := n.e.NotifyNetworkChanged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-offerStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the reconnected peer did not query the withheld offer")
	}
	step := waitForReconnectCatchupTimeout(ctx, t, a.e)
	result, reason = step.Meta.Disposition, step.ReasonCode
	if !connected(a, b) {
		t.Fatal("the catch-up lookup timeout interrupted the peer session")
	}
	deliverTextAndWait(t, b.e, a.e, "synthetic-live-copy-after-catchup-timeout")
	liveTextVerified = true
}

func waitForReconnectCatchupTimeout(ctx context.Context, t *testing.T, e *Engine) api.AuditStep {
	t.Helper()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		page, err := e.ListAuditTraces(ctx, api.AuditListQuery{ReasonCode: "timeout"})
		if err != nil {
			t.Fatal(err)
		}
		for _, summary := range page.Traces {
			trace, found, err := e.GetAuditTrace(ctx, summary.TraceID)
			if err != nil {
				t.Fatal(err)
			}
			if !found {
				continue
			}
			for _, step := range trace.Steps {
				if step.Type == "sync.reconnect_catchup" && step.Status == "failed" && step.ReasonCode == "timeout" &&
					step.Meta != nil && step.Meta.Disposition == "timeout" && step.Meta.Trigger == "reconnect_catchup" {
					return step
				}
			}
		}
	}
	t.Fatal("no finite reconnect catch-up timeout audit step")
	return api.AuditStep{}
}
