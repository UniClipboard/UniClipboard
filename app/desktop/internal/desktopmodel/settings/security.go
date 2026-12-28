package settings

import (
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
)

func SecurityExpiry(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	return n, err == nil && n >= builtinsecurity.MinExpireSeconds && n <= builtinsecurity.MaxExpireSeconds
}

func SecurityScanLimit(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	return n, err == nil && n >= builtinsecurity.MinMaxScanBytes && n <= builtinsecurity.MaxMaxScanBytes
}

func SecurityTag(candidate builtinsecurity.Settings, raw string) (string, bool) {
	candidate.Tag = strings.TrimSpace(raw)
	return candidate.Tag, candidate.Tag != "" && candidate.Validate() == nil
}

// SecurityRules validates all four lists together without modifying the drafts.
func SecurityRules(candidate builtinsecurity.Settings) (builtinsecurity.Settings, error) {
	clean := func(in []string) []string {
		var out []string
		for _, value := range in {
			if text := strings.TrimSpace(value); text != "" {
				out = append(out, text)
			}
		}
		return out
	}
	candidate.BlockedApps = clean(candidate.BlockedApps)
	candidate.AllowedApps = clean(candidate.AllowedApps)
	candidate.CustomPatterns = clean(candidate.CustomPatterns)
	candidate.CustomKeywords = clean(candidate.CustomKeywords)
	return candidate, candidate.Validate()
}
