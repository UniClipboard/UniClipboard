package engine

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/e2e/testderp"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/tcnet"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func TestLANBilateralApprovalEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs a LAN interface")
	}
	for _, mode := range []string{"silent", "relay-direct", "relay-offline", "relay-stalled", "relay-only",
		"relay-stale-lan", "relay-stale-direct", "relay-stale-timeout", "relay-stale-lost", "relay-stale-derp",
		"unified", "offline", "separated", "restart", "restricted", "fresh", "rediscover", "trusted", "crossed", "repair", "unpair", "cancel", "voted-expiry", "stale", "partial", "disjoint", "both"} {
		t.Run(mode, func(t *testing.T) {
			var a, b node
			separated := mode == "separated" || mode == "restart"
			withRelay := strings.HasPrefix(mode, "relay-")
			loss := mode == "silent" || withRelay
			unified := loss || separated || mode == "unified" || mode == "offline" || mode == "restricted"
			var resume chan struct{}
			var paths lossLab
			var online, ready [2]atomic.Bool
			var gateways [2]string
			if separated {
				relay, err := testderp.Start()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(relay.Close)
				for i, target := range []*node{&a, &b} {
					gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if !online[i].Load() {
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						}
						ready[i].Store(true)
						http.Redirect(w, r, relay.URL(), http.StatusTemporaryRedirect)
					}))
					t.Cleanup(gateway.Close)
					gateways[i] = gateway.URL
					*target = newContentNode(t, func(o *Options) {
						o.Plugins = []api.PluginInstance{{Builtin: true, Plugin: tailcat.NewWithOptions(tcnet.Options{DERPMapURL: gateway.URL})}}
					})
					start(t, *target)
				}
			} else if loss {
				if strings.HasPrefix(mode, "relay-stale-") {
					paths.race = &pathRace{mode: mode, lan: make(chan struct{}), peer: make(chan struct{})}
				}
				a, b = paths.start(t, withRelay)
				defer paths.resume()
			} else if unified {
				a, b = newContentNode(t, nil), newContentNode(t, nil)
				if mode == "offline" {
					resume = make(chan struct{})
					a.net.startBlock, b.net.startBlock = resume, resume
					defer func() {
						if resume != nil {
							close(resume)
						}
					}()
				}
				start(t, a)
				start(t, b)
			} else if mode == "trusted" || mode == "repair" {
				a, b = pairedPair(t, nil)
			} else {
				bare := func(o *Options) { o.Plugins = nil }
				a, b = newContentNode(t, bare), newContentNode(t, bare)
				start(t, a)
				start(t, b)
			}
			if mode == "repair" {
				offline := func(n node) node {
					if err := n.e.Close(bg); err != nil {
						t.Fatal(err)
					}
					e, err := New(bg, Options{DataDir: n.dir})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = e.Close(bg) })
					n.e = e
					start(t, n)
					return n
				}
				a, b = offline(a), offline(b)
				for _, n := range [][2]node{{a, b}, {b, a}} {
					peer, ok := listedDevice(n[0], n[1])
					if !ok || n[0].e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: peer.ID, ExpectedRevision: peer.Revision}) != nil {
						t.Fatal("unpair failed")
					}
				}
				a, b = offline(a), offline(b)
				for _, n := range [][2]node{{a, b}, {b, a}} {
					d, err := n[0].e.st.Device(n[1].e.ident.DeviceID())
					if err != nil || d.Trust != store.TrustRevoked {
						t.Fatal("lost tombstone before LAN")
					}
				}
			}
			if mode == "both" || mode == "partial" || mode == "disjoint" {
				for _, pair := range [][2]node{{a, b}, {b, a}} {
					local, remote := pair[0].e, pair[1].e
					d, err := local.st.AddDevice(remote.ident.DeviceID(), remote.ident.Public(), "")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = local.st.AddBinding("other", d.ID, string(api.BackendTailcat), []byte("peer")); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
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
			results := make(chan error, 2)
			access := func(remote node) landirect.PeerAccess {
				if mode == "trusted" {
					return landirect.PeerAccess{Trusted: [][]byte{remote.e.ident.Public()}}
				}
				return landirect.PeerAccess{PairUntil: time.Now().Add(time.Minute)}
			}
			var silent atomic.Bool
			right.Serve(func() landirect.PeerAccess { return access(a) }, func(c *landirect.PeerConn) {
				if loss {
					c.Conn = silentLANConn{c.Conn, &silent, paths.race}
				}
				session, e := b.e.dev.NegotiateLAN(ctx, c, false)
				results <- e
				if unified && e == nil {
					b.e.serveNearby(ctx, session, nil)
				}
			})
			if mode == "trusted" {
				cross := a.e.dev.RecognitionAccess()
				if len(cross.Recognize) != 0 || len(b.e.dev.RecognitionAccess().Recognize) != 0 {
					t.Fatal("cross-network trust leaked to LAN")
				}
				if c, e := left.Dial(ctx, right.Addrs(), cross); e == nil {
					_ = c.Close()
					t.Fatal("cross-network access dialed")
				}
				if c, e := left.Dial(ctx, right.Addrs(), landirect.PeerAccess{Trusted: [][]byte{a.e.ident.Public()}}); e == nil {
					_ = c.Close()
					t.Fatal("wrong endpoint identity admitted")
				}
				if len(results) != 0 {
					t.Fatal("unexpected setup")
				}
				for _, pair := range [][2]node{{a, b}, {b, a}} {
					d, ok := listedDevice(pair[0], pair[1])
					if !ok || d.LANRequestID != "" || len(d.Bindings) != 1 {
						t.Fatal("unsolicited LAN request")
					}
				}
				t.Log("cross_network_only=denied wrong_key=denied requests=0 sessions=0")
			}
			conn, err := left.Dial(ctx, right.Addrs(), access(b))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			reviewCtx := ctx
			if mode == "voted-expiry" {
				var stop context.CancelFunc
				reviewCtx, stop = context.WithTimeout(ctx, 2*time.Second)
				defer stop()
			}
			go func() {
				session, e := a.e.dev.NegotiateLAN(reviewCtx, conn, true)
				results <- e
				if unified && e == nil {
					a.e.serveNearby(ctx, session, nil)
				}
			}()
			if mode == "crossed" {
				left.Serve(func() landirect.PeerAccess { return access(b) }, func(c *landirect.PeerConn) { _, e := a.e.dev.NegotiateLAN(ctx, c, false); results <- e })
				reverse, err := right.Dial(ctx, left.Addrs(), access(a))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = reverse.Close() }()
				go func() { _, e := b.e.dev.NegotiateLAN(ctx, reverse, true); results <- e }()
				// Both ends of the nonpreferred socket finish before the surviving
				// review. Its callbacks cannot discard the surviving request.
				for range 2 {
					select {
					case err := <-results:
						if err == nil {
							t.Fatal("duplicate accepted")
						}
					case <-ctx.Done():
						t.Fatal("crossed requests did not converge")
					}
				}
			}
			review := func(n, other node, includeLAN, includeOther bool) api.LANDecision {
				var d api.Device
				eventually(t, "live LAN request", func() bool { d, _ = listedDevice(n, other); return d.LANRequestID != "" })
				req := api.LANDecision{RequestID: d.LANRequestID, Action: "allow", Approval: api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}}
				if d.Trust != store.TrustTrusted {
					req.Approval.ExpectedFingerprint = d.Fingerprint
				}
				for _, p := range d.Bindings {
					if (p.InstanceID == store.LANInstance && includeLAN) || (p.InstanceID != store.LANInstance && includeOther) {
						req.Approval.Bindings = append(req.Approval.Bindings, api.BindingRequest{ID: p.ID, ExpectedRevision: p.Revision})
					}
				}
				return req
			}
			ar := review(a, b, true, unified || mode == "partial" || mode == "both")
			br := review(b, a, mode != "disjoint", unified && mode != "restricted" || mode == "both" || mode == "disjoint")
			if unified && len(ar.Approval.Bindings) != 2 {
				t.Fatal("nearby review lacks cross-network proposal")
			}
			if mode == "repair" {
				d, e := a.e.st.Device(ar.Approval.ID)
				if e != nil || d.Trust != store.TrustRevoked {
					t.Fatal("revived before consent")
				}
			}
			if mode != "trusted" {
				bad := ar
				bad.Approval.ExpectedFingerprint = ""
				if a.e.DecideLAN(ctx, bad) == nil {
					t.Fatal("missing fingerprint admitted")
				}
			}
			if err = a.e.DecideLAN(ctx, ar); err != nil {
				t.Fatal(err)
			}
			if a.e.DecideLAN(ctx, ar) == nil {
				t.Fatal("duplicate consent")
			}
			if p, e := a.e.st.InstanceBinding(ar.Approval.ID, store.LANInstance); (mode == "repair" && !errors.Is(e, store.ErrBindingNotFound)) || (mode != "repair" && (e != nil || p.State != store.BindingPending)) {
				t.Fatal("unilateral authorization")
			}
			if len(a.e.dev.RecognitionAccess().Recognize) != 0 || len(b.e.dev.RecognitionAccess().Recognize) != 0 {
				t.Fatal("one vote enabled recognition")
			}
			if mode == "voted-expiry" {
				for range 2 {
					select {
					case err := <-results:
						if !errors.Is(err, context.DeadlineExceeded) {
							t.Fatal("missing expiry after one vote")
						}
					case <-ctx.Done():
						t.Fatal("expiry did not end both reviews")
					}
				}
				if a.e.DecideLAN(ctx, ar) == nil || b.e.DecideLAN(ctx, br) == nil ||
					len(a.e.dev.RecognitionAccess().Recognize)+len(b.e.dev.RecognitionAccess().Recognize) != 0 {
					t.Fatal("expired vote reused")
				}
				return
			}
			if mode == "cancel" {
				br.Action = "reject"
			}
			if mode == "unpair" {
				if err = a.e.UnpairDevice(ctx, api.UnpairDeviceRequest{ID: ar.Approval.ID, ExpectedRevision: ar.Approval.ExpectedRevision}); err != nil {
					t.Fatal(err)
				}
				select {
				case e := <-results:
					if e == nil {
						t.Fatal("revoked request authorized")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("revoked request still active")
				}
				if a.e.DecideLAN(ctx, ar) == nil {
					t.Fatal("late vote")
				}
				return
			}
			if mode == "stale" {
				if _, err = a.e.st.SetDeviceName(ar.Approval.ID, ar.Approval.ExpectedRevision, "changed"); err != nil {
					t.Fatal(err)
				}
			}
			if err = b.e.DecideLAN(ctx, br); err != nil {
				t.Fatal(err)
			}
			var failures int
			for range 2 {
				select {
				case e := <-results:
					if mode == "cancel" && errors.Is(e, context.DeadlineExceeded) {
						t.Fatal("rejection classified as expiry")
					}
					if e != nil {
						failures++
					}
				case <-ctx.Done():
					t.Fatal("request did not finish")
				}
			}
			if a.e.DecideLAN(ctx, ar) == nil {
				t.Fatal("late approval")
			}
			x, xe := a.e.st.InstanceBinding(ar.Approval.ID, store.LANInstance)
			y, ye := b.e.st.InstanceBinding(br.Approval.ID, store.LANInstance)
			if mode == "cancel" || mode == "stale" || mode == "disjoint" {
				if failures == 0 || x.State == store.BindingAuthorized && y.State == store.BindingAuthorized {
					t.Fatal("unexpected bilateral consent")
				}
				return
			}
			if failures != 0 || xe != nil || ye != nil || x.State != store.BindingAuthorized || y.State != store.BindingAuthorized || len(x.RemoteContext) != 32 || !bytes.Equal(x.RemoteContext, y.RemoteContext) {
				t.Fatalf("bilateral approval failed: failures=%d states=%s/%s", failures, x.State, y.State)
			}
			if mode == "rediscover" {
				// The isolated direct handshake above needs no discovery. Retire
				// both temporary endpoints before testing the saved LAN grants.
				cancel()
				_ = left.Close()
				_ = right.Close()
				verifyApprovedRediscovery(t, a, b)
				return
			}
			if mode == "partial" || mode == "both" || mode == "trusted" {
				p, e := a.e.st.InstanceBinding(x.DeviceID, string(api.BackendTailcat))
				if e != nil || (p.State == store.BindingAuthorized) != (mode != "partial") {
					t.Fatal("selection expanded or lost")
				}
			}
			if unified {
				for _, pair := range [][2]node{{a, b}, {b, a}} {
					path, err := pair[0].e.st.InstanceBinding(pair[1].e.ident.DeviceID(), string(api.BackendTailcat))
					if mode == "restricted" {
						if !errors.Is(err, store.ErrBindingNotFound) {
							t.Fatal("LAN-only vote created cross-network path")
						}
					} else if err != nil || path.State != store.BindingAuthorized {
						t.Fatal("missing cross-network grant")
					}
				}
				if separated {
					cancel()
					for _, local := range []node{a, b} {
						updateSettings(t, local.e, func(s *Settings) { s.Sync.LanDirect.Enabled = false })
					}
					eventually(t, "both LAN sessions closed", func() bool {
						return !a.e.deliv.Nearby.Connected(b.e.ident.DeviceID()) && !b.e.deliv.Nearby.Connected(a.e.ident.DeviceID())
					})
					for _, pair := range [][2]node{{a, b}, {b, a}} {
						path, err := pair[0].e.st.InstanceBinding(pair[1].e.ident.DeviceID(), string(api.BackendTailcat))
						if err != nil || len(path.Endpoint) == 0 {
							t.Fatal("missing durable cross-network endpoint at LAN disconnect")
						}
					}
					if mode == "restart" {
						for i, target := range []*node{&a, &b} {
							// Settings are host-owned. Preserve the disabled LAN adapter across restart.
							settings := state(t, target.e).Settings.Value
							if err := target.e.Close(bg); err != nil {
								t.Fatal(err)
							}
							plugin := tailcat.NewWithOptions(tcnet.Options{DERPMapURL: gateways[i]})
							e, err := New(bg, Options{DataDir: target.dir, Settings: settings, Plugins: []api.PluginInstance{{Builtin: true, Plugin: plugin}}})
							if err != nil {
								t.Fatal(err)
							}
							t.Cleanup(func() { _ = e.Close(bg) })
							target.e = e
							start(t, *target)
						}
					}
					online[0].Store(true)
					eventually(t, "first device reached its relay directory", ready[0].Load)
					if connected(a, b) {
						t.Fatal("peer connected before its network was restored")
					}
					online[1].Store(true)
					deadline := time.Now().Add(45 * time.Second)
					for !connected(a, b) && time.Now().Before(deadline) {
						time.Sleep(100 * time.Millisecond)
					}
					if a.e.deliv.Nearby.Connected(b.e.ident.DeviceID()) || b.e.deliv.Nearby.Connected(a.e.ident.DeviceID()) {
						t.Fatal("LAN unexpectedly reconnected")
					}
					if !ready[1].Load() || !connected(a, b) {
						t.Fatal("cross-network session did not recover independently")
					}
					for _, pair := range [][2]node{{a, b}, {b, a}} {
						path, err := pair[0].e.st.InstanceBinding(pair[1].e.ident.DeviceID(), string(api.BackendTailcat))
						if err != nil {
							t.Fatal("missing peer binding")
						}
						addr, err := pair[1].e.deliv.PairingDialer(api.BackendTailcat).PairingAddress(t.Context(), rpc.AddressExport)
						if err != nil || string(path.Endpoint) != addr {
							t.Fatal("peer did not persist the resolved address")
						}
					}
					sendText(t, a, b, "after separation")
					waitReceived(t, b.e, 1)
					sendText(t, b, a, "return after separation")
					waitReceived(t, a.e, 1)
					writeReceiveE2EReceipt(t, "lan-"+mode+".json", map[string]any{"restarted": mode == "restart", "offline_approval": true, "lan_closed_before_network": true, "independent_recovery": true, "bidirectional_delivery": true})
					return
				}
				if mode == "offline" {
					eventually(t, "offline LAN ready", func() bool {
						return a.e.deliv.Nearby.Connected(b.e.ident.DeviceID()) && b.e.deliv.Nearby.Connected(a.e.ident.DeviceID())
					})
					if connected(a, b) {
						t.Fatal("unexpected cross-network connection before recovery")
					}
					close(resume)
					resume = nil
				}
				if mode != "restricted" {
					eventually(t, "automatic cross-network connection", func() bool { return connected(a, b) })
					if loss {
						paths.exercise(ctx, t, a, b, mode, &silent)
						return
					}
					for _, peer := range []node{a, b} {
						updateSettings(t, peer.e, func(s *Settings) { s.Sync.LanDirect.Enabled = false })
					}
					cancel()
					eventually(t, "LAN disconnected", func() bool { return !a.e.deliv.Nearby.Connected(b.e.ident.DeviceID()) })
					sendText(t, a, b, "after network change")
					waitReceived(t, b.e, 1)
				}
			}
			writeReceiveE2EReceipt(t, "lan-"+mode+".json", map[string]any{"actions": 2, "matching_authorization": true})
		})
	}
}

// Fail on a missing saved grant, an address copied from a previous session,
// a fallback route, lost acknowledgement or a second receiver commit.
func verifyApprovedRediscovery(t *testing.T, a, b node) {
	t.Helper()
	for _, n := range []node{a, b} {
		if err := n.e.Close(bg); err != nil {
			t.Fatal("close first-contact engine")
		}
	}
	for _, n := range []*node{&a, &b} {
		e, err := New(bg, Options{DataDir: n.dir})
		if err != nil {
			t.Fatal("reopen approved LAN profile")
		}
		t.Cleanup(func() { _ = e.Close(bg) })
		n.e = e
		if len(e.dev.RecognitionAccess().Recognize) != 1 {
			t.Fatal("expected one durable recognition grant")
		}
		updateSettings(t, e, func(s *Settings) {
			s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, LanDirect: true}
		})
		start(t, *n)
	}
	eventually(t, "both saved LAN grants to reconnect without new approval or supplied addresses", func() bool {
		return a.e.deliv.Nearby.Connected(b.e.ident.DeviceID()) && b.e.deliv.Nearby.Connected(a.e.ident.DeviceID())
	})
	const sample = "approved LAN rediscovery"
	if sendText(t, a, b, sample).Outcome != api.OutcomeSuccess {
		t.Fatal("missing LAN acknowledgement")
	}
	r := waitReceived(t, b.e, 1)[0]
	if r.PeerID != selfID(a.e) || len(r.Content.Parts) != 1 || r.Content.Parts[0].MIME != MimeText {
		t.Fatal("unexpected LAN receiver or content")
	}
	h, err := b.e.RetainContent(bg, r.Content.ID)
	if err != nil {
		t.Fatal("retain LAN receipt")
	}
	defer func() { _ = b.e.ReleaseContent(bg, h.LeaseID) }()
	if readAll(t, b.e, h.LeaseID, r.Content.Parts[0].ID) != sample {
		t.Fatal("LAN content mismatch")
	}
	time.Sleep(5 * time.Second)
	if rs := received(b.e); len(rs) != 1 || rs[0].ReceiptID != r.ReceiptID {
		t.Fatal("missing or duplicate LAN receipt")
	}
	writeReceiveE2EReceipt(t, "lan-rediscover.json", map[string]any{
		"approval_actions": 2, "cold_restart": true, "injected_addresses_after_restart": 0,
		"lan_only": true, "acknowledged": true, "matching_receipts": 1, "duplicate_watch_seconds": 5,
	})
}
