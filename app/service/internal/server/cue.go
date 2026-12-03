package server

import (
	"encoding/json"
	"io"
	"net/http"

	api "github.com/uniclipboard/unic/internal/localapi"
)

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
}
