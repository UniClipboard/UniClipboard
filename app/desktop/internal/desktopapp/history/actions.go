package history

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/quickopen"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

// Action keeps one accepted intent, including its request identity and
// cancellation lifetime, separate from subsequent catalogue refreshes.
type Action struct {
	Title, PluginID             string
	Cancel                      context.CancelFunc
	ctx                         context.Context
	parent                      context.Context
	client                      *api.Client
	id, key                     string
	input                       api.ActionInput
	open                        *api.HostOpenEffect
	notify, present, selectItem bool
}

func (s *Session) PrepareAction(actions []api.Action, id, key string) model.Action {
	spec := api.Action{Key: key, Title: key, PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify}}
	for _, candidate := range actions {
		if candidate.Key == key {
			spec = candidate
			break
		}
	}
	work, cancel := context.WithCancel(s.ctx)
	a := &Action{
		Title: spec.Title, PluginID: spec.PluginID, Cancel: cancel, ctx: work, parent: s.ctx, client: s.client, id: id, key: key,
		input:      api.ActionInput{RequestID: "desktop-" + wire.NewID(), Apply: slices.Contains(spec.PostActions, plugin.ActionPostCopy), CancelOnContext: true},
		notify:     slices.Contains(spec.PostActions, plugin.ActionPostNotify),
		present:    slices.Contains(spec.PostActions, plugin.ActionPostPresent),
		selectItem: slices.Contains(spec.PostActions, plugin.ActionPostSelect),
	}
	return model.Action{Title: a.Title, PluginID: a.PluginID, Cancel: a.Cancel, Execute: a.Execute, Finish: a.Finish}
}

func (a *Action) Execute(ctx context.Context, title string, pick func(title, name, mime string) (string, error)) model.ActionOutcome {
	ctx, cancel := context.WithCancel(ctx)
	unlink := context.AfterFunc(a.ctx, cancel)
	defer func() { unlink(); cancel() }()
	result, err := a.client.ExecuteAction(ctx, a.id, a.key, a.input)
	if err != nil {
		return model.ActionOutcome{Kind: model.Failed, Err: err, Notify: a.notify}
	}
	if result.HostOpen != nil {
		a.open = result.HostOpen
		return model.ActionOutcome{Kind: model.Opened}
	}
	if effect := result.Effect; effect != nil {
		switch effect.Kind {
		case plugin.ActionEffectOpenURL:
			a.open = &api.HostOpenEffect{Target: quickopen.TargetURI, Value: effect.URL}
			return model.ActionOutcome{Kind: model.Opened, Notify: a.notify}
		case plugin.ActionEffectNotify:
			return model.ActionOutcome{Kind: model.Notice, Text: effect.Notice}
		case plugin.ActionEffectExportFile:
			return a.export(ctx, effect.Export, title, pick)
		}
	}
	out := model.ActionOutcome{
		Kind: model.Committed, HistoryID: result.Item.ID, Select: a.selectItem, Notify: a.notify, Present: a.present,
		Copied: a.input.Apply && result.Applied, ApplyFailed: a.input.Apply && !result.Applied,
	}
	if out.Present && out.HistoryID != "" {
		readPresentation(ctx, &out, a.client)
	}
	return out
}

func readPresentation(ctx context.Context, o *model.ActionOutcome, client *api.Client) {
	const limit = 64 << 10
	rc, err := client.HistoryContent(ctx, o.HistoryID, 0)
	if err != nil {
		return
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return
	}
	if len(raw) > limit {
		raw = raw[:limit]
		o.Truncated = true
	}
	o.Text = strings.ToValidUTF8(string(raw), "")
	o.URL = model.HTTPURL(o.Text)
}

// Finish runs on the owner. Timed-out requests remain failures, while an
// explicit cancellation only replaces a failed service call.
func (a *Action) Finish(out *model.ActionOutcome, openURL func(string) error, openFile func(string, string) error) {
	if out.Kind == model.Failed && a.ctx.Err() != nil && a.parent.Err() == nil {
		out.Kind, out.Err = model.Cancelled, nil
	}
	a.Cancel()
	if a.open != nil {
		switch {
		case a.open.Target == quickopen.TargetURI && openURL != nil:
			out.Err = openURL(a.open.Value)
		case a.open.Target != quickopen.TargetURI && openFile != nil:
			out.Err = openFile(a.open.Target, a.open.Value)
		default:
			out.Err = errors.New("file opener unavailable")
		}
		a.open = nil
	}
	if out.Err != nil {
		out.Kind = model.Failed
	}
}

func (s *Session) ResolveReveal(ctx context.Context, id string) (path string, unavailable bool) {
	result, err := s.client.ExecuteAction(ctx, id, "host.open/reveal", api.ActionInput{})
	if effect := result.HostOpen; err == nil && effect != nil && effect.Target == quickopen.TargetReveal {
		return effect.Value, false
	}
	switch api.ReasonOf(err) {
	case "unavailable", "not_found", "resource_expired", "source_changed":
		return "", true
	default:
		return "", false
	}
}
