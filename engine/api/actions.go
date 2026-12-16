package api

import "github.com/uniclipboard/unic/plugin"

// ActionExportFile describes a validated host-owned file export intent for one
// source history part (effect="export_file").
type ActionExportFile struct {
	HistoryID     HistoryID `json:"history_id"`
	PartIndex     int       `json:"part_index"`
	SuggestedName string    `json:"suggested_name"`
	MIME          string    `json:"mime"`
}

// ActionEffect carries a bounded non-history result returned by RunAction
// ("open_url", "notify", or "export_file"). It is returned only in the
// synchronous response to the triggering caller and never written to events,
// logs, or telemetry.
type ActionEffect struct {
	Kind   string            `json:"kind"`             // open_url | notify | export_file
	URL    string            `json:"url,omitempty"`    // validated http(s) or mailto URL (effect="open_url")
	Notice string            `json:"notice,omitempty"` // validated single-line status notice (effect="notify")
	Export *ActionExportFile `json:"export,omitempty"` // validated source-part export intent (effect="export_file")
}

// CueAction is one content-free matched plugin Cue action metadata entry.
type CueAction struct {
	Key      string   `json:"key"`
	PluginID PluginID `json:"plugin_id"`
	Title    string   `json:"title"`
	Icon     string   `json:"icon,omitempty"`
	Priority int      `json:"priority,omitempty"`
}

// CueMatch is emitted when a persisted history commit completes. It never
// carries clipboard text, URLs, notices, or file paths.
type CueMatch struct {
	HistoryID  HistoryID   `json:"history_id"`
	OriginKind string      `json:"origin_kind"`
	ItemType   string      `json:"item_type"`
	Tags       []string    `json:"tags,omitempty"`
	Actions    []CueAction `json:"actions,omitempty"`
}

// CueMatchInput describes a persisted item for zero-wake in-memory Cue matching.
type CueMatchInput struct {
	OriginKind string
	ItemType   string
	Tags       []string
	Text       string
	SizeBytes  int64
	Formats    []string
}

// RunActionRequest names an action and the history item to run it on. The
// RequestID is idempotent like CommitContent's: a retry never runs it twice.
type RunActionRequest struct {
	CancelOnContext bool // opt in to cancel admitted work when the caller context ends
	RequestID       RequestID
	Key             string
	HistoryID       HistoryID
}

// ActionInfo describes one action a plugin offers.
type ActionInfo struct {
	Key         string                `json:"key"` // plugin ID + "/" + action ID
	PluginID    PluginID              `json:"plugin_id"`
	ID          string                `json:"id"`
	Title       string                `json:"title"`
	Icon        string                `json:"icon,omitempty"`
	Accepts     []string              `json:"accepts"` // text, image, files
	Effect      string                `json:"effect,omitempty"`
	Placements  []string              `json:"placements"`   // history.item_menu, history.toolbar, quick_panel, cue
	PostActions []string              `json:"post_actions"` // copy, notify, present, select, none
	Cue         *plugin.ActionCueSpec `json:"cue,omitempty"`
}

// LuaPluginSpec declares one Lua plugin. The host supplies the source; the
// engine never reads files. The script's returned table must repeat ID,
// Version, APIVersion and Capabilities exactly. Lua cannot be a sync backend.
type LuaPluginSpec struct {
	ID             string
	Version        string
	APIVersion     int
	Capabilities   []string
	ProcessorStage string
	Source         string
	Config         plugin.Config
	Disabled       bool
	Events         []string
	OnError        string // "continue" (default) or "block_sync"
}
