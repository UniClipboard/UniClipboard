package engine

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

var errLocked = errors.New("data directory is locked")

const (
	MinStorageMaxBytes     = 1 << 30
	DefaultStorageMaxBytes = 4 << 30
	HardStorageMaxBytes    = 8 << 30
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
	extraBackends        []syncBackend // fake backends for contract tests
	noPersistDefault     bool          // processed items default to persist=false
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
	return Settings{
		Storage: StorageSettings{MaxBytes: DefaultStorageMaxBytes},
		History: HistoryCleanupSettings{AutoCleanup: true, RetentionDays: 180, ExcludedTags: []string{plugin.TagFavorite}},
		Limits:  Limits{MaxFileBytes: 1 << 30, MaxTotalBytes: wire.MaxTotal},
		Sync: SyncSettings{
			Enabled: true, Automatic: true, Files: true, Introductions: true,
			CrossNetworkFileMaxBytes: wire.DefaultCrossNetworkFileMaxBytes,
			LanDirect:                LanDirectSettings{Enabled: true},
		},
	}
}

// Validate checks s. The messages name the setting and the rule, never a value
// that could be a secret, and use the names of the configuration file keys.
// Hosts that read settings from a file use it to check them.
func (s Settings) Validate() error {
	if _, err := s.normalized(); err != nil {
		return err
	}
	return nil
}

func (s Settings) normalized() (Settings, *Error) {
	history, err := s.History.normalized()
	if err != nil {
		return Settings{}, err
	}
	s.History = history

	if n := s.Storage.MaxBytes; n != 0 && (n < MinStorageMaxBytes || n > HardStorageMaxBytes) {
		return Settings{}, newErr(CodeInvalidArgument, "storage.max_bytes: must be 0 or between 1GiB and 8GiB")
	}
	if n := s.Sync.CrossNetworkFileMaxBytes; n < 0 || n > wire.HardCrossNetworkFileMaxBytes {
		return Settings{}, newErr(CodeInvalidArgument, "sync.cross_network_file_max_bytes: must be between 0 and 100MiB")
	}
	s.DeviceName = strings.TrimSpace(s.DeviceName)
	if len(s.DeviceName) > 64 || strings.ContainsAny(s.DeviceName, "\r\n\x00") {
		return Settings{}, newErr(CodeInvalidArgument, "device_name: at most 64 characters, one line")
	}
	s.RendezvousURL = strings.TrimRight(s.RendezvousURL, "/")
	if s.RendezvousURL != "" {
		if p, err := url.Parse(s.RendezvousURL); err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
			return Settings{}, newErr(CodeInvalidArgument, "rendezvous_url: must be an http(s) URL")
		}
	}
	if u := strings.TrimSpace(s.Sync.Relay.URL); u != "" {
		if _, err := relaycrypto.NormalizeRelayOrigin(u); err != nil {
			return Settings{}, newErr(CodeInvalidArgument, "sync.relay.url: must be a valid http(s) origin")
		}
	}
	if s.Sync.Relay.MaxBytes < 0 || s.Sync.Relay.MaxBytes > wire.HardRelayMaxBytes {
		return Settings{}, newErr(CodeInvalidArgument, "sync.relay.max_bytes: must be between 0 and 100MiB")
	}
	if len(s.Sync.Relay.AccessKey) > 512 || strings.ContainsAny(s.Sync.Relay.AccessKey, "\r\n\x00") {
		return Settings{}, newErr(CodeInvalidArgument, "sync.relay.access_key: invalid access key")
	}
	for _, p := range s.BackendPolicies {
		if p.AutoFileMaxBytes < 0 || p.AutoFileMaxBytes > wire.MaxFileBytes {
			return Settings{}, errf(CodeInvalidArgument, "auto_file_max_bytes: must be between 0 and %d bytes (4GiB)", int64(wire.MaxFileBytes))
		}
	}
	if f := s.Limits.MaxFileBytes; f < 0 || f > wire.MaxFileBytes {
		return Settings{}, errf(CodeInvalidArgument, "limits.max_file_bytes: must be between 0 (no separate limit) and %d bytes (4GiB)", int64(wire.MaxFileBytes))
	}
	if t := s.Limits.MaxTotalBytes; t <= 0 || t > wire.MaxTotal {
		return Settings{}, errf(CodeInvalidArgument, "limits.max_total_bytes: must be between 1 byte and %d bytes (4GiB)", int64(wire.MaxTotal))
	}
	return s, nil
}

func (h HistoryCleanupSettings) normalized() (HistoryCleanupSettings, *Error) {
	if h.MaxItems < 0 || h.MaxItems > 1_000_000 || h.RetentionDays < 0 || h.RetentionDays > 36500 {
		return HistoryCleanupSettings{}, newErr(CodeInvalidArgument, "history: invalid count or retention")
	}
	tags, err := normalizeTags(h.ExcludedTags)
	if err != nil {
		return HistoryCleanupSettings{}, err
	}
	h.ExcludedTags = tags
	return h, nil
}

// prepareSettings validates both entry points and takes ownership of the
// tag list. Live replacement canonicalizes the host values. Startup preserves
// the submitted strings and tag order in its settings snapshot.
func prepareSettings(s Settings, updating bool) (Settings, *Error) {
	if !updating && reflect.DeepEqual(s, Settings{}) {
		s = DefaultSettings()
	}
	value, err := s.normalized()
	if err != nil {
		return Settings{}, err
	}
	if updating {
		value.Sync.Relay.HasAccessKey = false // output-only
	} else {
		value.DeviceName = s.DeviceName
		value.RendezvousURL = s.RendezvousURL
		value.History.ExcludedTags = slices.Clone(s.History.ExcludedTags)
	}
	if value.Storage.MaxBytes == 0 {
		value.Storage.MaxBytes = DefaultStorageMaxBytes
	}
	return value, nil
}

func (p ResourcePolicy) withDefaults() (ResourcePolicy, *Error) {
	if p.MaxStoredBytes < 0 || p.MaxReceived < 0 || p.ReceivedTTL < 0 || p.MaxOperations < 0 ||
		p.OperationTTL < 0 || p.MaxSyncDedupEntries < 0 || p.SyncDedupTTL < 0 || p.MaxSubscriptions < 0 || p.EventBuffer < 0 || p.MaxSubmissions < 0 || p.SubmissionTTL < 0 || p.MaxSyncBackends < 0 {
		return p, newErr(CodeInvalidArgument, "resource policy values must not be negative")
	}
	def := func(v *int64, d int64) {
		if *v == 0 {
			*v = d
		}
	}
	defi := func(v *int, d int) {
		if *v == 0 {
			*v = d
		}
	}
	def(&p.MaxStoredBytes, 8<<30)
	defi(&p.MaxReceived, 32)
	defi(&p.MaxOperations, 1024)
	defi(&p.MaxSubmissions, 1024)
	defi(&p.MaxSyncDedupEntries, 100000)
	defi(&p.MaxSubscriptions, 16)
	defi(&p.EventBuffer, 128)
	defi(&p.MaxSyncBackends, 8)
	if p.MaxSyncBackends > 32 {
		return p, newErr(CodeInvalidArgument, "MaxSyncBackends must be between 1 and 32")
	}
	if p.ReceivedTTL == 0 {
		p.ReceivedTTL = 30 * time.Minute
	}
	if p.OperationTTL == 0 {
		p.OperationTTL = 30 * time.Minute
	}
	if p.SyncDedupTTL == 0 {
		p.SyncDedupTTL = 7 * 24 * time.Hour
	}
	if p.SubmissionTTL == 0 {
		p.SubmissionTTL = 30 * time.Minute
	}
	return p, nil
}
