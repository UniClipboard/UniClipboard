package lan

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/clipstream"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

// Conn binds a single local exchange to one introduction. The host sees only
// its authenticated peer, binding and lifetime. It cannot replace the stream.
type Conn struct {
	owner     *connections
	peer      string
	candidate candidate
	stream    *clipstream.LANStream
	ctx       context.Context
	cancel    context.CancelFunc
	write     chan struct{}
	closeOnce sync.Once
	incoming  bool
	clipFiles bool // protected by connections.mu
}

func (c *Conn) Peer() string             { return c.peer }
func (c *Conn) Binding() Binding         { return c.candidate.Binding }
func (c *Conn) Context() context.Context { return c.ctx }
func (c *Conn) Authorized() bool {
	return c.ctx.Err() == nil && c.owner.authorized(c.peer, c.candidate)
}

func (t *Transport) DialClip(ctx context.Context, peer string) (*Conn, string) {
	if t.endpoints == nil {
		return nil, "unsupported"
	}
	return t.Dial(ctx, peer)
}

func (t *connections) Dial(ctx context.Context, peer string) (*Conn, string) {
	rt, c, reason := t.route(peer)
	if rt == nil {
		return nil, reason
	}
	raw, reason := rt.endpoint.Dial(ctx, c.Addrs, c.CertFP)
	if raw == nil {
		return nil, reason
	}
	conn := t.attach(rt, peer, c, raw, false)
	if conn == nil {
		return nil, "attach_failed"
	}
	return conn, reason
}

func (t *connections) attach(rt *Listener, peer string, credential candidate, raw net.Conn, incoming bool) *Conn {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.listener != rt || !t.candidates[peer].sameCredential(credential) || len(t.conns) >= controlLimit {
		_ = raw.Close()
		return nil
	}
	ctx, cancel := context.WithDeadline(rt.ctx, time.UnixMilli(credential.ExpiresAtMS))
	c := &Conn{owner: t, peer: peer, candidate: credential, ctx: ctx, cancel: cancel, write: make(chan struct{}, 1), incoming: incoming}
	protocol := wire.LANClipProtocol
	if rt.endpoint != nil {
		protocol = rt.endpoint.Protocol()
	}
	c.stream = clipstream.NewLANWireStream(raw, protocol)
	if c.stream == nil {
		cancel()
		_ = raw.Close()
		return nil
	}
	t.conns[c] = struct{}{}
	context.AfterFunc(ctx, c.close)
	return c
}

func (c *Conn) close() {
	c.closeOnce.Do(func() {
		c.cancel()
		_ = c.stream.Close()
	})
}

func (c *Conn) release() {
	c.close()
	c.owner.mu.Lock()
	delete(c.owner.conns, c)
	if len(c.owner.conns) == 0 && c.owner.drained != nil {
		c.owner.drained()
	}
	c.owner.mu.Unlock()
}

func (c *Conn) writeFrame(ctx context.Context, frame any) error {
	select {
	case c.write <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return landirect.ErrUnreachable
	}
	defer func() { <-c.write }()
	if c.ctx.Err() != nil {
		return landirect.ErrUnreachable
	}
	deadline, _ := ctx.Deadline()
	_ = c.stream.SetWriteDeadline(deadline)
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	if err := c.stream.Wire.WriteJSON(frame); err != nil {
		c.close()
		return landirect.ErrUnreachable
	}
	_ = c.stream.SetWriteDeadline(time.Time{})
	return nil
}

// A file control link is either the exact negotiated Tailcat session or
// one authenticated local stream. Replies cannot migrate between them.
type link struct {
	peer, session string
	resume        bool
	local         *Conn
}

func (p link) close() {
	if p.local != nil {
		p.local.close()
	}
}

func (t *Transport) check(p link) Failure {
	if p.local != nil {
		if !p.local.Authorized() {
			return Unreachable
		}
		return ""
	}
	if t.Bridge == nil {
		return Unreachable
	}
	session, supported := t.LANDirectSession(p.peer)
	if session == "" || session != p.session {
		return Unreachable
	}
	if !supported {
		return Unsupported
	}
	return ""
}

func (t *Transport) allowed(p link, inbound bool) Failure {
	if reason := t.check(p); reason != "" {
		return reason
	}
	return t.peers.FilePolicy(p.peer, inbound)
}

func (t *Transport) send(ctx context.Context, p link, id string, frame wire.LANControl) error {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	frame.TransferID = id
	if p.local == nil {
		return t.SendLANDirectControl(ctx, p.peer, p.session, frame)
	}
	frame.V = wire.Version
	if !frame.Valid() {
		return landirect.ErrUnreachable
	}
	return p.local.writeFrame(ctx, frame)
}

func decodeControl(kind string, raw []byte) (wire.LANControl, bool) {
	var msg wire.LANControl
	ok := wire.IsLANControlType(kind) && len(raw) <= wire.MaxLANControl && json.Unmarshal(raw, &msg) == nil && msg.Valid()
	return msg, ok
}

func (t *Transport) read(c *Conn) {
	defer c.release()
	t.readFrames(c, "")
}

// One authenticated stream owns one file ID. A second offer, a role
// change or an unrelated cancellation cannot select another transfer.
func (t *Transport) readFrames(c *Conn, id string) {
	first := c.incoming
	if first {
		_ = c.stream.SetReadDeadline(time.Now().Add(offerTimeout))
	}
	p := link{peer: c.peer, local: c}
	for {
		read := c.stream.Wire.ReadLANControl
		if first && t.sessions == nil {
			read = c.stream.Wire.ReadRaw
		}
		kind, raw, err := read()
		if err != nil || !c.Authorized() {
			return
		}
		if first {
			_ = c.stream.SetReadDeadline(time.Time{})
			switch {
			case t.sessions == nil && kind == "clip":
				c.receiveClip(raw, t.Receiver)
				return
			case t.sessions == nil && kind == wire.LANClipResultQueryType:
				c.replyClip(t.Receiver, raw)
				return
			}
		}
		msg, ok := decodeControl(kind, raw)
		if !ok || first != (msg.T == wire.LANOffer || msg.T == wire.LANResultQuery) {
			return
		}
		if id != "" && id != msg.TransferID || !first && c.incoming && msg.T != wire.LANCancel {
			return
		}
		id = msg.TransferID
		if msg.T == wire.LANResultQuery {
			if p.resume || !t.replyFile(c.ctx, p, id) {
				return
			}
			p.resume = true
			_ = c.stream.SetReadDeadline(time.Now().Add(offerTimeout))
			continue
		}
		first = false
		t.handle(p, msg)
	}
}

// Recover a lost receipt over a fresh authenticated stream. File queries
// carry only the original ID. A clip must also match the original view.
func (t *connections) confirm(ctx context.Context, peer, id string, view *string) bool {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	c, _ := t.Dial(ctx, peer)
	if c == nil {
		return false
	}
	defer c.release()
	return c.confirm(ctx, id, view)
}

func (c *Conn) confirm(ctx context.Context, id string, view *string) bool {
	committed, _ := c.query(ctx, id, view)
	return committed
}

// Only independent file control may act on the second result. A rejected
// query, broken stream or unknown reply cannot prove non-publication.
func (c *Conn) query(ctx context.Context, id string, view *string) (committed, resumable bool) {
	var query interface{ Valid() bool } = wire.LANControl{T: wire.LANResultQuery, V: wire.Version, TransferID: id}
	if view != nil {
		query = wire.LANClipResultQuery{T: wire.LANClipResultQueryType, V: wire.Version, ID: id, Hash: *view}
	}
	if !query.Valid() || !c.Authorized() {
		return false, false
	}
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	if c.writeFrame(ctx, query) != nil {
		return false, false
	}
	deadline, _ := ctx.Deadline()
	_ = c.stream.SetReadDeadline(deadline)
	defer func() { _ = c.stream.SetReadDeadline(time.Time{}) }()
	kind, raw, err := c.stream.Wire.ReadLANControl()
	if err != nil || len(raw) > wire.MaxLANControl || !c.Authorized() {
		return false, false
	}
	if view != nil {
		var ack wire.ClipAck
		return kind == "clip_ack" && json.Unmarshal(raw, &ack) == nil && ack.ID == id && ack.Status == wire.ClipAckReceived, false
	}
	if kind == fileResume {
		var reply resumeReply
		return false, json.Unmarshal(raw, &reply) == nil && reply.T == fileResume && reply.V == fileVersion && reply.ID == id
	}
	msg, ok := decodeControl(kind, raw)
	return ok && msg.T == wire.LANComplete && msg.TransferID == id, false
}
