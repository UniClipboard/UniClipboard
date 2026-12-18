package lan

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type approvalPeer struct {
	fixturePeer
	service    *devices.Service
	key        *identity.Identity
	endpoint   *landirect.PeerEndpoint
	guard      sync.Mutex
	advertised netip.AddrPort
}

func startApprovalPeer(t *testing.T, path string) *approvalPeer {
	return startApprovalOn(t.Context(), t, path, netip.Addr{})
}

func startApprovalOn(ctx context.Context, t *testing.T, path string, ip netip.Addr) *approvalPeer {
	p := &approvalPeer{}
	var err error
	p.db, err = store.Open(filepath.Join(path, "profile.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.db.Close() })
	p.key, err = devices.OpenIdentity(path, p.db)
	if err != nil {
		t.Fatal(err)
	}
	if ip.IsValid() {
		p.endpoint, err = landirect.NewPeerEndpointOn(ctx, p.key, ip)
	} else {
		p.endpoint, err = landirect.NewPeerEndpoint(p.key)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.endpoint.Close() })
	p.service = devices.NewService(p.db, p.key, "test", func() uint32 { return 1 }, nil, &p.guard, devices.Hooks{
		PeerLinks:     func() map[api.PluginID]map[string]rpc.PeerLinkStatus { return nil },
		PeerConnected: func(string, string) bool { return false }, RelayRouteReady: func(string) bool { return false },
		OnDeviceChanged: func(string) {}, SyncPeerStates: func() {},
	})
	return p
}
func (p *approvalPeer) approveLAN(ctx context.Context, t *testing.T) {
	t.Helper()
	for ctx.Err() == nil {
		d, err := p.service.GetDevice(p.remote)
		if err == nil && d.LANRequestID != "" {
			for _, b := range d.Bindings {
				if b.InstanceID != store.LANInstance {
					continue
				}
				req := api.LANDecision{Action: "allow", RequestID: d.LANRequestID, Approval: api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: d.Fingerprint, Bindings: []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}}}}
				if e := p.service.DecideLAN(req); e != nil {
					t.Fatal(e)
				}
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("request absent")
}

func TestLANApprovedSessionEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires a private LAN interface")
	}
	homeA, homeB := t.TempDir(), t.TempDir()
	stages := []string{"first", "restart", "regrant"}
	change := os.Getenv("UNIC_MDNS_CHANGE_IP") == "1"
	if change {
		stages = []string{"first", "forward", "restart", "regrant"}
	}
	var previous [2]netip.AddrPort
	var certs [2]string
	for _, stage := range stages {
		cold := stage == "restart" || stage == "forward"
		if !t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			a, b := startApprovalPeer(t, homeA), startApprovalPeer(t, homeB)
			if change {
				for i, p := range []*approvalPeer{a, b} {
					for _, raw := range p.endpoint.Addrs() {
						addr := netip.MustParseAddrPort(raw)
						if addr.Addr().Is4() && addr.Addr() != previous[i].Addr() {
							p.advertised = addr
							break
						}
					}
					if !p.advertised.IsValid() || certs[i] == p.endpoint.Fingerprint() {
						t.Fatal("requires two distinct local IPv4 listeners and fresh certificates")
					}
					previous[i], certs[i] = p.advertised, p.endpoint.Fingerprint()
				}
			}
			if stage == "restart" {
				a, b = b, a
			}
			a.remote, b.remote = b.key.DeviceID(), a.key.DeviceID()
			var grant *devices.LANSession
			var revoked atomic.Bool
			b.beforeCommit = func() bool {
				if grant == nil {
					return false
				}
				if revoked.Load() {
					old, e := b.db.InstanceBinding(b.remote, store.LANInstance)
					if e != nil {
						return false
					}
					if e = b.db.RemoveBinding(old.ID, old.Revision); e != nil {
						return false
					}
				}
				return grant.Current()
			}
			access := func(p *approvalPeer) landirect.PeerAccess {
				if stage == "first" {
					return landirect.PeerAccess{PairUntil: time.Now().Add(time.Minute)}
				}
				if cold {
					local := a
					if p == a {
						local = b
					}
					return local.service.RecognitionAccess()
				}
				return landirect.PeerAccess{Trusted: [][]byte{p.key.Public()}}
			}
			type setup struct {
				session *devices.LANSession
				err     error
			}
			ready := func(p *approvalPeer, c *landirect.PeerConn, dial bool) setup {
				var r setup
				if cold {
					r.session, r.err = p.service.LANReady(c, dial)
				} else {
					r.session, r.err = p.service.NegotiateLAN(ctx, c, dial)
				}
				return r
			}
			inbound, outbound := make(chan setup, 1), make(chan setup, 1)
			b.endpoint.Serve(func() landirect.PeerAccess { return access(a) }, func(c *landirect.PeerConn) {
				inbound <- ready(b, c, false)
				<-ctx.Done()
			})
			then := time.Now()
			c := discoverFixture(ctx, t, a, b, access(b))
			go func() { outbound <- ready(a, c, true) }()
			if !cold {
				a.approveLAN(ctx, t)
				b.approveLAN(ctx, t)
			}
			get := func(ch chan setup) *devices.LANSession {
				select {
				case r := <-ch:
					if r.err != nil {
						t.Fatal(r.err)
					}
					return r.session
				case <-ctx.Done():
					t.Fatal("missing readiness")
					return nil
				}
			}
			x, y := get(outbound), get(inbound)
			t.Logf("ready_us=%d", time.Since(then).Microseconds())
			grant = y
			out, err := startApproved(ctx, x, a)
			if err != nil {
				t.Fatal(err)
			}
			defer out.stopApproved()
			in, err := startApproved(ctx, y, b)
			if err != nil {
				t.Fatal(err)
			}
			defer in.stopApproved()
			for i, d := range []*duplex{out, in} {
				id := stage + string(rune('a'+i))
				src := &fixtureSource{data: bytes.Repeat([]byte(fixtureID(id)), 16)}
				res, e := src.send(ctx, d, id)
				if e != nil || res.ReceiptStage != rpc.ReceiptRemoteReceived {
					t.Fatal("missing authenticated commit")
				}
				receiver := []*approvalPeer{b, a}[i]
				row, e := receiver.db.GetHistory(fixtureID("receive-"+id), 0, true)
				if e != nil || len(row.Parts) != 1 || !bytes.Equal(row.Parts[0].Inline, src.data) || receiver.commits.Load() != 1 {
					t.Fatal("wrong payload or duplicate")
				}
			}
			if change && cold {
				t.Log("cold=true ip_changes=2 new_certs=2 approvals=0 commits=2 receipts=2")
			}
			if stage == "restart" {
				old, err := a.db.InstanceBinding(a.remote, store.LANInstance)
				if err != nil {
					t.Fatal(err)
				}
				paused, err := a.db.SetBindingSync(old.ID, old.Revision, false)
				if err != nil {
					t.Fatal(err)
				}
				resumed, err := a.db.SetBindingSync(old.ID, paused.Revision, true)
				if err != nil {
					t.Fatal(err)
				}
				if x.Current() {
					t.Fatal("resumed stale authorization")
				}
				if err = a.db.RemoveBinding(old.ID, resumed.Revision); err != nil {
					t.Fatal(err)
				}
				denied := &fixtureSource{data: []byte("revoked")}
				if _, e := denied.send(ctx, out, "late"); e == nil || denied.reads.Load() != 0 {
					t.Fatal("stale session sent a body")
				}
			}
			if stage == "regrant" {
				revoked.Store(true)
				src := &fixtureSource{data: bytes.Repeat([]byte{7}, 512)}
				res, e := src.send(ctx, out, "revoke")
				if (e == nil && res.ReceiptStage == rpc.ReceiptRemoteReceived) || src.reads.Load() == 0 || b.commits.Load() != 1 || y.Current() {
					t.Fatal("revoked commit published")
				}
			}
			t.Log("directions=2 commits=2 receipts=2")
		}) {
			break
		}
	}
}
