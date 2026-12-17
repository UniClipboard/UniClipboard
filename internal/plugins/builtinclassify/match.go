//go:build !unic_client

package builtinclassify

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/emailaddr"
	"github.com/uniclipboard/unic/plugin"
)

type selectableRule struct {
	SelectableRule
	match func(string, bool) bool
}

var matchers = map[string]func(string, bool) bool{
	plugin.TagEmail:     matchesEmail,
	plugin.TagJSON:      wholeText(matchesJSON),
	plugin.TagTableText: wholeText(matchesTable),
	plugin.TagIPv6:      wholeText(matchesIPv6),
	plugin.TagDate:      wholeText(matchesDate),
}

func selectRules(disabled, enabled []string) []selectableRule {
	var selected []selectableRule
	for _, rule := range selectableRules {
		active := slices.Contains(enabled, rule.Tag)
		if rule.DefaultEnabled {
			active = !slices.Contains(disabled, rule.Tag)
		}
		if active {
			selected = append(selected, selectableRule{rule, matchers[rule.Tag]})
		}
	}
	return selected
}

func (p *Plugin) addSelectedTags(ctx context.Context, c plugin.ProcessContext, text string, complete bool) error {
	for _, rule := range p.selected {
		if err := ctx.Err(); err != nil {
			return err
		}
		if rule.match(text, complete) {
			if err := c.AddTag(rule.Tag); err != nil {
				return err
			}
		}
	}
	return nil
}

func wholeText(match func(string) bool) func(string, bool) bool {
	return func(text string, complete bool) bool { return complete && match(text) }
}

func matchesEmail(text string, complete bool) bool {
	return emailaddr.First(text, complete) != ""
}

func matchesJSON(text string) bool {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "{") && !strings.HasPrefix(text, "[") {
		return false
	}
	return utf8.ValidString(text) && json.Valid([]byte(text))
}

func matchesTable(text string) bool {
	text = strings.TrimPrefix(text, "\uFEFF")
	if !strings.ContainsRune(text, '\n') || strings.ContainsRune(text, 0) {
		return false
	}
	return matchesDelimitedTable(text, '\t') || matchesDelimitedTable(text, ',')
}

func matchesDelimitedTable(text string, delimiter rune) bool {
	if !strings.ContainsRune(text, delimiter) {
		return false
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = delimiter
	reader.ReuseRecord = true
	first, err := reader.Read()
	if err != nil || len(first) < 2 {
		return false
	}
	rows := 1
	for {
		_, err := reader.Read()
		if err == io.EOF {
			return rows >= 2
		}
		if err != nil {
			return false
		}
		rows++
	}
}

func matchesIPv6(text string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(text))
	return err == nil && addr.Is6() && addr.Zone() == ""
}

func matchesDate(text string) bool {
	_, err := time.Parse(time.DateOnly, strings.TrimSpace(text))
	return err == nil
}
