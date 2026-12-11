package engine

import (
	"context"
	"crypto/sha256"
	"sort"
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
	e         *Engine
	req       SubmitRequest
	hash      [sha256.Size]byte
	c         *contentObj
	traceID   string
	attemptID string
	op        *opEntry // set by the first Register; guarded by e.mu
}

func (h *dispatchHost) Register(keys []targetKey) *Error {
	e := h.e
	e.mu.Lock()
	if h.op == nil {
		o, _, err := e.newOpLocked(OperationSend, h.req.RequestID, h.hash, PhaseQueued)
		if err != nil {
			e.mu.Unlock()
			return err
		}
		o.manual = h.req.Origin == OriginExplicit && h.req.action == nil && !h.req.restored
		o.kind = diagnosticKind(h.c)
		o.traceID = h.traceID
		o.attemptID = h.attemptID
		if h.req.history != "" {
			o.op.HistoryID = h.req.history
		}
		if entry := e.submissions[h.req.RequestID]; entry != nil {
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
	opID := h.op.op.ID
	e.commitObjsLocked([]ObjectRef{{Type: "operation", ID: string(opID)}}, EventOperations)
	e.mu.Unlock()
	e.auditRecordOpRegistered(h.traceID, h.attemptID, h.req, opID, keys)
	return nil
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
	e.commitObjsLocked([]ObjectRef{{Type: "operation", ID: string(o.op.ID)}}, EventOperations)
	return done
}

func (e *Engine) selectBackends(ids []PluginID) []syncBackend {
	e.mu.Lock()
	var out []syncBackend
	for _, b := range e.syncBackends {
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
func (e *Engine) dispatchProcessed(ctx context.Context, req SubmitRequest, hash [sha256.Size]byte, processed *processedContent, traceID, attemptID string) (id OperationID, disp SyncDisposition, results []BackendSubmissionResult, syncErr, commitFail *Error) {
	e.mu.Lock()
	if err := ctx.Err(); err != nil {
		e.mu.Unlock()
		return "", "", nil, nil, ctxErr(err)
	}
	if err := e.needRunningLocked(); err != nil {
		e.mu.Unlock()
		return "", "", nil, nil, err
	}
	syncSettings, lim := e.settings.Value.Sync, e.settings.Value.Limits
	var workContext context.Context
	if entry := e.submissions[req.RequestID]; entry != nil && entry.cancel != nil {
		workContext = ctx
	}
	e.mu.Unlock()

	if req.localOnly {
		return "", SyncNotRequested, nil, nil, nil
	}
	backends := e.selectBackends(req.BackendIDs)
	all := func(d BackendDisposition) []BackendSubmissionResult {
		out := make([]BackendSubmissionResult, len(backends))
		for i, b := range backends {
			out[i] = BackendSubmissionResult{BackendID: b.ID(), Disposition: d}
		}
		return out
	}
	switch {
	case !syncSettings.Enabled:
		return "", SyncDisabled, all(BackendDisabled), nil, nil
	case (req.Origin == OriginClipboard || req.Origin == originAutomatic) && !syncSettings.Automatic:
		return "", SyncNotRequested, all(BackendNotRequested), nil, nil
	case !processed.policy.Sync:
		return "", SyncNotRequested, all(BackendNotRequested), nil, nil
	case wantsLAN(req, syncSettings) && (processed.directoryPreparationErr != nil || len(processed.c.parts) > wire.MaxParts || crossNetworkFilesTooLarge(processed.c.parts, syncSettings.CrossNetworkFileMaxBytes)):
		h := &dispatchHost{e: e, req: req, hash: hash, c: processed.c, traceID: traceID, attemptID: attemptID}
		return e.dispatchLAN(ctx, h, backends, backendView{workContext: workContext})
	case directoryReference(processed.c) && !processed.crossNetworkFileBlocked && processed.directoryPreparationErr == nil:
		return "", SyncNotRequested, all(BackendNotRequested), nil, nil
	case req.Origin != OriginExplicit && (processed.crossNetworkFileBlocked || crossNetworkFilesTooLarge(processed.c.parts, syncSettings.CrossNetworkFileMaxBytes)):
		processed.crossNetworkFileBlocked = true
		return "", SyncPolicyFilter, all(BackendAutoFileTooLarge), nil, nil
	case processed.directoryPreparationErr != nil:
		results := all(BackendFailed)
		for i := range results {
			results[i].Error = cloneError(processed.directoryPreparationErr)
		}
		return "", SyncFailed, results, cloneError(processed.directoryPreparationErr), nil
	case len(processed.c.parts) > wire.MaxParts:
		return "", SyncPolicyFilter, all(BackendPolicyFiltered), nil, nil
	case len(backends) == 0:
		return "", SyncNoBackend, nil, nil, nil
	}

	sendSeq := processed.sendSequence
	for _, b := range backends {
		if sendSeq != 0 || b.Kind() != TransportPeerSessions {
			continue
		}
		var err error
		sendSeq, err = e.st.NextSendSequence(ctx)
		if err != nil {
			failure := historyStoreErr(err)
			results := all(BackendFailed)
			for i := range results {
				results[i].Error = failure
			}
			return "", SyncFailed, results, failure, nil
		}
		break
	}

	c := processed.c
	cs := e.cs
	cs.mu.Lock()
	c.refs++ // dispatch owns a reference until an operation takes it over
	cs.mu.Unlock()
	host := &dispatchHost{e: e, req: req, hash: hash, c: c, traceID: traceID, attemptID: attemptID}
	transfer, tsMs := wire.NewID(), time.Now().UnixMilli()
	dispatchTrace := e.inheritTrace(context.Background(), ctx)
	manual := req.Origin == OriginExplicit
	files := hasFiles(c)

	for _, b := range backends {
		res := BackendSubmissionResult{BackendID: b.ID()}
		pol := e.policyOf(b.ID())
		var set sendSet
		var viewErr *Error
		if backend, ok := b.(*pluginBackend); files && ok && backend.spec.ExternalChannels {
			if backend.imageFilesAsImages && pol.Images && len(req.DeviceIDs) == 0 {
				if len(backend.enabledChannels()) == 0 {
					res.Disposition = BackendNoTargets
					results = append(results, res)
					continue
				}
				set, viewErr = e.imageFileSendSet(ctx, c)
			}
		} else if !files || pol.Files {
			set = buildBackendSendSet(c, pol, b.ID() == BackendTailcat)
		}
		switch {
		case viewErr != nil:
			res.Disposition, res.Error = BackendFailed, viewErr
		case len(set.parts) == 0:
			res.Disposition = BackendPolicyFiltered
		case !manual && fileTooLarge(set, pol.AutoFileMaxBytes):
			res.Disposition = BackendAutoFileTooLarge
		case b.Kind() == TransportPeerSessions && crossNetworkFilesTooLarge(set.parts, syncSettings.CrossNetworkFileMaxBytes):
			res.Disposition, res.Error = BackendFailed, crossNetworkFileLimitError()
		default:
			if lerr := checkLimits(set, lim); lerr != nil {
				res.Disposition, res.Error = BackendFailed, lerr
				break
			}
			var filtered bool
			queued, err := b.Submit(ctx, backendView{
				workContext:      workContext,
				traceCtx:         dispatchTrace,
				set:              set,
				id:               transfer,
				tsMs:             tsMs,
				sendSeq:          sendSeq,
				reconnectCatchup: processed.reconnectCatchup,
				devices:          req.DeviceIDs,
				manual:           manual,
				backendPolicy:    pol,
				filtered:         &filtered,
			}, host)
			switch {
			case queued:
				res.Disposition = BackendQueued
			case err != nil && err.Code == CodeSyncDisabled:
				res.Disposition = BackendDisabled
			case err != nil:
				res.Disposition, res.Error = BackendFailed, err
			case filtered:
				res.Disposition = BackendPolicyFiltered
			default:
				res.Disposition = BackendNoTargets
			}
		}
		results = append(results, res)
	}
	host.finish()
	if host.op == nil {
		cs.unref(c) // nothing took the reference over
	}
	return e.aggregate(host, results)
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
