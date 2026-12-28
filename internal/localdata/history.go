// Package localdata holds read-only records shared by local clients and their
// displays. It has no transport, configuration or service lifetime.
package localdata

import (
	engapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/sourceapp"
)

// HistoryPart describes one stored part; names and paths are not included.
type HistoryPart struct {
	Available bool   `json:"available"`
	Kind      string `json:"kind"` // "representation" or "file"
	MIME      string `json:"mime,omitempty"`
	Size      int64  `json:"size"`
}

// HistoryBackendSync is one sync backend's part in a record: what was decided,
// how the targets fared, and a stable failure class. It never says the other
// side received or applied the clip.
type HistoryBackendSync struct {
	BackendID   string `json:"backend_id"`
	State       string `json:"state"`       // not_requested, pending, sent, partial, failed, interrupted
	Disposition string `json:"disposition"` // the decision at commit, e.g. queued, policy_filtered
	ErrorCode   string `json:"error_code,omitempty"`
}

// HistoryTargetSync is the persisted delivery summary for one target device or
// external channel on a history record.
type HistoryTargetSync struct {
	BackendID      string `json:"backend_id"`
	TargetKind     string `json:"target_kind"`
	TargetID       string `json:"target_id"`
	PeerID         string `json:"peer_id,omitempty"`
	State          string `json:"state"`
	ReceiptStage   string `json:"receipt_stage,omitempty"`
	TransportRoute string `json:"transport_route,omitempty"`
	ErrorCode      string `json:"error_code,omitempty"`
	UpdatedAt      int64  `json:"updated_at_ms,omitempty"`
}

// HistoryItem is the local record of a clipboard entry, without its content.
type HistoryItem struct {
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	ID                string                 `json:"id"`
	Revision          uint64                 `json:"revision"`
	Kind              string                 `json:"kind"`   // "text", "image" or "files"
	Origin            string                 `json:"origin"` // "local_system", "remote_device", "action", "explicit" or "external"
	DeviceID          string                 `json:"device_id,omitempty"`
	DeviceName        string                 `json:"device_name,omitempty"`
	PluginID          string                 `json:"plugin_id,omitempty"` // backend for origin "external", plugin for "action"
	CreatedAt         int64                  `json:"created_at_ms"`
	UpdatedAt         int64                  `json:"updated_at_ms"`
	LastSeenAt        int64                  `json:"last_seen_at_ms"`
	LastUsedAt        int64                  `json:"last_used_at_ms,omitempty"`
	ExpiresAt         int64                  `json:"expires_at_ms"` // 0: never
	Tags              []string               `json:"tags"`
	Parts             []HistoryPart          `json:"parts"`
	TotalBytes        int64                  `json:"total_bytes"`
	SyncState         string                 `json:"sync_state"`
	Backends          []HistoryBackendSync   `json:"backends"`
	SyncTargets       []HistoryTargetSync    `json:"sync_targets,omitempty"`
}

// OccurredAt is the list time. Creation remains the lower bound for
// imported records and clients reading a profile without a later copy.
func (it HistoryItem) OccurredAt() int64 {
	return max(it.CreatedAt, it.LastSeenAt)
}

// Action is something a plugin can do to a history record when asked.
type Action struct {
	Key         string   `json:"key"` // e.g. "example.texttools/upper"
	PluginID    string   `json:"plugin_id"`
	Title       string   `json:"title"`
	Icon        string   `json:"icon,omitempty"`
	Accepts     []string `json:"accepts"`
	Placements  []string `json:"placements"`
	PostActions []string `json:"post_actions"`
}

type HistorySearchHit struct {
	Item    HistoryItem                 `json:"item"`
	Preview engapi.HistorySearchPreview `json:"preview"`
}
