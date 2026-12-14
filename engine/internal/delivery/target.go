package delivery

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/operations"
)

type BackendSubmissionResult = operations.BackendSubmissionResult

// Target names one target of one backend. id is public and opaque.
type Target struct {
	Backend         api.PluginID
	Kind            api.SyncTargetKind
	ID              string
	ProviderOwnedID bool // the provider supplied the identifier instead of the host
}

// key identifies one live or persisted target. Provider ownership
// controls audit redaction and is not an extra component of target identity.
type key struct {
	Backend api.PluginID
	Kind    api.SyncTargetKind
	ID      string
}

func (k Target) identity() key {
	return key{Backend: k.Backend, Kind: k.Kind, ID: k.ID}
}
