package history

import (
	"context"
	"maps"
	"slices"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func mergeSearchCandidates(base, extra []engineapi.HistorySearchCandidate) []engineapi.HistorySearchCandidate {
	if len(extra) == 0 {
		return slices.Clone(base)
	}
	out := slices.Clone(base)
	seen := make(map[string]bool, len(out))
	for _, c := range out {
		seen[c.Value] = true
	}
	for _, c := range extra {
		if !seen[c.Value] {
			seen[c.Value] = true
			out = append(out, c)
		}
	}
	return out
}

type catalogue struct {
	base          map[string][]engineapi.HistorySearchCandidate
	complete      map[string]bool
	field, prefix string
	generation    uint64
	cancel        context.CancelFunc
}

func (s *Session) CatalogueComplete(field string) bool { return s.catalogue.complete[field] }

func (s *Session) InvalidateCatalogue() {
	c := &s.catalogue
	if c.cancel != nil {
		c.cancel()
	}
	*c = catalogue{generation: c.generation + 1}
}

// Reuse complete base pages across edits so multilingual and pinyin matching
// can still find values whose service IDs do not start with the typed prefix.
func (s *Session) LoadCatalogue(field, prefix string, publish func(map[string][]engineapi.HistorySearchCandidate)) {
	if s.client == nil || s.ctx.Err() != nil || s.invalid || s.displayed == "" {
		return
	}
	c := &s.catalogue
	if field == "" || prefix == "" || c.complete[field] {
		field, prefix = "", ""
	}
	if field == c.field && prefix == c.prefix && (c.cancel != nil || c.base != nil) {
		return
	}
	if c.cancel != nil {
		c.cancel()
	}
	c.field, c.prefix = field, prefix
	c.generation++
	generation := c.generation
	base, complete := c.base, c.complete
	if base != nil && field == "" {
		c.cancel = nil
		publish(base)
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 6*time.Second)
	c.cancel = cancel
	go func() {
		defer cancel()
		if base == nil {
			base, complete = s.baseCatalogue(ctx)
			if base == nil {
				return
			}
		}
		values := base
		if field != "" && !complete[field] {
			page, err := s.client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: field, Prefix: prefix, Limit: 200})
			if err != nil {
				return
			}
			values = maps.Clone(base)
			values[field] = mergeSearchCandidates(base[field], page.Candidates)
		}
		s.post(func() {
			if s.ctx.Err() != nil || generation != c.generation {
				return
			}
			c.base, c.complete, c.cancel = base, complete, nil
			if complete[field] {
				c.field, c.prefix = "", ""
			}
			publish(values)
		})
	}()
}

func (s *Session) baseCatalogue(ctx context.Context) (map[string][]engineapi.HistorySearchCandidate, map[string]bool) {
	base := map[string][]engineapi.HistorySearchCandidate{}
	complete := map[string]bool{}
	for _, field := range []string{"tag", "source", "extension"} {
		page, err := s.client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: field, Limit: 200})
		if err != nil {
			return nil, nil
		}
		base[field] = page.Candidates
		complete[field] = page.NextCursor == ""
	}
	return base, complete
}
