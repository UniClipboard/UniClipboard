// Package api defines public data contracts shared by Engine and its services.
package api

// PluginID identifies a plugin instance. It is opaque and case-sensitive.
type PluginID string

// BackendTailcat is the ID of the built-in peer-to-peer backend.
const BackendTailcat PluginID = "builtin.tailcat"

type TransportKind string

const (
	TransportPeerSessions TransportKind = "peer_sessions"
	TransportObjectStore  TransportKind = "object_store"
)

// SyncTargetKind classifies a sync destination.
type SyncTargetKind string

const (
	TargetDevice     SyncTargetKind = "device"
	TargetRepository SyncTargetKind = "repository"
	TargetGroup      SyncTargetKind = "group"
)

// BackendDisposition is one backend's disposition for a commit.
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

// SyncBackendInfo describes a local runtime without secret transport addresses.
// State reports process/lifecycle availability, not remote connectivity.
type SyncBackendInfo struct {
	ID               PluginID      `json:"id"`
	ImplementationID string        `json:"implementation_id"`
	TransportKind    TransportKind `json:"transport_kind"`
	Pairing          bool          `json:"pairing"`
	ExternalChannels bool          `json:"external_channels"`
	State            string        `json:"state"`
}

// TransferBackendID identifies temporary transfers.
const TransferBackendID PluginID = "unic.transfer"

// TransferPart announces one part of an incoming transfer before any byte of it
// is read. Representations have a MIME type; files have a name.
type TransferPart struct {
	File bool
	MIME string
	Name string
	Size int64
}

// TransferOffer is what a temporary-transfer peer offers.
type TransferOffer struct {
	// TransferID and View identify the offer for duplicate detection.
	TransferID, View string
	Parts            []TransferPart
}

// TransferRepresentation is one fully received format.
type TransferRepresentation struct {
	MIME string
	Data []byte
}

// TransferFile is a received file written under TransferInbox.Dir.
type TransferFile struct {
	Name string
	Path string
	Size int64
}

// TransferContent is everything received, in offer order.
type TransferContent struct {
	Representations []TransferRepresentation
	Files           []TransferFile
}
