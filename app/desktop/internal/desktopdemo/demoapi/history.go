package demoapi

import (
	"cmp"
	"maps"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

func (s *Server) registerHistory() {
	s.mux.HandleFunc("GET /v1/history", s.listHistory)
	s.mux.HandleFunc("GET /v1/history/tags", readOnly(s.tags))
	s.mux.HandleFunc("GET /v1/history/{id}", s.withRecord(func(w http.ResponseWriter, _ *http.Request, row *record) {
		reply(w, row.item)
	}))
	s.mux.HandleFunc("GET /v1/history/{id}/content", s.withRecord(historyContent))
	s.mux.HandleFunc("GET /v1/history/{id}/annotations", s.withRecord(func(w http.ResponseWriter, _ *http.Request, _ *record) {
		reply(w, []engineapi.HistoryAnnotation{})
	}))
	s.mux.HandleFunc("GET /v1/history/{id}/annotations/{plugin}/{type}/assets/{key}", s.withRecord(func(w http.ResponseWriter, _ *http.Request, _ *record) {
		fail(w, http.StatusNotFound, "demo annotation asset not found")
	}))
	s.mux.HandleFunc("GET /v1/history/{id}/folder", s.withRecord(func(w http.ResponseWriter, _ *http.Request, _ *record) {
		reply(w, api.FolderListing{})
	}))
	s.mux.HandleFunc("PATCH /v1/history/{id}", s.withRecord(s.editHistory))
	s.mux.HandleFunc("DELETE /v1/history/{id}", s.withRecord(s.deleteHistory))
	s.mux.HandleFunc("POST /v1/history/{id}/use", s.withRecord(s.restoreHistory))
	s.mux.HandleFunc("GET /v1/clipboard", readOnly(func() api.ClipboardView { return s.clipboard }))
	s.mux.HandleFunc("PUT /v1/clipboard", s.setClipboard)
	s.mux.HandleFunc("POST /v1/history/search", s.searchHistory)
	s.mux.HandleFunc("POST /v1/history/search/candidates", s.searchCandidates)
	s.mux.HandleFunc("POST /v1/history/search/counts", s.searchCounts)
}

func (s *Server) withRecord(fn func(http.ResponseWriter, *http.Request, *record)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		index := slices.IndexFunc(s.history, func(row record) bool { return row.item.ID == r.PathValue("id") })
		if index < 0 {
			fail(w, http.StatusNotFound, "demo history item not found")
			return
		}
		fn(w, r, &s.history[index])
	}
}

func (s *Server) tags() []string {
	set := make(map[string]struct{})
	for _, tag := range s.seedTags {
		set[tag] = struct{}{}
	}
	for _, row := range s.history {
		for _, tag := range row.item.Tags {
			set[tag] = struct{}{}
		}
	}
	delete(set, plugin.TagFavorite)
	return slices.Sorted(maps.Keys(set))
}

func matchesTags(have, want []string, anyTag bool) bool {
	if len(want) == 0 {
		return true
	}
	count := 0
	for _, tag := range want {
		if slices.Contains(have, tag) {
			count++
		}
	}
	return count == len(want) || anyTag && count > 0
}

func inTimeRange(at, from, before int64) bool {
	return at >= from && (before == 0 || at < before)
}

func (s *Server) listHistory(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	from, before := queryInt(r, "from"), queryInt(r, "before")
	items := []api.HistoryItem{}
	for _, row := range s.history {
		item := row.item
		if inTimeRange(item.CreatedAt, from, before) &&
			(len(params["kind"]) == 0 || slices.Contains(params["kind"], item.Kind)) &&
			(len(params["origin"]) == 0 || slices.Contains(params["origin"], item.Origin)) &&
			(params.Get("device") == "" || params.Get("device") == item.DeviceID) &&
			matchesTags(item.Tags, params["tag"], false) {
			items = append(items, item)
		}
	}
	items, cursor := page(items, params.Get("cursor"), int(queryInt(r, "limit")))
	reply(w, api.HistoryPage{Items: items, NextCursor: cursor, Revision: s.historyRevision})
}

func historyContent(w http.ResponseWriter, r *http.Request, row *record) {
	index := queryInt(r, "part")
	if index < 0 || index >= int64(len(row.parts)) || !row.item.Parts[index].Available {
		fail(w, http.StatusNotFound, "demo history content unavailable")
		return
	}
	content := row.parts[index]
	w.Header().Set("Content-Type", row.item.Parts[index].MIME)
	w.Header().Set("Content-Length", strconv.Itoa(len(content.data)))
	if content.name != "" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": content.name}))
	}
	_, _ = w.Write(content.data)
}

func (s *Server) editHistory(w http.ResponseWriter, r *http.Request, row *record) {
	var update api.HistoryUpdate
	if !decode(w, r, &update) || !revisionOK(w, row.item.Revision, update.Revision) {
		return
	}
	if update.Tags != nil {
		row.item.Tags = *update.Tags
	}
	if update.ExpiresAtMs != nil {
		row.item.ExpiresAt = *update.ExpiresAtMs
	}
	row.item.Revision++
	row.item.UpdatedAt = time.Now().UnixMilli()
	s.historyRevision++
	s.changed("history", row.item.ID)
	reply(w, row.item)
}

func (s *Server) deleteHistory(w http.ResponseWriter, r *http.Request, row *record) {
	version, _ := strconv.ParseUint(r.URL.Query().Get("revision"), 10, 64)
	if !revisionOK(w, row.item.Revision, version) {
		return
	}
	id := row.item.ID
	s.history = slices.DeleteFunc(s.history, func(row record) bool { return row.item.ID == id })
	s.historyRevision++
	s.changed("history", id)
	w.WriteHeader(http.StatusOK)
}

func (r record) source() engineapi.HistorySearchSource {
	if r.item.DeviceID != "" {
		return engineapi.HistorySearchSource{Kind: "device", DeviceID: engineapi.DeviceID(r.item.DeviceID)}
	}
	return engineapi.HistorySearchSource{Kind: "local"}
}

func (r record) matches(q engineapi.HistorySearchQuery) bool {
	if !inTimeRange(r.item.CreatedAt, q.CreatedFromMs, q.CreatedBeforeMs) ||
		!matchesTags(r.item.Tags, q.Tags, q.TagMatch == "any") ||
		(len(q.Types) != 0 && !slices.Contains(q.Types, r.searchType())) ||
		(len(q.Sources) != 0 && !slices.Contains(q.Sources, r.source())) {
		return false
	}
	if len(q.Extensions) != 0 && !slices.ContainsFunc(r.parts, func(p part) bool {
		return slices.Contains(q.Extensions, extension(p.name))
	}) {
		return false
	}
	if len(q.TextTerms) == 0 {
		return true
	}
	text := strings.ToLower(r.title + " " + r.preview)
	return !slices.ContainsFunc(q.TextTerms, func(term string) bool {
		return !strings.Contains(text, strings.ToLower(term))
	})
}

func (r record) searchType() engineapi.HistorySearchType {
	if r.item.Kind == "text" && slices.ContainsFunc(r.item.Parts, func(p api.HistoryPart) bool { return p.MIME == "text/html" }) {
		return "richtext"
	}
	return engineapi.HistorySearchType(r.item.Kind)
}

func extension(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

func (r record) hit(terms []string) api.HistorySearchHit {
	text := r.preview
	if len(terms) == 0 || !slices.ContainsFunc(terms, func(term string) bool {
		return !strings.Contains(strings.ToLower(r.title), strings.ToLower(term))
	}) {
		text = cmp.Or(r.title, r.preview)
	}
	hit := api.HistorySearchHit{Item: r.item, Preview: engineapi.HistorySearchPreview{Text: text}}
	if len(terms) == 0 {
		return hit
	}
	runes := []rune(strings.ToLower(text))
	var needles [][]rune
	for _, term := range terms {
		if term != "" {
			needles = append(needles, []rune(strings.ToLower(term)))
		}
	}
	for i := 0; i < len(runes); i++ {
		end := i
		for _, term := range needles {
			if len(term) <= len(runes)-i && slices.Equal(runes[i:i+len(term)], term) {
				end = max(end, i+len(term))
			}
		}
		if end > i {
			hit.Preview.Highlights = append(hit.Preview.Highlights, engineapi.HistorySearchRange{Start: i, End: end})
			i = end - 1
		}
	}
	return hit
}

func (s *Server) searchHistory(w http.ResponseWriter, r *http.Request) {
	var req engine.HistorySearchRequest
	if !decode(w, r, &req) {
		return
	}
	matched := []record{}
	for _, row := range s.history {
		if row.matches(req.Query) {
			matched = append(matched, row)
		}
	}
	matched, cursor := page(matched, req.Cursor, req.Limit)
	hits := make([]api.HistorySearchHit, 0, len(matched))
	for _, row := range matched {
		hits = append(hits, row.hit(req.Query.TextTerms))
	}
	reply(w, api.HistorySearchPage{Hits: hits, NextCursor: cursor, HistoryRevision: s.historyRevision, EvaluatedAtMs: time.Now().UnixMilli()})
}

func (s *Server) searchCounts(w http.ResponseWriter, r *http.Request) {
	var req engine.HistorySearchCountsRequest
	if !decode(w, r, &req) {
		return
	}
	out := engineapi.HistorySearchCounts{Counts: make([]uint64, len(req.Queries)), HistoryRevision: s.historyRevision, EvaluatedAtMs: time.Now().UnixMilli()}
	for i, q := range req.Queries {
		for _, row := range s.history {
			if row.matches(q) {
				out.Counts[i]++
			}
		}
	}
	reply(w, out)
}

func (s *Server) searchCandidates(w http.ResponseWriter, r *http.Request) {
	var req engineapi.HistorySearchCandidatesRequest
	if !decode(w, r, &req) {
		return
	}
	values := s.catalogue(req.Field)
	candidates := []engine.HistorySearchCandidate{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		v := values[key]
		if strings.HasPrefix(strings.ToLower(v.Label), strings.ToLower(req.Prefix)) {
			candidates = append(candidates, v)
		}
	}
	candidates, cursor := page(candidates, req.Cursor, req.Limit)
	reply(w, engine.HistorySearchCandidatesPage{Candidates: candidates, NextCursor: cursor, HistoryRevision: s.historyRevision, EvaluatedAtMs: time.Now().UnixMilli()})
}

func (s *Server) catalogue(field string) map[string]engine.HistorySearchCandidate {
	out := map[string]engine.HistorySearchCandidate{}
	switch field {
	case "tag":
		for _, tag := range s.tags() {
			out[tag] = engine.HistorySearchCandidate{Value: tag, Label: tag}
		}
	case "source":
		for _, row := range s.history {
			source := row.source()
			key := cmp.Or(string(source.DeviceID), source.Kind)
			out[key] = engine.HistorySearchCandidate{Value: key, Label: cmp.Or(row.item.DeviceName, key), Source: &source}
		}
	case "extension":
		for _, row := range s.history {
			for _, part := range row.parts {
				if ext := extension(part.name); ext != "" {
					out[ext] = engine.HistorySearchCandidate{Value: ext, Label: ext}
				}
			}
		}
	}
	return out
}

func (s *Server) setClipboard(w http.ResponseWriter, r *http.Request) {
	var in api.SetClipboard
	if !decode(w, r, &in) {
		return
	}
	s.clipboard = api.ClipboardView{Files: in.Files}
	if in.Text != nil {
		s.clipboard.Formats = []string{"text/plain"}
		s.clipboard.Text = *in.Text
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) restoreHistory(w http.ResponseWriter, _ *http.Request, row *record) {
	view := api.ClipboardView{Summary: row.item.Kind}
	for i, meta := range row.item.Parts {
		if !meta.Available {
			continue
		}
		if meta.Kind == "file" {
			view.Files = append(view.Files, row.parts[i].name)
		} else {
			view.Formats = append(view.Formats, meta.MIME)
			if meta.MIME == "text/plain" {
				view.Text = string(row.parts[i].data)
			}
		}
	}
	if len(row.item.Parts) > 0 && len(view.Files)+len(view.Formats) == 0 {
		fail(w, http.StatusNotFound, "demo history content unavailable")
		return
	}
	s.clipboard = view
	reply(w, engineapi.RestoreSyncResult{LocalApplied: true, SyncDisposition: engineapi.SyncNotRequested})
}
