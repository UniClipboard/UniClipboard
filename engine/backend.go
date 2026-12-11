package engine

import (
	"context"
	"crypto/sha256"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/wire"
)

// This file is the multi-backend sync boundary of 0007. Engine processes and
// commits a clip once, then offers the same final content to every enabled
// backend, each through its own policy. A backend decides nothing about
// authorization: it only reports which targets accepted work and how each
// target fares. The only production backend is still tailcat (below); the
// interface is private until the plugin RPC of P4 can carry it.

// BackendTailcat is the ID of the built-in peer-to-peer backend.
const BackendTailcat PluginID = "builtin.tailcat"

type TransportKind string

const (
	TransportPeerSessions TransportKind = "peer_sessions"
	TransportObjectStore  TransportKind = "object_store"
)

type SyncTargetKind string

const (
	TargetDevice     SyncTargetKind = "device"
	TargetRepository SyncTargetKind = "repository"
	TargetGroup      SyncTargetKind = "group" // an external channel (0009)
)

type BackendDisposition string

const (
	BackendNotRequested     BackendDisposition = "not_requested"
	BackendDisabled         BackendDisposition = "disabled"
	BackendPolicyFiltered   BackendDisposition = "policy_filtered"
	BackendAutoFileTooLarge BackendDisposition = "auto_file_too_large"
	BackendNoTargets        BackendDisposition = "no_targets"
	BackendQueued           BackendDisposition = "queued"
	BackendFailed           BackendDisposition = "failed"
)

// BackendSubmissionResult is one backend's decision for a commit.
type BackendSubmissionResult struct {
	BackendID   PluginID           `json:"backend_id"`
	Disposition BackendDisposition `json:"disposition"`
	Error       *Error             `json:"error,omitempty"`
}

// targetKey names one target of one backend. id is public and opaque.
type targetKey struct {
	backend         PluginID
	kind            SyncTargetKind
	id              string
	providerOwnedID bool // the provider supplied the identifier instead of the host
}

// backendView is what one backend is asked to send: the final content
// filtered by that backend's policy. id and tsMs are shared by all backends
// of a commit (the transfer identity of 0007 §6).
type backendView struct {
	workContext      context.Context // owned submission lifetime; nil for short-lived callers
	traceCtx         context.Context // local trace parent from unic.commit; detached from cancellation
	set              sendSet
	id               string
	tsMs             int64
	sendSeq          uint64      // one durable sequence shared by every route of this dispatch
	reconnectCatchup catchupSend // automatic, requested by the target's authenticated session
	devices          []DeviceID  // non-empty: only these devices receive it
	manual           bool        // explicit send: bypasses per-binding automatic direction/type policy
	backendPolicy    BackendSyncPolicy
	filtered         *bool // set when connected peers were skipped only by per-binding policy
}

func (v backendView) sendIntent() string {
	if v.manual {
		return wire.SendIntentExplicit
	}
	return wire.SendIntentAutomatic
}

// backendHost is handed to a backend for one submission.
type backendHost interface {
	// Register announces the targets about to receive work. It must be called
	// before any of them can start, and creates or joins the operation.
	Register(targets []targetKey) *Error
	// Report tells how a registered target fares; cause may be any error.
	Report(k targetKey, st TargetState, cause error)
	// ReportReceipt reports a target transition together with a verified receipt stage.
	ReportReceipt(k targetKey, st TargetState, stage ReceiptStage, cause error)
	// ReportRoute sets the transport route classification for a registered target.
	ReportRoute(k targetKey, route TransportRoute)
	// ReportProgress reports throttled in-flight transfer progress for a target.
	ReportProgress(k targetKey, stage ReceiptStage, p TransferProgress)
}

type syncBackend interface {
	ID() PluginID
	Kind() TransportKind
	// Submit queues the view for the backend's targets without waiting for the
	// network. queued=false with a nil error means there was nobody to send to.
	Submit(ctx context.Context, v backendView, h backendHost) (queued bool, err *Error)
}

// ---- dispatch ----

// dispatchHost is the backendHost of one commit. All backends of the commit
// share it, so their targets end up in one operation.
type dispatchHost struct {
	e            *Engine
	req          submissionCommand
	hash         [sha256.Size]byte
	c            *contentObj
	traceID      string
	attemptID    string
	op           *opEntry    // set by the first Register; guarded by e.mu
	pendingAudit []targetKey // guarded by e.mu until publication
}

func (h *dispatchHost) Register(keys []targetKey) *Error {
	e := h.e
	e.mu.Lock()
	if h.op == nil {
		o, _, err := e.newOpLocked(OperationSend, h.req.requestID, h.hash, PhaseQueued)
		if err != nil {
			e.mu.Unlock()
			return err
		}
		o.manual = h.req.origin == OriginExplicit && h.req.action == nil && !h.req.restored
		o.kind = diagnosticKind(h.c)
		o.traceID = h.traceID
		o.attemptID = h.attemptID
		if h.req.history != "" {
			o.op.HistoryID = h.req.history
		}
		if entry := e.submissions.get(h.req.requestID); entry != nil {
			o.cancel = entry.cancel
		}
		o.content, o.open = h.c, true // the operation takes over the dispatch reference
		h.op = o
	}
	for _, k := range keys {
		ts := TargetStatus{BackendID: k.backend, TargetKind: k.kind, TargetID: k.id, State: TargetQueued}
		if k.kind == TargetDevice {
			ts.PeerID = DeviceID(k.id)
		}
		h.op.op.Targets = append(h.op.op.Targets, ts)
	}
	unpublished := h.op.unpublished
	if unpublished {
		h.pendingAudit = append(h.pendingAudit, keys...)
	}
	e.operationChangedLocked(h.op)
	e.mu.Unlock()
	if !unpublished {
		h.recordRegistration(keys)
	}
	return nil
}

func (h *dispatchHost) recordRegistration(keys []targetKey) {
	h.e.auditRecordOpRegistered(h.traceID, h.attemptID, h.req, h.op.op.ID, keys)
}

func (h *dispatchHost) Report(k targetKey, st TargetState, cause error) {
	h.ReportReceipt(k, st, "", cause)
}

func (h *dispatchHost) ReportReceipt(k targetKey, st TargetState, stage ReceiptStage, cause error) {
	if h.op != nil {
		h.e.reportTargetReceipt(h.op.op.ID, k, st, stage, cause)
	}
}

func (h *dispatchHost) ReportRoute(k targetKey, route TransportRoute) {
	if h.op != nil {
		h.e.reportTargetRoute(h.op.op.ID, k, route)
	}
}

func (h *dispatchHost) reportPeerRoute(k targetKey, path string) {
	if h.op != nil {
		h.e.reportTargetRoutePath(h.op.op.ID, k, RouteP2P, path)
	}
}

func (h *dispatchHost) ReportProgress(k targetKey, stage ReceiptStage, p TransferProgress) {
	if h.op != nil {
		h.e.reportTargetProgress(h.op.op.ID, k, stage, p)
	}
}

// finish ends the registration window: from now on an operation whose targets
// are all final may complete.
func (h *dispatchHost) finish() {
	e := h.e
	e.mu.Lock()
	o := h.op
	if o == nil {
		e.mu.Unlock()
		return
	}
	o.open = false
	done := e.refreshOpLocked(o)
	e.mu.Unlock()
	if done != nil {
		e.cs.unref(done)
		e.opFinished(o.op.ID)
	}
}

// refreshOpLocked recomputes phase and outcome and returns the content to
// release when the operation just completed. e.mu held.
func (e *Engine) refreshOpLocked(o *opEntry) (done *contentObj) {
	ph := phaseOf(o.op.Targets)
	if o.open && ph == PhaseCompleted {
		ph = PhaseSending // more targets may still register
	}
	o.op.Phase, o.op.Outcome = ph, outcomeOf(o.op.Targets)
	if o.open {
		o.op.Outcome = ""
	}
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	if o.op.Phase == PhaseCompleted && o.content != nil {
		done, o.content = o.content, nil
	}
	e.operationChangedLocked(o)
	return done
}

// submissionDispatch lets a backend determine its targets during preparation.
// Register parks the backend outside Engine locks until the commit is published.
// The backend contract requires registration before any target starts work.
type submissionDispatch struct {
	published chan struct{}
	failure   *Error // written before published is closed
	workers   sync.WaitGroup
	host      *dispatchHost
	settings  Settings
	targets   []targetKey
}

type backendReadiness struct {
	queued bool
	err    *Error
}

type backendRegistration struct {
	backendHost
	dispatch   *submissionDispatch
	ready      chan backendReadiness
	mu         sync.Mutex
	registered []targetKey
	returned   bool
}

func (r *backendRegistration) Register(keys []targetKey) *Error {
	r.mu.Lock()
	if r.returned {
		r.mu.Unlock()
		return newErr(CodeInvalidState, "backend registration has ended")
	}
	select {
	case <-r.dispatch.published:
		if r.dispatch.failure != nil {
			r.mu.Unlock()
			return cloneError(r.dispatch.failure)
		}
	default:
	}
	if err := r.backendHost.Register(keys); err != nil {
		r.mu.Unlock()
		return err
	}
	first := len(r.registered) == 0
	r.registered = append(r.registered, keys...)
	if first {
		r.ready <- backendReadiness{queued: true}
	}
	r.mu.Unlock()
	<-r.dispatch.published
	return cloneError(r.dispatch.failure)
}

func (d *submissionDispatch) offer(h *dispatchHost, submit func(backendHost) (bool, *Error)) (bool, *Error) {
	if d == nil {
		return submit(h)
	}
	d.host = h
	r := &backendRegistration{backendHost: h, dispatch: d, ready: make(chan backendReadiness, 1)}
	d.workers.Go(func() {
		queued, submitErr := submit(r)
		r.mu.Lock()
		r.returned = true
		keys := r.registered
		r.mu.Unlock()
		if len(keys) == 0 {
			if queued && submitErr == nil {
				submitErr = newErr(CodeInternal, "a backend queued work without registering its targets")
			}
			r.ready <- backendReadiness{err: submitErr}
			return
		}
		<-d.published
		if d.failure == nil && (!queued || submitErr != nil) {
			if submitErr == nil {
				submitErr = newErr(CodeUnavailable, "a backend did not start its registered work")
			}
			for _, key := range keys {
				h.Report(key, TargetFailed, submitErr)
			}
		}
	})
	result := <-r.ready
	return result.queued, result.err
}

// validatePolicy rechecks the prepared send against the live settings at commit.
func (d *submissionDispatch) validatePolicy(current Settings, disp SyncDisposition, results []BackendSubmissionResult, syncErr *Error) (SyncDisposition, *Error, *Error) {
	switch {
	case !current.Sync.Enabled:
		for i := range results {
			results[i].Disposition, results[i].Error = BackendDisabled, nil
		}
		return SyncDisabled, syncErr, newErr(CodeSyncDisabled, "sync is paused")
	case current.Sync != d.settings.Sync || current.Limits != d.settings.Limits ||
		!maps.Equal(current.BackendPolicies, d.settings.BackendPolicies):
		failure := retryable(newErr(CodeConflict, "sync policy changed during preparation"))
		for i := range results {
			if results[i].Disposition == BackendQueued {
				results[i].Disposition, results[i].Error = BackendFailed, cloneError(failure)
			}
		}
		return SyncFailed, failure, failure
	}
	return disp, syncErr, nil
}

// publishLocked resolves the operation reserved by registering targets during
// preparation. The caller holds Engine.mu and publishes history first.
func (d *submissionDispatch) publishLocked(e *Engine, id RequestID, history HistoryID, failure *Error) {
	op := e.ops.reqs[id]
	if op == nil || !op.unpublished {
		return
	}
	if failure != nil {
		e.ops.drop(op)
		return
	}
	op.op.HistoryID = history
	d.targets = d.host.pendingAudit
	d.host.pendingAudit = nil
	op.unpublished = false
	e.operationChangedLocked(op)
}

func (d *submissionDispatch) finish(failure *Error) {
	if failure == nil && len(d.targets) > 0 {
		d.host.recordRegistration(d.targets)
	}
	d.failure = failure
	close(d.published)
	d.workers.Wait()
	if h := d.host; h != nil {
		if h.op == nil || failure != nil {
			h.e.cs.unref(h.c)
		} else {
			h.finish()
		}
	}
}

func (e *Engine) selectBackends(ids []PluginID) []syncBackend {
	e.mu.Lock()
	var out []syncBackend
	for _, b := range e.pluginRegistry.syncBackends {
		if len(ids) == 0 || containsID(ids, b.ID()) {
			out = append(out, b)
		}
	}
	e.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func containsID(ids []PluginID, id PluginID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func fileTooLarge(set sendSet, max int64) bool {
	if max <= 0 {
		return false
	}
	var total int64
	for _, p := range set.parts {
		if p.desc.Kind == PartFile {
			total += p.desc.Size
			if p.desc.Size > max {
				return true
			}
		}
	}
	if m, _ := directoryManifest(set.c); m != nil {
		return total > max
	}
	return false
}

// dispatchProcessed offers the processed content to the selected backends.
// A non-nil commitFail means nothing was committed (stopped, suspended,
// cancelled). Otherwise the per-backend results and the aggregate follow
// 0007 §4: any queued backend makes the commit queued; else the first of
// disabled, not requested, no backend, failed, no targets, policy filtered.
func (e *Engine) dispatchProcessed(ctx context.Context, req submissionCommand, hash [sha256.Size]byte, processed *processedContent, traceID, attemptID string) (OperationID, SyncDisposition, []BackendSubmissionResult, *Error, *Error) {
	return e.prepareDispatch(ctx, req, hash, processed, traceID, attemptID, nil)
}

func (e *Engine) prepareDispatch(ctx context.Context, req submissionCommand, hash [sha256.Size]byte, processed *processedContent, traceID, attemptID string, preparation *submissionDispatch) (id OperationID, disp SyncDisposition, results []BackendSubmissionResult, syncErr, commitFail *Error) {
	e.mu.Lock()
	if err := ctx.Err(); err != nil {
		e.mu.Unlock()
		return "", "", nil, nil, ctxErr(err)
	}
	if err := e.needRunningLocked(); err != nil {
		e.mu.Unlock()
		return "", "", nil, nil, err
	}
	settings := e.settings.value
	syncSettings := settings.Sync
	if preparation != nil {
		settings = settings.clone()
		preparation.settings = settings
	}
	var workContext context.Context
	if entry := e.submissions.get(req.requestID); entry != nil && entry.cancel != nil {
		workContext = ctx
	}
	e.mu.Unlock()

	if req.localOnly {
		return "", SyncNotRequested, nil, nil, nil
	}
	backends := e.selectBackends(req.backendIDs)

	switch {
	case !syncSettings.Enabled:
		return "", SyncDisabled, initialBackendResults(backends, BackendDisabled), nil, nil
	case (req.origin == OriginClipboard || req.origin == originAutomatic) && !syncSettings.Automatic:
		return "", SyncNotRequested, initialBackendResults(backends, BackendNotRequested), nil, nil
	case !processed.policy.Sync:
		return "", SyncNotRequested, initialBackendResults(backends, BackendNotRequested), nil, nil
	case wantsLAN(req, syncSettings) && (processed.directoryPreparationErr != nil || len(processed.c.parts) > wire.MaxParts || crossNetworkFilesTooLarge(processed.c.parts, syncSettings.CrossNetworkFileMaxBytes)):
		h := &dispatchHost{e: e, req: req, hash: hash, c: processed.c, traceID: traceID, attemptID: attemptID}
		return e.dispatchLAN(ctx, h, backends, backendView{workContext: workContext}, preparation)
	case directoryReference(processed.c) && !processed.crossNetworkFileBlocked && processed.directoryPreparationErr == nil:
		return "", SyncNotRequested, initialBackendResults(backends, BackendNotRequested), nil, nil
	case req.origin != OriginExplicit && (processed.crossNetworkFileBlocked || crossNetworkFilesTooLarge(processed.c.parts, syncSettings.CrossNetworkFileMaxBytes)):
		processed.crossNetworkFileBlocked = true
		return "", SyncPolicyFilter, initialBackendResults(backends, BackendAutoFileTooLarge), nil, nil
	case processed.directoryPreparationErr != nil:
		results := initialBackendResults(backends, BackendFailed)
		for i := range results {
			results[i].Error = cloneError(processed.directoryPreparationErr)
		}
		return "", SyncFailed, results, cloneError(processed.directoryPreparationErr), nil
	case len(processed.c.parts) > wire.MaxParts:
		return "", SyncPolicyFilter, initialBackendResults(backends, BackendPolicyFiltered), nil, nil
	case len(backends) == 0:
		return "", SyncNoBackend, nil, nil, nil
	}

	return e.offerProcessed(ctx, workContext, &dispatchHost{e: e, req: req, hash: hash, c: processed.c, traceID: traceID, attemptID: attemptID},
		processed, backends, settings, preparation)
}

func initialBackendResults(backends []syncBackend, disposition BackendDisposition) []BackendSubmissionResult {
	results := make([]BackendSubmissionResult, len(backends))
	for i, backend := range backends {
		results[i] = BackendSubmissionResult{BackendID: backend.ID(), Disposition: disposition}
	}
	return results
}

func (e *Engine) offerProcessed(ctx, workContext context.Context, host *dispatchHost, processed *processedContent, backends []syncBackend, settings Settings, preparation *submissionDispatch) (OperationID, SyncDisposition, []BackendSubmissionResult, *Error, *Error) {
	sendSeq := processed.sendSequence
	for _, b := range backends {
		if sendSeq != 0 || b.Kind() != TransportPeerSessions {
			continue
		}
		var err error
		sendSeq, err = e.st.NextSendSequence(ctx)
		if err != nil {
			failure := historyStoreErr(err)
			results := initialBackendResults(backends, BackendFailed)
			for i := range results {
				results[i].Error = failure
			}
			return "", SyncFailed, results, failure, nil
		}
		break
	}

	c, cs := host.c, e.cs
	cs.retain(c) // dispatch owns a reference until an operation takes it over
	view := backendView{
		workContext:      workContext,
		traceCtx:         e.inheritTrace(context.Background(), ctx),
		id:               wire.NewID(),
		tsMs:             time.Now().UnixMilli(),
		sendSeq:          sendSeq,
		reconnectCatchup: processed.reconnectCatchup,
		devices:          host.req.deviceIDs,
		manual:           host.req.origin == OriginExplicit,
	}
	results := make([]BackendSubmissionResult, 0, len(backends))
	for _, b := range backends {
		view.backendPolicy = settings.backendPolicy(b.ID())
		if preparation == nil {
			view.backendPolicy = e.policyOf(b.ID())
		}
		results = append(results, e.offerBackend(ctx, host, b, view, settings, preparation))
	}
	if preparation == nil {
		host.finish()
	}
	if host.op == nil && (preparation == nil || preparation.host == nil) {
		cs.unref(c) // nothing took the reference over
	}
	return e.aggregate(host, results)
}

func (e *Engine) offerBackend(ctx context.Context, host *dispatchHost, backend syncBackend, view backendView, settings Settings, preparation *submissionDispatch) BackendSubmissionResult {
	result := BackendSubmissionResult{BackendID: backend.ID()}
	set, skipped, err := e.prepareBackendSet(ctx, host.c, backend, view)
	switch {
	case err != nil:
		result.Disposition, result.Error = BackendFailed, err
	case skipped != "":
		result.Disposition = skipped
	case len(set.parts) == 0:
		result.Disposition = BackendPolicyFiltered
	case !view.manual && fileTooLarge(set, view.backendPolicy.AutoFileMaxBytes):
		result.Disposition = BackendAutoFileTooLarge
	case backend.Kind() == TransportPeerSessions && crossNetworkFilesTooLarge(set.parts, settings.Sync.CrossNetworkFileMaxBytes):
		result.Disposition, result.Error = BackendFailed, crossNetworkFileLimitError()
	default:
		if err := checkLimits(set, settings.Limits); err != nil {
			result.Disposition, result.Error = BackendFailed, err
			return result
		}
		var filtered bool
		view.set, view.filtered = set, &filtered
		queued, err := preparation.offer(host, func(h backendHost) (bool, *Error) {
			return backend.Submit(ctx, view, h)
		})
		switch {
		case queued:
			result.Disposition = BackendQueued
		case err != nil && err.Code == CodeSyncDisabled:
			result.Disposition = BackendDisabled
		case err != nil:
			result.Disposition, result.Error = BackendFailed, err
		case filtered:
			result.Disposition = BackendPolicyFiltered
		default:
			result.Disposition = BackendNoTargets
		}
	}
	return result
}

func (e *Engine) prepareBackendSet(ctx context.Context, c *contentObj, backend syncBackend, view backendView) (sendSet, BackendDisposition, *Error) {
	files, policy := hasFiles(c), view.backendPolicy
	if b, ok := backend.(*pluginBackend); files && ok && b.spec.ExternalChannels {
		if !b.imageFilesAsImages || !policy.Images || len(view.devices) != 0 {
			return sendSet{}, BackendPolicyFiltered, nil
		}
		if len(b.enabledChannels()) == 0 {
			return sendSet{}, BackendNoTargets, nil
		}
		set, err := e.imageFileSendSet(ctx, c)
		return set, "", err
	}
	if files && !policy.Files {
		return sendSet{}, BackendPolicyFiltered, nil
	}
	return buildBackendSendSet(c, policy, backend.ID() == BackendTailcat), "", nil
}

func (e *Engine) aggregate(h *dispatchHost, results []BackendSubmissionResult) (OperationID, SyncDisposition, []BackendSubmissionResult, *Error, *Error) {
	has := func(d BackendDisposition) bool {
		for _, r := range results {
			if r.Disposition == d {
				return true
			}
		}
		return false
	}
	switch {
	case has(BackendQueued):
		e.mu.Lock()
		id := h.op.op.ID
		e.mu.Unlock()
		return id, SyncQueued, results, nil, nil
	case has(BackendFailed):
		for _, r := range results {
			if r.Disposition == BackendFailed {
				return "", SyncFailed, results, cloneError(r.Error), nil
			}
		}
	case has(BackendDisabled):
		return "", SyncDisabled, results, nil, nil
	case has(BackendNoTargets):
		return "", SyncNoTargets, results, nil, nil
	}
	return "", SyncPolicyFilter, results, nil, nil
}

func hasFiles(c *contentObj) bool {
	for _, p := range c.parts {
		if p.desc.Kind == PartFile || p.desc.MIME == directory.MIME {
			return true
		}
	}
	return false
}
