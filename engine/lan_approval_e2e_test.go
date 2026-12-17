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

func TestLANBilateralApprovalEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs a LAN interface")
	}
	for _, mode := range []string{"fresh", "trusted", "cancel", "stale", "partial", "disjoint", "both"} {
		t.Run(mode, func(t *testing.T) {
			var a, b node
			if mode == "trusted" {
				a, b = pairedPair(t, nil)
			} else {
				bare := func(o *Options) { o.Plugins = nil }
				a, b = newContentNode(t, bare), newContentNode(t, bare)
				start(t, a)
				start(t, b)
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
			right.Serve(func() landirect.PeerAccess { return access(a) }, func(c *landirect.PeerConn) { _, e := b.e.dev.NegotiateLAN(ctx, c, false); results <- e })
			conn, err := left.Dial(ctx, right.Addrs(), access(b))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			go func() { _, e := a.e.dev.NegotiateLAN(ctx, conn, true); results <- e }()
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
			ar := review(a, b, true, mode == "partial" || mode == "both")
			br := review(b, a, mode != "disjoint", mode == "both" || mode == "disjoint")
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
			if p, e := a.e.st.InstanceBinding(ar.Approval.ID, store.LANInstance); e != nil || p.State != store.BindingPending {
				t.Fatal("unilateral authorization")
			}
			if mode == "cancel" {
				br.Action = "reject"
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
				t.Fatal("bilateral approval failed")
			}
			if mode == "partial" || mode == "both" || mode == "trusted" {
				p, e := a.e.st.InstanceBinding(x.DeviceID, string(api.BackendTailcat))
				if e != nil || (p.State == store.BindingAuthorized) != (mode != "partial") {
					t.Fatal("selection expanded or lost")
				}
			}
			writeReceiveE2EReceipt(t, "lan-"+mode+".json", map[string]any{"actions": 2, "matching_authorization": true})
		})
	}
}
