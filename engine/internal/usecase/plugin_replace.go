package usecase

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/store"
)

type externalChange struct {
	old  *activePlugin
	next pluginLaunch
}

func (active activePlugins) prepareReplacements(instances []PluginInstance) ([]externalChange, []store.BackendInstance, *fault.Error) {
	changes := make([]externalChange, 0, len(instances))
	seen := make(map[ids.Plugin]bool, len(instances))
	var bindings []store.BackendInstance
	for _, in := range instances {
		if !in.canStartLive() || in.Process.Dir != "" {
			return nil, nil, fault.New(fault.Unsupported, "this plugin cannot be updated live")
		}
		next := describePlugin(in)
		if seen[next.ID] || next.spec.ID != instances[0].Process.Spec.ID {
			return nil, nil, fault.New(fault.InvalidArgument, "replacements must name distinct instances of one implementation")
		}
		seen[next.ID] = true
		old := active.find(next.ID)
		process := old.liveProcess()
		if process == nil || process.Spec().ID != next.spec.ID || process.Spec().ExternalChannels != next.spec.ExternalChannels {
			return nil, nil, fault.New(fault.Conflict, "the running plugin cannot be replaced by this version")
		}
		spec, _, _ := process.ReplacementSource()
		next.openProcess(spec.Dir)
		if err := next.validate(); err != nil {
			return nil, nil, err
		}
		change := externalChange{old: old, next: next}
		if next.spec.ExternalChannels {
			if old.backend == nil {
				return nil, nil, fault.New(fault.Conflict, "the running external backend is missing")
			}
			binding, err := backendInstanceBinding(string(next.ID), next.spec.ID, in.Config)
			if err != nil {
				return nil, nil, err
			}
			bindings = append(bindings, binding)
		}
		changes = append(changes, change)
	}
	return changes, bindings, nil
}

// ReplaceExternalPlugins updates active instances of one implementation as a
// group. Both versions must support live start and have the same capability
// class. The previous executables are restarted if preparation or commit fails.
// The caller's installation transaction owns rollback of its persisted pin.
func (e *Node) ReplaceExternalPlugins(ctx context.Context, instances []PluginInstance, commit func() error) (failure error) {
	release, gateErr := e.enterPluginChange(ctx)
	if gateErr != nil {
		return gateErr
	}
	defer release()
	if len(instances) == 0 || commit == nil {
		return fault.New(fault.InvalidArgument, "plugin replacements and an installation commit are required")
	}
	active, gateErr := e.editablePlugins()
	if gateErr != nil {
		return gateErr
	}
	changes, bindings, err := active.prepareReplacements(instances)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}

	restoreCtx := context.WithoutCancel(ctx)
	for _, change := range changes {
		change.old.close(restoreCtx)
	}
	started := 0
	defer func() {
		if failure == nil {
			return
		}
		for _, c := range slices.Backward(changes[:started]) {
			_ = c.next.Plugin.Close(restoreCtx)
		}
		if !e.restoreExternalPlugins(restoreCtx, changes) {
			failure = fault.New(fault.Unavailable, "plugin update failed and the previous process could not restart")
		}
	}()
	for i := range changes {
		if err := e.startPlugin(ctx, &changes[i].next, true); err != nil {
			return err
		}
		started++
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	for i := range changes {
		if changes[i].next.Plugin.(interface{ RuntimeStatus() string }).RuntimeStatus() != "running" {
			return fault.New(fault.Unavailable, "the replacement plugin stopped during startup")
		}
	}
	if err := commit(); err != nil {
		return err
	}
	if err := e.bindBackendInstances(bindings); err != nil {
		return err
	}
	e.publishExternalReplacements(changes)
	return nil
}

func (e *Node) restoreExternalPlugins(ctx context.Context, changes []externalChange) bool {
	recovered := changes[:0]
	for _, c := range changes {
		spec, opts, cfg := c.old.Plugin.(externalProcess).ReplacementSource()
		backend, _ := c.old.backend.(*pluginBackend)
		c.next = describePlugin(PluginInstance{
			ID: c.next.ID, Plugin: pluginproc.New(spec, opts), Config: cfg, Events: spec.Events,
			ImageFilesAsImages: backend != nil && backend.imageFilesAsImages,
		})
		if err := c.next.prepareCapabilities(); err != nil {
			continue
		}
		if err := e.startPlugin(ctx, &c.next, true); err == nil {
			recovered = append(recovered, c)
		}
	}
	e.publishExternalReplacements(recovered)
	return len(recovered) == len(changes)
}

func (e *Node) publishExternalReplacements(changes []externalChange) {
	if len(changes) == 0 {
		return
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	list := slices.Clone(e.plugins.ordered)
	for i := range changes {
		c := &changes[i]
		c.next.dir = c.old.dir
		list[slices.Index(list, c.old)] = e.plugins.activate(&c.next)
	}
	e.publishPlugins(list)
	e.commitLocked(EventCapabilities, EventDevices)
}
