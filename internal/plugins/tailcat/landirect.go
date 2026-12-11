package tailcat

import (
	"context"
	"net"

	"github.com/uniclipboard/unic/internal/session"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func (*Plugin) NewLANWireStream(conn net.Conn) (net.Conn, *wire.Conn) {
	return session.NewLANWireStream(conn)
}

func (p *Plugin) SendLANClip(ctx context.Context, conn net.Conn, w *wire.Conn, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	if p.b == nil {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.SendLANClip(ctx, conn, w, msg, src)
}

func (*Plugin) ReceiveLANClip(ctx context.Context, conn net.Conn, w *wire.Conn, raw []byte, open func(context.Context, rpc.Clip) (rpc.ReceiveGrant, error), receive func(context.Context, string, plugin.ReceiveParts) (string, error)) error {
	return session.ReceiveLANClip(ctx, conn, w, raw, open, receive)
}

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
