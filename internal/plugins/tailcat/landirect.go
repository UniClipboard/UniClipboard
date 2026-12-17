package tailcat

import (
	"context"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func (p *Plugin) SetLANDirectHandler(handle func(peerID, sessionID string, frame wire.LANControl)) {
	if p.b != nil {
		p.b.SetLANDirectHandler(handle)
	}
}

func (p *Plugin) SetLANEndpointHandler(receive func(peerID, sessionID string, trustRevision uint64, frame wire.LANEndpoint), ready func(peerID, sessionID string)) {
	if p.b != nil {
		p.b.SetLANEndpointHandler(receive, ready)
	}
}

func (p *Plugin) SendLANEndpoint(ctx context.Context, peerID, sessionID string, frame wire.LANEndpoint) error {
	if p.b == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.SendLANEndpoint(ctx, peerID, sessionID, frame)
}

func (p *Plugin) LANDirectSession(peerID string) (sessionID string, supported bool) {
	if p.b == nil {
		return "", false
	}
	return p.b.LANDirectSession(peerID)
}

func (p *Plugin) LANDirectSessionDone(peerID, sessionID string) <-chan struct{} {
	if p.b == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	return p.b.LANDirectSessionDone(peerID, sessionID)
}

func (p *Plugin) SendLANDirectControl(ctx context.Context, peerID, sessionID string, frame wire.LANControl) error {
	if p.b == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.SendLANDirectControl(ctx, peerID, sessionID, frame)
}
