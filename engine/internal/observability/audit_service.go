package observability

import (
	"cmp"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/audit"
)

// ProcessorAuditRecord captures one processor plugin invocation for audit recording.
type ProcessorAuditRecord struct {
	PluginID      string
	Stage         string
	DurationMs    int64
	Err           error
	TimedOut      bool
	BlockSync     bool
	PersistAfter  bool
	SyncBefore    bool
	SyncAfter     bool
	ExpireSeconds int64
	ReasonCode    string
}

// ReceiveAuditMeta carries the content-free audit metadata for an inbound transfer.
type ReceiveAuditMeta struct {
	Generation        int64
	Started           time.Time
	Backend           api.PluginID
	Source            ids.Device
	Channel           string
	Ephemeral         bool
	Catchup           bool
	CatchupTraceID    string
	SourceApplication *content.SourceApplication
	Transfer          *audit.ReceiveTransfer
}

// DescribeContent summarizes content parts for audit/diagnostics.
func DescribeContent(c *content.Object, kindOnly bool) Content {
	var result Content
	if c == nil {
		return result
	}
	for _, part := range c.Parts {
		d := &part.Desc
		if result.Add(d.Kind == content.PartFile, d.MIME, d.Size) && kindOnly {
			break
		}
	}
	return result
}

// DiagnosticKind returns the diagnostic content kind of c.
func DiagnosticKind(c *content.Object) DiagnosticContentKind {
	return DiagnosticContentKind(DescribeContent(c, true).Kind())
}

// SourceAppIDs extracts audit-safe source application metadata.
func SourceAppIDs(src *content.SourceApplication) (id, platform string) {
	if src == nil {
		return "", ""
	}
	return src.Identifier, src.Platform
}

// CopyHeader builds an audit copy trace header described from c.
func CopyHeader(generation int64, c *content.Object) audit.TraceSummary {
	header := NewCopy(generation)
	if c != nil {
		DescribeContent(c, false).Describe(&header)
	}
	return header
}

// AuditTarget projects a target identity into an allowlisted audit.TargetRecord.
func AuditTarget(backend api.PluginID, kind api.SyncTargetKind, id string, providerOwned bool) audit.TargetRecord {
	t := audit.TargetRecord{BackendID: string(backend)}
	switch {
	case kind == api.TargetRepository:
		t.TargetKind = "repository"
	case providerOwned:
		t.TargetKind = "provider"
	case kind == api.TargetGroup:
		t.TargetID, t.TargetKind = id, "channel"
	default:
		t.TargetID, t.TargetKind = id, "device"
	}
	return t
}

// HistoryTrace resolves or creates a trace ID for an existing history item.
func (s *Service) HistoryTrace(generation int64, historyID ids.History, c *content.Object) string {
	rec := s.Recorder()
	if rec == nil || generation == 0 || historyID == "" {
		return ""
	}
	header := CopyHeader(generation, c)
	header.Origin, header.EntryType = "legacy_history", "legacy"
	header.HistoryID, header.Stages.Commit = string(historyID), audit.StageOK
	return rec.ResolveHistory(generation, header)
}

// StartSubmission opens a submission audit trace and attempt.
func (s *Service) StartSubmission(generation int64, origin, entryType string, historyID ids.History, c *content.Object) (traceID, attemptID string) {
	if generation == 0 || generation != s.Generation() {
		return "", ""
	}
	nowMs := time.Now().UnixMilli()
	attemptID = audit.NewID("att_")
	if historyID != "" {
		return s.HistoryTrace(generation, historyID, c), attemptID
	}
	header := CopyHeader(generation, c)
	header.CreatedMs = nowMs
	header.Origin, header.EntryType = origin, entryType
	if c != nil {
		header.SourceAppID, header.SourceAppPlatform = SourceAppIDs(c.Source)
	}
	return Admit(s.Recorder(), &header, audit.StepRecord{Type: audit.StepCaptureAdmitted}), attemptID
}

// RecordProcessing records processor steps and returns any blocking reason.
func (s *Service) RecordProcessing(traceID string, recs []ProcessorAuditRecord, persist, sync bool) string {
	rec := s.Recorder()
	if traceID == "" || rec == nil {
		return ""
	}
	var processing Processing
	for _, r := range recs {
		processing.Record(rec, traceID, audit.StepRecord{
			DurationMs: r.DurationMs, ActorID: r.PluginID, ReasonCode: r.ReasonCode,
			Meta: &audit.StepMeta{ProcessorStage: r.Stage},
		}, Processor{
			Failed: r.Err != nil, TimedOut: r.TimedOut, BlockSync: r.BlockSync,
			Persist: r.PersistAfter, SyncBefore: r.SyncBefore, Sync: r.SyncAfter, ExpireSeconds: r.ExpireSeconds,
		})
	}
	return processing.Finish(rec, traceID, persist, sync)
}

// RecordCommit records the commit stage outcome.
func (s *Service) RecordCommit(traceID string, historyID ids.History, persist bool, failure *fault.Error, reason string) {
	if rec := s.Recorder(); traceID != "" && rec != nil {
		Commit(rec, traceID, string(historyID), persist, FailureReason(failure), reason, nil)
	}
}

var syncSkipDefaultReasons = map[operations.SyncDisposition]string{
	operations.SyncDisabled:  audit.ReasonSyncDisabled,
	operations.SyncNoTargets: audit.ReasonNoTargets,
	operations.SyncNoBackend: audit.ReasonNoBackend,
}

// RecordSyncSkipped records a skipped/blocked/failed sync disposition.
func (s *Service) RecordSyncSkipped(traceID, attemptID, trigger string, disp operations.SyncDisposition, syncErr *fault.Error, reason string) {
	rec := s.Recorder()
	if rec == nil || traceID == "" {
		return
	}
	status := audit.StepSkipped
	switch disp {
	case operations.SyncFailed:
		status = audit.StepFailed
		reason = cmp.Or(reason, FailureReason(syncErr), audit.ReasonTransportError)
	case operations.SyncDisabled:
		if reason != "" && reason != audit.ReasonAutoSyncDisabled {
			status = audit.StepBlocked
		}
	case operations.SyncPolicyFilter:
		if reason == audit.ReasonLargeFileAutoSyncBlocked {
			status = audit.StepBlocked
		}
	}
	Skip(rec, traceID, audit.AttemptRecord{
		AttemptID: attemptID, Trigger: trigger,
		Disposition: string(disp), ReasonCode: cmp.Or(reason, syncSkipDefaultReasons[disp], audit.ReasonPolicyBlocked),
	}, status)
}

// HasAttempt reports whether an audit recorder and attempt identity are active.
func (s *Service) HasAttempt(traceID, attemptID string) bool {
	return s.Recorder() != nil && traceID != "" && attemptID != ""
}

// RecordOpRegistered records the sync attempt start and queued targets.
func (s *Service) RecordOpRegistered(traceID, attemptID, trigger string, opID ids.Operation, targets []audit.TargetRecord) {
	if !s.HasAttempt(traceID, attemptID) {
		return
	}
	Register(s.Recorder(), traceID, audit.AttemptRecord{
		AttemptID: attemptID, OperationID: string(opID),
		Trigger: trigger, Disposition: string(operations.SyncQueued),
	}, targets, func(t audit.TargetRecord) audit.TargetRecord { return t })
}

// RecordTargetRoute records target route selection and returns the chosen path.
func (s *Service) RecordTargetRoute(traceID, attemptID string, rec audit.TargetRecord, route operations.TransportRoute, resolvePath func(effectiveRoute string) string) string {
	if !s.HasAttempt(traceID, attemptID) || route == "" {
		return ""
	}
	target := Target{TargetRecord: rec}
	if !target.Select(route) {
		return ""
	}
	var path string
	if resolvePath != nil {
		path = resolvePath(target.Route)
	}
	target.Record(s.Recorder(), traceID, attemptID, "", path)
	return path
}

// RecordTargetProgress records an intermediate receipt stage for a target.
func (s *Service) RecordTargetProgress(traceID, attemptID string, rec audit.TargetRecord, route operations.TransportRoute, stage operations.ReceiptStage) {
	if !s.HasAttempt(traceID, attemptID) || stage == "" {
		return
	}
	target := Target{TargetRecord: rec}
	if target.TargetID != "" {
		target.Progress(route, stage)
		s.Recorder().UpsertTarget(traceID, attemptID, target.TargetRecord)
	}
}

// RecordTargetFinal records the terminal outcome of one target.
func (s *Service) RecordTargetFinal(traceID, attemptID string, opID ids.Operation, rec audit.TargetRecord, t operations.TargetStatus, resolvePath func(effectiveRoute string) string) {
	if !s.HasAttempt(traceID, attemptID) {
		return
	}
	target := Target{TargetRecord: rec}
	target.BackendID = string(t.BackendID)
	target.Finish(t.TransportRoute, t.ReceiptStage,
		t.TargetKind == api.TargetGroup, t.State, FailureReason(t.Error))
	var path string
	if resolvePath != nil {
		path = resolvePath(target.Route)
	}
	target.Record(s.Recorder(), traceID, attemptID, string(opID), path)
}

// RecordOpFinished records the aggregate completion of a send operation.
func (s *Service) RecordOpFinished(traceID, attemptID string, op operations.Operation) {
	if !s.HasAttempt(traceID, attemptID) {
		return
	}
	nowMs := time.Now().UnixMilli()
	var aggregate Delivery
	for i := range op.Targets {
		t := &op.Targets[i]
		aggregate.Add(t.State == operations.TargetFailed, audit.ReceiptStage(t.ReceiptStage))
	}
	aggregate.Finish(s.Recorder(), traceID, audit.AttemptRecord{
		AttemptID: attemptID, OperationID: string(op.ID), Disposition: string(op.Outcome), FinishedMs: nowMs,
	}, op.CreatedAtMs)
}

// RecordReceive records admission, processing, and commit of an inbound transfer.
func (s *Service) RecordReceive(m ReceiveAuditMeta, c *content.Object, procRecs []ProcessorAuditRecord, persist, sync bool, historyID ids.History, failure *fault.Error) string {
	if m.Generation == 0 || m.Generation != s.Generation() {
		return ""
	}
	now := time.Now()
	header := CopyHeader(m.Generation, c)
	header.CreatedMs, header.HistoryID = now.UnixMilli(), string(historyID)
	header.SourceAppID, header.SourceAppPlatform = SourceAppIDs(m.SourceApplication)
	header.Origin, header.EntryType = "remote", "receive"
	if m.Ephemeral {
		header.Origin, header.EntryType = "external", "transfer"
	} else if m.Channel != "" {
		header.Origin = "external"
	}
	meta := &audit.StepMeta{BackendID: string(m.Backend), ReceiveTransfer: m.Transfer}
	if m.Catchup {
		meta.Trigger, header.ParentTraceID = audit.TriggerReconnectCatchup, m.CatchupTraceID
	}
	rec := s.Recorder()
	traceID := Admit(rec, &header, audit.StepRecord{
		Type: audit.StepReceiveAdmitted, ActorID: cmp.Or(string(m.Source), m.Channel),
		DurationMs: max(0, now.Sub(m.Started).Milliseconds()), Meta: meta,
	})
	reason := s.RecordProcessing(traceID, procRecs, persist, sync)
	Commit(rec, traceID, string(historyID), persist, FailureReason(failure), reason, &header)
	return traceID
}
