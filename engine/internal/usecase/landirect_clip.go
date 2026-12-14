package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func (l *lanCoordinator) OpenClip(ctx context.Context, c *lan.Conn, clip rpc.Clip) (rpc.ReceiveGrant, error) {
	return l.openReceive(ctx, c.Peer(), clip, "", c)
}

func (l *lanCoordinator) sendClip(ctx context.Context, c *lan.Conn, v backendView, k delivery.Target, clip rpc.Clip, h delivery.DispatchReporter) (transferFact, error) {
	src := &peerSendSource{b: l.peerProcBackend, v: v, local: c, h: h, key: k, totalBytes: v.Set.Total, partCount: len(v.Set.Parts)}
	defer src.close()
	msg := peerSendMessage(v, k.ID, "", "", clip, l.id)
	result, err := c.SendClip(ctx, msg, src, src.authorized)
	if err != nil {
		return transferFact{Receipt: delivery.ReceiptStage(result.ReceiptStage)}, err
	}
	return transferFact{Receipt: delivery.ReceiptStage(delivery.PeerReceipt(result, true)), Reason: result.Reason}, nil
}

func (l *lanCoordinator) ClipReceived(peer, transfer, view string) bool {
	key := store.DedupKey{Source: peer, Transfer: transfer, View: view}
	e := l.e
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if _, pending := e.dedupInflight[key]; pending {
		return false
	}
	record := e.dedupRecord(key)
	seen, _, err := e.st.LookupDedup(key, record.NowMs, record.TTLMs)
	return err == nil && seen
}
