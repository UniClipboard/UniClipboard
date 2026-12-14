package events

// Kind says which part of State changed.
type Kind string

const (
	Lifecycle       Kind = "lifecycle"
	Runtime         Kind = "runtime"
	Settings        Kind = "settings"
	Capabilities    Kind = "capabilities"
	PairingCode     Kind = "pairing_code"
	Operations      Kind = "operations"
	Submissions     Kind = "submissions"
	Received        Kind = "received"
	Apply           Kind = "apply"
	History         Kind = "history"
	Devices         Kind = "devices"
	Audit           Kind = "audit"
	ResourceWarning Kind = "resource_warning"
)

// ObjectRef points at something that changed; fetch details with a query.
type ObjectRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}
