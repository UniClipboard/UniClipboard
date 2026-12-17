package lan

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/clipstream"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func (c *Conn) markClip(clip rpc.Clip) {
	files := slices.ContainsFunc(clip.Parts, func(p rpc.ClipPart) bool {
		return p.Kind == "file" || p.MIME == directory.MIME
	})
	c.owner.mu.Lock()
	c.clipFiles = files
	c.owner.mu.Unlock()
}

func (t *Transport) receiveClip(c *Conn, header []byte, requireGrant bool) {
	_ = clipstream.ReceiveLANClip(c.ctx, c.raw, c.wire, header, requireGrant, func(ctx context.Context, clip rpc.Clip) (rpc.ReceiveGrant, error) {
		c.markClip(clip)
		if !c.Authorized() {
			return rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}, nil
		}
		return t.receiver.OpenClip(ctx, c, clip)
	}, t.receiver.Receive)
}

// SendClip consumes the connection. Authorization permits a result query,
// never a second body, even when the original socket failed mid-write.
func (c *Conn) SendClip(ctx context.Context, msg rpc.Send, src plugin.SendSource, authorized func() bool) (rpc.SendResult, error) {
	c.markClip(msg.Clip)
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	res, err := clipstream.SendLANClip(ctx, c.raw, c.wire, msg, src, false)
	c.release()
	if err != nil && authorized() && ctx.Err() == nil {
		if c.owner.confirm(ctx, c.peer, msg.Clip.WireID, &msg.Clip.Hash) {
			res.ReceiptStage, err = rpc.ReceiptRemoteReceived, nil
		}
	}
	return res, err
}

func (t *Transport) replyClip(c *Conn, raw []byte) {
	var query wire.LANClipResultQuery
	if len(raw) > wire.MaxLANControl || json.Unmarshal(raw, &query) != nil || !query.Valid() || !c.Authorized() {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, controlTimeout)
	defer cancel()
	status := wire.ClipAckFailed
	if t.receiver.ClipReceived(c.peer, query.ID, query.Hash) {
		status = wire.ClipAckReceived
	}
	_ = c.writeFrame(ctx, wire.ClipAck{T: "clip_ack", ID: query.ID, Status: status})
}
