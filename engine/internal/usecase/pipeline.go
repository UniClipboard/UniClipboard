package usecase

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

type pipelineEvent = string

const (
	pipelineCaptured = plugin.EventCaptured
	pipelineReceived = plugin.EventReceived
)

type pipelineOrigin struct {
	kind     string
	deviceID ids.Device
	pluginID string // set when kind is "action"
}

type pipelinePolicy = plugin.Policy

type pipelineItem struct {
	SourceApplication *content.SourceApplication
	ID                string
	Type              string
	Text              string
	Formats           []string
	Files             []plugin.File
	Origin            pipelineOrigin
}

// processedContent owns exactly one content reference. Publication/dispatch
// acquires its own reference before this working reference is released.
type processedContent struct {
	c                       *content.Object
	item                    pipelineItem
	policy                  pipelinePolicy
	auditRecs               []auditProcessorRecord
	crossNetworkFileBlocked bool
	directoryPreparationErr *fault.Error
	catchupCandidate        store.CatchupCandidate
	sendSequence            uint64
	reconnectCatchup        delivery.CatchupSend
}

type processingContext struct {
	*plugins.Patch
	event pipelineEvent
	item  pipelineItem
}

func (c *processingContext) Event() pipelineEvent { return c.event }

type processView struct{ *processingContext }

func (v processView) Item() plugin.Item { return publicItem(v.item) }

func describePipelineItem(id string, c *content.Object, origin pipelineOrigin) pipelineItem {
	i := pipelineItem{SourceApplication: c.Source.Clone(), ID: id, Type: "text", Origin: origin}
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

// processContent transfers the input reference on success. A plugin can only
// edit policy, so all steps read the same item and no rollback touches content.
func (e *Node) processContent(ctx context.Context, event pipelineEvent, c *content.Object, origin pipelineOrigin) (*processedContent, *fault.Error) {
	w := &processedContent{c: c, item: describePipelineItem(e.instance.Next(), c, origin)}
	processing := plugins.NewProcessing(!e.opts.noPersistDefault)
	for p := range e.plugins.Chain.Processors(event) {
		if ctx.Err() != nil {
			break
		}
		step := processing.Run(ctx, p, func(call context.Context, patch *plugins.Patch) error {
			started := time.Now()
			err := p.Impl.Process(call, processView{&processingContext{Patch: patch, event: event, item: w.item}})
			e.obs.RecordPluginExec(p.ID, time.Since(started))
			return err
		})
		policy := processing.Policy()
		w.auditRecs = append(w.auditRecs, auditProcessorRecord{
			pluginID: p.ID, stage: p.Stage, blockSync: p.BlockSync,
			durationMs: step.Duration.Milliseconds(), err: step.Err, timedOut: step.TimedOut,
			persistAfter: policy.Persist, syncBefore: step.SyncBefore, syncAfter: step.SyncAfter,
			expireSeconds: step.ExpireSeconds, reasonCode: step.Reason,
		})
		if !step.Started.IsZero() {
			outcome, code := diagnosticOutcome(step.Err)
			e.diagnostic(ctx, DiagnosticRecord{Stage: "process", Result: outcome, Backend: "none", ContentKind: diagnosticKind(c), Code: code, Duration: time.Since(step.Started)})
		}
	}
	if err := ctx.Err(); err != nil {
		e.cs.Drop(c)
		return nil, fault.Context(err)
	}
	w.policy = processing.Policy()
	return w, nil
}
