package session

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/clipstream"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type transferLogObserver struct {
	mu        sync.Mutex
	transfers []syncdiag.Record
}

func (o *transferLogObserver) SyncEpoch() uint64          { return 0 } // metrics disabled: local transfer log must still work
func (o *transferLogObserver) WakeSync()                  {}
func (o *transferLogObserver) RecordSync(syncdiag.Record) {}
func (o *transferLogObserver) LogSyncTransfer(r syncdiag.Record) {
	o.mu.Lock()
	o.transfers = append(o.transfers, r)
	o.mu.Unlock()
}

func TestSendEmitsLocalTransferLog(t *testing.T) {
	left, right := net.Pipe()
	defer func() { _ = left.Close() }()
	defer func() { _ = right.Close() }()

	obs := &transferLogObserver{}
	b := New(Config{Observer: obs})
	tok := strings.Repeat("a", 64)
	bc := &clipstream.DeadlineConn{Conn: left}
	s := &session{
		b: b, r: &runState{ctx: context.Background()},
		conn: left, w: wire.NewConn(bc), bodyConn: bc,
		connID: "c1", token: tok, peerID: "p1",
		clipAckCap: true,
		done:       make(chan struct{}), exited: make(chan struct{}),
		link: peerLinkCache{path: "derp"},
	}
	b.sessions["p1"] = s

	payload := []byte(strings.Repeat("x", 64<<10))
	peerDone := make(chan error, 1)
	go func() {
		rw := wire.NewConn(right)
		typ, raw, err := rw.ReadRaw()
		if err != nil {
			peerDone <- err
			return
		}
		if typ != "clip" {
			peerDone <- io.ErrUnexpectedEOF
			return
		}
		var clip wire.Clip
		if err := json.Unmarshal(raw, &clip); err != nil {
			peerDone <- err
			return
		}
		if _, err := io.Copy(io.Discard, rw.Body(int64(len(payload)))); err != nil {
			peerDone <- err
			return
		}
		time.Sleep(15 * time.Millisecond)
		s.handleClipAck([]byte(`{"t":"clip_ack","id":"w1","status":"received"}`))
		peerDone <- nil
	}()

	res, err := b.Send(context.Background(), rpc.Send{
		DispatchID: "d1", OperationID: "op1", PeerID: "p1",
		ConnectionID: "c1", SessionToken: tok, ContentHandle: "h1",
		Clip: rpc.Clip{
			WireID: "w1", Origin: "self", Hash: "abc",
			Parts: []rpc.ClipPart{{Index: 0, Kind: "file", Name: "sample.bin", Size: rpc.U64(len(payload))}},
		},
	}, stubSendSource{data: payload})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.ReceiptStage != rpc.ReceiptRemoteReceived {
		t.Fatalf("ReceiptStage = %q, want remote_received", res.ReceiptStage)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer read: %v", err)
	}

	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.transfers) != 1 {
		t.Fatalf("transfer logs = %d, want 1", len(obs.transfers))
	}
	got := obs.transfers[0]
	if !got.ValidTransferLog() {
		t.Fatalf("transfer log invalid: %+v", got)
	}
	if got.Direction != "outgoing" || got.ContentKind != "files" || got.Result != "succeeded" ||
		got.Path != "derp" || got.Declared != int64(len(payload)) || got.Bytes != int64(len(payload)) ||
		got.ReceiptStage != "remote_received" {
		t.Fatalf("unexpected transfer log: %+v", got)
	}
	if got.AckWait < 10*time.Millisecond {
		t.Fatalf("AckWait = %v, want >= 10ms", got.AckWait)
	}
}
