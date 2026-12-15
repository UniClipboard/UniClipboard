package host

import (
	"context"
	"fmt"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/extapi"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// pumpEvents turns the engine's events into the daemon's event stream. The
// engine's events only say what changed; this looks at what is different and
// emits the familiar peer-up, peer-down, pending, peers and code events.
// They carry names and kinds, never clipboard content.
func (n *Node) pumpEvents(ctx context.Context) {
	connected := map[engineapi.DeviceID]bool{}
	pending := map[engineapi.DeviceID]bool{}
	first := true
	receipts := map[engineapi.ReceiptID]bool{}
	for ctx.Err() == nil {
		sub, err := n.e.SubscribeEvents(ctx)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		snap := sub.Snapshot()
		// What is already there is not news, except after a resync, where
		// differences since the last look are.
		n.diffDevices(snap.Devices, connected, pending, !first)
		first = false
		for {
			ev, err := sub.Next(ctx)
			if err != nil {
				break
			}
			n.noteHeapActivity(ev.Kind)
			switch ev.Kind {
			case engineapi.EventDevices:
				if ds, err := n.e.ListDevices(ctx); err == nil {
					n.diffDevices(ds, connected, pending, true)
				}
				for _, o := range ev.Objects {
					switch o.Type {
					case "channel":
						n.hub.emit(api.Event{Kind: "channel", Info: o.ID})
					case "candidate":
						n.hub.emit(api.Event{Kind: "candidates", Info: o.ID})
					}
				}
			case engineapi.EventReceived:
				rs, e := n.e.ListReceived(ctx)
				if e == nil {
					live := map[engineapi.ReceiptID]bool{}
					for _, r := range rs {
						live[r.ReceiptID] = true
						if receipts[r.ReceiptID] {
							continue
						}
						if h := n.external.Load(); h != nil {
							h.Publish(extapi.Change{Source: "received", Ref: string(r.ReceiptID), Origin: "remote", Parts: r.Content.Parts})
						}
						info := "text"
						files := 0
						for _, p := range r.Content.Parts {
							if p.Kind == engineapi.PartFile {
								files++
							}
							if p.MIME == clip.PNG || clip.IsOriginalImage(p.MIME) {
								info = "image"
							}
						}
						if files > 0 {
							info = fmt.Sprintf("%d files", files)
						}
						peer := n.peerName(ctx, r.PeerID)
						if r.ChannelID != "" {
							peer = n.channelName(ctx, r.ChannelID)
						}
						n.hub.emit(api.Event{Kind: "received", Peer: peer, Info: info})
					}
					receipts = live
				}
			case engineapi.EventHistory:
				for _, o := range ev.Objects { // ids only: clients fetch the record again
					n.hub.emit(api.Event{Kind: "history", Info: o.ID})
				}
			case engineapi.EventOperations:
				for _, o := range ev.Objects {
					n.hub.emit(api.Event{Kind: "operations", Info: o.ID})
				}
			case engineapi.EventPairingCode:
				n.hub.emit(api.Event{Kind: "code"})
			case engineapi.EventAudit:
				n.hub.emit(api.Event{Kind: "audit"})
			}
		}
		_ = sub.Close()
	}
}

// diffDevices announces what changed in the device list since the last look.
func (n *Node) diffDevices(ds []engineapi.Device, connected, pending map[engineapi.DeviceID]bool, announce bool) {
	nowUp, nowPend := map[engineapi.DeviceID]bool{}, map[engineapi.DeviceID]bool{}
	for _, d := range ds {
		id := engineapi.DeviceID(d.ID)
		up, pend := devicePeer(d) && deviceConnected(d), devicePending(d)
		nowUp[id], nowPend[id] = up, pend
		if announce && up != connected[id] {
			kind := "peer-down"
			if up {
				kind = "peer-up"
			}
			n.hub.emit(api.Event{Kind: kind, Peer: d.DisplayName()})
		}
		if announce && pend && !pending[id] {
			info := ""
			for _, b := range d.Bindings {
				if b.Ticket {
					info = "code"
				}
			}
			n.hub.emit(api.Event{Kind: "pending", Peer: d.DisplayName(), Info: info})
		}
	}
	for id := range connected {
		delete(connected, id)
	}
	for id := range pending {
		delete(pending, id)
	}
	for id, v := range nowUp {
		connected[id] = v
	}
	for id, v := range nowPend {
		pending[id] = v
	}
	if announce {
		n.hub.emit(api.Event{Kind: "peers"}) // lists need a refresh
	}
}
