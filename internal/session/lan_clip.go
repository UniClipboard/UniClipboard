package session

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
func NewLANWireStream(conn net.Conn) (net.Conn, *wire.Conn) {
	stream := &bodyDeadlineConn{Conn: conn}
	return stream, wire.NewConn(stream)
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
	ack, ok := parseClipAck(raw)
	if !ok || ack.ID != id {
		return lanClipAck{err: ErrProtocol}
	}
	return lanClipAck{frame: ack}
}

// SendLANClip sends one clip over an already authorized local stream. Neither
// the offer nor its body is repeated on this stream or another transport.
func (b *Backend) SendLANClip(ctx context.Context, conn net.Conn, w *wire.Conn, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	stream, ok := conn.(*bodyDeadlineConn)
	if !ok {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	// This stream has already been authenticated by the LAN coordinator.
	// Its authorization does not use a Tailcat session token.
	if err := msg.Clip.Validate(); err != nil {
		return rpc.SendResult{}, err
	}
	grant, err := authorizeClip(ctx, msg, src)
	if err != nil {
		return rpc.SendResult{}, err
	}
	parts, err := openWireParts(ctx, msg.Clip, src, grant.GrantID)
	defer parts.close()
	if err != nil {
		return rpc.SendResult{}, err
	}
	if ctx.Err() != nil {
		return rpc.SendResult{}, lanControlWriteError(ctx)
	}
	return sendLANClipBody(ctx, stream, w, msg.Clip, parts, src, grant.GrantID, b.ackBudget())
}

func sendLANClipBody(ctx context.Context, stream *bodyDeadlineConn, w *wire.Conn, c rpc.Clip, parts *wireSendParts, src plugin.SendSource, grantID string, ackTimeout time.Duration) (rpc.SendResult, error) {
	interrupt := func() { _ = stream.Close() }
	stop := context.AfterFunc(ctx, interrupt)
	defer stop()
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

	size, _ := clipMeasurement(c.Parts)
	progress := wire.BodyObservation{OnProgress: clipSendProgress(ctx, src, grantID, size)}
	stream.writingBody = true
	writeErr := w.SendClipFramed(writeCtx, wireClipHeader(c), parts.parts, &progress)
	stream.writingBody = false
	parts.close()
	var result rpc.SendResult
	if writeErr == nil {
		result = rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptLocalWritten}
		_ = src.ReportProgress(ctx, rpc.SendProgress{
			GrantID: grantID, Stage: rpc.SendStageAwaitingReceipt, BytesSent: rpc.U64(size), TotalBytes: rpc.U64(size),
		})
	} else {
		ackTimeout = min(ackTimeout, eventTimeout)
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
	if parts.err != nil {
		return result, parts.err
	}
	return result, lanClipIOError(ctx, errors.Join(writeErr, reply.err))
}

// ReceiveLANClip admits and receives one framed clip on a verified local
// stream. The Engine owns the peer binding, policy, commit and deduplication.
func ReceiveLANClip(ctx context.Context, conn net.Conn, w *wire.Conn, raw []byte, open func(context.Context, rpc.Clip) (rpc.ReceiveGrant, error), receive func(context.Context, string, plugin.ReceiveParts) (string, error)) error {
	stream, ok := conn.(*bodyDeadlineConn)
	if !ok {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	var m wire.Clip
	if json.Unmarshal(raw, &m) != nil || m.T != "clip" || !m.Framed || m.Hedged || m.Validate() != nil {
		return ErrProtocol
	}
	clip := rpcClip(&m)
	if clip.Validate() != nil {
		return ErrProtocol
	}
	stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer stop()
	stream.body = true
	defer func() { stream.body = false }()
	parts := wireRecvParts(w, &m, nil)
	ack := wire.ClipAck{T: "clip_ack", ID: m.ID, Status: wire.ClipAckDiscarded}
	grant, err := open(ctx, clip)
	if err != nil || grant.Decision != rpc.DecisionAccept || grant.ReceiveID == nil {
		if grant.Reason == rpc.CodeLimitExceeded {
			ack.Reason = rpc.CodeLimitExceeded
		}
		return discardLANClip(ctx, stream, w, parts, ack)
	}
	result, err := receive(ctx, *grant.ReceiveID, parts)
	switch {
	case err != nil:
		ack.Status = wire.ClipAckFailed
	case result == rpc.OutcomeCommit:
		if err = parts.drain(); err == nil {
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
	timer := time.AfterFunc(eventTimeout, func() { _ = conn.Close() })
	defer timer.Stop()
	if err := parts.drain(); err != nil {
		return lanClipIOError(ctx, err)
	}
	return nil
}

func writeLANClipAck(ctx context.Context, conn net.Conn, w *wire.Conn, ack wire.ClipAck) error {
	if ctx.Err() != nil {
		return lanControlWriteError(ctx)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(eventTimeout))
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
	return lanControlWriteError(ctx)
}
