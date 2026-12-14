package submission

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
)

const originAutomatic operations.Origin = "automatic"

// SubmitRequest names leased content to send.
type SubmitRequest struct {
	RequestID           ids.Request
	LeaseID             content.LeaseID
	Origin              operations.Origin
	BackendIDs          []ids.Plugin
	DeviceIDs           []ids.Device
	History             ids.History
	ExcludeOriginDevice ids.Device
	Restored            bool
	ReconnectCatchup    bool
	LocalOnly           bool
	UserInitiated       bool
	SuppressCue         bool
	automaticHash       [sha256.Size]byte
	action              *actionRun
	traceCtx            context.Context
}

// CommitRequest processes leased content and separates commit from sync dispatch.
type CommitRequest struct {
	RequestID       ids.Request
	LeaseID         content.LeaseID
	BackendIDs      []ids.Plugin
	DeviceIDs       []ids.Device
	WritebackGuard  *operations.WritebackGuard
	LocalOnly       bool
	SuppressCue     bool
	CancelOnContext bool
}

// AutomaticTextRequest processes a host text capture without touching clipboard state.
type AutomaticTextRequest struct {
	RequestID ids.Request
	Text      string
}

// SendHistoryRequest sends an existing history record without creating a new record.
type SendHistoryRequest struct {
	RequestID       ids.Request
	HistoryID       ids.History
	BackendIDs      []ids.Plugin
	DeviceIDs       []ids.Device
	CancelOnContext bool
}

// Service owns submission idempotency, directory preparation, processor execution,
// action execution, Cue matching, and atomic history+dispatch publication.
type Service struct {
	directoryProbe directoryProbe

	instance         ids.Instance
	rt               *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ev               *events.Stream[events.Kind, events.ObjectRef]
	ops              *operations.RequestIndex
	pol              *policy.Store
	cs               *content.Store
	hist             *history.Records
	dev              *devices.Service
	deliv            *delivery.Service
	plugins          *plugins.Registry[delivery.Backend]
	obs              *observability.Service
	log              *slog.Logger
	noPersistDefault bool
	cueEnabled       func() bool
	onCueMatch       func(CueMatch)

	suppressEcho           func(context.Context, *content.Object, time.Time) bool
	evictHistory           func(int64) bool
	recordHistoryEvictions func(int64, []history.Eviction)
	enqueueEnrichment      func(int64, string, string, []string)
}

// ServiceConfig wires dependencies for submission.Service.
type ServiceConfig struct {
	Instance               ids.Instance
	Runtime                *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Events                 *events.Stream[events.Kind, events.ObjectRef]
	Ops                    *operations.RequestIndex
	Policy                 *policy.Store
	Content                *content.Store
	History                *history.Records
	Devices                *devices.Service
	Delivery               *delivery.Service
	Plugins                *plugins.Registry[delivery.Backend]
	Obs                    *observability.Service
	Logger                 *slog.Logger
	NoPersistDefault       bool
	CueEnabled             func() bool
	OnCueMatch             func(CueMatch)
	EvictHistory           func(int64) bool
	RecordHistoryEvictions func(int64, []history.Eviction)
	EnqueueEnrichment      func(int64, string, string, []string)
}

func NewService(cfg ServiceConfig) *Service {
	return &Service{
		instance:               cfg.Instance,
		rt:                     cfg.Runtime,
		ev:                     cfg.Events,
		ops:                    cfg.Ops,
		pol:                    cfg.Policy,
		cs:                     cfg.Content,
		hist:                   cfg.History,
		dev:                    cfg.Devices,
		deliv:                  cfg.Delivery,
		plugins:                cfg.Plugins,
		obs:                    cfg.Obs,
		log:                    cfg.Logger,
		noPersistDefault:       cfg.NoPersistDefault,
		cueEnabled:             cfg.CueEnabled,
		onCueMatch:             cfg.OnCueMatch,
		evictHistory:           cfg.EvictHistory,
		recordHistoryEvictions: cfg.RecordHistoryEvictions,
		enqueueEnrichment:      cfg.EnqueueEnrichment,
	}
}

// SetSuppressEcho installs the clipboard echo-suppression check owned by Layer 6 Clipboard.
func (s *Service) SetSuppressEcho(fn func(context.Context, *content.Object, time.Time) bool) {
	s.suppressEcho = fn
}

// NotifyObservers forwards an observer event through the plugin chain.
func (s *Service) NotifyObservers(kind string, objectIDs ...string) {
	s.plugins.Chain.Notify(kind, objectIDs...)
}

// ImportContent stores content under mutation admission and returns a lease.
func (s *Service) ImportContent(ctx context.Context, in content.Input) (content.Handle, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	return s.ImportContentUnadmitted(ctx, in)
}

// ImportContentUnadmitted stores content when the caller already holds admission or runs internally.
func (s *Service) ImportContentUnadmitted(ctx context.Context, in content.Input) (content.Handle, error) {
	s.rt.Lock()
	limit := s.pol.Settings.Limits.MaxTotalBytes
	s.rt.Unlock()
	return s.cs.Import(ctx, in, limit, s.evictHistory, s.deliv.WantsClipboardFileImageNow)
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
		return Action(req.action.act.key(), string(req.action.source))
	case req.History != "":
		return Send(string(req.History), "history", req.BackendIDs, req.DeviceIDs, false, false, false)
	default:
		return Send(string(req.LeaseID), string(req.Origin), req.BackendIDs, req.DeviceIDs, req.LocalOnly, req.UserInitiated, req.SuppressCue)
	}
}

// Lifetime returns ctx when cancelOnContext is opted in, otherwise context.Background().
func Lifetime(ctx context.Context, cancelOnContext bool) context.Context {
	if cancelOnContext {
		return ctx
	}
	return context.Background()
}

// AdmitObservationLocked admits a clipboard observation submission under Runtime.Lock.
func (s *Service) AdmitObservationLocked(lifetime context.Context, req SubmitRequest) (*operations.SubmissionEntry, *fault.Error) {
	return s.admitSubmissionLocked(lifetime, req, false)
}

// Admission, request ownership and worker registration are atomic with Stop.
func (s *Service) admitSubmissionLocked(lifetime context.Context, req SubmitRequest, checkTargets bool) (*operations.SubmissionEntry, *fault.Error) {
	key := operations.Key{Kind: string(operations.OperationSend), Digest: submissionHash(req)}
	now := time.Now()
	if old, err := s.findSubmissionLocked(req.RequestID, req.History, key, now); old != nil || err != nil {
		if old != nil && old.Cancel != nil && lifetime.Done() != nil && req.Origin != operations.OriginClipboard {
			context.AfterFunc(lifetime, old.Cancel)
		}
		return old, err
	}
	if err := lifetime.Err(); err != nil {
		return nil, fault.Context(err)
	}
	if checkTargets {
		if err := s.validateTargetsLocked(req); err != nil {
			return nil, err
		}
	}
	if err := s.rt.NeedRunningLocked(); err != nil {
		return nil, err
	}
	var c *content.Object
	if req.action == nil && req.History == "" {
		var err *fault.Error
		c, err = s.cs.Lookup(req.LeaseID, true)
		if err != nil {
			return nil, err
		}
		if c == nil {
			return nil, fault.New(fault.ResourceExpired, "the lease is no longer valid")
		}
	}
	entry, err := s.ops.AdmitResult(req.RequestID, key)
	if err != nil {
		if c != nil {
			s.cs.Drop(c)
		}
		return nil, err
	}
	trace := submissionTrace{action: actionAudit{generation: s.obs.Generation(), started: now}}
	entry.SubmissionResult = operations.SubmissionResult{RequestID: req.RequestID, Phase: operations.SubmissionProcessing, ItemID: ids.Item(s.instance.Next())}
	entry.Done = make(chan struct{})
	workCtx, cancel := lifecycle.DeriveContext(s.rt.Run(), lifetime)
	entry.Cancel = cancel
	s.submissionChangedLocked(req.RequestID)
	s.rt.Workers.Go(func() {
		s.runSubmission(workCtx, req, entry, c, trace)
	})
	return entry, nil
}

func (s *Service) findSubmissionLocked(id ids.Request, historyID ids.History, key operations.Key, now time.Time) (*operations.SubmissionEntry, *fault.Error) {
	entry, op, err := s.ops.Match(id, key, now)
	if entry != nil || op == "" || err != nil {
		return entry, err
	}
	entry = &operations.SubmissionEntry{Done: make(chan struct{})}
	entry.SubmissionResult = operations.SubmissionResult{RequestID: id, HistoryID: historyID, Phase: operations.SubmissionCommitted, OperationID: op, SyncDisposition: operations.SyncQueued}
	close(entry.Done)
	return entry, nil
}

func (s *Service) submissionChangedLocked(id ids.Request) {
	if ValidExternalID(string(id)) {
		s.ev.Publish([]events.ObjectRef{{Type: "submission", ID: string(id)}}, events.Submissions)
	}
}

type preparedSubmission struct {
	content  *ProcessedContent
	history  *history.Prepared
	effect   *operations.ActionEffect
	dispatch *delivery.SubmissionDispatch
	result   operations.SubmissionResult
}

type submissionTrace struct {
	rootEnd, commitEnd func(observability.TraceSpanFinish)
	kind               observability.DiagnosticContentKind
	actionCategory     string
	action             actionAudit
	traceID, attemptID string
	guardReason        string
}

func (s *Service) runSubmission(ctx context.Context, req SubmitRequest, entry *operations.SubmissionEntry, input *content.Object, trace submissionTrace) {
	ctx = s.obs.InheritTrace(ctx, req.traceCtx)
	trace.rootEnd, trace.commitEnd = observability.NoopTraceEnd, observability.NoopTraceEnd
	trace.kind = observability.DiagnosticKind(input)
	var prepared preparedSubmission
	prepared.result = operations.SubmissionResult{RequestID: req.RequestID, Phase: operations.SubmissionCommitted, Stage: "complete", HistoryID: req.History}
	var failure *fault.Error
	switch {
	case req.action != nil:
		trace.actionCategory = "external"
		if req.action.act.hostOwned || strings.HasPrefix(string(req.action.act.plugin.ID), "builtin.") {
			trace.actionCategory = "builtin"
		}
		ctx, trace.rootEnd = s.obs.StartSpan(ctx, observability.TraceSpanSpec{Name: "unic.action"})
		input, prepared.effect, failure = req.action.produce(ctx, s, &trace.action)
	case req.Origin == operations.OriginClipboard:
		ctx, trace.rootEnd = s.obs.StartSpan(ctx, observability.TraceSpanSpec{Name: "unic.observe", ContentKind: trace.kind})
	}
	if failure == nil && prepared.effect == nil {
		ctx, trace.commitEnd = s.obs.StartSpan(ctx, observability.TraceSpanSpec{Name: "unic.commit", ContentKind: trace.kind})
		failure = s.prepareSubmission(ctx, &req, entry, input, &prepared, &trace)
	}
	evictions, dispatchErr := s.publishSubmission(ctx, req, entry, &prepared, failure)
	if entry.OperationID == "" {
		defer entry.Cancel()
	}
	prepared.history.Discard(s.hist.Dir)
	s.recordSubmission(req, entry, prepared.content, &trace)
	if prepared.dispatch != nil {
		prepared.dispatch.Finish(dispatchErr)
	}
	if entry.HistoryID != "" {
		s.finalizeCommittedHistory(req, entry, &prepared, evictions, trace.action.generation)
	}
	if prepared.content != nil {
		s.cs.Drop(prepared.content.Content)
	}
	s.completeSubmission(ctx, req, entry, &trace)
}

func (s *Service) finalizeCommittedHistory(req SubmitRequest, entry *operations.SubmissionEntry, prepared *preparedSubmission, evictions []history.Eviction, generation int64) {
	s.deliv.LinkHistory(entry.HistoryID, entry.OperationID, entry.BackendResults)
	if prepared.history == nil {
		return
	}
	if s.recordHistoryEvictions != nil {
		s.recordHistoryEvictions(generation, evictions)
	}
	if s.enqueueEnrichment != nil {
		s.enqueueEnrichment(generation, string(entry.HistoryID), prepared.history.Item.Kind, prepared.content.Policy.Tags)
	}
	s.NotifyObservers(plugin.EventCommitted, string(entry.HistoryID))
	if !req.SuppressCue {
		s.PublishCue(entry.HistoryID, prepared.content)
	}
}

func (s *Service) prepareSubmission(ctx context.Context, req *SubmitRequest, entry *operations.SubmissionEntry, input *content.Object, p *preparedSubmission, trace *submissionTrace) *fault.Error {
	var err *fault.Error
	if req.History != "" {
		input, err = s.hist.LoadContent(string(req.History), true)
		if err != nil {
			return err
		}
	}
	if req.History != "" || req.action != nil {
		trace.kind = observability.DiagnosticKind(input)
	}
	if req.Origin == operations.OriginClipboard && !req.LocalOnly && !req.UserInitiated && s.suppressEcho != nil {
		req.LocalOnly = s.suppressEcho(ctx, input, trace.action.started)
	}
	origin, entryType := auditOriginEntry(*req)
	trace.traceID, trace.attemptID = s.obs.StartSubmission(trace.action.generation, origin, entryType, req.History, input)
	p.content, err = s.processSubmission(ctx, *req, entry, input)
	if err != nil {
		return err
	}
	if req.History == "" {
		trace.guardReason = s.obs.RecordProcessing(trace.traceID, p.content.AuditRecs, p.content.Policy.Persist, p.content.Policy.Sync)
	}
	if p.content.Policy.Persist {
		p.content.SendSequence, p.content.CatchupCandidate = s.deliv.PrepareCatchupCandidate(ctx, req.Origin, req.LocalOnly, req.History != "", len(req.BackendIDs) > 0 || len(req.DeviceIDs) > 0, p.content.Policy.Persist, p.content.Policy.Sync, p.content.Content)
		p.history, err = s.PrepareHistory(ctx, p.content)
		if err != nil {
			return err
		}
	}
	p.dispatch = &delivery.SubmissionDispatch{Published: make(chan struct{})}
	d := &p.result
	d.ItemID = entry.ItemID
	if p.history != nil {
		d.HistoryID = ids.History(p.history.Item.ID)
	}
	d.OperationID, d.SyncDisposition, d.BackendResults, d.SyncError, err = s.PrepareDispatch(ctx, *req, p.content, trace.traceID, trace.attemptID, p.dispatch)
	return err
}

func (s *Service) processSubmission(ctx context.Context, req SubmitRequest, entry *operations.SubmissionEntry, c *content.Object) (*ProcessedContent, *fault.Error) {
	var transferErr *fault.Error
	if content.DirectoryReference(c) {
		s.rt.Lock()
		sy := s.pol.Settings.Sync
		s.rt.Unlock()
		automatic := AutomaticDirectory(req.LocalOnly, sy)
		if req.Origin == operations.OriginExplicit || automatic {
			snapshot, err := s.prepareDirectory(ctx, c, entry)
			switch {
			case err == nil:
				s.cs.Drop(c)
				c = snapshot
			case delivery.WantsLAN(dispatchRequest(req), sy) && err.Code == fault.LimitExceeded, req.Origin != operations.OriginExplicit && ctx.Err() == nil:
				transferErr = err
			default:
				s.cs.Drop(c)
				return nil, err
			}
		}
	}
	s.setSubmissionStage(entry, "processing")
	if req.History != "" {
		return &ProcessedContent{Content: c, Policy: plugin.Policy{Sync: true}, DirectoryPreparationErr: transferErr}, nil
	}
	origin := PipelineOrigin{Kind: "explicit"}
	switch {
	case req.action != nil:
		origin = PipelineOrigin{Kind: "action", PluginID: string(req.action.act.plugin.ID)}
	case req.Origin == operations.OriginClipboard || req.Origin == originAutomatic:
		origin.Kind = "local_system"
	}
	pc, err := s.ProcessContent(ctx, PipelineCaptured, c, origin)
	if err != nil {
		return nil, err
	}
	if req.action != nil {
		pc.Policy.Persist = true
	}
	pc.CrossNetworkFileBlocked = req.Origin != operations.OriginExplicit && transferErr == errDirectoryCrossNetworkLimit
	pc.DirectoryPreparationErr = transferErr
	return pc, nil
}

func (s *Service) checkSubmissionLocked(ctx context.Context) *fault.Error {
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	return s.rt.NeedRunningLocked()
}

// publishSubmission is the only visible transition out of processing.
// Acquire all four locks in publication order. The durable transaction is
// irreversible: cancellation after it may stop dispatch but cannot undo it.
func (s *Service) publishSubmission(ctx context.Context, req SubmitRequest, entry *operations.SubmissionEntry, p *preparedSubmission, failure *fault.Error) ([]history.Eviction, *fault.Error) {
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	if p.history != nil {
		defer s.hist.BeginPublication()()
	}
	s.rt.Lock()
	defer s.rt.Unlock()

	var evictions []history.Eviction
	if failure == nil {
		failure = s.checkSubmissionLocked(ctx)
	}
	if failure == nil && p.history != nil {
		evictions, failure = s.CommitPreparedHistoryLocked(ctx, p.content, p.history, nil, false)
	}
	op := s.deliv.LookupSendLocked(p.result.OperationID)
	dispatchErr := failure
	entry.LocalOnly = req.LocalOnly
	if failure != nil {
		entry.Phase, entry.Stage, entry.Error = operations.SubmissionFailed, "failed", cloneError(failure)
	} else {
		if op != nil {
			dispatchErr = recheckDispatch(&p.result, p.dispatch.Settings, s.pol.Settings)
		}
		entry.SubmissionResult, entry.Effect = p.result, p.effect
	}
	s.ops.CompleteResult(req.RequestID, entry.OperationID, time.Now())
	if p.history != nil && failure == nil {
		s.PublishHistoryLocked(entry.HistoryID, evictions)
	}
	if op != nil && dispatchErr != nil {
		s.ops.Drop(op.Op.ID)
	}
	if entry.OperationID != "" {
		op.Op.HistoryID = entry.HistoryID
		p.dispatch.Targets = p.dispatch.Host.PendingAudit
		p.dispatch.Host.PendingAudit = nil
		op.Unpublished = false
		s.deliv.SendChangedLocked(op)
	}
	s.submissionChangedLocked(req.RequestID)
	return evictions, dispatchErr
}

func recheckDispatch(d *operations.SubmissionResult, before, current policy.Settings) *fault.Error {
	if !current.Sync.Enabled {
		d.OperationID, d.SyncDisposition = "", operations.SyncDisabled
		for i := range d.BackendResults {
			d.BackendResults[i].Disposition, d.BackendResults[i].Error = delivery.BackendDisabled, nil
		}
		return fault.New(fault.SyncDisabled, "sync is paused")
	}
	if current.Sync == before.Sync && current.Limits == before.Limits && maps.Equal(current.BackendPolicies, before.BackendPolicies) {
		d.Stage = "sending"
		return nil
	}
	d.OperationID, d.SyncDisposition = "", operations.SyncFailed
	d.SyncError = fault.Retryable(fault.New(fault.Conflict, "sync policy changed during preparation"))
	for i := range d.BackendResults {
		if d.BackendResults[i].Disposition == delivery.BackendQueued {
			d.BackendResults[i].Disposition, d.BackendResults[i].Error = delivery.BackendFailed, cloneError(d.SyncError)
		}
	}
	return d.SyncError
}

func (s *Service) recordSubmission(req SubmitRequest, entry *operations.SubmissionEntry, pc *ProcessedContent, trace *submissionTrace) {
	if pc != nil && req.History == "" {
		s.obs.RecordCommit(trace.traceID, entry.HistoryID, pc.Policy.Persist, entry.Error, trace.guardReason)
	}
	var childTrace string
	if req.action != nil && entry.HistoryID != "" && trace.traceID != "" {
		childTrace = trace.traceID
		s.obs.Recorder().UpdateTrace(childTrace, func(update *audit.TraceUpdate) {
			update.ParentTraceID = trace.action.sourceTrace
		})
	}
	if entry.HistoryID != "" && entry.OperationID == "" {
		reason := trace.guardReason
		if entry.SyncDisposition == operations.SyncPolicyFilter && pc.CrossNetworkFileBlocked {
			reason = audit.ReasonLargeFileAutoSyncBlocked
		}
		s.obs.RecordSyncSkipped(trace.traceID, trace.attemptID, auditTriggerForRequest(req), entry.SyncDisposition, entry.SyncError, reason)
	}
	if req.action != nil {
		trace.action.finish(s, req.action, childTrace, entry.Error)
	}
}

func (s *Service) completeSubmission(ctx context.Context, req SubmitRequest, entry *operations.SubmissionEntry, trace *submissionTrace) {
	outcome, code := observability.DiagnosticOutcome(entry.Error)
	trace.commitEnd(observability.TraceSpanFinish{Result: outcome, Code: code, ContentKind: trace.kind})
	trace.rootEnd(observability.TraceSpanFinish{Result: outcome, Code: code, ContentKind: trace.kind, ActionCategory: trace.actionCategory})
	close(entry.Done)

	switch {
	case req.action != nil:
		event := observability.ProductEvent{Name: "action_completed", Result: string(outcome), Code: code, ActionCategory: trace.actionCategory}
		if entry.Effect == nil {
			event.ContentKind = trace.kind
		}
		s.obs.ProductEvent(ctx, event)
	case req.Origin == operations.OriginExplicit && entry.OperationID == "":
		result := string(outcome)
		switch {
		case entry.SyncDisposition == operations.SyncFailed:
			result = "failed"
			if entry.SyncError != nil {
				code = entry.SyncError.Code
			}
		case entry.Error == nil:
			result = "skipped"
		}
		s.obs.ProductEvent(ctx, observability.ProductEvent{Name: "manual_send_completed", Result: result, Code: code, ContentKind: trace.kind})
	case req.Origin == operations.OriginClipboard && entry.Error == nil:
		s.obs.ProductEvent(ctx, observability.ProductEvent{Name: "daily_active"})
	}
	s.obs.Diagnostic(ctx, observability.DiagnosticRecord{Stage: "commit", Result: outcome, Backend: "none", ContentKind: trace.kind, Code: code, Duration: time.Since(trace.action.started)})
	if s.log != nil && entry.Effect == nil {
		if entry.Error == nil {
			s.log.DebugContext(ctx, "pipeline.completed", "stage", "commit", "result", "succeeded")
		} else {
			s.log.WarnContext(ctx, "pipeline.failed", "stage", "commit", "code", string(code))
		}
	}
}

func dispatchRequest(req SubmitRequest) delivery.DispatchRequest {
	return delivery.DispatchRequest{
		RequestID:           req.RequestID,
		HistoryID:           req.History,
		Origin:              req.Origin,
		Restored:            req.Restored,
		ReconnectCatchup:    req.ReconnectCatchup,
		LocalOnly:           req.LocalOnly,
		IsAction:            req.action != nil,
		BackendIDs:          req.BackendIDs,
		DeviceIDs:           req.DeviceIDs,
		ExcludeOriginDevice: req.ExcludeOriginDevice,
		AuditTrigger:        auditTriggerForRequest(req),
	}
}

func (s *Service) PrepareDispatch(ctx context.Context, req SubmitRequest, processed *ProcessedContent, traceID, attemptID string, preparation *delivery.SubmissionDispatch) (ids.Operation, operations.SyncDisposition, []delivery.BackendSubmissionResult, *fault.Error, *fault.Error) {
	payload := delivery.DispatchPayload{
		Content:                 processed.Content,
		Sync:                    processed.Policy.Sync,
		SendSequence:            processed.SendSequence,
		ReconnectCatchup:        processed.ReconnectCatchup,
		DirectoryPreparationErr: processed.DirectoryPreparationErr,
		CrossNetworkFileBlocked: processed.CrossNetworkFileBlocked,
	}
	id, disp, res, syncErr, commitFail := s.deliv.PrepareDispatch(ctx, dispatchRequest(req), &payload, traceID, attemptID, preparation)
	processed.CrossNetworkFileBlocked = payload.CrossNetworkFileBlocked
	return id, disp, res, syncErr, commitFail
}

// DispatchRestored dispatches an already-restored history record without a new commit or processors.
func (s *Service) DispatchRestored(ctx context.Context, auditGen int64, req SubmitRequest, c *content.Object, syncAllowed bool) (ids.Operation, operations.SyncDisposition, *fault.Error) {
	origin, entryType := auditOriginEntry(req)
	traceID, attemptID := s.obs.StartSubmission(auditGen, origin, entryType, req.History, c)
	pc := &ProcessedContent{Content: c, Policy: plugin.Policy{Sync: syncAllowed}}
	id, disp, results, syncErr, fail := s.PrepareDispatch(ctx, req, pc, traceID, attemptID, nil)
	if fail != nil {
		return id, operations.SyncFailed, fail
	}
	if id == "" {
		s.obs.RecordSyncSkipped(traceID, attemptID, auditTriggerForRequest(req), disp, syncErr, "")
	}
	s.deliv.LinkHistory(req.History, id, results)
	return id, disp, syncErr
}

// SubmitContent sends leased content to the devices connected right now.
func (s *Service) SubmitContent(ctx context.Context, req SubmitRequest) (ids.Operation, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.Origin != operations.OriginExplicit {
		return "", fault.New(fault.InvalidArgument, "only explicit submissions are accepted; the clipboard path goes through ObserveClipboard")
	}
	if !ValidExternalID(string(req.RequestID)) {
		return "", fault.New(fault.InvalidArgument, "invalid submission RequestID")
	}
	return s.submit(ctx, req)
}

// SubmitInternal submits a request directly without origin/RequestID external validation (for tests).
func (s *Service) SubmitInternal(ctx context.Context, req SubmitRequest) (ids.Operation, error) {
	return s.submit(ctx, req)
}

func (s *Service) submit(ctx context.Context, req SubmitRequest) (ids.Operation, error) {
	req.BackendIDs, req.DeviceIDs = slices.Clone(req.BackendIDs), slices.Clone(req.DeviceIDs)
	req.traceCtx = s.obs.InheritTrace(context.Background(), ctx)
	s.rt.Lock()
	entry, err := s.admitSubmissionLocked(context.Background(), req, false)
	s.rt.Unlock()
	if err != nil {
		return "", err
	}
	if err := entry.Wait(ctx); err != nil {
		return "", err
	}
	if failure := entry.LegacyErr(); failure != nil {
		return entry.OperationID, failure
	}
	return entry.OperationID, nil
}

// CommitContent processes leased content and reports the commit and the sync decision separately.
func (s *Service) CommitContent(ctx context.Context, req CommitRequest) (operations.SubmissionResult, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return operations.SubmissionResult{}, gerr
	}
	defer release()
	if !ValidExternalID(string(req.RequestID)) {
		return operations.SubmissionResult{}, fault.New(fault.InvalidArgument, "invalid submission RequestID")
	}
	if req.WritebackGuard != nil {
		return operations.SubmissionResult{}, fault.New(fault.Unsupported, "automatic writeback is not implemented")
	}
	if req.LocalOnly && (req.BackendIDs != nil || req.DeviceIDs != nil) {
		return operations.SubmissionResult{}, fault.New(fault.InvalidArgument, "local-only commit cannot select sync targets")
	}
	return s.commitSubmission(ctx, SubmitRequest{
		RequestID: req.RequestID, LeaseID: req.LeaseID, Origin: operations.OriginExplicit,
		BackendIDs: req.BackendIDs, DeviceIDs: req.DeviceIDs, LocalOnly: req.LocalOnly, SuppressCue: req.SuppressCue,
	}, req.CancelOnContext)
}

// CommitAutomaticText processes a host capture without changing clipboard state.
func (s *Service) CommitAutomaticText(ctx context.Context, req AutomaticTextRequest) (operations.SubmissionResult, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return operations.SubmissionResult{}, err
	}
	defer release()
	if !ValidExternalID(string(req.RequestID)) || req.Text == "" {
		return operations.SubmissionResult{}, fault.New(fault.InvalidArgument, "automatic text capture requires a RequestID and text")
	}
	hash := AutomaticText(req.Text)
	s.rt.Lock()
	entry, err := s.findSubmissionLocked(req.RequestID, "", operations.Key{Kind: string(operations.OperationSend), Digest: hash}, time.Now())
	s.rt.Unlock()
	if err != nil {
		return operations.SubmissionResult{}, err
	}
	if entry != nil {
		return entry.WaitResult(ctx)
	}
	handle, importErr := s.ImportContentUnadmitted(ctx, content.Input{Representations: []content.RepresentationInput{
		{MIME: content.MimeText, Size: int64(len(req.Text)), Reader: strings.NewReader(req.Text)},
	}})
	if importErr != nil {
		return operations.SubmissionResult{}, importErr
	}
	defer func() { _ = s.cs.Release(handle.LeaseID) }()
	return s.commitSubmission(ctx, SubmitRequest{
		RequestID: req.RequestID, LeaseID: handle.LeaseID, Origin: originAutomatic, automaticHash: hash,
	}, false)
}

// SendHistory sends an existing history record without creating another record or running processors again.
func (s *Service) SendHistory(ctx context.Context, req SendHistoryRequest) (operations.SubmissionResult, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return operations.SubmissionResult{}, err
	}
	defer release()
	if !ValidExternalID(string(req.RequestID)) || req.HistoryID == "" || len(req.DeviceIDs) == 0 {
		return operations.SubmissionResult{}, fault.New(fault.InvalidArgument, "history send requires a RequestID, a HistoryID and selected devices")
	}
	return s.commitSubmission(ctx, SubmitRequest{
		RequestID: req.RequestID, History: req.HistoryID, Origin: operations.OriginExplicit,
		BackendIDs: req.BackendIDs, DeviceIDs: req.DeviceIDs,
	}, req.CancelOnContext)
}

func (s *Service) commitSubmission(ctx context.Context, req SubmitRequest, cancelOnContext bool) (operations.SubmissionResult, error) {
	var err *fault.Error
	req.BackendIDs, err = Selection("BackendIDs", req.BackendIDs)
	if err != nil {
		return operations.SubmissionResult{}, err
	}
	req.DeviceIDs, err = Selection("DeviceIDs", req.DeviceIDs)
	if err != nil {
		return operations.SubmissionResult{}, err
	}
	req.traceCtx = s.obs.InheritTrace(context.Background(), ctx)
	s.rt.Lock()
	entry, err := s.admitSubmissionLocked(Lifetime(ctx, cancelOnContext), req, true)
	s.rt.Unlock()
	if err != nil {
		return operations.SubmissionResult{}, err
	}
	return entry.WaitResult(ctx)
}

// GetSubmission returns the retained result of an accepted request.
func (s *Service) GetSubmission(ctx context.Context, id ids.Request) (operations.SubmissionResult, error) {
	if err := ctx.Err(); err != nil {
		return operations.SubmissionResult{}, fault.Context(err)
	}
	if !ValidExternalID(string(id)) {
		return operations.SubmissionResult{}, fault.New(fault.InvalidArgument, "invalid submission RequestID")
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	if s.rt.Closing() {
		return operations.SubmissionResult{}, fault.EngineClosed
	}
	s.ops.PruneResults(time.Now())
	entry := s.ops.Result(id)
	if entry == nil {
		return operations.SubmissionResult{}, fault.New(fault.NotFound, "no such submission (it may have expired)")
	}
	return entry.Snapshot(), nil
}

func (s *Service) validateTargetsLocked(req SubmitRequest) *fault.Error {
	backends := s.deliv.BackendsLocked()
	for _, id := range req.BackendIDs {
		if !slices.ContainsFunc(backends, func(b delivery.Backend) bool { return b.ID() == id }) {
			return fault.New(fault.InvalidArgument, "unknown sync backend")
		}
	}
	for _, id := range req.DeviceIDs {
		device, err := s.dev.GetDevice(string(id))
		if err != nil {
			return fault.New(fault.InvalidArgument, "unknown device")
		}
		if req.History != "" && device.Trust != devices.TrustTrusted {
			return fault.New(fault.InvalidArgument, "device is not paired")
		}
	}
	return nil
}

func (s *Service) setSubmissionStage(entry *operations.SubmissionEntry, stage string) {
	s.rt.Lock()
	entry.Stage = stage
	s.rt.Unlock()
}

// CancelSubmission cancels an in-flight submission request if still retained.
func (s *Service) CancelSubmission(ctx context.Context, id ids.Request) error {
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	entry := s.ops.Result(id)
	if entry == nil {
		return fault.New(fault.NotFound, "submission not found")
	}
	entry.Cancel()
	return nil
}
