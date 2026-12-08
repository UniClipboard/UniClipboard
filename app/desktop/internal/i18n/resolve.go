package i18n

import "strings"

// Languages lists the desktop UI languages and their native display names.
var Languages = []struct{ Code, NativeName string }{
	{"zh-CN", "简体中文"},
	{"en", "English"},
	{"ja", "日本語"},
	{"pt-BR", "Português (Brasil)"},
	{"ru", "Русский"},
	{"de", "Deutsch"},
}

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
	for _, language := range Languages {
		code, _, _ := strings.Cut(language.Code, "-")
		if strings.EqualFold(primary, code) {
			return language.Code, true
		}
	}
	return "", false
}
