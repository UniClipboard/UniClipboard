package usecase

import (
	"context"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const tailcatInstance = string(BackendTailcat)
const OriginalImageUpgradeMessage = delivery.OriginalImageUpgradeMessage

type peerProcBackend = delivery.PeerBackend

// PeerInbound implementation on Node (moved to receive.Service in Slice G).
func (e *Node) OpenReceive(ctx context.Context, b *delivery.PeerBackend, o rpc.ReceiveOpen) (rpc.ReceiveGrant, error) {
	return e.peerOpenReceive(ctx, b, o)
}

func (e *Node) Receive(ctx context.Context, b *delivery.PeerBackend, receiveID string, parts plugin.ReceiveParts) (string, error) {
	return e.peerReceive(ctx, b, receiveID, parts)
}

func (e *Node) Introduce(ctx context.Context, b *delivery.PeerBackend, r rpc.Introduce) error {
	return e.peerIntroduce(ctx, b, r)
}

func (e *Node) HedgeResult(peer, id, view string) string {
	return e.hedgeResult(hedgeIdentity{peer, id}, view)
}

func (e *Node) OpenLANClip(ctx context.Context, b *delivery.PeerBackend, c *lan.Conn, clip rpc.Clip) (rpc.ReceiveGrant, error) {
	return e.openReceive(ctx, b, c.Peer(), clip, "", c)
}

func (e *Node) LANClipReceived(peer, transfer, view string) bool {
	return e.lanClipReceived(peer, transfer, view)
}

func (e *Node) LANFile(b *delivery.PeerBackend, peer, transfer string) lan.Inbox {
	return e.newLANInbox(b, peer, transfer)
}

func (e *Node) OnRelayHandoffOffer(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck {
	return e.relay.onHandoffOffer(peerID, offer)
}

func (e *Node) OnRelayHandoffChunk(peerID, transferID string, index int, ciphertext []byte, d time.Duration) plugin.RelayChunkAck {
	return e.relay.onHandoffChunk(peerID, transferID, index, ciphertext, d)
}

func (e *Node) CatchupBaseline() operations.CatchupClipboard {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.catchup.checkpoint(e.clipboardLifecycle.Checkpoint())
}

func (e *Node) RememberCatchup(peer ids.Device, candidateID string, sourceSeq uint64, baseline operations.CatchupClipboard, traceID string, expiresAt time.Time) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	e.catchup.remember(peer, catchupPending{
		candidateID:         candidateID,
		sourceSequence:      sourceSeq,
		clipboardCheckpoint: baseline,
		requestTraceID:      traceID,
		expiresAt:           expiresAt,
	}, time.Now())
}

func (e *Node) PairUsedBy(id ids.Plugin, token [32]byte, proof []byte) bool {
	return e.pairUsedBy(id, token, proof)
}

func (e *Node) lanStateDir() string { return filepath.Join(e.opts.DataDir, "lan-resume") }
