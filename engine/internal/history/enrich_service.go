package history

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const enrichGlobalWorkers = 2

// EnrichRequest requests high-priority on-demand or manual enrichment.
type EnrichRequest struct {
	HistoryID ids.History `json:"history_id"`
	PluginID  ids.Plugin  `json:"plugin_id,omitempty"`
	Force     bool        `json:"force,omitempty"`
}

// EnricherConfig wires History's enrichment scheduler to sibling owners.
type EnricherConfig struct {
	Runtime      *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Store        *store.Store
	Records      *Records
	Content      *content.Store
	Obs          *observability.Service
	Enrichers    func() []*plugins.Enricher
	FindEnricher func(ids.Plugin) *plugins.Enricher
}

// Enricher owns bounded background and on-demand history enrichment execution.
type Enricher struct {
	rt      *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	st      *store.Store
	hist    *Records
	cs      *content.Store
	obs     *observability.Service
	list    func() []*plugins.Enricher
	find    func(ids.Plugin) *plugins.Enricher
	mu      sync.Mutex
	ctx     context.Context
	queue   EnrichmentQueue
	workers int
	wg      sync.WaitGroup
}

// NewEnricher constructs the history enrichment coordinator.
func NewEnricher(cfg EnricherConfig) *Enricher {
	return &Enricher{
		rt:   cfg.Runtime,
		st:   cfg.Store,
		hist: cfg.Records,
		cs:   cfg.Content,
		obs:  cfg.Obs,
		list: cfg.Enrichers,
		find: cfg.FindEnricher,
	}
}

// Start binds enrichment workers to the active run context.
func (s *Enricher) Start(parent context.Context) {
	s.mu.Lock()
	s.ctx = parent
	s.mu.Unlock()
}

// Stop cancels pending enrichments and waits for active workers to exit.
func (s *Enricher) Stop() {
	s.mu.Lock()
	s.ctx = nil
	s.queue = EnrichmentQueue{}
	s.mu.Unlock()
	s.wg.Wait()
}

// HoldForTest acquires the enrichment mutex until the returned release function is called.
func (s *Enricher) HoldForTest() func() {
	s.mu.Lock()
	var once sync.Once
	return func() { once.Do(s.mu.Unlock) }
}

func (s *Enricher) enqueue(task Enrichment) {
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
			s.run(ctx, job)
		}
	})
}

// EnqueueCommit schedules matching on-commit enrichers for a newly committed record.
func (s *Enricher) EnqueueCommit(generation int64, historyID, kind string, tags []string) {
	s.enqueueMatching(s.list(), kind, tags, Enrichment{
		HistoryID: historyID, Trigger: plugin.EnrichTriggerOnCommit, AuditGeneration: generation,
	})
}

func (s *Enricher) enqueueMatching(enrichers []*plugins.Enricher, kind string, tags []string, task Enrichment) bool {
	selected := task.PluginID
	found := selected == ""
	for _, p := range enrichers {
		if p == nil || selected != "" && p.PluginID != selected {
			continue
		}
		found = true
		if p.Matches(kind, tags, task.Trigger) {
			task.PluginID = p.PluginID
			s.enqueue(task)
		}
	}
	return found
}

func (s *Enricher) run(ctx context.Context, task Enrichment) {
	p := s.find(ids.Plugin(task.PluginID))
	if p == nil || ctx.Err() != nil || !p.Acquire(ctx) {
		return
	}
	defer p.Release()

	if task.Trigger != plugin.EnrichTriggerManual {
		rec, ok, _ := s.st.EnrichmentStatus(task.HistoryID, task.PluginID)
		if ok && p.Completed(rec.PluginVersion, rec.Status) {
			return
		}
	}
	it, loadErr := s.hist.Get(task.HistoryID, false)
	if loadErr != nil || !p.Matches(it.Kind, it.Tags, task.Trigger) || !p.AcceptsSize(it.Kind, it.TotalBytes) {
		return
	}
	src, lerr := s.hist.LoadContent(task.HistoryID, false)
	if lerr != nil {
		return
	}
	defer s.cs.Drop(src)
	item := plugins.DescribePipelineItem(task.HistoryID, src, plugins.PipelineOrigin{
		Kind: it.OriginKind, DeviceID: ids.Device(it.DeviceID), PluginID: it.PluginID,
	})
	call := p.Begin(ctx)
	if call == nil {
		return
	}
	handle, err := s.cs.Retain(src.ID)
	if err != nil {
		return
	}
	defer func() { _ = s.cs.Release(handle.LeaseID) }()
	source, revoke := context.WithCancel(call)
	parts := plugins.LegacyParts(handle.Content.Parts)
	resultCall := p.NewCall(len(parts))
	input := &enrichmentInput{trigger: task.Trigger, tags: it.Tags, output: resultCall}
	input.InvocationSource = plugins.InvocationSource{
		Ctx: source, Meta: plugins.PluginItem(item, false), Lease: handle.LeaseID, Desc: parts, Grants: &resultCall.Source, Enrich: true,
	}
	input.Store.Store(s.cs)

	started := time.Now()
	callErr := p.Invoke(call, input)
	revoke()
	result, callErr := resultCall.Finish(callErr)
	input.Store.Store(nil)
	if ctx.Err() != nil || errors.Is(call.Err(), context.Canceled) {
		return
	}
	outcome, code := observability.DiagnosticOutcome(callErr)
	s.obs.Diagnostic(ctx, observability.DiagnosticRecord{
		Stage: "enrich", Result: outcome, Backend: "none", ContentKind: observability.DiagnosticKind(src),
		Code: code, Duration: time.Since(started),
	})
	s.obs.RecordEnrichment(task.AuditGeneration, task.HistoryID, task.PluginID, time.Since(started).Milliseconds(), callErr)
	s.obs.RecordPluginExec(task.PluginID, time.Since(started))

	p.Publish(func() {
		s.hist.SaveEnrichment(store.SaveEnrichmentInput{
			ItemID: task.HistoryID, PluginID: task.PluginID, PluginVersion: p.Version,
			Status: result.Status, NowMs: Now().UnixMilli(),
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

// EnrichHistory schedules high-priority on-demand or manual enrichment for an existing record.
func (s *Enricher) EnrichHistory(ctx context.Context, req EnrichRequest) error {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if req.HistoryID == "" {
		return fault.New(fault.InvalidArgument, "history ID is required")
	}
	s.rt.Lock()
	if err := s.rt.NeedRunningLocked(); err != nil {
		s.rt.Unlock()
		return err
	}
	s.rt.Unlock()

	it, loadErr := s.hist.Metadata(string(req.HistoryID))
	if loadErr != nil {
		return loadErr
	}
	trigger := plugin.EnrichTriggerOnDemand
	if req.Force {
		trigger = plugin.EnrichTriggerManual
	}
	if !s.enqueueMatching(s.list(), it.Kind, it.Tags, Enrichment{
		HistoryID: string(req.HistoryID), PluginID: string(req.PluginID),
		Trigger: trigger, AuditGeneration: s.obs.Generation(),
	}) {
		return fault.New(fault.NotFound, "no such enricher plugin")
	}
	return nil
}
