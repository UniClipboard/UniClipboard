package builtinsecurity

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// detectorOptions controls which built-in and user-defined rules are active.
type detectorOptions struct {
	DetectPrivateKeys       bool
	DetectCredentials       bool
	DetectConnectionStrings bool
	DetectTokensAndJWT      bool
	DetectPasswordManagers  bool
	DetectSensitiveFiles    bool
	MaxScanBytes            int
	BlockedApps             []string
	AllowedApps             []string
	CustomPatterns          []string
	CustomKeywords          []string
}

const (
	DefaultMaxScanBytes = 64 << 10
	MinMaxScanBytes     = 1 << 10
	MaxMaxScanBytes     = 1 << 20
	MaxCustomPatterns   = 32
	MaxCustomPatternLen = 512
	MaxCustomKeywords   = 64
	MaxCustomKeywordLen = 128
	MaxAppEntries       = 64
	MaxAppEntryLen      = 256
)

var (
	ErrInvalidOption = errors.New("builtin.security: invalid option")
)

// Detector evaluates clipboard items against compiled security rules. It is
// immutable and safe for concurrent use after construction.
type Detector struct {
	opts           detectorOptions
	allowedApps    map[string]struct{}
	blockedApps    map[string]struct{}
	customPatterns []*regexp.Regexp
	customKeywords []string // lowercased
}

// New validates options and compiles custom regular expressions.
func newDetector(opts detectorOptions) (*Detector, error) {
	if opts.MaxScanBytes == 0 {
		opts.MaxScanBytes = DefaultMaxScanBytes
	}
	if opts.MaxScanBytes < MinMaxScanBytes || opts.MaxScanBytes > MaxMaxScanBytes {
		return nil, ErrInvalidOption
	}
	if len(opts.BlockedApps) > MaxAppEntries || len(opts.AllowedApps) > MaxAppEntries ||
		len(opts.CustomPatterns) > MaxCustomPatterns || len(opts.CustomKeywords) > MaxCustomKeywords {
		return nil, ErrInvalidOption
	}

	allowed, err := normalizeAppSet(opts.AllowedApps)
	if err != nil {
		return nil, err
	}
	blocked, err := normalizeAppSet(opts.BlockedApps)
	if err != nil {
		return nil, err
	}

	patterns := make([]*regexp.Regexp, 0, len(opts.CustomPatterns))
	for _, raw := range opts.CustomPatterns {
		if raw == "" || len(raw) > MaxCustomPatternLen || !utf8.ValidString(raw) || strings.TrimSpace(raw) == "" {
			return nil, ErrInvalidOption
		}
		re, err := regexp.Compile(raw)
		if err != nil {
			return nil, ErrInvalidOption
		}
		patterns = append(patterns, re)
	}

	keywords := make([]string, 0, len(opts.CustomKeywords))
	for _, raw := range opts.CustomKeywords {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len(raw) > MaxCustomKeywordLen || !utf8.ValidString(raw) || strings.ContainsFunc(raw, unicode.IsControl) {
			return nil, ErrInvalidOption
		}
		keywords = append(keywords, strings.ToLower(trimmed))
	}

	return &Detector{
		opts:           opts,
		allowedApps:    allowed,
		blockedApps:    blocked,
		customPatterns: patterns,
		customKeywords: keywords,
	}, nil
}

func normalizeAppSet(entries []string) (map[string]struct{}, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	out := make(map[string]struct{}, len(entries))
	for _, raw := range entries {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len(raw) > MaxAppEntryLen || !utf8.ValidString(raw) || strings.ContainsFunc(raw, unicode.IsControl) {
			return nil, ErrInvalidOption
		}
		out[normalizeAppToken(trimmed)] = struct{}{}
	}
	return out, nil
}

func normalizeAppToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".exe")
	s = strings.TrimSuffix(s, ".app")
	return s
}
