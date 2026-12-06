package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func derpRecoveryRoutes(mux *http.ServeMux, backend api.Backend) {
	service, ok := backend.(interface {
		ExportDERPRecovery(context.Context, string, string) (api.DERPRecoveryTicket, error)
		JoinDERPRecovery(context.Context, string, string) error
	})
	if !ok {
		return
	}
	mux.HandleFunc("POST /v1/config/derp/recovery/ticket", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PeerID      string `json:"peer_id"`
			Fingerprint string `json:"fingerprint"`
		}
		if !readDERPRecoveryRequest(w, r, &req) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		ticket, err := service.ExportDERPRecovery(ctx, req.PeerID, req.Fingerprint)
		if err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		reply(w, http.StatusOK, ticket)
	})
	mux.HandleFunc("POST /v1/config/derp/recovery/join", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ticket      string `json:"ticket"`
			Fingerprint string `json:"fingerprint"`
		}
		if !readDERPRecoveryRequest(w, r, &req) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if err := service.JoinDERPRecovery(ctx, req.Ticket, req.Fingerprint); err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func readDERPRecoveryRequest(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil || dec.Decode(new(any)) != io.EOF {
		fail(w, http.StatusBadRequest, errors.New("invalid DERP recovery request"))
		return false
	}
	return true
}
