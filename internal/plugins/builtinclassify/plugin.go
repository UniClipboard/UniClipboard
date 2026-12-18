//go:build !unic_client

package builtinclassify

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/plugin"
)

var linkPattern = regexp.MustCompile(`(?i)https?://[^\s<>"]+`)
var appLinkPattern = regexp.MustCompile(`(?i)\b(?:vscode|vscode-insiders|cursor|obsidian|notion|figma|linear|slack|discord|tg|zoommtg|raycast|iterm2|warp|zed|weixin)://[^\s<>"]+`)

type Plugin struct {
	defaults []compiledRule
	rules    []compiledRule
	selected []selectableRule
}

var compiledDefaults = func() []compiledRule {
	out := make([]compiledRule, 0, len(defaultRules))
	for _, rule := range defaultRules {
		out = append(out, compiledRule{pattern: regexp.MustCompile(rule.Pattern), tag: rule.Tag})
	}
	return out
}()

func New(rules []Rule, disabledDefaultTags []string, enabledOptionalTags ...string) (*Plugin, error) {
	compiled, err := compileSettings(rules, disabledDefaultTags, enabledOptionalTags)
	if err != nil {
		return nil, err
	}
	p := &Plugin{rules: compiled, selected: selectRules(disabledDefaultTags, enabledOptionalTags)}
	for _, rule := range compiledDefaults {
		if !slices.Contains(disabledDefaultTags, rule.tag) {
			p.defaults = append(p.defaults, rule)
		}
	}
	return p, nil
}

func (*Plugin) Spec() plugin.Spec {
	return plugin.Spec{ID: ID, Version: "1.0.0", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}
}
func (*Plugin) Init(_ context.Context, _ plugin.Host, cfg plugin.Config) error {
	if len(cfg) != 0 {
		return errors.New("builtin.classify takes no settings")
	}
	return nil
}
func (*Plugin) Start(context.Context) error { return nil }
func (*Plugin) Close(context.Context) error { return nil }
func (p *Plugin) Process(ctx context.Context, c plugin.ProcessContext) error {
	item := c.Item()
	var tag string
	switch item.Type {
	case "text":
		tag = plugin.TagText
	case "image":
		tag = plugin.TagImage
	case "files":
		tag = plugin.TagFiles
	case "directory", "directory_reference":
		tag = plugin.TagFolder
	default:
		return nil
	}
	if err := c.AddTag(tag); err != nil {
		return err
	}
	if item.Type != "text" {
		return nil
	}
	text := item.Text
	complete := len(text) <= scanLimit
	if !complete {
		text = text[:scanLimit]
	} else if err := addMatchingTags(ctx, c, strings.TrimSpace(text), p.defaults); err != nil {
		return err
	}
	if linkPattern.MatchString(text) {
		if err := c.AddTag(plugin.TagLink); err != nil {
			return err
		}
	}
	if strings.Contains(text, "://") && appLinkPattern.MatchString(text) {
		if err := c.AddTag(plugin.TagAppLink); err != nil {
			return err
		}
	}
	if err := p.addSelectedTags(ctx, c, text, complete); err != nil {
		return err
	}
	return addMatchingTags(ctx, c, text, p.rules)
}

func addMatchingTags(ctx context.Context, c plugin.ProcessContext, text string, rules []compiledRule) error {
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return err
		}
		if rule.pattern.MatchString(text) {
			if err := c.AddTag(rule.tag); err != nil {
				return err
			}
		}
	}
	return nil
}
