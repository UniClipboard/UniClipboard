package history

import (
	"context"
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/quickopen"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const ActionTimeout = 5*time.Minute + 30*time.Second

// ActionsFor keeps service order and emits each matching action once even
// when a menu combines multiple placements.
func ActionsFor(actions []api.Action, kind string, placements []string) iter.Seq[api.Action] {
	return func(yield func(api.Action) bool) {
		seen := make(map[string]bool)
		for _, action := range actions {
			if seen[action.Key] || !slices.Contains(action.Accepts, kind) {
				continue
			}
			if !slices.ContainsFunc(placements, func(p string) bool { return slices.Contains(action.Placements, p) }) {
				continue
			}
			seen[action.Key] = true
			if !yield(action) {
				return
			}
		}
	}
}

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
	notify, present, selectItem bool
}

func (s *Session) PrepareAction(actions []api.Action, id, key string) Action {
	spec := api.Action{Key: key, Title: key, PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify}}
	for _, candidate := range actions {
		if candidate.Key == key {
			spec = candidate
			break
		}
	}
	work, cancel := context.WithCancel(s.ctx)
	return Action{
		Title: spec.Title, PluginID: spec.PluginID, Cancel: cancel, ctx: work, parent: s.ctx, client: s.client, id: id, key: key,
		input:      api.ActionInput{RequestID: "desktop-" + wire.NewID(), Apply: slices.Contains(spec.PostActions, plugin.ActionPostCopy), CancelOnContext: true},
		notify:     slices.Contains(spec.PostActions, plugin.ActionPostNotify),
		present:    slices.Contains(spec.PostActions, plugin.ActionPostPresent),
		selectItem: slices.Contains(spec.PostActions, plugin.ActionPostSelect),
	}
}

type ActionKind uint8

const (
	Committed ActionKind = iota
	Opened
	Notice
	Exported
	ExportCancelled
	Cancelled
	Failed
)

// ActionOutcome is scoped to one completion. Only the bounded presentation
// text and the requested one-time host effect survive the service response.
type ActionOutcome struct {
	Kind                                 ActionKind
	Err                                  error
	Notify                               bool
	HistoryID                            string
	Present, Select, Copied, ApplyFailed bool
	Text, URL                            string
	Truncated                            bool
	ExportPath                           string
	ExportImage                          bool
	open                                 *api.HostOpenEffect
}

func (a *Action) Execute(ctx context.Context, title string, pick func(title, name, mime string) (string, error)) ActionOutcome {
	ctx, cancel := context.WithCancel(ctx)
	unlink := context.AfterFunc(a.ctx, cancel)
	defer func() { unlink(); cancel() }()
	result, err := a.client.ExecuteAction(ctx, a.id, a.key, a.input)
	if err != nil {
		return ActionOutcome{Kind: Failed, Err: err, Notify: a.notify}
	}
	if result.HostOpen != nil {
		return ActionOutcome{Kind: Opened, open: result.HostOpen}
	}
	if effect := result.Effect; effect != nil {
		switch effect.Kind {
		case plugin.ActionEffectOpenURL:
			return ActionOutcome{Kind: Opened, Notify: a.notify, open: &api.HostOpenEffect{Target: quickopen.TargetURI, Value: effect.URL}}
		case plugin.ActionEffectNotify:
			return ActionOutcome{Kind: Notice, Text: effect.Notice}
		case plugin.ActionEffectExportFile:
			return a.export(ctx, effect.Export, title, pick)
		}
	}
	out := ActionOutcome{
		Kind: Committed, HistoryID: result.Item.ID, Select: a.selectItem, Notify: a.notify, Present: a.present,
		Copied: a.input.Apply && result.Applied, ApplyFailed: a.input.Apply && !result.Applied,
	}
	if out.Present && out.HistoryID != "" {
		out.readPresentation(ctx, a.client)
	}
	return out
}

func (o *ActionOutcome) readPresentation(ctx context.Context, client *api.Client) {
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
	o.URL = HTTPURL(o.Text)
}

// Finish runs on the owner. Timed-out requests remain failures, while an
// explicit cancellation only replaces a failed service call.
func (a *Action) Finish(out *ActionOutcome, openURL func(string) error, openFile func(string, string) error) {
	if out.Kind == Failed && a.ctx.Err() != nil && a.parent.Err() == nil {
		out.Kind, out.Err = Cancelled, nil
	}
	a.Cancel()
	if out.open != nil {
		switch {
		case out.open.Target == quickopen.TargetURI && openURL != nil:
			out.Err = openURL(out.open.Value)
		case out.open.Target != quickopen.TargetURI && openFile != nil:
			out.Err = openFile(out.open.Target, out.open.Value)
		default:
			out.Err = errors.New("file opener unavailable")
		}
		out.open = nil
	}
	if out.Err != nil {
		out.Kind = Failed
	}
}

func CanReveal(item api.HistoryItem, enabled bool) bool {
	switch item.Kind {
	case "files", "directory", "directory_reference":
		return enabled && slices.ContainsFunc(item.Parts, func(part api.HistoryPart) bool { return part.Available })
	default:
		return false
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
