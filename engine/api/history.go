package api

import (
	"encoding/json"

	"github.com/uniclipboard/unic/sourceapp"
)

// HistoryAnnotationAsset describes one binary attachment owned by an annotation.
type HistoryAnnotationAsset struct {
	Key  string `json:"key"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
}

// HistoryAnnotation is one persisted derived annotation for a history record.
// Annotations are local-only, ordered by configured plugin priority, and never
// included in ordinary ListHistory metadata responses.
type HistoryAnnotation struct {
	PluginID      PluginID                 `json:"plugin_id"`
	Type          string                   `json:"type"`
	PluginVersion string                   `json:"plugin_version"`
	Payload       json.RawMessage          `json:"payload"`
	Assets        []HistoryAnnotationAsset `json:"assets,omitempty"`
	UpdatedAtMs   int64                    `json:"updated_at_ms"`
}

type HistoryKind string

const (
	HistoryDirectory          HistoryKind = "directory"
	HistoryDirectoryReference HistoryKind = "directory_reference"
	HistoryText               HistoryKind = "text"
	HistoryImage              HistoryKind = "image"
	HistoryFiles              HistoryKind = "files"
)

type HistoryOriginKind string

const (
	OriginKindAppleHandoff HistoryOriginKind = "apple_handoff"
	OriginKindLocalSystem  HistoryOriginKind = "local_system"
	OriginKindRemoteDevice HistoryOriginKind = "remote_device"
	OriginKindAction       HistoryOriginKind = "action"
	OriginKindExplicit     HistoryOriginKind = "explicit"
	OriginKindExternal     HistoryOriginKind = "external"
	OriginKindMigration    HistoryOriginKind = "migration"
)

type HistorySearchSort string

const (
	HistorySearchSortCreatedAt HistorySearchSort = "created_at"
	HistorySearchSortRecentUse HistorySearchSort = "recent_use"
)

// Search is an explicit, bounded content read. Ordinary history DTOs remain metadata-only.
type HistorySearchType string

type HistoryTagMatch string

type HistoryFilter struct {
	Kinds           []HistoryKind
	Tags            []string
	OriginKinds     []HistoryOriginKind
	DeviceID        DeviceID
	CreatedFromMs   int64
	CreatedBeforeMs int64
}

// HistorySearchSource selects local, apple_handoff, remote_device, external, migration or device.
// The device kind requires an exact DeviceID. All other kinds require an
// empty DeviceID. The remote_device kind includes retained history from
// devices that have since been unpaired.
type HistorySearchSource struct {
	Kind     string   `json:"kind"`
	DeviceID DeviceID `json:"device_id,omitempty"`
}

type HistorySearchQuery struct {
	TextTerms       []string              `json:"text_terms,omitempty"`
	Types           []HistorySearchType   `json:"types,omitempty"`
	Tags            []string              `json:"tags,omitempty"`
	TagMatch        HistoryTagMatch       `json:"tag_match,omitempty"`
	Sources         []HistorySearchSource `json:"sources,omitempty"`
	Extensions      []string              `json:"extensions,omitempty"`
	CreatedFromMs   int64                 `json:"created_from_ms,omitempty"`
	CreatedBeforeMs int64                 `json:"created_before_ms,omitempty"`
	Sort            HistorySearchSort     `json:"sort,omitempty"`
}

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
	LastSeenAtMs      int64                  `json:"last_seen_at_ms"`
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

type HistoryImportResult struct {
	HistoryID       HistoryID `json:"history_id"`
	AlreadyImported bool      `json:"already_imported"`
}

type HistorySearchRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type HistorySearchPreview struct {
	Text       string               `json:"text"`
	Highlights []HistorySearchRange `json:"highlights"`
	MatchKind  string               `json:"match_kind,omitempty"`
}

type HistorySearchCandidatesRequest struct {
	Field  string `json:"field"`
	Prefix string `json:"prefix,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type HistorySearchCounts struct {
	Counts          []uint64 `json:"counts"`
	HistoryRevision uint64   `json:"history_revision,string"`
	EvaluatedAtMs   int64    `json:"evaluated_at_ms"`
}

type HistorySyncState string

const (
	HistorySyncNotRequested HistorySyncState = "not_requested"
	HistorySyncPending      HistorySyncState = "pending"
	HistorySyncSent         HistorySyncState = "sent"
	HistorySyncPartial      HistorySyncState = "partial"
	HistorySyncFailed       HistorySyncState = "failed"
	HistorySyncInterrupted  HistorySyncState = "interrupted"
)

// HistoryEnrichRequest requests high-priority on-demand or manual enrichment
// for an existing persisted history record.
type HistoryEnrichRequest struct {
	HistoryID HistoryID `json:"history_id"`
	PluginID  PluginID  `json:"plugin_id,omitempty"`
	Force     bool      `json:"force,omitempty"`
}

// ApplyHistoryRequest names a record to write to the system clipboard, with
// the observation position the host last reported (as for BeginApply).
type ApplyHistoryRequest struct {
	// UserRestore distinguishes explicit history restoration from Action application.
	UserRestore      bool
	HistoryID        HistoryID
	ExpectedEpoch    string
	ExpectedSequence uint64
	// AsImage requests a local PNG from one image file. It cannot be combined
	// with UserRestore or authorize a subsequent restore send.
	AsImage bool `json:"as_image,omitempty"`
}

// HistoryImportRequest is one immutable record from a local archive. Source
// and RecordID must be opaque identifiers, never paths or user content.
// Import is offline, durable, idempotent, and never invokes processors or sync.
type HistoryImportRequest struct {
	Source, RecordID         string
	CreatedAtMs, UpdatedAtMs int64
	Tags                     []string
	Content                  ContentInput
}

type HistorySearchRequest struct {
	Query  HistorySearchQuery `json:"query"`
	Cursor string             `json:"cursor,omitempty"`
	Limit  int                `json:"limit,omitempty"`
}

type HistorySearchHit struct {
	Item    HistoryItem          `json:"item"`
	Preview HistorySearchPreview `json:"preview"`
}

type HistorySearchPage struct {
	Hits            []HistorySearchHit `json:"hits"`
	NextCursor      string             `json:"next_cursor,omitempty"`
	HistoryRevision uint64             `json:"history_revision,string"`
	EvaluatedAtMs   int64              `json:"evaluated_at_ms"`
	IndexIncomplete bool               `json:"index_incomplete,omitempty"`
}

type HistorySearchCandidate struct {
	Value  string               `json:"value"`
	Label  string               `json:"label"`
	Source *HistorySearchSource `json:"source,omitempty"`
}

type HistorySearchCandidatesPage struct {
	Candidates      []HistorySearchCandidate `json:"candidates"`
	NextCursor      string                   `json:"next_cursor,omitempty"`
	HistoryRevision uint64                   `json:"history_revision,string"`
	EvaluatedAtMs   int64                    `json:"evaluated_at_ms"`
}

type HistorySearchCountsRequest struct {
	Queries []HistorySearchQuery `json:"queries"`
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
