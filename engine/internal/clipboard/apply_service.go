package clipboard

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/plugin"
)

func (s *Service) InvalidateApplyLocked(syncPaused bool) {
	if t := s.state.Invalidate(syncPaused); t != nil {
		s.publishInvalidationLocked(t)
	}
}

func (s *Service) publishInvalidationLocked(t *Write) {
	s.auditFinishApply(t, api.ApplyFailed, api.CodeCancelled)
	if t.Host.Receipt != nil && t.Host.Receipt.SetState != nil {
		t.Host.Receipt.SetState(api.ApplyAvailable)
	}
	s.ev.Publish(nil, api.EventApply, api.EventReceived)
	if s.receipts != nil {
		s.receipts.ScheduleInbox()
	}
}

// BeginApply starts putting received content on the host's clipboard.
func (s *Service) BeginApply(ctx context.Context, req api.ApplyRequest) (api.ApplyTicket, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return api.ApplyTicket{}, gerr
	}
	defer release()
	return s.beginApply(ctx, req, nil, &Write{})
}

// BeginApplyHistory starts writing a stored history record to the host clipboard.
func (s *Service) BeginApplyHistory(ctx context.Context, req api.ApplyHistoryRequest) (api.ApplyTicket, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return api.ApplyTicket{}, gerr
	}
	defer release()
	if req.AsImage && req.UserRestore {
		return api.ApplyTicket{}, fault.New(api.CodeInvalidArgument, "image copy is local only")
	}
	historyID := req.HistoryID
	if historyID == "" {
		return api.ApplyTicket{}, fault.New(api.CodeInvalidArgument, "HistoryID is required")
	}
	c, lerr := s.hist.LoadContent(string(historyID), false)
	if lerr != nil {
		return api.ApplyTicket{}, lerr
	}
	defer s.cs.Drop(c)
	item, sourceErr := s.hist.Get(string(historyID), false)
	if sourceErr != nil {
		return api.ApplyTicket{}, sourceErr
	}
	if req.AsImage {
		if err := s.hist.GuardFileImage(ctx, item, c); err != nil {
			return api.ApplyTicket{}, err
		}
	}
	t := &Write{
		HistoryID: string(historyID), fileImage: req.AsImage,
		Host: ApplyDetails{UserRestore: req.UserRestore, SourceKind: observability.ProductSource(item.OriginKind)},
	}
	if item.OriginKind == string(api.OriginKindRemoteDevice) {
		t.restoreOrigin = api.DeviceID(item.DeviceID)
	}
	return s.beginApply(ctx, api.ApplyRequest{ExpectedEpoch: req.ExpectedEpoch, ExpectedSequence: req.ExpectedSequence}, c, t)
}

// beginApply serializes the same slot and lease handoff for both sources.
// Keep span creation outside both locks because the tracer belongs to the host.
func (s *Service) beginApply(ctx context.Context, req api.ApplyRequest, local *content.Object, t *Write) (api.ApplyTicket, error) {
	s.state.Serial.Lock()
	s.rt.Lock()
	ticket, err := s.reserveApplyLocked(req, local, t)
	s.rt.Unlock()
	s.state.Serial.Unlock()
	if err != nil {
		return api.ApplyTicket{}, err
	}

	parent := context.Background()
	if t.Host.Receipt == nil {
		parent = s.obs.InheritTrace(parent, ctx)
	} else if t.Host.Receipt.TraceCtx != nil {
		parent = t.Host.Receipt.TraceCtx
	}
	_, end := s.obs.StartSpan(parent, api.TraceSpanSpec{Name: "unic.apply", ContentKind: t.Host.Kind})
	s.attachApplyTrace(t, t.Host.Kind, end)
	return ticket, nil
}

func (s *Service) reserveApplyLocked(req api.ApplyRequest, c *content.Object, t *Write) (api.ApplyTicket, *fault.Error) {
	if err := s.rt.NeedRunningLocked(); err != nil {
		if err.Code == api.CodeSuspended && c != nil {
			return api.ApplyTicket{}, fault.New(api.CodeSuspended, "the host suspended the engine")
		}
		return api.ApplyTicket{}, err
	}
	paused := c == nil && !s.pol.Settings.Sync.Enabled
	if err := s.state.CheckWrite(s.pol.Host.Apply, paused, req.ExpectedEpoch, req.ExpectedSequence); err != nil {
		return api.ApplyTicket{}, err
	}
	bp := policy.DefaultBackendPolicy()
	var peer string
	var sequence uint64
	if c == nil {
		if s.receipts == nil {
			return api.ApplyTicket{}, fault.New(api.CodeNotFound, "no such received content (it may have expired)")
		}
		rc, err := s.receipts.ReceiptForApplyLocked(req)
		if err != nil {
			return api.ApplyTicket{}, err
		}
		t.Host.Receipt, c, bp = rc, rc.Content, s.pol.BackendPolicyLocked(rc.Backend)
		if req.Automatic {
			peer, sequence = string(rc.PeerID), rc.SendSeq
		}
	}
	canApply, derivePNG := s.planApply(c, bp, t.fileImage)
	if !canApply {
		return api.ApplyTicket{}, fault.New(api.CodeUnsupported, "nothing in this content can be applied here")
	}

	t.Host.ContentID, t.Host.Kind, t.Host.Started = c.ID, observability.DiagnosticKind(c), time.Now()
	ticket := api.ApplyTicket{DerivePNG: derivePNG, Token: api.ApplyToken(s.instance.Next()), ContentID: c.ID, LeaseID: s.cs.Share(c)}
	s.auditBeginApply(t, c)
	s.state.Begin(t, ticket.Token, peer, sequence)
	if t.Host.Receipt != nil {
		if t.Host.Receipt.SetState != nil {
			t.Host.Receipt.SetState(api.ApplyApplying)
		}
		s.ev.Publish(nil, api.EventApply, api.EventReceived)
	} else {
		s.ev.Publish(nil, api.EventApply)
	}
	return ticket, nil
}

// AppliableLocked reports whether some part can be written by this host under sy.
func (s *PeerState) AppliableLocked(c *content.Object, sy api.BackendSyncPolicy) bool {
	ok, _ := s.planApply(c, sy, false)
	return ok
}

// Receipt supersession and ordinary restores never reinterpret a file.
func (s *PeerState) planApply(c *content.Object, sy api.BackendSyncPolicy, fileImage bool) (allowed, derivePNG bool) {
	host := s.pol.Host
	if fileImage {
		// A peer file may have lost its MIME. Only the holder of the lease
		// can check the encoded file. Never decode under the runtime lock.
		ok := len(c.Parts) == 1 && c.Parts[0].Desc.Kind == api.PartFile &&
			c.Parts[0].Desc.MIME != directory.MIME && c.Parts[0].Desc.MIME != directory.ReferenceMIME &&
			slices.Contains(host.WriteFormats, content.MimePNG)
		return ok, ok
	}
	rules := policy.Rules(sy)
	for _, part := range c.Parts {
		p := part.Desc
		if p.Kind == api.PartFile || p.MIME == directory.MIME {
			if sy.Files && host.WriteFiles {
				return true, false
			}
			continue
		}
		if !rules.Allows(policy.Send, false, p.MIME) {
			continue
		}
		if slices.Contains(host.WriteFormats, p.MIME) {
			return true, false
		}
		if len(c.Parts) == 1 && p.Kind == api.PartRepresentation && content.IsImageRepresentation(p.MIME) &&
			slices.Contains(host.DerivePNGFrom, p.MIME) && slices.Contains(host.WriteFormats, content.MimePNG) {
			return true, true
		}
	}
	return false, false
}

// ReportApplyResult closes an application.
func (s *Service) ReportApplyResult(ctx context.Context, r api.ApplyResult) error {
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
			s.ev.Publish([]api.ObjectRef{{Type: "history", ID: string(report.history)}}, api.EventHistory)
			s.rt.Unlock()
		}
	}
	if failure != nil {
		return failure
	}
	return nil
}

type applyReport struct {
	relay      syncdiag.RelaySpan
	history    api.HistoryID
	product    api.ProductEvent
	diagnostic *api.DiagnosticRecord
	endTrace   func(api.TraceSpanFinish)
}

func (r applyReport) emit(ctx context.Context, s *Service) {
	if r.product.Name != "" {
		s.obs.ProductEvent(ctx, r.product)
	}
	d := r.diagnostic
	if d == nil {
		return
	}
	r.relay.Record("apply", string(d.Result), 0, d.Duration)
	if r.endTrace != nil {
		r.endTrace(api.TraceSpanFinish{Result: d.Result, Code: d.Code, ContentKind: d.ContentKind})
	}
	s.obs.Diagnostic(ctx, *d)
	if s.log != nil {
		s.log.DebugContext(ctx, "pipeline.completed", "stage", "apply", "result", string(d.Result))
	}
}

func (s *Service) reportApply(r api.ApplyResult) (applyReport, *fault.Error) {
	if err := validateApplyResult(r); err != nil {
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
	var write *imageWrite
	if r.Outcome == api.ApplyOutcomeApplied {
		c, err := s.cs.Lookup(r.BaselineLeaseID, true)
		if err != nil {
			return applyReport{}, err
		}
		if c != nil {
			defer s.cs.Drop(c)
		}
		if t.fileImage && (c == nil || len(c.Parts) != 1 ||
			c.Parts[0].Desc.Kind != api.PartRepresentation || c.Parts[0].Desc.MIME != content.MimePNG) {
			return applyReport{}, fault.New(api.CodeInvalidArgument, "image copy requires a PNG read-back")
		}
		key = content.ObservationKey(c)
		if marker := imageWriteMarker(r.CopyID); c != nil && marker != "" {
			write = bindImageWrite(marker, c)
		}
	}

	s.rt.Lock()
	defer s.rt.Unlock()
	done, conflict := s.state.Finish(r, key)
	if done.State == api.ApplyApplied && r.Epoch != "" && r.CopyID != "" {
		// A new native generation after this verified write cannot be
		// attributed to this receipt or one that preceded the write.
		s.state.writtenThrough = t.Host.Started
	}
	if done.State != "" {
		s.auditFinishApply(t, done.State, done.Code)
		if t.Host.Receipt != nil && t.Host.Receipt.SetState != nil {
			t.Host.Receipt.SetState(done.State)
		}
	}
	report := s.claimApplyDiagnosticLocked(t, api.DiagnosticResult(done.Diagnostic), done.Code)
	s.ev.Publish(nil, api.EventApply, api.EventReceived)
	if s.receipts != nil {
		s.receipts.ScheduleInbox()
	}
	if done.State != api.ApplyApplied {
		return report, conflict
	}
	s.state.imageWrite = write
	if r.Epoch != "" && s.receipts != nil {
		s.receipts.DeferCatchupApplicationsLocked()
	}
	report.history = api.HistoryID(t.HistoryID)
	if t.Host.UserRestore {
		report.product = api.ProductEvent{Name: "history_applied", Result: "succeeded", SourceKind: t.Host.SourceKind}
	} else if rc := t.Host.Receipt; rc != nil && rc.PeerID != "" && rc.ChannelID == "" {
		report.product = api.ProductEvent{Name: "remote_content_applied", Result: "succeeded", ContentKind: t.Host.Kind, SourceKind: "remote"}
	}
	if report.history != "" {
		s.notify(plugin.EventPasted, t.HistoryID)
	}
	return report, nil
}

func (s *Service) claimApplyDiagnosticLocked(write *Write, result api.DiagnosticResult, code api.Code) applyReport {
	t := &write.Host
	if t.DiagnosticRecorded {
		return applyReport{}
	}
	t.DiagnosticRecorded = true
	report := applyReport{endTrace: t.TraceEnd}
	if t.Receipt != nil {
		report.relay = t.Receipt.Relay
	}
	t.TraceEnd = nil
	end := write.InvalidatedAt
	if end.IsZero() {
		end = time.Now()
	}
	report.diagnostic = &api.DiagnosticRecord{
		Stage: "apply", Result: result, Backend: "none",
		ContentKind: t.Kind, Code: code, Duration: end.Sub(t.Started),
	}
	return report
}

func (s *Service) attachApplyTrace(t *Write, kind api.DiagnosticContentKind, end func(api.TraceSpanFinish)) {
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
		end(api.TraceSpanFinish{Result: "cancelled", Code: api.CodeCancelled, ContentKind: kind})
	}
}

// EmitCancelledApply emits diagnostics and finishes the span if the current write was invalidated.
func (s *Service) EmitCancelledApply(ctx context.Context) {
	s.rt.Lock()
	var report applyReport
	if t := s.state.Current(); t != nil && t.Invalidated() {
		report = s.claimApplyDiagnosticLocked(t, "cancelled", api.CodeCancelled)
	}
	s.rt.Unlock()
	report.emit(ctx, s)
}

func (s *Service) auditBeginApply(write *Write, c *content.Object) {
	rec := s.obs.Recorder()
	if rec == nil {
		return
	}
	generation := s.obs.Generation()
	t := &write.Host
	historyID := api.HistoryID(write.HistoryID)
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
		t.AuditTraceID = s.obs.HistoryTrace(generation, historyID, c)
	} else if t.AuditTraceID == "" {
		header := observability.CopyHeader(generation, c)
		header.Origin, header.EntryType, header.Impact = origin, "apply", audit.ImpactReceived
		header.Stages.Use = audit.StagePending
		t.AuditTraceID = observability.Start(rec, &header)
	}
	t.AuditAttemptID = observability.BeginUse(rec, t.AuditTraceID, audit.StepRecord{
		Type: audit.StepUseApplyRequested, AtMs: t.Started.UnixMilli(),
	})
}

func (s *Service) auditFinishApply(write *Write, state api.ApplyState, code api.Code) {
	t := &write.Host
	if t.AuditTraceID == "" {
		return
	}
	observability.FinishApply(s.obs.Recorder(), t.AuditTraceID, t.AuditAttemptID, t.Started, write.Invalidated(), string(state), observability.ApplyReason(code))
}
