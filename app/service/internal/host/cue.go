package host

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const maxCueLifetime = 30 * time.Second

type cueState struct {
	mu        sync.Mutex
	slot      *api.CueSlot
	createdAt time.Time
	timer     *time.Timer
	closed    bool
}

func (s *cueState) close() {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.slot = nil
	s.mu.Unlock()
}

func cloneCueSlot(slot *api.CueSlot) *api.CueSlot {
	if slot == nil {
		return nil
	}
	cp := *slot
	cp.Actions = slices.Clone(slot.Actions)
	return &cp
}

func (n *Node) onCueMatch(m engine.CueMatch) {
	if len(m.Actions) == 0 || m.HistoryID == "" {
		return
	}
	cfg := n.cfg.Current()
	if !cfg.Desktop.Cue.EnabledOrDefault() {
		return
	}
	ttl := time.Duration(cfg.Desktop.Cue.DurationOrDefault()) * time.Millisecond
	now := time.Now()
	actions := make([]api.CueActionItem, 0, len(m.Actions))
	for _, a := range m.Actions {
		if !cfg.PluginEnabled(string(a.PluginID)) {
			continue
		}
		actions = append(actions, api.CueActionItem{
			Key:      a.Key,
			PluginID: string(a.PluginID),
			Title:    a.Title,
			Icon:     a.Icon,
		})
	}
	if len(actions) == 0 {
		return
	}
	slot := &api.CueSlot{
		CueID:       randomID(),
		HistoryID:   string(m.HistoryID),
		Actions:     actions,
		ExpiresAtMs: now.Add(ttl).UnixMilli(),
	}
	n.cue.mu.Lock()
	if n.cue.closed {
		n.cue.mu.Unlock()
		return
	}
	if n.cue.timer != nil {
		n.cue.timer.Stop()
	}
	n.cue.slot = slot
	n.cue.createdAt = now
	cueID := slot.CueID
	n.cue.timer = time.AfterFunc(ttl, func() { n.expireCue(cueID) })
	n.cue.mu.Unlock()

	// Content-free event: carries only cue_id, never clipboard text or URLs.
	n.hub.emit(api.Event{Kind: "cue.updated", Info: cueID})
}

func (n *Node) expireCue(cueID string) {
	n.cue.mu.Lock()
	if n.cue.slot == nil || n.cue.slot.CueID != cueID {
		n.cue.mu.Unlock()
		return
	}
	n.cue.slot = nil
	n.cue.timer = nil
	n.cue.mu.Unlock()
	n.hub.emit(api.Event{Kind: "cue.cleared", Info: cueID})
}

// Cue returns the currently active Cue slot, or an empty CueState if none or expired.
func (n *Node) Cue(context.Context) (api.CueState, error) {
	nowMs := time.Now().UnixMilli()
	var expiredID string
	n.cue.mu.Lock()
	if n.cue.slot != nil && nowMs >= n.cue.slot.ExpiresAtMs {
		expiredID = n.cue.slot.CueID
		if n.cue.timer != nil {
			n.cue.timer.Stop()
			n.cue.timer = nil
		}
		n.cue.slot = nil
	}
	out := api.CueState{Slot: cloneCueSlot(n.cue.slot)}
	n.cue.mu.Unlock()
	if expiredID != "" {
		n.hub.emit(api.Event{Kind: "cue.cleared", Info: expiredID})
	}
	return out, nil
}

// DismissCue clears the active Cue slot if it matches cueID (idempotent no-op otherwise).
func (n *Node) DismissCue(_ context.Context, cueID string) error {
	if cueID == "" {
		return nil
	}
	var cleared bool
	n.cue.mu.Lock()
	if n.cue.slot != nil && n.cue.slot.CueID == cueID {
		if n.cue.timer != nil {
			n.cue.timer.Stop()
			n.cue.timer = nil
		}
		n.cue.slot = nil
		cleared = true
	}
	n.cue.mu.Unlock()
	if cleared {
		n.hub.emit(api.Event{Kind: "cue.cleared", Info: cueID})
	}
	return nil
}

// KeepAliveCue extends the active Cue slot TTL while hovered, bounded by maxCueLifetime.
func (n *Node) KeepAliveCue(_ context.Context, cueID string) (api.CueState, error) {
	if cueID == "" {
		return api.CueState{}, nil
	}
	cfg := n.cfg.Current()
	ttl := time.Duration(cfg.Desktop.Cue.DurationOrDefault()) * time.Millisecond
	now := time.Now()
	n.cue.mu.Lock()
	if n.cue.closed || n.cue.slot == nil || n.cue.slot.CueID != cueID {
		n.cue.mu.Unlock()
		return api.CueState{}, nil
	}
	hardDeadline := n.cue.createdAt.Add(maxCueLifetime)
	if !now.Before(hardDeadline) {
		n.cue.mu.Unlock()
		return api.CueState{Slot: cloneCueSlot(n.cue.slot)}, nil
	}
	nextExpiry := now.Add(ttl)
	if nextExpiry.After(hardDeadline) {
		nextExpiry = hardDeadline
	}
	n.cue.slot.ExpiresAtMs = nextExpiry.UnixMilli()
	if n.cue.timer != nil {
		n.cue.timer.Stop()
	}
	rem := time.Until(nextExpiry)
	if rem < time.Millisecond {
		rem = time.Millisecond
	}
	n.cue.timer = time.AfterFunc(rem, func() { n.expireCue(cueID) })
	out := api.CueState{Slot: cloneCueSlot(n.cue.slot)}
	n.cue.mu.Unlock()
	return out, nil
}

// TriggerCue atomically consumes the active Cue slot and executes the selected action.
func (n *Node) TriggerCue(ctx context.Context, req api.CueTriggerRequest) (api.CueTriggerResponse, error) {
	if len(req.RequestID) > 128 {
		return api.CueTriggerResponse{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "request_id too long"}
	}
	if req.RequestID == "" {
		req.RequestID = randomID()
	}
	nowMs := time.Now().UnixMilli()
	var expiredID string
	var consumed *api.CueSlot
	var actionKey string

	n.cue.mu.Lock()
	if n.cue.slot != nil && nowMs >= n.cue.slot.ExpiresAtMs {
		expiredID = n.cue.slot.CueID
		if n.cue.timer != nil {
			n.cue.timer.Stop()
			n.cue.timer = nil
		}
		n.cue.slot = nil
	}
	if n.cue.slot != nil {
		if req.CueID != "" && req.CueID != n.cue.slot.CueID {
			n.cue.mu.Unlock()
			return api.CueTriggerResponse{Triggered: false}, nil
		}
		if req.ActionKey == "" {
			if len(n.cue.slot.Actions) > 0 {
				actionKey = n.cue.slot.Actions[0].Key
			}
		} else {
			for _, a := range n.cue.slot.Actions {
				if a.Key == req.ActionKey {
					actionKey = a.Key
					break
				}
			}
			if actionKey == "" {
				n.cue.mu.Unlock()
				return api.CueTriggerResponse{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "action_key not in active cue"}
			}
		}
		consumed = cloneCueSlot(n.cue.slot)
		if n.cue.timer != nil {
			n.cue.timer.Stop()
			n.cue.timer = nil
		}
		n.cue.slot = nil
	}
	n.cue.mu.Unlock()

	if expiredID != "" {
		n.hub.emit(api.Event{Kind: "cue.cleared", Info: expiredID})
	}
	if consumed == nil || actionKey == "" {
		return api.CueTriggerResponse{Triggered: false}, nil
	}
	n.hub.emit(api.Event{Kind: "cue.cleared", Info: consumed.CueID})

	out, err := n.ExecuteAction(ctx, consumed.HistoryID, actionKey, api.ActionInput{
		RequestID:       req.RequestID,
		CancelOnContext: true,
	})
	if err != nil {
		return api.CueTriggerResponse{}, err
	}
	return api.CueTriggerResponse{Triggered: true, Result: &out}, nil
}
