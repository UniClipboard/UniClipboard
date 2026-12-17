package builtinclassify

import (
	"fmt"
	"slices"

	"github.com/uniclipboard/unic/plugin"
)

// SelectableRule describes a named classifier and its initial switch state.
type SelectableRule struct {
	Tag            string
	Example        string
	DefaultEnabled bool
}

var selectableRules = [...]SelectableRule{
	{Tag: plugin.TagEmail, Example: "demo@163.com", DefaultEnabled: true},
	{Tag: plugin.TagJSON, Example: `{"ok":true}`},
	{Tag: plugin.TagTableText, Example: "A,B\n1,2"},
	{Tag: plugin.TagIPv6, Example: "2001:db8::1"},
	{Tag: plugin.TagDate, Example: "2028-02-29"},
}

// SelectableRules returns the available format rules in display order.
func SelectableRules() []SelectableRule {
	return slices.Clone(selectableRules[:])
}

func validateEnabled(enabled []string) error {
	for i, tag := range enabled {
		if !slices.ContainsFunc(selectableRules[:], func(rule SelectableRule) bool {
			return !rule.DefaultEnabled && rule.Tag == tag
		}) {
			return fmt.Errorf("unknown optional classification tag at position %d", i+1)
		}
		if slices.Contains(enabled[:i], tag) {
			return fmt.Errorf("duplicate optional classification tag at position %d", i+1)
		}
	}

	return nil
}
