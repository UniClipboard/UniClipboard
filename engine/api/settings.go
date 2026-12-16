package api

import "time"

// Limits retains additional SDK limits within the 4 GiB protocol total.
// A zero MaxFileBytes removes the separate SDK limit on each file.
// The cross-network file budget belongs to SyncSettings.
type Limits struct {
	MaxFileBytes  int64 `json:"max_file_bytes"`
	MaxTotalBytes int64 `json:"max_total_bytes"`
}

// HistoryCleanupSettings governs automatic record and managed-payload deletion.
// Zero retention/count mean unlimited. ExcludedTags use exact, case-sensitive matching.
type HistoryCleanupSettings struct {
	AutoCleanup   bool     `json:"auto_cleanup"`
	RetentionDays int      `json:"retention_days"`
	MaxItems      int      `json:"max_items"`
	ExcludedTags  []string `json:"excluded_tags"`
}

type DirectorySyncSettings struct {
	Automatic bool `json:"automatic"`
}

// RelaySyncSettings configures the optional zero-knowledge E2EE HTTP relay
// fallback used when a target peer's P2P session is offline (0036).
type RelaySyncSettings struct {
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url,omitempty"`
	AccessKey    string `json:"-"`                        // secret: never serialized in State snapshots
	HasAccessKey bool   `json:"has_access_key,omitempty"` // output-only indicator set in State snapshots
	MaxBytes     int64  `json:"max_bytes,omitempty"`      // 0: default 25 MiB
}

// LanDirectSettings configures explicit transfers over the local network.
type LanDirectSettings struct {
	Enabled bool `json:"enabled"`
}

// TransportPolicy restricts outbound data-plane transport routes when Enabled
// is true. P2P, Cloud, and LanDirect may be combined freely; at least one must
// be true when Enabled is true.
type TransportPolicy struct {
	Enabled   bool `json:"enabled"`
	P2P       bool `json:"p2p"`
	Cloud     bool `json:"cloud"`
	LanDirect bool `json:"lan_direct"`
}

// SyncSettings holds host sync policy. With Enabled=false the engine keeps
// connections without sending or applying content. Individual backend
// permissions are in Settings.BackendPolicies.
type SyncSettings struct {
	CrossNetworkFileMaxBytes int64                 `json:"cross_network_file_max_bytes"` // 0 disables file transfer
	LanDirect                LanDirectSettings     `json:"lan_direct"`
	Directories              DirectorySyncSettings `json:"directories"`
	Relay                    RelaySyncSettings     `json:"relay"`
	TransportPolicy          TransportPolicy       `json:"transport_policy"`
	Enabled                  bool                  `json:"enabled"`
	Automatic                bool                  `json:"automatic"`
	OnRestore                bool                  `json:"on_restore"`
	Files                    bool                  `json:"files"`
	// Introductions: tell connected devices which others this one vouches for,
	// and accept theirs as candidates (see docs/architecture/identity-and-trust.md).
	Introductions bool `json:"introductions"`
}

// BackendSyncPolicy is the standard per-backend policy Engine enforces for
// both sending and receiving. Text includes HTML and other non-image
// formats. AutoFileMaxBytes limits automatically sent files only: if any file
// is larger, that backend skips the whole automatic commit; 0 means no
// extra threshold. Manual (explicit) sends ignore it.
type BackendSyncPolicy struct {
	Text             bool  `json:"text"`
	Images           bool  `json:"images"`
	Files            bool  `json:"files"`
	AutoFileMaxBytes int64 `json:"auto_file_max_bytes"`
}

// FileCacheSettings is retained for compatibility with older SDK callers.
// Use StorageSettings for the shared application-managed storage budget.
type FileCacheSettings struct {
	MaxBytes int64 `json:"max_bytes"`
}

// StorageSettings controls the budget shared by application-managed storage.
type StorageSettings struct {
	MaxBytes int64 `json:"max_bytes"` // 0 selects the default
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

// HistoryOptions sets the storage budget at New. Cleanup rules are live Settings.
type HistoryOptions struct {
	MaxBytes int64 // optional additional history-only ceiling; defaults to ResourcePolicy.MaxStoredBytes
}

// Settings is the data shared by SDK validation and runtime policy.
type Settings struct {
	Storage       StorageSettings        `json:"storage"`
	History       HistoryCleanupSettings `json:"history"`
	FileCache     FileCacheSettings      `json:"file_cache"`
	DeviceName    string                 `json:"device_name"` // empty: the default name chosen at first start
	RendezvousURL string                 `json:"rendezvous_url"`
	Limits        Limits                 `json:"limits"`
	Sync          SyncSettings           `json:"sync"`
	// BackendPolicies has one entry per assembled sync backend. Missing
	// entries take DefaultBackendPolicy; an unknown ID is invalid_argument.
	// Reads return the complete effective map.
	BackendPolicies map[PluginID]BackendSyncPolicy `json:"backend_policies"`
}
