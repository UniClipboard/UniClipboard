package usecase

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/plugin"
)

// An active slot owns the directory across process replacements. Neither
// launch credentials nor the caller's mutable options belong in this view.
type activePlugin struct {
	plugins.Instance
	id             ids.Plugin
	dir            *lifecycle.Lock
	backend        syncBackend
	originalImages bool
}

type activePlugins []*activePlugin

func (list activePlugins) find(id ids.Plugin) *activePlugin {
	for _, in := range list {
		if in.id == id {
			return in
		}
	}
	return nil
}

// Only the ordered slots own instances. Each publication derives a read-only
// lookup for runtime status and performance probes. Readers can keep the old
// view across a live update without holding the publication lock during RPC.
type pluginRegistry struct {
	changes sync.Mutex
	ordered activePlugins
	index   map[ids.Plugin]plugin.Plugin
	chain   plugins.Chain
}

func (r *pluginRegistry) activate(in *pluginLaunch) *activePlugin {
	_, original := in.Plugin.(*builtinexport.Plugin)
	slot := &activePlugin{
		id: in.ID, backend: in.backend, dir: in.dir, originalImages: original,
		Instance: r.chain.Activate(in.Plugin, in.spec, in.Events, in.OnError == "block_sync", in.actions),
	}
	in.dir = nil
	if b, ok := slot.backend.(*pluginBackend); ok {
		b.preparing.Store(false)
	}
	return slot
}

// Startup and live changes publish the same projections. Peer sessions and
// processing subscriptions are fixed at startup.
func (e *Node) publishPlugins(list activePlugins) {
	var index map[ids.Plugin]plugin.Plugin
	if len(list) > 0 {
		index = make(map[ids.Plugin]plugin.Plugin, len(list))
	}
	backends := slices.Clone(e.opts.extraBackends)
	for _, in := range list {
		index[in.id] = in.Plugin
		if in.backend != nil {
			backends = append(backends, in.backend)
		}
	}
	e.plugins.ordered, e.plugins.index, e.syncBackends = list, index, backends
}

func (e *Node) pluginSnapshot() (map[ids.Plugin]plugin.Plugin, activePlugins) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.plugins.index, e.plugins.ordered
}

func (e *Node) pluginSnapshotStrings() map[string]plugin.Plugin {
	index, _ := e.pluginSnapshot()
	if len(index) == 0 {
		return nil
	}
	out := make(map[string]plugin.Plugin, len(index))
	for id, p := range index {
		out[string(id)] = p
	}
	return out
}

func (e *Node) notifyObservers(kind string, objectIDs ...string) {
	e.plugins.chain.Notify(kind, objectIDs...)
}

func (r *pluginRegistry) close(ctx context.Context) {
	r.chain.Drain()
	for _, in := range slices.Backward(r.ordered) {
		in.close(ctx)
	}
}

// Release private directories only after every user, including storage, has
// stopped. A failed unlock is part of the final Close result.
func (list activePlugins) releaseDirs() (err error) {
	for _, in := range list {
		if in.dir != nil {
			err = errors.Join(err, in.dir.Release())
		}
	}
	return err
}

// Retire a generation before closing its process. The directory belongs to
// the slot and remains locked while the replacement or rollback starts.
func (in *activePlugin) close(ctx context.Context) {
	if b, ok := in.backend.(*pluginBackend); ok {
		b.preparing.Store(true)
	}
	if in.Enricher != nil {
		in.Enricher.Retire()
	}
	_ = in.Plugin.Close(ctx)
}
