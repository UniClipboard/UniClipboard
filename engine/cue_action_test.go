package engine_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinopen"
	"github.com/uniclipboard/unic/plugin"
)

type cueTestActor struct {
	spec plugin.Spec
	run  func(context.Context, plugin.ActionContext) error
}

func (a *cueTestActor) Spec() plugin.Spec                                      { return a.spec }
func (a *cueTestActor) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (a *cueTestActor) Start(context.Context) error                            { return nil }
func (a *cueTestActor) Close(context.Context) error                            { return nil }
func (a *cueTestActor) Run(ctx context.Context, ac plugin.ActionContext) error { return a.run(ctx, ac) }

type dropPersistProcessor struct{}

func (*dropPersistProcessor) Spec() plugin.Spec {
	return plugin.Spec{ID: "test.droppersist", Version: "1.0.0", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}
}
func (*dropPersistProcessor) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (*dropPersistProcessor) Start(context.Context) error                            { return nil }
func (*dropPersistProcessor) Close(context.Context) error                            { return nil }
func (*dropPersistProcessor) Process(_ context.Context, c plugin.ProcessContext) error {
	return c.SetPersist(false)
}

func TestActionCueAndOpenURLStaticValidation(t *testing.T) {
	ctx := context.Background()
	makeActor := func(as plugin.ActionSpec) engine.PluginInstance {
		return engine.PluginInstance{
			Plugin: &cueTestActor{
				spec: plugin.Spec{
					ID:           "test.cueval",
					Version:      "1.0.0",
					APIVersion:   1,
					Capabilities: []string{plugin.CapAction},
					Actions:      []plugin.ActionSpec{as},
				},
				run: func(context.Context, plugin.ActionContext) error { return nil },
			},
		}
	}

	invalidCases := map[string]plugin.ActionSpec{
		"cue placement without cue block": {
			ID: "a", Title: "A", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostNone},
		},
		"cue block without cue placement": {
			ID: "a", Title: "A", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostNone},
			Cue:         &plugin.ActionCueSpec{Origins: []string{"remote_device"}},
		},
		"cue origins empty": {
			ID: "a", Title: "A", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostNone},
			Cue:         &plugin.ActionCueSpec{},
		},
		"cue origin action rejected": {
			ID: "a", Title: "A", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostNone},
			Cue:         &plugin.ActionCueSpec{Origins: []string{"action"}},
		},
		"cue priority out of range": {
			ID: "a", Title: "A", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostNone},
			Cue:         &plugin.ActionCueSpec{Origins: []string{"explicit"}, Priority: 1001},
		},
		"invalid icon name": {
			ID: "a", Title: "A", Icon: "not-a-real-icon", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostNone},
		},
		"invalid effect": {
			ID: "a", Title: "A", Accepts: []string{"text"}, Effect: "exec_shell",
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostNone},
		},
		"open rejects copy post action": {
			ID: "a", Title: "A", Accepts: []string{"text"}, Effect: plugin.ActionEffectOpen,
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostCopy},
		},
		"open rejects present post action": {
			ID: "a", Title: "A", Accepts: []string{"text"}, Effect: plugin.ActionEffectOpen,
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostPresent},
		},
		"open rejects select post action": {
			ID: "a", Title: "A", Accepts: []string{"text"}, Effect: plugin.ActionEffectOpen,
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostSelect},
		},
	}

	for name, as := range invalidCases {
		t.Run(name, func(t *testing.T) {
			_, err := engine.New(ctx, engine.Options{
				DataDir: t.TempDir(),
				Plugins: []engine.PluginInstance{makeActor(as)},
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", name)
			}
		})
	}

	// Reserved builtin.open cannot be registered without Builtin=true.
	_, err := engine.New(ctx, engine.Options{
		DataDir: t.TempDir(),
		Plugins: []engine.PluginInstance{{Plugin: builtinopen.New()}},
	})
	if err == nil {
		t.Fatal("expected error registering builtin.open without Builtin=true")
	}

	// open with omitted post_actions defaults to ["none"].
	e, err := engine.New(ctx, engine.Options{
		DataDir: t.TempDir(),
		Plugins: []engine.PluginInstance{makeActor(plugin.ActionSpec{
			ID: "open", Title: "Open", Icon: "link", Accepts: []string{"text"},
			Effect:     plugin.ActionEffectOpen,
			Placements: []string{plugin.ActionPlacementHistoryItemMenu},
		})},
	})
	if err != nil {
		t.Fatalf("valid open with omitted post_actions failed: %v", err)
	}
	defer func() { _ = e.Close(ctx) }()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := e.ListActions(ctx)
	if err != nil || len(list) != 1 || list[0].Effect != plugin.ActionEffectOpen || !slices.Equal(list[0].PostActions, []string{plugin.ActionPostNone}) {
		t.Fatalf("unexpected ListActions: %+v, err=%v", list, err)
	}
}

func TestBuiltinOpenAndOpenEffectEdgeCases(t *testing.T) {
	ctx := context.Background()
	var customMode atomic.Int32 // 0=valid, 1=javascript, 2=double call, 3=wrong method SetText, 4=no call
	custom := &cueTestActor{
		spec: plugin.Spec{
			ID:           "test.urlchecks",
			Version:      "1.0.0",
			APIVersion:   1,
			Capabilities: []string{plugin.CapAction},
			Actions: []plugin.ActionSpec{{
				ID:         "go",
				Title:      "Go",
				Accepts:    []string{"text"},
				Effect:     plugin.ActionEffectOpen,
				Placements: []string{plugin.ActionPlacementHistoryItemMenu},
			}},
		},
		run: func(_ context.Context, ac plugin.ActionContext) error {
			switch customMode.Load() {
			case 0:
				return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "https://example.com/ok"})
			case 1:
				return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "javascript:alert(1)"})
			case 2:
				if err := ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "https://example.com/one"}); err != nil {
					return err
				}
				return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "https://example.com/two"})
			case 3:
				return ac.SetText("wrong")
			default:
				return nil
			}
		},
	}

	e, err := engine.New(ctx, engine.Options{
		DataDir: t.TempDir(),
		Plugins: []engine.PluginInstance{
			{Plugin: builtinopen.New(), Builtin: true},
			{Plugin: custom},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(ctx) }()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}

	// Commit one text item containing a URL.
	h, err := e.ImportContent(ctx, engine.ContentInput{
		Representations: []engine.RepresentationInput{{
			MIME:   engine.MimeText,
			Reader: strings.NewReader("Check https://uniclipboard.app/docs!"),
			Size:   int64(len("Check https://uniclipboard.app/docs!")),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := e.CommitContent(ctx, engine.CommitRequest{RequestID: "seed-1", LeaseID: h.LeaseID})
	if err != nil {
		t.Fatal(err)
	}

	// Run builtin.open/url -> returns Effect without creating a new history item.
	res, err := e.RunAction(ctx, engine.RunActionRequest{
		RequestID: "open-1",
		Key:       builtinopen.ActionKeyURL,
		HistoryID: sub.HistoryID,
	})
	if err != nil {
		t.Fatalf("builtin.open RunAction failed: %v", err)
	}
	if res.HistoryID != "" || res.ItemID != "" {
		t.Fatalf("open must not create history item, got HistoryID=%q ItemID=%q", res.HistoryID, res.ItemID)
	}
	if res.Effect == nil || res.Effect.Kind != plugin.ActionEffectOpen || res.Effect.Target != plugin.OpenEffectTargetURI || res.Effect.Value != "https://uniclipboard.app/docs" {
		t.Fatalf("unexpected effect: %+v", res.Effect)
	}

	// Verify history still has only 1 item.
	page, err := e.ListHistory(ctx, engine.ListHistoryRequest{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("expected 1 history item, got %d (err=%v)", len(page.Items), err)
	}

	// Verify idempotency returns the same Effect on retry.
	resRetry, err := e.RunAction(ctx, engine.RunActionRequest{
		RequestID: "open-1",
		Key:       builtinopen.ActionKeyURL,
		HistoryID: sub.HistoryID,
	})
	if err != nil || resRetry.Effect == nil || resRetry.Effect.Value != "https://uniclipboard.app/docs" {
		t.Fatalf("idempotent retry mismatch: %+v, err=%v", resRetry, err)
	}

	// Verify invalid open behaviors all fail cleanly.
	for mode, reqID := range map[int32]engine.RequestID{1: "bad-js", 2: "bad-dup", 3: "bad-settext", 4: "bad-nocall"} {
		customMode.Store(mode)
		if _, err := e.RunAction(ctx, engine.RunActionRequest{
			RequestID: reqID,
			Key:       "test.urlchecks/go",
			HistoryID: sub.HistoryID,
		}); err == nil {
			t.Errorf("mode %d: expected error, got nil", mode)
		}
	}
}

func TestCueZeroWakeMatchingOrderingCapAndSecurityDrop(t *testing.T) {
	ctx := context.Background()
	var invoked atomic.Int32
	mkCue := func(pluginID, actionID, title string, prio int, origins, tags []string) engine.PluginInstance {
		return engine.PluginInstance{
			Plugin: &cueTestActor{
				spec: plugin.Spec{
					ID:           pluginID,
					Version:      "1.0.0",
					APIVersion:   1,
					Capabilities: []string{plugin.CapAction},
					Actions: []plugin.ActionSpec{{
						ID:          actionID,
						Title:       title,
						Accepts:     []string{"text"},
						Effect:      plugin.ActionEffectOpen,
						Placements:  []string{plugin.ActionPlacementCue},
						PostActions: []string{plugin.ActionPostNone},
						Cue:         &plugin.ActionCueSpec{Origins: origins, RequiredTags: tags, Priority: prio},
					}},
				},
				run: func(_ context.Context, ac plugin.ActionContext) error {
					invoked.Add(1)
					return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "https://example.com"})
				},
			},
		}
	}

	var mu sync.Mutex
	var matches []engine.CueMatch
	cls, err := builtinclassify.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := engine.New(ctx, engine.Options{
		DataDir: t.TempDir(),
		Plugins: []engine.PluginInstance{
			{Plugin: cls, Builtin: true},
			mkCue("test.low", "a", "Low", 10, []string{"explicit"}, []string{plugin.TagLink}),
			mkCue("test.high", "b", "High", 100, []string{"explicit"}, []string{plugin.TagLink}),
			mkCue("test.mid1", "c", "Mid1", 50, []string{"explicit"}, []string{plugin.TagLink}),
			mkCue("test.mid2", "d", "Mid2", 50, []string{"explicit"}, []string{plugin.TagLink}),
		},
		OnCueMatch: func(m engine.CueMatch) {
			mu.Lock()
			matches = append(matches, m)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(ctx) }()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}

	// Non-matching item (no link tag) -> no CueMatch, zero plugin wakes.
	h1, _ := e.ImportContent(ctx, engine.ContentInput{
		Representations: []engine.RepresentationInput{{MIME: engine.MimeText, Reader: strings.NewReader("plain text"), Size: 10}},
	})
	if _, err := e.CommitContent(ctx, engine.CommitRequest{RequestID: "c1", LeaseID: h1.LeaseID}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(matches) != 0 {
		t.Fatalf("expected 0 matches for plain text, got %+v", matches)
	}
	mu.Unlock()

	// Matching item (with link tag) -> sorted by Priority desc, plugin order asc, capped at 3, still zero plugin wakes!
	h2, _ := e.ImportContent(ctx, engine.ContentInput{
		Representations: []engine.RepresentationInput{{MIME: engine.MimeText, Reader: strings.NewReader("https://example.com"), Size: 19}},
	})
	sub2, err := e.CommitContent(ctx, engine.CommitRequest{RequestID: "c2", LeaseID: h2.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	if invoked.Load() != 0 {
		t.Fatalf("zero-wake violated: plugin invoked %d times on commit", invoked.Load())
	}
	mu.Lock()
	if len(matches) != 1 || matches[0].HistoryID != sub2.HistoryID {
		t.Fatalf("unexpected matches: %+v", matches)
	}
	gotKeys := make([]string, len(matches[0].Actions))
	for i, a := range matches[0].Actions {
		gotKeys[i] = a.Key
	}
	mu.Unlock()
	wantKeys := []string{"test.high/b", "test.mid1/c", "test.mid2/d"}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("cue actions = %v, want %v", gotKeys, wantKeys)
	}

	// Persist=false (e.g. builtin.security block) must never emit CueMatch.
	var droppedMatches int
	e2, err := engine.New(ctx, engine.Options{
		DataDir: t.TempDir(),
		Plugins: []engine.PluginInstance{
			{Plugin: &dropPersistProcessor{}},
			mkCue("test.any", "a", "Any", 10, []string{"explicit"}, nil),
		},
		OnCueMatch: func(engine.CueMatch) { droppedMatches++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e2.Close(ctx) }()
	if err := e2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h3, _ := e2.ImportContent(ctx, engine.ContentInput{
		Representations: []engine.RepresentationInput{{MIME: engine.MimeText, Reader: strings.NewReader("secret https://example.com"), Size: 26}},
	})
	if _, err := e2.CommitContent(ctx, engine.CommitRequest{RequestID: "c3", LeaseID: h3.LeaseID}); err != nil {
		t.Fatal(err)
	}
	if droppedMatches != 0 {
		t.Fatalf("Persist=false item must not trigger Cue, got %d matches", droppedMatches)
	}
}

func TestLuaCueAndOpenURLAction(t *testing.T) {
	ctx := context.Background()
	src := `
return {
  id = "example.luaurl",
  version = "1.0.0",
  api_version = 1,
  capabilities = { "action" },
  actions = {
    {
      id = "open",
      title = "Open Lua Link",
      icon = "globe",
      accepts = { "text" },
      effect = "open",
      placements = { "cue", "history.item_menu" },
      cue = { origins = { "explicit" }, priority = 42 },
    }
  },
  init = function() end,
  start = function() end,
  close = function() end,
  run_action = function(ctx)
    ctx:open("uri", "https://lua.example.com/" .. ctx.item.text)
  end,
}
`
	var gotMatch engine.CueMatch
	e, err := engine.New(ctx, engine.Options{
		DataDir: t.TempDir(),
		LuaPlugins: []engine.LuaPluginSpec{{
			ID: "example.luaurl", Version: "1.0.0", APIVersion: 1,
			Capabilities: []string{plugin.CapAction},
			Source:       src,
		}},
		OnCueMatch: func(m engine.CueMatch) { gotMatch = m },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(ctx) }()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h, _ := e.ImportContent(ctx, engine.ContentInput{
		Representations: []engine.RepresentationInput{{MIME: engine.MimeText, Reader: strings.NewReader("hello"), Size: 5}},
	})
	sub, err := e.CommitContent(ctx, engine.CommitRequest{RequestID: "lua-1", LeaseID: h.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	if gotMatch.HistoryID != sub.HistoryID || len(gotMatch.Actions) != 1 || gotMatch.Actions[0].Icon != "globe" {
		t.Fatalf("unexpected Lua CueMatch: %+v", gotMatch)
	}
	res, err := e.RunAction(ctx, engine.RunActionRequest{
		RequestID: "lua-run-1",
		Key:       "example.luaurl/open",
		HistoryID: sub.HistoryID,
	})
	if err != nil {
		t.Fatalf("Lua open_url failed: %v", err)
	}
	if res.HistoryID != "" || res.Effect == nil || res.Effect.Target != plugin.OpenEffectTargetURI || res.Effect.Value != "https://lua.example.com/hello" {
		t.Fatalf("unexpected Lua open result: %+v", res)
	}
}
