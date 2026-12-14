package usecase

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/plugin"
)

// Actions are user-invoked content transformations. Unlike processors they
// never run on their own, and they never touch the source item: the result is
// committed as a new item and the host decides when it reaches the system
// clipboard (BeginApplyHistory), so what was copied is never replaced silently.

// ActionInfo describes one action a plugin offers.
type ActionInfo struct {
	Key         string                `json:"key"` // plugin ID + "/" + action ID
	PluginID    ids.Plugin            `json:"plugin_id"`
	ID          string                `json:"id"`
	Title       string                `json:"title"`
	Icon        string                `json:"icon,omitempty"`
	Accepts     []string              `json:"accepts"` // text, image, files
	Effect      string                `json:"effect,omitempty"`
	Placements  []string              `json:"placements"`   // history.item_menu, history.toolbar, quick_panel, cue
	PostActions []string              `json:"post_actions"` // copy, notify, present, select, none
	Cue         *plugin.ActionCueSpec `json:"cue,omitempty"`
}

// ActionExportFile describes a validated host-owned file export intent for one
// source history part (effect="export_file").
type ActionExportFile struct {
	HistoryID     HistoryID `json:"history_id"`
	PartIndex     int       `json:"part_index"`
	SuggestedName string    `json:"suggested_name"`
	MIME          string    `json:"mime"`
}

// ActionEffect carries a bounded non-history result returned by RunAction
// ("open_url", "notify", or "export_file"). It is returned only in the
// synchronous response to the triggering caller and never written to events,
// logs, or telemetry.
type ActionEffect struct {
	Kind   string            `json:"kind"`             // open_url | notify | export_file
	URL    string            `json:"url,omitempty"`    // validated http(s) or mailto URL (effect="open_url")
	Notice string            `json:"notice,omitempty"` // validated single-line status notice (effect="notify")
	Export *ActionExportFile `json:"export,omitempty"` // validated source-part export intent (effect="export_file")
}

func cloneActionEffect(e *ActionEffect) *ActionEffect {
	if e == nil {
		return nil
	}
	cp := *e
	if e.Export != nil {
		ex := *e.Export
		cp.Export = &ex
	}
	return &cp
}

// CueAction is one content-free matched plugin Cue action metadata entry.
type CueAction struct {
	Key      string     `json:"key"`
	PluginID ids.Plugin `json:"plugin_id"`
	Title    string     `json:"title"`
	Icon     string     `json:"icon,omitempty"`
	Priority int        `json:"priority,omitempty"`
}

// CueMatch is emitted when a persisted history commit completes. It never
// carries clipboard text, URLs, notices, or file paths.
type CueMatch struct {
	HistoryID  HistoryID   `json:"history_id"`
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
	RequestID       RequestID
	Key             string
	HistoryID       HistoryID
}

// ActionResult is the commit of the new item (for commit_text) or the validated
// host intent (for open_url, where HistoryID is empty).
type ActionResult struct {
	SubmissionResult
	Effect *ActionEffect `json:"effect,omitempty"`
}

// actionTimeout bounds one run; tests shorten it.
var actionTimeout = 10 * time.Second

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
	source HistoryID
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

func (e *Node) publishCue(historyID HistoryID, pc *processedContent) {
	onMatch := e.opts.OnCueMatch
	if onMatch == nil || pc.item.Origin.kind == "action" {
		return
	}
	if enabled := e.opts.CueEnabled; enabled != nil && !enabled() {
		return
	}
	var totalBytes int64
	if pc.c != nil {
		for _, p := range pc.c.Parts {
			totalBytes += p.Desc.Size
		}
	}
	if totalBytes == 0 && pc.item.Text != "" {
		totalBytes = int64(len(pc.item.Text))
	}
	actions := e.MatchCueActions(CueMatchInput{
		OriginKind: pc.item.Origin.kind,
		ItemType:   pc.item.Type,
		Tags:       pc.policy.Tags,
		Text:       pc.item.Text,
		SizeBytes:  totalBytes,
		Formats:    pc.item.Formats,
	})
	onMatch(CueMatch{
		HistoryID:  historyID,
		OriginKind: pc.item.Origin.kind,
		ItemType:   pc.item.Type,
		Tags:       slices.Clone(pc.policy.Tags),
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

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (e *Node) MatchCueActions(in CueMatchInput) []CueAction {
	type match struct {
		cue   CueAction
		order int
	}
	var matched []match
	var scanned string
	_, active := e.pluginSnapshot()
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
func (e *Node) ListActions(ctx context.Context) ([]ActionInfo, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	_, active := e.pluginSnapshot()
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
func (e *Node) RunAction(ctx context.Context, req RunActionRequest) (ActionResult, error) {
	return e.submitAction(ctx, req, nil)
}

// PreparePlainTextHistory commits a plain-text result for the host's plain paste
// command. The host checks for a stored text/plain representation before calling.
func (e *Node) PreparePlainTextHistory(ctx context.Context, request RequestID, source HistoryID) (HistoryID, error) {
	// This host transform retains the original provenance and request key.
	// It has no plugin registration and cannot be looked up via RunAction.
	builtinText := &activePlugin{ID: "builtin.text"}
	builtinText.Gate = plugins.NewGate()
	act := &pipelineAction{
		plugin:    builtinText,
		hostOwned: true,
		Action:    &plugins.Action{ID: "plain", Accepts: []string{"text"}, Effect: plugin.ActionEffectCommitText},
	}
	result, runErr := e.submitAction(ctx, RunActionRequest{RequestID: request, HistoryID: source}, act)
	return result.HistoryID, runErr
}

func (e *Node) submitAction(ctx context.Context, req RunActionRequest, act *pipelineAction) (ActionResult, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ActionResult{}, gerr
	}
	defer release()
	if !submission.ValidExternalID(string(req.RequestID)) || req.HistoryID == "" {
		return ActionResult{}, fault.New(fault.InvalidArgument, "RequestID and HistoryID are required")
	}
	if act == nil {
		_, active := e.pluginSnapshot()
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
	traceCtx := e.inheritTrace(context.Background(), ctx)
	e.lifetime.Lock()
	entry, err := e.admitSubmissionLocked(submissionLifetime(ctx, req.CancelOnContext), SubmitRequest{
		RequestID: req.RequestID, action: &actionRun{act: act, source: req.HistoryID}, traceCtx: traceCtx,
	}, false)
	e.lifetime.Unlock()
	if err != nil {
		return ActionResult{}, err
	}
	result, waitErr := entry.waitResult(ctx)
	out := ActionResult{SubmissionResult: result}
	if waitErr == nil {
		out.Effect = cloneActionEffect(entry.effect)
	}
	return out, waitErr
}

// produce holds one history reference until the result has been materialized.
// Only the submission owner can publish it.
func (r *actionRun) produce(ctx context.Context, e *Node, rec *actionAudit) (*content.Object, *ActionEffect, *fault.Error) {
	src, lerr := e.loadHistoryContent(r.source)
	if lerr != nil {
		return nil, nil, lerr
	}
	// The lease takes the reference returned by loadHistoryContent. Every
	// reader acquires its own reference through ReadContent.
	handle := e.cs.Give(src)
	defer func() { _ = e.cs.Release(handle.LeaseID) }()
	rec.sourceTrace = e.auditHistoryTrace(rec.generation, r.source, src)
	item := describePipelineItem(e.instance.Next(), src, pipelineOrigin{kind: "explicit"})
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
		obs:        e.obs.RecordPluginExec,
	}
	ac.InvocationSource = plugins.InvocationSource{
		Meta:   pluginItem(item, r.act.plugin.OriginalImages),
		Desc:   parts,
		Lease:  handle.LeaseID,
		Grants: &ac.Source,
	}
	ac.Store.Store(e.cs)
	defer ac.Store.Store(nil)
	result, failure := r.execute(ctx, ac, rec, e)
	if failure != nil {
		return nil, nil, failure
	}
	switch result.Kind {
	case plugin.ActionEffectOpenURL:
		return nil, &ActionEffect{Kind: result.Kind, URL: result.Value}, nil
	case plugin.ActionEffectNotify:
		return nil, &ActionEffect{Kind: result.Kind, Notice: result.Value}, nil
	case plugin.ActionEffectExportFile:
		// The plugin's filtered part index may differ from its history index.
		id := parts[result.File.PartIndex].ID
		index := slices.IndexFunc(src.Parts, func(p *content.Part) bool { return p.Desc.ID == id })
		export := &ActionExportFile{HistoryID: r.source, PartIndex: index, SuggestedName: result.File.SuggestedName, MIME: result.File.MIME}
		return nil, &ActionEffect{Kind: result.Kind, Export: export}, nil
	default:
		imported, err := e.importActionText(ctx, result.Value)
		return imported, nil, err
	}
}

// The same deadline covers waiting, actor execution and source readers.
// Leaving the gate revokes outstanding reads before any result is imported.
func (r *actionRun) execute(ctx context.Context, ac *actionContext, rec *actionAudit, e *Node) (plugins.Result, *fault.Error) {
	timeout := time.Duration(r.act.TimeoutMS) * time.Millisecond
	if timeout == 0 {
		timeout = actionTimeout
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
	rec.invoke(e, r)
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

func (e *Node) importActionText(ctx context.Context, text string) (*content.Object, *fault.Error) {
	h, err := e.ImportContent(ctx, content.Input{Representations: []content.RepresentationInput{{
		MIME: content.MimeText, Reader: strings.NewReader(text), Size: int64(len(text)),
	}}})
	if err != nil {
		return nil, fault.As(err)
	}
	defer func() { _ = e.cs.Release(h.LeaseID) }()
	return e.cs.Lookup(h.LeaseID, true)
}

// ResolveHistoryOpenPath returns the existing absolute local file or directory
// path backing a stored history item for host-owned Quick Open.
func (e *Node) ResolveHistoryOpenPath(ctx context.Context, id HistoryID) (string, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if id == "" {
		return "", fault.New(fault.InvalidArgument, "HistoryID is required")
	}
	src, lerr := e.loadHistoryContent(id)
	if lerr != nil {
		return "", lerr
	}
	defer e.cs.Drop(src)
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
