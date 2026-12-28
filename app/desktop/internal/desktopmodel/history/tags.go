package history

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

func IsFavorite(tags []string) bool { return slices.Contains(tags, plugin.TagFavorite) }

func VisibleTags(tags []string) []string {
	return RemoveTag(tags, plugin.TagFavorite)
}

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
