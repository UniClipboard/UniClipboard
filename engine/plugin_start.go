package engine

import (
	"context"
	"errors"
	"slices"
	"strings"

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

// StartExternalPlugin adds an inactive external Go Action or external-channel
// backend. The host persists enablement through commit before publication.
func (e *Engine) StartExternalPlugin(ctx context.Context, in PluginInstance, policy BackendSyncPolicy, commit func() error) error {
	e.pluginStartMu.Lock()
	defer e.pluginStartMu.Unlock()
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()

	if in.Process == nil || in.Plugin != nil || in.Builtin || in.Disabled || !SupportsLivePluginStart(in.Process.Spec) || commit == nil {
		return newErr(CodeUnsupported, "this plugin cannot be started live")
	}
	pp := in.Process
	spec := pp.Spec
	id := PluginID(in.instanceID())
	backend := spec.ExternalChannels
	if len(id) > 128 || !pluginIDRe.MatchString(string(id)) || strings.HasPrefix(string(id), "builtin.") || !backend && string(id) != spec.ID {
		return invalidPlugin(string(id), "invalid instance ID")
	}

	e.mu.Lock()
	running := e.life == LifecycleRunning && !e.stopReq && !e.closing
	occupied := e.pluginInstances[id] != nil || slices.ContainsFunc(e.syncBackends, func(b syncBackend) bool { return b.ID() == id })
	full := backend && len(e.syncBackends) >= e.res.MaxSyncBackends
	e.mu.Unlock()
	switch {
	case !running:
		return newErr(CodeInvalidState, "the engine is not running")
	case occupied:
		return newErr(CodeConflict, "the plugin is already active")
	case full:
		return newErr(CodeLimitExceeded, "too many sync backends are enabled")
	}

	dir := pp.Dir
	var lock *dirLock
	var published bool
	if backend {
		if dir != "" {
			return invalidPlugin(spec.ID, "the engine owns a backend's directory")
		}
		var err error
		dir, lock, err = openInstanceDir(e.opts.DataDir, string(id))
		if errors.Is(err, errLocked) {
			return newErr(CodeInUse, "the backend instance is used by another process")
		}
		if err != nil {
			return newErr(CodeUnavailable, "cannot prepare the backend directory")
		}
		defer func() {
			if !published {
				_ = lock.release()
			}
		}()
	}
	in.Plugin = pluginproc.New(pluginproc.Spec{Path: pp.Path, SHA256: pp.SHA256, Args: pp.Args, Env: pp.Env, Dir: dir,
		Expected: spec, Events: in.Events}, pp.Options)
	if err := validateSpec(spec, in); err != nil {
		return err
	}
	defer func() {
		if !published {
			_ = in.Plugin.Close(context.WithoutCancel(ctx))
		}
	}()
	pb, err := e.startExternalProcess(ctx, id, in.Plugin, in.Config, in.ImageFilesAsImages)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return ctxErr(err)
	}
	if err := commit(); err != nil {
		return err
	}
	if pb != nil {
		if err := e.bindBackendInstance(string(id), spec.ID, in.Config); err != nil {
			return err
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.life != LifecycleRunning || e.stopReq || e.closing {
		return newErr(CodeInvalidState, "the engine is stopping")
	}
	e.plugins = append(e.plugins, in.Plugin)
	e.pluginInstances[id] = in.Plugin
	if pb == nil {
		if a, ok := in.Plugin.(plugin.Actor); ok {
			e.registerActions(spec, a)
		}
		if enr, ok := in.Plugin.(plugin.Enricher); ok {
			e.registerEnricher(spec, enr)
		}
		e.commitLocked(EventCapabilities)
	} else {
		if e.instLocks == nil {
			e.instLocks = make(map[PluginID]*dirLock)
		}
		e.instLocks[id] = lock
		e.syncBackends = append(e.syncBackends, pb)
		e.settings.Value.BackendPolicies[id] = policy
		e.settings.Revision++
		pb.preparing.Store(false)
		e.commitLocked(EventSettings, EventCapabilities, EventDevices)
	}
	published = true
	return nil
}

// StopExternalPlugin stops and unregisters a running external Go Action,
// Enricher, or external-channel backend without restarting the Engine.
// The caller's commit persists disabled state before the process is closed.
func (e *Engine) StopExternalPlugin(ctx context.Context, id PluginID, commit func() error) error {
	e.pluginStartMu.Lock()
	defer e.pluginStartMu.Unlock()
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()

	if commit == nil {
		return newErr(CodeInvalidArgument, "a configuration commit is required")
	}
	e.mu.Lock()
	running := e.life == LifecycleRunning && !e.stopReq && !e.closing
	old := e.pluginInstances[id]
	e.mu.Unlock()
	if !running {
		return newErr(CodeInvalidState, "the engine is not running")
	}
	if old == nil {
		return newErr(CodeNotFound, "the plugin is not active")
	}
	if _, isProc := old.(interface {
		ReplacementSource() (pluginproc.Spec, pluginproc.Options, plugin.Config)
	}); !isProc || !SupportsLivePluginStart(old.Spec()) {
		return newErr(CodeUnsupported, "this plugin cannot be stopped live")
	}
	if err := ctx.Err(); err != nil {
		return ctxErr(err)
	}
	if err := commit(); err != nil {
		return err
	}

	var oldBackend *pluginBackend
	if old.Spec().ExternalChannels {
		oldBackend = e.channelBackend(id)
		if oldBackend != nil {
			oldBackend.preparing.Store(true)
		}
	}
	if oldEnr := e.findEnricher(id); oldEnr != nil {
		oldEnr.cancelAll()
	}
	_ = old.Close(context.WithoutCancel(ctx))

	e.mu.Lock()
	e.plugins = slices.DeleteFunc(e.plugins, func(p plugin.Plugin) bool { return p == old })
	delete(e.pluginInstances, id)
	var lock *dirLock
	if oldBackend != nil {
		e.syncBackends = slices.DeleteFunc(e.syncBackends, func(b syncBackend) bool { return b == syncBackend(oldBackend) })
		delete(e.settings.Value.BackendPolicies, id)
		e.settings.Revision++
		lock = e.instLocks[id]
		delete(e.instLocks, id)
		e.commitLocked(EventSettings, EventCapabilities, EventDevices)
	} else {
		e.actions = slices.DeleteFunc(slices.Clone(e.actions), func(a *pipelineAction) bool { return a.plugin.id == id })
		e.enrichers = slices.DeleteFunc(e.enrichers, func(pe *pipelineEnricher) bool { return pe.id == id })
		e.commitLocked(EventCapabilities)
	}
	e.mu.Unlock()

	if lock != nil {
		_ = lock.release()
	}
	return nil
}

func (e *Engine) startExternalProcess(ctx context.Context, id PluginID, p plugin.Plugin, cfg plugin.Config, imageFilesAsImages bool) (*pluginBackend, *Error) {
	if err := p.Init(ctx, &pluginHost{e: e, id: id}, cfg); err != nil {
		return nil, newErr(CodeUnavailable, "plugin initialization failed")
	}
	var backend *pluginBackend
	spec := p.Spec()
	if spec.ExternalChannels {
		backend = &pluginBackend{e: e, id: id, kind: TransportKind(spec.TransportKind), sb: p.(plugin.SyncBackend), spec: spec, imageFilesAsImages: imageFilesAsImages}
		backend.preparing.Store(true)
		p.(plugin.ReceiverAware).SetReceiver(backend)
	}
	if err := p.Start(ctx); err != nil {
		return nil, newErr(CodeUnavailable, "plugin startup failed")
	}
	return backend, nil
}
