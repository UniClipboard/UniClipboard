package usecase

import (
	"context"
	"slices"
	"strings"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/plugin"
)

// SupportsLivePluginStart reports whether an external process can be added
// without rebuilding the Engine's processing chain or peer session registry.
func SupportsLivePluginStart(spec plugin.Spec) bool {
	if len(spec.Capabilities) == 0 {
		return false
	}
	if len(spec.Capabilities) == 1 && spec.Capabilities[0] == plugin.CapSyncBackend {
		return spec.ExternalChannels && spec.TransportKind == plugin.TransportObjectStore
	}
	for _, c := range spec.Capabilities {
		if c != plugin.CapAction && c != plugin.CapEnricher {
			return false
		}
	}
	return true
}

func (in PluginInstance) canStartLive() bool {
	return in.Process != nil && in.Plugin == nil && !in.Builtin && !in.Disabled && SupportsLivePluginStart(in.Process.Spec)
}

// Pairing and finalization use the same lock. Release the admission before
// dropping the lock so shutdown cannot overtake a pending publication.
func (e *Node) enterPluginChange(ctx context.Context) (func(), *fault.Error) {
	e.plugins.changes.Lock()
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		e.plugins.changes.Unlock()
		return nil, err
	}
	return func() { release(); e.plugins.changes.Unlock() }, nil
}

// The change lock keeps these slots stable across host commits and process I/O.
func (e *Node) editablePlugins() (activePlugins, *fault.Error) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if !e.lifetime.CanEditPlugins() {
		return nil, fault.New(fault.InvalidState, "the engine is not running")
	}
	return e.plugins.ordered, nil
}

func (e *Node) admitPlugin(in *pluginLaunch) *fault.Error {
	id := string(in.ID)
	if !plugins.ValidID(id) || strings.HasPrefix(id, "builtin.") || !in.spec.ExternalChannels && id != in.spec.ID {
		return invalidPlugin(id, "invalid instance ID")
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	switch {
	case !e.lifetime.CanEditPlugins():
		return fault.New(fault.InvalidState, "the engine is not running")
	case e.plugins.index[in.ID] != nil || e.hasBackendLocked(in.ID):
		return fault.New(fault.Conflict, "the plugin is already active")
	case in.spec.ExternalChannels && len(e.syncBackends) >= e.res.MaxSyncBackends:
		return fault.New(fault.LimitExceeded, "too many sync backends are enabled")
	}
	return nil
}

// StartExternalPlugin adds an inactive external Go Action or external-channel
// backend. The host persists enablement through commit before publication.
func (e *Node) StartExternalPlugin(ctx context.Context, in PluginInstance, policy BackendSyncPolicy, commit func() error) (failure error) {
	release, gerr := e.enterPluginChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if !in.canStartLive() || commit == nil {
		return fault.New(fault.Unsupported, "this plugin cannot be started live")
	}
	next := describePlugin(in)
	if err := e.admitPlugin(&next); err != nil {
		return err
	}

	if err := e.prepareProcess(&next, next.spec.ExternalChannels); err != nil {
		return err
	}
	defer next.releaseDir()
	if err := next.validate(); err != nil {
		return err
	}
	if err := e.startPlugin(ctx, &next, true); err != nil {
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
	if next.backend != nil {
		if err := e.bindBackendInstance(string(next.ID), next.spec.ID, next.Config); err != nil {
			return err
		}
	}

	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if !e.lifetime.CanEditPlugins() {
		return fault.New(fault.InvalidState, "the engine is stopping")
	}
	inUse := e.plugins.activate(&next)
	if inUse.backend != nil {
		e.settings.BackendPolicies[next.ID] = policy
	}
	e.publishMembership(append(slices.Clip(e.plugins.ordered), inUse), inUse)
	return nil
}

func (e *Node) publishMembership(list activePlugins, slot *activePlugin) {
	e.publishPlugins(list)
	if slot.backend == nil {
		e.commitLocked(EventCapabilities)
		return
	}
	e.lifetime.AdvanceSettingsRevision()
	e.commitLocked(EventSettings, EventCapabilities, EventDevices)
}

type externalProcess interface {
	plugin.Plugin
	ReplacementSource() (pluginproc.Spec, pluginproc.Options, plugin.Config)
}

func (in *activePlugin) liveProcess() externalProcess {
	if in == nil {
		return nil
	}
	p, ok := in.Plugin.(externalProcess)
	if !ok || !SupportsLivePluginStart(p.Spec()) {
		return nil
	}
	return p
}

// StopExternalPlugin stops and unregisters a running external Go Action,
// Enricher, or external-channel backend without restarting the Engine.
// The caller's commit persists disabled state before the process is closed.
func (e *Node) StopExternalPlugin(ctx context.Context, id ids.Plugin, commit func() error) error {
	release, gerr := e.enterPluginChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if commit == nil {
		return fault.New(fault.InvalidArgument, "a configuration commit is required")
	}
	current, err := e.editablePlugins()
	if err != nil {
		return err
	}
	old := current.find(id)
	if old == nil {
		return fault.New(fault.NotFound, "the plugin is not active")
	}
	if old.liveProcess() == nil {
		return fault.New(fault.Unsupported, "this plugin cannot be stopped live")
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	if err := commit(); err != nil {
		return err
	}

	old.close(context.WithoutCancel(ctx))
	e.lifetime.Lock()
	if old.backend != nil {
		delete(e.settings.BackendPolicies, id)
	}
	i := slices.Index(current, old)
	e.publishMembership(slices.Delete(slices.Clone(current), i, i+1), old)
	e.lifetime.Unlock()
	if old.dir != nil {
		_ = old.dir.Release()
	}
	return nil
}
