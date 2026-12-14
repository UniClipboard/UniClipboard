package usecase

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type (
	PluginInstance = plugins.InstanceSpec
	PluginProcess  = plugins.ProcessSpec
	LuaPluginSpec  = plugins.LuaSpec
	activePlugin   = plugins.Slot[syncBackend]
	activePlugins  = plugins.Slots[syncBackend]
)

type pluginLaunch struct {
	PluginInstance
	spec    plugin.Spec
	actions []plugins.Action
	backend syncBackend
	dir     *lifecycle.Lock
}

func describePlugin(in PluginInstance) pluginLaunch {
	var spec plugin.Spec
	switch {
	case in.Plugin != nil:
		spec = in.Plugin.Spec()
	case in.Process != nil:
		spec = in.Process.Spec
	}
	if in.ID == "" {
		in.ID = ids.Plugin(spec.ID)
	}
	return pluginLaunch{PluginInstance: in, spec: spec}
}

func configuredPlugins(opts *Options) ([]pluginLaunch, []ids.Plugin, *fault.Error) {
	lua, err := plugins.LuaInstances(opts.LuaPlugins)
	if err != nil {
		return nil, nil, err
	}
	list := make([]pluginLaunch, 0, len(opts.Plugins)+len(lua))
	for _, group := range [][]PluginInstance{opts.Plugins, lua} {
		for _, in := range group {
			list = append(list, describePlugin(in))
		}
	}
	if len(opts.PluginOrder) != 0 {
		slices.SortStableFunc(list, func(a, b pluginLaunch) int {
			return slices.Index(opts.PluginOrder, string(a.ID)) - slices.Index(opts.PluginOrder, string(b.ID))
		})
	}
	var backendIDs []ids.Plugin
	for _, b := range opts.extraBackends {
		backendIDs = append(backendIDs, b.ID())
	}
	for i := range list {
		if list[i].enabledBackend() {
			backendIDs = append(backendIDs, list[i].ID)
		}
	}
	opts.Plugins, opts.LuaPlugins, opts.PluginOrder = nil, nil, nil
	return list, backendIDs, nil
}

func (in *pluginLaunch) enabledBackend() bool {
	return !in.Disabled && slices.Contains(in.spec.Capabilities, plugin.CapSyncBackend)
}

func (in *pluginLaunch) openProcess(dir string) {
	p := in.Process
	in.Plugin = pluginproc.New(pluginproc.Spec{
		Path: p.Path, SHA256: p.SHA256, Args: p.Args, Env: p.Env, Dir: dir,
		Expected: in.spec, Events: in.Events,
	}, p.Options)
}

func prepareCloseBackend(b syncBackend) {
	if pb, ok := b.(*delivery.PluginBackend); ok {
		pb.SetPreparing(true)
	}
}

func (e *Node) activatePlugin(in *pluginLaunch) *activePlugin {
	slot := e.plugins.Activate(in.ID, in.Plugin, in.spec, in.Events, in.OnError == "block_sync", in.actions, in.dir, in.backend)
	in.dir = nil
	if b, ok := slot.Backend.(*delivery.PluginBackend); ok {
		b.SetPreparing(false)
	}
	return slot
}

func (e *Node) publishPlugins(list activePlugins) {
	var index map[ids.Plugin]plugin.Plugin
	if len(list) > 0 {
		index = make(map[ids.Plugin]plugin.Plugin, len(list))
	}
	backends := slices.Clone(e.opts.extraBackends)
	for _, in := range list {
		index[in.ID] = in.Plugin
		if in.Backend != nil {
			backends = append(backends, in.Backend)
		}
	}
	e.plugins.Ordered, e.plugins.Index = list, index
	if e.deliv != nil {
		e.deliv.SetBackendsLocked(backends)
	}
}

func (e *Node) pluginSnapshot() (map[ids.Plugin]plugin.Plugin, activePlugins) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.plugins.Index, e.plugins.Ordered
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
	e.plugins.Chain.Notify(kind, objectIDs...)
}

func (e *Node) loadPlugins(ctx context.Context, list []pluginLaunch) *fault.Error {
	defer func() {
		for i := range list {
			list[i].releaseDir()
		}
	}()
	seen := make(map[ids.Plugin]bool, len(list))
	backends, unsupported := 0, false
	for i := range list {
		in := &list[i]
		if err := e.preparePlugin(in); err != nil {
			return err
		}
		if seen[in.ID] {
			return plugins.InvalidPlugin(in.spec.ID, "listed twice")
		}
		seen[in.ID] = true
		if in.Disabled {
			continue
		}
		if in.spec.TransportKind != "" {
			backends++
			if err := e.prepareBackend(in, backends); err != nil {
				if err.Code != fault.Unsupported {
					return err
				}
				unsupported = true
				continue
			}
		}
		if err := e.startPlugin(ctx, in, false); err != nil {
			return err
		}
		e.plugins.Ordered = append(e.plugins.Ordered, e.activatePlugin(in))
	}
	if unsupported {
		return fault.New(fault.Unsupported, "sync backend plugins are not supported yet")
	}
	for _, in := range e.plugins.Ordered {
		if peer, ok := in.Backend.(*delivery.PeerBackend); ok {
			e.deliv.AddPeerProc(peer)
		}
	}
	e.publishPlugins(e.plugins.Ordered)
	return nil
}

func (e *Node) prepareProcess(in *pluginLaunch, ownsDir bool) *fault.Error {
	if in.Plugin != nil {
		return fault.New(fault.InvalidArgument, "set Plugin or Process, not both")
	}
	dir := in.Process.Dir
	if ownsDir {
		if dir != "" {
			return plugins.InvalidPlugin(in.spec.ID, "the engine owns a backend's directory")
		}
		var err *fault.Error
		dir, in.dir, err = plugins.OpenBackendDir(e.opts.DataDir, in.ID)
		if err != nil {
			return err
		}
	}
	in.openProcess(dir)
	return nil
}

func (e *Node) preparePlugin(in *pluginLaunch) *fault.Error {
	if in.Process != nil {
		if err := e.prepareProcess(in, in.enabledBackend()); err != nil {
			return err
		}
	}
	if in.Plugin == nil {
		return fault.New(fault.InvalidArgument, "nil plugin")
	}
	switch in.OnError {
	case "", "continue", "block_sync":
	default:
		return fault.New(fault.InvalidArgument, "unknown on_error policy")
	}
	if err := in.validate(); err != nil {
		return err
	}
	id := string(in.ID)
	if id != in.spec.ID && (in.Process == nil || in.spec.TransportKind == "" || in.Builtin) {
		return plugins.InvalidPlugin(id, "distinct instances require an external Go sync backend")
	}
	if !plugins.ValidID(id) || strings.HasPrefix(id, "builtin.") && id != in.spec.ID {
		return plugins.InvalidPlugin(id, "invalid instance ID")
	}
	return nil
}

func (in *pluginLaunch) peerBackend() plugin.PeerBackend {
	p, _ := in.Plugin.(plugin.PeerBackend)
	if !in.spec.ExternalChannels && in.spec.TransportKind == plugin.TransportPeerSessions {
		return p
	}
	return nil
}

func (e *Node) prepareBackend(in *pluginLaunch, count int) *fault.Error {
	if err := e.bindBackendInstance(string(in.ID), in.spec.ID, in.Config); err != nil {
		return err
	}
	if count > e.res.MaxSyncBackends {
		return fault.New(fault.LimitExceeded, "too many sync backends are enabled")
	}
	_, canSubmit := in.Plugin.(plugin.SyncBackend)
	if in.peerBackend() == nil && (!canSubmit || in.Process != nil && !in.spec.ExternalChannels) {
		return fault.New(fault.Unsupported, "sync backend plugins are not supported yet")
	}
	if _, leaves := in.Plugin.(plugin.ChannelLeaver); in.spec.RemoteRevocation && !leaves {
		return plugins.InvalidPlugin(in.spec.ID, "remote revocation needs LeaveChannel")
	}
	if e.hasBackendLocked(in.ID) {
		return plugins.InvalidPlugin(in.spec.ID, "a sync backend with this ID already exists")
	}
	if in.Process == nil {
		dir, lock, err := plugins.OpenBackendDir(e.opts.DataDir, in.ID)
		if err != nil {
			return err
		}
		in.dir = lock
		if da, ok := in.Plugin.(plugin.DirAware); ok {
			da.SetDir(dir)
		}
	}
	return nil
}

func (e *Node) hasBackendLocked(id ids.Plugin) bool {
	return slices.ContainsFunc(e.deliv.BackendsLocked(), func(b syncBackend) bool { return b.ID() == id })
}

func (e *Node) startPlugin(ctx context.Context, in *pluginLaunch, live bool) (failure *fault.Error) {
	host := plugins.HostAdapter{HostNotifier: &plugins.HostNotifier{ID: in.ID, Notify: e.opts.PluginNotify}}
	initErr := in.Plugin.Init(ctx, host, in.Config)
	defer func() {
		if failure != nil && (live || initErr == nil) {
			_ = in.Plugin.Close(context.WithoutCancel(ctx))
		}
	}()
	if initErr != nil {
		if live {
			return fault.New(fault.Unavailable, "plugin initialization failed")
		}
		if re, ok := errors.AsType[*rpc.Error](initErr); ok && in.Builtin && in.spec.TransportKind != "" {
			return plugins.InvalidPlugin(in.spec.ID, "Init failed: "+re.Code)
		}
		return plugins.InvalidPlugin(in.spec.ID, "Init failed")
	}
	if peer := in.peerBackend(); peer != nil {
		pp := e.deliv.ConnectPeerPlugin(in.ID, in.spec.ID, in.Builtin, in.Plugin, peer)
		if err := peer.Bind(ctx, pp.BindMsg()); err != nil {
			return plugins.InvalidPlugin(in.spec.ID, "Bind failed")
		}
		if err := pp.Push(ctx); err != nil {
			return plugins.InvalidPlugin(in.spec.ID, "the initial state was refused")
		}
		in.backend = pp
	} else if in.spec.TransportKind != "" {
		pb := delivery.NewPluginBackend(delivery.PluginBackendDeps{
			Runtime:   e.lifetime,
			Store:     e.st,
			Devices:   e.dev,
			Obs:       e.obs,
			Settings:  func() Settings { return e.settings },
			OnReceive: e.receiveFromChannel,
		}, in.ID, TransportKind(in.spec.TransportKind), in.Plugin.(plugin.SyncBackend), in.spec, in.ImageFilesAsImages)
		pb.SetPreparing(live)
		if ra, ok := in.Plugin.(plugin.ReceiverAware); ok && in.spec.ExternalChannels {
			ra.SetReceiver(pb)
		}
		in.backend = pb
	}
	if err := in.Plugin.Start(ctx); err != nil {
		if live {
			return fault.New(fault.Unavailable, "plugin startup failed")
		}
		return plugins.InvalidPlugin(in.spec.ID, "Start failed")
	}
	return nil
}

func (in *pluginLaunch) releaseDir() {
	if in.dir != nil {
		_ = in.dir.Release()
	}
}

func (in *pluginLaunch) validate() *fault.Error {
	actions, err := plugins.ValidateSpec(in.spec, in.Plugin, in.Events, in.Builtin, in.ImageFilesAsImages, in.Process != nil, string(BackendTailcat))
	if err != nil {
		return err
	}
	in.actions = actions
	return nil
}

func (in *pluginLaunch) prepareCapabilities() *fault.Error {
	actions, err := plugins.Prepare(in.spec, in.Plugin, in.Events)
	if err != nil {
		return plugins.InvalidPlugin(in.spec.ID, err.Error())
	}
	in.actions = actions
	return nil
}

func (e *Node) bindBackendInstance(id, implementation string, cfg plugin.Config) *fault.Error {
	binding, err := plugins.BackendInstanceBinding(id, implementation, cfg)
	if err != nil {
		return err
	}
	return e.bindBackendInstances([]store.BackendInstance{binding})
}

func (e *Node) bindBackendInstances(bindings []store.BackendInstance) *fault.Error {
	if err := e.st.BindBackendInstances(bindings); err != nil {
		if errors.Is(err, store.ErrDeviceConflict) {
			return fault.New(fault.Conflict, "backend implementation changed; create a new instance")
		}
		return fault.New(fault.Unavailable, "cannot bind backend configuration")
	}
	return nil
}

func (e *Node) ReloadLuaPlugin(ctx context.Context, id ids.Plugin, source string) error {
	return e.reloadLua(ctx, id, source, nil, nil)
}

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
	_, order := e.pluginSnapshot()
	return plugins.ReloadLua(ctx, order, id, source, cfg, commit)
}

func (e *Node) RestartPlugin(ctx context.Context, id ids.Plugin) error {
	release, gerr := e.enterPluginChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	instances, _ := e.pluginSnapshot()
	return plugins.Restart(ctx, instances, id)
}

func publicItem(i pipelineItem) plugin.Item { return pluginItem(i, false) }

func pluginItem(i pipelineItem, originalImages bool) plugin.Item {
	formats := slices.Clone(i.Formats)
	if !originalImages {
		formats = slices.DeleteFunc(formats, clip.IsOriginalImage)
	}
	out := plugin.Item{
		SourceApplication: i.SourceApplication.Clone(), ID: i.ID, Type: i.Type, Text: i.Text, Formats: formats,
		Origin: plugin.Origin{Kind: i.Origin.kind, DeviceID: string(i.Origin.deviceID), PluginID: i.Origin.pluginID},
	}
	out.Files = slices.Clone(i.Files)
	return out
}
