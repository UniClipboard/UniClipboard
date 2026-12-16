package engine

import (
	"context"
	"log/slog"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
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
	StoreReceivedFile      func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error)
	StoreReceivedDirectory func(context.Context, api.ReceivedDirectory) (api.StoredDirectory, error)
	// LANDirectDestination selects a host-managed inbox and adopts completed
	// files by reference. A nil callback leaves LAN Direct reception unavailable.
	LANDirectDestination func() (api.LANDirectDestination, error)
	// DeferFileCleanup lets a clipboard host establish startup pins before physical reclamation.
	DeferFileCleanup bool
	// Settings is the complete configuration. The zero value means
	// DefaultSettings. Nothing is read from environment variables or files.
	Settings Settings
	// HostCapabilities describes the platform; by default all clipboard
	// abilities are off.
	HostCapabilities api.HostCapabilities
	// LocalDeviceInfo describes this host's device category and OS for
	// post-approval peer display; zero values normalize to "unknown".
	LocalDeviceInfo api.DeviceInfo
	// Resources bounds memory and disk use; zero fields take the defaults.
	Resources api.ResourcePolicy
	// ResolveFileRef rebuilds the FileSource of a file history kept by
	// reference (see PersistentFileSource). Nil: such files cannot be read
	// after a restart and report source_changed.
	ResolveFileRef func(ref string) api.FileSource
	// History bounds the persistent local history; zero fields take defaults.
	History api.HistoryOptions
	// MigrationMode opens an offline import session. Start is forbidden;
	// import bypasses clipboard processing and never evicts existing history.
	MigrationMode bool
	// Logger receives structured diagnostics that never contain clipboard
	// content, addresses, tickets or paths. It must not block. Nil: silent.
	Logger *slog.Logger
	// Diagnostics receives fixed business-stage records outside engine locks.
	Diagnostics func(context.Context, api.DiagnosticRecord)
	// ProductEvents receives finite completed-action records outside the state mutex.
	// It must return immediately. Nil disables product event collection.
	ProductEvents func(context.Context, api.ProductEvent)
	// Tracer receives bounded, allowlisted span lifecycle callbacks outside the
	// state mutex using standard-library and public Engine types only.
	Tracer api.Tracer
	// Audit configures the local audit log and performance sampling. Nil disables both.
	Audit *api.AuditOptions

	// Plugins run in this process, in this order, before the engine is
	// returned: Init and Start happen in New, Close when the engine closes.
	Plugins []api.PluginInstance
	// LuaPlugins run after Plugins, in this order, under the Lua sandbox.
	LuaPlugins []api.LuaPluginSpec
	// PluginOrder places named plugins in explicit processing order. Unlisted
	// plugins retain their relative order ahead of the explicit list.
	PluginOrder []string
	// PluginNotify shows a plugin's short message to the user. It must not
	// block. Nil: messages are dropped.
	PluginNotify func(plugin api.PluginID, message string)
	// CueEnabled controls automatic Cue matching and publication. It may be
	// called concurrently and must return promptly. Nil permits matching.
	CueEnabled func() bool
	// OnCueMatch receives content-free match metadata after a history commit,
	// even when no plugin action matches. It must not block. Nil skips matching.
	OnCueMatch func(api.CueMatch)
	// RelayAuth supplies dynamic X-Unic-Relay-Key credentials (e.g. Cloud-managed
	// device credentials) for an active relay origin without persisting secrets
	// into config.toml or Engine settings.
	RelayAuth api.RelayAuthProvider

	// Test seams, reachable from this package's tests only.
	extraBackends        []delivery.Backend
	noPersistDefault     bool
	rendezvous           *rendezvous.Client
	relayClient          *relayclient.Client
	configureRelayClient func(*relayclient.Config)
}

// DefaultSettings are the settings of a fresh install: everything syncs, up to
// the protocol's limits.
func DefaultSettings() Settings {
	return Settings(syncpolicy.DefaultSettings())
}

// Validate checks s. The messages name the setting and the rule, never a value
// that could be a secret, and use the names of the configuration file keys.
// Hosts that read settings from a file use it to check them.
func (s Settings) Validate() error {
	return publicError(syncpolicy.Settings(s).Validate())
}

func wrapStoreReceivedFile(f func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error)) func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, file api.ReceivedFile) (api.PersistentFileSource, error) {
		source, err := f(ctx, file)
		return hostPersistent(source), internalError(err)
	}
}

func wrapStoreReceivedDirectory(f func(context.Context, api.ReceivedDirectory) (api.StoredDirectory, error)) func(context.Context, api.ReceivedDirectory) (api.StoredDirectory, error) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, dir api.ReceivedDirectory) (api.StoredDirectory, error) {
		result, err := f(ctx, dir)
		result.Files = convertList(result.Files, hostPersistent)
		return result, internalError(err)
	}
}

func wrapLANDirectDestination(f func() (api.LANDirectDestination, error)) func() (api.LANDirectDestination, error) {
	if f == nil {
		return nil
	}
	return func() (api.LANDirectDestination, error) {
		dest, err := f()
		if adopt := dest.Adopt; adopt != nil {
			dest.Adopt = func(path string, dir bool) (api.PersistentFileSource, error) {
				src, err := adopt(path, dir)
				return hostPersistent(src), internalError(err)
			}
		}
		return dest, internalError(err)
	}
}

func wrapResolveFileRef(f func(string) api.FileSource) func(string) api.FileSource {
	if f == nil {
		return nil
	}
	return func(ref string) api.FileSource { return hostSource(f(ref)) }
}
