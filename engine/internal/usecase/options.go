package usecase

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifetime "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/rendezvous"
)

const (
	MinStorageMaxBytes     = syncpolicy.MinStorageMaxBytes
	DefaultStorageMaxBytes = syncpolicy.DefaultStorageMaxBytes
	HardStorageMaxBytes    = syncpolicy.HardStorageMaxBytes
)

// Options configure New. DataDir and the zero values of the rest are enough
// for a first run; hosts normally also pass Settings and HostCapabilities.
type Options struct {
	// DataDir holds the identity and database. It must be private to this
	// instance: New takes an exclusive lock on it and fails with in_use if
	// another instance (or process) holds it.
	DataDir string
	// InboxDir holds resources the engine owns; default DataDir/inbox. The
	// engine never deletes anything in it that it did not create.
	InboxDir string
	// CacheDir is private storage owned by Engine. Empty: DataDir/inbox/file-cache.
	// The host selects an app-private directory, never a user-selected destination.
	CacheDir string
	// StoreReceivedFile, when set, saves incoming files through the host.
	// Engine supplies a reader valid only during the call. The returned source
	// must have a non-empty persistent reference and must remain readable.
	// Engine never deletes host-managed files, including after a failed commit.
	StoreReceivedFile      func(context.Context, content.ReceivedFile) (content.PersistentFileSource, error)
	StoreReceivedDirectory func(context.Context, content.ReceivedDirectory) (content.StoredDirectory, error)
	// LANDirectDestination selects a host-managed inbox and adopts completed
	// files by reference. A nil callback leaves LAN Direct reception unavailable.
	LANDirectDestination func() (content.LANDirectDestination, error)
	// DeferFileCleanup lets a clipboard host establish startup pins before physical reclamation.
	DeferFileCleanup bool
	// Settings is the complete configuration. The zero value means
	// DefaultSettings. Nothing is read from environment variables or files.
	Settings Settings
	// HostCapabilities describes the platform; by default all clipboard
	// abilities are off.
	HostCapabilities HostCapabilities
	// LocalDeviceInfo describes this host's device category and OS for
	// post-approval peer display; zero values normalize to "unknown".
	LocalDeviceInfo DeviceInfo
	// Resources bounds memory and disk use; zero fields take the defaults.
	Resources ResourcePolicy
	// ResolveFileRef rebuilds the FileSource of a file history kept by
	// reference (see PersistentFileSource). Nil: such files cannot be read
	// after a restart and report source_changed.
	ResolveFileRef func(ref string) content.FileSource
	// History bounds the persistent local history; zero fields take defaults.
	History HistoryOptions
	// MigrationMode opens an offline import session. Start is forbidden;
	// import bypasses clipboard processing and never evicts existing history.
	MigrationMode bool
	// Logger receives structured diagnostics that never contain clipboard
	// content, addresses, tickets or paths. It must not block. Nil: silent.
	Logger *slog.Logger
	// Diagnostics receives fixed business-stage records outside engine locks.
	Diagnostics func(context.Context, observability.DiagnosticRecord)
	// ProductEvents receives finite completed-action records outside the state mutex.
	// It must return immediately. Nil disables product event collection.
	ProductEvents func(context.Context, observability.ProductEvent)
	// Tracer receives bounded, allowlisted span lifecycle callbacks outside the
	// state mutex using standard-library and public Engine types only.
	Tracer observability.Tracer
	// Audit configures the local-only audit log. Nil uses defaults.
	Audit *observability.AuditOptions

	// Plugins run in this process, in this order, before the engine is
	// returned: Init and Start happen in New, Close when the engine closes.
	Plugins []PluginInstance
	// LuaPlugins run after Plugins, in this order, under the Lua sandbox.
	LuaPlugins []LuaPluginSpec
	// PluginOrder places named plugins in explicit processing order. Unlisted
	// plugins retain their relative order ahead of the explicit list.
	PluginOrder []string
	// PluginNotify shows a plugin's short message to the user. It must not
	// block. Nil: messages are dropped.
	PluginNotify func(plugin ids.Plugin, message string)
	// CueEnabled controls automatic Cue matching and publication. It may be
	// called concurrently and must return promptly. Nil permits matching.
	CueEnabled func() bool
	// OnCueMatch receives content-free match metadata after a history commit,
	// even when no plugin action matches. It must not block. Nil skips matching.
	OnCueMatch func(CueMatch)
	// RelayAuth supplies dynamic X-Unic-Relay-Key credentials (e.g. Cloud-managed
	// device credentials) for an active relay origin without persisting secrets
	// into config.toml or Engine settings.
	RelayAuth relay.AuthProvider

	// Test seams, reachable from this package's tests only.
	extraBackends        []syncBackend // fake backends for contract tests
	noPersistDefault     bool          // processed items default to persist=false
	rendezvous           *rendezvous.Client
	relayClient          *relayclient.Client
	ConfigureRelayClient func(*relayclient.Config)
}

// DefaultSettings are the settings of a fresh install: everything syncs, up to
// the protocol's limits.
func DefaultSettings() Settings { return syncpolicy.DefaultSettings() }

// Resolve the complete launch configuration before touching the profile.
func (opts *Options) prepare() ([]pluginLaunch, *fault.Error) {
	if opts.DataDir == "" {
		return nil, fault.New(fault.InvalidArgument, "DataDir is required")
	}
	if reflect.DeepEqual(opts.Settings, Settings{}) {
		opts.Settings = DefaultSettings()
	}
	if err := opts.Settings.Validate(); err != nil {
		return nil, fault.As(err)
	}
	if opts.Settings.Storage.MaxBytes == 0 {
		opts.Settings.Storage.MaxBytes = DefaultStorageMaxBytes
	}
	launches, backendIDs, lerr := configuredPlugins(opts)
	if lerr != nil {
		return nil, lerr
	}
	pol, perr := normalizePolicies(opts.Settings, backendIDs)
	if perr != nil {
		return nil, perr
	}
	opts.Settings = pol
	res, rerr := opts.Resources.WithDefaults()
	if rerr != nil {
		return nil, rerr
	}
	if res.MaxStoredBytes < opts.Settings.Limits.MaxTotalBytes {
		return nil, fault.New(fault.InvalidArgument, "MaxStoredBytes must hold limits.max_total_bytes")
	}
	host, herr := lifetime.NormalizeHost(opts.HostCapabilities)
	if herr != nil {
		return nil, herr
	}
	opts.Resources = res
	opts.HostCapabilities = host
	if opts.InboxDir == "" {
		opts.InboxDir = filepath.Join(opts.DataDir, "inbox")
	}
	if abs, err := filepath.Abs(opts.InboxDir); err == nil {
		opts.InboxDir = abs
	}

	return launches, nil
}
