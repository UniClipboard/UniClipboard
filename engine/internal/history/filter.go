package history

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
)

const MaxTags = 1000

type Kind string
type OriginKind string
type Sort string
type SearchType string
type TagMatch string

const (
	Directory          Kind = "directory"
	DirectoryReference Kind = "directory_reference"
	Text               Kind = "text"
	Image              Kind = "image"
	Files              Kind = "files"

	LocalSystem  OriginKind = "local_system"
	RemoteDevice OriginKind = "remote_device"
	Action       OriginKind = "action"
	Explicit     OriginKind = "explicit"
	External     OriginKind = "external"
	Migration    OriginKind = "migration"

	CreatedAt Sort = "created_at"
	RecentUse Sort = "recent_use"
)

func (k Kind) valid() bool {
	switch k {
	case Text, Image, Files, Directory, DirectoryReference:
		return true
	}
	return false
}

func KindOf(t string) Kind {
	if Kind(t).valid() {
		return Kind(t)
	}
	return Text
}

// The device identifier is supplied by the caller. Both normalized forms are
// serialized directly for cursor binding. Keep the declaration order stable.
type Filter[D ~string] struct {
	Kinds           []Kind
	Tags            []string
	OriginKinds     []OriginKind
	DeviceID        D
	CreatedFromMs   int64
	CreatedBeforeMs int64
}

type Source[D ~string] struct {
	Kind     string `json:"kind"`
	DeviceID D      `json:"device_id,omitempty"`
}

type Query[D ~string] struct {
	TextTerms       []string     `json:"text_terms,omitempty"`
	Types           []SearchType `json:"types,omitempty"`
	Tags            []string     `json:"tags,omitempty"`
	TagMatch        TagMatch     `json:"tag_match,omitempty"`
	Sources         []Source[D]  `json:"sources,omitempty"`
	Extensions      []string     `json:"extensions,omitempty"`
	CreatedFromMs   int64        `json:"created_from_ms,omitempty"`
	CreatedBeforeMs int64        `json:"created_before_ms,omitempty"`
	Sort            Sort         `json:"sort,omitempty"`
}

func NormalizeTags(tags []string) ([]string, *fault.Error) {
	if len(tags) > MaxTags*4 {
		return nil, fault.New(fault.InvalidArgument, "too many tags")
	}
	for _, t := range tags {
		if t == "" || !utf8.ValidString(t) || utf8.RuneCountInString(t) > 64 {
			return nil, fault.New(fault.InvalidArgument, "a tag must be 1..64 Unicode characters")
		}
	}
	// Even an omitted tag set has always been signed as [] in a list filter.
	out := append([]string{}, tags...)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > MaxTags {
		return nil, fault.New(fault.InvalidArgument, "at most 1000 tags")
	}
	return out, nil
}

// Both read paths filter tags and creation time in the metadata predicate.
func metadata(tags []string, from, before int64) store.HistoryFilter {
	return store.HistoryFilter{Tags: tags, FromMs: from, BeforeMs: before}
}

func validRange(from, before int64) bool {
	return from >= 0 && before >= 0 && (before == 0 || from < before)
}

func (f *Filter[D]) normalize() (store.HistoryFilter, *fault.Error) {
	out := metadata(nil, f.CreatedFromMs, f.CreatedBeforeMs)
	if !validRange(f.CreatedFromMs, f.CreatedBeforeMs) {
		return out, fault.New(fault.InvalidArgument, "invalid created time range")
	}
	f.Kinds = slices.Compact(slices.Sorted(slices.Values(f.Kinds)))
	for _, k := range f.Kinds {
		if !k.valid() {
			return out, fault.New(fault.InvalidArgument, "unknown history kind")
		}
		out.Kinds = append(out.Kinds, string(k))
	}
	f.OriginKinds = slices.Compact(slices.Sorted(slices.Values(f.OriginKinds)))
	for _, k := range f.OriginKinds {
		switch k {
		case LocalSystem, RemoteDevice, Action, Explicit, External, Migration:
			out.OriginKinds = append(out.OriginKinds, string(k))
		default:
			return out, fault.New(fault.InvalidArgument, "unknown origin kind")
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

func (s Source[D]) valid() bool {
	switch s.Kind {
	case "local", "external", "migration":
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
func (q *Query[D]) normalize() (store.SearchFilter, *fault.Error) {
	bad := func() (store.SearchFilter, *fault.Error) {
		return store.SearchFilter{}, fault.New(fault.InvalidArgument, "invalid history search query")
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
		if t != "richtext" && !Kind(t).valid() {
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
	q.Sort = cmp.Or(q.Sort, CreatedAt)
	if q.Sort != CreatedAt && q.Sort != RecentUse {
		return bad()
	}
	q.Sources = slices.Clone(q.Sources)
	slices.SortFunc(q.Sources, func(a, b Source[D]) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), cmp.Compare(a.DeviceID, b.DeviceID))
	})
	q.Sources = slices.Compact(q.Sources)
	f := store.SearchFilter{
		HistoryFilter: metadata(tags, q.CreatedFromMs, q.CreatedBeforeMs),
		Terms:         terms, Types: types, Extensions: exts, TagAny: q.TagMatch == "any", Sort: string(q.Sort),
	}
	for _, s := range q.Sources {
		if !s.valid() {
			return bad()
		}
		f.Sources = append(f.Sources, store.SearchSource{Kind: s.Kind, DeviceID: string(s.DeviceID)})
	}
	return f, nil
}
