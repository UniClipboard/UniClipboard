package devices

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/store"
)

const (
	TrustPending = "pending"
	TrustTrusted = "trusted"

	BindingPending    = "pending"
	BindingAuthorized = "authorized"

	PeerDevice  = "device"
	PeerChannel = "channel"

	SyncCompatibilityVersion uint32 = 1
)

type Connection string

const (
	Disconnected Connection = "disconnected"
	Connecting   Connection = "connecting"
	Connected    Connection = "connected"
)

type SyncDirection string

const (
	SyncDirectionBidirectional SyncDirection = "bidirectional"
	SyncDirectionSendOnly      SyncDirection = "send_only"
	SyncDirectionReceiveOnly   SyncDirection = "receive_only"
	SyncDirectionDisabled      SyncDirection = "disabled"
)

func (d SyncDirection) Valid() bool         { return store.ValidSyncDirection(string(d)) }
func (d SyncDirection) AllowsSend() bool    { return syncpolicy.Send.Permitted(string(d)) }
func (d SyncDirection) AllowsReceive() bool { return syncpolicy.Receive.Permitted(string(d)) }

type BindingSyncPolicy struct {
	Text   SyncDirection `json:"text"`
	Images SyncDirection `json:"images"`
	Files  SyncDirection `json:"files"`
}

func DefaultBindingSyncPolicy() BindingSyncPolicy {
	return FromStoreBindingPolicy(store.DefaultBindingPolicy())
}

func (p BindingSyncPolicy) Valid() bool { return ToStoreBindingPolicy(p).Valid() }

func (p BindingSyncPolicy) Normalized() BindingSyncPolicy {
	return FromStoreBindingPolicy(ToStoreBindingPolicy(p))
}

func FromStoreBindingPolicy(p store.BindingPolicy) BindingSyncPolicy {
	p = p.Normalized()
	return BindingSyncPolicy{
		Text:   SyncDirection(p.Text),
		Images: SyncDirection(p.Images),
		Files:  SyncDirection(p.Files),
	}
}

func ToStoreBindingPolicy(p BindingSyncPolicy) store.BindingPolicy {
	return store.BindingPolicy{
		Text:   string(p.Text),
		Images: string(p.Images),
		Files:  string(p.Files),
	}
}

type DeviceKind string

const (
	DeviceKindComputer DeviceKind = "computer"
	DeviceKindPhone    DeviceKind = "phone"
	DeviceKindTablet   DeviceKind = "tablet"
	DeviceKindUnknown  DeviceKind = "unknown"
)

type DeviceOS string

const (
	DeviceOSWindows DeviceOS = "windows"
	DeviceOSMacOS   DeviceOS = "macos"
	DeviceOSLinux   DeviceOS = "linux"
	DeviceOSiOS     DeviceOS = "ios"
	DeviceOSAndroid DeviceOS = "android"
	DeviceOSUnknown DeviceOS = "unknown"
)

type DeviceInfo struct {
	Kind DeviceKind `json:"kind"`
	OS   DeviceOS   `json:"os"`
}

func NormalizeDeviceInfo(info DeviceInfo) DeviceInfo {
	switch info.Kind {
	case DeviceKindComputer, DeviceKindPhone, DeviceKindTablet, DeviceKindUnknown:
	default:
		info.Kind = DeviceKindUnknown
	}
	switch info.OS {
	case DeviceOSWindows, DeviceOSMacOS, DeviceOSLinux, DeviceOSiOS, DeviceOSAndroid, DeviceOSUnknown:
	default:
		info.OS = DeviceOSUnknown
	}
	return info
}

type SyncCompatibilityStatus string

const (
	SyncCompatibilityUnknown     SyncCompatibilityStatus = "unknown"
	SyncCompatibilityMatch       SyncCompatibilityStatus = "match"
	SyncCompatibilityUpdatePeer  SyncCompatibilityStatus = "update_peer"
	SyncCompatibilityUpdateLocal SyncCompatibilityStatus = "update_local"
)

type SyncCompatibility struct {
	LocalVersion          uint32                  `json:"local_version"`
	PeerVersion           uint32                  `json:"peer_version,omitempty"`
	PeerVersionObservedMS int64                   `json:"peer_version_observed_ms,omitempty"`
	PeerVersionCached     bool                    `json:"peer_version_cached,omitempty"`
	Status                SyncCompatibilityStatus `json:"status"`
}

type Device struct {
	ID                string             `json:"id"`
	Name              string             `json:"name,omitempty"`
	ReportedName      string             `json:"reported_name,omitempty"`
	Fingerprint       string             `json:"fingerprint"`
	Trust             string             `json:"trust"`
	Info              *DeviceInfo        `json:"device_info,omitempty"`
	SyncCompatibility *SyncCompatibility `json:"sync_compatibility,omitempty"`
	Revision          int64              `json:"revision"`
	UpdatedMs         int64              `json:"updated_ms"`
	Bindings          []DeviceBinding    `json:"bindings,omitempty"`
}

func (d Device) DisplayName() string {
	if d.Name != "" {
		return d.Name
	}
	return d.ReportedName
}

type DeviceBinding struct {
	ID              string            `json:"id"`
	InstanceID      string            `json:"instance_id"`
	State           string            `json:"state"`
	SyncEnabled     bool              `json:"sync_enabled"`
	Policy          BindingSyncPolicy `json:"policy"`
	Revision        int64             `json:"revision"`
	LastActiveMs    int64             `json:"last_active_ms,omitempty"`
	LastError       string            `json:"last_error,omitempty"`
	Connection      Connection        `json:"connection"`
	ConnectionPath  string            `json:"connection_path,omitempty"`
	LatencyMs       int64             `json:"latency_ms,omitempty"`
	LastCheckedMs   int64             `json:"last_checked_ms,omitempty"`
	Ticket          bool              `json:"ticket,omitempty"`
	RelayRouteReady bool              `json:"relay_route_ready,omitempty"`
}

type Channel struct {
	ID               string     `json:"id"`
	BackendID        ids.Plugin `json:"backend_id"`
	TargetKind       string     `json:"target_kind"`
	Name             string     `json:"name,omitempty"`
	ReportedName     string     `json:"reported_name,omitempty"`
	Enabled          bool       `json:"enabled"`
	AutoApply        bool       `json:"auto_apply"`
	RemoteRevocation bool       `json:"remote_revocation"`
	Revision         int64      `json:"revision"`
	UpdatedMs        int64      `json:"updated_ms"`
	LastActiveMs     int64      `json:"last_active_ms,omitempty"`
	LastError        string     `json:"last_error,omitempty"`
}

func (c Channel) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.ReportedName
}

type Peer struct {
	Kind    string   `json:"kind"`
	Device  *Device  `json:"device,omitempty"`
	Channel *Channel `json:"channel,omitempty"`
}

type Introducer struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

type Candidate struct {
	DeviceID         string       `json:"device_id"`
	BackendID        ids.Plugin   `json:"backend_id"`
	Name             string       `json:"name"`
	Introducers      []Introducer `json:"introducers"`
	LastSeenMs       int64        `json:"last_seen_ms"`
	Ignored          bool         `json:"ignored"`
	Requested        bool         `json:"requested"`
	RequestedUntilMs int64        `json:"requested_until_ms,omitempty"`
}

type (
	RenameDeviceRequest struct {
		ID               string
		ExpectedRevision int64
		Name             string
	}
	TrustDeviceRequest struct {
		ID                  string
		ExpectedRevision    int64
		ExpectedFingerprint string
	}
	BindingRequest struct {
		ID               string
		ExpectedRevision int64
	}
	ApproveDeviceRequest struct {
		ID                  string
		ExpectedRevision    int64
		ExpectedFingerprint string
		Bindings            []BindingRequest
	}
	SetBindingSyncRequest struct {
		ID               string
		ExpectedRevision int64
		Enabled          bool
	}
	SetBindingPolicyRequest struct {
		ID               string
		ExpectedRevision int64
		Policy           BindingSyncPolicy
	}
	UpdateBindingRequest struct {
		ID               string
		ExpectedRevision int64
		Enabled          *bool
		Policy           *BindingSyncPolicy
	}
	UnpairDeviceRequest struct {
		ID               string
		ExpectedRevision int64
	}
	AddChannelRequest struct {
		BackendID     ids.Plugin
		RemoteContext []byte
		ReportedName  string
	}
	RenameChannelRequest struct {
		ID               string
		ExpectedRevision int64
		Name             string
	}
	SetChannelEnabledRequest struct {
		ID               string
		ExpectedRevision int64
		Enabled          bool
	}
	SetChannelAutoApplyRequest struct {
		ID               string
		ExpectedRevision int64
		AutoApply        bool
	}
	RemoveChannelRequest struct {
		ID               string
		ExpectedRevision int64
	}
)

var deviceIDRe = regexp.MustCompile(`^[a-z2-7]{26}$`)

func ValidDeviceID(s string) bool { return deviceIDRe.MatchString(s) }

func ValidDeviceName(s string) bool {
	if len(s) > 64 || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func NormFingerprint(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

func StoreError(err error) *fault.Error {
	switch {
	case errors.Is(err, store.ErrDeviceNotFound), errors.Is(err, store.ErrBindingNotFound):
		return fault.New(fault.NotFound, "no such device or binding")
	case errors.Is(err, store.ErrDeviceConflict), errors.Is(err, store.ErrBindingConflict):
		return fault.New(fault.Conflict, "the device changed; reload it")
	case errors.Is(err, store.ErrIdentityConflict):
		return fault.New(fault.IdentityMismatch, "the device identity conflicts with a registered one")
	}
	return fault.Retryable(fault.New(fault.Unavailable, "the device database failed"))
}

func ChannelStoreError(err error) *fault.Error {
	switch {
	case errors.Is(err, store.ErrChannelNotFound):
		return fault.New(fault.NotFound, "no such channel")
	case errors.Is(err, store.ErrChannelConflict):
		return fault.New(fault.Conflict, "the channel changed; reload it")
	}
	return fault.Retryable(fault.New(fault.Unavailable, "the channel database failed"))
}
