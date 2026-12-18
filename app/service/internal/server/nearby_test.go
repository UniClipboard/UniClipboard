package server

import (
	"context"
	"testing"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type nearbyBackend struct {
	api.Backend
	requests []engineapi.NearbyRequest
}

func (b *nearbyBackend) Nearby(_ context.Context, req engineapi.NearbyRequest) (engineapi.NearbyState, error) {
	b.requests = append(b.requests, req)
	return engineapi.NearbyState{Window: "w", Status: "scanning"}, nil
}

// Failures include leaking malformed input to Engine, dropping opaque handles,
// or treating the initial empty label as a failed open.
func TestNearbyClientHandler(t *testing.T) {
	b := &nearbyBackend{}
	c := api.NewClientWithHandler(Handler(b, nil))
	for _, req := range []engineapi.NearbyRequest{{Action: "open", Window: "w"}, {Action: "status"}, {Action: "select", Window: "w"}, {Action: "close", Window: "w", Handle: "x"}, {Action: "other"}} {
		if _, err := c.Nearby(t.Context(), req); err == nil {
			t.Fatal("accepted invalid request")
		}
	}
	if len(b.requests) != 0 {
		t.Fatal("invalid request reached backend")
	}
	for i, req := range []engineapi.NearbyRequest{{Action: "open"}, {Action: "status", Window: "w"}, {Action: "select", Window: "w", Handle: "opaque"}, {Action: "close", Window: "w"}} {
		got, err := c.Nearby(t.Context(), req)
		if err != nil || got.Window != "w" || got.Label != "" || len(b.requests) != i+1 || b.requests[i] != req {
			t.Fatalf("round trip %s: %v", req.Action, err)
		}
	}
}
