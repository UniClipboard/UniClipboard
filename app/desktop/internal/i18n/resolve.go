package i18n

import "strings"

// SupportedLanguages lists the desktop UI language codes in display order.
var SupportedLanguages = []string{"zh-CN", "en", "ja", "pt-BR", "ru"}

// ResolveLanguage returns configured if non-empty, or the first supported
// language matching preferred (BCP-47 tags from the OS). When preferred is
// non-empty and no tag matches, it falls back to "en"; when preferred is empty
// (e.g. headless tests without an OS app), it falls back to "zh-CN".
func ResolveLanguage(configured string, preferred []string) string {
	if configured != "" {
		return configured
	}
	if len(preferred) == 0 {
		return "zh-CN"
	}
	for _, tag := range preferred {
		if lang, ok := matchSupportedLanguage(tag); ok {
			return lang
		}
	}
	return "en"
}

func matchSupportedLanguage(tag string) (string, bool) {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
	if norm == "" {
		return "", false
	}
	primary, _, _ := strings.Cut(norm, "-")
	switch primary {
	case "zh":
		return "zh-CN", true
	case "en":
		return "en", true
	case "ja":
		return "ja", true
	case "pt":
		return "pt-BR", true
	case "ru":
		return "ru", true
	default:
		return "", false
	}
}
