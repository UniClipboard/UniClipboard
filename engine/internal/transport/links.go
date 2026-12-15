// Package transport shares peer routing and control frames across send and receive.
package transport

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// Peer exposes link capabilities without outbound queues or dispatch state.
type Peer interface {
	ID() api.PluginID
	SyncEnabled(string) bool
	PeerPlugin() plugin.PeerBackend
	PeerTransportPath(string) string
	SendHedgeNotice(sender, transfer, view, state string)
}

// Links iterates a stable snapshot in backend registration order.
type Links func(yield func(Peer) bool)

func (links Links) SendClipAck(backend api.PluginID, peer, transfer, status string) {
	for p := range links {
		if backend != "" && p.ID() != backend {
			continue
		}
		if bridge, ok := p.PeerPlugin().(plugin.PeerRelayHandoffBridge); ok {
			bridge.SendRelayClipAck(peer, transfer, status)
			return
		}
	}
}

func (links Links) PeerTransportPath(backendID api.PluginID, peerID string) string {
	if peerID == "" {
		return ""
	}
	var fallback string
	for pb := range links {
		if backendID != "" && pb.ID() != backendID {
			continue
		}
		tp := pb.PeerTransportPath(peerID)
		if IsKnownTransportPath(tp) {
			return tp
		}
		if tp != "" && fallback == "" {
			fallback = tp
		}
	}
	return fallback
}

// IsKnownTransportPath reports whether path is one of the canonical P2P link paths.
func IsKnownTransportPath(path string) bool {
	return path == "direct" || path == "derp" || path == "peer_relay"
}
