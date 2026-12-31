package history

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/store"
)

const MaxTags = policy.MaxTags

func validKind(k api.HistoryKind) bool {
	switch k {
	case api.HistoryText, api.HistoryImage, api.HistoryFiles, api.HistoryDirectory, api.HistoryDirectoryReference:
		return true
	}
	return false
}

func KindOf(t string) api.HistoryKind {
	if validKind(api.HistoryKind(t)) {
		return api.HistoryKind(t)
	}
	return api.HistoryText
}

func NormalizeTags(tags []string) ([]string, *fault.Error) {
	return policy.NormalizeTags(tags)
}

// Both read paths filter tags and creation time in the metadata predicate.
func metadata(tags []string, from, before int64) store.HistoryFilter {
	return store.HistoryFilter{Tags: tags, FromMs: from, BeforeMs: before}
}

func validRange(from, before int64) bool {
	return from >= 0 && before >= 0 && (before == 0 || from < before)
}

func normalizeFilter(f *api.HistoryFilter) (store.HistoryFilter, *fault.Error) {
	out := metadata(nil, f.CreatedFromMs, f.CreatedBeforeMs)
	if !validRange(f.CreatedFromMs, f.CreatedBeforeMs) {
		return out, fault.New(api.CodeInvalidArgument, "invalid created time range")
	}
	f.Kinds = slices.Compact(slices.Sorted(slices.Values(f.Kinds)))
	for _, k := range f.Kinds {
		if !validKind(k) {
			return out, fault.New(api.CodeInvalidArgument, "unknown history kind")
		}
		out.Kinds = append(out.Kinds, string(k))
	}
	f.OriginKinds = slices.Compact(slices.Sorted(slices.Values(f.OriginKinds)))
	for _, k := range f.OriginKinds {
		switch k {
		case api.OriginKindAppleHandoff, api.OriginKindLocalSystem, api.OriginKindRemoteDevice, api.OriginKindAction, api.OriginKindExplicit, api.OriginKindExternal, api.OriginKindMigration:
			out.OriginKinds = append(out.OriginKinds, string(k))
		default:
			return out, fault.New(api.CodeInvalidArgument, "unknown origin kind")
		}
	}
	tags, err := NormalizeTags(f.Tags)
	f.Tags, out.Tags = tags, tags
	out.DeviceID = string(f.DeviceID)
	return out, err
}

func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validSource(s api.HistorySearchSource) bool {
	switch s.Kind {
	case "local", "apple_handoff", "remote_device", "external", "migration":
		return s.DeviceID == ""
	case "device":
		return s.DeviceID != "" && validText(string(s.DeviceID), 256)
	}
	return false
}

// Bound original bytes before case folding, dropping blanks or deduplication.
func searchTerms(terms []string) ([]string, bool) {
	var out []string
	total := 0
	for _, term := range terms {
		total += len(term)
		if total > 8192 || !validText(term, 4096) {
			return nil, false
		}
		if term != "" {
			out = append(out, strings.ToLower(term))
		}
	}
	slices.Sort(out)
	return slices.Compact(out), true
}

func extension(s string) string {
	return strings.ToLower(strings.TrimPrefix(s, "."))
}

func extensions(values []string) ([]string, bool) {
	out := slices.Clone(values)
	for i, v := range out {
		v = extension(v)
		if v == "" || !validText(v, 64) || strings.ContainsAny(v, "/\\") {
			return nil, false
		}
		out[i] = v
	}
	slices.Sort(out)
	return slices.Compact(out), true
}

// Search and prospective counts use the same normalized query and predicate.
func normalizeQuery(q *api.HistorySearchQuery) (store.SearchFilter, *fault.Error) {
	bad := func() (store.SearchFilter, *fault.Error) {
		return store.SearchFilter{}, fault.New(api.CodeInvalidArgument, "invalid history search query")
	}
	if len(q.TextTerms) > 16 || max(len(q.Types), len(q.Tags), len(q.Sources), len(q.Extensions)) > 64 || !validRange(q.CreatedFromMs, q.CreatedBeforeMs) {
		return bad()
	}
	terms, ok := searchTerms(q.TextTerms)
	if !ok {
		return bad()
	}
	q.TextTerms = terms
	q.Types = slices.Compact(slices.Sorted(slices.Values(q.Types)))
	var types []string
	for _, t := range q.Types {
		if t != "richtext" && !validKind(api.HistoryKind(t)) {
			return bad()
		}
		types = append(types, string(t))
	}
	tags, err := NormalizeTags(q.Tags)
	if err != nil || (q.TagMatch != "" && q.TagMatch != "all" && q.TagMatch != "any") {
		return bad()
	}
	q.Tags = tags
	if q.TagMatch == "" || len(tags) == 0 {
		q.TagMatch = "all"
	}
	exts, ok := extensions(q.Extensions)
	if !ok {
		return bad()
	}
	q.Extensions = exts
	q.Sort = cmp.Or(q.Sort, api.HistorySearchSortCreatedAt)
	if q.Sort != api.HistorySearchSortCreatedAt && q.Sort != api.HistorySearchSortRecentUse {
		return bad()
	}
	q.Sources = slices.Clone(q.Sources)
	slices.SortFunc(q.Sources, func(a, b api.HistorySearchSource) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), cmp.Compare(a.DeviceID, b.DeviceID))
	})
	q.Sources = slices.Compact(q.Sources)
	f := store.SearchFilter{
		HistoryFilter: metadata(tags, q.CreatedFromMs, q.CreatedBeforeMs),
		Terms:         terms, Types: types, Extensions: exts, TagAny: q.TagMatch == "any", Sort: string(q.Sort),
	}
	for _, s := range q.Sources {
		if !validSource(s) {
			return bad()
		}
		f.Sources = append(f.Sources, store.SearchSource{Kind: s.Kind, DeviceID: string(s.DeviceID)})
	}
	return f, nil
}
