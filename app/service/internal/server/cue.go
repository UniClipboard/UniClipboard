package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"

	api "github.com/uniclipboard/unic/internal/localapi"
)

type devCueBackend interface {
	DevTriggerCue(ctx context.Context, text string, actions []api.CueActionItem) (api.CueState, error)
}

func cueRoutes(mux *http.ServeMux, b api.Backend) {
	c, ok := b.(api.CueBackend)
	if !ok {
		return
	}
	mux.HandleFunc("GET /v1/cue", func(w http.ResponseWriter, r *http.Request) {
		state, err := c.Cue(r.Context())
		if err != nil {
			fail(w, 500, err)
			return
		}
		reply(w, 200, state)
	})
	mux.HandleFunc("POST /v1/cue/{cue_id}/dismiss", func(w http.ResponseWriter, r *http.Request) {
		if err := c.DismissCue(r.Context(), r.PathValue("cue_id")); err != nil {
			fail(w, 500, err)
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/cue/{cue_id}/keepalive", func(w http.ResponseWriter, r *http.Request) {
		state, err := c.KeepAliveCue(r.Context(), r.PathValue("cue_id"))
		if err != nil {
			fail(w, 500, err)
			return
		}
		reply(w, 200, state)
	})
	mux.HandleFunc("POST /v1/cue/trigger", func(w http.ResponseWriter, r *http.Request) {
		var req api.CueTriggerRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		d.DisallowUnknownFields()
		if err := d.Decode(&req); err != nil {
			fail(w, 400, &api.Error{Message: "invalid cue trigger request", Reason: "invalid_argument"})
			return
		}
		if err := d.Decode(&struct{}{}); err != io.EOF {
			fail(w, 400, &api.Error{Message: "trailing data in cue trigger request", Reason: "invalid_argument"})
			return
		}
		res, err := c.TriggerCue(r.Context(), req)
		if err != nil {
			fail(w, 500, err)
			return
		}
		reply(w, 200, res)
	})
	if os.Getenv("UNIC_DEV_CUE") == "1" {
		if dc, ok := b.(devCueBackend); ok {
			mux.HandleFunc("POST /v1/dev/cue", func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Text    string              `json:"text"`
					Actions []api.CueActionItem `json:"actions"`
				}
				d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
				d.DisallowUnknownFields()
				if err := d.Decode(&req); err != nil && err != io.EOF {
					fail(w, 400, &api.Error{Message: "invalid dev cue request", Reason: "invalid_argument"})
					return
				}
				state, err := dc.DevTriggerCue(r.Context(), req.Text, req.Actions)
				if err != nil {
					fail(w, 500, err)
					return
				}
				reply(w, 200, state)
			})
		}
	}
}
