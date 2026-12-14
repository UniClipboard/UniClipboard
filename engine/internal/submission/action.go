package submission

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/plugin"
)

// ActionInfo describes one action a plugin offers.
type ActionInfo struct {
	Key         string                `json:"key"` // plugin ID + "/" + action ID
	PluginID    api.PluginID          `json:"plugin_id"`
	ID          string                `json:"id"`
	Title       string                `json:"title"`
	Icon        string                `json:"icon,omitempty"`
	Accepts     []string              `json:"accepts"` // text, image, files
	Effect      string                `json:"effect,omitempty"`
	Placements  []string              `json:"placements"`   // history.item_menu, history.toolbar, quick_panel, cue
	PostActions []string              `json:"post_actions"` // copy, notify, present, select, none
	Cue         *plugin.ActionCueSpec `json:"cue,omitempty"`
}

// CueAction is one content-free matched plugin Cue action metadata entry.
type CueAction struct {
	Key      string       `json:"key"`
	PluginID api.PluginID `json:"plugin_id"`
	Title    string       `json:"title"`
	Icon     string       `json:"icon,omitempty"`
	Priority int          `json:"priority,omitempty"`
}

// CueMatch is emitted when a persisted history commit completes. It never
// carries clipboard text, URLs, notices, or file paths.
type CueMatch struct {
	HistoryID  ids.History `json:"history_id"`
	OriginKind string      `json:"origin_kind"`
	ItemType   string      `json:"item_type"`
	Tags       []string    `json:"tags,omitempty"`
	Actions    []CueAction `json:"actions,omitempty"`
}

// CueMatchInput describes a persisted item for zero-wake in-memory Cue matching.
type CueMatchInput struct {
	OriginKind string
	ItemType   string
	Tags       []string
	Text       string
	SizeBytes  int64
	Formats    []string
}

// RunActionRequest names an action and the history item to run it on. The
// RequestID is idempotent like CommitContent's: a retry never runs it twice.
type RunActionRequest struct {
	CancelOnContext bool // opt in to cancel admitted work when the caller context ends
	RequestID       ids.Request
	Key             string
	HistoryID       ids.History
}

// ActionResult is the commit of the new item (for commit_text) or the validated
// host intent (for open_url, where HistoryID is empty).
type ActionResult struct {
	operations.SubmissionResult
	Effect *operations.ActionEffect `json:"effect,omitempty"`
}

// ActionTimeout bounds one action execution; tests may shorten it.
var ActionTimeout = 10 * time.Second

type activePlugin = plugins.Slot[delivery.Backend]
type activePlugins = plugins.Slots[delivery.Backend]

// The declaration stays with the running instance. A submission holds the
// version it selected, even when another version is published while it runs.
type pipelineAction struct {
	*plugins.Action
	plugin    *activePlugin
	hostOwned bool
}

func (a pipelineAction) key() string { return string(a.plugin.ID) + "/" + a.ID }

func (a pipelineAction) info() ActionInfo {
	return ActionInfo{
		Key: a.key(), PluginID: a.plugin.ID, ID: a.ID, Title: a.Title, Icon: a.Icon,
		Accepts: slices.Clone(a.Accepts), Effect: a.Effect, Placements: slices.Clone(a.Placements),
		PostActions: slices.Clone(a.PostActions), Cue: plugins.CloneCue(a.Cue),
	}
}

// actionRun is the part of a submission that produces its content: the work
// happens inside the idempotent submission record, never before it.
type actionRun struct {
	act    *pipelineAction
	source ids.History
}

type actionContext struct {
	*plugins.ActionCall
	plugins.InvocationSource
	act *pipelineAction
	obs func(string, time.Duration)
}

// Expose only SDK operations. The actor cannot seal a result or release a grant.
type actionView struct {
	plugin.ActionContext
	plugin.ActionSource
}

func (c *actionContext) Action() string { return c.act.ID }

type actionAudit struct {
	generation  int64
	sourceTrace string
	attemptID   string
	started     time.Time
}

func (a *actionAudit) invoke(s *Service, run *actionRun) {
	if a.sourceTrace == "" {
		return
	}
	a.attemptID = observability.BeginUse(s.obs.Recorder(), a.sourceTrace, audit.StepRecord{
		Type: audit.StepUseActionInvoked, ActorID: string(run.act.plugin.ID),
		Meta: &audit.StepMeta{ActionKey: run.act.key()},
	})
}

func (a *actionAudit) finish(s *Service, run *actionRun, childTrace string, failure *fault.Error) {
	if a.generation == 0 {
		return
	}
	a.sourceTrace = observability.FinishAction(s.obs.Recorder(), a.generation, a.sourceTrace, audit.StepRecord{
		ActorID: string(run.act.plugin.ID), AttemptID: a.attemptID, ReasonCode: observability.FailureReason(failure),
		DurationMs: time.Since(a.started).Milliseconds(),
		Meta:       &audit.StepMeta{ActionKey: run.act.key(), ChildTraceID: childTrace},
	}, run.act.hostOwned)
}

func (s *Service) PublishCue(historyID ids.History, pc *ProcessedContent) {
	onMatch := s.onCueMatch
	if onMatch == nil || pc.Item.Origin.Kind == "action" {
		return
	}
	if s.cueEnabled != nil && !s.cueEnabled() {
		return
	}
	var totalBytes int64
	if pc.Content != nil {
		for _, p := range pc.Content.Parts {
			totalBytes += p.Desc.Size
		}
	}
	if totalBytes == 0 && pc.Item.Text != "" {
		totalBytes = int64(len(pc.Item.Text))
	}
	actions := s.MatchCueActions(CueMatchInput{
		OriginKind: pc.Item.Origin.Kind,
		ItemType:   pc.Item.Type,
		Tags:       pc.Policy.Tags,
		Text:       pc.Item.Text,
		SizeBytes:  totalBytes,
		Formats:    pc.Item.Formats,
	})
	onMatch(CueMatch{
		HistoryID:  historyID,
		OriginKind: pc.Item.Origin.Kind,
		ItemType:   pc.Item.Type,
		Tags:       slices.Clone(pc.Policy.Tags),
		Actions:    actions,
	})
}

func limitCueText(text string) string {
	if len(text) <= plugin.CueRegexScanLimit {
		return text
	}
	cut := plugin.CueRegexScanLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func (a *pipelineAction) matchesCue(in CueMatchInput) bool {
	if a.Cue == nil || !slices.Contains(a.Cue.Origins, in.OriginKind) || !slices.Contains(a.Accepts, in.ItemType) {
		return false
	}
	m := a.Cue.Match
	if m == nil {
		return true
	}
	for _, tag := range m.RequiredTags {
		if !slices.Contains(in.Tags, tag) {
			return false
		}
	}
	if (m.MinBytes > 0 && in.SizeBytes < m.MinBytes) || (m.MaxBytes > 0 && in.SizeBytes > m.MaxBytes) {
		return false
	}
	return len(m.MIME) == 0 || a.matchesCueMIME(in.Formats, m.MIME)
}

func (a *pipelineAction) matchesCueMIME(formats, patterns []string) bool {
	for _, pat := range patterns {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		for _, f := range formats {
			if !a.plugin.OriginalImages && clip.IsOriginalImage(f) {
				continue
			}
			fl := strings.ToLower(strings.TrimSpace(f))
			if fl == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(fl, p)) {
				return true
			}
		}
	}
	return false
}

func activeActions(list activePlugins) func(func(int, pipelineAction) bool) {
	return func(yield func(int, pipelineAction) bool) {
		for order, in := range list {
			for i := range in.Actions {
				if !yield(order, pipelineAction{Action: &in.Actions[i], plugin: in}) {
					return
				}
			}
		}
	}
}

func (s *Service) pluginOrderSnapshot() activePlugins {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.plugins.Ordered
}

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (s *Service) MatchCueActions(in CueMatchInput) []CueAction {
	type match struct {
		cue   CueAction
		order int
	}
	var matched []match
	var scanned string
	active := s.pluginOrderSnapshot()
	for order, a := range activeActions(active) {
		if !a.matchesCue(in) {
			continue
		}
		if a.Pattern != nil {
			if scanned == "" {
				scanned = limitCueText(in.Text)
			}
			if in.Text == "" || !a.Pattern.MatchString(scanned) {
				continue
			}
		}
		matched = append(matched, match{cue: CueAction{Key: a.key(), PluginID: a.plugin.ID, Title: a.Title, Icon: a.Icon, Priority: a.Cue.Priority}, order: order})
	}
	if len(matched) == 0 {
		return nil
	}
	slices.SortFunc(matched, func(a, b match) int {
		return cmp.Or(b.cue.Priority-a.cue.Priority, a.order-b.order, strings.Compare(a.cue.Key, b.cue.Key))
	})
	out := make([]CueAction, len(matched))
	for i, m := range matched {
		out[i] = m.cue
	}
	return out
}

// ListActions returns the actions that are available, sorted by key.
func (s *Service) ListActions(ctx context.Context) ([]ActionInfo, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	active := s.pluginOrderSnapshot()
	out := make([]ActionInfo, 0)
	for _, a := range activeActions(active) {
		out = append(out, a.info())
	}
	slices.SortFunc(out, func(a, b ActionInfo) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}

// RunAction runs one action on a stored content item and commits the result as a
// new item (origin "action"). Nothing is written to the system clipboard, the
// source is unchanged and a failed run leaves nothing behind. The captured
// processors still annotate the new item.
func (s *Service) RunAction(ctx context.Context, req RunActionRequest) (ActionResult, error) {
	return s.submitAction(ctx, req, nil)
}

// PreparePlainTextHistory commits a plain-text result for the host's plain paste
// command. The host checks for a stored text/plain representation before calling.
func (s *Service) PreparePlainTextHistory(ctx context.Context, request ids.Request, source ids.History) (ids.History, error) {
	builtinText := &activePlugin{ID: "builtin.text"}
	builtinText.Gate = plugins.NewGate()
	act := &pipelineAction{
		plugin:    builtinText,
		hostOwned: true,
		Action:    &plugins.Action{ID: "plain", Accepts: []string{"text"}, Effect: plugin.ActionEffectCommitText},
	}
	result, runErr := s.submitAction(ctx, RunActionRequest{RequestID: request, HistoryID: source}, act)
	return result.HistoryID, runErr
}

func (s *Service) submitAction(ctx context.Context, req RunActionRequest, act *pipelineAction) (ActionResult, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ActionResult{}, gerr
	}
	defer release()
	if !ValidExternalID(string(req.RequestID)) || req.HistoryID == "" {
		return ActionResult{}, fault.New(fault.InvalidArgument, "RequestID and HistoryID are required")
	}
	if act == nil {
		active := s.pluginOrderSnapshot()
		for _, a := range activeActions(active) {
			if a.key() == req.Key {
				act = &a
				break
			}
		}
		if act == nil {
			return ActionResult{}, fault.New(fault.NotFound, "no such action")
		}
	}
	traceCtx := s.obs.InheritTrace(context.Background(), ctx)
	s.rt.Lock()
	entry, err := s.admitSubmissionLocked(Lifetime(ctx, req.CancelOnContext), SubmitRequest{
		RequestID: req.RequestID, action: &actionRun{act: act, source: req.HistoryID}, traceCtx: traceCtx,
	}, false)
	s.rt.Unlock()
	if err != nil {
		return ActionResult{}, err
	}
	result, waitErr := entry.WaitResult(ctx)
	out := ActionResult{SubmissionResult: result}
	if waitErr == nil {
		out.Effect = entry.Effect.Clone()
	}
	return out, waitErr
}

// produce holds one history reference until the result has been materialized.
// Only the submission owner can publish it.
func (r *actionRun) produce(ctx context.Context, s *Service, rec *actionAudit) (*content.Object, *operations.ActionEffect, *fault.Error) {
	src, lerr := s.hist.LoadContent(string(r.source), false)
	if lerr != nil {
		return nil, nil, lerr
	}
	handle := s.cs.Give(src)
	defer func() { _ = s.cs.Release(handle.LeaseID) }()
	rec.sourceTrace = s.obs.HistoryTrace(rec.generation, r.source, src)
	item := plugins.DescribePipelineItem(s.instance.Next(), src, PipelineOrigin{Kind: "explicit"})
	if !slices.Contains(r.act.Accepts, item.Type) {
		return nil, nil, fault.New(fault.Unsupported, "this action does not accept this item")
	}
	parts := handle.Content.Parts
	if !r.act.plugin.OriginalImages {
		parts = plugins.LegacyParts(parts)
	}
	ac := &actionContext{
		ActionCall: plugins.NewActionCall(r.act.Effect, content.RepresentationLimit(content.MimeText), len(parts)),
		act:        r.act,
		obs:        s.obs.RecordPluginExec,
	}
	ac.InvocationSource = plugins.InvocationSource{
		Meta:   plugins.PluginItem(item, r.act.plugin.OriginalImages),
		Desc:   parts,
		Lease:  handle.LeaseID,
		Grants: &ac.Source,
	}
	ac.Store.Store(s.cs)
	defer ac.Store.Store(nil)
	result, failure := r.execute(ctx, ac, rec, s)
	if failure != nil {
		return nil, nil, failure
	}
	switch result.Kind {
	case plugin.ActionEffectOpenURL:
		return nil, &operations.ActionEffect{Kind: result.Kind, URL: result.Value}, nil
	case plugin.ActionEffectNotify:
		return nil, &operations.ActionEffect{Kind: result.Kind, Notice: result.Value}, nil
	case plugin.ActionEffectExportFile:
		id := parts[result.File.PartIndex].ID
		index := slices.IndexFunc(src.Parts, func(p *content.Part) bool { return p.Desc.ID == id })
		export := &operations.ActionExportFile{HistoryID: r.source, PartIndex: index, SuggestedName: result.File.SuggestedName, MIME: result.File.MIME}
		return nil, &operations.ActionEffect{Kind: result.Kind, Export: export}, nil
	default:
		imported, err := s.importActionText(ctx, result.Value)
		return imported, nil, err
	}
}

// The same deadline covers waiting, actor execution and source readers.
// Leaving the gate revokes outstanding reads before any result is imported.
func (r *actionRun) execute(ctx context.Context, ac *actionContext, rec *actionAudit, s *Service) (plugins.Result, *fault.Error) {
	timeout := time.Duration(r.act.TimeoutMS) * time.Millisecond
	if timeout == 0 {
		timeout = ActionTimeout
	}
	call, release := r.act.plugin.Gate.Enter(ctx, timeout)
	if release == nil {
		if ctx.Err() != nil {
			return plugins.Result{}, fault.Context(ctx.Err())
		}
		return plugins.Result{}, fault.New(fault.Timeout, "the action's plugin is busy")
	}
	defer release()
	ac.Ctx = call
	rec.invoke(s, r)
	runErr := plugins.Invoke(call, runActor, ac)
	result, failure := ac.Finish(call, runErr)
	if ctx.Err() != nil {
		return plugins.Result{}, fault.Context(ctx.Err())
	}
	if failure != nil {
		return plugins.Result{}, fault.As(failure)
	}
	return result, nil
}

func runActor(ctx context.Context, c *actionContext) error {
	if c.act.hostOwned {
		return c.SetText(c.Meta.Text)
	}
	owner := c.act.plugin
	started := time.Now()
	err := owner.Plugin.(plugin.Actor).Run(ctx, actionView{c, c})
	if c.obs != nil {
		c.obs(string(owner.ID), time.Since(started))
	}
	return err
}

func (s *Service) importActionText(ctx context.Context, text string) (*content.Object, *fault.Error) {
	h, err := s.ImportContent(ctx, content.Input{Representations: []content.RepresentationInput{{
		MIME: content.MimeText, Reader: strings.NewReader(text), Size: int64(len(text)),
	}}})
	if err != nil {
		return nil, fault.As(err)
	}
	defer func() { _ = s.cs.Release(h.LeaseID) }()
	return s.cs.Lookup(h.LeaseID, true)
}

// ResolveHistoryOpenPath returns the existing absolute local file or directory
// path backing a stored history item for host-owned Quick Open.
func (s *Service) ResolveHistoryOpenPath(ctx context.Context, id ids.History) (string, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if id == "" {
		return "", fault.New(fault.InvalidArgument, "HistoryID is required")
	}
	src, lerr := s.hist.LoadContent(string(id), false)
	if lerr != nil {
		return "", lerr
	}
	defer s.cs.Drop(src)
	p := resolveContentOpenPath(src)
	if p == "" {
		return "", fault.New(fault.Unavailable, "source file or directory is not available on disk")
	}
	return filepath.Clean(p), nil
}

func resolveContentOpenPath(src *content.Object) string {
	if src == nil {
		return ""
	}
	treePath := src.FirstDirectoryPath()
	if treePath != "" && filepath.IsAbs(treePath) {
		return treePath
	}
	for _, p := range src.Parts {
		if len(p.TreeRoots) > 0 && filepath.IsAbs(p.TreeRoots[0]) {
			return p.TreeRoots[0]
		}
		if p.Path != "" && filepath.IsAbs(p.Path) {
			return p.Path
		}
		if ps, ok := p.Source.(content.PersistentFileSource); ok {
			if ref := ps.PersistentRef(); ref != "" && filepath.IsAbs(ref) {
				return ref
			}
		}
	}
	return ""
}
