package usecase

import (
	"context"
	"log/slog"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/wire"
)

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

// HistoryOptions sets the storage budget at New. Cleanup rules are live Settings.
type HistoryOptions struct {
	MaxBytes int64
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
		History: history.DefaultCleanup(),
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
	if err := s.validateAndNormalize(); err != nil {
		return err
	}
	return nil
}

func (s *Settings) validateAndNormalize() *fault.Error {
	if err := s.History.Normalize(); err != nil {
		return err
	}
	if n := s.Storage.MaxBytes; n != 0 && (n < MinStorageMaxBytes || n > HardStorageMaxBytes) {
		return fault.New(fault.InvalidArgument, "storage.max_bytes: must be 0 or between 1GiB and 8GiB")
	}
	if n := s.Sync.CrossNetworkFileMaxBytes; n < 0 || n > wire.HardCrossNetworkFileMaxBytes {
		return fault.New(fault.InvalidArgument, "sync.cross_network_file_max_bytes: must be between 0 and 100MiB")
	}
	name := strings.TrimSpace(s.DeviceName)
	if len(name) > 64 || strings.ContainsAny(name, "\r\n\x00") {
		return fault.New(fault.InvalidArgument, "device_name: at most 64 characters, one line")
	}
	if u := strings.TrimRight(s.RendezvousURL, "/"); u != "" {
		if p, err := url.Parse(u); err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
			return fault.New(fault.InvalidArgument, "rendezvous_url: must be an http(s) URL")
		}
	}
	if u := strings.TrimSpace(s.Sync.Relay.URL); u != "" {
		if _, err := relaycrypto.NormalizeRelayOrigin(u); err != nil {
			return fault.New(fault.InvalidArgument, "sync.relay.url: must be a valid http(s) origin")
		}
	}
	if s.Sync.Relay.MaxBytes < 0 || s.Sync.Relay.MaxBytes > wire.HardRelayMaxBytes {
		return fault.New(fault.InvalidArgument, "sync.relay.max_bytes: must be between 0 and 100MiB")
	}
	if len(s.Sync.Relay.AccessKey) > 512 || strings.ContainsAny(s.Sync.Relay.AccessKey, "\r\n\x00") {
		return fault.New(fault.InvalidArgument, "sync.relay.access_key: invalid access key")
	}
	return s.validateLimits()
}

func (s Settings) validateLimits() *fault.Error {
	for _, p := range s.BackendPolicies {
		if p.AutoFileMaxBytes < 0 || p.AutoFileMaxBytes > wire.MaxFileBytes {
			return fault.Invalidf("auto_file_max_bytes: must be between 0 and %d bytes (4GiB)", int64(wire.MaxFileBytes))
		}
	}
	if f := s.Limits.MaxFileBytes; f < 0 || f > wire.MaxFileBytes {
		return fault.Invalidf("limits.max_file_bytes: must be between 0 (no separate limit) and %d bytes (4GiB)", int64(wire.MaxFileBytes))
	}
	if t := s.Limits.MaxTotalBytes; t <= 0 || t > wire.MaxTotal {
		return fault.Invalidf("limits.max_total_bytes: must be between 1 byte and %d bytes (4GiB)", int64(wire.MaxTotal))
	}
	return nil
}

func (p ResourcePolicy) withDefaults() (ResourcePolicy, *fault.Error) {
	if p.MaxStoredBytes < 0 || p.MaxReceived < 0 || p.ReceivedTTL < 0 || p.MaxOperations < 0 ||
		p.OperationTTL < 0 || p.MaxSyncDedupEntries < 0 || p.SyncDedupTTL < 0 || p.MaxSubscriptions < 0 || p.EventBuffer < 0 || p.MaxSubmissions < 0 || p.SubmissionTTL < 0 || p.MaxSyncBackends < 0 {
		return p, fault.New(fault.InvalidArgument, "resource policy values must not be negative")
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
		return p, fault.New(fault.InvalidArgument, "MaxSyncBackends must be between 1 and 32")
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
	res, rerr := opts.Resources.withDefaults()
	if rerr != nil {
		return nil, rerr
	}
	if res.MaxStoredBytes < opts.Settings.Limits.MaxTotalBytes {
		return nil, fault.New(fault.InvalidArgument, "MaxStoredBytes must hold limits.max_total_bytes")
	}
	host, herr := normalizeHost(opts.HostCapabilities)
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
