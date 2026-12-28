package history

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// Sidebar and visible trial counts have independent lifetimes. A prefix
// edit cannot cancel the sidebar's count for the current collection.
type countRequest struct {
	key        string
	generation uint64
	cancel     context.CancelFunc
	values     map[string]uint64
}

// Keep the displayed counts stable during a replacement read. A query or
// service change can also discard the values with reset.
func (c *countRequest) invalidate() {
	if c.cancel != nil {
		c.cancel()
	}
	*c = countRequest{generation: c.generation + 1, values: c.values}
}

func (c *countRequest) reset() {
	c.invalidate()
	c.values = nil
}

func (s *Session) Count(q engineapi.HistorySearchQuery) (uint64, bool) {
	n, ok := s.counts.values[model.Key(q)]
	return n, ok
}

func collectionQuery(tag string) engineapi.HistorySearchQuery {
	if tag == plugin.TagFavorite {
		return engineapi.HistorySearchQuery{Tags: []string{tag}}
	}
	return engineapi.HistorySearchQuery{TagMatch: "all", Tags: model.SingleSearchValue(tag)}
}

func (s *Session) ScopeCount(scope string) (uint64, bool) {
	var tag string
	switch scope {
	case "all":
	case "pinned":
		tag = plugin.TagFavorite
	default:
		var ok bool
		tag, ok = strings.CutPrefix(scope, "tag:")
		if !ok || tag == "" {
			return 0, false
		}
	}
	key := model.Key(collectionQuery(tag))
	if n, ok := s.sidebar.values[key]; ok {
		return n, true
	}
	n, ok := s.counts.values[key]
	return n, ok
}

func (s *Session) SidebarCounts(tags []string) {
	if s.panel || s.serviceID == "" || s.invalid {
		return
	}
	queries := make([]engineapi.HistorySearchQuery, 0, min(model.MaxCounts, 2+len(tags)))
	queries = append(queries, collectionQuery(""), collectionQuery(plugin.TagFavorite))
	for _, id := range tags[:min(len(tags), model.MaxCounts-2)] {
		queries = append(queries, collectionQuery(id))
	}
	s.requestCounts(&s.sidebar, queries)
}

func (s *Session) RequestCounts(queries []engineapi.HistorySearchQuery) {
	if len(queries) == 0 || s.client == nil || s.invalid || s.ctx.Err() != nil {
		return
	}
	s.requestCounts(&s.counts, queries[:min(len(queries), model.MaxCounts)])
}

func (s *Session) requestCounts(c *countRequest, queries []engineapi.HistorySearchQuery) {
	raw, _ := json.Marshal(queries)
	key := string(raw)
	if key == c.key {
		return
	}
	c.invalidate()
	ctx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
	c.key, c.cancel = key, cancel
	generation := c.generation
	go func() {
		defer cancel()
		out, err := s.client.CountHistorySearches(ctx, engineapi.HistorySearchCountsRequest{Queries: queries})
		if err != nil || len(out.Counts) != len(queries) {
			return
		}
		values := make(map[string]uint64, len(queries))
		for i, n := range out.Counts {
			values[model.Key(queries[i])] = n
		}
		s.post(func() {
			if s.ctx.Err() == nil && generation == c.generation {
				c.values = values
			}
		})
	}()
}
