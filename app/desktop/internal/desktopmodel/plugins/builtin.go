package plugins

import (
	"slices"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func TagEnabled(instance *model.Instance, tag string, byDefault bool) bool {
	overrides := instance.EnabledOptionalTags
	if byDefault {
		overrides = instance.DisabledDefaultTags
	}
	return slices.Contains(overrides, tag) != byDefault
}

func CanAddRule(instance *model.Instance) bool {
	return len(instance.Rules) < builtinclassify.MaxRules
}

// A nil draft removes a saved rule. Validate new and edited expressions
// against the same tag selection that the service will compile.
func EditRule(instance *model.Instance, index int, draft *builtinclassify.Rule) ([]builtinclassify.Rule, bool) {
	if index < 0 || index > len(instance.Rules) {
		return nil, false
	}
	rules := slices.Clone(instance.Rules)
	if draft == nil {
		if index == len(rules) {
			return nil, false
		}
		return slices.Delete(rules, index, index+1), true
	}
	rule := *draft
	rule.Tag = strings.TrimSpace(rule.Tag)
	if index == len(rules) {
		rules = append(rules, rule)
	} else {
		rules[index] = rule
	}
	return rules, builtinclassify.Validate(rules, instance.DisabledDefaultTags, instance.EnabledOptionalTags...) == nil
}

type PreviewOption struct {
	On, Available bool
	Edit          func(bool) model.Edit
}

type Preview struct {
	Links, Favicons, Thumbnails      PreviewOption
	OTP, Color, JSON, QR             PreviewOption
	Video, Archive, CSV, Spreadsheet PreviewOption
	Domains                          string
	options                          builtinpreview.Settings
	reviewed                         model.Plugins
	editor                           model.PluginEditor
}

// The view borrows effective values. Each edit starts from the reviewed
// snapshot and leaves all other optional fields, including nil, unchanged.
func PreviewSettings(cfg model.Fields, editor model.PluginEditor) Preview {
	var s builtinpreview.Settings
	if current := cfg.Plugins.Instances[builtinpreview.ID].Preview; current != nil {
		s = *current
	}
	enabled := cfg.PluginEnabled(builtinpreview.ID)
	reviewed := cfg.Plugins
	link := s.LinkPreviewEnabled()
	option := func(on, available bool, set func(*builtinpreview.Settings, bool)) PreviewOption {
		return PreviewOption{On: on, Available: enabled && available, Edit: func(value bool) model.Edit {
			next := s
			set(&next, value)
			return editor.Preview(enabled, next).ForPlugins(reviewed)
		}}
	}
	return Preview{
		reviewed: reviewed, editor: editor, options: s, Domains: strings.Join(s.ExcludedDomains, ", "),
		Links:       option(link, true, func(s *builtinpreview.Settings, v bool) { s.LinkPreview = &v }),
		Favicons:    option(s.FetchFaviconEnabled(), link, func(s *builtinpreview.Settings, v bool) { s.FetchFavicon = &v }),
		Thumbnails:  option(s.FetchThumbnailEnabled(), link, func(s *builtinpreview.Settings, v bool) { s.FetchThumbnail = &v }),
		OTP:         option(s.OTPPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.OTPPreview = &v }),
		Color:       option(s.ColorPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.ColorPreview = &v }),
		JSON:        option(s.JSONPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.JSONPreview = &v }),
		QR:          option(s.QRPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.QRPreview = &v }),
		Video:       option(s.VideoPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.VideoPreview = &v }),
		Archive:     option(s.ArchivePreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.ArchivePreview = &v }),
		CSV:         option(s.CSVPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.CSVPreview = &v }),
		Spreadsheet: option(s.SpreadsheetPreviewEnabled(), true, func(s *builtinpreview.Settings, v bool) { s.SpreadsheetPreview = &v }),
	}
}

func (p Preview) EditDomains(draft string) (model.Edit, bool) {
	next := p.options
	next.ExcludedDomains = ExcludedDomains(draft)
	if !p.Links.Available || !p.Links.On || next.Validate() != nil {
		return nil, false
	}
	return p.editor.Preview(true, next).ForPlugins(p.reviewed), true
}

func ExcludedDomains(raw string) []string {
	normalized := strings.ReplaceAll(raw, "，", ",")
	parts := strings.Split(normalized, ",")
	var out []string
	for _, p := range parts {
		d := strings.TrimSpace(p)
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}
