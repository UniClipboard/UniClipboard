package engine_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/plugin"
)

func cueTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

type testCueActor struct {
	spec  plugin.Spec
	calls atomic.Int32
	run   func(context.Context, plugin.ActionContext) error
}

func (a *testCueActor) Spec() plugin.Spec                                      { return a.spec }
func (a *testCueActor) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (a *testCueActor) Start(context.Context) error                            { return nil }
func (a *testCueActor) Close(context.Context) error                            { return nil }
func (a *testCueActor) Run(ctx context.Context, ac plugin.ActionContext) error {
	a.calls.Add(1)
	if a.run != nil {
		return a.run(ctx, ac)
	}
	return nil
}

func TestCueActionSpecValidation(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		action plugin.ActionSpec
	}{
		{
			name: "cue placement without cue block",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
			},
		},
		{
			name: "cue block without cue placement",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementHistoryItemMenu}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"remote_device"}, Match: &plugin.ActionCueMatch{Regex: `PROJ-\d+`}},
			},
		},
		{
			name: "cue empty origins",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Match: &plugin.ActionCueMatch{Regex: `PROJ-\d+`}},
			},
		},
		{
			name: "cue action origin forbidden",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"action"}, Match: &plugin.ActionCueMatch{Regex: `PROJ-\d+`}},
			},
		},
		{
			name: "text-only cue without narrowing match predicate",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"remote_device"}},
			},
		},
		{
			name: "invalid regex in cue match",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"remote_device"}, Match: &plugin.ActionCueMatch{Regex: `[unclosed`}},
			},
		},
		{
			name: "overlong regex in cue match",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"remote_device"}, Match: &plugin.ActionCueMatch{Regex: strings.Repeat("a", plugin.MaxCueRegexBytes+1)}},
			},
		},
		{
			name: "invalid byte bounds in cue match",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"remote_device"}, Match: &plugin.ActionCueMatch{MinBytes: 100, MaxBytes: 50}},
			},
		},
		{
			name: "priority out of range",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementCue}, PostActions: []string{plugin.ActionPostCopy},
				Cue: &plugin.ActionCueSpec{Origins: []string{"remote_device"}, Priority: 1001, Match: &plugin.ActionCueMatch{Regex: `foo`}},
			},
		},
		{
			name: "invalid effect",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Effect: "open", Placements: []string{plugin.ActionPlacementHistoryItemMenu}, PostActions: []string{plugin.ActionPostNone},
			},
		},
		{
			name: "open_url with copy post action",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Effect: plugin.ActionEffectOpenURL,
				Placements: []string{plugin.ActionPlacementHistoryItemMenu}, PostActions: []string{plugin.ActionPostCopy},
			},
		},
		{
			name: "notify with notify post action",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Accepts: []string{"text"}, Effect: plugin.ActionEffectNotify,
				Placements: []string{plugin.ActionPlacementHistoryItemMenu}, PostActions: []string{plugin.ActionPostNotify},
			},
		},
		{
			name: "invalid icon",
			action: plugin.ActionSpec{
				ID: "a", Title: "A", Icon: "not-a-glyph", Accepts: []string{"text"}, Effect: plugin.ActionEffectOpenURL,
				Placements: []string{plugin.ActionPlacementHistoryItemMenu},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &testCueActor{
				spec: plugin.Spec{
					ID:           "example.invalid",
					Version:      "1.0.0",
					APIVersion:   1,
					Capabilities: []string{plugin.CapAction},
					Actions:      []plugin.ActionSpec{tc.action},
				},
			}
			_, err := engine.New(ctx, engine.Options{
				DataDir: cueTestDir(t),
				Plugins: []engineapi.PluginInstance{{Plugin: a}},
			})
			if err == nil {
				t.Fatalf("expected invalid_config error for %s", tc.name)
			}
		})
	}
}

func TestCueActionOpenURLAndNotifyEffects(t *testing.T) {
	ctx := context.Background()
	actor := &testCueActor{
		spec: plugin.Spec{
			ID:           "example.effects",
			Version:      "1.0.0",
			APIVersion:   1,
			Capabilities: []string{plugin.CapAction},
			Actions: []plugin.ActionSpec{
				{
					ID:         "open",
					Title:      "Open Issue",
					Icon:       "link",
					Accepts:    []string{"text"},
					Effect:     plugin.ActionEffectOpenURL,
					Placements: []string{plugin.ActionPlacementHistoryItemMenu},
				},
				{
					ID:         "save",
					Title:      "Save to Flomo",
					Icon:       "send",
					Accepts:    []string{"text"},
					Effect:     plugin.ActionEffectNotify,
					Placements: []string{plugin.ActionPlacementHistoryItemMenu},
				},
			},
		},
		run: func(_ context.Context, ac plugin.ActionContext) error {
			txt := ac.Item().Text
			switch ac.Action() {
			case "open":
				switch txt {
				case "ok-https":
					return ac.OpenURL("https://linear.app/team/issue/PROJ-123")
				case "ok-mailto":
					return ac.OpenURL("mailto:hello@example.com")
				case "bad-app-scheme":
					return ac.OpenURL("vscode://file/tmp/a.go")
				case "bad-js":
					return ac.OpenURL("javascript:alert(1)")
				case "double":
					if err := ac.OpenURL("https://example.com/1"); err != nil {
						return err
					}
					return ac.OpenURL("https://example.com/2")
				default:
					return ac.SetText("wrong method")
				}
			case "save":
				switch txt {
				case "ok-notice":
					return ac.SetNotice("Saved to Flomo")
				case "bad-multiline":
					return ac.SetNotice("line1\nline2")
				case "bad-long":
					return ac.SetNotice(strings.Repeat("x", plugin.MaxActionNoticeBytes+1))
				default:
					return ac.OpenURL("https://example.com")
				}
			}
			return nil
		},
	}

	eng, err := engine.New(ctx, engine.Options{
		DataDir: cueTestDir(t),
		Plugins: []engineapi.PluginInstance{{Plugin: actor}},
	})
	if err != nil {
		t.Fatalf("engine.New failed: %v", err)
	}
	defer func() { _ = eng.Close(ctx) }()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("engine.Start failed: %v", err)
	}

	commit := func(text, reqID string) engineapi.HistoryID {
		t.Helper()
		h, err := eng.ImportContent(ctx, engineapi.ContentInput{
			Representations: []engineapi.RepresentationInput{{MIME: engine.MimeText, Reader: strings.NewReader(text), Size: int64(len(text))}},
		})
		if err != nil {
			t.Fatalf("ImportContent failed: %v", err)
		}
		defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
		sub, err := eng.CommitContent(ctx, engineapi.CommitRequest{RequestID: engineapi.RequestID(reqID), LeaseID: h.LeaseID})
		if err != nil {
			t.Fatalf("CommitContent failed: %v", err)
		}
		return sub.HistoryID
	}

	// open_url: https & mailto succeed without creating new history items.
	hidHTTPS := commit("ok-https", "req-https")
	res, err := eng.RunAction(ctx, engineapi.RunActionRequest{RequestID: "act-https", Key: "example.effects/open", HistoryID: hidHTTPS})
	if err != nil {
		t.Fatalf("open_url https failed: %v", err)
	}
	if res.HistoryID != "" || res.Effect == nil || res.Effect.Kind != plugin.ActionEffectOpenURL || res.Effect.URL != "https://linear.app/team/issue/PROJ-123" {
		t.Fatalf("unexpected open_url result: %+v", res)
	}

	hidMail := commit("ok-mailto", "req-mail")
	res, err = eng.RunAction(ctx, engineapi.RunActionRequest{RequestID: "act-mail", Key: "example.effects/open", HistoryID: hidMail})
	if err != nil || res.Effect == nil || res.Effect.URL != "mailto:hello@example.com" {
		t.Fatalf("open_url mailto failed: res=%+v err=%v", res, err)
	}

	// open_url rejects app schemes, javascript:, double call, and wrong method.
	for i, text := range []string{"bad-app-scheme", "bad-js", "double", "wrong"} {
		hid := commit(text, "req-bad-open-"+string(rune('a'+i)))
		if _, err := eng.RunAction(ctx, engineapi.RunActionRequest{
			RequestID: engineapi.RequestID("act-bad-open-" + string(rune('a'+i))),
			Key:       "example.effects/open",
			HistoryID: hid,
		}); err == nil {
			t.Fatalf("expected open_url failure for %q", text)
		}
	}

	// notify succeeds without creating history.
	hidNotice := commit("ok-notice", "req-notice")
	beforePage, err := eng.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 50})
	if err != nil {
		t.Fatalf("ListHistory failed: %v", err)
	}
	res, err = eng.RunAction(ctx, engineapi.RunActionRequest{RequestID: "act-notice", Key: "example.effects/save", HistoryID: hidNotice})
	if err != nil {
		t.Fatalf("notify action failed: %v", err)
	}
	if res.HistoryID != "" || res.Effect == nil || res.Effect.Kind != plugin.ActionEffectNotify || res.Effect.Notice != "Saved to Flomo" {
		t.Fatalf("unexpected notify result: %+v", res)
	}
	afterPage, err := eng.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 50})
	if err != nil {
		t.Fatalf("ListHistory failed: %v", err)
	}
	if len(afterPage.Items) != len(beforePage.Items) {
		t.Fatalf("notify action should not create history item: before=%d after=%d", len(beforePage.Items), len(afterPage.Items))
	}

	// notify rejects multiline, overlong, and wrong method.
	for i, text := range []string{"bad-multiline", "bad-long", "wrong"} {
		hid := commit(text, "req-bad-notice-"+string(rune('a'+i)))
		if _, err := eng.RunAction(ctx, engineapi.RunActionRequest{
			RequestID: engineapi.RequestID("act-bad-notice-" + string(rune('a'+i))),
			Key:       "example.effects/save",
			HistoryID: hid,
		}); err == nil {
			t.Fatalf("expected notify failure for %q", text)
		}
	}
}

func TestCueZeroWakeDeclarativeMatchAndLua(t *testing.T) {
	ctx := context.Background()

	// Lua plugin with zero processor: regex-matched open_url + byte-bounded notify.
	luaSource := `
return {
  id = "example.jira",
  version = "1.0.0",
  api_version = 1,
  capabilities = { "action" },
  actions = {
    {
      id = "open_issue",
      title = "Open in Linear",
      icon = "link",
      accepts = { "text" },
      effect = "open_url",
      placements = { "cue", "history.item_menu" },
      cue = {
        origins = { "remote_device", "local_system", "explicit" },
        priority = 120,
        match = {
          regex = "PROJ-[0-9]+",
          max_bytes = 256,
        },
      },
    },
    {
      id = "save_note",
      title = "Save Snippet",
      icon = "send",
      accepts = { "text" },
      effect = "notify",
      placements = { "cue", "history.item_menu" },
      cue = {
        origins = { "remote_device" },
        priority = 40,
        match = {
          min_bytes = 10,
          max_bytes = 256,
        },
      },
    },
  },
  run_action = function(ctx)
    if ctx.action == "open_issue" then
      local key = string.match(ctx.item.text, "PROJ%-[0-9]+")
      ctx:open_url("https://linear.app/issue/" .. key)
      return
    end
    if ctx.action == "save_note" then
      ctx:set_notice("Saved snippet (" .. tostring(#ctx.item.text) .. "B)")
      return
    end
  end,
}
`

	// Go plugin requiring MIME match for image Cue (no text regex needed).
	imgActor := &testCueActor{
		spec: plugin.Spec{
			ID:           "example.img",
			Version:      "1.0.0",
			APIVersion:   1,
			Capabilities: []string{plugin.CapAction},
			Actions: []plugin.ActionSpec{{
				ID:         "upload",
				Title:      "Upload PNG",
				Icon:       "image",
				Accepts:    []string{"image"},
				Effect:     plugin.ActionEffectNotify,
				Placements: []string{plugin.ActionPlacementCue},
				Cue: &plugin.ActionCueSpec{
					Origins:  []string{"remote_device"},
					Priority: 80,
					Match:    &plugin.ActionCueMatch{MIME: []string{"image/png"}},
				},
			}},
		},
		run: func(_ context.Context, ac plugin.ActionContext) error {
			return ac.SetNotice("Uploaded")
		},
	}

	classifier, err := builtinclassify.New(nil, nil)
	if err != nil {
		t.Fatalf("builtinclassify.New: %v", err)
	}

	var matches []engineapi.CueMatch
	eng, err := engine.New(ctx, engine.Options{
		DataDir: cueTestDir(t),
		Plugins: []engineapi.PluginInstance{
			{Plugin: classifier, Builtin: true},
			{Plugin: imgActor},
		},
		LuaPlugins: []engineapi.LuaPluginSpec{{
			ID:           "example.jira",
			Version:      "1.0.0",
			APIVersion:   1,
			Capabilities: []string{plugin.CapAction},
			Source:       luaSource,
		}},
		OnCueMatch: func(m engineapi.CueMatch) {
			matches = append(matches, m)
		},
	})
	if err != nil {
		t.Fatalf("engine.New failed: %v", err)
	}
	defer func() { _ = eng.Close(ctx) }()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("engine.Start failed: %v", err)
	}

	// Zero-wake in-memory match: non-matching text returns no actions and never wakes plugin.
	if got := eng.MatchCueActions(engineapi.CueMatchInput{
		OriginKind: "remote_device",
		ItemType:   "text",
		Text:       "short",
		SizeBytes:  5,
	}); len(got) != 0 {
		t.Fatalf("expected no match for short non-issue text, got %+v", got)
	}

	// Regex + byte-bound match returns open_issue (priority 120) ahead of save_note (priority 40).
	got := eng.MatchCueActions(engineapi.CueMatchInput{
		OriginKind: "remote_device",
		ItemType:   "text",
		Text:       "Please review PROJ-42 today",
		SizeBytes:  27,
	})
	if len(got) != 2 || got[0].Key != "example.jira/open_issue" || got[0].Priority != 120 || got[1].Key != "example.jira/save_note" {
		t.Fatalf("unexpected regex/byte match ordering: %+v", got)
	}

	// Exceeding max_bytes suppresses both text Cue actions.
	if got := eng.MatchCueActions(engineapi.CueMatchInput{
		OriginKind: "remote_device",
		ItemType:   "text",
		Text:       "PROJ-42 " + strings.Repeat("x", 300),
		SizeBytes:  308,
	}); len(got) != 0 {
		t.Fatalf("expected max_bytes to filter out actions, got %+v", got)
	}

	// MIME match for image/png succeeds; image/jpeg does not.
	if got := eng.MatchCueActions(engineapi.CueMatchInput{
		OriginKind: "remote_device",
		ItemType:   "image",
		Formats:    []string{"image/png"},
		SizeBytes:  1024,
	}); len(got) != 1 || got[0].Key != "example.img/upload" {
		t.Fatalf("expected image/png MIME match, got %+v", got)
	}
	if got := eng.MatchCueActions(engineapi.CueMatchInput{
		OriginKind: "remote_device",
		ItemType:   "image",
		Formats:    []string{"image/jpeg"},
		SizeBytes:  1024,
	}); len(got) != 0 {
		t.Fatalf("expected image/jpeg not to match image/png, got %+v", got)
	}
	if imgActor.calls.Load() != 0 {
		t.Fatalf("zero-wake violated: imgActor invoked %d times during matching", imgActor.calls.Load())
	}

	// End-to-end Lua execution of open_url and notify (without any processor).
	h, err := eng.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME:   engine.MimeText,
			Reader: strings.NewReader("Check PROJ-99 please"),
			Size:   20,
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent failed: %v", err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
	sub, err := eng.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "req-lua-cue",
		LeaseID:   h.LeaseID,
	})
	if err != nil {
		t.Fatalf("CommitContent failed: %v", err)
	}
	if len(matches) != 1 || matches[0].HistoryID != sub.HistoryID || matches[0].OriginKind != "explicit" || len(matches[0].Actions) != 1 || matches[0].Actions[0].Key != "example.jira/open_issue" {
		t.Fatalf("unexpected OnCueMatch payload: %+v", matches)
	}

	openRes, err := eng.RunAction(ctx, engineapi.RunActionRequest{
		RequestID: "act-lua-open",
		Key:       "example.jira/open_issue",
		HistoryID: sub.HistoryID,
	})
	if err != nil || openRes.Effect == nil || openRes.Effect.Kind != plugin.ActionEffectOpenURL || openRes.Effect.URL != "https://linear.app/issue/PROJ-99" {
		t.Fatalf("Lua open_url failed: res=%+v err=%v", openRes, err)
	}

	notifyRes, err := eng.RunAction(ctx, engineapi.RunActionRequest{
		RequestID: "act-lua-notify",
		Key:       "example.jira/save_note",
		HistoryID: sub.HistoryID,
	})
	if err != nil || notifyRes.Effect == nil || notifyRes.Effect.Kind != plugin.ActionEffectNotify || notifyRes.Effect.Notice != "Saved snippet (20B)" {
		t.Fatalf("Lua notify failed: res=%+v err=%v", notifyRes, err)
	}
}
