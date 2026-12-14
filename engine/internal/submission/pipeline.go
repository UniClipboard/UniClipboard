package submission

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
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
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const (
	PipelineCaptured = plugins.PipelineCaptured
	PipelineReceived = plugins.PipelineReceived
)

type (
	PipelineOrigin       = plugins.PipelineOrigin
	PipelineItem         = plugins.PipelineItem
	AuditProcessorRecord = observability.ProcessorAuditRecord
)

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

func (v processView) Item() plugin.Item { return plugins.PluginItem(v.item, false) }

// ProcessContent transfers the input reference on success. A plugin can only
// edit policy, so all steps read the same item and no rollback touches content.
func (s *Service) ProcessContent(ctx context.Context, event string, c *content.Object, origin PipelineOrigin) (*ProcessedContent, *fault.Error) {
	w := &ProcessedContent{Content: c, Item: plugins.DescribePipelineItem(s.instance.Next(), c, origin)}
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
		CatchupInstance:  string(api.BackendTailcat),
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

func auditOriginEntry(req SubmitRequest) (origin, entryType string) {
	switch {
	case req.action != nil:
		return "action", "action"
	case req.Origin == operations.OriginClipboard:
		return "local_system", "observe"
	case req.Origin == originAutomatic:
		return "local_system", "automatic_text"
	default:
		return "explicit", "commit"
	}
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
