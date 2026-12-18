//go:build !unic_client

package builtinpreview

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

// VerificationCodeAnnotation identifies the built-in Desktop preview payload.
const VerificationCodeAnnotation = "otp_preview.v1"

// VerificationCodeRange refers to ASCII digits in the original text/plain part.
// Persisting offsets avoids storing a second copy of the verification code.
type VerificationCodeRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type verificationCodeProvider struct{}

func (verificationCodeProvider) AnnotationType() string          { return VerificationCodeAnnotation }
func (verificationCodeProvider) RequiredTags() []string          { return nil }
func (verificationCodeProvider) Enabled(s resolvedSettings) bool { return s.otpPreview }

func (verificationCodeProvider) Enrich(_ context.Context, item plugin.Item, _ plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type != "text" {
		return providerOutput{}, false, nil
	}
	match, ok := FindVerificationCode(item.Text)
	if !ok {
		return providerOutput{}, false, nil
	}
	return previewAnnotation(VerificationCodeAnnotation, match)
}

const verificationLabel = `(?:验证码|認証コード|认证码|校验码|动态码|安全码|\b(?:verification code|security code|passcode|one-time (?:code|password)|otp|2fa code|login code|sign-in code)\b)`

var (
	digitRun          = regexp.MustCompile(`[0-9]+`)
	labelBeforeDigits = regexp.MustCompile(`(?i)` + verificationLabel + `[ \t]*(?:(?:is\b|[为是])[ \t]*)?[:：]?[ \t]*$`)
	labelAfterDigits  = regexp.MustCompile(`(?i)^[ \t]*(?:(?:is|as)[ \t]+(?:(?:your|the)[ \t]+)?|为[ \t]*)?` + verificationLabel)
)

// FindVerificationCode locates an isolated six-digit code or an unambiguous
// 4–8 digit code next to a verification label in a short message.
func FindVerificationCode(text string) (VerificationCodeRange, bool) {
	if len(text) < 4 || len(text) > 1024 || !utf8.ValidString(text) {
		return VerificationCodeRange{}, false
	}
	trimmed := strings.TrimSpace(text)
	var match VerificationCodeRange
	for _, loc := range digitRun.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		code := text[start:end]
		if len(code) < 4 || len(code) > 8 {
			continue
		}
		if len(code) == 6 && code == trimmed {
			return VerificationCodeRange{Start: start, End: end}, true
		}
		before, after := text[:start], text[end:]
		left, _ := utf8.DecodeLastRuneInString(before)
		right, _ := utf8.DecodeRuneInString(after)
		if isNumberTokenRune(left) || isNumberTokenRune(right) ||
			joinsDigitsBefore(before) || joinsDigitsAfter(after) {
			continue
		}
		if !labelBeforeDigits.MatchString(before) && !labelAfterDigits.MatchString(after) {
			continue
		}
		if match.End != 0 {
			if text[match.Start:match.End] != code {
				return VerificationCodeRange{}, false
			}
			continue
		}
		match = VerificationCodeRange{Start: start, End: end}
	}
	return match, match.End != 0
}

func isNumberTokenRune(r rune) bool {
	return unicode.IsDigit(r) || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_'
}

func joinsDigitsBefore(text string) bool {
	return len(text) >= 2 && (text[len(text)-1] == '-' || text[len(text)-1] == '.') &&
		text[len(text)-2] >= '0' && text[len(text)-2] <= '9'
}

func joinsDigitsAfter(text string) bool {
	return len(text) >= 2 && (text[0] == '-' || text[0] == '.') &&
		text[1] >= '0' && text[1] <= '9'
}
