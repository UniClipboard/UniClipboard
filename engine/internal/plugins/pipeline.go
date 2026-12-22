package plugins

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/plugin"
)

// Pipeline runs the same plugin chain for captured and received content.
// Each owner decides when to publish a cue after a successful commit.
type Pipeline struct {
	Instance         ids.Instance
	Content          *content.Store
	Chain            *Chain
	Obs              *observability.Service
	NoPersistDefault bool
	CueEnabled       func() bool
	OnCueMatch       func(api.CueMatch)
	MatchCueActions  func(api.CueMatchInput) []api.CueAction
}

// ProcessedContent owns exactly one content reference. Publication/dispatch
// acquires its own reference before this working reference is released.
type ProcessedContent struct {
	Content   *content.Object
	Item      PipelineItem
	Policy    plugin.Policy
	AuditRecs []observability.ProcessorAuditRecord
}

type processingContext struct {
	*Patch
	event string
	item  PipelineItem
}

func (c *processingContext) Event() string { return c.event }

type processView struct{ *processingContext }

func (v processView) Item() plugin.Item { return PluginItem(v.item, false) }

// ProcessContent transfers the input reference on success. A plugin can only
// edit policy, so all steps read the same item and no rollback touches content.
func (s *Pipeline) ProcessContent(ctx context.Context, event string, c *content.Object, origin PipelineOrigin) (*ProcessedContent, *fault.Error) {
	w := &ProcessedContent{Content: c, Item: DescribePipelineItem(s.Instance.Next(), c, origin)}
	auditEnabled := s.Obs.Recorder() != nil
	processing := NewProcessing(!s.NoPersistDefault)
	for p := range s.Chain.Processors(event) {
		if ctx.Err() != nil {
			break
		}
		step := processing.Run(ctx, p, func(call context.Context, patch *Patch) error {
			view := processView{&processingContext{Patch: patch, event: event, item: w.Item}}
			if !auditEnabled {
				return p.Impl.Process(call, view)
			}
			started := time.Now()
			err := p.Impl.Process(call, view)
			s.Obs.RecordPluginExec(p.ID, time.Since(started))
			return err
		})
		if auditEnabled && (!step.Started.IsZero() || step.TimedOut) {
			pol := processing.Policy()
			w.AuditRecs = append(w.AuditRecs, observability.ProcessorAuditRecord{
				PluginID: p.ID, Stage: p.Stage, BlockSync: p.BlockSync,
				DurationMs: step.Duration.Milliseconds(), Err: step.Err, TimedOut: step.TimedOut,
				PersistAfter: pol.Persist, SyncBefore: step.SyncBefore, SyncAfter: step.SyncAfter,
				ExpireSeconds: step.ExpireSeconds, ReasonCode: step.Reason,
			})
		}
		if !step.Started.IsZero() {
			outcome, code := observability.DiagnosticOutcome(step.Err)
			s.Obs.Diagnostic(ctx, api.DiagnosticRecord{
				Stage: "process", Result: outcome, Backend: "none",
				ContentKind: observability.DiagnosticKind(c), Code: code, Duration: time.Since(step.Started),
			})
		}
	}
	if err := ctx.Err(); err != nil {
		s.Content.Drop(c)
		return nil, fault.Context(err)
	}
	w.Policy = processing.Policy()
	return w, nil
}
