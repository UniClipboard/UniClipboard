package engine_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

type concurrencyActionPlugin struct {
	id         string
	slow       bool
	slowEnter  chan struct{}
	slowOnce   sync.Once
	slowGate   chan struct{}
	active     atomic.Int32
	peak       atomic.Int32
	entries    atomic.Int32
	exits      atomic.Int32
	quickEntry atomic.Int32
}

func (p *concurrencyActionPlugin) Spec() plugin.Spec {
	actions := []plugin.ActionSpec{
		{
			ID: "quick", Title: "Quick", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			Effect:      plugin.ActionEffectOpenURL,
			PostActions: []string{plugin.ActionPostNone},
			TimeoutMS:   250,
		},
	}
	if p.slow {
		actions = append(actions, plugin.ActionSpec{
			ID: "slow", Title: "Slow", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			Effect:      plugin.ActionEffectOpenURL,
			PostActions: []string{plugin.ActionPostNone},
			TimeoutMS:   5000,
		})
	}
	return plugin.Spec{
		ID:           p.id,
		Version:      "1.0.0",
		APIVersion:   1,
		Capabilities: []string{plugin.CapAction},
		Actions:      actions,
	}
}

func (p *concurrencyActionPlugin) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (p *concurrencyActionPlugin) Start(context.Context) error                            { return nil }
func (p *concurrencyActionPlugin) Close(context.Context) error                            { return nil }

func (p *concurrencyActionPlugin) Run(ctx context.Context, ac plugin.ActionContext) error {
	p.entries.Add(1)
	cur := p.active.Add(1)
	for {
		prev := p.peak.Load()
		if cur <= prev || p.peak.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer func() {
		p.active.Add(-1)
		p.exits.Add(1)
	}()

	if ac.Action() == "slow" {
		p.slowOnce.Do(func() { close(p.slowEnter) })
		select {
		case <-p.slowGate:
		case <-ctx.Done():
			return ctx.Err()
		}
	} else {
		p.quickEntry.Add(1)
	}
	return ac.OpenURL("https://example.invalid/drill")
}

// TestPluginInstanceActionConcurrencyDrill implements the W7 Plugins drill:
// two in-process Go action plugins on one Engine, holding plugin A's slow
// action at a barrier while running quick actions on B (control) and A.
func TestPluginInstanceActionConcurrencyDrill(t *testing.T) {
	ctx := t.Context()
	pluginA := &concurrencyActionPlugin{
		id:        "test.plugin.a",
		slow:      true,
		slowEnter: make(chan struct{}),
		slowGate:  make(chan struct{}),
	}
	pluginB := &concurrencyActionPlugin{id: "test.plugin.b"}

	e, err := engine.New(ctx, engine.Options{
		DataDir:  t.TempDir(),
		Settings: engine.DefaultSettings(),
		Plugins: []engineapi.PluginInstance{
			{Plugin: pluginA, Builtin: true},
			{Plugin: pluginB, Builtin: true},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		select {
		case <-pluginA.slowGate:
		default:
			close(pluginA.slowGate)
		}
		_ = e.Close(context.Background())
	}()
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	actions, err := e.ListActions(ctx)
	if err != nil {
		t.Fatalf("ListActions: %v", err)
	}
	keyFor := func(pid, aid string) string {
		for _, a := range actions {
			if string(a.PluginID) == pid && a.ID == aid {
				return a.Key
			}
		}
		t.Fatalf("action %s/%s not found in %+v", pid, aid, actions)
		return ""
	}
	keyASlow := keyFor(pluginA.id, "slow")
	keyAQuick := keyFor(pluginA.id, "quick")
	keyBQuick := keyFor(pluginB.id, "quick")

	lease, err := e.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME: engine.MimeText, Size: 10, Reader: strings.NewReader("drill-item"),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	subRes, err := e.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "w7-seed", LeaseID: lease.LeaseID, LocalOnly: true,
	})
	_ = e.ReleaseContent(ctx, lease.LeaseID)
	if err != nil || subRes.HistoryID == "" {
		t.Fatalf("CommitContent: %+v %v", subRes, err)
	}
	histID := subRes.HistoryID

	// 1. Start A's slow action and wait until it enters its callback.
	type actionOut struct {
		res engine.ActionResult
		err error
	}
	slowDone := make(chan actionOut, 1)
	go func() {
		r, er := e.RunAction(ctx, engineapi.RunActionRequest{
			RequestID: "w7-a-slow", HistoryID: histID, Key: keyASlow,
		})
		slowDone <- actionOut{r, er}
	}()
	select {
	case <-pluginA.slowEnter:
	case <-time.After(5 * time.Second):
		t.Fatal("plugin A slow action did not enter barrier")
	}

	// 2. Control: plugin B's quick action MUST always succeed independently.
	resB, errB := e.RunAction(ctx, engineapi.RunActionRequest{
		RequestID: "w7-b-quick", HistoryID: histID, Key: keyBQuick,
	})
	if errB != nil || resB.Effect == nil || resB.Effect.Kind != "open_url" {
		t.Fatalf("plugin B quick action failed: res=%+v err=%v", resB, errB)
	}

	// 3. Run plugin A's quick action while A's slow action is held at the barrier.
	resAQ, errAQ := e.RunAction(ctx, engineapi.RunActionRequest{
		RequestID: "w7-a-quick", HistoryID: histID, Key: keyAQuick,
	})

	// Default shipped serialization (limit=1): A's quick action times out with 0 entries and peak=1.
	wantQuickCode := engineapi.CodeTimeout
	wantQuickEntries := int32(0)
	wantPeakA := int32(1)
	assertCode(t, "plugin A quick action", errAQ, wantQuickCode)
	if wantQuickCode == "" && (resAQ.Effect == nil || resAQ.Effect.Kind != "open_url") {
		t.Fatalf("expected open_url effect on concurrent quick action, got %+v", resAQ)
	}
	if got := pluginA.quickEntry.Load(); got != wantQuickEntries {
		t.Fatalf("plugin A quick entries = %d, want %d", got, wantQuickEntries)
	}
	if got := pluginA.peak.Load(); got != wantPeakA {
		t.Fatalf("plugin A peak active = %d, want %d", got, wantPeakA)
	}

	// 4. Release A's slow callback and verify clean completion, zero outstanding callbacks, unchanged history, no dispatch.
	close(pluginA.slowGate)
	outSlow := <-slowDone
	if outSlow.err != nil || outSlow.res.Effect == nil || outSlow.res.Effect.Kind != "open_url" {
		t.Fatalf("plugin A slow action failed: res=%+v err=%v", outSlow.res, outSlow.err)
	}
	if got := pluginA.active.Load(); got != 0 {
		t.Fatalf("plugin A active after completion = %d, want 0", got)
	}
	if pluginA.entries.Load() != pluginA.exits.Load() || pluginB.entries.Load() != pluginB.exits.Load() {
		t.Fatalf("callback entry/exit mismatch: A=%d/%d B=%d/%d",
			pluginA.entries.Load(), pluginA.exits.Load(), pluginB.entries.Load(), pluginB.exits.Load())
	}
	hist, err := e.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
	if err != nil || len(hist.Items) != 1 || hist.Items[0].ID != histID {
		t.Fatalf("history changed unexpectedly: %+v err=%v", hist, err)
	}
	ops, err := e.ListOperations(ctx)
	if err != nil || len(ops) != 0 {
		t.Fatalf("unexpected dispatch created: %+v err=%v", ops, err)
	}
}
