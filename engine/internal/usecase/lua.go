package usecase

import (
	"context"
	"errors"
	"slices"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/luaplugin"
	"github.com/uniclipboard/unic/plugin"
)

// LuaPluginSpec declares one Lua plugin. The host supplies the source; the
// engine never reads files. The script's returned table must repeat ID,
// Version, APIVersion and Capabilities exactly. Lua cannot be a sync backend.
type LuaPluginSpec struct {
	ID             string
	Version        string
	APIVersion     int
	Capabilities   []string
	ProcessorStage string
	Source         string
	Config         plugin.Config
	Disabled       bool
	Events         []string
	OnError        string // "continue" (default) or "block_sync"
}

// luaInstances turns the specs into plugin instances placed after the Go ones.
func luaInstances(specs []LuaPluginSpec) ([]PluginInstance, *fault.Error) {
	var out []PluginInstance
	for _, s := range specs {
		if slices.Contains(s.Capabilities, plugin.CapSyncBackend) {
			return nil, invalidPlugin(s.ID, "Lua cannot be a sync backend")
		}
		p, err := luaplugin.New(luaplugin.Spec{ID: s.ID, Version: s.Version, APIVersion: s.APIVersion, Capabilities: s.Capabilities, ProcessorStage: s.ProcessorStage, Source: s.Source})
		if err != nil {
			code := fault.InvalidArgument
			if errors.Is(err, luaplugin.ErrResource) {
				code = fault.ResourceExhausted
			}
			return nil, fault.New(code, "Lua plugin "+s.ID+" could not be loaded")
		}
		out = append(out, PluginInstance{Plugin: p, Config: s.Config, Disabled: s.Disabled, Events: s.Events, OnError: s.OnError})
	}
	return out, nil
}

// ReloadLuaPlugin rebuilds a Lua plugin from source (empty: its original
// source) and swaps it in at a callback boundary. If the new script fails to
// load, init or start, the old one keeps running. A plugin that failed a
// callback is unavailable until this succeeds.
func (e *Node) ReloadLuaPlugin(ctx context.Context, id ids.Plugin, source string) error {
	return e.reloadLua(ctx, id, source, nil, nil)
}

// ConfigureLuaPlugin starts a replacement with cfg before committing the host
// settings. A failed commit discards the replacement.
func (e *Node) ConfigureLuaPlugin(ctx context.Context, id ids.Plugin, cfg plugin.Config, commit func() error) error {
	if commit == nil {
		return fault.New(fault.InvalidArgument, "configuration commit is required")
	}
	return e.reloadLua(ctx, id, "", cfg, commit)
}

func (e *Node) reloadLua(ctx context.Context, id ids.Plugin, source string, cfg plugin.Config, commit func() error) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	// Reload matches the first implementation in activation order, not an alias.
	_, order := e.pluginSnapshot()
	i := slices.IndexFunc(order, func(in *activePlugin) bool { return in.Plugin.Spec().ID == string(id) })
	if i < 0 {
		return fault.New(fault.NotFound, "no such plugin")
	}
	r, ok := order[i].Plugin.(interface {
		Reload(context.Context, string, plugin.Config, func() error) error
	})
	if !ok {
		return fault.New(fault.Unsupported, "this plugin is not a Lua plugin")
	}
	var commitErr error
	if commit != nil {
		persist := commit
		commit = func() error {
			commitErr = persist()
			return commitErr
		}
	}
	if err := r.Reload(ctx, source, cfg, commit); err != nil {
		if commitErr != nil {
			return commitErr
		}
		switch {
		case ctx.Err() != nil:
			return fault.Context(ctx.Err())
		case errors.Is(err, luaplugin.ErrResource):
			return fault.New(fault.ResourceExhausted, "the Lua plugin exceeded its limits")
		}
		return fault.New(fault.InvalidArgument, "the Lua plugin could not be reloaded")
	}
	return nil
}
