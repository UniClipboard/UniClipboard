package engine

import (
	"context"
	"log/slog"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/submission"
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
	StoreReceivedFile      func(context.Context, ReceivedFile) (PersistentFileSource, error)
	StoreReceivedDirectory func(context.Context, ReceivedDirectory) (StoredDirectory, error)
	// LANDirectDestination selects a host-managed inbox and adopts completed
	// files by reference. A nil callback leaves LAN Direct reception unavailable.
	LANDirectDestination func() (LANDirectDestination, error)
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
	ResolveFileRef func(ref string) FileSource
	// History bounds the persistent local history; zero fields take defaults.
	History HistoryOptions
	// MigrationMode opens an offline import session. Start is forbidden;
	// import bypasses clipboard processing and never evicts existing history.
	MigrationMode bool
	// Logger receives structured diagnostics that never contain clipboard
	// content, addresses, tickets or paths. It must not block. Nil: silent.
	Logger *slog.Logger
	// Diagnostics receives fixed business-stage records outside engine locks.
	Diagnostics func(context.Context, DiagnosticRecord)
	// ProductEvents receives finite completed-action records outside the state mutex.
	// It must return immediately. Nil disables product event collection.
	ProductEvents func(context.Context, ProductEvent)
	// Tracer receives bounded, allowlisted span lifecycle callbacks outside the
	// state mutex using standard-library and public Engine types only.
	Tracer Tracer
	// Audit configures the local-only audit log. Nil uses defaults.
	Audit *AuditOptions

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
	PluginNotify func(plugin PluginID, message string)
	// CueEnabled controls automatic Cue matching and publication. It may be
	// called concurrently and must return promptly. Nil permits matching.
	CueEnabled func() bool
	// OnCueMatch receives content-free match metadata after a history commit,
	// even when no plugin action matches. It must not block. Nil skips matching.
	OnCueMatch func(CueMatch)
	// RelayAuth supplies dynamic X-Unic-Relay-Key credentials (e.g. Cloud-managed
	// device credentials) for an active relay origin without persisting secrets
	// into config.toml or Engine settings.
	RelayAuth RelayAuthProvider

	// Test seams, reachable from this package's tests only.
	extraBackends        []delivery.Backend
	noPersistDefault     bool
	rendezvous           *rendezvous.Client
	relayClient          *relayclient.Client
	configureRelayClient func(*relayclient.Config)
}

// RelayAuthProvider supplies dynamic control-plane credentials and handles
// relay HTTP 401 unauthorized responses for a single canonical relay origin.
//
// AccessKey makes a single atomic credential + admission decision per request:
//   - (key, true) with key != "": present this host-resolved credential
//     (Cloud-managed or live manual/env fallback);
//   - ("", true): send unauthenticated without X-Unic-Relay-Key on a permitted
//     key-free self-hosted origin (never falling back to a client-creation snapshot);
//   - ("", false): protected, disabled, stale, or mismatched origin denied;
//     control-plane and SSE requests to it must not be sent.
//
// Implementations must not block AccessKey and must never return credentials
// issued for a different origin.
type RelayAuthProvider interface {
	AccessKey(origin string) (key string, allow bool)
	OnUnauthorized(ctx context.Context, origin, rejectedKey string) bool
}

// OfficialRelayAuthProvider adds Cloud-authenticated discovery and credential
// preparation to a host's relay authentication provider. The directory is
// unsupported in explicit relay mode and on legacy Cloud deployments.
type OfficialRelayAuthProvider interface {
	RelayAuthProvider
	RelayDirectory(ctx context.Context, refresh bool) (recommended string, trustedOrigins []string, supported bool)
	EnsureRelayOrigin(ctx context.Context, origin string) bool
	EnsureDrainingRelayOrigin(ctx context.Context, origin string)
}

// ResourcePolicy bounds what the engine keeps. Zero fields mean the defaults.
type ResourcePolicy struct {
	MaxStoredBytes      int64         // default 8 GiB; must hold Settings.Limits.MaxTotalBytes
	MaxReceived         int           // default 32
	ReceivedTTL         time.Duration // default 30 minutes
	MaxOperations       int           // default 1024
	OperationTTL        time.Duration // default 30 minutes
	MaxSubmissions      int           // default 1024; independent of retained send operations
	SubmissionTTL       time.Duration // default 30 minutes from processing completion
	MaxSyncDedupEntries int           // default 100000; committed receives remembered across restarts
	SyncDedupTTL        time.Duration // default 7 days
	MaxSubscriptions    int           // default 16
	EventBuffer         int           // default 128, per subscription
	MaxSyncBackends     int           // default 8, at most 32; sync backend plugins that may be enabled together
}

// DefaultSettings are the settings of a fresh install: everything syncs, up to
// the protocol's limits.
func DefaultSettings() Settings {
	return outSettings(syncpolicy.DefaultSettings())
}

// Validate checks s. The messages name the setting and the rule, never a value
// that could be a secret, and use the names of the configuration file keys.
// Hosts that read settings from a file use it to check them.
func (s Settings) Validate() error {
	return publicError(inSettings(s).Validate())
}

func wrapStoreReceivedFile(f func(context.Context, ReceivedFile) (PersistentFileSource, error)) func(context.Context, content.ReceivedFile) (content.PersistentFileSource, error) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, file content.ReceivedFile) (content.PersistentFileSource, error) {
		source, err := f(ctx, ReceivedFile(file))
		return hostPersistent(source), internalError(err)
	}
}

func wrapStoreReceivedDirectory(f func(context.Context, ReceivedDirectory) (StoredDirectory, error)) func(context.Context, content.ReceivedDirectory) (content.StoredDirectory, error) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, dir content.ReceivedDirectory) (content.StoredDirectory, error) {
		result, err := f(ctx, ReceivedDirectory(dir))
		return inStoredDirectory(result), internalError(err)
	}
}

func wrapLANDirectDestination(f func() (LANDirectDestination, error)) func() (content.LANDirectDestination, error) {
	if f == nil {
		return nil
	}
	return func() (content.LANDirectDestination, error) {
		dest, err := f()
		return destination(dest), internalError(err)
	}
}

func wrapResolveFileRef(f func(string) FileSource) func(string) content.FileSource {
	if f == nil {
		return nil
	}
	return func(ref string) content.FileSource { return hostSource(f(ref)) }
}

func wrapDiagnostics(f func(context.Context, DiagnosticRecord)) func(context.Context, observability.DiagnosticRecord) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, d observability.DiagnosticRecord) { f(ctx, outDiagnosticRecord(d)) }
}

func wrapProductEvents(f func(context.Context, ProductEvent)) func(context.Context, observability.ProductEvent) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, d observability.ProductEvent) { f(ctx, outProductEvent(d)) }
}

func wrapPluginNotify(f func(PluginID, string)) func(ids.Plugin, string) {
	if f == nil {
		return nil
	}
	return func(id ids.Plugin, message string) { f(PluginID(id), message) }
}

func wrapCueMatch(f func(CueMatch)) func(submission.CueMatch) {
	if f == nil {
		return nil
	}
	return func(m submission.CueMatch) { f(outCueMatch(m)) }
}

func wrapTracer(t Tracer) observability.Tracer {
	if t == nil {
		return nil
	}
	return hostTracer{t}
}

func convertPolicies[K ~string, V BackendSyncPolicy | syncpolicy.BackendSyncPolicy, A ~string, B BackendSyncPolicy | syncpolicy.BackendSyncPolicy](src map[A]B) map[K]V {
	if src == nil {
		return nil
	}
	out := make(map[K]V, len(src))
	for id, p := range src {
		out[K(id)] = V(p)
	}
	return out
}
