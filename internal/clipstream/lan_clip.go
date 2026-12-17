package clipstream

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// NewLANWireStream preserves one buffered reader from the first control frame
// through the clip body. Only the body applies a per-I/O idle timeout.
func NewLANWireStream(conn net.Conn, protocol wire.LANProtocol) *LANStream {
	if protocol != wire.LANClipProtocol && protocol != wire.LANControlProtocol {
		return nil
	}
	stream := &LANStream{protocol: protocol}
	stream.Conn = conn
	stream.Wire = wire.NewConn(stream)
	return stream
}

// LANStream keeps the endpoint protocol fixed for both directions.
type LANStream struct {
	Wire *wire.Conn
	DeadlineConn
	protocol wire.LANProtocol
}

type lanClipAck struct {
	frame wire.ClipAck
	err   error
}

func readLANClipAck(w *wire.Conn, id string) lanClipAck {
	typ, raw, err := w.ReadRaw()
	if err != nil {
		return lanClipAck{err: err}
	}
	if typ != "clip_ack" || len(raw) > wire.MaxLANControl {
		return lanClipAck{err: ErrProtocol}
	}
	ack, ok := ParseClipAck(raw)
	if !ok || ack.ID != id {
		return lanClipAck{err: ErrProtocol}
	}
	return lanClipAck{frame: ack}
}

// SendLANClip sends one clip over an already authorized local stream. Neither
// the offer nor its body is repeated on this stream or another transport.
func (stream *LANStream) SendLANClip(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	// This stream has already been authenticated by the LAN coordinator.
	// Its authorization does not use a Tailcat session token.
	if err := msg.Clip.Validate(); err != nil {
		return rpc.SendResult{}, err
	}
	grant, err := Authorize(ctx, msg, src)
	if err != nil {
		return rpc.SendResult{}, err
	}
	parts, err := OpenParts(ctx, msg.Clip, src, grant.GrantID)
	if err != nil {
		return rpc.SendResult{}, err
	}
	defer parts.Close()
	if ctx.Err() != nil {
		return rpc.SendResult{}, ControlWriteError(ctx)
	}
	return stream.sendLANClipBody(ctx, msg.Clip, parts, src, grant.GrantID)
}

// Only the experimental ALPN exchanges clip_ready. Reject a stale grant,
// an unsolicited success receipt or any response for a different transfer.
func requestGrant(ctx context.Context, stream net.Conn, w *wire.Conn, c rpc.Clip, parts []wire.OutPart) (rpc.SendResult, error) {
	_ = stream.SetDeadline(time.Now().Add(EventTimeout))
	defer func() { _ = stream.SetDeadline(time.Time{}) }()
	if err := w.WriteFramedHeader(Header(c), parts); err != nil {
		return rpc.SendResult{}, lanClipIOError(ctx, err)
	}
	typ, raw, err := w.ReadRaw()
	if err != nil {
		return rpc.SendResult{}, lanClipIOError(ctx, err)
	}
	if len(raw) > wire.MaxLANControl {
		return rpc.SendResult{}, ErrProtocol
	}
	switch typ {
	case "clip_ack":
		ack, ok := ParseClipAck(raw)
		if ok && ack.ID == c.WireID && ack.Status == wire.ClipAckDiscarded {
			return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteDiscarded, Reason: ack.Reason}, nil
		}
	case "clip_ready":
		var ready wire.ClipAck
		if json.Unmarshal(raw, &ready) == nil && ready.ID == c.WireID && ready.Status == "" && ready.Reason == "" {
			return rpc.SendResult{}, nil
		}
	}
	return rpc.SendResult{}, ErrProtocol
}

func (stream *LANStream) sendLANClipBody(ctx context.Context, c rpc.Clip, parts *wireSendParts, src plugin.SendSource, grantID string) (rpc.SendResult, error) {
	w := stream.Wire
	interrupt := func() { _ = stream.Close() }
	stop := context.AfterFunc(ctx, interrupt)
	defer stop()
	ackTimeout := DefaultAckTimeout
	if stream.protocol == wire.LANClipProtocol {
		result, err := requestGrant(ctx, stream, w, c, parts.Parts)
		if err != nil || result.ReceiptStage != "" {
			return result, err
		}
	}
	writeCtx, cancelWrite := context.WithCancel(ctx)
	defer cancelWrite()
	ackDone := make(chan struct{})
	var reply lanClipAck
	go func() {
		defer close(ackDone)
		reply = readLANClipAck(w, c.WireID)
		if reply.frame.Status == wire.ClipAckDiscarded {
			cancelWrite()
		}
	}()
	defer func() { interrupt(); <-ackDone }()

	size, _ := Measure(c.Parts)
	progress := wire.BodyObservation{OnProgress: SendProgress(ctx, src, grantID, size)}
	stream.WritingBody = true
	var writeErr error
	if stream.protocol == wire.LANClipProtocol {
		writeErr = w.WriteFramedBody(writeCtx, parts.Parts, &progress)
	} else {
		writeErr = w.SendClipFramed(writeCtx, Header(c), parts.Parts, &progress)
	}
	stream.WritingBody = false
	parts.Close()
	var result rpc.SendResult
	if writeErr == nil {
		result = rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptLocalWritten}
		_ = src.ReportProgress(ctx, rpc.SendProgress{
			GrantID: grantID, Stage: rpc.SendStageAwaitingReceipt, BytesSent: rpc.U64(size), TotalBytes: rpc.U64(size),
		})
	} else {
		ackTimeout = min(ackTimeout, EventTimeout)
	}
	if err := stream.SetReadDeadline(time.Now().Add(ackTimeout)); err != nil {
		interrupt()
	}
	<-ackDone
	switch reply.frame.Status {
	case wire.ClipAckReceived:
		return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteReceived}, nil
	case wire.ClipAckDiscarded:
		return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteDiscarded, Reason: reply.frame.Reason}, nil
	}
	if parts.Err != nil {
		return result, parts.Err
	}
	return result, lanClipIOError(ctx, errors.Join(writeErr, reply.err))
}

// ReceiveLANClip admits and receives one framed clip on a verified local
// stream. The Engine owns the peer binding, policy, commit and deduplication.
func (stream *LANStream) ReceiveLANClip(ctx context.Context, raw []byte, open func(context.Context, rpc.Clip) (rpc.ReceiveGrant, error), receive func(context.Context, string, plugin.ReceiveParts) (string, error)) error {
	w := stream.Wire
	var m wire.Clip
	if json.Unmarshal(raw, &m) != nil || m.T != "clip" || !m.Framed || m.Hedged || m.Validate() != nil {
		return ErrProtocol
	}
	clip := RPCClip(&m)
	if clip.Validate() != nil {
		return ErrProtocol
	}
	stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer stop()
	stream.ReadingBody = true
	defer func() { stream.ReadingBody = false }()
	parts := NewReceiveParts(w, &m, nil)
	ack := wire.ClipAck{T: "clip_ack", ID: m.ID, Status: wire.ClipAckDiscarded}
	grant, err := open(ctx, clip)
	if err != nil || grant.Decision != rpc.DecisionAccept || grant.ReceiveID == nil {
		if grant.Reason == rpc.CodeLimitExceeded {
			ack.Reason = rpc.CodeLimitExceeded
		}
		return discardLANClip(ctx, stream, w, parts, ack)
	}
	if stream.protocol == wire.LANClipProtocol {
		if err := writeLANClipAck(ctx, stream, w, wire.ClipAck{T: "clip_ready", ID: m.ID}); err != nil {
			return err
		}
	}
	result, err := receive(ctx, *grant.ReceiveID, parts)
	switch {
	case err != nil:
		ack.Status = wire.ClipAckFailed
	case result == rpc.OutcomeCommit:
		if err = parts.Drain(); err == nil {
			ack.Status = wire.ClipAckReceived
		} else {
			ack.Status = wire.ClipAckFailed
		}
	case result == rpc.OutcomeDiscard:
		return discardLANClip(ctx, stream, w, parts, ack)
	default:
		ack.Status = wire.ClipAckFailed
	}
	return writeLANClipAck(ctx, stream, w, ack)
}

func discardLANClip(ctx context.Context, conn net.Conn, w *wire.Conn, parts *recvParts, ack wire.ClipAck) error {
	if err := writeLANClipAck(ctx, conn, w, ack); err != nil {
		return err
	}
	// Give the sender a chance to consume the receipt and terminate the body.
	// An authenticated peer cannot keep a rejected stream alive by writing.
	timer := time.AfterFunc(EventTimeout, func() { _ = conn.Close() })
	defer timer.Stop()
	if err := parts.Drain(); err != nil {
		return lanClipIOError(ctx, err)
	}
	return nil
}

func writeLANClipAck(ctx context.Context, conn net.Conn, w *wire.Conn, ack wire.ClipAck) error {
	if ctx.Err() != nil {
		return ControlWriteError(ctx)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(EventTimeout))
	err := w.WriteJSON(ack)
	_ = conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return lanClipIOError(ctx, err)
	}
	return nil
}

func lanClipIOError(ctx context.Context, err error) error {
	var ne net.Error
	if ctx.Err() == nil && errors.As(err, &ne) && ne.Timeout() {
		return rpc.NewError(rpc.CodeTimeout)
	}
	return ControlWriteError(ctx)
}

func ControlWriteError(ctx context.Context) error {
	switch err := ctx.Err(); {
	case errors.Is(err, context.Canceled):
		return rpc.NewError(rpc.CodeCancelled)
	case errors.Is(err, context.DeadlineExceeded):
		return rpc.NewError(rpc.CodeTimeout)
	default:
		return rpc.NewError(rpc.CodeUnavailable)
	}
}

var ErrProtocol = errors.New("peer speaks another protocol version")
