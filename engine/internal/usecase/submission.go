package usecase

import (
	"context"
	"crypto/sha256"
	"maps"
	"slices"
	"strings"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
)

// A submission owns the published snapshot. Its worker may still be
// delivering notifications after publication and before done closes.
type submissionEntry struct {
	SubmissionResult
	done      chan struct{}
	cancel    context.CancelFunc
	effect    *ActionEffect
	localOnly bool
}

// legacyErr maps the committed result back to the old SubmitContent contract:
// a commit that happened but sent nothing is still reported as an error there.
func (s *submissionEntry) legacyErr() *fault.Error {
	switch {
	case s.Error != nil:
		return cloneError(s.Error)
	case s.SyncDisposition == SyncQueued || s.SyncDisposition == "":
		return nil
	case s.SyncDisposition == SyncNoTargets:
		return fault.New(fault.NoTargets, "no paired device is connected")
	case s.SyncDisposition == SyncFailed:
		return cloneError(s.SyncError)
	}
	return fault.New(fault.SyncDisabled, "sync is disabled for this content")
}

// snapshot is read under Node.mu or after done closes.
func (s *submissionEntry) snapshot() SubmissionResult {
	r := s.SubmissionResult
	r.Error, r.SyncError = cloneError(r.Error), cloneError(r.SyncError)
	r.BackendResults = slices.Clone(r.BackendResults)
	for i := range r.BackendResults {
		r.BackendResults[i].Error = cloneError(r.BackendResults[i].Error)
	}
	return r
}

func cloneError(err *fault.Error) *fault.Error {
	if err == nil {
		return nil
	}
	cloned := *err
	return &cloned
}

func submissionHash(req SubmitRequest) [sha256.Size]byte {
	switch {
	case req.Origin == originAutomatic:
		return req.automaticHash
	case req.action != nil:
		return submission.Action(req.action.act.key(), string(req.action.source))
	case req.history != "":
		return submission.Send(string(req.history), "history", req.BackendIDs, req.DeviceIDs, false, false, false)
	default:
		return submission.Send(string(req.LeaseID), string(req.Origin), req.BackendIDs, req.DeviceIDs, req.localOnly, req.userInitiated, req.suppressCue)
	}
}

// Waiting always observes the caller context. Only an explicit opt-in
// extends it to admitted work, including targets that outlive the call.
func submissionLifetime(ctx context.Context, cancelOnContext bool) context.Context {
	if cancelOnContext {
		return ctx
	}
	return context.Background()
}

// Admission, request ownership and worker registration are atomic with Stop.
func (e *Node) admitSubmissionLocked(lifetime context.Context, req SubmitRequest, checkTargets bool) (*submissionEntry, *fault.Error) {
	key := operations.Key{Kind: string(OperationSend), Digest: submissionHash(req)}
	now := time.Now()
	if old, err := e.findSubmissionLocked(req.RequestID, req.history, key, now); old != nil || err != nil {
		if old != nil && old.cancel != nil && lifetime.Done() != nil && req.Origin != OriginClipboard {
			context.AfterFunc(lifetime, old.cancel)
		}
		return old, err
	}
	if err := lifetime.Err(); err != nil {
		return nil, fault.Context(err)
	}
	if checkTargets {
		if err := e.validateTargetsLocked(req); err != nil {
			return nil, err
		}
	}
	if err := e.needRunningLocked(); err != nil {
		return nil, err
	}
	// Acquire the input before displacing any retained result.
	var c *content.Object
	if req.action == nil && req.history == "" {
		var err *fault.Error
		c, err = e.cs.Lookup(req.LeaseID, true)
		if err != nil {
			return nil, err
		}
		if c == nil {
			return nil, fault.New(fault.ResourceExpired, "the lease is no longer valid")
		}
	}
	entry, err := e.ops.AdmitResult(req.RequestID, key)
	if err != nil {
		if c != nil {
			e.cs.Drop(c)
		}
		return nil, err
	}
	trace := submissionTrace{action: actionAudit{generation: e.auditGeneration(), started: now}}
	entry.SubmissionResult = SubmissionResult{RequestID: req.RequestID, Phase: SubmissionProcessing, ItemID: ItemID(e.instance.Next())}
	entry.done = make(chan struct{})
	workCtx, cancel := submissionContext(e.lifetime.Run(), lifetime)
	entry.cancel = cancel
	e.submissionChangedLocked(req.RequestID)
	e.lifetime.Workers.Add(1)
	go e.runSubmission(workCtx, req, entry, c, trace)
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

func (e *Node) findSubmissionLocked(id RequestID, history HistoryID, key operations.Key, now time.Time) (*submissionEntry, *fault.Error) {
	entry, op, err := e.ops.Match(id, key, now)
	if entry != nil || op == "" || err != nil {
		return entry, err
	}
	// Only the operation is retained. Replay its ID without readmitting
	// the request, extending the TTL or recreating the result cache entry.
	entry = &submissionEntry{done: make(chan struct{})}
	entry.SubmissionResult = SubmissionResult{RequestID: id, HistoryID: history, Phase: SubmissionCommitted, OperationID: op, SyncDisposition: SyncQueued}
	close(entry.done)
	return entry, nil
}

type preparedSubmission struct {
	content  *processedContent
	history  *preparedHistory
	effect   *ActionEffect
	dispatch *submissionDispatch
	result   SubmissionResult
}

type submissionTrace struct {
	rootEnd, commitEnd func(TraceSpanFinish)
	kind               DiagnosticContentKind
	actionCategory     string
	action             actionAudit
	traceID, attemptID string
	guardReason        string
}

func (e *Node) runSubmission(ctx context.Context, req SubmitRequest, entry *submissionEntry, input *content.Object, trace submissionTrace) {
	defer e.lifetime.Workers.Done()
	ctx = e.inheritTrace(ctx, req.traceCtx)
	trace.rootEnd, trace.commitEnd = observability.NoopTraceEnd, observability.NoopTraceEnd
	trace.kind = diagnosticKind(input)
	var prepared preparedSubmission
	prepared.result = SubmissionResult{RequestID: req.RequestID, Phase: SubmissionCommitted, Stage: "complete", HistoryID: req.history}
	var failure *fault.Error
	switch {
	case req.action != nil:
		trace.actionCategory = "external"
		if req.action.act.hostOwned || strings.HasPrefix(string(req.action.act.plugin.ID), "builtin.") {
			trace.actionCategory = "builtin"
		}
		ctx, trace.rootEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.action"})
		input, prepared.effect, failure = req.action.produce(ctx, e, &trace.action)
	case req.Origin == OriginClipboard:
		ctx, trace.rootEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.observe", ContentKind: trace.kind})
	}
	// A host intent has the same publication and completion rules, but no
	// content, commit span, history transaction or network work.
	if failure == nil && prepared.effect == nil {
		ctx, trace.commitEnd = e.startSpan(ctx, TraceSpanSpec{Name: "unic.commit", ContentKind: trace.kind})
		failure = e.prepareSubmission(ctx, &req, entry, input, &prepared, &trace)
	}
	evictions, dispatchErr := e.publishSubmission(ctx, req, entry, &prepared, failure)
	if entry.OperationID == "" {
		defer entry.cancel()
	}
	prepared.history.Discard(e.hist.Dir)
	e.recordSubmission(req, entry, prepared.content, &trace)
	if prepared.dispatch != nil {
		prepared.dispatch.finish(dispatchErr)
	}
	if entry.HistoryID != "" {
		e.linkHistory(entry.HistoryID, entry.OperationID, entry.BackendResults)
		if prepared.history != nil {
			e.recordHistoryEvictions(trace.action.generation, evictions)
			e.enqueueCommitEnrichment(trace.action.generation, string(entry.HistoryID), prepared.history.Item.Kind, prepared.content.policy.Tags)
			e.notifyObservers(plugin.EventCommitted, string(entry.HistoryID))
			if !req.suppressCue {
				e.publishCue(entry.HistoryID, prepared.content)
			}
		}
	}
	if prepared.content != nil {
		e.cs.Drop(prepared.content.c)
	}
	e.completeSubmission(ctx, req, entry, &trace)
}

// prepareSubmission consumes the input reference. Once processing succeeds
// the worker owns the result even if staging or dispatch preparation fails.
func (e *Node) prepareSubmission(ctx context.Context, req *SubmitRequest, entry *submissionEntry, input *content.Object, p *preparedSubmission, trace *submissionTrace) *fault.Error {
	var err *fault.Error
	if req.history != "" {
		input, err = e.hist.LoadContent(string(req.history), true)
		if err != nil {
			return err
		}
	}
	if req.history != "" || req.action != nil {
		trace.kind = diagnosticKind(input)
	}
	if req.Origin == OriginClipboard && !req.localOnly && !req.userInitiated {
		req.localOnly = e.suppressClipboardEcho(ctx, input, trace.action.started)
	}
	trace.traceID, trace.attemptID = e.auditStartSubmission(trace.action.generation, *req, input)
	p.content, err = e.processSubmission(ctx, *req, entry, input)
	if err != nil {
		return err
	}
	if req.history == "" {
		trace.guardReason = e.auditRecordProcessing(trace.traceID, p.content.auditRecs, p.content.policy)
	}
	if p.content.policy.Persist {
		e.prepareCatchupCandidate(ctx, *req, p.content)
		p.history, err = e.prepareHistory(ctx, p.content)
		if err != nil {
			return err
		}
	}
	p.dispatch = &submissionDispatch{published: make(chan struct{})}
	d := &p.result
	d.ItemID = entry.ItemID
	if p.history != nil {
		d.HistoryID = HistoryID(p.history.Item.ID)
	}
	d.OperationID, d.SyncDisposition, d.BackendResults, d.SyncError, err = e.prepareDispatch(ctx, *req, p.content, trace.traceID, trace.attemptID, p.dispatch)
	return err
}

func (e *Node) processSubmission(ctx context.Context, req SubmitRequest, entry *submissionEntry, c *content.Object) (*processedContent, *fault.Error) {
	var transferErr *fault.Error
	if content.DirectoryReference(c) {
		e.lifetime.Lock()
		sy := e.settings.Sync
		e.lifetime.Unlock()
		automatic := automaticDirectory(req.localOnly, sy)
		if req.Origin == OriginExplicit || automatic {
			snapshot, err := e.prepareDirectory(ctx, c, entry)
			switch {
			case err == nil:
				e.cs.Drop(c)
				c = snapshot
			case wantsLAN(req, sy) && err.Code == fault.LimitExceeded, req.Origin != OriginExplicit && ctx.Err() == nil:
				// Keep the original reference for LAN or local automatic history.
				transferErr = err
			default:
				e.cs.Drop(c)
				return nil, err
			}
		}
	}
	e.setSubmissionStage(entry, "processing")
	if req.history != "" {
		return &processedContent{c: c, policy: pipelinePolicy{Sync: true}, directoryPreparationErr: transferErr}, nil
	}
	origin := pipelineOrigin{kind: "explicit"}
	switch {
	case req.action != nil:
		origin = pipelineOrigin{kind: "action", pluginID: string(req.action.act.plugin.ID)}
	case req.Origin == OriginClipboard || req.Origin == originAutomatic:
		origin.kind = "local_system"
	}
	pc, err := e.processContent(ctx, pipelineCaptured, c, origin)
	if err != nil {
		return nil, err
	}
	if req.action != nil {
		pc.policy.Persist = true
	}
	pc.crossNetworkFileBlocked = req.Origin != OriginExplicit && transferErr == errDirectoryCrossNetworkLimit
	pc.directoryPreparationErr = transferErr
	return pc, nil
}

// Dispatch preparation and publication both check authority. A successful
// check before offering targets cannot authorize a later commit.
func (e *Node) checkSubmissionLocked(ctx context.Context) *fault.Error {
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	return e.needRunningLocked()
}

// publishSubmission is the only visible transition out of processing.
// Acquire all four locks in publication order. The durable transaction is
// irreversible: cancellation after it may stop dispatch but cannot undo it.
func (e *Node) publishSubmission(ctx context.Context, req SubmitRequest, entry *submissionEntry, p *preparedSubmission, failure *fault.Error) ([]historyEviction, *fault.Error) {
	e.lifetime.Commits.RLock()
	defer e.lifetime.Commits.RUnlock()
	if p.history != nil {
		defer e.hist.BeginPublication()()
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()

	var evictions []historyEviction
	if failure == nil {
		failure = e.checkSubmissionLocked(ctx)
	}
	if failure == nil && p.history != nil {
		evictions, failure = e.commitPreparedHistoryLocked(ctx, p.content, p.history, nil, false)
	}
	// A failed commit keeps the original item ID and exposes no dispatch.
	// Policy rejection releases the reservation but preserves a local commit.
	op := e.lookupSendLocked(p.result.OperationID)
	dispatchErr := failure
	entry.localOnly = req.localOnly
	if failure != nil {
		entry.Phase, entry.Stage, entry.Error = SubmissionFailed, "failed", cloneError(failure)
	} else {
		if op != nil {
			dispatchErr = p.result.recheckDispatch(p.dispatch.settings, e.settings)
		}
		entry.SubmissionResult, entry.effect = p.result, p.effect
	}
	e.ops.CompleteResult(req.RequestID, entry.OperationID, time.Now())
	if p.history != nil && failure == nil {
		e.publishHistoryLocked(entry.HistoryID, evictions)
	}
	if op != nil && dispatchErr != nil {
		e.ops.Drop(op.op.ID)
	}
	if entry.OperationID != "" {
		op.op.HistoryID = entry.HistoryID
		p.dispatch.targets = p.dispatch.host.pendingAudit
		p.dispatch.host.pendingAudit = nil
		op.unpublished = false
		e.sendChangedLocked(op)
	}
	e.submissionChangedLocked(req.RequestID)
	return evictions, dispatchErr
}

// A policy change can invalidate a reservation without invalidating the
// committed history item. No backend may start under the stale policy.
func (d *SubmissionResult) recheckDispatch(before, current Settings) *fault.Error {
	if !current.Sync.Enabled {
		d.OperationID, d.SyncDisposition = "", SyncDisabled
		for i := range d.BackendResults {
			d.BackendResults[i].Disposition, d.BackendResults[i].Error = delivery.BackendDisabled, nil
		}
		return fault.New(fault.SyncDisabled, "sync is paused")
	}
	if current.Sync == before.Sync && current.Limits == before.Limits && maps.Equal(current.BackendPolicies, before.BackendPolicies) {
		d.Stage = "sending"
		return nil
	}
	d.OperationID, d.SyncDisposition = "", SyncFailed
	d.SyncError = fault.Retryable(fault.New(fault.Conflict, "sync policy changed during preparation"))
	for i := range d.BackendResults {
		if d.BackendResults[i].Disposition == delivery.BackendQueued {
			d.BackendResults[i].Disposition, d.BackendResults[i].Error = delivery.BackendFailed, cloneError(d.SyncError)
		}
	}
	return d.SyncError
}

func (e *Node) recordSubmission(req SubmitRequest, entry *submissionEntry, pc *processedContent, trace *submissionTrace) {
	if pc != nil && req.history == "" {
		e.auditRecordCommit(trace.traceID, entry.HistoryID, pc.policy.Persist, entry.Error, trace.guardReason)
	}
	var childTrace string
	if req.action != nil && entry.HistoryID != "" && trace.traceID != "" {
		childTrace = trace.traceID
		e.obs.Recorder().UpdateTrace(childTrace, func(update *audit.TraceUpdate) {
			update.ParentTraceID = trace.action.sourceTrace
		})
	}
	if entry.HistoryID != "" && entry.OperationID == "" {
		reason := trace.guardReason
		if entry.SyncDisposition == SyncPolicyFilter && pc.crossNetworkFileBlocked {
			reason = audit.ReasonLargeFileAutoSyncBlocked
		}
		e.auditRecordSyncSkipped(trace.traceID, trace.attemptID, req, entry.SyncDisposition, entry.SyncError, reason)
	}
	if req.action != nil {
		trace.action.finish(e, req.action, childTrace, entry.Error)
	}
}

func (e *Node) completeSubmission(ctx context.Context, req SubmitRequest, entry *submissionEntry, trace *submissionTrace) {
	outcome, code := diagnosticOutcome(entry.Error)
	// The caller's wait includes Cue and both trace completions.
	trace.commitEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: trace.kind})
	trace.rootEnd(TraceSpanFinish{Result: outcome, Code: code, ContentKind: trace.kind, ActionCategory: trace.actionCategory})
	close(entry.done)

	switch {
	case req.action != nil:
		event := ProductEvent{Name: "action_completed", Result: string(outcome), Code: code, ActionCategory: trace.actionCategory}
		if entry.effect == nil {
			event.ContentKind = trace.kind
		}
		e.productEvent(ctx, event)
	case req.Origin == OriginExplicit && entry.OperationID == "":
		result := string(outcome)
		switch {
		case entry.SyncDisposition == SyncFailed:
			result = "failed"
			if entry.SyncError != nil {
				code = entry.SyncError.Code
			}
		case entry.Error == nil:
			result = "skipped"
		}
		e.productEvent(ctx, ProductEvent{Name: "manual_send_completed", Result: result, Code: code, ContentKind: trace.kind})
	case req.Origin == OriginClipboard && entry.Error == nil:
		e.productEvent(ctx, ProductEvent{Name: "daily_active"})
	}
	e.diagnostic(ctx, DiagnosticRecord{Stage: "commit", Result: outcome, Backend: "none", ContentKind: trace.kind, Code: code, Duration: time.Since(trace.action.started)})
	if e.log != nil && entry.effect == nil {
		if entry.Error == nil {
			e.log.DebugContext(ctx, "pipeline.completed", "stage", "commit", "result", "succeeded")
		} else {
			e.log.WarnContext(ctx, "pipeline.failed", "stage", "commit", "code", string(code))
		}
	}
}

func (e *Node) submit(ctx context.Context, req SubmitRequest) (OperationID, error) {
	// Legacy target filters preserve caller order, but admitted work may
	// outlive its caller and must own both slices.
	req.BackendIDs, req.DeviceIDs = slices.Clone(req.BackendIDs), slices.Clone(req.DeviceIDs)
	req.traceCtx = e.inheritTrace(context.Background(), ctx)
	e.lifetime.Lock()
	entry, err := e.admitSubmissionLocked(context.Background(), req, false)
	e.lifetime.Unlock()
	if err != nil {
		return "", err
	}
	if err := entry.wait(ctx); err != nil {
		return "", err
	}
	if failure := entry.legacyErr(); failure != nil {
		return entry.OperationID, failure
	}
	return entry.OperationID, nil
}

// CommitContent processes leased content and reports the commit and the sync
// decision separately. Without devices, backends or sync, the content is
// still processed and committed; only SyncDisposition says nothing was sent.
// A caller timeout says nothing about the work: retry with the same RequestID.
func (e *Node) CommitContent(ctx context.Context, req CommitRequest) (SubmissionResult, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return SubmissionResult{}, gerr
	}
	defer release()
	if !submission.ValidExternalID(string(req.RequestID)) {
		return SubmissionResult{}, fault.New(fault.InvalidArgument, "invalid submission RequestID")
	}
	if req.WritebackGuard != nil {
		return SubmissionResult{}, fault.New(fault.Unsupported, "automatic writeback is not implemented")
	}
	if req.LocalOnly && (req.BackendIDs != nil || req.DeviceIDs != nil) {
		return SubmissionResult{}, fault.New(fault.InvalidArgument, "local-only commit cannot select sync targets")
	}
	return e.commitSubmission(ctx, SubmitRequest{RequestID: req.RequestID, LeaseID: req.LeaseID, Origin: OriginExplicit, BackendIDs: req.BackendIDs, DeviceIDs: req.DeviceIDs, localOnly: req.LocalOnly, suppressCue: req.SuppressCue}, req.CancelOnContext)
}

// CommitAutomaticText processes a host capture without changing clipboard state.
// Automatic sync, processing and history policy apply to the leased text.
func (e *Node) CommitAutomaticText(ctx context.Context, req AutomaticTextRequest) (SubmissionResult, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return SubmissionResult{}, err
	}
	defer release()
	if !submission.ValidExternalID(string(req.RequestID)) || req.Text == "" {
		return SubmissionResult{}, fault.New(fault.InvalidArgument, "automatic text capture requires a RequestID and text")
	}
	hash := submission.AutomaticText(req.Text)
	e.lifetime.Lock()
	entry, err := e.findSubmissionLocked(req.RequestID, "", operations.Key{Kind: string(OperationSend), Digest: hash}, time.Now())
	e.lifetime.Unlock()
	if err != nil {
		return SubmissionResult{}, err
	}
	if entry != nil {
		return entry.waitResult(ctx)
	}
	handle, importErr := e.importContent(ctx, content.Input{Representations: []content.RepresentationInput{
		{MIME: content.MimeText, Size: int64(len(req.Text)), Reader: strings.NewReader(req.Text)},
	}})
	if importErr != nil {
		return SubmissionResult{}, importErr
	}
	defer func() { _ = e.cs.Release(handle.LeaseID) }()
	return e.commitSubmission(ctx, SubmitRequest{
		RequestID: req.RequestID, LeaseID: handle.LeaseID, Origin: originAutomatic, automaticHash: hash,
	}, false)
}

// SendHistory sends an existing history record without creating another record
// or running its processors again. Normal sync policy and target checks apply.
func (e *Node) SendHistory(ctx context.Context, req SendHistoryRequest) (SubmissionResult, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return SubmissionResult{}, err
	}
	defer release()
	if !submission.ValidExternalID(string(req.RequestID)) || req.HistoryID == "" || len(req.DeviceIDs) == 0 {
		return SubmissionResult{}, fault.New(fault.InvalidArgument, "history send requires a RequestID, a HistoryID and selected devices")
	}
	return e.commitSubmission(ctx, SubmitRequest{RequestID: req.RequestID, history: req.HistoryID, Origin: OriginExplicit, BackendIDs: req.BackendIDs, DeviceIDs: req.DeviceIDs}, req.CancelOnContext)
}

func (e *Node) commitSubmission(ctx context.Context, req SubmitRequest, cancelOnContext bool) (SubmissionResult, error) {
	var err *fault.Error
	req.BackendIDs, err = submission.Selection("BackendIDs", req.BackendIDs)
	if err != nil {
		return SubmissionResult{}, err
	}
	req.DeviceIDs, err = submission.Selection("DeviceIDs", req.DeviceIDs)
	if err != nil {
		return SubmissionResult{}, err
	}
	req.traceCtx = e.inheritTrace(context.Background(), ctx)
	e.lifetime.Lock()
	entry, err := e.admitSubmissionLocked(submissionLifetime(ctx, cancelOnContext), req, true)
	e.lifetime.Unlock()
	if err != nil {
		return SubmissionResult{}, err
	}
	return entry.waitResult(ctx)
}

func (s *submissionEntry) wait(ctx context.Context) *fault.Error {
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return fault.Context(ctx.Err())
	}
}

func (s *submissionEntry) waitResult(ctx context.Context) (SubmissionResult, error) {
	if err := s.wait(ctx); err != nil {
		return SubmissionResult{}, err
	}
	r := s.snapshot()
	if r.Error != nil {
		return r, cloneError(r.Error)
	}
	return r, nil
}

// GetSubmission returns the retained result of an accepted request. Unknown
// or evicted requests are not_found; it never starts or retries work.
func (e *Node) GetSubmission(ctx context.Context, id RequestID) (SubmissionResult, error) {
	if err := ctx.Err(); err != nil {
		return SubmissionResult{}, fault.Context(err)
	}
	if !submission.ValidExternalID(string(id)) {
		return SubmissionResult{}, fault.New(fault.InvalidArgument, "invalid submission RequestID")
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if e.lifetime.Closing() {
		return SubmissionResult{}, fault.EngineClosed
	}
	e.ops.PruneResults(time.Now())
	entry := e.ops.Result(id)
	if entry == nil {
		return SubmissionResult{}, fault.New(fault.NotFound, "no such submission (it may have expired)")
	}
	return entry.snapshot(), nil
}

// Membership is a condition of new work. A replay returns the original
// decision even if the device or backend has since been removed.
func (e *Node) validateTargetsLocked(req SubmitRequest) *fault.Error {
	for _, id := range req.BackendIDs {
		if !slices.ContainsFunc(e.syncBackends, func(b syncBackend) bool { return b.ID() == id }) {
			return fault.New(fault.InvalidArgument, "unknown sync backend")
		}
	}
	for _, id := range req.DeviceIDs {
		device, err := e.dev.GetDevice(string(id))
		if err != nil {
			return fault.New(fault.InvalidArgument, "unknown device")
		}
		if req.history != "" && device.Trust != DeviceTrustTrusted {
			return fault.New(fault.InvalidArgument, "device is not paired")
		}
	}
	return nil
}

func (e *Node) setSubmissionStage(entry *submissionEntry, stage string) {
	e.lifetime.Lock()
	entry.Stage = stage
	e.lifetime.Unlock()
}

func (e *Node) CancelSubmission(ctx context.Context, id RequestID) error {
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	entry := e.ops.Result(id)
	if entry == nil {
		return fault.New(fault.NotFound, "submission not found")
	}
	entry.cancel()
	return nil
}
