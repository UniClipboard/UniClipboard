package submission

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const (
	PipelineCaptured = plugins.PipelineCaptured
	PipelineReceived = plugins.PipelineReceived
)

// ProcessedContent owns exactly one content reference. Publication/dispatch
// acquires its own reference before this working reference is released.
type ProcessedContent struct {
	Content                 *content.Object
	Item                    plugins.PipelineItem
	Policy                  plugin.Policy
	AuditRecs               []observability.ProcessorAuditRecord
	CrossNetworkFileBlocked bool
	DirectoryPreparationErr *fault.Error
	CatchupCandidate        store.CatchupCandidate
	SendSequence            uint64
	ReconnectCatchup        delivery.CatchupSend
}

type processingContext struct {
	*plugins.Patch
	event string
	item  plugins.PipelineItem
}

func (c *processingContext) Event() string { return c.event }

type processView struct{ *processingContext }

func (v processView) Item() plugin.Item { return plugins.PluginItem(v.item, false) }

// ProcessContent transfers the input reference on success. A plugin can only
// edit policy, so all steps read the same item and no rollback touches content.
func (s *Service) ProcessContent(ctx context.Context, event string, c *content.Object, origin plugins.PipelineOrigin) (*ProcessedContent, *fault.Error) {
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
		w.AuditRecs = append(w.AuditRecs, observability.ProcessorAuditRecord{
			PluginID: p.ID, Stage: p.Stage, BlockSync: p.BlockSync,
			DurationMs: step.Duration.Milliseconds(), Err: step.Err, TimedOut: step.TimedOut,
			PersistAfter: pol.Persist, SyncBefore: step.SyncBefore, SyncAfter: step.SyncAfter,
			ExpireSeconds: step.ExpireSeconds, ReasonCode: step.Reason,
		})
		if !step.Started.IsZero() {
			outcome, code := observability.DiagnosticOutcome(step.Err)
			s.obs.Diagnostic(ctx, api.DiagnosticRecord{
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

func auditOriginEntry(req SubmitRequest) (origin, entryType string) {
	switch {
	case req.action != nil:
		return "action", "action"
	case req.Origin == api.OriginClipboard:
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
	case req.Origin == api.OriginExplicit:
		return "explicit"
	default:
		return "auto"
	}
}
