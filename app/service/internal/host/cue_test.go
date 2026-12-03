package host

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

type testCueURLPlugin struct {
	runs atomic.Int32
}

func (*testCueURLPlugin) Spec() plugin.Spec {
	return plugin.Spec{
		ID:           "test.hostcue",
		Version:      "1.0.0",
		APIVersion:   1,
		Capabilities: []string{plugin.CapAction},
		Actions: []plugin.ActionSpec{{
			ID:          "open",
			Title:       "Open Test",
			Icon:        "link",
			Accepts:     []string{"text"},
			Effect:      plugin.ActionEffectOpen,
			Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostNone},
			Cue:         &plugin.ActionCueSpec{Origins: []string{"explicit"}, RequiredTags: []string{plugin.TagLink}, Priority: 90},
		}},
	}
}
func (*testCueURLPlugin) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (*testCueURLPlugin) Start(context.Context) error                            { return nil }
func (*testCueURLPlugin) Close(context.Context) error                            { return nil }
func (p *testCueURLPlugin) Run(_ context.Context, ac plugin.ActionContext) error {
	p.runs.Add(1)
	return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "https://secret-cue.example.com/private?tok=1"})
}

func TestHostCueLifecycleConcurrencyAndPrivacy(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Desktop.Cue.DurationMS = 2000
	actPlugin := &testCueURLPlugin{}

	n, err := Open(ctx, Options{
		Dir:      t.TempDir(),
		Settings: config.Static(cfg),
		Plugins:  []engine.PluginInstance{{Plugin: actPlugin}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.Close(ctx) }()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}

	// Subscribe to SSE events to verify cue.updated / cue.cleared and privacy.
	evCh, unsub := n.Subscribe()
	defer unsub()

	// Empty initially.
	st, err := n.Cue(ctx)
	if err != nil || st.Slot != nil {
		t.Fatalf("expected empty cue initially, got %+v (err=%v)", st, err)
	}

	// Submit a text containing a URL -> triggers test.hostcue/open.
	sub, err := n.Submit(ctx, api.SubmitInput{
		RequestID: "cue-seed-1",
		Snapshot:  clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("visit https://secret-cue.example.com/private?tok=1")}}},
	})
	if err != nil || sub.HistoryID == "" {
		t.Fatalf("Submit failed: %+v, err=%v", sub, err)
	}

	// Wait for cue.updated event and verify no URL/content leaks in it.
	var updatedID string
	deadline := time.After(3 * time.Second)
	for updatedID == "" {
		select {
		case ev := <-evCh:
			if strings.Contains(ev.Info, "secret-cue") || strings.Contains(ev.Peer, "secret-cue") {
				t.Fatalf("URL leaked into SSE event: %+v", ev)
			}
			if ev.Kind == "cue.updated" {
				updatedID = ev.Info
			}
		case <-deadline:
			t.Fatal("timed out waiting for cue.updated")
		}
	}

	st, err = n.Cue(ctx)
	if err != nil || st.Slot == nil || st.Slot.CueID != updatedID || len(st.Slot.Actions) != 1 || st.Slot.Actions[0].Key != "test.hostcue/open" {
		t.Fatalf("unexpected active Cue: %+v, err=%v", st, err)
	}

	// Stale cue_id trigger must be rejected without consuming the active slot.
	staleRes, err := n.TriggerCue(ctx, api.CueTriggerRequest{CueID: "stale-id", RequestID: "req-stale"})
	if err != nil || staleRes.Triggered {
		t.Fatalf("stale cue_id must not trigger: %+v, err=%v", staleRes, err)
	}
	if st2, _ := n.Cue(ctx); st2.Slot == nil || st2.Slot.CueID != updatedID {
		t.Fatalf("active slot was lost after stale trigger: %+v", st2)
	}

	// KeepAlive extends expiry within cap.
	origExp := st.Slot.ExpiresAtMs
	time.Sleep(15 * time.Millisecond)
	ka, err := n.KeepAliveCue(ctx, updatedID)
	if err != nil || ka.Slot == nil || ka.Slot.ExpiresAtMs < origExp {
		t.Fatalf("KeepAliveCue failed: %+v, err=%v", ka, err)
	}

	// Concurrent triggers must execute RunAction at most once.
	const workers = 6
	var wg sync.WaitGroup
	var triggeredCount atomic.Int32
	var gotURL string
	var urlMu sync.Mutex
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			res, err := n.TriggerCue(ctx, api.CueTriggerRequest{RequestID: randomID()})
			if err != nil {
				t.Errorf("concurrent TriggerCue error: %v", err)
				return
			}
			if res.Triggered {
				triggeredCount.Add(1)
				if res.Result != nil && res.Result.Effect != nil {
					urlMu.Lock()
					gotURL = res.Result.Effect.Value
					urlMu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if triggeredCount.Load() != 1 || actPlugin.runs.Load() != 1 {
		t.Fatalf("expected exactly 1 trigger & 1 run, got triggered=%d runs=%d", triggeredCount.Load(), actPlugin.runs.Load())
	}
	if gotURL != "https://secret-cue.example.com/private?tok=1" {
		t.Fatalf("unexpected open_url effect: %q", gotURL)
	}

	// Slot is now cleared.
	if st3, _ := n.Cue(ctx); st3.Slot != nil {
		t.Fatalf("expected slot cleared after trigger, got %+v", st3.Slot)
	}
}

func TestHostCueDisabledSuppressesSlot(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	off := false
	cfg.Desktop.Cue.Enabled = &off

	n, err := Open(ctx, Options{
		Dir:      t.TempDir(),
		Settings: config.Static(cfg),
		Plugins:  []engine.PluginInstance{{Plugin: &testCueURLPlugin{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.Close(ctx) }()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := n.Submit(ctx, api.SubmitInput{
		RequestID: "cue-off-1",
		Snapshot:  clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("https://example.com")}}},
	}); err != nil {
		t.Fatal(err)
	}
	if st, err := n.Cue(ctx); err != nil || st.Slot != nil {
		t.Fatalf("expected no cue slot when disabled, got %+v (err=%v)", st, err)
	}
}
