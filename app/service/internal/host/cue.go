package host

import (
	"context"
	"slices"
	"strings"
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
	expiresAt := slot.ExpiresAtMs
	n.cue.timer = time.AfterFunc(ttl, func() { n.expireCue(cueID, expiresAt) })
	n.cue.mu.Unlock()

	// Content-free event: carries only cue_id, never clipboard text or URLs.
	n.hub.emit(api.Event{Kind: "cue.updated", Info: cueID})
}

func (n *Node) expireCue(cueID string, expiresAt int64) {
	n.cue.mu.Lock()
	if n.cue.slot == nil || n.cue.slot.CueID != cueID ||
		n.cue.slot.ExpiresAtMs != expiresAt {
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
	n.cue.mu.Lock()
	now := time.Now()
	if n.cue.closed || n.cue.slot == nil || n.cue.slot.CueID != cueID {
		n.cue.mu.Unlock()
		return api.CueState{}, nil
	}
	hardDeadline := n.cue.createdAt.Add(maxCueLifetime)
	if !now.Before(hardDeadline) || now.UnixMilli() >= n.cue.slot.ExpiresAtMs {
		n.cue.mu.Unlock()
		return api.CueState{}, nil
	}
	nextExpiry := now.Add(ttl)
	if nextExpiry.After(hardDeadline) {
		nextExpiry = hardDeadline
	}
	expiresAt := nextExpiry.UnixMilli()
	n.cue.slot.ExpiresAtMs = expiresAt
	if n.cue.timer != nil {
		n.cue.timer.Stop()
	}
	rem := time.Until(nextExpiry)
	if rem < time.Millisecond {
		rem = time.Millisecond
	}
	n.cue.timer = time.AfterFunc(rem, func() { n.expireCue(cueID, expiresAt) })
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

// DevTriggerCue synthesizes a Cue slot for local development (gated by UNIC_DEV_CUE=1).
// It commits text into history so clicking or pressing Space executes the real Action.
func (n *Node) DevTriggerCue(ctx context.Context, text string, custom []api.CueActionItem) (api.CueState, error) {
	if text == "" {
		text = "https://uniclipboard.app"
	}
	h, err := n.e.ImportContent(ctx, engine.ContentInput{
		Representations: []engine.RepresentationInput{{
			MIME:   engine.MimeText,
			Reader: strings.NewReader(text),
			Size:   int64(len(text)),
		}},
	})
	if err != nil {
		return api.CueState{}, err
	}
	sub, err := n.e.CommitContent(ctx, engine.CommitRequest{
		RequestID: engine.RequestID("dev-cue-" + randomID()),
		LeaseID:   h.LeaseID,
	})
	if err != nil {
		return api.CueState{}, err
	}
	var matched []engine.CueAction
	if len(custom) > 0 {
		for _, a := range custom {
			matched = append(matched, engine.CueAction{
				Key:      a.Key,
				PluginID: engine.PluginID(a.PluginID),
				Title:    a.Title,
				Icon:     a.Icon,
			})
		}
	} else {
		item, gerr := n.e.GetItem(ctx, sub.HistoryID)
		if gerr == nil {
			matched = n.e.MatchCueActions("remote_device", "text", item.Tags)
		}
	}
	if len(matched) == 0 {
		return api.CueState{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "no cue actions matched"}
	}
	n.onCueMatch(engine.CueMatch{
		HistoryID: sub.HistoryID,
		Actions:   matched,
	})
	return n.Cue(ctx)
}
