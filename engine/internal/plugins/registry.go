package plugins

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/luaplugin"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ExternalProcess is implemented by out-of-process Go plugins that support live replacement.
type ExternalProcess interface {
	plugin.Plugin
	ReplacementSource() (pluginproc.Spec, api.PluginProcessOptions, plugin.Config)
}

// Slot holds one active plugin generation together with its private directory lock.
type Slot[B any] struct {
	Instance
	ID             api.PluginID
	Dir            *lifecycle.Lock
	Backend        B
	OriginalImages bool
}

// LiveProcess returns the ExternalProcess handle when this slot supports live start/stop.
func (s *Slot[B]) LiveProcess() ExternalProcess {
	if s == nil {
		return nil
	}
	p, ok := s.Plugin.(ExternalProcess)
	if !ok || !SupportsLiveStart(p.Spec()) {
		return nil
	}
	return p
}

// Close retires enrichers and closes the underlying plugin process.
func (s *Slot[B]) Close(ctx context.Context, beforeClose func(B)) {
	if beforeClose != nil {
		beforeClose(s.Backend)
	}
	if s.Enricher != nil {
		s.Enricher.Retire()
	}
	_ = s.Plugin.Close(ctx)
}

// Slots is an ordered snapshot of active plugin generations.
type Slots[B any] []*Slot[B]

func (list Slots[B]) Find(id api.PluginID) *Slot[B] {
	for _, in := range list {
		if in.ID == id {
			return in
		}
	}
	return nil
}

// ReleaseDirs releases private directories after storage and processes have stopped.
func (list Slots[B]) ReleaseDirs() (err error) {
	for _, in := range list {
		if in.Dir != nil {
			err = errors.Join(err, in.Dir.Release())
		}
	}
	return err
}

// EnricherPriority returns 1-based ordering indices for active enricher plugins.
func (list Slots[B]) EnricherPriority() map[api.PluginID]int {
	order := make(map[api.PluginID]int)
	for _, in := range list {
		if in.Enricher != nil {
			order[in.ID] = len(order) + 1
		}
	}
	return order
}

// Enrichers returns active enricher handles in configured plugin order.
func (list Slots[B]) Enrichers() []*Enricher {
	out := make([]*Enricher, 0, len(list))
	for _, in := range list {
		if in.Enricher != nil {
			out = append(out, in.Enricher)
		}
	}
	return out
}

// FindEnricher returns the active enricher for id, if any.
func (list Slots[B]) FindEnricher(id api.PluginID) *Enricher {
	if in := list.Find(id); in != nil {
		return in.Enricher
	}
	return nil
}

// Registry owns active plugin generations, observer/processor chain, and change serialization.
type Registry[B any] struct {
	Changes sync.Mutex
	Ordered Slots[B]
	Index   map[api.PluginID]plugin.Plugin
	Chain   Chain
}

// Activate registers one initialized plugin in the chain and returns its slot.
func (r *Registry[B]) Activate(id api.PluginID, p plugin.Plugin, spec plugin.Spec, events []string, blockSync bool, actions []Action, dir *lifecycle.Lock, backend B) *Slot[B] {
	_, original := p.(*builtinexport.Plugin)
	return &Slot[B]{
		ID: id, Backend: backend, Dir: dir, OriginalImages: original,
		Instance: r.Chain.Activate(p, spec, events, blockSync, actions),
	}
}

// Close drains observers and closes plugins in reverse activation order.
func (r *Registry[B]) Close(ctx context.Context, beforeClose func(B)) {
	r.Chain.Drain()
	for _, in := range slices.Backward(r.Ordered) {
		in.Close(ctx, beforeClose)
	}
}

// ReloadLua rebuilds a Lua plugin from source or configuration at a callback boundary.
func ReloadLua[B any](ctx context.Context, order Slots[B], id api.PluginID, source string, cfg plugin.Config, commit func() error) error {
	i := slices.IndexFunc(order, func(in *Slot[B]) bool { return in.Plugin.Spec().ID == string(id) })
	if i < 0 {
		return fault.New(api.CodeNotFound, "no such plugin")
	}
	r, ok := order[i].Plugin.(interface {
		Reload(context.Context, string, plugin.Config, func() error) error
	})
	if !ok {
		return fault.New(api.CodeUnsupported, "this plugin is not a Lua plugin")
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
			return fault.New(api.CodeResourceExhausted, "the Lua plugin exceeded its limits")
		}
		return fault.New(api.CodeInvalidArgument, "the Lua plugin could not be reloaded")
	}
	return nil
}

// Restart restarts an unavailable out-of-process plugin.
func Restart(ctx context.Context, instances map[api.PluginID]plugin.Plugin, id api.PluginID) error {
	p, exists := instances[id]
	if !exists {
		return fault.New(api.CodeNotFound, "no such plugin")
	}
	r, ok := p.(interface{ Restart(context.Context) error })
	if !ok {
		return fault.New(api.CodeUnsupported, "this plugin runs inside the host and cannot be restarted")
	}
	if err := r.Restart(ctx); err != nil {
		if re, ok := errors.AsType[*rpc.Error](err); ok && re.Code == rpc.CodeInvalidState {
			return fault.New(api.CodeInvalidState, "the plugin is not unavailable")
		}
		if ctx.Err() != nil {
			return fault.Context(ctx.Err())
		}
		return fault.New(api.CodeUnavailable, "the plugin did not start")
	}
	return nil
}
