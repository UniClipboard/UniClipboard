package settings

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"

	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/plugin/settings"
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

func PluginSync(id string, sync config.BackendSync) Edit {
	return pluginEdit(id, func(in *config.Instance) { in.Sync = sync })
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

// Instance settings have an independent service revision. Their write-only
// fields must never enter a config snapshot, a backup or the response state.
type PluginForm struct {
	revision string
	secrets  map[string]bool
	restart  bool
	version  uint64
}

func (f *PluginForm) Observe(saved api.PluginSettings) {
	f.revision, f.secrets, f.restart = saved.Revision, saved.Secrets, saved.Restart
	f.version++
}

func (f *PluginForm) Modified()                  { f.version++ }
func (f *PluginForm) RestartRequired() bool      { return f.restart }
func (f *PluginForm) HasSecret(path string) bool { return f.secrets[path] }

func (f *PluginForm) Edit(values map[string]any) (*api.PluginSettingsEdit, error) {
	raw, err := json.Marshal(values)
	if err != nil || len(raw) > settings.MaxConfigBytes {
		return nil, errors.New("invalid plugin settings")
	}
	return &api.PluginSettingsEdit{Revision: f.revision, Values: raw}, nil
}

// A reply belongs only to the form and draft from which it was requested.
type PluginRequest struct {
	id      string
	edit    *api.PluginSettingsEdit
	version uint64
}

func (f *PluginForm) Request(id string, edit *api.PluginSettingsEdit) PluginRequest {
	f.version++
	return PluginRequest{id: id, edit: edit, version: f.version}
}

func (f *PluginForm) Current(request PluginRequest) bool { return f.version == request.version }

func (r PluginRequest) Run(ctx context.Context, client *api.Client) (api.PluginSettings, error) {
	if r.edit == nil {
		return client.PluginSettings(ctx, r.id)
	}
	return client.SavePluginSettings(ctx, r.id, *r.edit)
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
