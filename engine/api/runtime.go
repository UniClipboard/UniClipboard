package api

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
	ReadFormats  []string `json:"read_formats"`  // MIME types the host can read from the clipboard
	WriteFormats []string `json:"write_formats"` // MIME types the host can write
	ReadFiles    bool     `json:"read_files"`
	WriteFiles   bool     `json:"write_files"`
	Observe      Ability  `json:"observe"` // watching the clipboard for changes
	Apply        Ability  `json:"apply"`   // writing received content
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
