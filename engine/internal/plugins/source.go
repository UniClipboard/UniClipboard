package plugins

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/plugin"
)

// Source shares the result latch with the invocation. Opening a part consumes
// its grant, even if the host fails to open it. Closing frees only the reader
// slot, never the grant. The bitmap is unnecessary for metadata-only calls.
type Source struct {
	invocation
	kind, ended string
	parts       int
	opened      []bool
	live        int
}

func (s *Source) Reserve(ctx context.Context, index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.sealed || ctx.Err() != nil:
		return fault.New(api.CodeResourceExpired, s.ended)
	case index < 0 || index >= s.parts || (len(s.opened) > index && s.opened[index]):
		return fault.New(api.CodeInvalidArgument, "invalid or reopened "+s.kind+" part")
	case s.live >= 4:
		return fault.New(api.CodeLimitExceeded, "too many open "+s.kind+" parts")
	}
	if s.opened == nil {
		s.opened = make([]bool, s.parts)
	}
	s.opened[index] = true
	s.live++
	return nil
}

func (s *Source) Release() {
	s.mu.Lock()
	s.live--
	s.mu.Unlock()
}

func (s *Source) Failed(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sealed && s.fault == nil {
		s.fault = err
	}
}

type EnrichmentCall struct {
	Source
	enricher *Enricher
	result   plugin.EnrichmentResult
}

func (p *Enricher) NewCall(parts int) *EnrichmentCall {
	c := &EnrichmentCall{enricher: p}
	c.Source = Source{parts: parts, kind: "enrich", ended: "the enrichment has ended"}
	return c
}

func (c *EnrichmentCall) SetResult(result plugin.EnrichmentResult) error {
	return c.change(c.ended, func() error {
		if code, reason := c.enricher.AcceptResult(&c.result, result); code != "" {
			return fault.New(api.Code(code), reason)
		}
		return nil
	})
}

func (c *EnrichmentCall) Finish(err error) (plugin.EnrichmentResult, error) {
	if failure := c.seal(); failure != nil {
		err = failure
	} else if err == nil && c.result.Status == "" {
		err = fault.New(api.CodeInvalidArgument, "enricher produced no result")
	}
	c.enricher = nil
	if err != nil {
		return plugin.EnrichmentResult{Status: "failed"}, err
	}
	return c.result, nil
}
