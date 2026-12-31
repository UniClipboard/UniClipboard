// Package history defines shared search values and presentation facts.
package history

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// Word retains rune offsets so both editors can replace a completion.
type Word struct {
	Start, End              int
	Dimension, Partial, Raw string
	Committed               bool
}

// Dimensions lists the filter words that can be cleared by the editor.
func Dimensions() [5]string { return [5]string{"type", "tag", "source", "time", "extension"} }

var searchPrefixes = map[string]string{"type": "/", "tag": "#", "source": "@", "time": "on:", "extension": "ext:"}

func Words(buffer string) []Word {
	r := []rune(buffer)
	var out []Word
	for i := 0; i < len(r); {
		if unicode.IsSpace(r[i]) {
			i++
			continue
		}
		start := i
		i = wordEnd(r, i)
		raw := string(r[start:i])
		w := Word{Start: start, End: i, Raw: raw, Committed: i < len(r) && unicode.IsSpace(r[i])}
		if r[start] != '"' && r[start] != '\'' && r[start] != '\\' {
			for _, dim := range Dimensions() {
				prefix := searchPrefixes[dim]
				if strings.HasPrefix(strings.ToLower(raw), prefix) {
					w.Dimension = dim
					w.Partial = Literal(raw[len(prefix):])
					break
				}
			}
			if w.Dimension == "type" && strings.ContainsAny(w.Partial, "/\\") {
				w.Dimension = ""
			}
		}
		out = append(out, w)
	}
	return out
}

func wordEnd(r []rune, i int) int {
	var quote rune
	for i < len(r) {
		ch := r[i]
		if ch == '\\' && i+1 < len(r) {
			i += 2
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if unicode.IsSpace(ch) {
			break
		}
		i++
	}
	return i
}

func textTerms(text string) (terms []string, favorite bool) {
	for _, word := range Words(text) {
		if word.Dimension == "tag" && word.Partial == plugin.TagFavorite {
			favorite = true
			continue
		}
		terms = append(terms, Literal(word.Raw))
	}
	return terms, favorite
}

func Literal(s string) string {
	if strings.HasPrefix(s, "\"") {
		if v, err := strconv.Unquote(s); err == nil {
			return v
		}
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
	}
	var out strings.Builder
	escape := false
	for _, r := range s {
		if escape {
			out.WriteRune(r)
			escape = false
		} else if r == '\\' {
			escape = true
		} else {
			out.WriteRune(r)
		}
	}
	if escape {
		out.WriteRune('\\')
	}
	return out.String()
}

func Key(q engineapi.HistorySearchQuery) string { b, _ := json.Marshal(q); return string(b) }

func Query(c desktopmodel.HistoryCriteria) engineapi.HistorySearchQuery {
	q := engineapi.HistorySearchQuery{Tags: slices.Clone(c.Tags), TagMatch: "all", Sort: c.Order}
	terms, favorite := textTerms(c.Text)
	q.TextTerms = terms
	favorite = favorite || c.Scope == "pinned" || c.Favorite
	if favorite && !slices.Contains(q.Tags, plugin.TagFavorite) {
		q.Tags = append(q.Tags, plugin.TagFavorite)
	}
	for _, kind := range c.Types {
		switch kind {
		case "text", "richtext", "image":
			q.Types = append(q.Types, engineapi.HistorySearchType(kind))
		case "file":
			q.Types = append(q.Types, "files")
		case "folder":
			q.Types = append(q.Types, "directory", "directory_reference")
		}
	}
	for _, source := range c.Sources {
		q.Sources = append(q.Sources, searchSource(source))
	}
	if c.Extension != "" {
		q.Extensions = []string{c.Extension}
	}
	if c.TimeRange != "" {
		q.CreatedFromMs, q.CreatedBeforeMs = searchDateRange(c.TimeRange)
	}
	return q
}

func searchDateRange(preset string) (from, before int64) {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch preset {
	case "today":
		from = start.UnixMilli()
	case "yesterday":
		from = start.AddDate(0, 0, -1).UnixMilli()
		before = start.UnixMilli()
	case "day_before_yesterday":
		from = start.AddDate(0, 0, -2).UnixMilli()
		before = start.AddDate(0, 0, -1).UnixMilli()
	case "last_week":
		days := (int(start.Weekday()) + 6) % 7
		end := start.AddDate(0, 0, -days)
		from = end.AddDate(0, 0, -7).UnixMilli()
		before = end.UnixMilli()
	case "last_month":
		end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		from = end.AddDate(0, -1, 0).UnixMilli()
		before = end.UnixMilli()
	case "last_7d":
		from = start.AddDate(0, 0, -6).UnixMilli()
	case "last_30d":
		from = start.AddDate(0, 0, -29).UnixMilli()
	case "this_week":
		days := (int(start.Weekday()) + 6) % 7
		from = start.AddDate(0, 0, -days).UnixMilli()
	case "this_month":
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).UnixMilli()
	}
	return from, before
}

func searchSource(value string) engineapi.HistorySearchSource {
	switch value {
	case "local", "apple_handoff", "external", "migration":
		return engineapi.HistorySearchSource{Kind: value}
	default:
		return engineapi.HistorySearchSource{Kind: "device", DeviceID: engineapi.DeviceID(value)}
	}
}
