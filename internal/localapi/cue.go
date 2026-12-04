package api

import (
	"context"
	"net/url"
)

const (
	// CueActionKindHostOpen identifies a host-owned Quick Open action (key prefix "host.open/").
	CueActionKindHostOpen = "host_open"
	// CueActionKindPluginAction identifies a plugin-declared Action.
	CueActionKindPluginAction = "plugin_action"
)

// CueActionItem is one matched Action surfaced in the active Cue slot.
// It carries only display metadata, never clipboard text, URLs, or local paths.
type CueActionItem struct {
	Key      string `json:"key"`
	Kind     string `json:"kind,omitempty"`
	PluginID string `json:"plugin_id,omitempty"`
	Title    string `json:"title"`
	Icon     string `json:"icon,omitempty"`
}

// HostOpenEffect carries a validated host-owned Quick Open target resolved by
// unicd and executed by the graphical-session desktop process.
type HostOpenEffect struct {
	Target string `json:"target"` // uri | file | reveal
	Value  string `json:"value"`  // validated URI or cleaned absolute local path
}

// CueSlot is the single active in-memory Cue state owned by unicd.
type CueSlot struct {
	CueID       string          `json:"cue_id"`
	HistoryID   string          `json:"history_id"`
	Actions     []CueActionItem `json:"actions"`
	ExpiresAtMs int64           `json:"expires_at_ms"`
}

// CueState wraps the optional active CueSlot returned by GET /v1/cue.
type CueState struct {
	Slot *CueSlot `json:"slot,omitempty"`
}

// CueTriggerRequest triggers an action on the active Cue slot.
type CueTriggerRequest struct {
	CueID     string `json:"cue_id,omitempty"`
	ActionKey string `json:"action_key,omitempty"`
	RequestID string `json:"request_id"`
}

// CueTriggerResponse reports whether an active Cue slot was atomically consumed
// and executed, along with its ActionOutput (including any open_url Effect).
type CueTriggerResponse struct {
	Triggered bool          `json:"triggered"`
	Result    *ActionOutput `json:"result,omitempty"`
}

// CueBackend is implemented by the local service host to coordinate Action Cue.
type CueBackend interface {
	Cue(context.Context) (CueState, error)
	DismissCue(context.Context, string) error
	KeepAliveCue(context.Context, string) (CueState, error)
	TriggerCue(context.Context, CueTriggerRequest) (CueTriggerResponse, error)
}

// Cue returns the active Cue slot, or an empty CueState when none is active.
func (c *Client) Cue(ctx context.Context) (out CueState, err error) {
	err = c.do(ctx, "GET", "/v1/cue", nil, &out)
	return
}

// DismissCue dismisses the matching active Cue slot (idempotent no-op if already cleared).
func (c *Client) DismissCue(ctx context.Context, cueID string) error {
	return c.do(ctx, "POST", "/v1/cue/"+url.PathEscape(cueID)+"/dismiss", nil, nil)
}

// KeepAliveCue extends the active Cue slot TTL while hovered (bounded by the service cap).
func (c *Client) KeepAliveCue(ctx context.Context, cueID string) (out CueState, err error) {
	err = c.do(ctx, "POST", "/v1/cue/"+url.PathEscape(cueID)+"/keepalive", nil, &out)
	return
}

// TriggerCue atomically consumes the active Cue slot and executes the selected action.
func (c *Client) TriggerCue(ctx context.Context, req CueTriggerRequest) (out CueTriggerResponse, err error) {
	err = c.do(ctx, "POST", "/v1/cue/trigger", req, &out)
	return
}
