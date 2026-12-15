package engine

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/plugin"
)

type fixtureAction struct {
	id, title, kind string
	run             func(context.Context, plugin.ActionContext) error
}

type fixtureActor struct {
	fakePlugin
	actions []fixtureAction
}

func (a fixtureActor) Run(ctx context.Context, c plugin.ActionContext) error {
	for _, action := range a.actions {
		if action.id == c.Action() {
			return action.run(ctx, c)
		}
	}
	return plugin.ErrInvalidArgument
}

func actionFixture(id string, actions ...fixtureAction) api.PluginInstance {
	spec := plugin.Spec{ID: id, Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapAction}}
	for _, a := range actions {
		spec.Actions = append(spec.Actions, plugin.ActionSpec{
			ID: a.id, Title: a.title, Accepts: []string{a.kind}, Placements: []string{plugin.ActionPlacementHistoryItemMenu}, PostActions: []string{plugin.ActionPostNone},
		})
	}
	return api.PluginInstance{Plugin: fixtureActor{fakePlugin: fakePlugin{spec: spec, closed: new([]string)}, actions: actions}}
}

func withActions(id string, actions ...fixtureAction) func(*Options) {
	return func(o *Options) { o.Plugins = append(o.Plugins, actionFixture(id, actions...)) }
}

func upperAction(calls *atomic.Int32) fixtureAction {
	return fixtureAction{id: "upper", title: "Upper case", kind: "text",
		run: func(_ context.Context, c plugin.ActionContext) error {
			if calls != nil {
				calls.Add(1)
			}
			return c.SetText(strings.ToUpper(c.Item().Text))
		}}
}

func historyTotal(t *testing.T, e *Engine) int {
	t.Helper()
	p, err := e.ListHistory(bg, api.ListHistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return len(p.Items)
}

func historyText(t *testing.T, e *Engine, id api.HistoryID) string {
	t.Helper()
	h, err := e.RetainHistoryContent(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.ReleaseContent(bg, h.LeaseID) }()
	return readAll(t, e, h.LeaseID, h.Content.Parts[0].ID)
}

func TestActionCommitsANewItemAndLeavesTheSource(t *testing.T) {
	n := newContentNode(t, withActions("example.text", upperAction(nil)))
	start(t, n)
	src := commitText(t, n.e, "src", "hello")
	r, err := n.e.RunAction(bg, api.RunActionRequest{RequestID: "run", Key: "example.text/upper", HistoryID: src.HistoryID})
	if err != nil {
		t.Fatal(err)
	}
	if r.Phase != api.SubmissionCommitted || r.HistoryID == "" || r.HistoryID == src.HistoryID {
		t.Fatalf("%+v", r)
	}
	it, err := n.e.GetItem(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if it.Origin.Kind != api.OriginKindAction || it.Origin.PluginID != "example.text" || it.Kind != api.HistoryText {
		t.Fatalf("%+v", it.Origin)
	}
	if historyText(t, n.e, r.HistoryID) != "HELLO" || historyText(t, n.e, src.HistoryID) != "hello" {
		t.Fatal("wrong result, or the source was changed")
	}
}

func TestActionResultIsAnnotatedAndAlwaysPersisted(t *testing.T) {
	n := newContentNode(t, composeOptions(
		withActions("example.text", upperAction(nil)),
		withTestProcessors(newPipelineProcessor("example.tag", []string{plugin.EventCaptured}, func(_ context.Context, c plugin.ProcessContext) error {
			if c.Item().Origin.Kind != "action" {
				return nil
			}
			if err := c.AddTag("seen"); err != nil {
				return err
			}
			return c.SetPersist(false)
		})),
	))
	start(t, n)
	src := commitText(t, n.e, "src", "mail me@example.com")
	r, err := n.e.RunAction(bg, api.RunActionRequest{RequestID: "run", Key: "example.text/upper", HistoryID: src.HistoryID})
	if err != nil || r.HistoryID == "" {
		t.Fatalf("%+v %v", r, err)
	}
	it, _ := n.e.GetItem(bg, r.HistoryID)
	if len(it.Tags) != 1 || it.Tags[0] != "seen" {
		t.Fatalf("the new item was not annotated: %v", it.Tags)
	}
}

func TestActionRetriesNeverRunTwice(t *testing.T) {
	var calls atomic.Int32
	n := newContentNode(t, withActions("example.text", upperAction(&calls)))
	start(t, n)
	src := commitText(t, n.e, "src", "hello")
	req := api.RunActionRequest{RequestID: "once", Key: "example.text/upper", HistoryID: src.HistoryID}
	a, err := n.e.RunAction(bg, req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := n.e.RunAction(bg, req)
	if err != nil || b.HistoryID != a.HistoryID || calls.Load() != 1 {
		t.Fatalf("retry ran again: %+v %v calls=%d", b, err, calls.Load())
	}
	if got, err := n.e.GetSubmission(bg, "once"); err != nil || got.HistoryID != a.HistoryID {
		t.Fatal(got, err)
	}
	req.HistoryID = "other"
	if _, err := n.e.RunAction(bg, req); code(err) != api.CodeConflict {
		t.Fatalf("RequestID reused for another source: %v", err)
	}
	if historyTotal(t, n.e) != 2 {
		t.Fatal("a retry stored another item")
	}
}

func TestActionFailuresLeaveNothingBehind(t *testing.T) {
	old := submission.ActionTimeout
	submission.ActionTimeout = 50 * time.Millisecond
	t.Cleanup(func() { submission.ActionTimeout = old })
	mk := func(id string, f func(context.Context, plugin.ActionContext) error) fixtureAction {
		return fixtureAction{id: id, title: id, kind: "text", run: f}
	}
	n := newContentNode(t, withActions("example.bad",
		mk("error", func(context.Context, plugin.ActionContext) error { return errors.New("private body") }),
		mk("panic", func(context.Context, plugin.ActionContext) error { panic("private body") }),
		mk("none", func(context.Context, plugin.ActionContext) error { return nil }),
		mk("twice", func(_ context.Context, c plugin.ActionContext) error {
			_ = c.SetText("a")
			return c.SetText("b")
		}),
		mk("empty", func(_ context.Context, c plugin.ActionContext) error { return c.SetText("") }),
		mk("badutf8", func(_ context.Context, c plugin.ActionContext) error { return c.SetText("\xff") }),
		mk("slow", func(ctx context.Context, c plugin.ActionContext) error { <-ctx.Done(); return c.SetText("late") }),
		mk("ignored", func(_ context.Context, c plugin.ActionContext) error { _ = c.SetText(""); return nil }),
	))
	start(t, n)
	src := commitText(t, n.e, "src", "hello")
	want := map[string]api.Code{"error": api.CodeInternal, "panic": api.CodeInternal, "none": api.CodeInvalidArgument, "twice": api.CodeInvalidArgument,
		"empty": api.CodeInvalidArgument, "badutf8": api.CodeInvalidArgument, "slow": api.CodeTimeout, "ignored": api.CodeInvalidArgument}
	for id, c := range want {
		r, err := n.e.RunAction(bg, api.RunActionRequest{RequestID: api.RequestID("f-" + id), Key: "example.bad/" + id, HistoryID: src.HistoryID})
		if code(err) != c || r.Phase != api.SubmissionFailed {
			t.Errorf("%s: %v %+v", id, err, r)
		}
		if err != nil && strings.Contains(err.Error(), "private") {
			t.Errorf("%s leaked its message", id)
		}
	}
	if historyTotal(t, n.e) != 1 || stored(n.e) != 0 {
		t.Fatalf("failed runs left items or content: %d %d", historyTotal(t, n.e), stored(n.e))
	}
}

func TestActionRejectsBadTargets(t *testing.T) {
	n := newContentNode(t, withActions("example.text", upperAction(nil),
		fixtureAction{id: "files", title: "Files only", kind: "files", run: func(context.Context, plugin.ActionContext) error { return nil }},
	))
	start(t, n)
	src := commitText(t, n.e, "src", "hello")
	for name, tc := range map[string]struct {
		req  api.RunActionRequest
		want api.Code
	}{
		"no action":   {api.RunActionRequest{RequestID: "a", Key: "example.text/nope", HistoryID: src.HistoryID}, api.CodeNotFound},
		"no item":     {api.RunActionRequest{RequestID: "b", Key: "example.text/upper", HistoryID: "missing"}, api.CodeNotFound},
		"wrong kind":  {api.RunActionRequest{RequestID: "c", Key: "example.text/files", HistoryID: src.HistoryID}, api.CodeUnsupported},
		"no id":       {api.RunActionRequest{RequestID: "d", Key: "example.text/upper"}, api.CodeInvalidArgument},
		"no request":  {api.RunActionRequest{Key: "example.text/upper", HistoryID: src.HistoryID}, api.CodeInvalidArgument},
		"internal id": {api.RunActionRequest{RequestID: "obs:x", Key: "example.text/upper", HistoryID: src.HistoryID}, api.CodeInvalidArgument},
	} {
		if _, err := n.e.RunAction(bg, tc.req); code(err) != tc.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	list, err := n.e.ListActions(bg)
	if err != nil || len(list) != 2 || list[0].Key != "example.text/files" || list[1].Title != "Upper case" {
		t.Fatalf("%+v %v", list, err)
	}
}

// Stop cancels an action that is running; it leaves no item behind.
func TestStopCancelsARunningActionAndLeavesNothing(t *testing.T) {
	started := make(chan struct{})
	n := newContentNode(t, withActions("example.slow", fixtureAction{id: "hang", title: "hang", kind: "text",
		run: func(ctx context.Context, c plugin.ActionContext) error {
			close(started)
			<-ctx.Done()
			return c.SetText("late")
		}}))
	start(t, n)
	src := commitText(t, n.e, "src", "hello")
	done := make(chan error, 1)
	go func() {
		_, err := n.e.RunAction(bg, api.RunActionRequest{RequestID: "hang", Key: "example.slow/hang", HistoryID: src.HistoryID})
		done <- err
	}()
	<-started
	if err := n.e.Stop(bg); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the cancelled action reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not cancel the running action")
	}
	if stored(n.e) != 0 {
		t.Fatal("a cancelled action leaked content")
	}
}
