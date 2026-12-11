package engine

import (
	"context"
	"crypto/sha256"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
)

// The private result cache precedes the public CommitContent API/durable sink.
// It owns metadata only; neither completed entries nor waiters retain content.
type submissionEntry struct {
	stage    string
	cancel   context.CancelFunc
	started  time.Time
	auditGen int64
	hash     [sha256.Size]byte
	done     chan struct{}
	item     ItemID
	history  HistoryID
	id       OperationID
	disp     SyncDisposition // set at commit; empty while processing or failed
	results  []BackendSubmissionResult
	syncErr  *Error        // only disp == SyncFailed
	effect   *ActionEffect // non-nil only for host-intent actions (e.g. open_url)
	err      *Error        // terminal failure before commit
	finished time.Time     // zero while processing; guarded by Engine.mu

	localOnly bool // final capture policy, published with done
}

// legacyErr maps the committed result back to the old SubmitContent contract:
// a commit that happened but sent nothing is still reported as an error there.
func (s *submissionEntry) legacyErr() *Error {
	switch {
	case s.err != nil:
		return cloneError(s.err)
	case s.disp == SyncQueued || s.disp == "":
		return nil
	case s.disp == SyncNoTargets:
		return newErr(CodeNoTargets, "no paired device is connected")
	case s.disp == SyncFailed:
		return cloneError(s.syncErr)
	}
	return newErr(CodeSyncDisabled, "sync is disabled for this content")
}

// result is a content-free snapshot. e.mu must be held unless entry.done is closed.
func (s *submissionEntry) result(id RequestID) SubmissionResult {
	r := SubmissionResult{Stage: s.stage, RequestID: id, Phase: SubmissionProcessing, ItemID: s.item}
	switch {
	case s.finished.IsZero():
	case s.err != nil:
		r.Phase, r.Error = SubmissionFailed, cloneError(s.err)
	default:
		r.Phase, r.HistoryID, r.SyncDisposition, r.OperationID, r.SyncError = SubmissionCommitted, s.history, s.disp, s.id, cloneError(s.syncErr)
		r.BackendResults = cloneResults(s.results)
	}
	return r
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

func (e *Engine) pruneSubmissionsLocked(now time.Time) {
	for id, entry := range e.submissions {
		if !entry.finished.IsZero() && now.Sub(entry.finished) >= e.res.SubmissionTTL {
			if entry.cancel != nil {
				entry.cancel()
			}
			delete(e.submissions, id)
		}
	}
}

func submissionHash(req SubmitRequest) [32]byte {
	var key string
	switch {
	case req.Origin == originAutomatic:
		return req.automaticHash
	case req.history != "":
		key = "history\x00" + string(req.history) + backendKey(req.BackendIDs) + deviceKey(req.DeviceIDs)
	case req.action != nil:
		key = "action\x00" + req.action.act.key() + "\x00" + string(req.action.source)
	default:
		key = "submit\x00" + string(req.LeaseID) + "\x00" + string(req.Origin) + backendKey(req.BackendIDs) + deviceKey(req.DeviceIDs)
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
func (e *Engine) startSubmissionLocked(lifetime context.Context, req SubmitRequest) (*submissionEntry, *Error) {
	if req.RequestID == "" {
		return nil, newErr(CodeInvalidArgument, "RequestID is required")
	}
	hash := submissionHash(req)
	now := time.Now()
	if old, err := e.findSubmissionLocked(req.RequestID, req.history, hash, now); old != nil || err != nil {
		if old != nil && old.cancel != nil && lifetime.Done() != nil && req.Origin != OriginClipboard {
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
		l := e.cs.leases[req.LeaseID]
		if l == nil {
			gone := e.cs.gone.has(string(req.LeaseID))
			e.cs.mu.Unlock()
			if e.foreign(string(req.LeaseID)) || gone {
				return nil, newErr(CodeResourceExpired, "the lease is no longer valid")
			}
			return nil, newErr(CodeNotFound, "no such lease")
		}
		c = l.c
		c.refs++
		e.cs.mu.Unlock()
	}
	if !e.makeSubmissionRoomLocked() {
		if c != nil {
			e.cs.unref(c)
		}
		return nil, newErr(CodeResourceExhausted, "too many submissions in progress")
	}
	entry := &submissionEntry{started: now, auditGen: e.auditGeneration(), hash: hash, item: ItemID(e.newID()), done: make(chan struct{})}
	if e.submissions == nil {
		e.submissions = make(map[RequestID]*submissionEntry)
	}
	e.submissions[req.RequestID] = entry
	e.submissionChangedLocked(req.RequestID)
	workCtx, cancel := submissionContext(e.runCtx, lifetime)
	entry.cancel = cancel
	e.opWG.Add(1)
	go e.runSubmission(workCtx, req, entry, c)
	return entry, nil
}

func (e *Engine) makeSubmissionRoomLocked() bool {
	if len(e.submissions) < e.res.MaxSubmissions {
		return true
	}
	var oldest RequestID
	for id, entry := range e.submissions {
		if !entry.finished.IsZero() && (oldest == "" || entry.finished.Before(e.submissions[oldest].finished)) {
			oldest = id
		}
	}
	if oldest == "" {
		return false
	}
	delete(e.submissions, oldest)
	return true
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
	e.pruneSubmissionsLocked(now)
	if old := e.submissions[id]; old != nil {
		if old.hash != hash {
			return nil, newErr(CodeConflict, "this RequestID was used for a different request")
		}
		return old, nil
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

func (e *Engine) runSubmission(ctx context.Context, req SubmitRequest, entry *submissionEntry, c *contentObj) {
	defer e.opWG.Done()
	defer func() {
		if entry.id == "" && entry.cancel != nil {
			entry.cancel()
		}
	}()
	ctx = e.inheritTrace(ctx, req.traceCtx)
	commitKind := diagnosticKind(c)
	origin := pipelineOrigin{kind: "explicit"}
	if req.Origin == OriginClipboard || req.Origin == originAutomatic {
		origin.kind = "local_system"
	}
	var rootEnd func(TraceSpanFinish)
	var actionCategory string
	actionEvidence := actionAudit{generation: entry.auditGen, started: entry.started}
	var actionEffect *ActionEffect
	var failure *Error
	switch {
	case req.action != nil:
		actionCategory = "external"
		if req.action.act.hostOwned || strings.HasPrefix(string(req.action.act.plugin.id), "builtin.") {
			actionCategory = "builtin"
		}
		ctx, rootEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.action"})
		origin = pipelineOrigin{kind: "action", pluginID: string(req.action.act.plugin.id)}
		c, actionEffect, failure = req.action.produce(ctx, e, &actionEvidence)
	case req.Origin == OriginClipboard:
		ctx, rootEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.observe", ContentKind: commitKind})
	}
	// Host-intent actions (e.g. open_url) do not commit a new history item or sync.
	if req.action != nil && actionEffect != nil && failure == nil {
		e.mu.Lock()
		if err := ctx.Err(); err != nil {
			failure = ctxErr(err)
		} else {
			failure = e.needRunningLocked()
		}
		if failure == nil {
			entry.item = ""
			entry.stage = "complete"
			entry.effect = actionEffect
			entry.finished = time.Now()
			e.submissionChangedLocked(req.RequestID)
		}
		e.mu.Unlock()
		if failure == nil {
			actionEvidence.finish(e, req.action, "", nil)
			outcome, code := diagnosticOutcome(nil)
			if rootEnd != nil {
				rootEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: commitKind, ActionCategory: actionCategory})
			}
			close(entry.done)
			e.productEvent(ctx, ProductEvent{Name: "action_completed", Result: string(outcome), Code: code, ActionCategory: actionCategory})
			e.diagnostic(ctx, DiagnosticRecord{Stage: "commit", Result: outcome, Backend: "none", ContentKind: commitKind, Code: code, Duration: time.Since(entry.started)})
			return
		}
	}
	var commitEnd func(TraceSpanFinish)
	if failure == nil {
		ctx, commitEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.commit", ContentKind: commitKind})
	}
	if failure == nil && req.history != "" {
		c, failure = e.loadHistoryContentFor(req.history, true)
	}
	if c != nil {
		commitKind = diagnosticKind(c)
	}
	if failure == nil && req.Origin == OriginClipboard && !req.localOnly && !req.userInitiated {
		req.localOnly = e.suppressClipboardEcho(ctx, c, entry.started)
	}
	var traceID, attemptID string
	if failure == nil {
		traceID, attemptID = e.auditStartSubmission(entry.auditGen, req, c)
	}
	var directoryOverLimit bool
	var directoryPreparationErr *Error
	if failure == nil && directoryReference(c) {
		e.mu.Lock()
		sy := e.settings.Value.Sync
		e.mu.Unlock()
		if req.Origin == OriginExplicit || (!req.localOnly && sy.Enabled && sy.Files && sy.Automatic && sy.Directories.Automatic) {
			prepared, err := e.prepareDirectory(ctx, c, entry)
			switch {
			case err != nil && wantsLAN(req, sy) && err.Code == CodeLimitExceeded:
				directoryPreparationErr = err
			case err != nil && req.Origin != OriginExplicit && ctx.Err() == nil:
				// Automatic preparation is independent of the local reference.
				// A rejected transfer still commits that reference to history.
				directoryOverLimit = err == errDirectoryCrossNetworkLimit
				directoryPreparationErr = err
			default:
				e.cs.unref(c)
				c = prepared
				failure = cloneError(err)
			}
		}
	}
	e.setSubmissionStage(entry, "processing")
	var processed *processedContent
	var guardReason string
	if failure == nil {
		if req.history != "" {
			processed = &processedContent{c: c, policy: pipelinePolicy{Sync: true}}
		} else {
			processed, failure = e.processContent(ctx, pipelineCaptured, c, origin)
		}
		if failure == nil && req.action != nil {
			processed.policy.Persist = true // the host applies the result through its history item
		}
		if failure == nil {
			processed.crossNetworkFileBlocked = directoryOverLimit
			processed.directoryPreparationErr = directoryPreparationErr
		}
		if failure == nil && req.history == "" {
			guardReason = e.auditRecordProcessing(traceID, processed.auditRecs, processed.policy)
		}
	}
	var prepared *preparedHistory
	if failure == nil {
		defer e.cs.unref(processed.c)
		if processed.policy.Persist {
			e.prepareCatchupCandidate(ctx, req, processed)
			prepared, failure = e.prepareHistory(ctx, processed)
		}
	}
	var id OperationID
	var disp SyncDisposition
	var results []BackendSubmissionResult
	var syncErr *Error
	var evictions []historyEviction
	historyID := req.history
	dispatch := &submissionDispatch{published: make(chan struct{})}
	var committedActionTrace string
	if failure == nil {
		id, disp, results, syncErr, failure = e.prepareDispatch(ctx, req, entry.hash, processed, traceID, attemptID, dispatch)
	}
	e.commitGate.RLock()
	if prepared != nil {
		e.publishMu.Lock()
		e.hist.mu.Lock()
	}
	e.mu.Lock()
	if failure == nil {
		if err := ctx.Err(); err != nil {
			failure = ctxErr(err)
		} else {
			failure = e.needRunningLocked()
		}
	}
	if failure == nil && prepared != nil {
		evictions, failure = e.commitPreparedHistoryLocked(ctx, processed, prepared, nil, false)
		if failure == nil {
			historyID = HistoryID(prepared.item.ID)
		}
	}
	dispatchFailure := failure
	if failure == nil && id != "" {
		current := e.settings.Value
		switch {
		case !current.Sync.Enabled:
			dispatchFailure = newErr(CodeSyncDisabled, "sync is paused")
			disp = SyncDisabled
			for i := range results {
				results[i].Disposition, results[i].Error = BackendDisabled, nil
			}
		case current.Sync != dispatch.settings.Sync || current.Limits != dispatch.settings.Limits ||
			!maps.Equal(current.BackendPolicies, dispatch.settings.BackendPolicies):
			dispatchFailure = retryable(newErr(CodeConflict, "sync policy changed during preparation"))
			disp, syncErr = SyncFailed, dispatchFailure
			for i := range results {
				if results[i].Disposition == BackendQueued {
					results[i].Disposition, results[i].Error = BackendFailed, cloneError(dispatchFailure)
				}
			}
		}
		if dispatchFailure != nil {
			id = ""
		}
	}
	if failure != nil {
		id, disp, results, syncErr = "", "", nil, nil
	}
	if id != "" {
		entry.stage = "sending"
	} else if failure != nil {
		entry.stage = "failed"
	} else {
		entry.stage = "complete"
	}
	entry.history, entry.localOnly = historyID, req.localOnly
	entry.id, entry.disp, entry.results, entry.syncErr, entry.err, entry.finished = id, disp, results, syncErr, cloneError(failure), time.Now()
	if historyID != "" && prepared != nil && failure == nil {
		e.publishHistoryLocked(historyID, evictions)
	}
	if op := e.ops.reqs[req.RequestID]; op != nil && op.unpublished {
		if dispatchFailure != nil {
			e.ops.drop(op)
		} else {
			op.op.HistoryID = historyID
			dispatch.targets = dispatch.host.pendingAudit
			dispatch.host.pendingAudit = nil
			op.unpublished = false
			e.operationChangedLocked(op)
		}
	}
	e.submissionChangedLocked(req.RequestID)
	e.mu.Unlock()
	if prepared != nil {
		e.hist.mu.Unlock()
		e.publishMu.Unlock()
	}
	e.commitGate.RUnlock()
	prepared.discard(e.hist.dir)
	if processed != nil {
		if req.history == "" {
			e.auditRecordCommit(traceID, historyID, processed.policy.Persist, failure, guardReason)
		}
		if req.action != nil && failure == nil && historyID != "" && traceID != "" {
			committedActionTrace = traceID
			e.audit.UpdateTrace(traceID, func(update *audit.TraceUpdate) {
				update.ParentTraceID = actionEvidence.sourceTrace
			})
		}
		if failure == nil && id == "" && (processed.policy.Persist || req.history != "") {
			if disp == SyncPolicyFilter && processed.crossNetworkFileBlocked {
				guardReason = audit.ReasonLargeFileAutoSyncBlocked
			}
			e.auditRecordSyncSkipped(traceID, attemptID, req, disp, syncErr, guardReason)
		}
	}
	if req.action != nil {
		actionFailure := failure
		if historyID != "" {
			// History commit establishes the local Action result independently of sync.
			actionFailure = nil
		}
		actionEvidence.finish(e, req.action, committedActionTrace, actionFailure)
	}
	outcome, code := diagnosticOutcome(failure)
	dispatch.finish(dispatchFailure)
	if historyID != "" && failure == nil {
		e.linkHistory(historyID, id, results)
		if prepared != nil {
			e.recordHistoryEvictions(entry.auditGen, evictions)
			e.enqueueCommitEnrichment(entry.auditGen, string(historyID), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
			e.notifyObservers(plugin.EventCommitted, string(historyID))
			if !req.suppressCue {
				e.publishCue(historyID, processed)
			}
		}
	}
	// The caller's wait includes Cue and trace completion.
	if commitEnd != nil {
		commitEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: commitKind})
	}
	if rootEnd != nil {
		rootEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: commitKind, ActionCategory: actionCategory})
	}
	close(entry.done)
	if req.action != nil {
		e.productEvent(ctx, ProductEvent{Name: "action_completed", Result: string(outcome), Code: code, ContentKind: commitKind, ActionCategory: actionCategory})
	} else if req.Origin == OriginExplicit && id == "" {
		result := string(outcome)
		if failure == nil {
			result = "skipped"
			if disp == SyncFailed {
				result = "failed"
				if syncErr != nil {
					code = syncErr.Code
				}
			}
		}
		e.productEvent(ctx, ProductEvent{Name: "manual_send_completed", Result: result, Code: code, ContentKind: commitKind})
	} else if req.Origin == OriginClipboard && failure == nil {
		e.productEvent(ctx, ProductEvent{Name: "daily_active"})
	}
	e.diagnostic(ctx, DiagnosticRecord{Stage: "commit", Result: outcome, Backend: "none", ContentKind: commitKind, Code: code, Duration: time.Since(entry.started)})
	if e.log != nil {
		if failure == nil {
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

func (e *Engine) submit(ctx context.Context, req SubmitRequest) (OperationID, error) {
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
	return e.commitSubmission(ctx, SubmitRequest{RequestID: req.RequestID, LeaseID: req.LeaseID, Origin: OriginExplicit, BackendIDs: ids, DeviceIDs: devs, localOnly: req.LocalOnly, suppressCue: req.SuppressCue}, req.CancelOnContext)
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
	return e.commitSubmission(ctx, SubmitRequest{
		RequestID: req.RequestID, LeaseID: handle.LeaseID, Origin: originAutomatic, automaticHash: hash,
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
	return e.commitSubmission(ctx, SubmitRequest{RequestID: req.RequestID, history: req.HistoryID, Origin: OriginExplicit, BackendIDs: ids, DeviceIDs: devs}, req.CancelOnContext)
}

func (e *Engine) commitSubmission(ctx context.Context, req SubmitRequest, cancelOnContext bool) (SubmissionResult, error) {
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
	return waitSubmissionResult(ctx, req.RequestID, entry)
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
	if e.closing {
		return SubmissionResult{}, errClosed
	}
	e.pruneSubmissionsLocked(time.Now())
	entry := e.submissions[id]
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
		for _, b := range e.syncBackends {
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
	entry := e.submissions[id]
	if entry == nil {
		return newErr(CodeNotFound, "submission not found")
	}
	if entry.cancel != nil {
		entry.cancel()
	}
	return nil
}
