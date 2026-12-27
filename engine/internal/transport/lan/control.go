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

// Conn binds a single local exchange to one authorized session. The host sees only
// its authenticated peer, binding and lifetime. It cannot replace the stream.
type Conn struct {
	owner     *duplex
	stream    *clipstream.LANStream
	ctx       context.Context
	cancel    context.CancelFunc
	write     chan struct{}
	closeOnce sync.Once
	incoming  bool
	clipFiles bool // protected by owner.mu
}

func (c *Conn) Peer() string             { return c.owner.peer }
func (c *Conn) Binding() Binding         { return c.owner.binding }
func (c *Conn) Context() context.Context { return c.ctx }
func (c *Conn) Authorized() bool {
	return c.ctx.Err() == nil && c.owner.current()
}

func (d *duplex) attach(raw net.Conn, incoming bool) *Conn {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.retired || d.ctx.Err() != nil || len(d.conns) >= controlLimit {
		_ = raw.Close()
		return nil
	}
	ctx, cancel := context.WithCancel(d.ctx)
	c := &Conn{owner: d, ctx: ctx, cancel: cancel, write: make(chan struct{}, 1), incoming: incoming}
	c.stream = clipstream.NewLANWireStream(raw)
	d.conns[c] = struct{}{}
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
	_, err := c.tryWriteFrame(ctx, frame)
	return err
}

// The first result distinguishes an uncertain write from a closed stream
// that never reached the writer. Only the latter allows a replacement offer.
func (c *Conn) tryWriteFrame(ctx context.Context, frame any) (attempted bool, err error) {
	select {
	case c.write <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	case <-c.ctx.Done():
		return false, landirect.ErrUnreachable
	}
	defer func() { <-c.write }()
	if c.ctx.Err() != nil {
		return false, landirect.ErrUnreachable
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	deadline, _ := ctx.Deadline()
	_ = c.stream.SetWriteDeadline(deadline)
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	if err := c.stream.Wire.WriteJSON(frame); err != nil {
		c.close()
		return true, landirect.ErrUnreachable
	}
	_ = c.stream.SetWriteDeadline(time.Time{})
	return true, nil
}

// A file exchange and its replies belong to exactly one stream.
type link struct {
	peer   string
	resume bool
	local  *Conn
}

func (t *Transport) allowed(p link, inbound bool) Failure {
	if !p.local.Authorized() {
		return Unreachable
	}
	return t.FilePolicy(p.peer, inbound)
}

func (t *Transport) send(ctx context.Context, p link, id string, frame wire.LANControl) (attempted bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	frame.TransferID = id
	frame.V = wire.Version
	if !frame.Valid() {
		return false, landirect.ErrUnreachable
	}
	return p.local.tryWriteFrame(ctx, frame)
}

func decodeControl(kind string, raw []byte) (wire.LANControl, bool) {
	var msg wire.LANControl
	ok := wire.IsLANControlType(kind) && len(raw) <= wire.MaxLANControl && json.Unmarshal(raw, &msg) == nil && msg.Valid()
	return msg, ok
}

// One authenticated stream owns one file ID. A second offer, a role
// change or an unrelated cancellation cannot select another transfer.
func (t *Transport) readFrames(c *Conn, id string) {
	first := c.incoming
	if first {
		_ = c.stream.SetReadDeadline(time.Now().Add(offerTimeout))
	}
	p := link{peer: c.owner.peer, local: c}
	for {
		kind, raw, err := c.stream.Wire.ReadLANControl()
		if err != nil || !c.Authorized() {
			return
		}
		if first {
			_ = c.stream.SetReadDeadline(time.Time{})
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
