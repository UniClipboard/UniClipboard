// Package stack contains the Floating Stack display values and private role messages.
package stack

// DefaultCapacity is the maximum number of queued history references held in a
// Floating Stack session before auto-enqueue pauses.
const DefaultCapacity = 50

// Mode identifies how a Floating Stack session was entered and what happens
// after pasting the final card.
type Mode string

const (
	// ModeEmptyCollect enters with 0 items (or empty multi-select) and returns
	// to empty listening after pasting the final card until explicitly exited.
	ModeEmptyCollect Mode = "empty_collect"
	// ModeMultiSelect enters with pre-selected items from Quick Panel and
	// exits automatically after pasting the final card.
	ModeMultiSelect Mode = "multi_select"
)

// EventKind describes the most recent state transition for UI micro-interactions.
type EventKind string

const (
	EventNone             EventKind = ""
	EventStarted          EventKind = "started"
	EventEnqueued         EventKind = "enqueued"
	EventDuplicateIgnored EventKind = "duplicate_ignored"
	EventFull             EventKind = "full"
	EventNavigated        EventKind = "navigated"
	EventPasted           EventKind = "pasted"
	EventSkipped          EventKind = "skipped"
	EventCompleted        EventKind = "completed"
	EventExited           EventKind = "exited"
	EventPasteFailed      EventKind = "paste_failed"
)

// Entry is a lightweight history reference in the Floating Stack queue.
type Entry struct {
	HistoryID   string `json:"history_id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	TotalBytes  int64  `json:"total_bytes,omitempty"`
	Fingerprint string `json:"-"`
}

// StartRequest starts a Floating Stack session via Helper IPC or local call.
type StartRequest struct {
	Mode       Mode     `json:"mode,omitempty"`
	HistoryIDs []string `json:"history_ids,omitempty"`
}

// Snapshot is the immutable projection of the current Floating Stack session.
type Snapshot struct {
	Active          bool    `json:"active"`
	Mode            Mode    `json:"mode,omitempty"`
	DisplayModePref string  `json:"display_mode_pref,omitempty"`
	Items           []Entry `json:"items,omitempty"`
	Index           int     `json:"index"`
	Capacity        int     `json:"capacity"`
	Full            bool    `json:"full"`
	ShortcutsActive bool    `json:"shortcuts_active"`
	// Only advertise accelerators after the session registrar accepts them.
	PasteKey             string    `json:"paste_key,omitempty"`
	ExitKey              string    `json:"exit_key,omitempty"`
	ShortcutsPending     bool      `json:"-"`
	PasteInterceptActive bool      `json:"paste_intercept_active"`
	LastEvent            EventKind `json:"last_event,omitempty"`
	Error                string    `json:"error,omitempty"`
}

// Completed identifies the final frame after a multi-select session finishes.
func (s Snapshot) Completed() bool {
	return s.LastEvent == EventCompleted && !s.Active
}

// DisplayMode chooses between the primary click-through cursor-following
// stacked cards and the clickable bottom control bar fallback.
type DisplayMode uint8

const (
	DisplayCursorStack DisplayMode = iota
	DisplayControlBar
)
