// Package builtinclassify annotates captured and received content by type.
package builtinclassify

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

const ID = "builtin.classify"
const scanLimit = 64 << 10
const MaxRules = 16
const MaxPatternBytes = 1024

// Rule adds Tag when Pattern matches the text preview.
type Rule struct {
	Pattern string `toml:"pattern" json:"pattern"`
	Tag     string `toml:"tag" json:"tag"`
}

type compiledRule struct {
	pattern *regexp.Regexp
	tag     string
}

// Match path syntax independently of the host OS. Quotes can wrap the entire
// path, as in Windows Explorer's Copy as path output.
const (
	unixPathPart = `[^/"\p{Cc}\p{Zl}\p{Zp}]+`
	unixPath     = `(?:/|\.{1,2}/|~/)(?:` + unixPathPart + `(?:/` + unixPathPart + `)*/?)?`

	windowsPathPart = `[^/\\:"<>|?*\p{Cc}\p{Zl}\p{Zp}]+`
	windowsPathTail = windowsPathPart + `(?:[/\\]` + windowsPathPart + `)*[/\\]?`
	windowsLocal    = `(?:[A-Za-z]:[/\\]|\.{1,2}\\)(?:` + windowsPathTail + `)?`
	windowsUNC      = `(?:\\\\|//)[\p{L}\p{N}_-][\p{L}\p{N}_.-]*[/\\]` + windowsPathTail

	filePath = `(?:` + unixPath + `|` + windowsLocal + `|` + windowsUNC + `)`
)

var defaultRules = [...]Rule{
	{Tag: plugin.TagColor, Pattern: `(?i)^#[0-9a-f]{6}([0-9a-f]{2})?$`},
	{Tag: plugin.TagVersion, Pattern: `^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`},
	{Tag: plugin.TagUUID, Pattern: `(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`},
	{Tag: plugin.TagIPv4, Pattern: `^((25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])\.){3}(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])$`},
	{Tag: plugin.TagPath, Pattern: `^(?:` + filePath + `|"` + filePath + `")$`},
}

// DefaultTags returns the tag IDs of the default full-text regular expressions.
func DefaultTags() []string {
	tags := make([]string, 0, len(defaultRules))
	for _, rule := range defaultRules {
		tags = append(tags, rule.Tag)
	}
	return tags
}

// Validate checks the same tag selections and user expressions as New.
func Validate(rules []Rule, disabledDefaultTags []string, enabledOptionalTags ...string) error {
	_, err := compileSettings(rules, disabledDefaultTags, enabledOptionalTags)
	return err
}

func compileSettings(rules []Rule, disabledDefaultTags, enabledOptionalTags []string) ([]compiledRule, error) {
	if len(rules) > MaxRules {
		return nil, fmt.Errorf("at most %d classification rules are allowed", MaxRules)
	}
	compiled := make([]compiledRule, 0, len(rules))
	defaultTags := DefaultTags()
	for i, tag := range disabledDefaultTags {
		if !slices.Contains(defaultTags, tag) && !slices.ContainsFunc(selectableRules[:], func(rule SelectableRule) bool {
			return rule.DefaultEnabled && rule.Tag == tag
		}) {
			return nil, fmt.Errorf("unknown default classification tag at position %d", i+1)
		}
		if slices.Contains(disabledDefaultTags[:i], tag) {
			return nil, fmt.Errorf("duplicate default classification tag at position %d", i+1)
		}
	}
	if err := validateEnabled(enabledOptionalTags); err != nil {
		return nil, err
	}
	for i, rule := range rules {
		if strings.TrimSpace(rule.Tag) == "" || len(rule.Tag) > 64 || !utf8.ValidString(rule.Tag) {
			return nil, fmt.Errorf("classification rule %d: tag must contain 1 to 64 UTF-8 bytes", i+1)
		}
		if rule.Pattern == "" || len(rule.Pattern) > MaxPatternBytes {
			return nil, fmt.Errorf("classification rule %d: pattern must contain 1 to %d bytes", i+1, MaxPatternBytes)
		}
		pattern, err := regexp.Compile(rule.Pattern)
		if err != nil {
			return nil, fmt.Errorf("classification rule %d: invalid regular expression", i+1)
		}
		compiled = append(compiled, compiledRule{pattern: pattern, tag: rule.Tag})
	}
	return compiled, nil
}
