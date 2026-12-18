package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/landirect"
)

// nearbyRuntime is guarded by the runtime lock. Windows rotate independently
// of the network generation shared by established, authorized sessions.
type nearbyRuntime struct {
	network context.Context
	retire  context.CancelFunc
	window  *discovery.Window
}

func (n *nearbyRuntime) reset() bool {
	if n.retire == nil {
		return false
	}
	n.retire()
	*n = nearbyRuntime{}
	return true
}

// Nearby opens, reads, selects from or closes the current pairing window.
// Selection starts identity proof only. Both users must still call DecideLAN.
func (e *Engine) Nearby(ctx context.Context, req api.NearbyRequest) (api.NearbyState, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (api.NearbyState, error) {
		e.rt.Lock()
		defer e.rt.Unlock()
		n := &e.nearby
		if req.Action == "open" {
			if req.Window != "" || req.Handle != "" {
				return api.NearbyState{}, fault.New(api.CodeInvalidArgument, "unexpected selection")
			}
			s := e.pol.Settings.Sync
			if !e.rt.Active() || !e.rt.NetworkUp() || !s.Enabled || !syncpolicy.LanListenerEnabled(s) {
				return api.NearbyState{}, fault.New(api.CodeInvalidState, "LAN pairing is inactive")
			}
			if n.window != nil {
				n.window.Close()
			}
			if n.network == nil || n.network.Err() != nil {
				n.network, n.retire = context.WithCancel(e.rt.Run())
			}
			w := discovery.NewWindow(n.network)
			n.window = w
			network := n.network
			e.rt.Workers.Go(func() { e.runNearby(network, w) })
			return w.State(), nil
		}
		if req.Action != "select" && req.Handle != "" {
			return api.NearbyState{}, fault.New(api.CodeInvalidArgument, "unexpected selection")
		}
		if n.window == nil || req.Window != n.window.ID {
			return api.NearbyState{}, fault.New(api.CodeConflict, "pairing window changed")
		}
		switch req.Action {
		case "select":
			if !syncpolicy.OutboundLanDirect(e.pol.Settings.Sync) || !n.window.Select(req.Handle) {
				return api.NearbyState{}, fault.New(api.CodeConflict, "nearby selection unavailable")
			}
		case "close":
			n.window.Close()
		case "status":
		default:
			return api.NearbyState{}, fault.New(api.CodeInvalidArgument, "unknown nearby action")
		}
		return n.window.State(), nil
	})
}

func (e *Engine) runNearby(network context.Context, w *discovery.Window) {
	w.Run(network, e.ident, func(review context.Context, c *landirect.PeerConn, outgoing bool, ready func()) {
		session, err := e.dev.NegotiateLAN(review, c, outgoing)
		if err != nil || review.Err() != nil {
			return
		}
		_ = e.deliv.ServeNearby(network, session, func() {
			ready()
			e.ev.Publish(nil, api.EventDevices)
		})
		e.ev.Publish(nil, api.EventDevices)
	})
}
