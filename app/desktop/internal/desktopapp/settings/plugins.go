package settings

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
)

// ForPlugins binds a multi-field form to the plugin settings it displayed.
// Unrelated preference changes do not remount these forms. Reuse the latest
// service revision only if the reviewed plugin settings are unchanged.
func (e edit) ForPlugins(reviewed model.Plugins) model.Edit {
	review := reviewed.Review
	e.matches = func(s *Session) bool { return review == s.review }
	return e
}

func pluginEdit(id string, change func(*config.Instance)) model.Edit {
	return edit{apply: func(c *config.Config) {
		instances := make(map[string]config.Instance, len(c.Plugins.Instances)+1)
		maps.Copy(instances, c.Plugins.Instances)
		instance := instances[id]
		change(&instance)
		instances[id] = instance
		c.Plugins.Instances = instances
	}}
}

func (Editor) PluginEnabled(id string, enabled bool) model.Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Enabled = &enabled })
}

func (Editor) PluginErrorPolicy(id, policy string) model.Edit {
	if policy == "inherit" {
		policy = ""
	}
	return pluginEdit(id, func(in *config.Instance) { in.OnError = policy })
}

// Apply only the selected switch to the latest revision. A second change
// must retain another field that was saved while the controls were mounted.
func (Editor) PluginSyncText(id string, on bool) model.Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync.Text = &on })
}

func (Editor) PluginSyncImages(id string, on bool) model.Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync.Images = &on })
}

func (Editor) PluginSyncFiles(id string, on bool) model.Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync.Files = &on })
}

func (Editor) HasPluginThreshold(id string) bool { return id != string(engineapi.BackendTailcat) }
func (Editor) PluginThreshold(id, draft string) (model.Edit, bool) {
	value, err := strconv.ParseInt(strings.TrimSpace(draft), 10, 64)
	if !(Editor{}).HasPluginThreshold(id) || err != nil || value < 0 || value > 4096 {
		return nil, false
	}
	return pluginEdit(id, func(in *config.Instance) { in.Sync.AutoFileMaxBytes = config.Size(value * (1 << 20)) }), true
}

func (Editor) Security(enabled bool, onError string, options builtinsecurity.Settings) model.Edit {
	return pluginEdit(builtinsecurity.ID, func(in *config.Instance) {
		options.BlockedApps = slices.Clone(options.BlockedApps)
		options.AllowedApps = slices.Clone(options.AllowedApps)
		options.CustomPatterns = slices.Clone(options.CustomPatterns)
		options.CustomKeywords = slices.Clone(options.CustomKeywords)
		in.Enabled, in.OnError, in.Security = &enabled, onError, &options
	})
}

func (Editor) Preview(enabled bool, options builtinpreview.Settings) model.Edit {
	return pluginEdit(builtinpreview.ID, func(in *config.Instance) {
		options.ExcludedDomains = slices.Clone(options.ExcludedDomains)
		in.Enabled, in.Preview = &enabled, &options
	})
}

func (Editor) ClassificationRules(rules []builtinclassify.Rule) model.Edit {
	return pluginEdit(builtinclassify.ID, func(in *config.Instance) { in.Rules = slices.Clone(rules) })
}

func (Editor) ClassificationTag(tag string, enabled, defaultEnabled bool) model.Edit {
	return pluginEdit(builtinclassify.ID, func(in *config.Instance) {
		overrides := &in.EnabledOptionalTags
		if defaultEnabled {
			overrides = &in.DisabledDefaultTags
		}
		tags := slices.DeleteFunc(slices.Clone(*overrides), func(id string) bool { return id == tag })
		if enabled != defaultEnabled {
			tags = append(tags, tag)
		}
		*overrides = tags
	})
}

func ExternalPluginEnabled(id string, on bool) model.Edit {
	return edit{apply: func(c *config.Config) {
		p := &c.Plugins
		p.Lua = slices.DeleteFunc(slices.Clone(p.Lua), func(x string) bool { return x == id })
		p.Order = slices.DeleteFunc(slices.Clone(p.Order), func(x string) bool { return x == id })
		if in, known := p.Instances[id]; known {
			p.Instances = maps.Clone(p.Instances)
			in.Enabled = nil
			if !on {
				in.Enabled = &on
			}
			p.Instances[id] = in
		}
		if on {
			p.Order = append(p.Order, id)
		}
	}}
}

func (Editor) PluginMirror(url string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Plugins.MirrorURL = url }}
}

func (Editor) GlobalPluginErrorPolicy(policy string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Plugins.OnError = policy }}
}

func (Editor) MovePlugin(stage []string, id string, delta int) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Plugins.Order = ReorderPluginStage(c.Plugins.Order, stage, slices.Index(stage, id), delta)
	}}
}

// CreateInstance changes the same configuration document as ordinary edits.
// The service owns validation of the implementation and the new instance ID.
func (Editor) CreateInstance(implementation, id string) model.Edit {
	return edit{instance: &api.PluginInstanceCreate{ImplementationID: implementation, ID: id}}
}

// ReorderPluginStage swaps idx and idx+delta within stageOrder and writes the
// updated stage sequence back into configuredOrder without dropping any other
// enabled external plugins (sync backends, actions, or other stages).
func ReorderPluginStage(configuredOrder, stageOrder []string, idx, delta int) []string {
	target := idx + delta
	if idx < 0 || idx >= len(stageOrder) || target < 0 || target >= len(stageOrder) {
		return slices.Clone(configuredOrder)
	}
	swapped := slices.Clone(stageOrder)
	swapped[idx], swapped[target] = swapped[target], swapped[idx]
	next := make([]string, 0, len(configuredOrder)+len(swapped))
	for _, id := range configuredOrder {
		if !slices.Contains(stageOrder, id) {
			next = append(next, id)
		}
	}
	return append(next, swapped...)
}
