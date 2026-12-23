package settings

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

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
func (e Edit) ForPlugins(reviewed config.Plugins) Edit {
	e.matches = func(saved *config.State) bool { return reflect.DeepEqual(saved.Config.Plugins, reviewed) }
	return e
}

func pluginEdit(id string, change func(*config.Instance)) Edit {
	return Edit{apply: func(c *config.Config) {
		instances := make(map[string]config.Instance, len(c.Plugins.Instances)+1)
		maps.Copy(instances, c.Plugins.Instances)
		instance := instances[id]
		change(&instance)
		instances[id] = instance
		c.Plugins.Instances = instances
	}}
}

func PluginEnabled(id string, enabled bool) Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Enabled = &enabled })
}

func PluginErrorPolicy(id, policy string) Edit {
	if policy == "inherit" {
		policy = ""
	}
	return pluginEdit(id, func(in *config.Instance) { in.OnError = policy })
}

func PluginsNeedRestart(keys []string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return k == "plugins" || strings.HasPrefix(k, "plugins.") })
}

// Apply only the selected switch to the latest revision. A second change
// must retain another field that was saved while the controls were mounted.
func PluginSyncText(id string, on bool) Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync.Text = &on })
}
func PluginSyncImages(id string, on bool) Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync.Images = &on })
}
func PluginSyncFiles(id string, on bool) Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync.Files = &on })
}

func HasPluginThreshold(id string) bool { return id != string(engineapi.BackendTailcat) }
func PluginThreshold(id, draft string) (Edit, bool) {
	value, err := strconv.ParseInt(strings.TrimSpace(draft), 10, 64)
	if !HasPluginThreshold(id) || err != nil || value < 0 || value > 4096 {
		return Edit{}, false
	}
	return pluginEdit(id, func(in *config.Instance) { in.Sync.AutoFileMaxBytes = config.Size(value * (1 << 20)) }), true
}

func Security(enabled bool, onError string, options builtinsecurity.Settings) Edit {
	return pluginEdit(builtinsecurity.ID, func(in *config.Instance) {
		options.BlockedApps = slices.Clone(options.BlockedApps)
		options.AllowedApps = slices.Clone(options.AllowedApps)
		options.CustomPatterns = slices.Clone(options.CustomPatterns)
		options.CustomKeywords = slices.Clone(options.CustomKeywords)
		in.Enabled, in.OnError, in.Security = &enabled, onError, &options
	})
}

func Preview(enabled bool, options builtinpreview.Settings) Edit {
	return pluginEdit(builtinpreview.ID, func(in *config.Instance) {
		options.ExcludedDomains = slices.Clone(options.ExcludedDomains)
		in.Enabled, in.Preview = &enabled, &options
	})
}

func ClassificationRules(rules []builtinclassify.Rule) Edit {
	return pluginEdit(builtinclassify.ID, func(in *config.Instance) { in.Rules = slices.Clone(rules) })
}

func ClassificationTag(tag string, enabled, defaultEnabled bool) Edit {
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

func ExternalPluginEnabled(id string, on bool) Edit {
	return Edit{apply: func(c *config.Config) {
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

func PluginMirror(url string) Edit {
	return Edit{apply: func(c *config.Config) { c.Plugins.MirrorURL = url }}
}

func GlobalPluginErrorPolicy(policy string) Edit {
	return Edit{apply: func(c *config.Config) { c.Plugins.OnError = policy }}
}

func MovePlugin(stage []string, id string, delta int) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Plugins.Order = ReorderPluginStage(c.Plugins.Order, stage, slices.Index(stage, id), delta)
	}}
}

// CreateInstance changes the same configuration document as ordinary edits.
// The service owns validation of the implementation and the new instance ID.
func CreateInstance(implementation, id string) Edit {
	return Edit{instance: &api.PluginInstanceCreate{ImplementationID: implementation, ID: id}}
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
