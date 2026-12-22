package engine

import (
	"context"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

func TestNearbyOpenDeniedImmediatelyWithoutPairingLink(t *testing.T) {
	n := newNode(t, nil)
	start(t, n)

	// Wait for Start()'s initial idle reconcile loop to exit when there are no authorized peers.
	eventually(t, "initial nearby loop idle", func() bool {
		n.e.rt.Lock()
		defer n.e.rt.Unlock()
		return n.e.nearby.network == nil
	})

	n.e.rt.Lock()
	n.e.nearby.pairingLink = func() bool { return false }
	n.e.rt.Unlock()

	ctx := context.Background()
	state, err := n.e.Nearby(ctx, api.NearbyRequest{Action: "open"})
	if err != nil {
		t.Fatalf("Nearby(open) unexpected error: %v", err)
	}
	if state.Status != "denied" {
		t.Fatalf("Nearby(open) status = %q, want %q", state.Status, "denied")
	}
	if state.Window == "" {
		t.Fatal("Nearby(open) returned empty window ID")
	}
	if state.Label != "" {
		t.Fatalf("Nearby(open) label = %q, want empty", state.Label)
	}

	// Ensure follow-up status and close work cleanly on the denied window.
	polled, err := n.e.Nearby(ctx, api.NearbyRequest{Action: "status", Window: state.Window})
	if err != nil {
		t.Fatalf("Nearby(status) unexpected error: %v", err)
	}
	if polled.Status != "denied" {
		t.Fatalf("Nearby(status) = %q, want %q", polled.Status, "denied")
	}

	closed, err := n.e.Nearby(ctx, api.NearbyRequest{Action: "close", Window: state.Window})
	if err != nil {
		t.Fatalf("Nearby(close) unexpected error: %v", err)
	}
	if closed.Status != "closed" {
		t.Fatalf("Nearby(close) = %q, want %q", closed.Status, "closed")
	}

	// Ensure no background nearby loop was started while no pairing link existed.
	n.e.rt.Lock()
	hasLoop := n.e.nearby.network != nil
	n.e.rt.Unlock()
	if hasLoop {
		t.Fatal("expected nearby background loop to remain idle without pairing link")
	}
}
