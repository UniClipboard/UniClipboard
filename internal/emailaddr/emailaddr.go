// Package emailaddr recognizes common ASCII email addresses in clipboard text.
package emailaddr

import (
	"regexp"
	"strings"
)

const domainLabel = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`

var (
	candidatePattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+`)
	addressPattern   = regexp.MustCompile(`^[A-Za-z0-9_%+\-]+(?:\.[A-Za-z0-9_%+\-]+)*@(?:` + domainLabel + `\.)+[A-Za-z]{2,63}$`)
)

// First returns the first complete address in text, or an empty string.
// When complete is false, text ends at the caller's scan limit.
func First(text string, complete bool) string {
	if !complete {
		// A token cut at the scan limit can look like a valid address.
		text = strings.TrimRightFunc(text, isCandidateRune)
	}
	for offset := 0; offset < len(text); {
		index := candidatePattern.FindStringIndex(text[offset:])
		if index == nil {
			break
		}
		start, end := offset+index[0], offset+index[1]
		offset = end
		if (start > 0 && text[start-1] == '@') || (end < len(text) && text[end] == '@') {
			continue
		}
		address := strings.TrimSuffix(text[start:end], ".")
		if len(address) <= 254 && strings.IndexByte(address, '@') <= 64 && addressPattern.MatchString(address) {
			return address
		}
	}
	return ""
}

func isCandidateRune(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._%+-@", r)
}
