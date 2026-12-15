package delivery

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type hedgeBridge interface {
	SetHedgeHandler(func(string, string, wire.HedgeControl))
	HedgeAvailable(peer, conn string) bool
	SendHedgeControl(peer, conn string, msg wire.HedgeControl) bool
}

func (b *PeerBackend) peerDeliveryAuthorized(s devices.Session[operations.CatchupClipboard]) bool {
	binding, rev, ok := b.TrustedBinding(s.Peer)
	if !ok || rev != s.Trust || !binding.SyncEnabled {
		return false
	}
	b.s.rt.Lock()
	defer b.s.rt.Unlock()
	return b.s.rt.Active() && b.s.pol.Settings.Sync.Enabled
}

func (b *PeerBackend) hedgeAuthorized(s devices.Session[operations.CatchupClipboard]) bool {
	bridge, ok := b.pb.(hedgeBridge)
	if !ok || !bridge.HedgeAvailable(s.Peer, s.Connection) {
		return false
	}
	current, _ := b.Snapshot(s.Connection)
	return current.Active() && current.Peer == s.Peer && current.Trust == s.Trust && b.peerDeliveryAuthorized(s)
}

func (b *PeerBackend) handleHedgeControl(peer, conn string, msg wire.HedgeControl) {
	s, _ := b.Snapshot(conn)
	if s.Peer != peer || !b.hedgeAuthorized(s) {
		return
	}
	if msg.State == "query" {
		bridge := b.pb.(hedgeBridge)
		msg.State = b.s.inbound.HedgeResult(peer, msg.ID, msg.View)
		if b.hedgeAuthorized(s) {
			bridge.SendHedgeControl(peer, conn, msg)
		}
		return
	}
	b.controls.Report(peer, conn, msg)
}

// SendHedgeNotice sends a hedge state notice over authorized live sessions of backend.
func (s *Service) SendHedgeNotice(backend api.PluginID, sender, transfer, view, state string) {
	for _, b := range s.PeerProcs() {
		if b.id != backend {
			continue
		}
		bridge, ok := b.pb.(hedgeBridge)
		if !ok {
			return
		}
		for _, sess := range b.LiveTargets() {
			if sess.Peer == sender && b.hedgeAuthorized(sess) {
				bridge.SendHedgeControl(sess.Peer, sess.Connection, wire.HedgeControl{ID: transfer, View: view, State: state})
			}
		}
	}
}

func (d *peerTarget) hedge(parent context.Context, initial devices.Session[operations.CatchupClipboard]) (Fact, bool, error) {
	b, v := d.b, d.view
	bridge, ok := b.pb.(hedgeBridge)
	c := b.wireClipOf(v)
	if !ok || !c.HedgeEligible() || !b.hedgeAuthorized(initial) {
		return Fact{}, false, nil
	}
	plan, eligible := b.relayPlanForPeer(v, initial.Peer)
	if !eligible || !b.s.StartOnlineRelaySend(v.Set.Content) {
		return Fact{}, false, nil
	}
	plan.clip.Hedged = true
	view := plan.clip.HedgeView()
	hedge := Hedge{
		Controls: &b.controls, Initial: initial, ID: d.clip.WireID, View: view,
		Authorized: b.hedgeAuthorized, Survivor: b.Survivor, SendControl: bridge.SendHedgeControl,
		Progress: func(ctx context.Context, route api.TransportRoute, reason string) {
			d.log.FirstProgress(ctx, string(route), reason)
		},
		CheckBinding: func(s devices.Session[operations.CatchupClipboard]) error {
			if !b.peerDeliveryAuthorized(s) {
				return fault.New(api.CodePermissionDenied, "peer binding no longer allows this transfer")
			}
			return nil
		},
		Stream: func(ctx context.Context) (rpc.SendResult, error) {
			ev, err := d.sendOver(peerbackend.WithHedge(ctx, view), initial)
			return ev.result, err
		},
		Upload: func(ctx context.Context, reason string, cleanup func(func())) (Fact, error) {
			d.log.Route(ctx, string(api.RouteRelay), reason)
			plan.reservationCleanup = cleanup
			return b.sendViaRelay(ctx, plan, d.h, d.queued)
		},
	}
	if c.Parts[0].Name == content.MimePNG {
		hedge.ProgressBytes = v.Set.Total
	}
	d.log.Route(parent, string(api.RouteP2P), "small_payload")
	fact, cancelReservation, err := hedge.Run(parent)
	d.afterReceipt = func() {
		defer b.s.FinishOnlineRelaySend(v.Set.Content)
		if cancelReservation != nil {
			cancelReservation()
		}
	}
	return fact, true, err
}
