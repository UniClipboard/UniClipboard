package engine

import (
	"context"
	"crypto/sha256"
	"sort"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
)

// submissionCommand is the private input shared by direct sends, clipboard
// observations, automatic captures, history sends, and actions.
type submissionCommand struct {
	requestID        RequestID
	leaseID          LeaseID
	origin           Origin
	backendIDs       []PluginID
	deviceIDs        []DeviceID
	restored         bool
	reconnectCatchup bool
	localOnly        bool
	userInitiated    bool
	suppressCue      bool
	automaticHash    [sha256.Size]byte
	history          HistoryID
	action           *actionRun
	traceCtx         context.Context
}

func deviceKey(ids []DeviceID) string {
	if ids == nil {
		return ""
	}
	s := "\x00devices"
	for _, id := range ids {
		s += "\x00" + string(id)
	}
	return s
}

func backendKey(ids []PluginID) string {
	if ids == nil {
		return ""
	}
	s := "\x00backends"
	for _, id := range ids {
		s += "\x00" + string(id)
	}
	return s
}

func cloneResults(rs []BackendSubmissionResult) []BackendSubmissionResult {
	if rs == nil {
		return nil
	}
	out := make([]BackendSubmissionResult, len(rs))
	for i, r := range rs {
		r.Error = cloneError(r.Error)
		out[i] = r
	}
	return out
}

func cloneError(err *Error) *Error {
	if err == nil {
		return nil
	}
	copy := *err
	return &copy
}

func submissionHash(req submissionCommand) [32]byte {
	var key string
	switch {
	case req.origin == originAutomatic:
		return req.automaticHash
	case req.history != "":
		key = "history\x00" + string(req.history) + backendKey(req.backendIDs) + deviceKey(req.deviceIDs)
	case req.action != nil:
		key = "action\x00" + req.action.act.key() + "\x00" + string(req.action.source)
	default:
		key = "submit\x00" + string(req.leaseID) + "\x00" + string(req.origin) + backendKey(req.backendIDs) + deviceKey(req.deviceIDs)
		if req.localOnly {
			key += "\x00local"
		}
		if req.userInitiated {
			key += "\x00user-initiated"
		}
		if req.suppressCue {
			key += "\x00nocue"
		}
	}
	return sha256.Sum256([]byte(key))
}

// startSubmissionLocked takes an independent reference before launching work.
// e.mu guards admission against Stop and WaitGroup.Wait. Callers never wait for
// callbacks while holding this lock (or the observation/application mutex).
func (e *Engine) startSubmissionLocked(lifetime context.Context, req submissionCommand) (*submissionEntry, *Error) {
	if req.requestID == "" {
		return nil, newErr(CodeInvalidArgument, "RequestID is required")
	}
	hash := submissionHash(req)
	now := time.Now()
	if old, err := e.findSubmissionLocked(req.requestID, req.history, hash, now); old != nil || err != nil {
		if old != nil && old.cancel != nil && lifetime.Done() != nil && req.origin != OriginClipboard {
			context.AfterFunc(lifetime, old.cancel)
		}
		return old, err
	}
	if err := lifetime.Err(); err != nil {
		return nil, ctxErr(err)
	}
	if err := e.needRunningLocked(); err != nil {
		return nil, err
	}
	// Validate before eviction so rejected input cannot displace a cached result.
	var c *contentObj // actions and history sends load content inside the submission
	if req.action == nil && req.history == "" {
		e.cs.mu.Lock()
		l := e.cs.leases[req.leaseID]
		if l == nil {
			gone := e.cs.gone.has(string(req.leaseID))
			e.cs.mu.Unlock()
			if e.foreign(string(req.leaseID)) || gone {
				return nil, newErr(CodeResourceExpired, "the lease is no longer valid")
			}
			return nil, newErr(CodeNotFound, "no such lease")
		}
		c = l.c
		e.cs.retainLocked(c)
		e.cs.mu.Unlock()
	}
	if !e.submissions.makeRoom(e.res.MaxSubmissions) {
		if c != nil {
			e.cs.unref(c)
		}
		return nil, newErr(CodeResourceExhausted, "too many submissions in progress")
	}
	entry := &submissionEntry{started: now, auditGen: e.auditGeneration(), hash: hash, item: ItemID(e.newID()), done: make(chan struct{})}
	e.submissions.add(req.requestID, entry)
	e.submissionChangedLocked(req.requestID)
	workCtx, cancel := submissionContext(e.lifecycle.runCtx, lifetime)
	entry.cancel = cancel
	e.lifecycle.opWG.Add(1)
	go e.runSubmission(workCtx, req, entry, c)
	return entry, nil
}

func submissionContext(engineCtx, lifetime context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(engineCtx)
	if lifetime == nil || lifetime.Done() == nil {
		return ctx, cancel
	}
	unlink := context.AfterFunc(lifetime, cancel)
	if lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() {
		unlink()
		cancel()
	}
}

func (e *Engine) findSubmissionLocked(id RequestID, history HistoryID, hash [sha256.Size]byte, now time.Time) (*submissionEntry, *Error) {
	e.submissions.prune(now, e.res.SubmissionTTL)
	if old, err := e.submissions.find(id, hash); old != nil || err != nil {
		return old, err
	}
	e.ops.prune(now, e.res.OperationTTL)
	if old := e.ops.reqs[id]; old != nil {
		if old.op.Kind != OperationSend || old.hash != hash {
			return nil, newErr(CodeConflict, "this RequestID was used for a different request")
		}
		entry := &submissionEntry{hash: hash, history: history, id: old.op.ID, disp: SyncQueued, done: make(chan struct{}), finished: now}
		close(entry.done)
		return entry, nil
	}
	return nil, nil
}

func (e *Engine) runSubmission(ctx context.Context, req submissionCommand, entry *submissionEntry, c *contentObj) {
	defer e.lifecycle.opWG.Done()
	defer func() {
		if entry.id == "" && entry.cancel != nil {
			entry.cancel()
		}
	}()
	run := submissionRun{
		req: req, entry: entry, kind: diagnosticKind(c), historyID: req.history,
		actionEvidence: actionAudit{generation: entry.auditGen, started: entry.started},
	}
	ctx = e.inheritTrace(ctx, req.traceCtx)
	ctx, origin, c, effect := run.start(ctx, e, c)
	if effect != nil && run.failure == nil && run.publishEffect(ctx, e, effect) {
		return
	}
	ctx, c = run.load(ctx, e, c)
	processed := run.process(ctx, e, c, origin)
	var prepared *preparedHistory
	if run.failure == nil {
		defer e.cs.unref(processed.c)
		if processed.policy.Persist {
			e.prepareCatchupCandidate(ctx, run.req, processed)
			prepared, run.failure = e.prepareHistory(ctx, processed)
		}
	}
	dispatch := &submissionDispatch{published: make(chan struct{})}
	if run.failure == nil {
		run.id, run.disp, run.results, run.syncErr, run.failure = e.prepareDispatch(
			ctx, run.req, entry.hash, processed, run.traceID, run.attemptID, dispatch,
		)
	}
	dispatchFailure, evictions := run.publish(ctx, e, processed, prepared, dispatch)
	prepared.discard(e.hist.dir)
	run.auditResult(e, processed)
	dispatch.finish(dispatchFailure)
	run.afterCommit(e, processed, prepared, evictions)
	run.report(ctx, e)
}

// submissionRun holds the inputs and intermediate results of one admitted job.
// The registry's entry exposes the result to callers only at publication.
type submissionRun struct {
	req     submissionCommand
	entry   *submissionEntry
	failure *Error

	kind           DiagnosticContentKind
	rootEnd        func(TraceSpanFinish)
	commitEnd      func(TraceSpanFinish)
	actionCategory string
	actionEvidence actionAudit
	traceID        string
	attemptID      string
	guardReason    string

	historyID HistoryID
	id        OperationID
	disp      SyncDisposition
	results   []BackendSubmissionResult
	syncErr   *Error
}

func (r *submissionRun) start(ctx context.Context, e *Engine, c *contentObj) (context.Context, pipelineOrigin, *contentObj, *ActionEffect) {
	req := r.req
	origin := pipelineOrigin{kind: "explicit"}
	if req.origin == OriginClipboard || req.origin == originAutomatic {
		origin.kind = "local_system"
	}
	switch {
	case req.action != nil:
		r.actionCategory = "external"
		if req.action.act.hostOwned || strings.HasPrefix(string(req.action.act.plugin.id), "builtin.") {
			r.actionCategory = "builtin"
		}
		ctx, r.rootEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.action"})
		origin = pipelineOrigin{kind: "action", pluginID: string(req.action.act.plugin.id)}
		var effect *ActionEffect
		c, effect, r.failure = req.action.produce(ctx, e, &r.actionEvidence)
		return ctx, origin, c, effect
	case req.origin == OriginClipboard:
		ctx, r.rootEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.observe", ContentKind: r.kind})
	}
	return ctx, origin, c, nil
}

// publishEffect completes a host-intent action without starting a history or send commit.
func (r *submissionRun) publishEffect(ctx context.Context, e *Engine, effect *ActionEffect) bool {
	e.mu.Lock()
	if err := ctx.Err(); err != nil {
		r.failure = ctxErr(err)
	} else {
		r.failure = e.needRunningLocked()
	}
	if r.failure == nil {
		r.entry.completeEffect(effect)
		e.submissionChangedLocked(r.req.requestID)
	}
	e.mu.Unlock()
	if r.failure != nil {
		return false
	}
	r.actionEvidence.finish(e, r.req.action, "", nil)
	outcome, code := diagnosticOutcome(nil)
	if r.rootEnd != nil {
		r.rootEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: r.kind, ActionCategory: r.actionCategory})
	}
	close(r.entry.done)
	e.productEvent(ctx, ProductEvent{Name: "action_completed", Result: string(outcome), Code: code, ActionCategory: r.actionCategory})
	e.diagnostic(ctx, DiagnosticRecord{Stage: "commit", Result: outcome, Backend: "none", ContentKind: r.kind, Code: code, Duration: time.Since(r.entry.started)})
	return true
}

func (r *submissionRun) load(ctx context.Context, e *Engine, c *contentObj) (context.Context, *contentObj) {
	if r.failure == nil {
		ctx, r.commitEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.commit", ContentKind: r.kind})
		if r.req.history != "" {
			c, r.failure = e.loadHistoryContentFor(r.req.history, true)
		}
	}
	if c != nil {
		r.kind = diagnosticKind(c)
	}
	if r.failure == nil {
		if r.req.origin == OriginClipboard && !r.req.localOnly && !r.req.userInitiated {
			r.req.localOnly = e.suppressClipboardEcho(ctx, c, r.entry.started)
		}
		r.traceID, r.attemptID = e.auditStartSubmission(r.entry.auditGen, r.req, c)
	}
	return ctx, c
}

func (r *submissionRun) process(ctx context.Context, e *Engine, c *contentObj, origin pipelineOrigin) *processedContent {
	var directoryOverLimit bool
	var directoryPreparationErr *Error
	if r.failure == nil && directoryReference(c) {
		e.mu.Lock()
		sy := e.settings.value.Sync
		e.mu.Unlock()
		if r.req.origin == OriginExplicit || (!r.req.localOnly && sy.Enabled && sy.Files && sy.Automatic && sy.Directories.Automatic) {
			prepared, err := e.prepareDirectory(ctx, c, r.entry)
			switch {
			case err != nil && wantsLAN(r.req, sy) && err.Code == CodeLimitExceeded:
				directoryPreparationErr = err
			case err != nil && r.req.origin != OriginExplicit && ctx.Err() == nil:
				// Automatic preparation is independent of the local reference.
				// A rejected transfer still commits that reference to history.
				directoryOverLimit = err == errDirectoryCrossNetworkLimit
				directoryPreparationErr = err
			default:
				e.cs.unref(c)
				c, r.failure = prepared, cloneError(err)
			}
		}
	}
	e.setSubmissionStage(r.entry, "processing")
	if r.failure != nil {
		return nil
	}
	if r.req.history != "" {
		return &processedContent{c: c, policy: pipelinePolicy{Sync: true}, crossNetworkFileBlocked: directoryOverLimit, directoryPreparationErr: directoryPreparationErr}
	}
	processed, failure := e.processContent(ctx, pipelineCaptured, c, origin)
	r.failure = failure
	if failure != nil {
		return processed
	}
	if r.req.action != nil {
		processed.policy.Persist = true // the host applies the result through its history item
	}
	processed.crossNetworkFileBlocked = directoryOverLimit
	processed.directoryPreparationErr = directoryPreparationErr
	r.guardReason = e.auditRecordProcessing(r.traceID, processed.auditRecs, processed.policy)
	return processed
}

func (r *submissionRun) publish(ctx context.Context, e *Engine, processed *processedContent, prepared *preparedHistory, dispatch *submissionDispatch) (*Error, []historyEviction) {
	e.commitGate.RLock()
	defer e.commitGate.RUnlock()
	if prepared != nil {
		e.publishMu.Lock()
		defer e.publishMu.Unlock()
		e.hist.mu.Lock()
		defer e.hist.mu.Unlock()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.failure == nil {
		if err := ctx.Err(); err != nil {
			r.failure = ctxErr(err)
		} else {
			r.failure = e.needRunningLocked()
		}
	}
	var evictions []historyEviction
	if r.failure == nil && prepared != nil {
		evictions, r.failure = e.commitPreparedHistoryLocked(ctx, processed, prepared, nil, false)
		if r.failure == nil {
			r.historyID = HistoryID(prepared.item.ID)
		}
	}
	dispatchFailure := r.failure
	if r.failure != nil {
		r.id, r.disp, r.results, r.syncErr = "", "", nil, nil
	} else if r.id != "" {
		r.disp, r.syncErr, dispatchFailure = dispatch.validatePolicy(e.settings.value, r.disp, r.results, r.syncErr)
		if dispatchFailure != nil {
			r.id = ""
		}
	}
	r.entry.complete(r.historyID, r.req.localOnly, r.id, r.disp, r.results, r.syncErr, r.failure)
	if r.historyID != "" && prepared != nil && r.failure == nil {
		e.publishHistoryLocked(r.historyID, evictions)
	}
	dispatch.publishLocked(e, r.req.requestID, r.historyID, dispatchFailure)
	e.submissionChangedLocked(r.req.requestID)
	return dispatchFailure, evictions
}

func (r *submissionRun) auditResult(e *Engine, processed *processedContent) {
	var committedActionTrace string
	if processed != nil {
		if r.req.history == "" {
			e.auditRecordCommit(r.traceID, r.historyID, processed.policy.Persist, r.failure, r.guardReason)
		}
		if r.req.action != nil && r.failure == nil && r.historyID != "" && r.traceID != "" {
			committedActionTrace = r.traceID
			e.audit.UpdateTrace(r.traceID, func(update *audit.TraceUpdate) {
				update.ParentTraceID = r.actionEvidence.sourceTrace
			})
		}
		if r.failure == nil && r.id == "" && (processed.policy.Persist || r.req.history != "") {
			if r.disp == SyncPolicyFilter && processed.crossNetworkFileBlocked {
				r.guardReason = audit.ReasonLargeFileAutoSyncBlocked
			}
			e.auditRecordSyncSkipped(r.traceID, r.attemptID, r.req, r.disp, r.syncErr, r.guardReason)
		}
	}
	if r.req.action != nil {
		actionFailure := r.failure
		if r.historyID != "" {
			// History commit establishes the local Action result independently of sync.
			actionFailure = nil
		}
		r.actionEvidence.finish(e, r.req.action, committedActionTrace, actionFailure)
	}
}

func (r *submissionRun) afterCommit(e *Engine, processed *processedContent, prepared *preparedHistory, evictions []historyEviction) {
	if r.historyID == "" || r.failure != nil {
		return
	}
	e.linkHistory(r.historyID, r.id, r.results)
	if prepared != nil {
		e.recordHistoryEvictions(r.entry.auditGen, evictions)
		e.enqueueCommitEnrichment(r.entry.auditGen, string(r.historyID), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
		e.notifyObservers(plugin.EventCommitted, string(r.historyID))
		if !r.req.suppressCue {
			e.publishCue(r.historyID, processed)
		}
	}
}

func (r *submissionRun) report(ctx context.Context, e *Engine) {
	outcome, code := diagnosticOutcome(r.failure)
	// The caller's wait includes Cue and trace completion.
	if r.commitEnd != nil {
		r.commitEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: r.kind})
	}
	if r.rootEnd != nil {
		r.rootEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: r.kind, ActionCategory: r.actionCategory})
	}
	close(r.entry.done)
	switch {
	case r.req.action != nil:
		e.productEvent(ctx, ProductEvent{Name: "action_completed", Result: string(outcome), Code: code, ContentKind: r.kind, ActionCategory: r.actionCategory})
	case r.req.origin == OriginExplicit && r.id == "":
		result := string(outcome)
		if r.failure == nil {
			result = "skipped"
			if r.disp == SyncFailed {
				result = "failed"
				if r.syncErr != nil {
					code = r.syncErr.Code
				}
			}
		}
		e.productEvent(ctx, ProductEvent{Name: "manual_send_completed", Result: result, Code: code, ContentKind: r.kind})
	case r.req.origin == OriginClipboard && r.failure == nil:
		e.productEvent(ctx, ProductEvent{Name: "daily_active"})
	}
	e.diagnostic(ctx, DiagnosticRecord{Stage: "commit", Result: outcome, Backend: "none", ContentKind: r.kind, Code: code, Duration: time.Since(r.entry.started)})
	if e.log != nil {
		if r.failure == nil {
			e.log.DebugContext(ctx, "pipeline.completed", "stage", "commit", "result", "succeeded")
		} else {
			e.log.WarnContext(ctx, "pipeline.failed", "stage", "commit", "code", string(code))
		}
	}
}

func waitSubmission(ctx context.Context, entry *submissionEntry) (OperationID, error) {
	select {
	case <-entry.done:
		if err := entry.legacyErr(); err != nil {
			return entry.id, err
		}
		return entry.id, nil
	case <-ctx.Done():
		return "", ctxErr(ctx.Err())
	}
}

func (e *Engine) submit(ctx context.Context, req submissionCommand) (OperationID, error) {
	req.traceCtx = e.inheritTrace(context.Background(), ctx)
	e.mu.Lock()
	entry, err := e.startSubmissionLocked(context.Background(), req)
	e.mu.Unlock()
	if err != nil {
		return "", err
	}
	return waitSubmission(ctx, entry)
}

// CommitContent processes leased content and reports the commit and the sync
// decision separately. Without devices, backends or sync, the content is
// still processed and committed; only SyncDisposition says nothing was sent.
// A caller timeout says nothing about the work: retry with the same RequestID.
func (e *Engine) CommitContent(ctx context.Context, req CommitRequest) (SubmissionResult, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return SubmissionResult{}, gerr
	}
	defer release()
	if !validExternalSubmissionID(req.RequestID) {
		return SubmissionResult{}, newErr(CodeInvalidArgument, "invalid submission RequestID")
	}
	if req.WritebackGuard != nil {
		return SubmissionResult{}, newErr(CodeUnsupported, "automatic writeback is not implemented")
	}
	if req.LocalOnly && (req.BackendIDs != nil || req.DeviceIDs != nil) {
		return SubmissionResult{}, newErr(CodeInvalidArgument, "local-only commit cannot select sync targets")
	}
	ids, ierr := e.normalizeBackendIDs(req.BackendIDs)
	if ierr != nil {
		return SubmissionResult{}, ierr
	}
	devs, derr := e.normalizeDeviceIDs(req.DeviceIDs, false)
	if derr != nil {
		return SubmissionResult{}, derr
	}
	return e.commitSubmission(ctx, submissionCommand{requestID: req.RequestID, leaseID: req.LeaseID, origin: OriginExplicit, backendIDs: ids, deviceIDs: devs, localOnly: req.LocalOnly, suppressCue: req.SuppressCue}, req.CancelOnContext)
}

// CommitAutomaticText processes a host capture without changing clipboard state.
// Automatic sync, processing and history policy apply to the leased text.
func (e *Engine) CommitAutomaticText(ctx context.Context, req AutomaticTextRequest) (SubmissionResult, error) {
	release, err := e.enter(ctx)
	if err != nil {
		return SubmissionResult{}, err
	}
	defer release()
	if !validExternalSubmissionID(req.RequestID) || req.Text == "" {
		return SubmissionResult{}, newErr(CodeInvalidArgument, "automatic text capture requires a RequestID and text")
	}
	hash := sha256.Sum256([]byte("automatic\x00" + req.Text))
	e.mu.Lock()
	entry, err := e.findSubmissionLocked(req.RequestID, "", hash, time.Now())
	e.mu.Unlock()
	if err != nil {
		return SubmissionResult{}, err
	}
	if entry != nil {
		return waitSubmissionResult(ctx, req.RequestID, entry)
	}
	handle, importErr := e.importContent(ctx, ContentInput{Representations: []RepresentationInput{
		{MIME: MimeText, Size: int64(len(req.Text)), Reader: strings.NewReader(req.Text)},
	}})
	if importErr != nil {
		return SubmissionResult{}, importErr
	}
	defer func() { _ = e.releaseContent(handle.LeaseID) }()
	return e.commitSubmission(ctx, submissionCommand{
		requestID: req.RequestID, leaseID: handle.LeaseID, origin: originAutomatic, automaticHash: hash,
	}, false)
}

// SendHistory sends an existing history record without creating another record
// or running its processors again. Normal sync policy and target checks apply.
func (e *Engine) SendHistory(ctx context.Context, req SendHistoryRequest) (SubmissionResult, error) {
	release, err := e.enter(ctx)
	if err != nil {
		return SubmissionResult{}, err
	}
	defer release()
	if !validExternalSubmissionID(req.RequestID) || req.HistoryID == "" || len(req.DeviceIDs) == 0 {
		return SubmissionResult{}, newErr(CodeInvalidArgument, "history send requires a RequestID, a HistoryID and selected devices")
	}
	ids, err := e.normalizeBackendIDs(req.BackendIDs)
	if err != nil {
		return SubmissionResult{}, err
	}
	devs, err := e.normalizeDeviceIDs(req.DeviceIDs, true)
	if err != nil {
		return SubmissionResult{}, err
	}
	return e.commitSubmission(ctx, submissionCommand{requestID: req.RequestID, history: req.HistoryID, origin: OriginExplicit, backendIDs: ids, deviceIDs: devs}, req.CancelOnContext)
}

func (e *Engine) commitSubmission(ctx context.Context, req submissionCommand, cancelOnContext bool) (SubmissionResult, error) {
	req.traceCtx = e.inheritTrace(context.Background(), ctx)
	lifetime := context.Background()
	if cancelOnContext {
		lifetime = ctx
	}
	e.mu.Lock()
	entry, err := e.startSubmissionLocked(lifetime, req)
	e.mu.Unlock()
	if err != nil {
		return SubmissionResult{}, err
	}
	return waitSubmissionResult(ctx, req.requestID, entry)
}

func waitSubmissionResult(ctx context.Context, id RequestID, entry *submissionEntry) (SubmissionResult, error) {
	select {
	case <-entry.done:
		r := entry.result(id)
		if r.Error != nil {
			return r, cloneError(r.Error)
		}
		return r, nil
	case <-ctx.Done():
		return SubmissionResult{}, ctxErr(ctx.Err())
	}
}

// GetSubmission returns the retained result of an accepted request. Unknown
// or evicted requests are not_found; it never starts or retries work.
func (e *Engine) GetSubmission(ctx context.Context, id RequestID) (SubmissionResult, error) {
	if err := ctx.Err(); err != nil {
		return SubmissionResult{}, ctxErr(err)
	}
	if !validExternalSubmissionID(id) {
		return SubmissionResult{}, newErr(CodeInvalidArgument, "invalid submission RequestID")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lifecycle.closing {
		return SubmissionResult{}, errClosed
	}
	e.submissions.prune(time.Now(), e.res.SubmissionTTL)
	entry := e.submissions.get(id)
	if entry == nil {
		return SubmissionResult{}, newErr(CodeNotFound, "no such submission (it may have expired)")
	}
	return entry.result(id), nil
}

// normalizeDeviceIDs validates an explicit device selection: nil means every
// device, an empty list is an error, unknown, revoked or repeated IDs are errors.
func (e *Engine) normalizeDeviceIDs(ids []DeviceID, trusted bool) ([]DeviceID, *Error) {
	if ids == nil {
		return nil, nil
	}
	if len(ids) == 0 {
		return nil, newErr(CodeInvalidArgument, "DeviceIDs must be omitted or non-empty")
	}
	out := append([]DeviceID(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, id := range out {
		if i > 0 && out[i-1] == id {
			return nil, newErr(CodeInvalidArgument, "DeviceIDs has a repeated ID")
		}
		device, err := e.loadDevice(string(id))
		if err != nil {
			return nil, newErr(CodeInvalidArgument, "unknown device")
		}
		if trusted && device.Trust != DeviceTrustTrusted {
			return nil, newErr(CodeInvalidArgument, "device is not paired")
		}
	}
	return out, nil
}

// normalizeBackendIDs validates an explicit backend selection: nil means all
// backends, an empty list is an error, unknown or repeated IDs are errors.
func (e *Engine) normalizeBackendIDs(ids []PluginID) ([]PluginID, *Error) {
	if ids == nil {
		return nil, nil
	}
	if len(ids) == 0 {
		return nil, newErr(CodeInvalidArgument, "BackendIDs must be omitted or non-empty")
	}
	out := append([]PluginID(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, id := range out {
		if i > 0 && out[i-1] == id {
			return nil, newErr(CodeInvalidArgument, "BackendIDs has a repeated ID")
		}
		known := false
		for _, b := range e.pluginRegistry.syncBackends {
			known = known || b.ID() == id
		}
		if !known {
			return nil, newErr(CodeInvalidArgument, "unknown sync backend")
		}
	}
	return out, nil
}

func (e *Engine) setSubmissionStage(entry *submissionEntry, stage string) {
	e.mu.Lock()
	entry.stage = stage
	e.mu.Unlock()
}
func (e *Engine) CancelSubmission(ctx context.Context, id RequestID) error {
	if err := ctx.Err(); err != nil {
		return ctxErr(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	entry := e.submissions.get(id)
	if entry == nil {
		return newErr(CodeNotFound, "submission not found")
	}
	if entry.cancel != nil {
		entry.cancel()
	}
	return nil
}
