package clipboard

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/plugin"
)

func (s *Service) InvalidateApplyLocked(syncPaused bool) {
	if t := s.state.Invalidate(syncPaused); t != nil {
		s.publishInvalidationLocked(t)
	}
}

func (s *Service) publishInvalidationLocked(t *applyTicket) {
	s.auditFinishApply(t, Failed, fault.Cancelled)
	if t.Host.Receipt != nil && t.Host.Receipt.SetState != nil {
		t.Host.Receipt.SetState(Available)
	}
	s.ev.Publish(nil, events.Apply, events.Received)
	if s.receipts != nil {
		s.receipts.ScheduleInbox()
	}
}

// BeginApply starts putting received content on the host's clipboard.
func (s *Service) BeginApply(ctx context.Context, req ApplyRequest) (ApplyTicket, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ApplyTicket{}, gerr
	}
	defer release()
	return s.beginApply(ctx, req, nil, &applyTicket{})
}

// BeginApplyHistory starts writing a stored history record to the host clipboard.
func (s *Service) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (ApplyTicket, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ApplyTicket{}, gerr
	}
	defer release()
	if req.HistoryID == "" {
		return ApplyTicket{}, fault.New(fault.InvalidArgument, "HistoryID is required")
	}
	c, lerr := s.hist.LoadContent(string(req.HistoryID), false)
	if lerr != nil {
		return ApplyTicket{}, lerr
	}
	defer s.cs.Drop(c)
	item, sourceErr := s.hist.Get(string(req.HistoryID), false)
	if sourceErr != nil {
		return ApplyTicket{}, sourceErr
	}
	return s.beginApply(ctx, ApplyRequest{ExpectedEpoch: req.ExpectedEpoch, ExpectedSequence: req.ExpectedSequence}, c,
		&applyTicket{HistoryID: string(req.HistoryID), Host: ApplyDetails{UserRestore: req.UserRestore, SourceKind: observability.ProductSource(item.OriginKind)}})
}

// beginApply serializes the same slot and lease handoff for both sources.
// Keep span creation outside both locks because the tracer belongs to the host.
func (s *Service) beginApply(ctx context.Context, req ApplyRequest, local *content.Object, t *applyTicket) (ApplyTicket, error) {
	s.state.Serial.Lock()
	s.rt.Lock()
	ticket, err := s.reserveApplyLocked(req, local, t)
	s.rt.Unlock()
	s.state.Serial.Unlock()
	if err != nil {
		return ApplyTicket{}, err
	}

	parent := context.Background()
	if t.Host.Receipt == nil {
		parent = s.obs.InheritTrace(parent, ctx)
	} else if t.Host.Receipt.TraceCtx != nil {
		parent = t.Host.Receipt.TraceCtx
	}
	_, end := s.obs.StartSpan(parent, observability.TraceSpanSpec{Name: "unic.apply", ContentKind: t.Host.Kind})
	s.attachApplyTrace(t, t.Host.Kind, end)
	return ticket, nil
}

func (s *Service) reserveApplyLocked(req ApplyRequest, c *content.Object, t *applyTicket) (ApplyTicket, *fault.Error) {
	if err := s.rt.NeedRunningLocked(); err != nil {
		if err.Code == fault.Suspended && c != nil {
			return ApplyTicket{}, fault.New(fault.Suspended, "the host suspended the engine")
		}
		return ApplyTicket{}, err
	}
	paused := c == nil && !s.pol.Settings.Sync.Enabled
	if err := s.state.CheckWrite(string(s.pol.Host.Apply), paused, req.ExpectedEpoch, req.ExpectedSequence); err != nil {
		return ApplyTicket{}, err
	}
	bp := policy.DefaultBackendPolicy()
	var peer string
	var sequence uint64
	if c == nil {
		if s.receipts == nil {
			return ApplyTicket{}, fault.New(fault.NotFound, "no such received content (it may have expired)")
		}
		rc, err := s.receipts.ReceiptForApplyLocked(req)
		if err != nil {
			return ApplyTicket{}, err
		}
		t.Host.Receipt, c, bp = rc, rc.Content, s.pol.BackendPolicyLocked(rc.Backend)
		if req.Automatic {
			peer, sequence = string(rc.PeerID), rc.SendSeq
		}
	}
	if !s.AppliableLocked(c, bp) {
		return ApplyTicket{}, fault.New(fault.Unsupported, "nothing in this content can be applied here")
	}

	t.Host.ContentID, t.Host.Kind, t.Host.Started = c.ID, observability.DiagnosticKind(c), time.Now()
	ticket := ApplyTicket{Token: ApplyToken(s.instance.Next()), ContentID: c.ID, LeaseID: s.cs.Share(c)}
	s.auditBeginApply(t, c)
	s.state.Begin(t, ticket.Token, peer, sequence)
	if t.Host.Receipt != nil {
		if t.Host.Receipt.SetState != nil {
			t.Host.Receipt.SetState(Applying)
		}
		s.ev.Publish(nil, events.Apply, events.Received)
	} else {
		s.ev.Publish(nil, events.Apply)
	}
	return ticket, nil
}

// AppliableLocked reports whether some part can be written by this host under sy.
func (s *Service) AppliableLocked(c *content.Object, sy policy.BackendSyncPolicy) bool {
	return slices.ContainsFunc(c.Parts, func(p *content.Part) bool {
		mime := p.Desc.MIME
		if p.Desc.Kind == content.PartFile || mime == directory.MIME {
			return sy.Files && s.pol.Host.WriteFiles
		}
		return slices.Contains(s.pol.Host.WriteFormats, mime) && policy.Rules(sy).Allows(policy.Send, false, mime)
	})
}

// ReportApplyResult closes an application.
func (s *Service) ReportApplyResult(ctx context.Context, r ApplyResult[content.LeaseID]) error {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return err
	}
	var report applyReport
	defer func() {
		release()
		report.emit(ctx, s)
	}()
	report, failure := s.reportApply(r)
	if report.history != "" && s.hist != nil && s.st != nil {
		if s.hist.Touch(string(report.history)) {
			s.rt.Lock()
			s.ev.Publish([]events.ObjectRef{{Type: "history", ID: string(report.history)}}, events.History)
			s.rt.Unlock()
		}
	}
	if failure != nil {
		return failure
	}
	return nil
}

type applyReport struct {
	history    ids.History
	product    observability.ProductEvent
	diagnostic *observability.DiagnosticRecord
	endTrace   func(observability.TraceSpanFinish)
}

func (r applyReport) emit(ctx context.Context, s *Service) {
	if r.product.Name != "" {
		s.obs.ProductEvent(ctx, r.product)
	}
	d := r.diagnostic
	if d == nil {
		return
	}
	if r.endTrace != nil {
		r.endTrace(observability.TraceSpanFinish{Result: d.Result, Code: d.Code, ContentKind: d.ContentKind})
	}
	s.obs.Diagnostic(ctx, *d)
	if s.log != nil {
		s.log.DebugContext(ctx, "pipeline.completed", "stage", "apply", "result", string(d.Result))
	}
}

func (s *Service) reportApply(r ApplyResult[content.LeaseID]) (applyReport, *fault.Error) {
	if err := r.Validate(); err != nil {
		return applyReport{}, err
	}
	s.state.Serial.Lock()
	defer s.state.Serial.Unlock()
	s.rt.Lock()
	t, failure := s.state.Reporting(r)
	s.rt.Unlock()
	if t == nil {
		return applyReport{}, failure
	}

	var key string
	if r.Outcome == Applied {
		c, err := s.cs.Lookup(r.BaselineLeaseID, true)
		if err != nil {
			return applyReport{}, err
		}
		if c != nil {
			defer s.cs.Drop(c)
		}
		key = content.Key(c)
	}

	s.rt.Lock()
	defer s.rt.Unlock()
	done, conflict := s.state.Finish(r, key)
	if done.State != "" {
		s.auditFinishApply(t, done.State, done.Code)
		if t.Host.Receipt != nil && t.Host.Receipt.SetState != nil {
			t.Host.Receipt.SetState(done.State)
		}
	}
	var report applyReport
	report.diagnostic, report.endTrace = s.claimApplyDiagnosticLocked(t, observability.DiagnosticResult(done.Diagnostic), done.Code)
	s.ev.Publish(nil, events.Apply, events.Received)
	if s.receipts != nil {
		s.receipts.ScheduleInbox()
	}
	if done.State != Applied {
		return report, conflict
	}
	if r.Epoch != "" && s.receipts != nil {
		s.receipts.DeferCatchupApplicationsLocked()
	}
	report.history = ids.History(t.HistoryID)
	if t.Host.UserRestore {
		report.product = observability.ProductEvent{Name: "history_applied", Result: "succeeded", SourceKind: t.Host.SourceKind}
	} else if rc := t.Host.Receipt; rc != nil && rc.PeerID != "" && rc.ChannelID == "" {
		report.product = observability.ProductEvent{Name: "remote_content_applied", Result: "succeeded", ContentKind: t.Host.Kind, SourceKind: "remote"}
	}
	if report.history != "" {
		s.sub.NotifyObservers(plugin.EventPasted, t.HistoryID)
	}
	return report, nil
}

func (s *Service) claimApplyDiagnosticLocked(write *applyTicket, result observability.DiagnosticResult, code fault.Code) (*observability.DiagnosticRecord, func(observability.TraceSpanFinish)) {
	t := &write.Host
	if t.DiagnosticRecorded {
		return nil, nil
	}
	t.DiagnosticRecorded = true
	endTrace := t.TraceEnd
	t.TraceEnd = nil
	end := write.InvalidatedAt
	if end.IsZero() {
		end = time.Now()
	}
	return &observability.DiagnosticRecord{
		Stage: "apply", Result: result, Backend: "none",
		ContentKind: t.Kind, Code: code, Duration: end.Sub(t.Started),
	}, endTrace
}

func (s *Service) attachApplyTrace(t *applyTicket, kind observability.DiagnosticContentKind, end func(observability.TraceSpanFinish)) {
	if end == nil {
		return
	}
	s.rt.Lock()
	alreadyRecorded := t.Host.DiagnosticRecorded
	if !alreadyRecorded {
		t.Host.TraceEnd = end
	}
	s.rt.Unlock()
	if alreadyRecorded {
		end(observability.TraceSpanFinish{Result: "cancelled", Code: fault.Cancelled, ContentKind: kind})
	}
}

// EmitCancelledApply emits diagnostics and finishes the span if the current write was invalidated.
func (s *Service) EmitCancelledApply(ctx context.Context) {
	s.rt.Lock()
	var r *observability.DiagnosticRecord
	var endTrace func(observability.TraceSpanFinish)
	if t := s.state.Current(); t != nil && t.Invalidated() {
		r, endTrace = s.claimApplyDiagnosticLocked(t, "cancelled", fault.Cancelled)
	}
	s.rt.Unlock()
	if endTrace != nil && r != nil {
		endTrace(observability.TraceSpanFinish{Result: r.Result, Code: r.Code, ContentKind: r.ContentKind})
	}
	if r != nil {
		s.obs.Diagnostic(ctx, *r)
	}
}

func (s *Service) auditBeginApply(write *applyTicket, c *content.Object) {
	rec := s.obs.Recorder()
	if rec == nil {
		return
	}
	generation := s.obs.Generation()
	t := &write.Host
	historyID := ids.History(write.HistoryID)
	origin := "remote"
	if t.Receipt != nil {
		historyID = t.Receipt.HistoryID
		if historyID == "" && t.Receipt.AuditGen == generation {
			t.AuditTraceID = t.Receipt.AuditTraceID
		}
		if t.Receipt.ChannelID != "" {
			origin = "external"
		}
	}
	if historyID != "" {
		t.AuditTraceID = s.sub.AuditHistoryTrace(generation, historyID, c)
	} else if t.AuditTraceID == "" {
		header := observability.NewCopy(generation)
		if c != nil {
			observability.DescribeContent(c, false).Describe(&header)
		}
		header.Origin, header.EntryType, header.Impact = origin, "apply", audit.ImpactReceived
		header.Stages.Use = audit.StagePending
		t.AuditTraceID = observability.Start(rec, &header)
	}
	t.AuditAttemptID = observability.BeginUse(rec, t.AuditTraceID, audit.StepRecord{
		Type: audit.StepUseApplyRequested, AtMs: t.Started.UnixMilli(),
	})
}

func (s *Service) auditFinishApply(write *applyTicket, state ApplyState, code fault.Code) {
	t := &write.Host
	if t.AuditTraceID == "" {
		return
	}
	observability.FinishApply(s.obs.Recorder(), t.AuditTraceID, t.AuditAttemptID, t.Started, write.Invalidated(), string(state), observability.ApplyReason(code))
}
