package engine

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
)

func TestLANBindingUpgradeEndToEnd(t *testing.T) {
	a, b := pairedPair(t, nil)
	d, ok := listedDevice(a, b)
	if !ok || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != string(api.BackendTailcat) {
		t.Fatal("missing initial Tailcat authorization")
	}
	updateSettings(t, a.e, func(s *Settings) { s.Sync.LanDirect.Enabled = false })
	if err := a.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	opts, _ := newOpts(t, a.dir)
	e, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if err = e.Start(bg); err != nil {
		t.Fatal(err)
	}
	updateSettings(t, e, func(s *Settings) { s.Sync.LanDirect.Enabled = true })
	ds, err := e.ListDevices(bg)
	if err != nil || len(ds) != 1 || ds[0].Trust != d.Trust || len(ds[0].Bindings) != 1 {
		t.Fatal("upgrade changed approvals", err)
	}
	old := d.Bindings[0]
	got := ds[0].Bindings[0]
	if got.ID != old.ID || got.State != old.State || got.Policy != old.Policy || got.Revision != old.Revision || got.SyncEnabled != old.SyncEnabled {
		t.Fatal("Tailcat policy changed")
	}
	peer, err := e.st.Device(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := e.st.StageLANBinding("pending", d.ID, peer.PublicKey, peer.Revision, 64)
	if err != nil {
		t.Fatal(err)
	}
	req := api.BindingRequest{ID: pending.ID, ExpectedRevision: pending.Revision}
	if _, err = e.AuthorizeBinding(bg, req); err == nil {
		t.Fatal("legacy grant")
	}
	if _, err = e.ApproveDevice(bg, api.ApproveDeviceRequest{ID: d.ID, ExpectedFingerprint: d.Fingerprint, ExpectedRevision: peer.Revision, Bindings: []api.BindingRequest{req}}); err == nil {
		t.Fatal("legacy bulk grant")
	}
	lan, err := e.st.InstanceBinding(d.ID, store.LANInstance)
	if err != nil || lan.State != store.BindingPending || len(received(e)) != 0 {
		t.Fatal("unexpected authorization or delivery")
	}
	writeReceiveE2EReceipt(t, "lan-binding.json", map[string]any{"devices": len(ds), "existing_policy_preserved": true, "implicit_grants": 0, "blocked_legacy_operations": 2, "pending": 1})
}

// Exercise the same ticket redeemed by QR and code entry. Both reviewers
// must opt in before the independent LAN recognition handshake can succeed.
func TestUnifiedTicketEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs a LAN interface")
	}
	for _, mode := range []string{"both", "lan"} {
		t.Run(mode, func(t *testing.T) {
			a, b := newContentNode(t, nil), newContentNode(t, nil)
			start(t, a)
			start(t, b)
			ticket, err := a.e.ExportPairingTicket(bg)
			if err != nil {
				t.Fatal(err)
			}
			op, err := b.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "ticket", Ticket: ticket.Ticket})
			if err != nil {
				t.Fatal(err)
			}
			waitOp(t, b.e, op, api.PhaseSucceeded)
			var grant []byte
			for _, pair := range [][2]node{{a, b}, {b, a}} {
				local, remote := pair[0], pair[1]
				d, ok := listedDevice(local, remote)
				if !ok || len(d.Bindings) != 1 {
					t.Fatal("missing pending peer")
				}
				path := d.Bindings[0]
				_, err = local.e.ApproveDevice(bg, api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: d.Fingerprint, PairingScope: mode, Bindings: []api.BindingRequest{{ID: path.ID, ExpectedRevision: path.Revision}}})
				if err != nil {
					t.Fatal(err)
				}
				lan, err := local.e.st.InstanceBinding(d.ID, store.LANInstance)
				if err != nil || lan.State != store.BindingAuthorized || len(lan.RemoteContext) != 32 || (grant != nil && !bytes.Equal(grant, lan.RemoteContext)) {
					t.Fatal("missing matching LAN grants")
				}
				grant = lan.RemoteContext
				cross, err := local.e.st.Binding(path.ID)
				if err != nil || cross.SyncEnabled != (mode == "both") {
					t.Fatal("incorrect cross-network policy")
				}
			}
			if mode == "both" {
				eventually(t, "connected", func() bool { return connected(a, b) })
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			left, err := landirect.NewPeerEndpoint(a.e.ident)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = left.Close() }()
			right, err := landirect.NewPeerEndpoint(b.e.ident)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = right.Close() }()
			ready := make(chan error, 1)
			right.Serve(b.e.dev.RecognitionAccess, func(c *landirect.PeerConn) {
				defer func() { _ = c.Close() }()
				_, err := b.e.dev.LANReady(c, false)
				ready <- err
			})
			conn, err := left.Dial(ctx, right.Addrs(), a.e.dev.RecognitionAccess())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err = a.e.dev.LANReady(conn, true); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-ready:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			writeReceiveE2EReceipt(t, "ticket-"+mode+".json", map[string]any{"lan_ready": true, "matching_lan_grants": true, "scope": mode})
		})
	}
}
