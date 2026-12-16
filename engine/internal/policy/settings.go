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
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const (
	MinStorageMaxBytes     = 1 << 30
	DefaultStorageMaxBytes = 4 << 30
	HardStorageMaxBytes    = 8 << 30
	MaxTags                = 1000
)

func DefaultHistoryCleanup() api.HistoryCleanupSettings {
	return api.HistoryCleanupSettings{AutoCleanup: true, RetentionDays: 180, ExcludedTags: []string{plugin.TagFavorite}}
}

func NormalizeTags(tags []string) ([]string, *fault.Error) {
	if len(tags) > MaxTags*4 {
		return nil, fault.New(api.CodeInvalidArgument, "too many tags")
	}
	for _, t := range tags {
		if t == "" || !utf8.ValidString(t) || utf8.RuneCountInString(t) > 64 {
			return nil, fault.New(api.CodeInvalidArgument, "a tag must be 1..64 Unicode characters")
		}
	}
	out := append([]string{}, tags...)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > MaxTags {
		return nil, fault.New(api.CodeInvalidArgument, "at most 1000 tags")
	}
	return out, nil
}

func normalizeCleanup(s *api.HistoryCleanupSettings) *fault.Error {
	if s.MaxItems < 0 || s.MaxItems > 1_000_000 || s.RetentionDays < 0 || s.RetentionDays > 36500 {
		return fault.New(api.CodeInvalidArgument, "history: invalid count or retention")
	}
	tags, err := NormalizeTags(s.ExcludedTags)
	if err == nil {
		s.ExcludedTags = tags
	}
	return err
}

func FileByteLimit(lim api.Limits) int64 {
	return cmp.Or(lim.MaxFileBytes, lim.MaxTotalBytes)
}

func DefaultBackendPolicy() api.BackendSyncPolicy {
	return api.BackendSyncPolicy{Text: true, Images: true, Files: true}
}

func ForBinding(p api.BackendSyncPolicy, f Flow, binding api.BindingSyncPolicy) api.BackendSyncPolicy {
	return api.BackendSyncPolicy(Rules(p).Restrict(f, binding))
}

// Settings owns policy normalization and internal validation errors.
type Settings api.Settings

func (s Settings) Clone() Settings {
	m := make(map[api.PluginID]api.BackendSyncPolicy, len(s.BackendPolicies))
	maps.Copy(m, s.BackendPolicies)
	s.BackendPolicies = m
	s.History.ExcludedTags = append([]string{}, s.History.ExcludedTags...)
	return s
}

func (s Settings) BackendPolicy(id api.PluginID) api.BackendSyncPolicy {
	p, ok := s.BackendPolicies[id]
	if !ok {
		p = DefaultBackendPolicy()
	}
	p.Files = p.Files && s.Sync.Files
	return p
}

func DefaultSettings() Settings {
	return Settings{
		Storage: api.StorageSettings{MaxBytes: DefaultStorageMaxBytes},
		History: DefaultHistoryCleanup(),
		Limits:  api.Limits{MaxFileBytes: 1 << 30, MaxTotalBytes: wire.MaxTotal},
		Sync: api.SyncSettings{
			Enabled: true, Automatic: true, Files: true, Introductions: true,
			CrossNetworkFileMaxBytes: wire.DefaultCrossNetworkFileMaxBytes,
			LanDirect:                api.LanDirectSettings{Enabled: true},
			TransportPolicy:          api.TransportPolicy{P2P: true, Cloud: true, LanDirect: true},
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
	if err := normalizeCleanup(&s.History); err != nil {
		return err
	}
	if n := s.Storage.MaxBytes; n != 0 && (n < MinStorageMaxBytes || n > HardStorageMaxBytes) {
		return fault.New(api.CodeInvalidArgument, "storage.max_bytes: must be 0 or between 1GiB and 8GiB")
	}
	if n := s.Sync.CrossNetworkFileMaxBytes; n < 0 || n > wire.HardCrossNetworkFileMaxBytes {
		return fault.New(api.CodeInvalidArgument, "sync.cross_network_file_max_bytes: must be between 0 and 100MiB")
	}
	name := strings.TrimSpace(s.DeviceName)
	if len(name) > 64 || strings.ContainsAny(name, "\r\n\x00") {
		return fault.New(api.CodeInvalidArgument, "device_name: at most 64 characters, one line")
	}
	if u := strings.TrimRight(s.RendezvousURL, "/"); u != "" {
		if p, err := url.Parse(u); err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
			return fault.New(api.CodeInvalidArgument, "rendezvous_url: must be an http(s) URL")
		}
	}
	if u := strings.TrimSpace(s.Sync.Relay.URL); u != "" {
		if _, err := relaycrypto.NormalizeRelayOrigin(u); err != nil {
			return fault.New(api.CodeInvalidArgument, "sync.relay.url: must be a valid http(s) origin")
		}
	}
	if s.Sync.Relay.MaxBytes < 0 || s.Sync.Relay.MaxBytes > wire.HardRelayMaxBytes {
		return fault.New(api.CodeInvalidArgument, "sync.relay.max_bytes: must be between 0 and 100MiB")
	}
	if len(s.Sync.Relay.AccessKey) > 512 || strings.ContainsAny(s.Sync.Relay.AccessKey, "\r\n\x00") {
		return fault.New(api.CodeInvalidArgument, "sync.relay.access_key: invalid access key")
	}
	if tp := s.Sync.TransportPolicy; tp.Enabled && !tp.P2P && !tp.Cloud && !tp.LanDirect {
		return fault.New(api.CodeInvalidArgument, "sync.transport_policy: at least one transport must be enabled")
	}
	return s.validateLimits()
}

// OutboundP2P reports whether outbound data-plane delivery may use P2P.
func OutboundP2P(s api.SyncSettings) bool {
	return !s.TransportPolicy.Enabled || s.TransportPolicy.P2P
}

// OutboundCloud reports whether outbound data-plane delivery may use Cloud Relay.
func OutboundCloud(s api.SyncSettings) bool {
	return s.Relay.Enabled && (!s.TransportPolicy.Enabled || s.TransportPolicy.Cloud)
}

// OutboundLanDirect reports whether outbound data-plane delivery may use LAN Direct.
func OutboundLanDirect(s api.SyncSettings) bool {
	if s.TransportPolicy.Enabled {
		return s.TransportPolicy.LanDirect
	}
	return s.LanDirect.Enabled
}

// LanListenerEnabled reports whether the local LAN Direct listener should run.
func LanListenerEnabled(s api.SyncSettings) bool {
	return s.LanDirect.Enabled || (s.TransportPolicy.Enabled && s.TransportPolicy.LanDirect)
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

func withDefaults(p api.ResourcePolicy) (api.ResourcePolicy, *fault.Error) {
	if slices.Min([]int64{
		p.MaxStoredBytes, int64(p.MaxReceived), int64(p.ReceivedTTL), int64(p.MaxOperations),
		int64(p.OperationTTL), int64(p.MaxSyncDedupEntries), int64(p.SyncDedupTTL),
		int64(p.MaxSubscriptions), int64(p.EventBuffer), int64(p.MaxSubmissions),
		int64(p.SubmissionTTL), int64(p.MaxSyncBackends),
	}) < 0 {
		return p, fault.New(api.CodeInvalidArgument, "resource policy values must not be negative")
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
		return p, fault.New(api.CodeInvalidArgument, "MaxSyncBackends must be between 1 and 32")
	}
	p.ReceivedTTL = cmp.Or(p.ReceivedTTL, 30*time.Minute)
	p.OperationTTL = cmp.Or(p.OperationTTL, 30*time.Minute)
	p.SyncDedupTTL = cmp.Or(p.SyncDedupTTL, 7*24*time.Hour)
	p.SubmissionTTL = cmp.Or(p.SubmissionTTL, 30*time.Minute)
	return p, nil
}
