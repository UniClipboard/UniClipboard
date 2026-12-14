package delivery

import (
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

type SyncTargetKind string

const (
	TargetDevice     SyncTargetKind = "device"
	TargetRepository SyncTargetKind = "repository"
	TargetGroup      SyncTargetKind = "group" // an external channel (0009)
)

type BackendDisposition string

const (
	BackendNotRequested     BackendDisposition = "not_requested"
	BackendDisabled         BackendDisposition = "disabled"
	BackendPolicyFiltered   BackendDisposition = "policy_filtered"
	BackendAutoFileTooLarge BackendDisposition = "auto_file_too_large"
	BackendNoTargets        BackendDisposition = "no_targets"
	BackendQueued           BackendDisposition = "queued"
	BackendFailed           BackendDisposition = "failed"
)

// BackendSubmissionResult is one backend's decision for a commit.
type BackendSubmissionResult struct {
	BackendID   ids.Plugin         `json:"backend_id"`
	Disposition BackendDisposition `json:"disposition"`
	Error       *fault.Error       `json:"error,omitempty"`
}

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
