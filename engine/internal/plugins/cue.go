package plugins

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/plugin"
)

func (s *Pipeline) PublishCue(historyID api.HistoryID, pc *ProcessedContent) {
	onMatch := s.OnCueMatch
	if onMatch == nil || pc.Item.Origin.Kind == "action" {
		return
	}
	if s.CueEnabled != nil && !s.CueEnabled() {
		return
	}
	var totalBytes int64
	if pc.Content != nil {
		for _, p := range pc.Content.Parts {
			totalBytes += p.Desc.Size
		}
	}
	if totalBytes == 0 && pc.Item.Text != "" {
		totalBytes = int64(len(pc.Item.Text))
	}
	actions := s.MatchCueActions(api.CueMatchInput{
		OriginKind: pc.Item.Origin.Kind,
		ItemType:   pc.Item.Type,
		Tags:       pc.Policy.Tags,
		Text:       pc.Item.Text,
		SizeBytes:  totalBytes,
		Formats:    pc.Item.Formats,
	})
	onMatch(api.CueMatch{
		HistoryID:  historyID,
		OriginKind: pc.Item.Origin.Kind,
		ItemType:   pc.Item.Type,
		Tags:       slices.Clone(pc.Policy.Tags),
		Actions:    actions,
	})
}

func limitCueText(text string) string {
	if len(text) <= plugin.CueRegexScanLimit {
		return text
	}
	cut := plugin.CueRegexScanLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func (a *Action) matchesCue(in api.CueMatchInput, originalImages bool) bool {
	if a.Cue == nil || !slices.Contains(a.Cue.Origins, in.OriginKind) || !slices.Contains(a.Accepts, in.ItemType) {
		return false
	}
	m := a.Cue.Match
	if m == nil {
		return true
	}
	for _, tag := range m.RequiredTags {
		if !slices.Contains(in.Tags, tag) {
			return false
		}
	}
	if (m.MinBytes > 0 && in.SizeBytes < m.MinBytes) || (m.MaxBytes > 0 && in.SizeBytes > m.MaxBytes) {
		return false
	}
	return len(m.MIME) == 0 || matchesCueMIME(in.Formats, m.MIME, originalImages)
}

func matchesCueMIME(formats, patterns []string, originalImages bool) bool {
	for _, pat := range patterns {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		for _, f := range formats {
			if !originalImages && clip.IsOriginalImage(f) {
				continue
			}
			fl := strings.ToLower(strings.TrimSpace(f))
			if fl == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(fl, p)) {
				return true
			}
		}
	}
	return false
}

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (m *Manager[B, P]) MatchCueActions(in api.CueMatchInput) []api.CueAction {
	type match struct {
		cue   api.CueAction
		order int
	}
	var matched []match
	var scanned string
	_, active := m.Snapshot()
	for order, slot := range active {
		for i := range slot.Actions {
			a := &slot.Actions[i]
			if !a.matchesCue(in, slot.OriginalImages) {
				continue
			}
			if a.Pattern != nil {
				if scanned == "" {
					scanned = limitCueText(in.Text)
				}
				if in.Text == "" || !a.Pattern.MatchString(scanned) {
					continue
				}
			}
			matched = append(matched, match{cue: api.CueAction{Key: string(slot.ID) + "/" + a.ID, PluginID: slot.ID, Title: a.Title, Icon: a.Icon, Priority: a.Cue.Priority}, order: order})
		}
	}
	if len(matched) == 0 {
		return nil
	}
	slices.SortFunc(matched, func(a, b match) int {
		return cmp.Or(b.cue.Priority-a.cue.Priority, a.order-b.order, strings.Compare(a.cue.Key, b.cue.Key))
	})
	out := make([]api.CueAction, len(matched))
	for i, m := range matched {
		out[i] = m.cue
	}
	return out
}
