//go:build unic_e2e

package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/internal/landirect"
)

// LANInviteForE2E uses the host's stored key for an existing trusted peer.
func (e *Engine) LANInviteForE2E(peer string) (*landirect.PeerEndpoint, landirect.PeerAccess, error) {
	d, err := e.st.Device(peer)
	if err != nil || d.Trust != "trusted" {
		return nil, landirect.PeerAccess{}, landirect.ErrUnreachable
	}
	ep, err := landirect.NewPeerEndpoint(e.ident)
	return ep, landirect.PeerAccess{Trusted: [][]byte{d.PublicKey}}, err
}

func (e *Engine) AcceptLANForE2E(ctx context.Context, c *landirect.PeerConn, outgoing bool) (*devices.LANSession, error) {
	return e.dev.NegotiateLAN(ctx, c, outgoing)
}

func (e *Engine) WatchLANForE2E(ctx context.Context, peer string, l *discovery.Link) <-chan error {
	for _, b := range e.deliv.PeerProcs() {
		if coordinator := b.LAN(); coordinator != nil {
			return coordinator.Transport.ObservePeer(ctx, peer, l)
		}
	}
	return nil
}
