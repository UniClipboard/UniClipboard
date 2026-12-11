package engine

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Actions are user-invoked content transformations. Unlike processors they
// never run on their own, and they never touch the source item: the result is
// committed as a new item and the host decides when it reaches the system
// clipboard (BeginApplyHistory), so what was copied is never replaced silently.

// ActionInfo describes one action a plugin offers.
type ActionInfo struct {
	Key         string                `json:"key"` // plugin ID + "/" + action ID
	PluginID    PluginID              `json:"plugin_id"`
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
	Key      string   `json:"key"`
	PluginID PluginID `json:"plugin_id"`
	Title    string   `json:"title"`
	Icon     string   `json:"icon,omitempty"`
	Priority int      `json:"priority,omitempty"`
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

// actionPlugin serializes the actions of one plugin instance.
type actionPlugin struct {
	id   PluginID
	gate chan struct{}
}

func newActionPlugin(id PluginID) *actionPlugin {
	return &actionPlugin{id: id, gate: make(chan struct{}, 1)}
}

type pipelineAction struct {
	plugin         *actionPlugin
	pluginOrder    int
	hostOwned      bool
	originalImages bool
	id             string
	title          string
	icon           string
	accepts        []string
	effect         string
	placements     []string
	postActions    []string
	cue            *plugin.ActionCueSpec
	cueRegex       *regexp.Regexp
	timeout        time.Duration
	run            func(context.Context, *actionContext) error
}

func (a *pipelineAction) key() string { return string(a.plugin.id) + "/" + a.id }

func (a *pipelineAction) effectiveEffect() string {
	return plugin.EffectiveActionEffect(a.effect)
}

func (a *pipelineAction) info() ActionInfo {
	return ActionInfo{
		Key:         a.key(),
		PluginID:    a.plugin.id,
		ID:          a.id,
		Title:       a.title,
		Icon:        a.icon,
		Accepts:     slices.Clone(a.accepts),
		Effect:      a.effectiveEffect(),
		Placements:  slices.Clone(a.placements),
		PostActions: slices.Clone(a.postActions),
		Cue:         cloneActionCueSpec(a.cue),
	}
}

// actionRun is the part of a submission that produces its content: the work
// happens inside the idempotent submission record, never before it.
type actionRun struct {
	act    *pipelineAction
	source HistoryID
}

type actionContext struct {
	mu     sync.Mutex
	active bool
	key    string
	effect string
	item   pipelineItem
	text   *string
	url    *string
	notice *string
	export *plugin.ExportFileSpec
	fault  *Error
	parts  []plugin.ActionPart
	open   func(context.Context, int) (io.ReadCloser, error)
}

func (c *actionContext) Parts() []plugin.ActionPart {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.parts)
}
func (c *actionContext) OpenPart(ctx context.Context, index int) (io.ReadCloser, error) {
	c.mu.Lock()
	active, open := c.active, c.open
	c.mu.Unlock()
	if !active || open == nil {
		return nil, newErr(CodeResourceExpired, "the action has ended")
	}
	return open(ctx, index)
}

func (c *actionContext) Key() string { return c.key }

func (c *actionContext) Item() pipelineItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	return clonePipelineItem(c.item)
}

// SetText supplies the one commit_text result. A second call, calling on a
// non-commit_text action, bad UTF-8 or an empty or oversized text fails the whole run.
func (c *actionContext) SetText(text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.active:
		return newErr(CodeResourceExpired, "the action has ended")
	case c.fault != nil:
		return c.fault
	case c.effect != plugin.ActionEffectCommitText:
		c.fault = newErr(CodeInvalidArgument, "this action does not return text")
	case c.text != nil || c.url != nil || c.notice != nil || c.export != nil:
		c.fault = newErr(CodeInvalidArgument, "the action already produced a result")
	case text == "" || !utf8.ValidString(text):
		c.fault = newErr(CodeInvalidArgument, "the result must be non-empty UTF-8 text")
	case len(text) > wire.MaxPartBytes:
		c.fault = newErr(CodeLimitExceeded, "the result is over the representation limit")
	}
	if c.fault != nil {
		return c.fault
	}
	c.text = &text
	return nil
}

// OpenURL supplies the one open_url host intent (http://, https://, or mailto:).
// A second call, calling on another effect, or an invalid URL fails the whole run.
func (c *actionContext) OpenURL(raw string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.active:
		return newErr(CodeResourceExpired, "the action has ended")
	case c.fault != nil:
		return c.fault
	case c.effect != plugin.ActionEffectOpenURL:
		c.fault = newErr(CodeInvalidArgument, "this action does not return an open_url intent")
	case c.text != nil || c.url != nil || c.notice != nil || c.export != nil:
		c.fault = newErr(CodeInvalidArgument, "the action already produced a result")
	case plugin.ValidatePluginOpenURL(raw) != nil:
		c.fault = newErr(CodeInvalidArgument, "the open URL is invalid or not permitted")
	}
	if c.fault != nil {
		return c.fault
	}
	c.url = &raw
	return nil
}

// SetNotice supplies the one notify status toast message (no history item).
// A second call, calling on another effect, or an invalid notice fails the whole run.
func (c *actionContext) SetNotice(msg string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.active:
		return newErr(CodeResourceExpired, "the action has ended")
	case c.fault != nil:
		return c.fault
	case c.effect != plugin.ActionEffectNotify:
		c.fault = newErr(CodeInvalidArgument, "this action does not return a notice")
	case c.text != nil || c.url != nil || c.notice != nil || c.export != nil:
		c.fault = newErr(CodeInvalidArgument, "the action already produced a result")
	case plugin.ValidateActionNotice(msg) != nil:
		c.fault = newErr(CodeInvalidArgument, "the notice must be non-empty single-line UTF-8 within 256 bytes")
	}
	if c.fault != nil {
		return c.fault
	}
	c.notice = &msg
	return nil
}

// ExportFile supplies the one export_file host intent (no history item).
// A second call, calling on another effect, an out-of-range part index, or an
// invalid spec fails the whole run.
func (c *actionContext) ExportFile(spec plugin.ExportFileSpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.active:
		return newErr(CodeResourceExpired, "the action has ended")
	case c.fault != nil:
		return c.fault
	case c.effect != plugin.ActionEffectExportFile:
		c.fault = newErr(CodeInvalidArgument, "this action does not return an export_file intent")
	case c.text != nil || c.url != nil || c.notice != nil || c.export != nil:
		c.fault = newErr(CodeInvalidArgument, "the action already produced a result")
	case plugin.ValidateExportFileSpec(spec) != nil || spec.PartIndex >= len(c.parts):
		c.fault = newErr(CodeInvalidArgument, "the export_file spec is invalid or out of range")
	}
	if c.fault != nil {
		return c.fault
	}
	cp := spec
	c.export = &cp
	return nil
}

// cueHooks controls automatic Cue publication to the host.
type cueHooks struct {
	enabled func() bool
	onMatch func(CueMatch)
}

func (e *Engine) publishCue(historyID HistoryID, pc *processedContent) {
	onMatch := e.cue.onMatch
	if onMatch == nil || pc.item.Origin.kind == "action" {
		return
	}
	if enabled := e.cue.enabled; enabled != nil && !enabled() {
		return
	}
	var totalBytes int64
	if pc.c != nil {
		for _, p := range pc.c.parts {
			totalBytes += p.desc.Size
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

func matchesCueMIME(formats, patterns []string) bool {
	for _, pat := range patterns {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		for _, f := range formats {
			fl := strings.ToLower(strings.TrimSpace(f))
			if strings.HasSuffix(p, "/") {
				if strings.HasPrefix(fl, p) {
					return true
				}
			} else if fl == p {
				return true
			}
		}
	}
	return false
}

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (e *Engine) MatchCueActions(in CueMatchInput) []CueAction {
	e.mu.Lock()
	actions := e.pluginRegistry.actions
	e.mu.Unlock()

	var matched []*pipelineAction
	scanned := ""
	scannedReady := false
	legacyFormats := slices.DeleteFunc(slices.Clone(in.Formats), clip.IsOriginalImage)
	for _, a := range actions {
		if a.cue == nil {
			continue
		}
		if !slices.Contains(a.cue.Origins, in.OriginKind) {
			continue
		}
		if !slices.Contains(a.accepts, in.ItemType) {
			continue
		}
		if m := a.cue.Match; m != nil {
			allTags := true
			for _, reqTag := range m.RequiredTags {
				if !slices.Contains(in.Tags, reqTag) {
					allTags = false
					break
				}
			}
			if !allTags {
				continue
			}
			if m.MinBytes > 0 && in.SizeBytes < m.MinBytes {
				continue
			}
			if m.MaxBytes > 0 && in.SizeBytes > m.MaxBytes {
				continue
			}
			formats := legacyFormats
			if a.originalImages {
				formats = in.Formats
			}
			if len(m.MIME) > 0 && !matchesCueMIME(formats, m.MIME) {
				continue
			}
			if a.cueRegex != nil {
				if in.Text == "" {
					continue
				}
				if !scannedReady {
					scanned = limitCueText(in.Text)
					scannedReady = true
				}
				if !a.cueRegex.MatchString(scanned) {
					continue
				}
			}
		}
		matched = append(matched, a)
	}
	if len(matched) == 0 {
		return nil
	}
	slices.SortFunc(matched, func(a, b *pipelineAction) int {
		if a.cue.Priority != b.cue.Priority {
			return b.cue.Priority - a.cue.Priority
		}
		if a.pluginOrder != b.pluginOrder {
			return a.pluginOrder - b.pluginOrder
		}
		return strings.Compare(a.key(), b.key())
	})
	out := make([]CueAction, 0, len(matched))
	for _, a := range matched {
		out = append(out, CueAction{
			Key:      a.key(),
			PluginID: a.plugin.id,
			Title:    a.title,
			Icon:     a.icon,
			Priority: a.cue.Priority,
		})
	}
	return out
}

func (e *Engine) findAction(key string) *pipelineAction {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.pluginRegistry.actions {
		if a.key() == key {
			return a
		}
	}
	return nil
}

// ListActions returns the actions that are available, sorted by key.
func (e *Engine) ListActions(ctx context.Context) ([]ActionInfo, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.mu.Lock()
	out := make([]ActionInfo, 0, len(e.pluginRegistry.actions))
	for _, a := range e.pluginRegistry.actions {
		out = append(out, a.info())
	}
	e.mu.Unlock()
	slices.SortFunc(out, func(a, b ActionInfo) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}

// RunAction runs one action on a stored content item and commits the result as a
// new item (origin "action"). Nothing is written to the system clipboard, the
// source is unchanged and a failed run leaves nothing behind. The captured
// processors still annotate the new item.
func (e *Engine) RunAction(ctx context.Context, req RunActionRequest) (ActionResult, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return ActionResult{}, gerr
	}
	defer release()
	if !validExternalSubmissionID(req.RequestID) || req.HistoryID == "" {
		return ActionResult{}, newErr(CodeInvalidArgument, "RequestID and HistoryID are required")
	}
	act := e.findAction(req.Key)
	if act == nil {
		return ActionResult{}, newErr(CodeNotFound, "no such action")
	}
	return e.submitAction(ctx, req, act)
}

// PreparePlainTextHistory commits a plain-text result for the host's plain paste
// command. The host checks for a stored text/plain representation before calling.
func (e *Engine) PreparePlainTextHistory(ctx context.Context, request RequestID, source HistoryID) (HistoryID, error) {
	release, err := e.enter(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	if !validExternalSubmissionID(request) || source == "" {
		return "", newErr(CodeInvalidArgument, "RequestID and HistoryID are required")
	}
	act := &pipelineAction{
		// Retain the history provenance and request identity of the plain-paste
		// command. This transform is never registered as a plugin Action.
		plugin:    newActionPlugin("builtin.text"),
		hostOwned: true,
		id:        "plain",
		accepts:   []string{"text"},
		run: func(_ context.Context, c *actionContext) error {
			return c.SetText(c.item.Text)
		},
	}
	result, runErr := e.submitAction(ctx, RunActionRequest{RequestID: request, HistoryID: source}, act)
	return result.HistoryID, runErr
}

func (e *Engine) submitAction(ctx context.Context, req RunActionRequest, act *pipelineAction) (ActionResult, error) {
	traceCtx := e.inheritTrace(context.Background(), ctx)
	e.mu.Lock()
	entry, err := e.startSubmissionLocked(context.Background(), submissionCommand{requestID: req.RequestID, action: &actionRun{act: act, source: req.HistoryID}, traceCtx: traceCtx})
	e.mu.Unlock()
	if err != nil {
		return ActionResult{}, err
	}
	if req.CancelOnContext && entry.cancel != nil {
		context.AfterFunc(ctx, entry.cancel)
	}
	select {
	case <-entry.done:
		r := entry.result(req.RequestID)
		if r.Error != nil {
			return ActionResult{SubmissionResult: r}, cloneError(r.Error)
		}
		return ActionResult{SubmissionResult: r, Effect: cloneActionEffect(entry.effect)}, nil
	case <-ctx.Done():
		return ActionResult{}, ctxErr(ctx.Err())
	}
}

// produce loads the source, runs the action and returns either new content with one reference
// or a validated host intent.
func (r *actionRun) produce(ctx context.Context, e *Engine, rec *actionAudit) (*contentObj, *ActionEffect, *Error) {
	src, lerr := e.loadHistoryContent(r.source)
	if lerr != nil {
		return nil, nil, lerr
	}
	rec.sourceTrace = e.auditHistoryTrace(rec.generation, r.source, src)
	item := describePipelineItem(e.newID(), src, pipelineOrigin{kind: "explicit"}) // the user chose this item
	defer e.cs.unref(src)
	if !slices.Contains(r.act.accepts, item.Type) {
		return nil, nil, newErr(CodeUnsupported, "this action does not accept this item")
	}
	timeout := r.act.timeout
	if timeout == 0 {
		timeout = actionTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case r.act.plugin.gate <- struct{}{}:
		defer func() { <-r.act.plugin.gate }()
	case <-callCtx.Done():
		if ctx.Err() != nil {
			return nil, nil, ctxErr(ctx.Err())
		}
		return nil, nil, newErr(CodeTimeout, "the action's plugin is busy")
	}
	handle, herr := e.RetainContent(callCtx, src.id)
	if herr != nil {
		return nil, nil, newErr(CodeResourceExpired, "source unavailable")
	}
	defer func() { _ = e.ReleaseContent(context.WithoutCancel(callCtx), handle.LeaseID) }()
	parts := handle.Content.Parts
	if !r.act.originalImages {
		parts = legacyPluginParts(slices.Clone(parts))
	}
	effect := r.act.effectiveEffect()
	ac := &actionContext{active: true, key: r.act.key(), effect: effect, item: item}
	for _, p := range parts {
		ac.parts = append(ac.parts, plugin.ActionPart{MIME: p.MIME, File: p.Kind == PartFile, Name: p.Name, Size: p.Size})
	}
	sourceCtx, stopSource := context.WithCancel(callCtx)
	defer stopSource()
	opened := map[int]bool{}
	liveReaders := 0
	ac.open = func(readerCtx context.Context, index int) (io.ReadCloser, error) {
		ac.mu.Lock()
		defer ac.mu.Unlock()
		if !ac.active || sourceCtx.Err() != nil {
			return nil, newErr(CodeResourceExpired, "the action has ended")
		}
		if index < 0 || index >= len(parts) || opened[index] {
			return nil, newErr(CodeInvalidArgument, "invalid or reopened action part")
		}
		if liveReaders >= 4 {
			return nil, newErr(CodeLimitExceeded, "too many open action parts")
		}
		opened[index] = true
		merged, stop := context.WithCancel(sourceCtx)
		stopReader := context.AfterFunc(readerCtx, stop)
		rc, err := e.ReadContent(merged, handle.LeaseID, parts[index].ID)
		if err != nil {
			stopReader()
			stop()
			if ac.fault == nil {
				ac.fault = sourceErr(callCtx, err)
			}
			return nil, err
		}
		liveReaders++
		reader := &actionReader{Reader: rc, ctx: merged, remaining: parts[index].Size}
		reader.record = func(err error) {
			if merged.Err() != nil {
				return
			}
			ac.mu.Lock()
			defer ac.mu.Unlock()
			if ac.fault == nil {
				ac.fault = sourceErr(callCtx, err)
			}
		}
		reader.close = func() error {
			stopReader()
			stop()
			err := rc.Close()
			ac.mu.Lock()
			liveReaders--
			ac.mu.Unlock()
			return err
		}
		context.AfterFunc(merged, func() { _ = reader.Close() })
		return reader, nil
	}
	rec.invoke(e, r)
	err := invokeAction(callCtx, r.act, ac)
	stopSource()
	ac.mu.Lock()
	ac.active = false
	text, urlVal, noticeVal, exportVal, fault := ac.text, ac.url, ac.notice, ac.export, ac.fault
	ac.mu.Unlock()
	var remoteError *rpc.Error
	timedOut := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &remoteError) && remoteError.Code == rpc.CodeTimeout)
	switch {
	case ctx.Err() != nil:
		return nil, nil, ctxErr(ctx.Err())
	case fault != nil:
		return nil, nil, fault
	case callCtx.Err() != nil:
		return nil, nil, newErr(CodeTimeout, "the action took too long")
	case timedOut:
		return nil, nil, newErr(CodeTimeout, "the action took too long")
	case err != nil:
		if errors.Is(err, plugin.ErrInvalidArgument) || (errors.As(err, &remoteError) && remoteError.Code == rpc.CodeInvalidArgument) {
			return nil, nil, newErr(CodeInvalidArgument, "the action rejected the input")
		}
		return nil, nil, newErr(CodeInternal, "the action failed") // its message may carry content
	}
	switch effect {
	case plugin.ActionEffectOpenURL:
		if urlVal == nil || plugin.ValidatePluginOpenURL(*urlVal) != nil {
			return nil, nil, newErr(CodeInvalidArgument, "the action produced no valid open_url")
		}
		return nil, &ActionEffect{Kind: plugin.ActionEffectOpenURL, URL: *urlVal}, nil
	case plugin.ActionEffectNotify:
		if noticeVal == nil || plugin.ValidateActionNotice(*noticeVal) != nil {
			return nil, nil, newErr(CodeInvalidArgument, "the action produced no valid notice")
		}
		return nil, &ActionEffect{Kind: plugin.ActionEffectNotify, Notice: *noticeVal}, nil
	case plugin.ActionEffectExportFile:
		if exportVal == nil || plugin.ValidateExportFileSpec(*exportVal) != nil || exportVal.PartIndex >= len(parts) {
			return nil, nil, newErr(CodeInvalidArgument, "the action produced no valid export_file intent")
		}
		partID := parts[exportVal.PartIndex].ID
		index := slices.IndexFunc(handle.Content.Parts, func(p PartDescriptor) bool { return p.ID == partID })
		return nil, &ActionEffect{
			Kind: plugin.ActionEffectExportFile,
			Export: &ActionExportFile{
				HistoryID:     r.source,
				PartIndex:     index,
				SuggestedName: exportVal.SuggestedName,
				MIME:          exportVal.MIME,
			},
		}, nil
	}
	if text == nil {
		return nil, nil, newErr(CodeInvalidArgument, "the action produced no result")
	}
	h, ierr := e.ImportContent(ctx, ContentInput{Representations: []RepresentationInput{{MIME: MimeText, Reader: strings.NewReader(*text), Size: int64(len(*text))}}})
	if ierr != nil {
		var ee *Error
		if errors.As(ierr, &ee) {
			return nil, nil, ee
		}
		return nil, nil, newErr(CodeInternal, "storing the result failed")
	}
	// Take a working reference, then let the temporary lease go.
	c, cerr := e.contentOf(h.LeaseID)
	if cerr != nil {
		return nil, nil, cerr
	}
	e.cs.retain(c)
	_ = e.ReleaseContent(ctx, h.LeaseID)
	return c, nil, nil
}

func invokeAction(ctx context.Context, a *pipelineAction, c *actionContext) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("action panicked")
		}
	}()
	return a.run(ctx, c)
}

// actionReader revokes a reader with its invocation context.
type actionReader struct {
	io.Reader
	readMu    sync.Mutex
	ctx       context.Context
	remaining int64
	record    func(error)
	close     func() error
	once      sync.Once
	err       error
}

func (r *actionReader) Read(b []byte) (int, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()
	n, err := r.Reader.Read(b)
	if err != nil && r.ctx.Err() != nil {
		return n, r.ctx.Err()
	}
	r.remaining -= int64(n)
	switch {
	case r.remaining < 0:
		r.record(newErr(CodeSourceChanged, "source size changed"))
	case err == io.EOF && r.remaining != 0:
		r.record(io.ErrUnexpectedEOF)
	case err != nil && err != io.EOF:
		failure := sourceErr(r.ctx, err)
		r.record(failure)
		return n, failure
	}
	return n, err
}

func (r *actionReader) Close() error { r.once.Do(func() { r.err = r.close() }); return r.err }

// actionReaderAt exposes io.ReaderAt for in-process enrichers when the backing
// ContentReader supports random access (e.g., local files or in-memory blobs).
type actionReaderAt struct {
	*actionReader
	cr *ContentReader
}

func (r *actionReaderAt) ReadAt(b []byte, off int64) (int, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.cr.readAt(b, off)
	if err != nil && r.ctx.Err() != nil {
		return n, r.ctx.Err()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		failure := sourceErr(r.ctx, err)
		r.record(failure)
		return n, failure
	}
	return n, err
}

// ResolveHistoryOpenPath returns the existing absolute local file or directory
// path backing a stored history item for host-owned Quick Open.
func (e *Engine) ResolveHistoryOpenPath(ctx context.Context, id HistoryID) (string, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if id == "" {
		return "", newErr(CodeInvalidArgument, "HistoryID is required")
	}
	src, lerr := e.loadHistoryContent(id)
	if lerr != nil {
		return "", lerr
	}
	defer e.cs.unref(src)
	p := resolveContentOpenPath(src)
	if p == "" {
		return "", newErr(CodeUnavailable, "source file or directory is not available on disk")
	}
	return filepath.Clean(p), nil
}

func resolveContentOpenPath(src *contentObj) string {
	if src == nil {
		return ""
	}
	src.treeMu.Lock()
	var treePath string
	if len(src.treePaths) > 0 {
		treePath = src.treePaths[0]
	}
	src.treeMu.Unlock()
	if treePath != "" && filepath.IsAbs(treePath) {
		return treePath
	}
	for _, p := range src.parts {
		if len(p.treeRoots) > 0 && filepath.IsAbs(p.treeRoots[0]) {
			return p.treeRoots[0]
		}
		if p.path != "" && filepath.IsAbs(p.path) {
			return p.path
		}
		if ps, ok := p.src.(PersistentFileSource); ok {
			if ref := ps.PersistentRef(); ref != "" && filepath.IsAbs(ref) {
				return ref
			}
		}
	}
	return ""
}
