package lan

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/wire"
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

func (c *Conn) receiveClip(header []byte, receiver clipReceiver, negotiated imageCaps) {
	_ = c.stream.ReceiveLANClip(c.ctx, header, func(ctx context.Context, clip rpc.Clip) (rpc.ReceiveGrant, error) {
		c.markClip(clip)
		if !c.Authorized() || !negotiated.supports(clip.Parts) {
			return rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}, nil
		}
		return receiver.OpenClip(ctx, c, clip)
	}, receiver.Receive)
}

func (c *Conn) replyClip(receiver clipReceiver, raw []byte) {
	var query wire.LANClipResultQuery
	if len(raw) > wire.MaxLANControl || json.Unmarshal(raw, &query) != nil || !query.Valid() || !c.Authorized() {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, controlTimeout)
	defer cancel()
	status := wire.ClipAckFailed
	if receiver.ClipReceived(c.Peer(), query.ID, query.Hash) {
		status = wire.ClipAckReceived
	}
	_ = c.writeFrame(ctx, wire.ClipAck{T: "clip_ack", ID: query.ID, Status: status})
}
