//go:build unic_e2e

package engine

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
)

// PairLANForE2E supplies an explicit local hint in place of discovery.
// Both real hosts must still submit their decisions through the service.
func (e *Engine) PairLANForE2E(ctx context.Context, peer *Engine, trusted bool) error {
	a, err := landirect.NewPeerEndpoint(e.ident)
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	b, err := landirect.NewPeerEndpoint(peer.ident)
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	access := func(local, other *Engine) landirect.PeerAccess {
		if trusted {
			d, err := local.st.Device(other.ident.DeviceID())
			if err != nil {
				return landirect.PeerAccess{}
			}
			return landirect.PeerAccess{Trusted: [][]byte{d.PublicKey}}
		}
		return landirect.PeerAccess{PairUntil: time.Now().Add(time.Minute)}
	}
	done := make(chan error, 1)
	b.Serve(func() landirect.PeerAccess { return access(peer, e) }, func(c *landirect.PeerConn) {
		_, err := peer.dev.NegotiateLAN(ctx, c, false)
		done <- err
	})
	c, err := a.Dial(ctx, b.Addrs(), access(e, peer))
	if err != nil {
		return err
	}
	_, err = e.dev.NegotiateLAN(ctx, c, true)
	select {
	case remote := <-done:
		return errors.Join(err, remote)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// LANInviteForE2E uses the host's stored key for an existing trusted peer.
func (e *Engine) LANInviteForE2E(peer string) (*landirect.PeerEndpoint, landirect.PeerAccess, error) {
	d, err := e.st.Device(peer)
	if err != nil || d.Trust != "trusted" {
		return nil, landirect.PeerAccess{}, landirect.ErrUnreachable
	}
	ep, err := landirect.NewPeerEndpoint(e.ident)
	return ep, landirect.PeerAccess{Trusted: [][]byte{d.PublicKey}}, err
}

func (e *Engine) AcceptLANForE2E(ctx context.Context, c *landirect.PeerConn, outgoing bool) error {
	_, err := e.dev.NegotiateLAN(ctx, c, outgoing)
	return err
}
