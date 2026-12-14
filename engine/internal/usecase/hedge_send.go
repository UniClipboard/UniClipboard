package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const maxOnlineRelaySends = 4

type hedgeBridge interface {
	SetHedgeHandler(func(string, string, wire.HedgeControl))
	HedgeAvailable(peer, conn string) bool
	SendHedgeControl(peer, conn string, msg wire.HedgeControl) bool
}

func (b *peerProcBackend) peerDeliveryAuthorized(s session) bool {
	binding, rev, ok := b.TrustedBinding(s.Peer)
	if !ok || rev != s.Trust || !binding.SyncEnabled {
		return false
	}
	b.e.lifetime.Lock()
	defer b.e.lifetime.Unlock()
	return b.e.lifetime.Active() && b.e.settings.Sync.Enabled
}

func (b *peerProcBackend) hedgeAuthorized(s session) bool {
	bridge, ok := b.pb.(hedgeBridge)
	if !ok || !bridge.HedgeAvailable(s.Peer, s.Connection) {
		return false
	}
	current, _ := b.Snapshot(s.Connection)
	return current.Active() && current.Peer == s.Peer && current.Trust == s.Trust && b.peerDeliveryAuthorized(s)
}

func (b *peerProcBackend) handleHedgeControl(peer, conn string, msg wire.HedgeControl) {
	s, _ := b.Snapshot(conn)
	if s.Peer != peer || !b.hedgeAuthorized(s) {
		return
	}
	id := hedgeIdentity{peer, msg.ID}
	if msg.State == "query" {
		bridge := b.pb.(hedgeBridge)
		msg.State = b.e.hedgeResult(id, msg.View)
		if b.hedgeAuthorized(s) {
			bridge.SendHedgeControl(peer, conn, msg)
		}
		return
	}
	b.controls.Report(peer, conn, msg)
}

func (e *Node) startOnlineRelaySend(c *content.Object) bool {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if e.onlineRelaySends >= maxOnlineRelaySends {
		return false
	}
	e.onlineRelaySends++
	e.cs.Hold(c)
	return true
}

func (e *Node) finishOnlineRelaySend(c *content.Object) {
	e.cs.Drop(c)
	e.lifetime.Lock()
	e.onlineRelaySends--
	e.lifetime.Unlock()
}

func (d *peerDelivery) hedge(parent context.Context, initial session) (transferFact, bool, error) {
	b, v := d.b, d.view
	bridge, ok := b.pb.(hedgeBridge)
	clip := b.wireClipOf(v)
	if !ok || !clip.HedgeEligible() || !b.hedgeAuthorized(initial) {
		return transferFact{}, false, nil
	}
	plan, eligible := b.relayPlanForPeer(v, initial.Peer)
	if !eligible || !b.e.startOnlineRelaySend(v.Set.Content) {
		return transferFact{}, false, nil
	}
	plan.clip.Hedged = true
	view := plan.clip.HedgeView()
	hedge := delivery.Hedge[catchupClipboard, delivery.ReceiptStage, delivery.TransportRoute]{
		Controls: &b.controls, Initial: initial, ID: d.clip.WireID, View: view,
		Authorized: b.hedgeAuthorized, Survivor: b.Survivor, SendControl: bridge.SendHedgeControl,
		Progress: func(ctx context.Context, route delivery.TransportRoute, reason string) {
			d.log.FirstProgress(ctx, string(route), reason)
		},
		CheckBinding: func(s session) error {
			if !b.peerDeliveryAuthorized(s) {
				return fault.New(fault.PermissionDenied, "peer binding no longer allows this transfer")
			}
			return nil
		},
		Stream: func(ctx context.Context) (rpc.SendResult, error) {
			res, _, err := d.sendOver(peerbackend.WithHedge(ctx, view), initial)
			return res, err
		},
		Upload: func(ctx context.Context, reason string, cleanup func(func())) (transferFact, error) {
			d.log.Route(ctx, string(delivery.RouteRelay), reason)
			plan.reservationCleanup = cleanup
			return b.sendViaRelay(ctx, plan, d.h, d.queued)
		},
	}
	if clip.Parts[0].Name == content.MimePNG {
		hedge.ProgressBytes = v.Set.Total
	}
	d.log.Route(parent, string(delivery.RouteP2P), "small_payload")
	fact, cancelReservation, err := hedge.Run(parent)
	d.afterReceipt = func() {
		defer b.e.finishOnlineRelaySend(v.Set.Content)
		if cancelReservation != nil {
			cancelReservation()
		}
	}
	return fact, true, err
}
