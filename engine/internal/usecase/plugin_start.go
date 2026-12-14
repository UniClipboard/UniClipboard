package usecase

import (
	"context"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

func (e *Node) enterPluginChange(ctx context.Context) (func(), *fault.Error) {
	e.plugins.Changes.Lock()
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		e.plugins.Changes.Unlock()
		return nil, err
	}
	return func() { release(); e.plugins.Changes.Unlock() }, nil
}

func (e *Node) editablePlugins() (activePlugins, *fault.Error) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if !e.lifetime.CanEditPlugins() {
		return nil, fault.New(fault.InvalidState, "the engine is not running")
	}
	return e.plugins.Ordered, nil
}

func (e *Node) admitPlugin(in *pluginLaunch) *fault.Error {
	id := string(in.ID)
	if !plugins.ValidID(id) || strings.HasPrefix(id, "builtin.") || !in.spec.ExternalChannels && id != in.spec.ID {
		return plugins.InvalidPlugin(id, "invalid instance ID")
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	switch {
	case !e.lifetime.CanEditPlugins():
		return fault.New(fault.InvalidState, "the engine is not running")
	case e.plugins.Index[in.ID] != nil || e.hasBackendLocked(in.ID):
		return fault.New(fault.Conflict, "the plugin is already active")
	case in.spec.ExternalChannels && len(e.deliv.BackendsLocked()) >= e.res.MaxSyncBackends:
		return fault.New(fault.LimitExceeded, "too many sync backends are enabled")
	}
	return nil
}

func (e *Node) StartExternalPlugin(ctx context.Context, in PluginInstance, policy BackendSyncPolicy, commit func() error) (failure error) {
	release, gerr := e.enterPluginChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if !in.CanStartLive() || commit == nil {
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
	inUse := e.activatePlugin(&next)
	if inUse.Backend != nil {
		e.settings.BackendPolicies[next.ID] = policy
	}
	e.publishMembership(append(slices.Clip(e.plugins.Ordered), inUse), inUse)
	return nil
}

func (e *Node) publishMembership(list activePlugins, slot *activePlugin) {
	e.publishPlugins(list)
	if slot.Backend == nil {
		e.commitLocked(EventCapabilities)
		return
	}
	e.lifetime.AdvanceSettingsRevision()
	e.commitLocked(EventSettings, EventCapabilities, EventDevices)
}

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
	old := current.Find(id)
	if old == nil {
		return fault.New(fault.NotFound, "the plugin is not active")
	}
	if old.LiveProcess() == nil {
		return fault.New(fault.Unsupported, "this plugin cannot be stopped live")
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	if err := commit(); err != nil {
		return err
	}

	old.Close(context.WithoutCancel(ctx), prepareCloseBackend)
	e.lifetime.Lock()
	if old.Backend != nil {
		delete(e.settings.BackendPolicies, id)
	}
	i := slices.Index(current, old)
	e.publishMembership(slices.Delete(slices.Clone(current), i, i+1), old)
	e.lifetime.Unlock()
	if old.Dir != nil {
		_ = old.Dir.Release()
	}
	return nil
}
