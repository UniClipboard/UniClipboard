package delivery

import (
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
)

type (
	SyncTargetKind          = operations.SyncTargetKind
	BackendDisposition      = operations.BackendDisposition
	BackendSubmissionResult = operations.BackendSubmissionResult
)

const (
	TargetDevice     = operations.TargetDevice
	TargetRepository = operations.TargetRepository
	TargetGroup      = operations.TargetGroup

	BackendNotRequested     = operations.BackendNotRequested
	BackendDisabled         = operations.BackendDisabled
	BackendPolicyFiltered   = operations.BackendPolicyFiltered
	BackendAutoFileTooLarge = operations.BackendAutoFileTooLarge
	BackendNoTargets        = operations.BackendNoTargets
	BackendQueued           = operations.BackendQueued
	BackendFailed           = operations.BackendFailed
)

// Target names one target of one backend. id is public and opaque.
type Target struct {
	Backend         ids.Plugin
	Kind            SyncTargetKind
	ID              string
	ProviderOwnedID bool // the provider supplied the identifier instead of the host
}

// key identifies one live or persisted target. Provider ownership
// controls audit redaction and is not an extra component of target identity.
type key struct {
	Backend ids.Plugin
	Kind    SyncTargetKind
	ID      string
}

func (k Target) identity() key {
	return key{Backend: k.Backend, Kind: k.Kind, ID: k.ID}
}
