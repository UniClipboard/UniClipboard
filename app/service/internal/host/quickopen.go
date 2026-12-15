package host

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/emailaddr"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/quickopen"
	"github.com/uniclipboard/unic/plugin"
)

// Host-owned Quick Open keys (not plugin Actions).
const (
	HostOpenPrefix        = "host.open/"
	HostOpenKeyURL        = HostOpenPrefix + "url"
	HostOpenKeyApp        = HostOpenPrefix + "app"
	HostOpenKeyReveal     = HostOpenPrefix + "reveal"
	HostOpenKeyFile       = HostOpenPrefix + "file"
	HostOpenKeyRevealPath = HostOpenPrefix + "reveal_path"
	HostOpenKeyEmail      = HostOpenPrefix + "email"

	quickOpenScanLimit = 64 << 10
)

var (
	quickOpenURLPattern = regexp.MustCompile(`(?i)https?://[^\s<>"，。；！？、（）【】《》“”‘’]+`)
	quickOpenAppPattern = regexp.MustCompile(`(?i)\b(?:vscode|vscode-insiders|cursor|obsidian|notion|figma|linear|slack|discord|tg|zoommtg|raycast|iterm2|warp|zed|weixin)://[^\s<>"，。；！？、（）【】《》“”‘’]+`)
)

type cueCandidate struct {
	item     api.CueActionItem
	priority int
	isPlugin bool
}

func matchHostQuickOpen(cfg config.Config, originKind, itemType string, tags []string) []cueCandidate {
	if originKind != "remote_device" {
		return nil
	}
	qo := cfg.Desktop.QuickOpen
	var out []cueCandidate
	add := func(key, title, icon string, priority int) {
		out = append(out, cueCandidate{
			item: api.CueActionItem{
				Key:   key,
				Kind:  api.CueActionKindHostOpen,
				Title: title,
				Icon:  icon,
			},
			priority: priority,
		})
	}
	switch itemType {
	case "text":
		if qo.URLOrDefault() && slices.Contains(tags, plugin.TagLink) {
			add(HostOpenKeyURL, "打开网页", "globe", 100)
		}
		if qo.AppOrDefault() && slices.Contains(tags, plugin.TagAppLink) {
			add(HostOpenKeyApp, "打开应用", "link", 95)
		}
		if qo.RevealPathOrDefault() && slices.Contains(tags, plugin.TagPath) {
			add(HostOpenKeyRevealPath, "在文件夹中显示", "folder", 80)
		}
		if qo.EmailOrDefault() && slices.Contains(tags, plugin.TagEmail) {
			add(HostOpenKeyEmail, "发送邮件", "send", 75)
		}
	case "files":
		if qo.RevealOrDefault() {
			add(HostOpenKeyReveal, "在文件夹中显示", "folder", 90)
		}
		if qo.FileOrDefault() {
			add(HostOpenKeyFile, "打开文件", "file", 85)
		}
	case "directory", "directory_reference":
		if qo.RevealOrDefault() {
			add(HostOpenKeyReveal, "在文件夹中显示", "folder", 90)
		}
	}
	return out
}

func isHostQuickOpenEnabled(cfg config.Config, key string) bool {
	qo := cfg.Desktop.QuickOpen
	switch key {
	case HostOpenKeyURL:
		return qo.URLOrDefault()
	case HostOpenKeyApp:
		return qo.AppOrDefault()
	case HostOpenKeyReveal:
		return qo.RevealOrDefault()
	case HostOpenKeyFile:
		return qo.FileOrDefault()
	case HostOpenKeyRevealPath:
		return qo.RevealPathOrDefault()
	case HostOpenKeyEmail:
		return qo.EmailOrDefault()
	default:
		return false
	}
}

func (n *Node) executeHostQuickOpen(ctx context.Context, historyID, key string) (api.ActionOutput, error) {
	if !isHostQuickOpenEnabled(n.cfg.Current(), key) {
		return api.ActionOutput{}, &api.Error{Status: 400, Reason: "unsupported", Message: "host quick open action is disabled"}
	}
	hid := engineapi.HistoryID(historyID)
	switch key {
	case HostOpenKeyURL, HostOpenKeyApp, HostOpenKeyRevealPath, HostOpenKeyEmail:
		text, err := n.readHistoryPlainText(ctx, historyID)
		if err != nil {
			return api.ActionOutput{}, err
		}
		switch key {
		case HostOpenKeyURL:
			u, ok := extractFirstURL(text)
			if !ok {
				return api.ActionOutput{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "no valid URL in history item"}
			}
			return api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: quickopen.TargetURI, Value: u}}, nil
		case HostOpenKeyApp:
			u, ok := extractFirstAppURI(text)
			if !ok {
				return api.ActionOutput{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "no valid app URI in history item"}
			}
			return api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: quickopen.TargetURI, Value: u}}, nil
		case HostOpenKeyRevealPath:
			p := strings.Trim(strings.TrimSpace(limitQuickOpenText(text)), `"'`)
			if quickopen.ValidateRevealPath(p) != nil {
				return api.ActionOutput{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "path does not exist or is invalid"}
			}
			return api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: quickopen.TargetReveal, Value: filepath.Clean(p)}}, nil
		case HostOpenKeyEmail:
			addr, ok := extractFirstEmail(text)
			if !ok {
				return api.ActionOutput{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "no valid email address in history item"}
			}
			return api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: quickopen.TargetURI, Value: "mailto:" + addr}}, nil
		}
	case HostOpenKeyReveal:
		p, err := n.resolveQuickOpenPath(ctx, hid)
		if err != nil {
			return api.ActionOutput{}, apiErr(err, false)
		}
		if quickopen.ValidateRevealPath(p) != nil {
			return api.ActionOutput{}, &api.Error{Status: 400, Reason: "unavailable", Message: "source file or directory is not available on disk"}
		}
		return api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: quickopen.TargetReveal, Value: filepath.Clean(p)}}, nil
	case HostOpenKeyFile:
		p, err := n.resolveQuickOpenPath(ctx, hid)
		if err != nil {
			return api.ActionOutput{}, apiErr(err, false)
		}
		if quickopen.ValidateFilePath(p) != nil {
			return api.ActionOutput{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "source file cannot be opened directly"}
		}
		return api.ActionOutput{HostOpen: &api.HostOpenEffect{Target: quickopen.TargetFile, Value: filepath.Clean(p)}}, nil
	}
	return api.ActionOutput{}, &api.Error{Status: 404, Reason: "not_found", Message: "unknown host quick open action"}
}

func (n *Node) resolveQuickOpenPath(ctx context.Context, id engineapi.HistoryID) (string, error) {
	path, err := n.e.ResolveHistoryOpenPath(ctx, id)
	var unavailable *engine.Error
	if !errors.As(err, &unavailable) || unavailable.Code != engineapi.CodeUnavailable {
		return path, err
	}

	// The engine leaves opaque received-file references for the host to decode.
	h, err := n.e.RetainHistoryContent(ctx, id)
	if err != nil {
		return "", err
	}
	defer func() { _ = n.e.ReleaseContent(context.Background(), h.LeaseID) }()
	for _, part := range h.Content.Parts {
		if part.Kind != engineapi.PartFile || !part.Referenced {
			continue
		}
		ref, err := n.e.FileReference(ctx, h.LeaseID, part.ID)
		if err != nil {
			return "", err
		}
		return desktopFilePath(ref)
	}
	return "", unavailable
}

func (n *Node) readHistoryPlainText(ctx context.Context, historyID string) (string, error) {
	item, err := n.e.GetItem(ctx, engineapi.HistoryID(historyID))
	if err != nil {
		return "", apiErr(err, false)
	}
	if string(item.Kind) != "text" {
		return "", &api.Error{Status: 400, Reason: "unsupported", Message: "history item is not text"}
	}
	content, err := n.HistoryContent(ctx, historyID, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = content.Close() }()
	// One extra byte distinguishes a full-length value from a truncated prefix.
	buf, err := io.ReadAll(io.LimitReader(content, quickOpenScanLimit+1))
	if err != nil {
		return "", &api.Error{Status: 500, Reason: "internal", Message: "failed to read history text"}
	}
	return string(buf), nil
}

func limitQuickOpenText(text string) string {
	if len(text) <= quickOpenScanLimit {
		return text
	}
	cut := quickOpenScanLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func extractFirstURL(text string) (string, bool) {
	return extractFirstURI(text, quickOpenURLPattern)
}

func extractFirstAppURI(text string) (string, bool) {
	return extractFirstURI(text, quickOpenAppPattern)
}

func extractFirstEmail(text string) (string, bool) {
	m := emailaddr.First(text[:min(len(text), quickOpenScanLimit)], len(text) <= quickOpenScanLimit)
	if m == "" || quickopen.ValidateURI("mailto:"+m) != nil {
		return "", false
	}
	return m, true
}

func extractFirstURI(text string, re *regexp.Regexp) (string, bool) {
	if text == "" {
		return "", false
	}
	matches := re.FindAllString(limitQuickOpenText(text), -1)
	for _, raw := range matches {
		cleaned := trimTrailingURLPunctuation(raw)
		if cleaned == "" {
			continue
		}
		if quickopen.ValidateURI(cleaned) == nil {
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
