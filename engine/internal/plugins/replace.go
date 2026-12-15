package plugins

import (
	"context"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/store"
)

func (m *Manager[B, P]) admitExternal(in *Launch[B]) *fault.Error {
	id := string(in.ID)
	if !ValidID(id) || strings.HasPrefix(id, "builtin.") || !in.spec.ExternalChannels && id != in.spec.ID {
		return InvalidPlugin(id, "invalid instance ID")
	}
	m.rt.Lock()
	defer m.rt.Unlock()
	switch {
	case !m.rt.CanEditPlugins():
		return fault.New(api.CodeInvalidState, "the engine is not running")
	case m.reg.Index[in.ID] != nil || m.host.HasBackendLocked(in.ID):
		return fault.New(api.CodeConflict, "the plugin is already active")
	case in.spec.ExternalChannels && m.host.BackendCountLocked() >= m.maxBack:
		return fault.New(api.CodeLimitExceeded, "too many sync backends are enabled")
	}
	return nil
}

// StartExternalPlugin adds an inactive external Go plugin live without restarting Engine.
func (m *Manager[B, P]) StartExternalPlugin(ctx context.Context, in api.PluginInstance, policy P, commit func() error) (failure error) {
	release, gerr := m.enterChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if !canStartLive(in) || commit == nil {
		return fault.New(api.CodeUnsupported, "this plugin cannot be started live")
	}
	next := Describe[B](in)
	if err := m.admitExternal(&next); err != nil {
		return err
	}
	if err := m.prepareProcess(&next, next.spec.ExternalChannels); err != nil {
		return err
	}
	defer next.releaseDir()
	if err := next.validate(); err != nil {
		return err
	}
	if err := m.startPlugin(ctx, &next, true); err != nil {
		return err
	}
	defer func() {
		if failure != nil {
			_ = next.Plugin.Close(context.WithoutCancel(ctx))
		}
	}()
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	if err := commit(); err != nil {
		return err
	}
	if next.hasBack {
		if err := m.bindBackendInstance(string(next.ID), next.spec.ID, next.Config); err != nil {
			return err
		}
	}

	m.rt.Lock()
	defer m.rt.Unlock()
	if !m.rt.CanEditPlugins() {
		return fault.New(api.CodeInvalidState, "the engine is stopping")
	}
	inUse := m.activate(&next)
	hasBackend := !m.host.IsZero(inUse.Backend)
	if hasBackend {
		m.host.SetBackendPolicyLocked(next.ID, policy)
	}
	m.publishLocked(append(slices.Clip(m.reg.Ordered), inUse))
	m.host.OnMembershipChangedLocked(hasBackend)
	return nil
}

// StopExternalPlugin stops and unregisters a live external Go plugin.
func (m *Manager[B, P]) StopExternalPlugin(ctx context.Context, id api.PluginID, commit func() error) error {
	release, gerr := m.enterChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if commit == nil {
		return fault.New(api.CodeInvalidArgument, "a configuration commit is required")
	}
	current, err := m.editablePlugins()
	if err != nil {
		return err
	}
	old := current.Find(id)
	if old == nil {
		return fault.New(api.CodeNotFound, "the plugin is not active")
	}
	if old.LiveProcess() == nil {
		return fault.New(api.CodeUnsupported, "this plugin cannot be stopped live")
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	if err := commit(); err != nil {
		return err
	}

	old.Close(context.WithoutCancel(ctx), m.host.PrepareClose)
	hasBackend := !m.host.IsZero(old.Backend)
	m.rt.Lock()
	if hasBackend {
		m.host.DeleteBackendPolicyLocked(id)
	}
	i := slices.Index(current, old)
	m.publishLocked(slices.Delete(slices.Clone(current), i, i+1))
	m.host.OnMembershipChangedLocked(hasBackend)
	m.rt.Unlock()
	if old.Dir != nil {
		_ = old.Dir.Release()
	}
	return nil
}

type externalChange[B any] struct {
	old  *Slot[B]
	next Launch[B]
}

func (m *Manager[B, P]) prepareOneReplacement(active Slots[B], in api.PluginInstance, implID string, seen map[api.PluginID]bool) (externalChange[B], *store.BackendInstance, *fault.Error) {
	if !canStartLive(in) || in.Process.Dir != "" {
		return externalChange[B]{}, nil, fault.New(api.CodeUnsupported, "this plugin cannot be updated live")
	}
	next := Describe[B](in)
	if seen[next.ID] || next.spec.ID != implID {
		return externalChange[B]{}, nil, fault.New(api.CodeInvalidArgument, "replacements must name distinct instances of one implementation")
	}
	seen[next.ID] = true
	old := active.Find(next.ID)
	process := old.LiveProcess()
	if process == nil || process.Spec().ID != next.spec.ID || process.Spec().ExternalChannels != next.spec.ExternalChannels {
		return externalChange[B]{}, nil, fault.New(api.CodeConflict, "the running plugin cannot be replaced by this version")
	}
	spec, _, _ := process.ReplacementSource()
	next.openProcess(spec.Dir)
	if err := next.validate(); err != nil {
		return externalChange[B]{}, nil, err
	}
	change := externalChange[B]{old: old, next: next}
	if !next.spec.ExternalChannels {
		return change, nil, nil
	}
	if m.host.IsZero(old.Backend) {
		return externalChange[B]{}, nil, fault.New(api.CodeConflict, "the running external backend is missing")
	}
	binding, err := BackendInstanceBinding(string(next.ID), next.spec.ID, in.Config)
	if err != nil {
		return externalChange[B]{}, nil, err
	}
	return change, &binding, nil
}

func (m *Manager[B, P]) prepareExternalReplacements(active Slots[B], instances []api.PluginInstance) ([]externalChange[B], []store.BackendInstance, *fault.Error) {
	changes := make([]externalChange[B], 0, len(instances))
	seen := make(map[api.PluginID]bool, len(instances))
	var bindings []store.BackendInstance
	implID := ""
	if instances[0].Process != nil {
		implID = instances[0].Process.Spec.ID
	}
	for _, in := range instances {
		change, binding, err := m.prepareOneReplacement(active, in, implID, seen)
		if err != nil {
			return nil, nil, err
		}
		if binding != nil {
			bindings = append(bindings, *binding)
		}
		changes = append(changes, change)
	}
	return changes, bindings, nil
}

func (m *Manager[B, P]) rollbackExternalReplacements(ctx context.Context, changes []externalChange[B], started int) error {
	for _, c := range slices.Backward(changes[:started]) {
		_ = c.next.Plugin.Close(ctx)
	}
	if !m.restoreExternalPlugins(ctx, changes) {
		return fault.New(api.CodeUnavailable, "plugin update failed and the previous process could not restart")
	}
	return nil
}

func verifyReplacementsRunning[B any](changes []externalChange[B]) *fault.Error {
	for i := range changes {
		if changes[i].next.Plugin.(interface{ RuntimeStatus() string }).RuntimeStatus() != "running" {
			return fault.New(api.CodeUnavailable, "the replacement plugin stopped during startup")
		}
	}
	return nil
}

// ReplaceExternalPlugins replaces active instances of one external implementation atomically.
func (m *Manager[B, P]) ReplaceExternalPlugins(ctx context.Context, instances []api.PluginInstance, commit func() error) (failure error) {
	release, gateErr := m.enterChange(ctx)
	if gateErr != nil {
		return gateErr
	}
	defer release()
	if len(instances) == 0 || commit == nil {
		return fault.New(api.CodeInvalidArgument, "plugin replacements and an installation commit are required")
	}
	active, gateErr := m.editablePlugins()
	if gateErr != nil {
		return gateErr
	}
	changes, bindings, err := m.prepareExternalReplacements(active, instances)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}

	restoreCtx := context.WithoutCancel(ctx)
	for _, change := range changes {
		change.old.Close(restoreCtx, m.host.PrepareClose)
	}
	started := 0
	defer func() {
		if failure != nil {
			if rbErr := m.rollbackExternalReplacements(restoreCtx, changes, started); rbErr != nil {
				failure = rbErr
			}
		}
	}()
	for i := range changes {
		if err := m.startPlugin(ctx, &changes[i].next, true); err != nil {
			return err
		}
		started++
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	if err := verifyReplacementsRunning(changes); err != nil {
		return err
	}
	if err := commit(); err != nil {
		return err
	}
	if err := m.bindBackendInstances(bindings); err != nil {
		return err
	}
	m.publishExternalReplacements(changes)
	return nil
}

func (m *Manager[B, P]) restoreExternalPlugins(ctx context.Context, changes []externalChange[B]) bool {
	recovered := changes[:0]
	for _, c := range changes {
		spec, opts, cfg := c.old.Plugin.(ExternalProcess).ReplacementSource()
		imgAsImg := m.host.ImageFilesAsImages(c.old.Backend)
		c.next = Describe[B](api.PluginInstance{
			ID: c.next.ID, Plugin: pluginproc.New(spec, opts), Config: cfg, Events: spec.Events,
			ImageFilesAsImages: imgAsImg,
		})
		if err := c.next.prepareCapabilities(); err != nil {
			continue
		}
		if err := m.startPlugin(ctx, &c.next, true); err == nil {
			recovered = append(recovered, c)
		}
	}
	m.publishExternalReplacements(recovered)
	return len(recovered) == len(changes)
}

func (m *Manager[B, P]) publishExternalReplacements(changes []externalChange[B]) {
	if len(changes) == 0 {
		return
	}
	m.rt.Lock()
	defer m.rt.Unlock()
	list := slices.Clone(m.reg.Ordered)
	for i := range changes {
		c := &changes[i]
		c.next.dir = c.old.Dir
		list[slices.Index(list, c.old)] = m.activate(&c.next)
	}
	m.publishLocked(list)
	m.host.OnReplacementPublishedLocked()
}
