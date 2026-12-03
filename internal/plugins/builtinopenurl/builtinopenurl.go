// Package builtinopenurl ships the built-in "builtin.openurl" Action plugin.
// It extracts the first valid HTTP(S) URL from plain text and returns an
// open_url host intent without creating a new history item.
package builtinopenurl

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

const (
	// ID is the reserved built-in plugin identifier.
	ID = "builtin.openurl"
	// ActionID is the declared action identifier ("builtin.openurl/open").
	ActionID = "open"
	// ActionKey is the fully qualified action key.
	ActionKey = ID + "/" + ActionID

	scanLimit = 64 << 10
)

var urlCandidatePattern = regexp.MustCompile(`(?i)https?://[^\s<>"，。；！？、（）【】《》“”‘’]+`)

// Plugin implements plugin.Actor for opening the first HTTP(S) URL in text.
type Plugin struct{}

// New returns a new built-in openurl Action plugin instance.
func New() *Plugin { return &Plugin{} }

func (*Plugin) Spec() plugin.Spec {
	return plugin.Spec{
		ID:           ID,
		Version:      "1.0.0",
		APIVersion:   1,
		Capabilities: []string{plugin.CapAction},
		Actions: []plugin.ActionSpec{
			{
				ID:          ActionID,
				Title:       "打开链接",
				Icon:        "link",
				Accepts:     []string{"text"},
				Effect:      plugin.ActionEffectOpenURL,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:      []string{"remote_device"},
					RequiredTags: []string{plugin.TagLink},
					Priority:     100,
				},
			},
		},
	}
}

func (*Plugin) Init(_ context.Context, _ plugin.Host, cfg plugin.Config) error {
	if len(cfg) != 0 {
		return errors.New("builtin.openurl takes no settings")
	}
	return nil
}

func (*Plugin) Start(context.Context) error { return nil }
func (*Plugin) Close(context.Context) error { return nil }

func (*Plugin) Run(_ context.Context, ac plugin.ActionContext) error {
	if ac.Action() != ActionID {
		return plugin.ErrInvalidArgument
	}
	item := ac.Item()
	if item.Type != "text" {
		return plugin.ErrInvalidArgument
	}
	u, ok := ExtractFirstURL(item.Text)
	if !ok {
		return plugin.ErrInvalidArgument
	}
	return ac.OpenURL(u)
}

// ExtractFirstURL scans the first 64 KiB of text and returns the first valid
// http:// or https:// URL after trimming wrapping prose punctuation.
func ExtractFirstURL(text string) (string, bool) {
	if text == "" {
		return "", false
	}
	if len(text) > scanLimit {
		cut := scanLimit
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	matches := urlCandidatePattern.FindAllString(text, -1)
	for _, raw := range matches {
		cleaned := trimTrailingURLPunctuation(raw)
		if cleaned == "" {
			continue
		}
		if plugin.ValidateOpenURL(cleaned) == nil {
			return cleaned, true
		}
	}
	return "", false
}

func trimTrailingURLPunctuation(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeLastRuneInString(s)
		switch r {
		case '.', ',', ';', ':', '!', '?', '\'', '"', '”', '’', '。', '，', '；', '！', '？', '、', '》', '】', '）':
			s = s[:len(s)-size]
		case ')':
			if strings.Count(s, ")") > strings.Count(s, "(") {
				s = s[:len(s)-size]
			} else {
				return s
			}
		case ']':
			if strings.Count(s, "]") > strings.Count(s, "[") {
				s = s[:len(s)-size]
			} else {
				return s
			}
		case '}':
			if strings.Count(s, "}") > strings.Count(s, "{") {
				s = s[:len(s)-size]
			} else {
				return s
			}
		default:
			return s
		}
	}
	return s
}
