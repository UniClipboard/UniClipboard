// Package builtinopen ships the built-in "builtin.open" (Open) Action plugin.
// It uses the unified host "open" effect to open webpages, allowlisted app deep
// links, emails, safe local files, and reveal files/folders in the OS file manager.
package builtinopen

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
	ID = "builtin.open"

	ActionURL        = "url"
	ActionApp        = "app"
	ActionReveal     = "reveal"
	ActionFile       = "file"
	ActionRevealPath = "reveal_path"
	ActionEmail      = "email"

	ActionKeyURL        = ID + "/" + ActionURL
	ActionKeyApp        = ID + "/" + ActionApp
	ActionKeyReveal     = ID + "/" + ActionReveal
	ActionKeyFile       = ID + "/" + ActionFile
	ActionKeyRevealPath = ID + "/" + ActionRevealPath
	ActionKeyEmail      = ID + "/" + ActionEmail

	scanLimit = 64 << 10
)

var (
	urlCandidatePattern   = regexp.MustCompile(`(?i)https?://[^\s<>"，。；！？、（）【】《》“”‘’]+`)
	appCandidatePattern   = regexp.MustCompile(`(?i)\b(?:vscode|vscode-insiders|cursor|obsidian|notion|figma|linear|slack|discord|tg|zoommtg|raycast|iterm2|warp|zed|weixin)://[^\s<>"，。；！？、（）【】《》“”‘’]+`)
	emailCandidatePattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

// Plugin implements plugin.Actor for the built-in Open plugin.
type Plugin struct{}

// New returns a new built-in Open Action plugin instance.
func New() *Plugin { return &Plugin{} }

func (*Plugin) Spec() plugin.Spec {
	return plugin.Spec{
		ID:           ID,
		Version:      "1.0.0",
		APIVersion:   1,
		Capabilities: []string{plugin.CapAction},
		Actions: []plugin.ActionSpec{
			{
				ID:          ActionURL,
				Title:       "打开网页",
				Icon:        "globe",
				Accepts:     []string{"text"},
				Effect:      plugin.ActionEffectOpen,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:      []string{"remote_device"},
					RequiredTags: []string{plugin.TagLink},
					Priority:     100,
				},
			},
			{
				ID:          ActionApp,
				Title:       "打开应用",
				Icon:        "link",
				Accepts:     []string{"text"},
				Effect:      plugin.ActionEffectOpen,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:      []string{"remote_device"},
					RequiredTags: []string{plugin.TagAppLink},
					Priority:     95,
				},
			},
			{
				ID:          ActionReveal,
				Title:       "在文件夹中显示",
				Icon:        "folder",
				Accepts:     []string{"files", "directory"},
				Effect:      plugin.ActionEffectOpen,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:  []string{"remote_device"},
					Priority: 90,
				},
			},
			{
				ID:          ActionFile,
				Title:       "打开文件",
				Icon:        "file",
				Accepts:     []string{"files"},
				Effect:      plugin.ActionEffectOpen,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:  []string{"remote_device"},
					Priority: 85,
				},
			},
			{
				ID:          ActionRevealPath,
				Title:       "在文件夹中显示",
				Icon:        "folder",
				Accepts:     []string{"text"},
				Effect:      plugin.ActionEffectOpen,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:      []string{"remote_device"},
					RequiredTags: []string{plugin.TagPath},
					Priority:     80,
				},
			},
			{
				ID:          ActionEmail,
				Title:       "发送邮件",
				Icon:        "send",
				Accepts:     []string{"text"},
				Effect:      plugin.ActionEffectOpen,
				Placements:  []string{plugin.ActionPlacementCue, plugin.ActionPlacementHistoryItemMenu},
				PostActions: []string{plugin.ActionPostNone},
				Cue: &plugin.ActionCueSpec{
					Origins:      []string{"remote_device"},
					RequiredTags: []string{plugin.TagEmail},
					Priority:     75,
				},
			},
		},
	}
}

func (*Plugin) Init(_ context.Context, _ plugin.Host, cfg plugin.Config) error {
	if len(cfg) != 0 {
		return errors.New("builtin.open takes no settings")
	}
	return nil
}

func (*Plugin) Start(context.Context) error { return nil }
func (*Plugin) Close(context.Context) error { return nil }

func (*Plugin) Run(_ context.Context, ac plugin.ActionContext) error {
	item := ac.Item()
	switch ac.Action() {
	case ActionURL:
		if item.Type != "text" {
			return plugin.ErrInvalidArgument
		}
		u, ok := ExtractFirstURL(item.Text)
		if !ok {
			return plugin.ErrInvalidArgument
		}
		return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: u})
	case ActionApp:
		if item.Type != "text" {
			return plugin.ErrInvalidArgument
		}
		u, ok := ExtractFirstAppURI(item.Text)
		if !ok {
			return plugin.ErrInvalidArgument
		}
		return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: u})
	case ActionReveal:
		if item.Type != "files" && item.Type != "directory" && item.Type != "directory_reference" {
			return plugin.ErrInvalidArgument
		}
		return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetItemReveal})
	case ActionFile:
		if item.Type != "files" {
			return plugin.ErrInvalidArgument
		}
		return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetItemFile})
	case ActionRevealPath:
		if item.Type != "text" {
			return plugin.ErrInvalidArgument
		}
		p := strings.TrimSpace(item.Text)
		p = strings.Trim(p, `"'`)
		if plugin.ValidateRevealPath(p) != nil {
			return plugin.ErrInvalidArgument
		}
		return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetPathReveal, Value: p})
	case ActionEmail:
		if item.Type != "text" {
			return plugin.ErrInvalidArgument
		}
		addr, ok := ExtractFirstEmail(item.Text)
		if !ok {
			return plugin.ErrInvalidArgument
		}
		return ac.Open(plugin.OpenTarget{Kind: plugin.OpenTargetURI, Value: "mailto:" + addr})
	default:
		return plugin.ErrInvalidArgument
	}
}

func limitText(text string) string {
	if len(text) <= scanLimit {
		return text
	}
	cut := scanLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// ExtractFirstURL scans the first 64 KiB of text and returns the first valid
// http:// or https:// URL after trimming wrapping prose punctuation.
func ExtractFirstURL(text string) (string, bool) {
	return extractFirstURI(text, urlCandidatePattern)
}

// ExtractFirstAppURI scans the first 64 KiB of text and returns the first valid
// allowlisted app deep-link URI.
func ExtractFirstAppURI(text string) (string, bool) {
	return extractFirstURI(text, appCandidatePattern)
}

// ExtractFirstEmail scans the first 64 KiB of text and returns the first email address.
func ExtractFirstEmail(text string) (string, bool) {
	if text == "" {
		return "", false
	}
	m := emailCandidatePattern.FindString(limitText(text))
	if m == "" || plugin.ValidateOpenURI("mailto:"+m) != nil {
		return "", false
	}
	return m, true
}

func extractFirstURI(text string, re *regexp.Regexp) (string, bool) {
	if text == "" {
		return "", false
	}
	matches := re.FindAllString(limitText(text), -1)
	for _, raw := range matches {
		cleaned := trimTrailingURLPunctuation(raw)
		if cleaned == "" {
			continue
		}
		if plugin.ValidateOpenURI(cleaned) == nil {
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
