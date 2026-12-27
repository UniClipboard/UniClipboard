package api

import "context"

// Lifecycle is where an instance is in its life.
type Lifecycle string

const (
	LifecycleCreated  Lifecycle = "created"
	LifecycleStarting Lifecycle = "starting"
	LifecycleRunning  Lifecycle = "running"
	LifecycleStopping Lifecycle = "stopping"
	LifecycleStopped  Lifecycle = "stopped"
	LifecycleClosed   Lifecycle = "closed"
)

// RuntimeState tells the engine whether the host lets it use the network.
type RuntimeState string

const (
	RuntimeActive    RuntimeState = "active"
	RuntimeSuspended RuntimeState = "suspended"
)

// Ability is the availability of a host function.
type Ability string

const (
	AbilityAvailable          Ability = "available"
	AbilityPermissionRequired Ability = "permission_required"
	AbilityUnavailable        Ability = "unavailable"
	AbilityUnsupported        Ability = "unsupported"
)

// HostCapabilities is what the host can do right now. By default nothing.
type HostCapabilities struct {
	// AutoLANReview opts a live host into displaying automatic LAN-only reviews.
	AutoLANReview bool     `json:"auto_lan_review_v1,omitempty"`
	ReadFormats   []string `json:"read_formats"`  // MIME types the host can read from the clipboard
	WriteFormats  []string `json:"write_formats"` // MIME types the host can write
	ReadFiles     bool     `json:"read_files"`
	WriteFiles    bool     `json:"write_files"`
	Observe       Ability  `json:"observe"`                   // watching the clipboard for changes
	Apply         Ability  `json:"apply"`                     // writing received content
	DerivePNGFrom []string `json:"derive_png_from,omitempty"` // Source image MIME types eligible for a local PNG copy only.
}

// Capabilities is what the engine will actually do: the host's declaration,
// the formats the core supports, and their intersection.
type Capabilities struct {
	Host        HostCapabilities `json:"host"`
	CoreFormats []string         `json:"core_formats"`
	Effective   HostCapabilities `json:"effective"`
	// Restrictions explains why something is unavailable though the host could
	// do it: "not_running", "suspended", "sync_disabled".
	Restrictions []string `json:"restrictions,omitempty"`
}

// EventKind says which part of State changed.
type EventKind string

const (
	EventLifecycle       EventKind = "lifecycle"
	EventRuntime         EventKind = "runtime"
	EventSettings        EventKind = "settings"
	EventCapabilities    EventKind = "capabilities"
	EventPairingCode     EventKind = "pairing_code"
	EventOperations      EventKind = "operations"
	EventSubmissions     EventKind = "submissions"
	EventReceived        EventKind = "received"
	EventApply           EventKind = "apply"
	EventHistory         EventKind = "history"
	EventDevices         EventKind = "devices"
	EventAudit           EventKind = "audit"
	EventResourceWarning EventKind = "resource_warning"
)

// ObjectRef points at something that changed; fetch details with a query.
type ObjectRef struct {
	Type string `json:"type"` // "operation"
	ID   string `json:"id"`
}

// InstanceID changes with every New.
type InstanceID string

// Self identifies this device.
type Self struct {
	ID   DeviceID `json:"id"`
	Name string   `json:"name"`
}

// Event announces one change. It carries no content and no secrets. Events are
// hints: the State is the truth, so a consumer that misses one just re-reads.
type Event struct {
	InstanceID InstanceID  `json:"instance_id"`
	Revision   uint64      `json:"revision,string"`
	AtMs       int64       `json:"at_ms"`
	Kind       EventKind   `json:"kind"`
	Objects    []ObjectRef `json:"objects,omitempty"`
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
