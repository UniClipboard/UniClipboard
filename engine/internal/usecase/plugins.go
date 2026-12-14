package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// PluginInstance is one plugin in the processing order of Options.Plugins.
// Set either Plugin (runs inside the host process, e.g. built-ins) or Process
// (a Go plugin run as a child process over the plugin RPC protocol).
type PluginInstance struct {
	// ID is the local runtime instance. Empty uses the implementation ID.
	// Distinct IDs are supported for external Go sync backends only.
	ID      ids.Plugin
	Plugin  plugin.Plugin
	Process *PluginProcess
	Config  plugin.Config
	// Disabled keeps the plugin in the list, with its description checked and
	// its ID reserved, but does not start it or let it see anything.
	Disabled bool
	// ImageFilesAsImages opts an external process into PNG projection of one image file.
	ImageFilesAsImages bool
	// Events the plugin subscribes to. Processors take clipboard.captured and
	// clipboard.received (default: both); observers take clipboard.committed,
	// updated, deleted and expired (default: all four). When the list is not
	// empty, every capability the plugin has needs at least one of its events.
	Events []string
	// Builtin marks a plugin the host assembled itself (builtin.tailcat). Only
	// a Builtin instance may carry the reserved built-in ID.
	Builtin bool
	// OnError is what a failed processor means for syncing: "continue"
	// (default) or "block_sync".
	OnError string
}

// PluginProcess describes a plugin executable. The engine verifies the
// digest, starts it with a minimal environment, and requires its handshake
// to present exactly Spec.
type PluginProcess struct {
	Path   string // absolute path
	SHA256 string // hex digest the executable must match
	Args   []string
	Env    []string // extra KEY=VALUE; nothing else is inherited
	Dir    string   // private data directory and working directory
	Spec   plugin.Spec
	// Timeouts override the defaults when non-zero; mainly for tests.
	Options pluginproc.Options
}

// pluginLaunch exists only during assembly. The registry owns a plugin once
// initialization, backend binding and startup have all succeeded.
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
	lua, err := luaInstances(opts.LuaPlugins)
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
		in := &list[i]
		if in.enabledBackend() {
			backendIDs = append(backendIDs, in.ID)
		}
	}
	// Keep neither disabled implementations nor stale configuration after assembly.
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

func invalidPlugin(id, why string) *fault.Error {
	return fault.New(fault.InvalidArgument, fmt.Sprintf("plugin %q: %s", id, why))
}

// loadPlugins defers backend publication until the whole list is ready.
// New closes the registry on failure just as it does on later startup errors.
func (e *Node) loadPlugins(ctx context.Context, list []pluginLaunch) *fault.Error {
	defer func() {
		// Activated instances have taken their directory locks.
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
			return invalidPlugin(in.spec.ID, "listed twice")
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
				// Keep validating the rest of the list, including the backend limit.
				unsupported = true
				continue
			}
		}
		if err := e.startPlugin(ctx, in, false); err != nil {
			return err
		}
		e.plugins.ordered = append(e.plugins.ordered, e.plugins.activate(in))
	}
	if unsupported {
		return fault.New(fault.Unsupported, "sync backend plugins are not supported yet")
	}
	for _, in := range e.plugins.ordered {
		if peer, ok := in.backend.(*peerProcBackend); ok {
			e.peerProcs = append(e.peerProcs, peer)
		}
	}
	e.publishPlugins(e.plugins.ordered)
	return nil
}

func (e *Node) prepareProcess(in *pluginLaunch, ownsDir bool) *fault.Error {
	if in.Plugin != nil {
		return fault.New(fault.InvalidArgument, "set Plugin or Process, not both")
	}
	dir := in.Process.Dir
	if ownsDir {
		if dir != "" {
			return invalidPlugin(in.spec.ID, "the engine owns a backend's directory")
		}
		var err *fault.Error
		dir, err = in.backendDir(e.opts.DataDir)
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
		return invalidPlugin(id, "distinct instances require an external Go sync backend")
	}
	if !plugins.ValidID(id) || strings.HasPrefix(id, "builtin.") && id != in.spec.ID {
		return invalidPlugin(id, "invalid instance ID")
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
		return invalidPlugin(in.spec.ID, "remote revocation needs LeaveChannel")
	}
	if e.hasBackendLocked(in.ID) {
		return invalidPlugin(in.spec.ID, "a sync backend with this ID already exists")
	}
	if in.Process == nil {
		dir, err := in.backendDir(e.opts.DataDir)
		if err != nil {
			return err
		}
		if da, ok := in.Plugin.(plugin.DirAware); ok {
			da.SetDir(dir)
		}
	}
	return nil
}

func (e *Node) hasBackendLocked(id ids.Plugin) bool {
	return slices.ContainsFunc(e.syncBackends, func(b syncBackend) bool { return b.ID() == id })
}

// The caller owns a successful launch until publication. A failed launch
// releases only its own initialized instance, never the published registry.
func (e *Node) startPlugin(ctx context.Context, in *pluginLaunch, live bool) (failure *fault.Error) {
	initErr := in.Plugin.Init(ctx, &pluginHost{e: e, id: in.ID}, in.Config)
	defer func() {
		// Live candidates own their process even if Init fails. Startup
		// takes ownership of an in-process plugin only after successful Init.
		if failure != nil && (live || initErr == nil) {
			_ = in.Plugin.Close(context.WithoutCancel(ctx))
		}
	}()
	if initErr != nil {
		if live {
			return fault.New(fault.Unavailable, "plugin initialization failed")
		}
		var re *rpc.Error
		if in.Builtin && in.spec.TransportKind != "" && errors.As(initErr, &re) {
			return invalidPlugin(in.spec.ID, "Init failed: "+re.Code)
		}
		return invalidPlugin(in.spec.ID, "Init failed")
	}
	if peer := in.peerBackend(); peer != nil {
		pp := e.connectPeerPlugin(in, peer)
		if err := peer.Bind(ctx, pp.bindMsg()); err != nil {
			return invalidPlugin(in.spec.ID, "Bind failed")
		}
		if err := pp.push(ctx); err != nil {
			return invalidPlugin(in.spec.ID, "the initial state was refused")
		}
		in.backend = pp
	} else if in.spec.TransportKind != "" {
		pb := &pluginBackend{e: e, id: in.ID, kind: TransportKind(in.spec.TransportKind), sb: in.Plugin.(plugin.SyncBackend), spec: in.spec, imageFilesAsImages: in.ImageFilesAsImages}
		pb.preparing.Store(live)
		if ra, ok := in.Plugin.(plugin.ReceiverAware); ok && in.spec.ExternalChannels {
			ra.SetReceiver(pb)
		}
		in.backend = pb
	}
	if err := in.Plugin.Start(ctx); err != nil {
		if live {
			return fault.New(fault.Unavailable, "plugin startup failed")
		}
		return invalidPlugin(in.spec.ID, "Start failed")
	}
	return nil
}

func (e *Node) connectPeerPlugin(in *pluginLaunch, peerAware plugin.PeerBackend) *peerProcBackend {
	pp := &peerProcBackend{
		e: e, id: in.ID, implementation: in.spec.ID, pb: peerAware, bindingID: ids.Hex(32),
		Authority: e.authority(in.ID),
		scheduler: delivery.NewScheduler[relaySharedBatch](e.lifetime.AdmitWorkers, &e.lifetime.Workers),
	}
	if generations, ok := in.Plugin.(interface{ SupportsPeerRuntimeGeneration() bool }); ok && in.Builtin {
		pp.supportsRuntimeGeneration = generations.SupportsPeerRuntimeGeneration()
	}
	if sequencing, ok := in.Plugin.(interface{ SupportsSendSequence() bool }); ok && in.Builtin {
		pp.supportsSendSequence = sequencing.SupportsSendSequence()
	}
	if probe, ok := in.Plugin.(interface {
		CheckSendSession(context.Context, string, string) error
		SetPeerPongHandler(func(string, string))
	}); ok && in.Builtin {
		pp.checkSendSession = probe.CheckSendSession
		probe.SetPeerPongHandler(pp.clearP2PSlow)
	}
	if aa, ok := in.Plugin.(plugin.PeerAuthorityAware); ok {
		aa.SetPeerAuthority(pp)
	}
	if ra, ok := in.Plugin.(plugin.PeerReceiverAware); ok {
		ra.SetPeerReceiver(pp)
	}
	if la, ok := in.Plugin.(plugin.PeerLinkCallbackAware); ok {
		la.SetLinkStatusChanged(func(peerID string) {
			if peerID != "" {
				e.deviceChanged(peerID)
			}
		})
	}

	if e.relay != nil {
		e.connectPluginRelay(in, pp)
	}
	if db, ok := in.Plugin.(plugin.PeerDeviceInfoBridge); ok && in.Builtin {
		db.SetDeviceInfoCallbacks(e.provideLocalDeviceInfo, pp.reportPeerDeviceInfo)
	}
	if cb, ok := in.Plugin.(plugin.PeerCatchupBridge); ok && in.Builtin && pp.id == BackendTailcat {
		cb.SetPeerCatchupCallbacks(plugin.PeerCatchupCallbacks{
			CanQuery: pp.canQueryCatchup, Offer: pp.offerCatchup, Request: pp.requestCatchup,
			Resend: pp.resendCatchup, Report: e.reportCatchupLookup,
		})
	}
	if bridge, ok := in.Plugin.(lan.Bridge); ok && in.Builtin {
		pp.lan = newLANCoordinator(pp, bridge)
	}

	return pp
}

func (e *Node) connectPluginRelay(in *pluginLaunch, pp *peerProcBackend) {
	if rb, ok := in.Plugin.(plugin.PeerRelayBridge); ok {
		rb.SetRelayCallbacks(e.relay.provideRelayProfile, e.relay.onPeerRelayProfile)
		if fleet, ok := in.Plugin.(plugin.PeerRelayFleetBridge); ok {
			fleet.SetRelayFleetCallbacks(e.relay.provideFleetRelayProfile, e.relay.onFleetRelayProfile)
		}
		if bridge, ok := in.Plugin.(interface {
			SetRelayWithdrawalCallbacks(disabled func() bool, withdraw func(string))
		}); ok && in.Builtin {
			bridge.SetRelayWithdrawalCallbacks(e.relay.profileDisabled, e.relay.withdrawPeerProfile)
		}
	}
	if hb, ok := in.Plugin.(plugin.PeerRelayHandoffBridge); ok {
		hb.SetRelayHandoffCallbacks(
			e.relay.onHandoffOffer,
			func(peerID, transferID string, index int, ciphertext []byte) plugin.RelayChunkAck {
				return e.relay.onHandoffChunk(peerID, transferID, index, ciphertext, unknownReceiveDuration)
			},
			e.relay.onPeerConnected,
			nil,
		)
		if timed, ok := in.Plugin.(interface {
			SetTimedRelayHandoffChunkReceiver(func(string, string, int, []byte, time.Duration) plugin.RelayChunkAck)
		}); ok && in.Builtin {
			timed.SetTimedRelayHandoffChunkReceiver(e.relay.onHandoffChunk)
		}
	}
	if bridge, ok := in.Plugin.(hedgeBridge); ok && in.Builtin {
		bridge.SetHedgeHandler(pp.handleHedgeControl)
	}

}

// The activation lock serializes directory ownership with live stop and Close.
func (in *pluginLaunch) backendDir(dataDir string) (string, *fault.Error) {
	id := in.ID
	if !plugins.ValidID(string(id)) {
		return "", invalidPlugin(string(id), "invalid ID")
	}
	dir, lock, err := lifecycle.OpenInstanceDir(dataDir, string(id))
	if errors.Is(err, lifecycle.ErrLocked) {
		return "", fault.New(fault.InUse, "the backend instance is used by another process")
	}
	if err != nil {
		return "", fault.New(fault.Unavailable, "cannot prepare the backend directory")
	}
	in.dir = lock
	return dir, nil
}

func (in *pluginLaunch) releaseDir() {
	if in.dir != nil {
		_ = in.dir.Release()
	}
}

func (in *pluginLaunch) validate() *fault.Error {
	s := in.spec
	switch {
	case !plugins.ValidID(s.ID):
		return invalidPlugin(s.ID, "invalid ID")
	case s.ID == string(BackendTailcat) && !in.Builtin:
		return invalidPlugin(s.ID, "builtin.tailcat is reserved")
	case s.ID == "builtin.preview" && !in.Builtin:
		return invalidPlugin(s.ID, "builtin.preview is reserved")
	case s.ID == "builtin.security" && !in.Builtin:
		return invalidPlugin(s.ID, "builtin.security is reserved")
	case s.APIVersion != 1:
		return invalidPlugin(s.ID, "unsupported API version")
	case s.Version == "" || len(s.Version) > 64:
		return invalidPlugin(s.ID, "invalid version")
	}
	if in.ImageFilesAsImages && (in.Process == nil || !s.ExternalChannels || !slices.Contains(s.Capabilities, plugin.CapSyncBackend)) {
		return invalidPlugin(s.ID, "image file projection requires an external Go sync backend")
	}
	return in.prepareCapabilities()
}

func (in *pluginLaunch) prepareCapabilities() *fault.Error {
	actions, err := plugins.Prepare(in.spec, in.Plugin, in.Events)
	if err != nil {
		return invalidPlugin(in.spec.ID, err.Error())
	}
	in.actions = actions
	return nil
}

func (e *Node) bindBackendInstance(id, implementation string, cfg plugin.Config) *fault.Error {
	binding, err := backendInstanceBinding(id, implementation, cfg)
	if err != nil {
		return err
	}
	return e.bindBackendInstances([]store.BackendInstance{binding})
}

func backendInstanceBinding(id, implementation string, cfg plugin.Config) (store.BackendInstance, *fault.Error) {
	config, err := json.Marshal(cfg)
	if err != nil {
		return store.BackendInstance{}, invalidPlugin(id, "configuration must contain JSON values")
	}
	digest := sha256.Sum256(config)
	return store.BackendInstance{ID: id, Implementation: implementation, ConfigHash: hex.EncodeToString(digest[:])}, nil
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

// RestartPlugin starts a process plugin again after it gave up (state
// "unavailable") following repeated crashes. In-process plugins and plugins
// that are running are not restartable.
func (e *Node) RestartPlugin(ctx context.Context, id ids.Plugin) error {
	release, gerr := e.enterPluginChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	instances, _ := e.pluginSnapshot()
	p, exists := instances[id]
	if !exists {
		return fault.New(fault.NotFound, "no such plugin")
	}
	r, ok := p.(interface{ Restart(context.Context) error })
	if !ok {
		return fault.New(fault.Unsupported, "this plugin runs inside the host and cannot be restarted")
	}
	if err := r.Restart(ctx); err != nil {
		var re *rpc.Error
		switch {
		case errors.As(err, &re) && re.Code == rpc.CodeInvalidState:
			return fault.New(fault.InvalidState, "the plugin is not unavailable")
		case ctx.Err() != nil:
			return fault.Context(ctx.Err())
		}
		return fault.New(fault.Unavailable, "the plugin did not start")
	}
	return nil
}

func publicItem(i pipelineItem) plugin.Item {
	return pluginItem(i, false)
}

func pluginItem(i pipelineItem, originalImages bool) plugin.Item {
	formats := slices.Clone(i.Formats)
	if !originalImages {
		formats = slices.DeleteFunc(formats, clip.IsOriginalImage)
	}
	out := plugin.Item{SourceApplication: i.SourceApplication.Clone(), ID: i.ID, Type: i.Type, Text: i.Text, Formats: formats,
		Origin: plugin.Origin{Kind: i.Origin.kind, DeviceID: string(i.Origin.deviceID), PluginID: i.Origin.pluginID}}
	out.Files = slices.Clone(i.Files)
	return out
}

func legacyPluginParts(parts []content.PartDescriptor) []content.PartDescriptor {
	return slices.DeleteFunc(parts, func(p content.PartDescriptor) bool {
		return p.Kind == content.PartRepresentation && clip.IsOriginalImage(p.MIME)
	})
}

// pluginHost serves Notify: short, rate limited, never logged.
type pluginHost struct {
	e    *Node
	id   ids.Plugin
	mu   sync.Mutex
	last time.Time
}

func (h *pluginHost) Notify(_ context.Context, message string) {
	if h.e.opts.PluginNotify == nil {
		return
	}
	h.mu.Lock()
	now := time.Now()
	ok := now.Sub(h.last) >= time.Second
	if ok {
		h.last = now
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	if len(message) > 256 {
		message = strings.ToValidUTF8(message[:256], "")
	}
	h.e.opts.PluginNotify(h.id, message)
}
