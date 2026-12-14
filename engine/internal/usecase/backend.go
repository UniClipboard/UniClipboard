package usecase

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/wire"
)

// This file is the multi-backend sync boundary of 0007. Engine processes and
// commits a clip once, then offers the same final content to every enabled
// backend, each through its own policy. A backend decides nothing about
// authorization: it only reports which targets accepted work and how each
// target fares. The only production backend is still tailcat (below); the
// interface is private until the plugin RPC of P4 can carry it.

// BackendTailcat is the ID of the built-in peer-to-peer backend.
const BackendTailcat ids.Plugin = "builtin.tailcat"

type TransportKind string

const (
	TransportPeerSessions TransportKind = "peer_sessions"
	TransportObjectStore  TransportKind = "object_store"
)

// backendView is what one backend is asked to send: the final content
// filtered by that backend's policy. id and tsMs are shared by all backends
// of a commit (the transfer identity of 0007 §6).
type backendView struct {
	workContext      context.Context // owned submission lifetime; nil for short-lived callers
	traceCtx         context.Context // local trace parent from unic.commit; detached from cancellation
	set              sendSet
	id               string
	tsMs             int64
	sendSeq          uint64       // one durable sequence shared by every route of this dispatch
	reconnectCatchup catchupSend  // automatic, requested by the target's authenticated session
	devices          []ids.Device // non-empty: only these devices receive it
	excludeDevice    ids.Device   // non-empty: skip this peer device on dispatch
	manual           bool         // explicit send: bypasses per-binding automatic direction/type policy
	backendPolicy    BackendSyncPolicy
	filtered         *bool // set when connected peers were skipped only by per-binding policy
}

func (v backendView) allowsDevice(peerID string) bool {
	id := ids.Device(peerID)
	if v.excludeDevice != "" && id == v.excludeDevice {
		return false
	}
	return len(v.devices) == 0 || slices.Contains(v.devices, id)
}

func (v backendView) sendIntent() string {
	if v.manual {
		return wire.SendIntentExplicit
	}
	return wire.SendIntentAutomatic
}

type syncBackend interface {
	ID() ids.Plugin
	Kind() TransportKind
	// Submit queues the view for the backend's targets without waiting for the
	// network. queued=false with a nil error means there was nobody to send to.
	Submit(ctx context.Context, v backendView, h *dispatchHost) (queued bool, err *fault.Error)
}

// ---- dispatch ----

// dispatch owns one content reference across all offers for a commit.
// Closing registration transfers it to the published send.
type dispatch struct {
	e                  *Node
	req                SubmitRequest
	c                  *content.Object
	traceID, attemptID string
	op                 *sendOp
	pendingAudit       []delivery.Target
}

// dispatchHost accepts registrations only during this backend's Submit.
// Engine.mu protects registration. Waiting for publication never holds it.
type dispatchHost struct {
	*dispatch
	preparation *submissionDispatch
	ready       chan backendReadiness
	registered  []delivery.Target
	returned    bool
}

func (h *dispatchHost) registerLocked(keys []delivery.Target) *fault.Error {
	if h.returned {
		return fault.New(fault.InvalidState, "backend registration has ended")
	}
	if len(keys) == 0 {
		return fault.New(fault.InvalidArgument, "a backend must register at least one target")
	}
	if h.op == nil {
		o, err := h.e.reserveSendLocked(h.req.RequestID, h.preparation != nil)
		if err != nil {
			return err
		}
		if h.req.Origin == OriginExplicit && h.req.action == nil && !h.req.restored {
			o.send.ManualKind = string(diagnosticKind(h.c))
		}
		o.send.TraceID, o.send.AttemptID = h.traceID, h.attemptID
		o.op.HistoryID = h.req.history
		h.op = o
	}
	for _, k := range keys {
		if !h.op.send.Register(k) {
			continue
		}
		h.registered = append(h.registered, k)
	}
	return nil
}

func (h *dispatchHost) Register(keys []delivery.Target) *fault.Error {
	h.e.lifetime.Lock()
	before := len(h.registered)
	if err := h.registerLocked(keys); err != nil {
		h.e.lifetime.Unlock()
		return err
	}
	added := h.registered[before:]
	if len(added) == 0 {
		h.e.lifetime.Unlock()
		return fault.New(fault.Conflict, "targets already registered")
	}
	unpublished := h.op.unpublished
	if unpublished && h.traceID != "" {
		h.pendingAudit = append(h.pendingAudit, added...)
	}
	h.e.sendChangedLocked(h.op)
	if before == 0 && h.ready != nil {
		h.ready <- backendReadiness{queued: true}
	}
	h.e.lifetime.Unlock()
	if !unpublished {
		h.recordRegistration(added)
	}
	return h.preparation.wait()
}

func (h *dispatchHost) recordRegistration(keys []delivery.Target) {
	h.e.auditRecordOpRegistered(h.traceID, h.attemptID, h.req, h.op.op.ID, keys)
}

// finish closes registration after all Submit calls have returned.
func (h *dispatchHost) finish() {
	h.e.lifetime.Lock()
	if h.op == nil || h.op.send == nil {
		h.e.lifetime.Unlock()
		return
	}
	h.op.send.Content, h.c = h.c, nil
	done := h.e.publishSendLocked(h.op, h.op.send.Seal())
	h.e.lifetime.Unlock()
	h.e.finishSend(h.op, done)
}

// submissionDispatch parks the first registration of each backend until
// publication. Restore and reconnect sends have no commit barrier to await.
type submissionDispatch struct {
	published chan struct{}
	failure   *fault.Error // written before published is closed
	workers   sync.WaitGroup
	host      *dispatchHost
	settings  Settings
	targets   []delivery.Target
}

func (d *submissionDispatch) wait() *fault.Error {
	if d == nil {
		return nil
	}
	<-d.published
	return cloneError(d.failure)
}

type backendReadiness struct {
	queued bool
	err    *fault.Error
}

func (d *submissionDispatch) offer(h *dispatchHost, submit func(*dispatchHost) (bool, *fault.Error)) (bool, *fault.Error) {
	offer := &dispatchHost{dispatch: h.dispatch, preparation: d}
	if d == nil {
		return offer.submit(submit)
	}
	d.host = h
	offer.ready = make(chan backendReadiness, 1)
	d.workers.Go(func() {
		// Register signals readiness. Only a return without registration
		// needs to wake the preparation worker here.
		if registered, err := offer.submit(submit); !registered {
			offer.ready <- backendReadiness{err: err}
		}
	})
	result := <-offer.ready
	return result.queued, result.err
}

func (h *dispatchHost) submit(submit func(*dispatchHost) (bool, *fault.Error)) (bool, *fault.Error) {
	queued, err := submit(h)
	h.e.lifetime.Lock()
	h.returned = true
	keys := h.registered
	h.registered = nil
	h.e.lifetime.Unlock()
	if len(keys) == 0 {
		if queued && err == nil {
			err = fault.New(fault.Internal, "a backend queued work without registering its targets")
		}
		return false, err
	}
	if (!queued || err != nil) && h.preparation.wait() == nil {
		if err == nil {
			err = fault.New(fault.Unavailable, "a backend did not start its registered work")
		}
		for _, key := range keys {
			h.Report(key, delivery.Update{State: delivery.TargetFailed, Cause: err})
		}
	}
	return true, nil
}

func (d *submissionDispatch) finish(failure *fault.Error) {
	if failure == nil && len(d.targets) > 0 {
		d.host.recordRegistration(d.targets)
	}
	d.failure = failure
	close(d.published)
	d.workers.Wait()
	if d.host != nil {
		d.host.endDispatch(failure)
	}
}

// An unpublished operation has no observable result. Its submission still
// owns context cancellation and the dispatch must return its content.
func (h *dispatchHost) endDispatch(failure *fault.Error) {
	if h.op == nil || failure != nil {
		h.e.cs.Drop(h.c)
		h.c = nil
		return
	}
	h.finish()
}

func (e *Node) selectBackends(selected []ids.Plugin) []syncBackend {
	e.lifetime.Lock()
	var out []syncBackend
	for _, b := range e.syncBackends {
		if len(selected) == 0 || slices.Contains(selected, b.ID()) {
			out = append(out, b)
		}
	}
	e.lifetime.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// prepareDispatch offers the processed content to the selected backends.
// A non-nil commitFail means nothing was committed (stopped, suspended,
// cancelled). Otherwise the per-backend results and the aggregate follow
// 0007 §4: any queued backend makes the commit queued; else the first of
// disabled, not requested, no backend, failed, no targets, policy filtered.
func (e *Node) prepareDispatch(ctx context.Context, req SubmitRequest, processed *processedContent, traceID, attemptID string, preparation *submissionDispatch) (id OperationID, disp SyncDisposition, results []delivery.BackendSubmissionResult, syncErr, commitFail *fault.Error) {
	e.lifetime.Lock()
	if err := e.checkSubmissionLocked(ctx); err != nil {
		e.lifetime.Unlock()
		return "", "", nil, nil, err
	}
	settings := e.settings
	syncSettings := settings.Sync
	var workContext context.Context
	if preparation != nil {
		settings = settings.clone()
		preparation.settings = settings
		workContext = ctx
	}
	e.lifetime.Unlock()

	if req.localOnly {
		return "", SyncNotRequested, nil, nil, nil
	}
	backends := e.selectBackends(req.BackendIDs)
	host := &dispatchHost{dispatch: &dispatch{e: e, req: req, c: processed.c, traceID: traceID, attemptID: attemptID}}

	switch {
	case !syncSettings.Enabled:
		return "", SyncDisabled, initialBackendResults(backends, delivery.BackendDisabled), nil, nil
	case (req.Origin == OriginClipboard || req.Origin == originAutomatic) && !syncSettings.Automatic:
		return "", SyncNotRequested, initialBackendResults(backends, delivery.BackendNotRequested), nil, nil
	case !processed.policy.Sync:
		return "", SyncNotRequested, initialBackendResults(backends, delivery.BackendNotRequested), nil, nil
	case wantsLAN(req, syncSettings) && (processed.directoryPreparationErr != nil || len(processed.c.Parts) > wire.MaxParts || crossNetworkFilesTooLarge(processed.c.Parts, syncSettings.CrossNetworkFileMaxBytes)):
		return e.dispatchLAN(ctx, host, backends, backendView{workContext: workContext}, preparation)
	case content.DirectoryReference(processed.c) && !processed.crossNetworkFileBlocked && processed.directoryPreparationErr == nil:
		return "", SyncNotRequested, initialBackendResults(backends, delivery.BackendNotRequested), nil, nil
	case req.Origin != OriginExplicit && (processed.crossNetworkFileBlocked || crossNetworkFilesTooLarge(processed.c.Parts, syncSettings.CrossNetworkFileMaxBytes)):
		processed.crossNetworkFileBlocked = true
		return "", SyncPolicyFilter, initialBackendResults(backends, delivery.BackendAutoFileTooLarge), nil, nil
	case processed.directoryPreparationErr != nil:
		results := initialBackendResults(backends, delivery.BackendFailed)
		for i := range results {
			results[i].Error = cloneError(processed.directoryPreparationErr)
		}
		return "", SyncFailed, results, cloneError(processed.directoryPreparationErr), nil
	case len(processed.c.Parts) > wire.MaxParts:
		return "", SyncPolicyFilter, initialBackendResults(backends, delivery.BackendPolicyFiltered), nil, nil
	case len(backends) == 0:
		return "", SyncNoBackend, nil, nil, nil
	}

	return e.offerProcessed(ctx, workContext, host, processed, backends, settings, preparation)
}

func initialBackendResults(backends []syncBackend, disposition delivery.BackendDisposition) []delivery.BackendSubmissionResult {
	results := make([]delivery.BackendSubmissionResult, len(backends))
	for i, backend := range backends {
		results[i] = delivery.BackendSubmissionResult{BackendID: backend.ID(), Disposition: disposition}
	}
	return results
}

func (e *Node) offerProcessed(ctx, workContext context.Context, host *dispatchHost, processed *processedContent, backends []syncBackend, settings Settings, preparation *submissionDispatch) (OperationID, SyncDisposition, []delivery.BackendSubmissionResult, *fault.Error, *fault.Error) {
	sendSeq := processed.sendSequence
	for _, b := range backends {
		if sendSeq != 0 || b.Kind() != TransportPeerSessions {
			continue
		}
		var err error
		sendSeq, err = e.st.NextSendSequence(ctx)
		if err != nil {
			failure := history.StoreError(err)
			results := initialBackendResults(backends, delivery.BackendFailed)
			for i := range results {
				results[i].Error = failure
			}
			return "", SyncFailed, results, failure, nil
		}
		break
	}

	c := host.c
	e.cs.Hold(c) // dispatch owns the reference until an operation takes it over
	view := backendView{
		workContext:      workContext,
		traceCtx:         e.inheritTrace(context.Background(), ctx),
		id:               wire.NewID(),
		tsMs:             time.Now().UnixMilli(),
		sendSeq:          sendSeq,
		reconnectCatchup: processed.reconnectCatchup,
		devices:          host.req.DeviceIDs,
		excludeDevice:    host.req.excludeOriginDevice,
		manual:           host.req.Origin == OriginExplicit,
	}
	results := make([]delivery.BackendSubmissionResult, 0, len(backends))
	for _, b := range backends {
		view.backendPolicy = settings.backendPolicy(b.ID())
		if preparation == nil {
			view.backendPolicy = e.policyOf(b.ID())
		}
		results = append(results, e.offerBackend(ctx, host, b, view, settings, preparation))
	}
	if preparation == nil || preparation.host == nil {
		// No publication worker owns this dispatch.
		defer host.endDispatch(nil)
	}
	return e.aggregate(host, results)
}

func (e *Node) offerBackend(ctx context.Context, host *dispatchHost, backend syncBackend, view backendView, settings Settings, preparation *submissionDispatch) delivery.BackendSubmissionResult {
	result := delivery.BackendSubmissionResult{BackendID: backend.ID()}
	set, skipped, err := e.prepareBackendSet(ctx, host.c, backend, view)
	switch {
	case err != nil:
		result.Disposition, result.Error = delivery.BackendFailed, err
	case skipped != "":
		result.Disposition = skipped
	case len(set.parts) == 0:
		result.Disposition = delivery.BackendPolicyFiltered
	case !view.manual && syncpolicy.Rules(view.backendPolicy).AutoFilesTooLarge(policyParts(set.parts), isDir(set.c)):
		result.Disposition = delivery.BackendAutoFileTooLarge
	case backend.Kind() == TransportPeerSessions && syncpolicy.CrossNetworkFilesTooLarge(policyParts(set.parts), settings.Sync.CrossNetworkFileMaxBytes):
		result.Disposition, result.Error = delivery.BackendFailed, syncpolicy.CrossNetworkFileLimitError()
	default:
		if err := syncpolicy.CheckLimits(policyParts(set.parts), set.total, policyLimits(settings.Limits, settings.Sync.CrossNetworkFileMaxBytes)); err != nil {
			result.Disposition, result.Error = delivery.BackendFailed, err
			return result
		}
		var filtered bool
		view.set, view.filtered = set, &filtered
		queued, err := preparation.offer(host, func(h *dispatchHost) (bool, *fault.Error) {
			return backend.Submit(ctx, view, h)
		})
		switch {
		case queued:
			result.Disposition = delivery.BackendQueued
		case err != nil && err.Code == fault.SyncDisabled:
			result.Disposition = delivery.BackendDisabled
		case err != nil:
			result.Disposition, result.Error = delivery.BackendFailed, err
		case filtered:
			result.Disposition = delivery.BackendPolicyFiltered
		default:
			result.Disposition = delivery.BackendNoTargets
		}
	}
	return result
}

func (e *Node) prepareBackendSet(ctx context.Context, c *content.Object, backend syncBackend, view backendView) (sendSet, delivery.BackendDisposition, *fault.Error) {
	files, policy := hasFiles(c), view.backendPolicy
	if b, ok := backend.(*pluginBackend); files && ok && b.spec.ExternalChannels {
		if !b.imageFilesAsImages || !policy.Images || len(view.devices) != 0 {
			return sendSet{}, delivery.BackendPolicyFiltered, nil
		}
		if len(b.enabledChannels()) == 0 {
			return sendSet{}, delivery.BackendNoTargets, nil
		}
		set, err := e.imageFileSendSet(ctx, c)
		return set, "", err
	}
	if files && !policy.Files {
		return sendSet{}, delivery.BackendPolicyFiltered, nil
	}
	return buildBackendSendSet(c, policy, backend.ID() == BackendTailcat), "", nil
}

func (e *Node) aggregate(h *dispatchHost, results []delivery.BackendSubmissionResult) (OperationID, SyncDisposition, []delivery.BackendSubmissionResult, *fault.Error, *fault.Error) {
	// A successful registration is the only way to queue work. Bind the
	// decisions before closing registration, even for synchronous sends.
	if h.op != nil {
		e.lifetime.Lock()
		if h.op.send != nil && !h.req.reconnectCatchup {
			h.op.send.Results = results
		}
		e.lifetime.Unlock()
		return h.op.op.ID, SyncQueued, results, nil, nil
	}
	disposition := SyncPolicyFilter
	for _, r := range results {
		switch r.Disposition {
		case delivery.BackendFailed:
			return "", SyncFailed, results, cloneError(r.Error), nil
		case delivery.BackendDisabled:
			disposition = SyncDisabled
		case delivery.BackendNoTargets:
			if disposition != SyncDisabled {
				disposition = SyncNoTargets
			}
		}
	}
	return "", disposition, results, nil, nil
}

func isDir(c *content.Object) bool {
	m, _ := content.Manifest(c)
	return m != nil
}

func hasFiles(c *content.Object) bool {
	return syncpolicy.HasFiles(policyParts(c.Parts))
}
