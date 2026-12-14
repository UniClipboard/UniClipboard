package usecase

import (
	"context"
	"slices"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/plugin"
)

type applyTicket = clipboard.Write[applyDetails]

// Receipt and trace references stay local to the publication transaction.
type applyDetails struct {
	contentID          content.ID
	rc                 *receipt
	started            time.Time
	kind               DiagnosticContentKind
	diagnosticRecorded bool
	traceEnd           func(TraceSpanFinish)
	userRestore        bool
	sourceKind         string
	auditTraceID       string
	auditAttemptID     string
}

func activeApply(t *applyTicket) *ActiveApply {
	if t == nil {
		return nil
	}
	if r := t.Host.rc; r != nil {
		return &ActiveApply{Kind: ApplyKindReceived, ContentID: t.Host.contentID, ReceiptID: r.ReceiptID}
	}
	return &ActiveApply{Kind: ApplyKindHistory, ContentID: t.Host.contentID, HistoryID: HistoryID(t.HistoryID)}
}

func (e *Node) invalidateApplyLocked(syncPaused bool) {
	if t := e.clipboardLifecycle.Invalidate(syncPaused); t != nil {
		e.publishInvalidationLocked(t)
	}
}

func (e *Node) publishInvalidationLocked(t *applyTicket) {
	e.auditFinishApply(t, ApplyFailed, fault.Cancelled)
	if t.Host.rc != nil {
		t.Host.rc.ApplyState = ApplyAvailable
	}
	e.commitLocked(EventApply, EventReceived)
	e.inbox.Schedule()
}

// BeginApply starts putting received content on the host's clipboard. It
// checks the receipt, the sync settings, the host's abilities and that the
// clipboard did not move on since the host's last observation. Only one
// application can be under way; the receipt cannot be evicted meanwhile.
func (e *Node) BeginApply(ctx context.Context, req ApplyRequest) (ApplyTicket, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ApplyTicket{}, gerr
	}
	defer release()
	return e.beginApply(ctx, req, nil, &applyTicket{})
}

// beginApply serializes the same slot and lease handoff for both sources.
// Keep span creation outside both locks because the tracer belongs to the host.
func (e *Node) beginApply(ctx context.Context, req ApplyRequest, local *content.Object, t *applyTicket) (ApplyTicket, error) {
	e.clipboardLifecycle.Serial.Lock()
	e.lifetime.Lock()
	ticket, err := e.reserveApplyLocked(req, local, t)
	e.lifetime.Unlock()
	e.clipboardLifecycle.Serial.Unlock()
	if err != nil {
		return ApplyTicket{}, err
	}

	parent := context.Background()
	if t.Host.rc == nil {
		parent = e.inheritTrace(parent, ctx)
	} else if t.Host.rc.traceCtx != nil {
		parent = t.Host.rc.traceCtx
	}
	_, end := e.startSpan(parent, TraceSpanSpec{Name: "unic.apply", ContentKind: t.Host.kind})
	e.attachApplyTrace(t, t.Host.kind, end)
	return ticket, nil
}

func (e *Node) reserveApplyLocked(req ApplyRequest, c *content.Object, t *applyTicket) (ApplyTicket, *fault.Error) {
	if err := e.needRunningLocked(); err != nil {
		if err.Code == fault.Suspended && c != nil {
			return ApplyTicket{}, fault.New(fault.Suspended, "the host suspended the engine")
		}
		return ApplyTicket{}, err
	}
	paused := c == nil && !e.settings.Sync.Enabled
	if err := e.clipboardLifecycle.CheckWrite(string(e.host.Apply), paused, req.ExpectedEpoch, req.ExpectedSequence); err != nil {
		return ApplyTicket{}, err
	}
	policy := DefaultBackendPolicy()
	var peer string
	var sequence uint64
	if c == nil {
		rc, err := e.receiptForApplyLocked(req)
		if err != nil {
			return ApplyTicket{}, err
		}
		t.Host.rc, c, policy = rc, rc.c, e.policyLocked(rc.backend)
		if req.Automatic {
			peer, sequence = string(rc.PeerID), rc.SendSeq
		}
	}
	if !e.appliable(c, policy) {
		return ApplyTicket{}, fault.New(fault.Unsupported, "nothing in this content can be applied here")
	}

	t.Host.contentID, t.Host.kind, t.Host.started = c.ID, diagnosticKind(c), time.Now()
	ticket := ApplyTicket{Token: ApplyToken(e.instance.Next()), ContentID: c.ID, LeaseID: e.cs.Share(c)}
	e.auditBeginApply(t, c)
	e.clipboardLifecycle.Begin(t, ticket.Token, peer, sequence)
	if t.Host.rc != nil {
		t.Host.rc.ApplyState = ApplyApplying
		e.commitLocked(EventApply, EventReceived)
	} else {
		e.commitLocked(EventApply)
	}
	return ticket, nil
}

func (e *Node) receiptForApplyLocked(req ApplyRequest) (*receipt, *fault.Error) {
	for _, rc := range e.inbox.Items() {
		if rc.ReceiptID != req.ReceiptID || !time.Now().Before(rc.expires) {
			continue
		}
		if req.Automatic && e.deferCatchupApplicationLocked(rc) {
			return nil, fault.New(fault.Conflict, "reconnect catch-up cannot replace the current clipboard")
		}
		if req.Automatic && e.autoApplySupersededLocked(rc, time.Now()) {
			return nil, fault.New(fault.Conflict, "a newer send from this device takes precedence")
		}
		return rc, nil
	}
	return nil, fault.New(fault.NotFound, "no such received content (it may have expired)")
}

// appliable reports whether some part can be written by this host under the
// current sync settings. e.mu held.
func (e *Node) appliable(c *content.Object, sy BackendSyncPolicy) bool {
	return slices.ContainsFunc(c.Parts, func(p *content.Part) bool {
		mime := p.Desc.MIME
		if p.Desc.Kind == content.PartFile || mime == directory.MIME {
			return sy.Files && e.host.WriteFiles
		}
		// Like outbound parts, stored representations already have validated formats.
		return slices.Contains(e.host.WriteFormats, mime) && syncpolicy.Rules(sy).Allows(syncpolicy.Send, false, mime)
	})
}

// ReportApplyResult closes an application. Applied moves the observation
// baseline to what the host read back, so the write is not mistaken for a
// local copy. It conflicts if the clipboard changed meanwhile (the host then
// re-reads the clipboard and observes it as it is) or if the engine voided the
// ticket (suspend, stop, abilities gone). Failed and deferred never move the
// baseline. Reporting the same result again succeeds.
func (e *Node) ReportApplyResult(ctx context.Context, r ApplyResult) error {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return err
	}
	var report applyReport
	defer func() {
		release()
		report.emit(ctx, e)
	}()
	report, failure := e.reportApply(r)
	if report.history != "" {
		e.recordHistoryUsed(report.history)
	}
	if failure != nil {
		return failure
	}
	return nil
}

// The ticket closes under the state lock. Only the first report has effects
// to deliver after releasing the locks and the Engine method guard.
type applyReport struct {
	history    HistoryID
	product    ProductEvent
	diagnostic *DiagnosticRecord
	endTrace   func(TraceSpanFinish)
}

func (r applyReport) emit(ctx context.Context, e *Node) {
	if r.product.Name != "" {
		e.productEvent(ctx, r.product)
	}
	d := r.diagnostic
	if d == nil {
		return
	}
	if r.endTrace != nil {
		r.endTrace(TraceSpanFinish{Result: d.Result, Code: d.Code, ContentKind: d.ContentKind})
	}
	e.diagnostic(ctx, *d)
	if e.log != nil {
		e.log.DebugContext(ctx, "pipeline.completed", "stage", "apply", "result", string(d.Result))
	}
}

// Serial excludes competing observations and reports during read-back I/O.
// Invalidation can still happen. Finish rechecks authority under mu.
func (e *Node) reportApply(r ApplyResult) (applyReport, *fault.Error) {
	if err := r.Validate(); err != nil {
		return applyReport{}, err
	}
	e.clipboardLifecycle.Serial.Lock()
	defer e.clipboardLifecycle.Serial.Unlock()
	e.lifetime.Lock()
	t, failure := e.clipboardLifecycle.Reporting(r)
	e.lifetime.Unlock()
	if t == nil {
		return applyReport{}, failure
	}

	var key string
	if r.Outcome == ApplyOutcomeApplied {
		c, err := e.cs.Lookup(r.BaselineLeaseID, true)
		if err != nil {
			return applyReport{}, err
		}
		if c != nil {
			defer e.cs.Drop(c)
		}
		key = contentKey(c)
	}

	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	done, conflict := e.clipboardLifecycle.Finish(r, key)
	if done.State != "" {
		e.auditFinishApply(t, done.State, done.Code)
		if t.Host.rc != nil {
			t.Host.rc.ApplyState = done.State
		}
	}
	var report applyReport
	report.diagnostic, report.endTrace = e.claimApplyDiagnosticLocked(t, DiagnosticResult(done.Diagnostic), done.Code)
	e.commitLocked(EventApply, EventReceived)
	e.inbox.Schedule()
	if done.State != ApplyApplied {
		return report, conflict
	}
	if r.Epoch != "" {
		e.deferCatchupApplicationsLocked()
	}
	report.history = HistoryID(t.HistoryID)
	if t.Host.userRestore {
		report.product = ProductEvent{Name: "history_applied", Result: "succeeded", SourceKind: t.Host.sourceKind}
	} else if rc := t.Host.rc; rc != nil && rc.PeerID != "" && rc.ChannelID == "" {
		report.product = ProductEvent{Name: "remote_content_applied", Result: "succeeded", ContentKind: t.Host.kind, SourceKind: "remote"}
	}
	if report.history != "" {
		e.notifyObservers(plugin.EventPasted, t.HistoryID)
	}
	return report, nil
}
