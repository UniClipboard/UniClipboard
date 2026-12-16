package plugins

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Enricher is one registration. A worker owns the slot from the version
// lookup through publication. Retirement can interrupt a call, but cannot
// interleave with publication.
type Enricher struct {
	PluginID, Version string
	spec              plugin.EnricherSpec
	impl              plugin.Enricher
	slot              chan struct{}

	mu      sync.Mutex
	cancel  context.CancelFunc
	retired bool
}

func NewEnricher(spec plugin.Spec, impl plugin.Enricher) *Enricher {
	s := *spec.Enricher
	s.Accepts = slices.Clone(s.Accepts)
	s.RequiredTags = slices.Clone(s.RequiredTags)
	s.Triggers = slices.Clone(s.Triggers)
	s.Annotations = slices.Clone(s.Annotations)
	s.TimeoutMS = cmp.Or(s.TimeoutMS, rpc.DefaultEnrichTimeoutMs)
	return &Enricher{
		PluginID: spec.ID, Version: spec.Version, spec: s, impl: impl,
		slot: make(chan struct{}, 1),
	}
}

func (p *Enricher) Matches(kind string, tags []string, trigger string) bool {
	if !slices.Contains(p.spec.Triggers, trigger) || !slices.Contains(p.spec.Accepts, kind) {
		return false
	}
	for _, tag := range p.spec.RequiredTags {
		if !slices.Contains(tags, tag) {
			return false
		}
	}
	return true
}

// Completed decides whether an earlier publication still applies.
func (p *Enricher) Completed(version, status string) bool {
	return p.Version == version && (status == plugin.EnrichStatusOK || status == plugin.EnrichStatusSkipped)
}

func (p *Enricher) AcceptsSize(kind string, size int64) bool {
	if bounded, ok := p.impl.(interface{ EnrichmentContentLimit(string) int64 }); ok {
		limit := bounded.EnrichmentContentLimit(kind)
		return limit <= 0 || size <= limit
	}
	return true
}

func (p *Enricher) Acquire(ctx context.Context) bool {
	select {
	case p.slot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// Begin starts the timeout after the host has prepared the source.
func (p *Enricher) Begin(ctx context.Context) context.Context {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.retired {
		return nil
	}
	call, cancel := context.WithTimeout(ctx, time.Duration(p.spec.TimeoutMS)*time.Millisecond)
	p.cancel = cancel
	return call
}

func (p *Enricher) Release() {
	p.mu.Lock()
	cancel := p.cancel
	p.cancel = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	<-p.slot
}

func (p *Enricher) Retire() {
	p.mu.Lock()
	p.retired = true
	cancel := p.cancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (p *Enricher) Publish(save func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.retired {
		save()
	}
}

// Invoke isolates plugin panics. The host still owns the content lease.
func (p *Enricher) Invoke(ctx context.Context, input plugin.EnrichContext) error {
	return Invoke(ctx, p.impl.Enrich, input)
}
