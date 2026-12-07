package tcnet

import (
	"net"
	"testing"
	"time"

	"tailscale.com/ipn/ipnstate"
)

func TestClassifyPeerStatus(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-5 * time.Second)
	stale := now.Add(-45 * time.Second)

	tests := []struct {
		name string
		peer *ipnstate.PeerStatus
		want string
	}{
		{name: "nil", peer: nil, want: "unknown"},
		{name: "inactive", peer: &ipnstate.PeerStatus{Active: false, LastWrite: fresh, CurAddr: "192.0.2.1:1234"}, want: "unknown"},
		{name: "stale", peer: &ipnstate.PeerStatus{Active: true, LastWrite: stale, CurAddr: "192.0.2.1:1234"}, want: "unknown"},
		{name: "direct", peer: &ipnstate.PeerStatus{Active: true, LastWrite: fresh, CurAddr: "192.0.2.1:1234", Relay: "sfo"}, want: "direct"},
		{name: "peer_relay", peer: &ipnstate.PeerStatus{Active: true, LastWrite: fresh, PeerRelay: "198.51.100.1:41641"}, want: "peer_relay"},
		{name: "derp", peer: &ipnstate.PeerStatus{Active: true, LastWrite: fresh, Relay: "sfo"}, want: "derp"},
		{name: "empty", peer: &ipnstate.PeerStatus{Active: true, LastWrite: fresh}, want: "unknown"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyPeerStatus(tc.peer, now); got != tc.want {
				t.Fatalf("classifyPeerStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClientPathFallback(t *testing.T) {
	a, b := net.Pipe()
	defer func() {
		_ = a.Close()
		_ = b.Close()
	}()
	if got := clientPath(nil); got != "unknown" {
		t.Fatalf("clientPath(nil) = %q, want unknown", got)
	}
	if got := clientPath(a); got != "unknown" {
		t.Fatalf("clientPath(pipe) = %q, want unknown", got)
	}
	var tr Transport
	if got := tr.Path(a, true); got != "unknown" {
		t.Fatalf("Path(pipe, true) = %q, want unknown", got)
	}
	if got := tr.PathSnapshot()(a, true); got != "unknown" {
		t.Fatalf("PathSnapshot()(pipe, true) = %q, want unknown", got)
	}
}
