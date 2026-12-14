package submission

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const (
	PipelineCaptured = plugin.EventCaptured
	PipelineReceived = plugin.EventReceived
)

type PipelineOrigin struct {
	Kind     string
	DeviceID ids.Device
	PluginID string // set when Kind is "action"
}

type PipelineItem struct {
	SourceApplication *content.SourceApplication
	ID                string
	Type              string
	Text              string
	Formats           []string
	Files             []plugin.File
	Origin            PipelineOrigin
}

type AuditProcessorRecord struct {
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

// ProcessedContent owns exactly one content reference. Publication/dispatch
// acquires its own reference before this working reference is released.
type ProcessedContent struct {
	Content                 *content.Object
	Item                    PipelineItem
	Policy                  plugin.Policy
	AuditRecs               []AuditProcessorRecord
	CrossNetworkFileBlocked bool
	DirectoryPreparationErr *fault.Error
	CatchupCandidate        store.CatchupCandidate
	SendSequence            uint64
	ReconnectCatchup        delivery.CatchupSend
}

type processingContext struct {
	*plugins.Patch
	event string
	item  PipelineItem
}

func (c *processingContext) Event() string { return c.event }

type processView struct{ *processingContext }

func (v processView) Item() plugin.Item { return PluginItem(v.item, false) }

func PluginItem(i PipelineItem, originalImages bool) plugin.Item {
	formats := slices.Clone(i.Formats)
	if !originalImages {
		formats = slices.DeleteFunc(formats, clip.IsOriginalImage)
	}
	out := plugin.Item{
		SourceApplication: i.SourceApplication.Clone(), ID: i.ID, Type: i.Type, Text: i.Text, Formats: formats,
		Origin: plugin.Origin{Kind: i.Origin.Kind, DeviceID: string(i.Origin.DeviceID), PluginID: i.Origin.PluginID},
	}
	out.Files = slices.Clone(i.Files)
	return out
}

func DescribePipelineItem(id string, c *content.Object, origin PipelineOrigin) PipelineItem {
	i := PipelineItem{SourceApplication: c.Source.Clone(), ID: id, Type: "text", Origin: origin}
	var hasImage, hasDirectory bool
	for _, p := range c.Parts {
		hasDirectory = hasDirectory || p.Desc.MIME == directory.MIME
		if p.Desc.Kind == content.PartFile {
			i.Files = append(i.Files, plugin.File{Name: p.Desc.Name, Size: p.Desc.Size})
			continue
		}
		i.Formats = append(i.Formats, p.Desc.MIME)
		hasImage = hasImage || content.IsImageRepresentation(p.Desc.MIME)
		if p.Desc.MIME == content.MimeText {
			i.Text = p.Text()
		}
	}
	switch {
	case content.DirectoryReference(c):
		i.Type = "directory_reference"
	case hasDirectory:
		i.Type = "directory"
	case len(i.Files) != 0:
		i.Type = "files"
	case hasImage:
		i.Type = "image"
	}
	return i
}

// ProcessContent transfers the input reference on success. A plugin can only
// edit policy, so all steps read the same item and no rollback touches content.
func (s *Service) ProcessContent(ctx context.Context, event string, c *content.Object, origin PipelineOrigin) (*ProcessedContent, *fault.Error) {
	w := &ProcessedContent{Content: c, Item: DescribePipelineItem(s.instance.Next(), c, origin)}
	processing := plugins.NewProcessing(!s.noPersistDefault)
	for p := range s.plugins.Chain.Processors(event) {
		if ctx.Err() != nil {
			break
		}
		step := processing.Run(ctx, p, func(call context.Context, patch *plugins.Patch) error {
			started := time.Now()
			err := p.Impl.Process(call, processView{&processingContext{Patch: patch, event: event, item: w.Item}})
			s.obs.RecordPluginExec(p.ID, time.Since(started))
			return err
		})
		pol := processing.Policy()
		w.AuditRecs = append(w.AuditRecs, AuditProcessorRecord{
			PluginID: p.ID, Stage: p.Stage, BlockSync: p.BlockSync,
			DurationMs: step.Duration.Milliseconds(), Err: step.Err, TimedOut: step.TimedOut,
			PersistAfter: pol.Persist, SyncBefore: step.SyncBefore, SyncAfter: step.SyncAfter,
			ExpireSeconds: step.ExpireSeconds, ReasonCode: step.Reason,
		})
		if !step.Started.IsZero() {
			outcome, code := observability.DiagnosticOutcome(step.Err)
			s.obs.Diagnostic(ctx, observability.DiagnosticRecord{
				Stage: "process", Result: outcome, Backend: "none",
				ContentKind: observability.DiagnosticKind(c), Code: code, Duration: time.Since(step.Started),
			})
		}
	}
	if err := ctx.Err(); err != nil {
		s.cs.Drop(c)
		return nil, fault.Context(err)
	}
	w.Policy = processing.Policy()
	return w, nil
}

// PrepareHistory builds the durable history staging transaction for pc.
func (s *Service) PrepareHistory(ctx context.Context, pc *ProcessedContent) (*history.Prepared, *fault.Error) {
	return s.hist.Prepare(ctx, history.PrepareInput{
		Object:           pc.Content,
		ContentType:      pc.Item.Type,
		OriginKind:       pc.Item.Origin.Kind,
		DeviceID:         string(pc.Item.Origin.DeviceID),
		PluginID:         pc.Item.Origin.PluginID,
		CatchupCandidate: pc.CatchupCandidate,
		CatchupInstance:  string(delivery.BackendTailcat),
		SyncBlocked:      !pc.Policy.Sync,
		ExpireAfter:      pc.Policy.ExpireAfter,
		Tags:             pc.Policy.Tags,
	})
}

func (s *Service) retentionLocked() history.Retention {
	r := history.Retention{Records: s.hist, CleanupSettings: s.pol.Settings.History}
	if s.pol.MigrationMode {
		r.AutoCleanup = false
	}
	return r
}

// CommitPreparedHistoryLocked commits a prepared history transaction under publication locks.
func (s *Service) CommitPreparedHistoryLocked(ctx context.Context, pc *ProcessedContent, prepared *history.Prepared, dedup *store.Dedup, detachRepBlobs bool) ([]history.Eviction, *fault.Error) {
	evictions, err := s.hist.CommitPreparedLocked(ctx, s.retentionLocked(), pc.Content, prepared, dedup, detachRepBlobs)
	if err != nil {
		return nil, err
	}
	pc.Policy.Tags = prepared.Item.Tags
	return evictions, nil
}

// PublishHistoryLocked emits the history change event for id and any evicted records.
func (s *Service) PublishHistoryLocked(id ids.History, evictions []history.Eviction) {
	refs := make([]events.ObjectRef, 1+len(evictions))
	refs[0] = events.ObjectRef{Type: "history", ID: string(id)}
	for i, eviction := range evictions {
		refs[i+1] = events.ObjectRef{Type: "history", ID: eviction.ID}
	}
	s.ev.Publish(refs, events.History)
}

func auditCopy(generation int64, c *content.Object) audit.TraceSummary {
	header := observability.NewCopy(generation)
	if c != nil {
		observability.DescribeContent(c, false).Describe(&header)
	}
	return header
}

func auditSourceApp(src *content.SourceApplication) (id, platform string) {
	if src == nil {
		return "", ""
	}
	return src.Identifier, src.Platform
}

func (s *Service) AuditHistoryTrace(generation int64, historyID ids.History, c *content.Object) string {
	rec := s.obs.Recorder()
	if rec == nil || generation == 0 || historyID == "" {
		return ""
	}
	header := auditCopy(generation, c)
	header.Origin, header.EntryType = "legacy_history", "legacy"
	header.HistoryID, header.Stages.Commit = string(historyID), audit.StageOK
	return rec.ResolveHistory(generation, header)
}

func (s *Service) AuditStartSubmission(generation int64, req SubmitRequest, c *content.Object) (traceID, attemptID string) {
	if generation == 0 || generation != s.obs.Generation() {
		return "", ""
	}
	nowMs := time.Now().UnixMilli()
	attemptID = audit.NewID("att_")
	if req.History != "" {
		return s.AuditHistoryTrace(generation, req.History, c), attemptID
	}
	header := auditCopy(generation, c)
	header.CreatedMs = nowMs
	switch {
	case req.action != nil:
		header.Origin, header.EntryType = "action", "action"
	case req.Origin == operations.OriginClipboard:
		header.Origin, header.EntryType = "local_system", "observe"
	case req.Origin == originAutomatic:
		header.Origin, header.EntryType = "local_system", "automatic_text"
	default:
		header.Origin, header.EntryType = "explicit", "commit"
	}
	if c != nil {
		header.SourceAppID, header.SourceAppPlatform = auditSourceApp(c.Source)
	}
	return observability.Admit(s.obs.Recorder(), &header, audit.StepRecord{Type: audit.StepCaptureAdmitted}), attemptID
}

func (s *Service) AuditRecordProcessing(traceID string, recs []AuditProcessorRecord, pol plugin.Policy) string {
	rec := s.obs.Recorder()
	if traceID == "" || rec == nil {
		return ""
	}
	var processing observability.Processing
	for _, r := range recs {
		processing.Record(rec, traceID, audit.StepRecord{
			DurationMs: r.DurationMs, ActorID: r.PluginID, ReasonCode: r.ReasonCode,
			Meta: &audit.StepMeta{ProcessorStage: r.Stage},
		}, observability.Processor{
			Failed: r.Err != nil, TimedOut: r.TimedOut, BlockSync: r.BlockSync,
			Persist: r.PersistAfter, SyncBefore: r.SyncBefore, Sync: r.SyncAfter, ExpireSeconds: r.ExpireSeconds,
		})
	}
	return processing.Finish(rec, traceID, pol.Persist, pol.Sync)
}

func (s *Service) AuditRecordCommit(traceID string, historyID ids.History, persist bool, failure *fault.Error, reason string) {
	if rec := s.obs.Recorder(); traceID != "" && rec != nil {
		observability.Commit(rec, traceID, string(historyID), persist, observability.FailureReason(failure), reason, nil)
	}
}

func (s *Service) AuditRecordSyncSkipped(traceID, attemptID string, req SubmitRequest, disp operations.SyncDisposition, syncErr *fault.Error, reason string) {
	rec := s.obs.Recorder()
	if rec == nil || traceID == "" {
		return
	}
	status := audit.StepSkipped
	switch disp {
	case operations.SyncFailed:
		status = audit.StepFailed
		reason = cmp.Or(reason, observability.FailureReason(syncErr), audit.ReasonTransportError)
	case operations.SyncDisabled:
		if reason != "" && reason != audit.ReasonAutoSyncDisabled {
			status = audit.StepBlocked
		}
		reason = cmp.Or(reason, audit.ReasonSyncDisabled)
	case operations.SyncNoTargets:
		reason = cmp.Or(reason, audit.ReasonNoTargets)
	case operations.SyncNoBackend:
		reason = cmp.Or(reason, audit.ReasonNoBackend)
	case operations.SyncPolicyFilter:
		if reason == audit.ReasonLargeFileAutoSyncBlocked {
			status = audit.StepBlocked
		}
	}
	observability.Skip(rec, traceID, audit.AttemptRecord{
		AttemptID: attemptID, Trigger: auditTriggerForRequest(req),
		Disposition: string(disp), ReasonCode: cmp.Or(reason, audit.ReasonPolicyBlocked),
	}, status)
}

func auditTriggerForRequest(req SubmitRequest) string {
	switch {
	case req.ReconnectCatchup:
		return audit.TriggerReconnectCatchup
	case req.Restored:
		return "restore"
	case req.History != "":
		return "history_send"
	case req.Origin == operations.OriginExplicit:
		return "explicit"
	default:
		return "auto"
	}
}
