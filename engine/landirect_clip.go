package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type lanClipBridge interface {
	NewLANWireStream(net.Conn) (net.Conn, *wire.Conn)
	SendLANClip(context.Context, net.Conn, *wire.Conn, rpc.Send, plugin.SendSource) (rpc.SendResult, error)
	ReceiveLANClip(context.Context, net.Conn, *wire.Conn, []byte, func(context.Context, rpc.Clip) (rpc.ReceiveGrant, error), func(context.Context, string, plugin.ReceiveParts) (string, error)) error
}

func (l *lanCoordinator) receiveClip(c *lanLocalConnection, header []byte) {
	if l.clips == nil {
		return
	}
	_ = l.clips.ReceiveLANClip(c.ctx, c.raw, c.wire, header, func(ctx context.Context, clip rpc.Clip) (rpc.ReceiveGrant, error) {
		l.markLocalClip(c, clip)
		if !l.candidateAuthorized(c.peer, c.candidate) {
			return rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}, nil
		}
		return l.b.openReceive(ctx, c.peer, clip, "", c)
	}, l.b.Receive)
}

// Once a local clip has been selected, an interrupted body can only recover
// a result for the same ID and content view. It never restarts the body.
func (l *lanCoordinator) sendClip(ctx context.Context, c *lanLocalConnection, v backendView, k targetKey, clip rpc.Clip, h backendHost) (DiagnosticResult, Code) {
	l.markLocalClip(c, clip)
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	src := &peerSendSource{b: l.b, v: v, local: c, h: h, key: k, totalBytes: v.set.total, partCount: len(v.set.parts)}
	defer src.close()
	msg := peerSendMessage(v, k.id, "", "", clip, l.b.id)
	res, err := l.clips.SendLANClip(ctx, c.raw, c.wire, msg, src)
	l.releaseLocal(c)
	if err != nil && src.authorized() && ctx.Err() == nil && l.lookupClipReceipt(ctx, k.id, clip) {
		res.ReceiptStage, err = rpc.ReceiptRemoteReceived, nil
	}
	if err != nil {
		if errors.Is(context.Cause(ctx), errPeerSendSuperseded) {
			h.Report(k, TargetSuperseded, nil)
			return "superseded", ""
		}
		h.ReportReceipt(k, TargetFailed, ReceiptStage(res.ReceiptStage), err)
		l.b.e.mu.Lock()
		outcome, code := diagnosticOutcome(l.b.e.sendFailure(err))
		l.b.e.mu.Unlock()
		return outcome, code
	}
	if res.ReceiptStage == rpc.ReceiptRemoteDiscarded {
		var cause error
		if res.Reason == rpc.CodeLimitExceeded {
			cause = newErr(CodeLimitExceeded, "receiver size limit exceeded")
		}
		h.ReportReceipt(k, TargetDiscarded, ReceiptStageRemoteDiscarded, cause)
		return "discarded", ""
	}
	h.ReportReceipt(k, TargetSent, ReceiptStageRemoteReceived, nil)
	return "succeeded", ""
}

func (l *lanCoordinator) markLocalClip(c *lanLocalConnection, clip rpc.Clip) {
	l.mu.Lock()
	c.clipFiles = slices.ContainsFunc(clip.Parts, func(part rpc.ClipPart) bool {
		return part.Kind == "file" || part.MIME == directory.MIME
	})
	l.mu.Unlock()
}

func (l *lanCoordinator) lookupClipReceipt(ctx context.Context, peer string, clip rpc.Clip) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c := l.dialLocal(ctx, peer)
	if c == nil {
		return false
	}
	defer l.releaseLocal(c)
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	query := wire.LANClipResultQuery{T: wire.LANClipResultQueryType, V: wire.Version, ID: clip.WireID, Hash: clip.Hash}
	if !query.Valid() || c.send(ctx, query) != nil {
		return false
	}
	deadline, _ := ctx.Deadline()
	_ = c.raw.SetReadDeadline(deadline)
	kind, raw, err := c.wire.ReadRaw()
	var ack wire.ClipAck
	return err == nil && kind == "clip_ack" && len(raw) <= wire.MaxLANControl && json.Unmarshal(raw, &ack) == nil &&
		ack.ID == query.ID && ack.Status == wire.ClipAckReceived && l.candidateAuthorized(peer, c.candidate)
}

func (l *lanCoordinator) replyClipResult(c *lanLocalConnection, raw []byte) {
	var query wire.LANClipResultQuery
	if len(raw) > wire.MaxLANControl || json.Unmarshal(raw, &query) != nil || !query.Valid() {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 3*time.Second)
	defer cancel()
	if !l.candidateAuthorized(c.peer, c.candidate) {
		return
	}
	e := l.b.e
	key := store.DedupKey{Source: c.peer, Transfer: query.ID, View: query.Hash}
	e.mu.Lock()
	_, pending := e.receives.ordinary[key]
	var seen bool
	if !pending {
		var err error
		seen, _, err = e.st.LookupDedup(key, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
		seen = err == nil && seen
	}
	e.mu.Unlock()
	status := wire.ClipAckFailed
	if seen {
		status = wire.ClipAckReceived
	}
	_ = c.send(ctx, wire.ClipAck{T: "clip_ack", ID: query.ID, Status: status})
}

func (l *lanCoordinator) canSendClip() bool {
	if l == nil || l.clips == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.local != nil
}

func (l *lanCoordinator) clipCandidate(peer string) bool {
	l.mu.Lock()
	candidate := l.candidates[peer]
	l.mu.Unlock()
	return candidate.CertFP != "" && l.candidateAuthorized(peer, candidate)
}
