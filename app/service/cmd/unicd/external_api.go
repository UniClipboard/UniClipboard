package main

import (
	"encoding/json"
	"net/http"

	"github.com/uniclipboard/unic/app/service/internal/host"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func showExternalAPIToken(n *host.Node) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		token, err := n.ExternalAPIToken()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: "cannot read external API token", Reason: "unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(api.ExternalAPIToken{Token: token})
	}
}

func ensureExternalAPIToken(n *host.Node) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		token, err := n.EnsureExternalAPIToken()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: "cannot generate external API token", Reason: "unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(api.ExternalAPIToken{Token: token})
	}
}

func rotateExternalAPIToken(n *host.Node) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		token, err := n.RotateExternalAPIToken()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: "cannot rotate external API token", Reason: "unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(api.ExternalAPIToken{Token: token})
	}
}
