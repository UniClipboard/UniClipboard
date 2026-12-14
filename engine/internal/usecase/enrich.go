package usecase

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const enrichGlobalWorkers = 2

// HistoryEnrichRequest requests high-priority on-demand or manual enrichment.
type HistoryEnrichRequest struct {
	HistoryID HistoryID  `json:"history_id"`
	PluginID  ids.Plugin `json:"plugin_id,omitempty"`
	Force     bool       `json:"force,omitempty"`
}

type enrichmentScheduler struct {
	mu      sync.Mutex
	ctx     context.Context
	queue   history.EnrichmentQueue
	workers int
	wg      sync.WaitGroup
}

func (s *enrichmentScheduler) start(parent context.Context) {
	s.mu.Lock()
	s.ctx = parent
	s.mu.Unlock()
}

func (s *enrichmentScheduler) stop() {
	s.mu.Lock()
	s.ctx = nil
	s.queue = history.EnrichmentQueue{}
	s.mu.Unlock()
	s.wg.Wait()
}

func (e *Node) enqueueEnrichment(task history.Enrichment) {
	s := &e.enrich
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := s.ctx
	if ctx == nil || ctx.Err() != nil {
		return
	}
	if !s.queue.Push(task) || s.workers >= enrichGlobalWorkers {
		return
	}
	s.workers++
	s.wg.Go(func() {
		for {
			s.mu.Lock()
			job, ok := s.queue.Pop()
			if !ok || ctx.Err() != nil {
				s.workers--
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			e.runEnrichment(ctx, job)
		}
	})
}

func (e *Node) enqueueCommitEnrichment(generation int64, historyID, kind string, tags []string) {
	_, active := e.pluginSnapshot()
	e.enqueueMatching(active, kind, tags, history.Enrichment{
		HistoryID: historyID, Trigger: plugin.EnrichTriggerOnCommit, AuditGeneration: generation,
	})
}

func (e *Node) enqueueMatching(active activePlugins, kind string, tags []string, task history.Enrichment) bool {
	selected := task.PluginID
	found := selected == ""
	for _, in := range active {
		p := in.Enricher
		if p == nil || selected != "" && p.PluginID != selected {
			continue
		}
		found = true
		if p.Matches(kind, tags, task.Trigger) {
			task.PluginID = p.PluginID
			e.enqueueEnrichment(task)
		}
	}
	return found
}

func (e *Node) runEnrichment(ctx context.Context, task history.Enrichment) {
	_, active := e.pluginSnapshot()
	in := active.Find(ids.Plugin(task.PluginID))
	if in == nil {
		return
	}
	p := in.Enricher
	if p == nil || ctx.Err() != nil || !p.Acquire(ctx) {
		return
	}
	defer p.Release()

	if task.Trigger != plugin.EnrichTriggerManual {
		rec, ok, _ := e.st.EnrichmentStatus(task.HistoryID, task.PluginID)
		if ok && p.Completed(rec.PluginVersion, rec.Status) {
			return
		}
	}
	it, loadErr := e.hist.Get(task.HistoryID, false)
	if loadErr != nil || !p.Matches(it.Kind, it.Tags, task.Trigger) || !p.AcceptsSize(it.Kind, it.TotalBytes) {
		return
	}
	src, lerr := e.loadHistoryContent(HistoryID(task.HistoryID))
	if lerr != nil {
		return
	}
	defer e.cs.Drop(src)
	item := submission.DescribePipelineItem(task.HistoryID, src, pipelineOrigin{
		Kind: it.OriginKind, DeviceID: ids.Device(it.DeviceID), PluginID: it.PluginID,
	})
	call := p.Begin(ctx)
	if call == nil {
		return
	}
	handle, err := e.cs.Retain(src.ID)
	if err != nil {
		return
	}
	defer func() { _ = e.cs.Release(handle.LeaseID) }()
	source, revoke := context.WithCancel(call)
	parts := plugins.LegacyParts(handle.Content.Parts)
	resultCall := p.NewCall(len(parts))
	input := &enrichmentInput{trigger: task.Trigger, tags: it.Tags, output: resultCall}
	input.InvocationSource = plugins.InvocationSource{
		Ctx: source, Meta: submission.PluginItem(item, false), Lease: handle.LeaseID, Desc: parts, Grants: &resultCall.Source, Enrich: true,
	}
	input.Store.Store(e.cs)

	started := time.Now()
	callErr := p.Invoke(call, input)
	revoke()
	result, callErr := resultCall.Finish(callErr)
	input.Store.Store(nil)
	if ctx.Err() != nil || errors.Is(call.Err(), context.Canceled) {
		return
	}
	outcome, code := diagnosticOutcome(callErr)
	e.diagnostic(ctx, DiagnosticRecord{
		Stage: "enrich", Result: outcome, Backend: "none", ContentKind: diagnosticKind(src),
		Code: code, Duration: time.Since(started),
	})
	e.auditRecordEnrichment(task.AuditGeneration, HistoryID(task.HistoryID), ids.Plugin(task.PluginID), time.Since(started).Milliseconds(), callErr)
	e.obs.RecordPluginExec(task.PluginID, time.Since(started))

	p.Publish(func() {
		e.hist.SaveEnrichment(store.SaveEnrichmentInput{
			ItemID: task.HistoryID, PluginID: task.PluginID, PluginVersion: p.Version,
			Status: result.Status, NowMs: history.Now().UnixMilli(),
		}, result)
	})
}

type enrichmentInput struct {
	plugins.InvocationSource
	trigger string
	tags    []string
	output  *plugins.EnrichmentCall
}

func (c *enrichmentInput) Trigger() string               { return c.trigger }
func (c *enrichmentInput) HasHistoryTag(tag string) bool { return slices.Contains(c.tags, tag) }
func (c *enrichmentInput) SetResult(result plugin.EnrichmentResult) error {
	return c.output.SetResult(result)
}

func (e *Node) EnrichHistory(ctx context.Context, req HistoryEnrichRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if req.HistoryID == "" {
		return fault.New(fault.InvalidArgument, "history ID is required")
	}
	e.lifetime.Lock()
	if err := e.needRunningLocked(); err != nil {
		e.lifetime.Unlock()
		return err
	}
	active := e.plugins.Ordered
	e.lifetime.Unlock()

	it, loadErr := e.hist.Metadata(string(req.HistoryID))
	if loadErr != nil {
		return loadErr
	}
	trigger := plugin.EnrichTriggerOnDemand
	if req.Force {
		trigger = plugin.EnrichTriggerManual
	}
	if !e.enqueueMatching(active, it.Kind, it.Tags, history.Enrichment{
		HistoryID: string(req.HistoryID), PluginID: string(req.PluginID),
		Trigger: trigger, AuditGeneration: e.auditGeneration(),
	}) {
		return fault.New(fault.NotFound, "no such enricher plugin")
	}
	return nil
}
