package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type fakeCueBackend struct {
	*fake
	slot      *api.CueSlot
	dismissed string
	triggered api.CueTriggerRequest
}

func (f *fakeCueBackend) Cue(context.Context) (api.CueState, error) {
	return api.CueState{Slot: f.slot}, nil
}
func (f *fakeCueBackend) DismissCue(_ context.Context, cueID string) error {
	f.dismissed = cueID
	if f.slot != nil && f.slot.CueID == cueID {
		f.slot = nil
	}
	return nil
}
func (f *fakeCueBackend) KeepAliveCue(_ context.Context, cueID string) (api.CueState, error) {
	if f.slot != nil && f.slot.CueID == cueID {
		f.slot.ExpiresAtMs += 5000
		return api.CueState{Slot: f.slot}, nil
	}
	return api.CueState{}, nil
}
func (f *fakeCueBackend) TriggerCue(_ context.Context, req api.CueTriggerRequest) (api.CueTriggerResponse, error) {
	f.triggered = req
	if f.slot == nil {
		return api.CueTriggerResponse{Triggered: false}, nil
	}
	f.slot = nil
	return api.CueTriggerResponse{
		Triggered: true,
		Result: &api.ActionOutput{
			Effect: &engine.ActionEffect{Kind: "open", Target: "uri", Value: "https://example.com"},
		},
	}, nil
}

func TestCueHTTPRoutes(t *testing.T) {
	fb := &fakeCueBackend{
		fake: &fake{},
		slot: &api.CueSlot{
			CueID:       "cue-1",
			HistoryID:   "hist-1",
			Actions:     []api.CueActionItem{{Key: "builtin.open/url", PluginID: "builtin.open", Title: "打开网页", Icon: "globe"}},
			ExpiresAtMs: 9999999999999,
		},
	}
	h := Handler(fb, nil)

	// GET /v1/cue
	rec := do(t, h, "GET", "/v1/cue", "")
	if rec.Code != 200 {
		t.Fatalf("GET /v1/cue status = %d", rec.Code)
	}
	var st api.CueState
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Slot == nil || st.Slot.CueID != "cue-1" {
		t.Fatalf("unexpected GET /v1/cue body: %s", rec.Body.String())
	}

	// Unknown field in POST /v1/cue/trigger must return 400.
	rec = do(t, h, "POST", "/v1/cue/trigger", `{"request_id":"r1","unknown":true}`)
	if rec.Code != 400 {
		t.Fatalf("unknown field expected 400, got %d", rec.Code)
	}

	// Trailing JSON must return 400.
	rec = do(t, h, "POST", "/v1/cue/trigger", `{"request_id":"r1"}{"extra":1}`)
	if rec.Code != 400 {
		t.Fatalf("trailing JSON expected 400, got %d", rec.Code)
	}

	// Valid POST /v1/cue/trigger
	rec = do(t, h, "POST", "/v1/cue/trigger", `{"cue_id":"cue-1","request_id":"r1"}`)
	if rec.Code != 200 {
		t.Fatalf("POST /v1/cue/trigger status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var trig api.CueTriggerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &trig); err != nil || !trig.Triggered || trig.Result == nil || trig.Result.Effect == nil || trig.Result.Effect.Value != "https://example.com" {
		t.Fatalf("unexpected trigger response: %s", rec.Body.String())
	}

	// POST /v1/cue/{cue_id}/dismiss
	rec = do(t, h, "POST", "/v1/cue/cue-1/dismiss", "")
	if rec.Code != 200 || fb.dismissed != "cue-1" {
		t.Fatalf("dismiss status=%d dismissed=%q", rec.Code, fb.dismissed)
	}
}
