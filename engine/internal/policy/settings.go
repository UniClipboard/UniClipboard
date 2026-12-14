package policy

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const (
	MinStorageMaxBytes     = 1 << 30
	DefaultStorageMaxBytes = 4 << 30
	HardStorageMaxBytes    = 8 << 30
	MaxTags                = 1000
)

// HistoryCleanupSettings governs automatic record and managed-payload deletion.
// Zero retention/count mean unlimited. ExcludedTags use exact, case-sensitive matching.
type HistoryCleanupSettings struct {
	AutoCleanup   bool     `json:"auto_cleanup"`
	RetentionDays int      `json:"retention_days"`
	MaxItems      int      `json:"max_items"`
	ExcludedTags  []string `json:"excluded_tags"`
}

func DefaultHistoryCleanup() HistoryCleanupSettings {
	return HistoryCleanupSettings{AutoCleanup: true, RetentionDays: 180, ExcludedTags: []string{plugin.TagFavorite}}
}

func NormalizeTags(tags []string) ([]string, *fault.Error) {
	if len(tags) > MaxTags*4 {
		return nil, fault.New(fault.InvalidArgument, "too many tags")
	}
	for _, t := range tags {
		if t == "" || !utf8.ValidString(t) || utf8.RuneCountInString(t) > 64 {
			return nil, fault.New(fault.InvalidArgument, "a tag must be 1..64 Unicode characters")
		}
	}
	out := append([]string{}, tags...)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > MaxTags {
		return nil, fault.New(fault.InvalidArgument, "at most 1000 tags")
	}
	return out, nil
}

func (s *HistoryCleanupSettings) Normalize() *fault.Error {
	if s.MaxItems < 0 || s.MaxItems > 1_000_000 || s.RetentionDays < 0 || s.RetentionDays > 36500 {
		return fault.New(fault.InvalidArgument, "history: invalid count or retention")
	}
	tags, err := NormalizeTags(s.ExcludedTags)
	if err == nil {
		s.ExcludedTags = tags
	}
	return err
}

// TransferLimits retains additional SDK limits within the 4 GiB protocol total.
type TransferLimits struct {
	MaxFileBytes  int64 `json:"max_file_bytes"`
	MaxTotalBytes int64 `json:"max_total_bytes"`
}

func (lim TransferLimits) FileByteLimit() int64 {
	return cmp.Or(lim.MaxFileBytes, lim.MaxTotalBytes)
}

type DirectorySyncSettings struct {
	Automatic bool `json:"automatic"`
}

type RelaySyncSettings struct {
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url,omitempty"`
	AccessKey    string `json:"-"`
	HasAccessKey bool   `json:"has_access_key,omitempty"`
	MaxBytes     int64  `json:"max_bytes,omitempty"`
}

type LanDirectSettings struct {
	Enabled bool `json:"enabled"`
}

type SyncSettings struct {
	CrossNetworkFileMaxBytes int64                 `json:"cross_network_file_max_bytes"`
	LanDirect                LanDirectSettings     `json:"lan_direct"`
	Directories              DirectorySyncSettings `json:"directories"`
	Relay                    RelaySyncSettings     `json:"relay"`
	Enabled                  bool                  `json:"enabled"`
	Automatic                bool                  `json:"automatic"`
	OnRestore                bool                  `json:"on_restore"`
	Files                    bool                  `json:"files"`
	Introductions            bool                  `json:"introductions"`
}

type BackendSyncPolicy struct {
	Text             bool  `json:"text"`
	Images           bool  `json:"images"`
	Files            bool  `json:"files"`
	AutoFileMaxBytes int64 `json:"auto_file_max_bytes"`
}

func DefaultBackendPolicy() BackendSyncPolicy {
	return BackendSyncPolicy{Text: true, Images: true, Files: true}
}

func (p BackendSyncPolicy) ForBinding(f Flow, binding store.BindingPolicy) BackendSyncPolicy {
	return BackendSyncPolicy(Rules(p).Restrict(f, binding))
}

type FileCacheSettings struct {
	MaxBytes int64 `json:"max_bytes"`
}

type StorageSettings struct {
	MaxBytes int64 `json:"max_bytes"`
}

type Settings struct {
	Storage         StorageSettings                    `json:"storage"`
	History         HistoryCleanupSettings             `json:"history"`
	FileCache       FileCacheSettings                  `json:"file_cache"`
	DeviceName      string                             `json:"device_name"`
	RendezvousURL   string                             `json:"rendezvous_url"`
	Limits          TransferLimits                     `json:"limits"`
	Sync            SyncSettings                       `json:"sync"`
	BackendPolicies map[api.PluginID]BackendSyncPolicy `json:"backend_policies"`
}

func (s Settings) Clone() Settings {
	m := make(map[api.PluginID]BackendSyncPolicy, len(s.BackendPolicies))
	maps.Copy(m, s.BackendPolicies)
	s.BackendPolicies = m
	s.History.ExcludedTags = append([]string{}, s.History.ExcludedTags...)
	return s
}

func (s Settings) BackendPolicy(id api.PluginID) BackendSyncPolicy {
	p, ok := s.BackendPolicies[id]
	if !ok {
		p = DefaultBackendPolicy()
	}
	p.Files = p.Files && s.Sync.Files
	return p
}

func DefaultSettings() Settings {
	return Settings{
		Storage: StorageSettings{MaxBytes: DefaultStorageMaxBytes},
		History: DefaultHistoryCleanup(),
		Limits:  TransferLimits{MaxFileBytes: 1 << 30, MaxTotalBytes: wire.MaxTotal},
		Sync: SyncSettings{
			Enabled: true, Automatic: true, Files: true, Introductions: true,
			CrossNetworkFileMaxBytes: wire.DefaultCrossNetworkFileMaxBytes,
			LanDirect:                LanDirectSettings{Enabled: true},
		},
	}
}

func (s Settings) Validate() error {
	if err := s.ValidateAndNormalize(); err != nil {
		return err
	}
	return nil
}

func (s *Settings) ValidateAndNormalize() *fault.Error {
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

// SettingsState is the effective settings and their revision.
type SettingsState struct {
	Revision uint64   `json:"revision,string"`
	Value    Settings `json:"value"`
}

// UpdateSettingsRequest replaces the settings as a whole.
type UpdateSettingsRequest struct {
	ExpectedRevision uint64
	Value            Settings
}

// HistoryOptions sets the storage budget at New. Cleanup rules are live Settings.
type HistoryOptions struct {
	MaxBytes int64
}

// ResourcePolicy bounds what the engine keeps. Zero fields mean the defaults.
type ResourcePolicy struct {
	MaxStoredBytes      int64
	MaxReceived         int
	ReceivedTTL         time.Duration
	MaxOperations       int
	OperationTTL        time.Duration
	MaxSubmissions      int
	SubmissionTTL       time.Duration
	MaxSyncDedupEntries int
	SyncDedupTTL        time.Duration
	MaxSubscriptions    int
	EventBuffer         int
	MaxSyncBackends     int
}

func (p ResourcePolicy) WithDefaults() (ResourcePolicy, *fault.Error) {
	if slices.Min([]int64{
		p.MaxStoredBytes, int64(p.MaxReceived), int64(p.ReceivedTTL), int64(p.MaxOperations),
		int64(p.OperationTTL), int64(p.MaxSyncDedupEntries), int64(p.SyncDedupTTL),
		int64(p.MaxSubscriptions), int64(p.EventBuffer), int64(p.MaxSubmissions),
		int64(p.SubmissionTTL), int64(p.MaxSyncBackends),
	}) < 0 {
		return p, fault.New(fault.InvalidArgument, "resource policy values must not be negative")
	}
	p.MaxStoredBytes = cmp.Or(p.MaxStoredBytes, int64(8<<30))
	p.MaxReceived = cmp.Or(p.MaxReceived, 32)
	p.MaxOperations = cmp.Or(p.MaxOperations, 1024)
	p.MaxSubmissions = cmp.Or(p.MaxSubmissions, 1024)
	p.MaxSyncDedupEntries = cmp.Or(p.MaxSyncDedupEntries, 100000)
	p.MaxSubscriptions = cmp.Or(p.MaxSubscriptions, 16)
	p.EventBuffer = cmp.Or(p.EventBuffer, 128)
	p.MaxSyncBackends = cmp.Or(p.MaxSyncBackends, 8)
	if p.MaxSyncBackends > 32 {
		return p, fault.New(fault.InvalidArgument, "MaxSyncBackends must be between 1 and 32")
	}
	p.ReceivedTTL = cmp.Or(p.ReceivedTTL, 30*time.Minute)
	p.OperationTTL = cmp.Or(p.OperationTTL, 30*time.Minute)
	p.SyncDedupTTL = cmp.Or(p.SyncDedupTTL, 7*24*time.Hour)
	p.SubmissionTTL = cmp.Or(p.SubmissionTTL, 30*time.Minute)
	return p, nil
}
