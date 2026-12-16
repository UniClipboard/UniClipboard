package plugins

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

var validOnErrorPolicies = map[string]bool{
	"": true, "continue": true, "block_sync": true,
}

// Launch holds one validated plugin instance ready to be initialized and started.
type Launch[B any] struct {
	api.PluginInstance
	spec    plugin.Spec
	actions []Action
	backend B
	hasBack bool
	dir     *lifecycle.Lock
}

// Describe builds a Launch descriptor from a plugin instance.
func Describe[B any](in api.PluginInstance) Launch[B] {
	var spec plugin.Spec
	switch {
	case in.Plugin != nil:
		spec = in.Plugin.Spec()
	case in.Process != nil:
		spec = in.Process.Spec
	}
	if in.ID == "" {
		in.ID = api.PluginID(spec.ID)
	}
	return Launch[B]{PluginInstance: in, spec: spec}
}

// Configure resolves Go and Lua plugin instances in explicit processing order
// and returns the list of enabled backend IDs (including extraBackends).
func Configure[B any](instances []api.PluginInstance, luaSpecs []api.LuaPluginSpec, order []string, extraBackendIDs []api.PluginID) ([]Launch[B], []api.PluginID, *fault.Error) {
	lua, err := LuaInstances(luaSpecs)
	if err != nil {
		return nil, nil, err
	}
	list := make([]Launch[B], 0, len(instances)+len(lua))
	for _, group := range [][]api.PluginInstance{instances, lua} {
		for _, in := range group {
			list = append(list, Describe[B](in))
		}
	}
	if len(order) != 0 {
		slices.SortStableFunc(list, func(a, b Launch[B]) int {
			return slices.Index(order, string(a.ID)) - slices.Index(order, string(b.ID))
		})
	}
	backendIDs := slices.Clone(extraBackendIDs)
	for i := range list {
		if list[i].enabledBackend() {
			backendIDs = append(backendIDs, list[i].ID)
		}
	}
	return list, backendIDs, nil
}

func (in *Launch[B]) enabledBackend() bool {
	return !in.Disabled && slices.Contains(in.spec.Capabilities, plugin.CapSyncBackend)
}

func (in *Launch[B]) openProcess(dir string) {
	p := in.Process
	in.Plugin = pluginproc.New(pluginproc.Spec{
		Path: p.Path, SHA256: p.SHA256, Args: p.Args, Env: p.Env, Dir: dir,
		Expected: in.spec, Events: in.Events,
	}, p.Options)
}

func (in *Launch[B]) releaseDir() {
	if in.dir != nil {
		_ = in.dir.Release()
	}
}

func (in *Launch[B]) validate() *fault.Error {
	actions, err := ValidateSpec(in.spec, in.Plugin, in.Events, in.Builtin, in.ImageFilesAsImages, in.Process != nil)
	if err != nil {
		return err
	}
	in.actions = actions
	return nil
}

func (in *Launch[B]) prepareCapabilities() *fault.Error {
	actions, err := Prepare(in.spec, in.Plugin, in.Events)
	if err != nil {
		return InvalidPlugin(in.spec.ID, err.Error())
	}
	in.actions = actions
	return nil
}

func (in *Launch[B]) peerBackend() plugin.PeerBackend {
	p, _ := in.Plugin.(plugin.PeerBackend)
	if !in.spec.ExternalChannels && in.spec.TransportKind == plugin.TransportPeerSessions {
		return p
	}
	return nil
}

// BackendHost connects Plugins' lifecycle manager to Delivery and Policy without cycles.
type BackendHost[B any, P any] struct {
	ExtraBackends                []B
	HasBackendLocked             func(api.PluginID) bool
	BackendCountLocked           func() int
	SetBackendsLocked            func([]B)
	RegisterPeerBackend          func(B)
	PrepareClose                 func(B)
	SetPreparing                 func(B, bool)
	ImageFilesAsImages           func(B) bool
	IsZero                       func(B) bool
	StartPeerBackend             func(ctx context.Context, id api.PluginID, spec plugin.Spec, builtin bool, p plugin.Plugin, peer plugin.PeerBackend) (B, *fault.Error)
	StartChannelBackend          func(id api.PluginID, spec plugin.Spec, p plugin.Plugin, imageFilesAsImages, live bool) B
	SetBackendPolicyLocked       func(id api.PluginID, p P)
	DeleteBackendPolicyLocked    func(id api.PluginID)
	OnMembershipChangedLocked    func(hasBackend bool)
	OnReplacementPublishedLocked func()
}

// ManagerConfig wires Plugins' lifecycle manager.
type ManagerConfig[B any, P any] struct {
	Runtime         *lifecycle.Lifetime
	Registry        *Registry[B]
	Store           *store.Store
	DataDir         string
	MaxSyncBackends int
	Notify          func(api.PluginID, string)
	Host            BackendHost[B, P]
}

// Manager owns plugin initialization, activation, live start/stop, reload, restart, and replacement.
type Manager[B any, P any] struct {
	rt      *lifecycle.Lifetime
	reg     *Registry[B]
	st      *store.Store
	dataDir string
	maxBack int
	notify  func(api.PluginID, string)
	host    BackendHost[B, P]
}

// NewManager creates a plugin lifecycle manager.
func NewManager[B any, P any](cfg ManagerConfig[B, P]) *Manager[B, P] {
	return &Manager[B, P]{
		rt:      cfg.Runtime,
		reg:     cfg.Registry,
		st:      cfg.Store,
		dataDir: cfg.DataDir,
		maxBack: cfg.MaxSyncBackends,
		notify:  cfg.Notify,
		host:    cfg.Host,
	}
}

// Registry returns the underlying active plugin registry.
func (m *Manager[B, P]) Registry() *Registry[B] { return m.reg }

// Snapshot returns the current active plugin index and ordered slots under Runtime.Lock.
func (m *Manager[B, P]) Snapshot() (map[api.PluginID]plugin.Plugin, Slots[B]) {
	m.rt.Lock()
	defer m.rt.Unlock()
	return m.reg.Index, m.reg.Ordered
}

// SnapshotStrings returns a string-keyed plugin map for performance sampling.
func (m *Manager[B, P]) SnapshotStrings() map[string]plugin.Plugin {
	index, _ := m.Snapshot()
	if len(index) == 0 {
		return nil
	}
	out := make(map[string]plugin.Plugin, len(index))
	for id, p := range index {
		out[string(id)] = p
	}
	return out
}

// EnricherPriority returns 1-based ordering indices for active enricher plugins.
func (m *Manager[B, P]) EnricherPriority() map[api.PluginID]int {
	_, active := m.Snapshot()
	return active.EnricherPriority()
}

// Enrichers returns active enricher handles in configured plugin order.
func (m *Manager[B, P]) Enrichers() []*Enricher {
	_, active := m.Snapshot()
	return active.Enrichers()
}

// FindEnricher returns the active enricher for id, if any.
func (m *Manager[B, P]) FindEnricher(id api.PluginID) *Enricher {
	_, active := m.Snapshot()
	return active.FindEnricher(id)
}

// NotifyObservers forwards an event to the observer chain.
func (m *Manager[B, P]) NotifyObservers(kind string, objectIDs ...string) {
	m.reg.Chain.Notify(kind, objectIDs...)
}

// ReleaseDirsLocked detaches the closed plugin generations before releasing
// their directories. The caller holds both the change lock and runtime lock.
func (m *Manager[B, P]) ReleaseDirsLocked() error {
	closed := m.reg.Ordered
	m.reg.Ordered, m.reg.Index = nil, nil
	return closed.ReleaseDirs()
}

// CloseAll drains observers and closes all active plugins in reverse order.
func (m *Manager[B, P]) CloseAll(ctx context.Context) {
	m.reg.Close(ctx, m.host.PrepareClose)
}

func (m *Manager[B, P]) activate(in *Launch[B]) *Slot[B] {
	slot := m.reg.Activate(in.ID, in.Plugin, in.spec, in.Events, in.OnError == "block_sync", in.actions, in.dir, in.backend)
	in.dir = nil
	if in.hasBack {
		m.host.SetPreparing(slot.Backend, false)
	}
	return slot
}

func (m *Manager[B, P]) publishLocked(list Slots[B]) {
	var index map[api.PluginID]plugin.Plugin
	if len(list) > 0 {
		index = make(map[api.PluginID]plugin.Plugin, len(list))
	}
	backends := slices.Clone(m.host.ExtraBackends)
	for _, in := range list {
		index[in.ID] = in.Plugin
		if !m.host.IsZero(in.Backend) {
			backends = append(backends, in.Backend)
		}
	}
	m.reg.Ordered, m.reg.Index = list, index
	m.host.SetBackendsLocked(backends)
}

func (m *Manager[B, P]) loadOne(ctx context.Context, in *Launch[B], seen map[api.PluginID]bool, backends *int) (unsupported bool, err *fault.Error) {
	if err := m.preparePlugin(in); err != nil {
		return false, err
	}
	if seen[in.ID] {
		return false, InvalidPlugin(in.spec.ID, "listed twice")
	}
	seen[in.ID] = true
	if in.Disabled {
		return false, nil
	}
	if in.spec.TransportKind != "" {
		*backends++
		if err := m.prepareBackend(in, *backends); err != nil {
			return err.Code == api.CodeUnsupported, err
		}
	}
	if err := m.startPlugin(ctx, in, false); err != nil {
		return false, err
	}
	m.reg.Ordered = append(m.reg.Ordered, m.activate(in))
	return false, nil
}

// Load validates, initializes, starts, and activates all configured startup plugins.
func (m *Manager[B, P]) Load(ctx context.Context, list []Launch[B]) *fault.Error {
	defer func() {
		for i := range list {
			list[i].releaseDir()
		}
	}()
	seen := make(map[api.PluginID]bool, len(list))
	backends, unsupported := 0, false
	for i := range list {
		unsup, err := m.loadOne(ctx, &list[i], seen, &backends)
		if unsup {
			unsupported = true
			continue
		}
		if err != nil {
			return err
		}
	}
	if unsupported {
		return fault.New(api.CodeUnsupported, "sync backend plugins are not supported yet")
	}
	for _, in := range m.reg.Ordered {
		if !m.host.IsZero(in.Backend) {
			m.host.RegisterPeerBackend(in.Backend)
		}
	}
	m.publishLocked(m.reg.Ordered)
	return nil
}

func (m *Manager[B, P]) prepareProcess(in *Launch[B], ownsDir bool) *fault.Error {
	if in.Plugin != nil {
		return fault.New(api.CodeInvalidArgument, "set Plugin or Process, not both")
	}
	dir := in.Process.Dir
	if ownsDir {
		if dir != "" {
			return InvalidPlugin(in.spec.ID, "the engine owns a backend's directory")
		}
		var err *fault.Error
		dir, in.dir, err = OpenBackendDir(m.dataDir, in.ID)
		if err != nil {
			return err
		}
	}
	in.openProcess(dir)
	return nil
}

func (m *Manager[B, P]) preparePlugin(in *Launch[B]) *fault.Error {
	if in.Process != nil {
		if err := m.prepareProcess(in, in.enabledBackend()); err != nil {
			return err
		}
	}
	if in.Plugin == nil {
		return fault.New(api.CodeInvalidArgument, "nil plugin")
	}
	if !validOnErrorPolicies[in.OnError] {
		return fault.New(api.CodeInvalidArgument, "unknown on_error policy")
	}
	if err := in.validate(); err != nil {
		return err
	}
	id := string(in.ID)
	if id != in.spec.ID && (in.Process == nil || in.spec.TransportKind == "" || in.Builtin) {
		return InvalidPlugin(id, "distinct instances require an external Go sync backend")
	}
	if !ValidID(id) || strings.HasPrefix(id, "builtin.") && id != in.spec.ID {
		return InvalidPlugin(id, "invalid instance ID")
	}
	return nil
}

func (m *Manager[B, P]) prepareBackend(in *Launch[B], count int) *fault.Error {
	if err := m.bindBackendInstance(string(in.ID), in.spec.ID, in.Config); err != nil {
		return err
	}
	if count > m.maxBack {
		return fault.New(api.CodeLimitExceeded, "too many sync backends are enabled")
	}
	_, canSubmit := in.Plugin.(plugin.SyncBackend)
	if in.peerBackend() == nil && (!canSubmit || in.Process != nil && !in.spec.ExternalChannels) {
		return fault.New(api.CodeUnsupported, "sync backend plugins are not supported yet")
	}
	if _, leaves := in.Plugin.(plugin.ChannelLeaver); in.spec.RemoteRevocation && !leaves {
		return InvalidPlugin(in.spec.ID, "remote revocation needs LeaveChannel")
	}
	if m.host.HasBackendLocked(in.ID) {
		return InvalidPlugin(in.spec.ID, "a sync backend with this ID already exists")
	}
	if in.Process == nil {
		dir, lock, err := OpenBackendDir(m.dataDir, in.ID)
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

func (m *Manager[B, P]) startPlugin(ctx context.Context, in *Launch[B], live bool) (failure *fault.Error) {
	host := HostAdapter{HostNotifier: &HostNotifier{ID: in.ID, Notify: m.notify}}
	initErr := in.Plugin.Init(ctx, host, in.Config)
	defer func() {
		if failure != nil && (live || initErr == nil) {
			_ = in.Plugin.Close(context.WithoutCancel(ctx))
		}
	}()
	if initErr != nil {
		if live {
			return fault.New(api.CodeUnavailable, "plugin initialization failed")
		}
		if re, ok := errors.AsType[*rpc.Error](initErr); ok && in.Builtin && in.spec.TransportKind != "" {
			return InvalidPlugin(in.spec.ID, "Init failed: "+re.Code)
		}
		return InvalidPlugin(in.spec.ID, "Init failed")
	}
	if peer := in.peerBackend(); peer != nil {
		b, berr := m.host.StartPeerBackend(ctx, in.ID, in.spec, in.Builtin, in.Plugin, peer)
		if berr != nil {
			return berr
		}
		in.backend, in.hasBack = b, true
	} else if in.spec.TransportKind != "" {
		in.backend = m.host.StartChannelBackend(in.ID, in.spec, in.Plugin, in.ImageFilesAsImages, live)
		in.hasBack = true
	}
	if err := in.Plugin.Start(ctx); err != nil {
		if live {
			return fault.New(api.CodeUnavailable, "plugin startup failed")
		}
		return InvalidPlugin(in.spec.ID, "Start failed")
	}
	return nil
}

func (m *Manager[B, P]) bindBackendInstance(id, implementation string, cfg plugin.Config) *fault.Error {
	binding, err := BackendInstanceBinding(id, implementation, cfg)
	if err != nil {
		return err
	}
	return m.bindBackendInstances([]store.BackendInstance{binding})
}

func (m *Manager[B, P]) bindBackendInstances(bindings []store.BackendInstance) *fault.Error {
	if err := m.st.BindBackendInstances(bindings); err != nil {
		if errors.Is(err, store.ErrDeviceConflict) {
			return fault.New(api.CodeConflict, "backend implementation changed; create a new instance")
		}
		return fault.New(api.CodeUnavailable, "cannot bind backend configuration")
	}
	return nil
}

// ReloadLuaPlugin rebuilds a Lua plugin from source at a callback boundary.
func (m *Manager[B, P]) ReloadLuaPlugin(ctx context.Context, id api.PluginID, source string) error {
	return m.reloadLua(ctx, id, source, nil, nil)
}

// ConfigureLuaPlugin replaces a Lua plugin with cfg before committing host settings.
func (m *Manager[B, P]) ConfigureLuaPlugin(ctx context.Context, id api.PluginID, cfg plugin.Config, commit func() error) error {
	if commit == nil {
		return fault.New(api.CodeInvalidArgument, "configuration commit is required")
	}
	return m.reloadLua(ctx, id, "", cfg, commit)
}

func (m *Manager[B, P]) reloadLua(ctx context.Context, id api.PluginID, source string, cfg plugin.Config, commit func() error) error {
	release, gerr := m.rt.Admit(ctx, lifecycle.AdmitConfigMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	_, order := m.Snapshot()
	return ReloadLua(ctx, order, id, source, cfg, commit)
}

// RestartPlugin restarts an unavailable out-of-process plugin.
func (m *Manager[B, P]) RestartPlugin(ctx context.Context, id api.PluginID) error {
	release, gerr := m.enterChange(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	instances, _ := m.Snapshot()
	return Restart(ctx, instances, id)
}

func (m *Manager[B, P]) enterChange(ctx context.Context) (func(), *fault.Error) {
	m.reg.Changes.Lock()
	release, err := m.rt.Admit(ctx, lifecycle.AdmitConfigMutate)
	if err != nil {
		m.reg.Changes.Unlock()
		return nil, err
	}
	return func() { release(); m.reg.Changes.Unlock() }, nil
}

func (m *Manager[B, P]) editablePlugins() (Slots[B], *fault.Error) {
	m.rt.Lock()
	defer m.rt.Unlock()
	if !m.rt.CanEditPlugins() {
		return nil, fault.New(api.CodeInvalidState, "the engine is not running")
	}
	return m.reg.Ordered, nil
}
