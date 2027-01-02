// Package host assembles Engine, local configuration and the UI-free socket service.
package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/uniclipboard/unic/app/service/internal/luascripts"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/engine/extapi"
	"github.com/uniclipboard/unic/internal/idleheap"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/pluginlifetime"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
	"github.com/uniclipboard/unic/internal/session"
	"github.com/uniclipboard/unic/internal/tcnet"
	"github.com/uniclipboard/unic/plugin"
)

type desktop interface {
	Read(context.Context) (clip.Snapshot, error)
	Send(context.Context, clip.Snapshot) error
	UseHistory(context.Context, engineapi.HistoryID) error
	CopyHistoryImage(context.Context, engineapi.HistoryID) error
	RestoreHistory(context.Context, engineapi.HistoryID, string) (engineapi.RestoreSyncResult, error)
}

// Options configure a Node.
type Options struct {
	Dir      string          // the state directory (database, identity)
	Settings *config.Manager // the configuration file; edits reach the engine at once
	Logf     func(string, ...any)
	// Transport replaces the network of the built-in tailcat backend (tests);
	// nil uses the tailcat transport.
	Transport session.Transport
	// Plugins are extra plugin instances, e.g. sync backends with external
	// channels, assembled by the program next to the built-in ones.
	Plugins []engineapi.PluginInstance
	// Audit overrides local audit bounds for embedded or test hosts. The
	// production daemon uses the profile setting when nil.
	Audit *engineapi.AuditOptions
	// LuaDir holds installed Lua plugins; the ones listed in the
	// configuration's plugins.lua run, and edits to their scripts are applied
	// while the node runs. Empty: no Lua plugins.
	LuaDir string
	// Observability supplies host-only test intervals or controlled credentials.
	Observability observability.Options
	// ServiceInfo reports the live service generation and mode from unicd.
	// When nil (in-process tests), Open synthesizes a standalone generation.
	ServiceInfo func() servicelifecycle.Instance
}

// Node owns Engine, local sessions and configuration. It implements
// api.Backend.
type Node struct {
	peer          *tailcat.Plugin
	diagnostics   *observability.Controller
	e             *engine.Engine
	cfg           *config.Manager
	cloudRelay    *cloudRelayController
	hub           hub
	clip          desktop
	adapter       adapterState
	submissions   submissionState
	transfers     transferState
	cue           cueState
	runCtx        context.Context
	logf          func(string, ...any)
	customReceive bool
	receiveInbox  string
	customNet     bool
	wake          wakeState
	serviceInfo   func() servicelifecycle.Instance

	heapActivity   idleheap.Activity
	auditOverride  bool
	heapAuditReads atomic.Int32

	external extapi.Service

	dataDir          string
	luaDir           string
	pluginMu         sync.Mutex
	retirePlugins    pluginlifetime.Retire
	pluginIcons      map[string][]byte // validated PNGs for immutable installation versions
	runningPluginsMu sync.RWMutex      // configuration callbacks also read runningPlugins
	runningPlugins   map[string]luascripts.Script
	pluginRevisions  map[string]string
	lua              map[string]luascripts.Script // as running, by plugin ID
	luaWatcher       *fsnotify.Watcher            // guarded by pluginMu

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// Open creates the engine for the state directory. It does not touch the
// network; Start does.
func Open(ctx context.Context, o Options) (*Node, error) {
	c := o.Settings.Current()
	// The host assembles the built-in backend explicitly.
	peer := tailcat.NewWithOptions(tcnet.Options{DERPMapURL: c.Sync.DERPMapURL})
	if o.Transport != nil {
		peer = tailcat.NewOn(o.Transport)
	}
	receive, err := configureReceiveDestination(c.Storage.Inbox, o.Dir)
	if err != nil {
		return nil, err
	}
	obsOpts := o.Observability
	obsOpts.Dir = o.Dir
	obsOpts.Config = c.Observability()
	if o.Logf != nil {
		obsOpts.LocalOutput = func(record []byte) { o.Logf("%s", record) }
	}
	// Install the notification after Node exists. Its hub is allocated before
	// Engine.New, so diagnostics may report initialization without a GUI.
	serviceInfo := o.ServiceInfo
	if serviceInfo == nil {
		dir := o.Dir
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		if canon, err := paths.EvalSymlinks(dir); err == nil {
			dir = canon
		}
		defaultInst := servicelifecycle.Instance{
			ID:        randomID() + randomID()[:8],
			PID:       os.Getpid(),
			Directory: dir,
			Mode:      servicelifecycle.ModeStandalone,
		}
		serviceInfo = func() servicelifecycle.Instance { return defaultInst }
	}
	n := &Node{peer: peer, cfg: o.Settings, dataDir: o.Dir, customNet: o.Transport != nil, serviceInfo: serviceInfo}
	n.cloudRelay = newCloudRelayController(n, o.Dir, o.Settings)
	obsOpts.Changed = func() { n.hub.emit(api.Event{Kind: "diagnostics"}) }
	obsOpts.CLITemporary = serviceInfo().Mode == servicelifecycle.ModeCLITemporary
	diagnostics := observability.New(obsOpts)
	n.diagnostics = diagnostics
	peer.Observe(diagnostics)
	opened := false
	defer func() {
		if !opened {
			diagnostics.Close(context.Background())
		}
	}()
	n.auditOverride = o.Audit != nil
	if o.Audit == nil && c.Audit.Enabled {
		o.Audit = &engineapi.AuditOptions{Enabled: true}
	}
	opts := engine.Options{
		Logger: diagnostics.Logger(), Diagnostics: diagnostics.Record, ProductEvents: diagnostics.ProductEvent, Tracer: diagnostics,
		DataDir:                o.Dir,
		Audit:                  o.Audit,
		CacheDir:               filepath.Join(o.Dir, "inbox", "file-cache"),
		StoreReceivedFile:      receive.file,
		StoreReceivedDirectory: receive.directory,
		LANDirectDestination:   receive.lan,
		DeferFileCleanup:       false,
		Settings:               toSettings(c),
		RelayAuth:              n.cloudRelay,
		LocalDeviceInfo:        localDeviceInfo(),
		HostCapabilities: engineapi.HostCapabilities{
			Observe: engineapi.AbilityUnavailable, Apply: engineapi.AbilityUnavailable,
		},
		// History remembers files by path; they are never copied.
		ResolveFileRef: resolveDesktopFile,
		CueEnabled:     func() bool { return n.cfg.Current().Desktop.Cue.EnabledOrDefault() },
		OnCueMatch:     n.onCueMatch,
	}
	if c.PluginEnabled(string(engineapi.BackendTailcat)) {
		opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{Plugin: peer, Builtin: true})
	}
	if c.PluginEnabled(builtinsecurity.ID) {
		onError, _ := c.ProcessorSettings(builtinsecurity.ID)
		settings := c.Plugins.Instances[builtinsecurity.ID]
		var secCfg builtinsecurity.Settings
		if settings.Security != nil {
			secCfg = *settings.Security
		}
		guard, err := builtinsecurity.New(secCfg)
		if err != nil {
			return nil, err
		}
		opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{Plugin: guard, Builtin: true, OnError: onError})
	}
	if c.PluginEnabled(builtinclassify.ID) {
		onError, _ := c.ProcessorSettings(builtinclassify.ID)
		settings := c.Plugins.Instances[builtinclassify.ID]
		classifier, err := builtinclassify.New(settings.Rules, settings.DisabledDefaultTags, settings.EnabledOptionalTags...)
		if err != nil {
			return nil, err
		}
		opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{Plugin: classifier, OnError: onError})
	}
	if c.PluginEnabled(builtinpreview.ID) {
		settings := c.Plugins.Instances[builtinpreview.ID]
		var previewCfg builtinpreview.Settings
		if settings.Preview != nil {
			previewCfg = *settings.Preview
		}
		previewer, err := builtinpreview.New(previewCfg)
		if err != nil {
			return nil, err
		}
		opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{Plugin: previewer, Builtin: true})
	}
	if c.PluginEnabled(builtinexport.ID) {
		opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{Plugin: builtinexport.New(), Builtin: true})
	}
	opts.Plugins = append(opts.Plugins, o.Plugins...)
	if o.LuaDir != "" {
		endDiscover := observability.StartupPhase(ctx, "host_plugins_discover")
		enabled := c.ExternalPlugins()
		var implementations []string
		for _, id := range enabled {
			if impl := c.PluginImplementation(id); !slices.Contains(implementations, impl) {
				implementations = append(implementations, impl)
			}
		}
		specs, loaded, err := luascripts.SpecsForHost(o.LuaDir, implementations, c.ProcessorSettings, n.pluginHost())
		if err != nil {
			endDiscover(err)
			return nil, err
		}
		opts.LuaPlugins = specs
		opts.PluginOrder = slices.DeleteFunc(slices.Clone(c.Plugins.Lua), func(id string) bool {
			return slices.Contains(c.Plugins.Order, id)
		})
		opts.PluginOrder = append(opts.PluginOrder, c.Plugins.Order...)
		n.runningPlugins = make(map[string]luascripts.Script)
		n.lua = make(map[string]luascripts.Script)
		for _, spec := range specs {
			s := loaded[spec.ID].ForInstance(spec.ID)
			n.lua[spec.ID] = s
			n.runningPlugins[spec.ID] = s
		}
		for _, id := range enabled {
			s, compatible := loaded[c.PluginImplementation(id)]
			if !compatible {
				// Quarantined instances have no Engine backend. Keep their disk settings.
				delete(opts.Settings.BackendPolicies, engineapi.PluginID(id))
				continue
			}
			if id != s.Manifest.ID && (s.Manifest.Kind != "go" || !slices.Contains(s.Manifest.Capabilities, plugin.CapSyncBackend)) {
				err := errors.New("distinct instances require an external Go sync backend")
				endDiscover(err)
				return nil, err
			}
			if s.Manifest.Kind == "lua" {
				continue
			}
			s = s.ForInstance(id)
			onError, raw := c.ProcessorSettings(id)
			values, err := s.RuntimeConfig(o.LuaDir, raw)
			if luascripts.MissingRequiredSettings(err) {
				continue
			}
			if err != nil {
				endDiscover(err)
				return nil, fmt.Errorf("plugin %q: %w", id, err)
			}
			spec := s.Manifest.PluginSpec()
			pp := &engineapi.PluginProcess{Path: s.Executable(), SHA256: s.BinarySHA256, Spec: spec}
			if !slices.Contains(spec.Capabilities, plugin.CapSyncBackend) {
				pp.Dir = filepath.Join(o.Dir, "plugins", "data", id)
				if err := os.MkdirAll(pp.Dir, 0700); err != nil {
					endDiscover(err)
					return nil, err
				}
			}
			opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{ID: engineapi.PluginID(id), Process: pp, Config: values, OnError: onError, Events: s.Manifest.Events, ImageFilesAsImages: s.Manifest.ImageFilesAsImages})
			n.runningPlugins[id] = s
		}
		endDiscover(nil)
	}
	if serviceInfo().Mode == servicelifecycle.ModeDesktop {
		ctx = pluginlifetime.Capture(ctx, &n.retirePlugins)
	}
	e, err := engine.New(ctx, opts)
	if err != nil {
		return nil, err
	}
	diagnostics.SetSyncCollector(peer.Collect)
	if serviceInfo().Mode != servicelifecycle.ModeCLITemporary {
		diagnostics.SetResourceCollector(newServiceResourceCollector(obsOpts.MetricsInterval))
	}
	n.e = e
	n.external.Dir = o.Dir
	if err := recoverDirectoryStages(o.Dir); err != nil {
		_ = e.Close(context.Background())
		return nil, err
	}
	n.pluginRevisions = make(map[string]string)
	for id, s := range n.runningPlugins {
		if s.Schema != nil {
			n.pluginRevisions[id], _, _ = s.ReadSettings(o.LuaDir)
		}
	}
	n.cfg = o.Settings
	n.logf = func(string, ...any) { diagnostics.Logger().Error("host.failed", "code", "internal") }
	n.luaDir = o.LuaDir
	n.customReceive = receive.file != nil
	n.receiveInbox = receive.path
	opened = true
	n.adapter.init(n)
	n.clip = &remoteDesktop{n: n}
	return n, nil
}

// toSettings maps the configuration file to engine settings. Environment
// overrides for the pairing code and hybrid relay services are read here,
// not in the engine.
func toSettings(c config.Config) engine.Settings {
	s := c.Settings()
	if s.RendezvousURL == "" {
		s.RendezvousURL = os.Getenv("UNIC_RENDEZVOUS_URL")
	}
	if s.Sync.Relay.URL == "" {
		if u := strings.TrimSpace(os.Getenv("UNIC_RELAY_URL")); u != "" {
			s.Sync.Relay.URL = u
		}
	}
	if s.Sync.Relay.AccessKey == "" {
		if k := strings.TrimSpace(os.Getenv("UNIC_RELAY_ACCESS_KEY")); k != "" {
			s.Sync.Relay.AccessKey = k
		}
	}
	return s
}

// Start brings up networking and local state/event maintenance.
func (n *Node) Start(ctx context.Context) error {
	if n.cloudRelay != nil {
		n.cloudRelay.reconcileSync(ctx, true)
		if err := n.pushSettings(ctx); err != nil {
			return err
		}
	}
	if err := n.e.Start(ctx); err != nil {
		return err
	}
	for id, s := range n.runningPlugins {
		n.ensureDefaultChannel(ctx, id, s)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	n.runCtx = runCtx
	n.external.Attach(runCtx, n.e, n)
	n.diagnostics.StartProduct("cli")
	if n.luaDir != "" {
		if err := luascripts.Prune(n.luaDir, n.runningPlugins); err != nil {
			n.logf("plugin installation cleanup failed")
		}
	}
	n.wg.Add(4)
	n.startIdleHeapRelease(runCtx)
	if n.luaDir != "" && len(n.lua) > 0 {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.watchLua(runCtx) }()
	}

	go func() { defer n.wg.Done(); n.pumpEvents(runCtx) }()
	go func() { defer n.wg.Done(); n.adapter.watch(runCtx) }()
	go func() { defer n.wg.Done(); n.cloudRelay.watchSessionFile(runCtx) }()
	go func() { defer n.wg.Done(); n.cloudRelay.runRotationLoop(runCtx) }()
	if runner, ok := n.clip.(interface{ Run(context.Context) }); ok {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); runner.Run(runCtx) }()
	}
	if !n.customNet {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.watchHostWake(runCtx) }()
	}
	return nil
}

// Close stops everything and releases the state directory.
func (n *Node) Close(ctx context.Context) error {
	n.external.Close()
	n.peer.ExpectStop()
	n.wake.stop()
	if n.cancel != nil {
		n.cancel()
	}
	n.submissions.close()
	n.cue.close()
	n.wg.Wait()
	n.adapter.close()
	err := n.e.Close(ctx)
	n.diagnostics.Close(context.Background())
	return err
}

// Engine exposes the engine, for tests.
func (n *Node) Engine() *engine.Engine { return n.e }

// ConfigChanged is called when the configuration file was reloaded (err is why
// it was rejected, if it was): the engine gets the new settings and
// subscribers are told.
func (n *Node) ConfigChanged(err error) {
	info := ""
	if err != nil {
		n.diagnostics.Logger().Warn("config.rejected")
		info = "configuration rejected"
	} else if uerr := n.applyConfiguration(); uerr != nil {
		n.cfg.ApplyFailed(uerr)
		n.logf("settings not applied: %v", asCode(uerr))
		info = "settings could not be applied"
	}
	if info == "" {
		n.cfg.ApplyFailed(nil)
	}
	n.hub.emit(api.Event{Kind: "config", Info: info})
}

func (n *Node) pushSettings(ctx context.Context) error {
	for i := 0; i < 5; i++ {
		configured := n.cfg.Current()
		want := toSettings(configured)
		if n.cloudRelay != nil {
			n.cloudRelay.applyRelayGuard(configured, &want)
		}
		st, err := n.e.GetState(ctx)
		if err != nil {
			return err
		}
		// Assembly changes apply after restart. Policies still target the running
		// instances, including a backend whose disable is pending restart.
		policies := make(map[engineapi.PluginID]engineapi.BackendSyncPolicy)
		for id := range st.Settings.Value.BackendPolicies {
			policies[id] = configured.BackendPolicy(string(id))
		}
		if !n.validBackendPolicies(configured.Settings().BackendPolicies) {
			return errors.New("standard sync settings require a sync backend")
		}
		want.BackendPolicies = policies
		if reflect.DeepEqual(st.Settings.Value, want) {
			if !want.Sync.Relay.Enabled {
				n.e.NotifyRelayAuthChanged()
			}
			return nil
		}
		_, err = n.e.UpdateSettings(ctx, engine.UpdateSettingsRequest{ExpectedRevision: st.Settings.Revision, Value: want})
		var ee *engine.Error
		if !errors.As(err, &ee) || ee.Code != engineapi.CodeConflict {
			return err
		}
	}
	return errors.New("settings keep changing")
}

func (n *Node) validBackendPolicies(policies map[engineapi.PluginID]engineapi.BackendSyncPolicy) bool {
	n.runningPluginsMu.RLock()
	defer n.runningPluginsMu.RUnlock()
	for id := range policies {
		if s, ok := n.runningPlugins[string(id)]; ok && !slices.Contains(s.Manifest.Capabilities, plugin.CapSyncBackend) {
			return false
		}
	}
	return true
}

// ---- helpers ----

func randID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// asCode is the error's stable code, for logs: its text may name things.
func asCode(err error) string {
	var ee *engine.Error
	if errors.As(err, &ee) {
		return string(ee.Code)
	}
	return "error"
}

func (n *Node) peerName(ctx context.Context, id engineapi.DeviceID) string {
	if d, err := n.e.GetDevice(ctx, string(id)); err == nil {
		return d.DisplayName()
	}
	return ""
}

// ---- api.Backend ----
//
// The daemon API still speaks of peers and pending requests. They are views of
// the engine's unified device list: a peer is a trusted device with an
// authorized path, a pending request is anything still waiting for the user.

func deviceConnected(d engineapi.Device) bool {
	for _, b := range d.Bindings {
		if b.Connection == engineapi.Connected {
			return true
		}
	}
	return false
}

func devicePeer(d engineapi.Device) bool { return d.Trust == engineapi.DeviceTrustTrusted }

func devicePending(d engineapi.Device) bool {
	if d.Trust == engineapi.DeviceTrustPending || d.LANRequestID != "" {
		return true
	}
	for _, b := range d.Bindings {
		if b.State == engineapi.BindingPending {
			return true
		}
	}
	return false
}

func localDeviceInfo() engineapi.DeviceInfo {
	switch runtime.GOOS {
	case "windows":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSWindows}
	case "darwin":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}
	case "linux":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux}
	default:
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindUnknown, OS: engineapi.DeviceOSUnknown}
	}
}

func apiPeer(d engineapi.Device) api.PeerStatus {
	var last int64
	for _, b := range d.Bindings {
		if b.LastActiveMs > last {
			last = b.LastActiveMs
		}
	}
	var info *engineapi.DeviceInfo
	if d.Info != nil {
		cp := *d.Info
		info = &cp
	}
	return api.PeerStatus{
		LANRearmID:        d.LANRearmID,
		Bindings:          slices.Clone(d.Bindings),
		ID:                d.ID,
		Name:              d.DisplayName(),
		UserName:          d.Name,
		ReportedName:      d.ReportedName,
		Fingerprint:       d.Fingerprint,
		DeviceInfo:        info,
		SyncCompatibility: d.SyncCompatibility,
		Connected:         deviceConnected(d),
		LastSeen:          last / 1000,
		Revision:          d.Revision,
	}
}

func apiChannel(c engineapi.Channel) api.PeerStatus {
	return api.PeerStatus{
		ID:               c.ID,
		Name:             c.DisplayName(),
		UserName:         c.Name,
		ReportedName:     c.ReportedName,
		LastSeen:         c.LastActiveMs / 1000,
		Kind:             "external",
		BackendID:        string(c.BackendID),
		Enabled:          c.Enabled,
		AutoApply:        c.AutoApply,
		RemoteRevocation: c.RemoteRevocation,
		Revision:         c.Revision,
		LastError:        c.LastError,
	}
}

func (n *Node) channelName(ctx context.Context, id string) string {
	if c, err := n.e.GetChannel(ctx, id); err == nil {
		return c.DisplayName()
	}
	return ""
}

func (n *Node) PairChannel(ctx context.Context, req api.ChannelPairRequest) (api.PeerStatus, error) {
	c, err := n.e.PairChannel(ctx, engineapi.PairChannelRequest{BackendID: engineapi.PluginID(req.BackendID), Code: req.Code})
	if err != nil {
		return api.PeerStatus{}, apiErr(err, false)
	}
	return apiChannel(c), nil
}

func (n *Node) AddChannel(ctx context.Context, in api.ChannelAdd) (api.PeerStatus, error) {
	c, err := n.e.AddChannel(ctx, engineapi.AddChannelRequest{
		BackendID: engineapi.PluginID(in.BackendID), RemoteContext: []byte("local:" + in.Name),
		ReportedName: in.Name,
	})
	if err != nil {
		return api.PeerStatus{}, apiErr0(err)
	}
	return apiChannel(c), nil
}

func (n *Node) UpdateChannel(ctx context.Context, id string, u api.ChannelUpdate) (api.PeerStatus, error) {
	rev := u.Revision
	var c engineapi.Channel
	var err error
	// Each change bumps the revision, so chain the results.
	if u.Name != nil {
		if c, err = n.e.RenameChannel(ctx, engineapi.RenameChannelRequest{ID: id, ExpectedRevision: rev, Name: *u.Name}); err != nil {
			return api.PeerStatus{}, apiErr(err, false)
		}
		rev = c.Revision
	}
	if u.Enabled != nil {
		if c, err = n.e.SetChannelEnabled(ctx, engineapi.SetChannelEnabledRequest{ID: id, ExpectedRevision: rev, Enabled: *u.Enabled}); err != nil {
			return api.PeerStatus{}, apiErr(err, false)
		}
		rev = c.Revision
	}
	if u.AutoApply != nil {
		if c, err = n.e.SetChannelAutoApply(ctx, engineapi.SetChannelAutoApplyRequest{ID: id, ExpectedRevision: rev, AutoApply: *u.AutoApply}); err != nil {
			return api.PeerStatus{}, apiErr(err, false)
		}
	}
	if u.Name == nil && u.Enabled == nil && u.AutoApply == nil {
		return api.PeerStatus{}, &api.Error{Message: "nothing to change", Status: 400}
	}
	return apiChannel(c), nil
}

func (n *Node) RemoveChannel(ctx context.Context, id string, revision int64) error {
	return apiErr0(n.e.RemoveChannel(ctx, engineapi.RemoveChannelRequest{ID: id, ExpectedRevision: revision}))
}

func apiPending(d engineapi.Device) api.PendingPeer {
	byTicket := false
	for _, b := range d.Bindings {
		byTicket = byTicket || b.Ticket
	}
	out := api.PendingPeer{LANRequestID: d.LANRequestID, LANRequestSent: d.LANRequestSent, LANRequestRestore: d.LANRequestRestore, LANRequestAutomatic: d.LANRequestAutomatic, LANRequestExpiresMS: d.LANRequestExpiresMS, Trusted: d.Trust == engineapi.DeviceTrustTrusted, Paths: slices.Clone(d.Bindings), ID: d.ID, Name: d.DisplayName(), ByCode: byTicket, Fingerprint: d.Fingerprint, Time: d.UpdatedMs / 1000, Revision: d.Revision, Bindings: []api.BindingApproval{}}
	for _, b := range d.Bindings {
		if (!d.LANRequestAutomatic && b.State == engineapi.BindingPending) || (d.LANRequestID != "" && b.InstanceID == engineapi.LANInstance) {
			out.Bindings = append(out.Bindings, api.BindingApproval{ID: b.ID, Revision: b.Revision})
		}
	}
	return out
}

// apiErr maps an engine error to the HTTP status and reason the API has always
// used. viaCode selects the pairing code service's classification.
func apiErr(err error, viaCode bool) error {
	var ee *engine.Error
	if !errors.As(err, &ee) {
		return &api.Error{Message: "internal error", Status: 500}
	}
	e := &api.Error{Message: ee.Message, Status: 502, Reason: string(ee.Code)}
	switch ee.Code {
	case engineapi.CodeIncomplete:
		e.Status, e.Reason = 400, "incomplete"
	case engineapi.CodeInvalid:
		e.Status, e.Reason = 400, "invalid"
	case engineapi.CodeExpired:
		e.Status, e.Reason = 404, "expired"
	case engineapi.CodeRateLimited:
		e.Status, e.Reason = 429, "rate-limited"
	case engineapi.CodeUnavailable:
		e.Status = 503
		if viaCode {
			e.Status, e.Reason = 503, "unavailable"
		}
	case engineapi.CodeInvalidArgument:
		e.Status = 400
	case engineapi.CodeUnsupported:
		e.Status = 501
	case engineapi.CodePermissionDenied:
		e.Status = 403
	case engineapi.CodeInUse:
		e.Status = 409
	case engineapi.CodeResourceExhausted:
		e.Status = 429
	case engineapi.CodeResourceExpired:
		e.Status = 410
	case engineapi.CodeSourceChanged:
		e.Status = 409
	case engineapi.CodeTimeout:
		e.Status = 504
	case engineapi.CodeNotFound:
		e.Status = 404
	case engineapi.CodeConflict, engineapi.CodeIdentityMismatch:
		e.Status = 409
	case engineapi.CodeInvalidState, engineapi.CodeSuspended, engineapi.CodeClosed:
		e.Status = 503
	}
	return e
}

func (n *Node) Status(ctx context.Context) (api.Status, error) {
	st, err := n.e.GetState(ctx)
	if err != nil {
		return api.Status{}, apiErr(err, false)
	}
	out := api.Status{ID: string(st.Self.ID), Name: st.Self.Name, Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}}
	ps, err := n.e.ListPeers(ctx) // devices and external channels, one list
	if err != nil {
		return api.Status{}, apiErr(err, false)
	}
	for _, p := range ps {
		switch {
		case p.Channel != nil:
			out.Peers = append(out.Peers, apiChannel(*p.Channel))
		case p.Device != nil && devicePeer(*p.Device):
			out.Peers = append(out.Peers, apiPeer(*p.Device))
		}
		if p.Device != nil && devicePending(*p.Device) {
			out.Pending = append(out.Pending, apiPending(*p.Device))
		}
	}
	return out, nil
}

// await waits for a pairing operation and turns its result into the reply.
func (n *Node) await(ctx context.Context, id engineapi.OperationID, viaCode bool) (api.PairResult, error) {
	for {
		op, err := n.e.GetOperation(ctx, id)
		if err != nil {
			return api.PairResult{}, apiErr(err, viaCode)
		}
		if op.Done() {
			if op.Phase == engineapi.PhaseFailed {
				return api.PairResult{}, apiErr(op.Error, viaCode)
			}
			res := api.PairResult{Awaiting: op.Pairing.AwaitingRemoteApproval, Fingerprint: op.Pairing.Fingerprint}
			res.ID, res.Name, res.Connected = string(op.Pairing.PeerID), n.peerName(ctx, op.Pairing.PeerID), !res.Awaiting
			return res, nil
		}
		select {
		case <-ctx.Done():
			return api.PairResult{}, apiErr(ctxError(ctx.Err()), viaCode)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func ctxError(err error) error {
	return &engine.Error{Code: engineapi.CodeTimeout, Message: "the operation timed out"}
}

func (n *Node) Pair(ctx context.Context, addr string) (api.PairResult, error) {
	return n.PairVia(ctx, addr, "")
}
func (n *Node) PairVia(ctx context.Context, addr, backend string) (api.PairResult, error) {
	id, err := n.e.JoinByTicket(ctx, engineapi.JoinTicketRequest{BackendID: engineapi.PluginID(backend), RequestID: engineapi.RequestID("pair-" + randID()), Ticket: addr})
	if err != nil {
		return api.PairResult{}, apiErr(err, false)
	}
	return n.await(ctx, id, false)
}

func (n *Node) Join(ctx context.Context, code string) (api.PairResult, error) {
	return n.JoinVia(ctx, code, "")
}
func (n *Node) JoinVia(ctx context.Context, code, backend string) (api.PairResult, error) {
	id, err := n.e.JoinByCode(ctx, engineapi.JoinRequest{BackendID: engineapi.PluginID(backend), RequestID: engineapi.RequestID("join-" + randID()), Code: code})
	if err != nil {
		return api.PairResult{}, apiErr(err, true)
	}
	return n.await(ctx, id, true)
}

func (n *Node) Code(ctx context.Context) (api.Code, bool, error) {
	c, ok, err := n.e.GetPairingCode(ctx)
	if err != nil || !ok {
		return api.Code{}, false, apiErr(err, true)
	}
	return api.Code{Code: c.Code, ExpiresAtMs: c.ExpiresAtMs}, true, nil
}

func (n *Node) NewCode(ctx context.Context) (api.Code, error) {
	return n.NewCodeVia(ctx, string(engineapi.BackendTailcat))
}

func (n *Node) NewCodeVia(ctx context.Context, backend string) (api.Code, error) {
	if backend == "" {
		backend = string(engineapi.BackendTailcat)
	}
	c, err := n.e.CreatePairingCodeVia(ctx, engineapi.PluginID(backend))
	if err != nil {
		return api.Code{}, apiErr(err, true)
	}
	return api.Code{Code: c.Code, ExpiresAtMs: c.ExpiresAtMs}, nil
}

func (n *Node) CancelCode(ctx context.Context) error {
	return apiErr0(n.e.CancelPairingCode(ctx))
}

func apiErr0(err error) error {
	if err == nil {
		return nil
	}
	return apiErr(err, false)
}

func (n *Node) Nearby(ctx context.Context, req engineapi.NearbyRequest) (engineapi.NearbyState, error) {
	state, err := n.e.Nearby(ctx, req)
	if err != nil {
		return engineapi.NearbyState{}, apiErr(err, false)
	}
	return state, nil
}

func (n *Node) Pending(ctx context.Context) ([]api.PendingPeer, error) {
	ds, err := n.e.ListDevices(ctx)
	if err != nil {
		return nil, apiErr(err, false)
	}
	out := make([]api.PendingPeer, 0, len(ds))
	for _, d := range ds {
		if devicePending(d) {
			out = append(out, apiPending(d))
		}
	}
	return out, nil
}

// ExportTicket is an explicit request for a secret pairing ticket.
func (n *Node) ExportTicket(ctx context.Context) (string, error) {
	return n.ExportTicketVia(ctx, string(engineapi.BackendTailcat))
}

func (n *Node) ExportTicketVia(ctx context.Context, backend string) (string, error) {
	if backend == "" {
		backend = string(engineapi.BackendTailcat)
	}
	t, err := n.e.ExportPairingTicketVia(ctx, engineapi.PluginID(backend))
	if err != nil {
		return "", apiErr(err, false)
	}
	return t.Ticket, nil
}

func (n *Node) Approve(ctx context.Context, id string, approval api.Approval) (api.PeerStatus, error) {
	req := engineapi.ApproveDeviceRequest{ID: id, PairingScope: approval.PairingScope, ExpectedRevision: approval.Revision, ExpectedFingerprint: approval.Fingerprint}
	for _, b := range approval.Bindings {
		req.Bindings = append(req.Bindings, engineapi.BindingRequest{ID: b.ID, ExpectedRevision: b.Revision})
	}
	if approval.LANRequestID != "" || approval.LANAction != "" {
		if !approval.Valid() {
			return api.PeerStatus{}, &api.Error{Status: 400, Message: "invalid LAN decision"}
		}
		if err := n.e.DecideLAN(ctx, engineapi.LANDecision{RequestID: approval.LANRequestID, Action: approval.LANAction, Approval: req}); err != nil {
			return api.PeerStatus{}, apiErr(err, false)
		}
		return api.PeerStatus{ID: id, Revision: req.ExpectedRevision}, nil
	}
	d, err := n.e.ApproveDevice(ctx, req)
	if err != nil {
		return api.PeerStatus{}, apiErr(err, false)
	}
	return apiPeer(d), nil
}

func (n *Node) Candidates(ctx context.Context) ([]api.Candidate, error) {
	cs, err := n.e.ListCandidates(ctx)
	if err != nil {
		return nil, apiErr(err, false)
	}
	out := make([]api.Candidate, len(cs))
	for i, c := range cs {
		by := make([]string, len(c.Introducers))
		for j, in := range c.Introducers {
			by[j] = in.Name
		}
		out[i] = api.Candidate{ID: c.DeviceID, BackendID: string(c.BackendID), Name: c.Name, IntroducedBy: by, LastSeen: c.LastSeenMs / 1000,
			Ignored: c.Ignored, Requested: c.Requested, RequestedUntilMs: c.RequestedUntilMs}
	}
	return out, nil
}

func (n *Node) PairCandidate(ctx context.Context, id, backendID string) (api.PairResult, error) {
	op, err := n.e.PairCandidate(ctx, engineapi.PairCandidateRequest{RequestID: engineapi.RequestID("cand-" + randID()), DeviceID: id, BackendID: engineapi.PluginID(backendID)})
	if err != nil {
		return api.PairResult{}, apiErr(err, false)
	}
	return n.await(ctx, op, false)
}

func (n *Node) IgnoreCandidate(ctx context.Context, id string, ignored bool) error {
	return apiErr0(n.e.IgnoreCandidate(ctx, id, ignored))
}

func (n *Node) Reject(ctx context.Context, id string) error {
	d, err := n.e.GetDevice(ctx, id)
	if err != nil {
		return apiErr(err, false)
	}
	if d.LANRequestID != "" || d.Trust == engineapi.DeviceTrustTrusted {
		return &api.Error{Status: 409, Message: "reject the displayed request by revision"}
	}
	return n.UnpairAt(ctx, id, d.Revision)
}

func (n *Node) ReconnectPeer(ctx context.Context, id string, revision int64) (api.PeerStatus, error) {
	d, err := n.e.ReconnectDevice(ctx, id, revision)
	if err != nil {
		return api.PeerStatus{}, apiErr(err, false)
	}
	return apiPeer(d), nil
}

func (n *Node) RenamePeer(ctx context.Context, id string, in api.PeerRename) (api.PeerStatus, error) {
	d, err := n.e.RenameDevice(ctx, engineapi.RenameDeviceRequest{ID: id, ExpectedRevision: in.Revision, Name: in.Name})
	if err != nil {
		return api.PeerStatus{}, apiErr(err, false)
	}
	return apiPeer(d), nil
}

func (n *Node) Unpair(ctx context.Context, id string) error {
	d, err := n.e.GetDevice(ctx, id)
	if err != nil {
		return apiErr(err, false)
	}
	return apiErr0(n.e.UnpairDevice(ctx, engineapi.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}))
}

func (n *Node) UnpairAt(ctx context.Context, id string, revision int64) error {
	return apiErr0(n.e.UnpairDevice(ctx, engineapi.UnpairDeviceRequest{ID: id, ExpectedRevision: revision}))
}

func (n *Node) Clipboard(ctx context.Context) (api.ClipboardView, error) {
	s, err := n.clip.Read(ctx)
	if err != nil {
		return api.ClipboardView{}, apiErr0(err)
	}
	v := api.ClipboardView{Summary: s.Summary(), Formats: []string{}}
	for _, p := range s.Parts {
		v.Formats = append(v.Formats, p.Format)
		if p.Format == clip.Text {
			v.Text = string(p.Data)
		}
	}
	for _, f := range s.Files {
		v.Files = append(v.Files, f.Path)
	}
	return v, nil
}

func (n *Node) SetClipboard(ctx context.Context, b api.SetClipboard) error {
	var s clip.Snapshot
	switch {
	case b.Text != nil:
		s.Parts = []clip.Part{{Format: clip.Text, Data: []byte(*b.Text)}}
	case len(b.Files) > 0:
		for _, p := range b.Files {
			st, err := os.Stat(p)
			if err != nil {
				return &api.Error{Message: err.Error(), Status: 400}
			}
			if !st.Mode().IsRegular() {
				return &api.Error{Message: fmt.Sprintf("%s is not a regular file", p), Status: 400}
			}
			s.Files = append(s.Files, clip.File{Name: st.Name(), Path: p, Size: st.Size()})
		}
	default:
		return &api.Error{Message: "nothing to set", Status: 400}
	}
	if err := n.clip.Send(ctx, s); err != nil {
		return apiErr(err, false)
	}
	return nil
}

func (n *Node) Subscribe() (<-chan api.Event, func()) { return n.hub.subscribe() }

var _ api.Backend = (*Node)(nil)
var _ = strings.TrimSpace

func (n *Node) applyConfiguration() error {
	n.adapter.mu.Lock()
	if s := n.adapter.feedback; s != nil && s.options != n.cfg.Current().Desktop.CopyFeedback {
		n.adapter.clearFeedbackLocked()
	}
	n.adapter.mu.Unlock()
	var auditErr error
	if !n.auditOverride {
		auditErr = n.e.SetAuditEnabled(context.Background(), n.cfg.Current().Audit.Enabled)
	}
	externalErr := n.ConfigureExternal(n.cfg.Current().ExternalAPI)
	n.diagnostics.Apply(n.cfg.Current().Observability())
	n.diagnostics.Logger().Info("config.reloaded")
	if n.cloudRelay != nil {
		n.cloudRelay.reconcileSync(context.Background(), false)
	}
	err := n.pushSettings(context.Background())
	if n.cloudRelay != nil {
		n.cloudRelay.notify()
	}
	return errors.Join(auditErr, externalErr, err)
}

func (n *Node) decorateConfigState(st config.State) config.State {
	st.ResolvedInbox = n.receiveInbox
	st.Config.Sync.Relay.EnvAccessKeySet = strings.TrimSpace(os.Getenv("UNIC_RELAY_ACCESS_KEY")) != ""
	if n.cloudRelay != nil {
		official := n.cloudRelay.isOfficialMode(st.Config)
		st.Config.Sync.Relay.OfficialMode = &official
	}
	st.Config.ExternalAPI.Listening, st.Config.ExternalAPI.ListenError = n.ExternalAPIStatus()
	return st
}

// ConfigState returns the service's redacted configuration state together with
// sanitized host-process fallback indicators.
func (n *Node) ConfigState(context.Context) config.State {
	return n.decorateConfigState(n.cfg.State())
}

// AfterConfigReplace reconciles official relay enablement on disk once
// config.Manager.Replace releases its file lock.
func (n *Node) AfterConfigReplace(ctx context.Context) (config.State, bool) {
	if n.cloudRelay != nil {
		n.cloudRelay.reconcileAfterSave(ctx)
	}
	return n.decorateConfigState(n.cfg.State()), true
}

// Diagnostics is the host-owned controller, also used by the nonvisual E2E entry.
func (n *Node) Diagnostics() *observability.Controller { return n.diagnostics }
