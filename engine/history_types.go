package engine

import "github.com/uniclipboard/unic/sourceapp"

// Public history DTOs (history-contract.md, sdk-extension-contract.md §3).
// They describe persisted records and optional application icons. They never
// carry clipboard bodies, file names or paths.

type HistoryKind string
type HistoryOriginKind string
type HistorySyncState string

const (
	HistoryDirectory          HistoryKind = "directory"
	HistoryDirectoryReference HistoryKind = "directory_reference"
	HistoryText               HistoryKind = "text"
	HistoryImage              HistoryKind = "image"
	HistoryFiles              HistoryKind = "files"

	OriginKindLocalSystem  HistoryOriginKind = "local_system"
	OriginKindRemoteDevice HistoryOriginKind = "remote_device"
	OriginKindAction       HistoryOriginKind = "action"
	OriginKindExplicit     HistoryOriginKind = "explicit"
	OriginKindExternal     HistoryOriginKind = "external" // via an external channel; Origin.PluginID is the backend
	OriginKindMigration    HistoryOriginKind = "migration"

	HistorySyncNotRequested HistorySyncState = "not_requested"
	HistorySyncPending      HistorySyncState = "pending"
	HistorySyncSent         HistorySyncState = "sent"
	HistorySyncPartial      HistorySyncState = "partial"
	HistorySyncFailed       HistorySyncState = "failed"
	HistorySyncInterrupted  HistorySyncState = "interrupted"
)

type HistoryOrigin struct {
	Kind     HistoryOriginKind `json:"kind"`
	DeviceID DeviceID          `json:"device_id,omitempty"`
	PluginID PluginID          `json:"plugin_id,omitempty"`
}

type HistoryPartSummary struct {
	Available bool     `json:"available"`
	Kind      PartKind `json:"kind"`
	MIME      string   `json:"mime,omitempty"`
	Size      int64    `json:"size"`
}

// HistoryBackendSyncState is one backend's part in a record's sync. State is
// about the targets actually tried; Disposition is the decision taken at
// commit; ErrorCode a stable failure class. Nothing here says the other side
// received or applied anything.
type HistoryBackendSyncState struct {
	BackendID   PluginID           `json:"backend_id"`
	State       HistorySyncState   `json:"state"`
	Disposition BackendDisposition `json:"disposition"`
	ErrorCode   Code               `json:"error_code,omitempty"`
}

// HistoryTargetSyncState is the persisted delivery summary for one target
// device or channel on a history record. It omits transient byte progress,
// addresses, tokens, filenames, and content.
type HistoryTargetSyncState struct {
	BackendID      PluginID       `json:"backend_id"`
	TargetKind     SyncTargetKind `json:"target_kind"`
	TargetID       string         `json:"target_id"`
	PeerID         DeviceID       `json:"peer_id,omitempty"`
	State          TargetState    `json:"state"`
	ReceiptStage   ReceiptStage   `json:"receipt_stage,omitempty"`
	TransportRoute TransportRoute `json:"transport_route,omitempty"`
	ErrorCode      Code           `json:"error_code,omitempty"`
	UpdatedAtMs    int64          `json:"updated_at_ms,omitempty"`
}

type HistoryItem struct {
	ID                HistoryID              `json:"id"`
	Revision          uint64                 `json:"revision,string"`
	Kind              HistoryKind            `json:"kind"`
	Origin            HistoryOrigin          `json:"origin"`
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	CreatedAtMs       int64                  `json:"created_at_ms"`
	UpdatedAtMs       int64                  `json:"updated_at_ms"`
	LastUsedAtMs      int64                  `json:"last_used_at_ms,omitempty"`
	ExpiresAtMs       int64                  `json:"expires_at_ms"`
	Tags              []string               `json:"tags"`
	Parts             []HistoryPartSummary   `json:"parts"`
	TotalBytes        int64                  `json:"total_bytes"`
	SyncState         HistorySyncState       `json:"sync_state"`
	// BackendSyncStates is sorted by BackendID; empty when nothing was tried.
	BackendSyncStates []HistoryBackendSyncState `json:"backend_sync_states"`
	// SyncTargets is sorted by (BackendID, TargetKind, TargetID); empty when no
	// per-target delivery summary has been recorded.
	SyncTargets []HistoryTargetSyncState `json:"sync_targets"`
}

type HistoryFilter struct {
	Kinds           []HistoryKind
	Tags            []string
	OriginKinds     []HistoryOriginKind
	DeviceID        DeviceID
	CreatedFromMs   int64
	CreatedBeforeMs int64
}

type ListHistoryRequest struct {
	Limit  int // 0: 50; 1..200
	Cursor string
	Filter HistoryFilter
}

type HistoryPage struct {
	Items           []HistoryItem `json:"items"`
	NextCursor      string        `json:"next_cursor,omitempty"`
	HistoryRevision uint64        `json:"history_revision,string"`
}

type UpdateItemRequest struct {
	ID               HistoryID
	ExpectedRevision uint64
	Tags             *[]string
	ExpiresAtMs      *int64
}

type DeleteItemRequest struct {
	ID               HistoryID
	ExpectedRevision uint64
}

// HistoryOptions sets the storage budget at New. Cleanup rules are live Settings.
type HistoryOptions struct {
	MaxBytes int64 // optional additional history-only ceiling; defaults to ResourcePolicy.MaxStoredBytes
}
