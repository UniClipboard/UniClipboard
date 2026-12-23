package history

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

// The favorite marker is stored with tags but never edited as a custom tag.
func IsFavorite(tags []string) bool { return slices.Contains(tags, plugin.TagFavorite) }

func VisibleTags(tags []string) []string {
	return RemoveTag(tags, plugin.TagFavorite)
}

func withFavorite(tags []string, on bool) []string {
	if !on {
		return VisibleTags(tags)
	}
	out := make([]string, 0, len(tags)+1)
	for _, tag := range tags {
		if tag != plugin.TagFavorite {
			out = append(out, tag)
		}
	}
	return append(out, plugin.TagFavorite)
}

func (s *Session) AllFavorited(ids []string) bool {
	for _, id := range ids {
		if !IsFavorite(s.items[id].Tags) {
			return false
		}
	}
	return len(ids) > 0
}

// A batch captures only the values needed for the revision-checked writes.
// The worker never inspects the current window or a mutable selection.
type tagEdit struct {
	id            string
	revision      uint64
	tags          []string
	savedRevision uint64
	updatedAt     int64
}

func (s *Session) PrepareFavorites(ids []string, publish func(map[string][]string)) (func(context.Context) error, bool) {
	on := !s.AllFavorited(ids)
	edits := make([]tagEdit, 0, len(ids))
	for _, id := range ids {
		item, ok := s.items[id]
		if !ok {
			return nil, false
		}
		if IsFavorite(item.Tags) != on {
			edits = append(edits, tagEdit{id: id, revision: item.Revision, tags: withFavorite(item.Tags, on)})
		}
	}
	return s.saveTags(edits, publish), on
}

func (s *Session) PrepareTags(id string, tags []string, publish func(map[string][]string)) func(context.Context) error {
	item, ok := s.items[id]
	if !ok {
		return nil
	}
	edit := tagEdit{id: id, revision: item.Revision, tags: withFavorite(tags, IsFavorite(item.Tags))}
	return s.saveTags([]tagEdit{edit}, publish)
}

func (s *Session) saveTags(edits []tagEdit, publish func(map[string][]string)) func(context.Context) error {
	service := s.serviceID
	return func(ctx context.Context) error {
		// A later conflict does not undo earlier writes. Publish the confirmed
		// prefix once, before the worker posts the end of the busy interval.
		confirmed := edits[:0]
		var err error
		for _, edit := range edits {
			var saved api.HistoryItem
			saved, err = s.client.UpdateHistory(ctx, edit.id, api.HistoryUpdate{Revision: edit.revision, Tags: &edit.tags})
			if err != nil {
				break
			}
			if saved.ID == edit.id && saved.Revision >= edit.revision {
				edit.tags, edit.savedRevision, edit.updatedAt = saved.Tags, saved.Revision, saved.UpdatedAt
				confirmed = append(confirmed, edit)
			}
		}
		if len(confirmed) > 0 {
			s.post(func() {
				if s.ctx.Err() != nil || s.serviceID != service || s.invalid {
					return
				}
				changed := s.acceptTags(confirmed)
				if publish != nil && len(changed) > 0 {
					publish(changed)
				}
			})
		}
		return err
	}
}

func (s *Session) acceptTags(confirmed []tagEdit) map[string][]string {
	changed := make(map[string][]string, len(confirmed))
	for _, edit := range confirmed {
		item, ok := s.items[edit.id]
		if !ok || item.Revision != edit.revision {
			continue
		}
		item.Tags, item.Revision, item.UpdatedAt = edit.tags, edit.savedRevision, edit.updatedAt
		s.items[edit.id] = item
		changed[edit.id] = edit.tags
	}
	if len(changed) != 0 {
		s.rows = slices.Clone(s.rows)
		for i, row := range s.rows {
			if tags, ok := changed[row.ID]; ok {
				s.rows[i].Tags = tags
			}
		}
	}
	return changed
}

// TagChoice is a per-query snapshot. Built-in labels participate in duplicate
// detection in the active locale, but are never offered for assignment.
type TagChoice struct {
	ID, Label string
	Count     int
	Builtin   bool
	prefix    bool
}

// SuggestTags consumes the scratch choices and preserves catalogue order on
// ties. Only unmatched searches fall back to three frequent tags.
func SuggestTags(query string, assigned []string, choices []TagChoice) (create string, candidates []TagChoice) {
	name := strings.TrimSpace(query)
	needle := strings.ToLower(name)
	if name != plugin.TagFavorite && !strings.HasPrefix(name, "builtin:") && utf8.RuneCountInString(name) <= 64 {
		create = name
	}
	candidates = choices[:0]
	matched := false
	for _, tag := range choices {
		if strings.EqualFold(tag.Label, name) || tag.ID == name {
			create = ""
		}
		if tag.Builtin || slices.Contains(assigned, tag.ID) {
			continue
		}
		pos := strings.Index(strings.ToLower(tag.Label), needle)
		if pos >= 0 && !matched {
			matched = true
			candidates = candidates[:0]
		}
		if pos >= 0 || !matched {
			tag.prefix = pos == 0
			candidates = append(candidates, tag)
		}
	}
	slices.SortStableFunc(candidates, func(a, b TagChoice) int {
		if a.prefix != b.prefix {
			if a.prefix {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.Count, a.Count)
	})
	limit := 6
	if !matched {
		limit = 3
	}
	return create, candidates[:min(limit, len(candidates))]
}

func AddTag(tags []string, id string) ([]string, bool) {
	if id == plugin.TagFavorite || slices.Contains(tags, id) {
		return nil, false
	}
	return append(slices.Clip(tags), id), true
}

func RemoveTag(tags []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(tags), func(v string) bool { return v == id })
}
