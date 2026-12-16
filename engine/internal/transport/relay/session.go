package relay

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// The transport can finish a legacy handoff on a local write. Probes need
// chunk evidence. A P2P-first window also needs the final receipt.
type ackRequirement int

const (
	offerOnly ackRequirement = iota
	chunkReceipt
	WindowReceipts
)

// Session owns the two registrations for one envelope. A probe hands
// them to the writer intact. A P2P-first transfer can stop the writer
// and keep listening for the final receipt during HTTP upload.
type Session struct {
	Bridge           plugin.PeerRelayHandoffBridge
	Peer, TransferID string
	LargeFile        bool
	Wake             <-chan struct{}

	Ack                     <-chan string
	Done                    <-chan struct{}
	Records                 <-chan plugin.RelayChunkAck
	recordsClosed           <-chan struct{}
	release, releaseRecords func()
}

func (w *Session) Ready(required ackRequirement) bool {
	if w.Bridge == nil {
		return false
	}
	connected, handoff, clip, chunk := w.Bridge.PeerHandoffCaps(w.Peer)
	if !connected || !handoff || required >= chunkReceipt && !chunk || required == WindowReceipts && !clip {
		return false
	}
	if !w.LargeFile {
		return true
	}
	caps, ok := w.Bridge.(interface{ SupportsLargeFiles(string) bool })
	return ok && caps.SupportsLargeFiles(w.Peer)
}

// Wait returns a receipt from the previous session if it wins the reconnect.
func (w *Session) Wait(ctx context.Context, required ackRequirement, timeout time.Duration) (string, bool) {
	if w.Ready(required) {
		return "", true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for !w.Ready(required) {
		select {
		case status := <-w.Ack:
			return status, false
		case <-ctx.Done():
			return "", false
		case <-timer.C:
			return "", w.Ready(required)
		case <-w.Wake:
		}
	}
	return "", true
}

func (w *Session) Bind() {
	w.Close()
	ack, done, release, ok := w.Bridge.RegisterRelayClipAckWaiter(w.Peer, w.TransferID)
	if ok {
		w.Ack, w.Done, w.release = ack, done, release
	} else if release != nil {
		release()
	}
}

func (w *Session) BindRecords() bool {
	ch, done, release, ok := w.Bridge.RegisterRelayChunkAckWaiter(w.Peer, w.TransferID)
	if ok {
		w.Records, w.recordsClosed, w.releaseRecords = ch, done, release
	} else if release != nil {
		release()
	}
	return ok
}

// BindWindow requires both acknowledgements on the same authenticated session.
func (w *Session) BindWindow() bool {
	w.Bind()
	return w.Ack != nil && w.BindRecords() && w.Done == w.recordsClosed
}

func (w *Session) CloseRecords() {
	if w.releaseRecords != nil {
		w.releaseRecords()
	}
	w.Records, w.recordsClosed, w.releaseRecords = nil, nil, nil
}

func (w *Session) Close() {
	w.CloseRecords()
	if w.release != nil {
		w.release()
	}
	w.Ack, w.Done, w.release = nil, nil, nil
}

// Poll preserves a receipt already queued by a departing session.
func (w *Session) Poll() string {
	select {
	case status := <-w.Ack:
		return status
	default:
		return ""
	}
}

func Discarded(reason string) bool {
	switch reason {
	case "discarded", "policy", "limit_exceeded", "permission_denied":
		return true
	}
	return false
}

func Receipt(status string) string {
	switch status {
	case wire.ClipAckReceived:
		return rpc.ReceiptRemoteReceived
	case wire.ClipAckDiscarded:
		return rpc.ReceiptRemoteDiscarded
	}
	return ""
}
