package lan

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Run the host once and the client in two separate processes. The runner
// shares a disposable directory for public identity checks and barriers only.
// No socket address, discovery record or pairing credential crosses it.
func TestLANMDNSRestartEndToEnd(t *testing.T) {
	role := os.Getenv("UNIC_MDNS_ROLE")
	root := os.Getenv("UNIC_MDNS_FIXTURE")
	if root == "" || role == "" {
		t.Skip("requires isolated restart runner")
	}
	if role != "host" && role != "pair" && role != "restart" {
		t.Fatal("invalid role")
	}
	host := role == "host"
	local, remote := "client", "host"
	if host {
		local, remote = remote, local
	}
	home := filepath.Join(root, local)
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal("profile unavailable")
	}
	name := os.Getenv("UNIC_MDNS_LOCAL_INTERFACE")
	var prefix netip.Prefix
	var loop *net.Interface
	var err error
	if name == "" {
		loop, err = net.InterfaceByName("lo0")
	} else {
		prefix, err = netip.ParsePrefix(os.Getenv("UNIC_MDNS_LOCAL_PREFIX"))
		if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() {
			t.Fatal("missing private local link")
		}
		if runtime.GOOS == "android" {
			index, e := strconv.Atoi(os.Getenv("UNIC_MDNS_LOCAL_INDEX"))
			if e != nil || index <= 0 {
				t.Fatal("missing Android link")
			}
			loop = &net.Interface{Name: name, Index: index, Flags: net.FlagUp | net.FlagMulticast}
			landirect.RegisterAndroidLANInterfaces(func() []landirect.AndroidLANInterface {
				return []landirect.AndroidLANInterface{{Name: name, Addresses: []string{prefix.String()}}}
			})
		} else {
			loop, err = net.InterfaceByName(name)
		}
	}
	if err != nil {
		t.Fatal("isolated interface unavailable")
	}
	limit := 160 * time.Second
	if !host {
		limit = 25 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	p := startApprovalOn(ctx, t, home, prefix.Addr())
	if name != "" {
		for _, s := range p.endpoint.Addrs() {
			if a := netip.MustParseAddrPort(s); a.Addr() == prefix.Addr() {
				p.advertised = a
			}
		}
		if !p.advertised.IsValid() {
			t.Fatal("local listener unavailable")
		}
		if os.Getenv("UNIC_MDNS_PREPARE") == "1" {
			if os.WriteFile(filepath.Join(root, local+".public"), p.key.Public(), 0o600) != nil {
				t.Fatal("fixture identity")
			}
			return
		}
	}
	addr := mdnsFixtureEndpoint(t, p)
	if name == "" {
		prefix = netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen())
	}
	link := discovery.New(ctx, prefix)
	if len(link.Hints()) != 0 {
		t.Fatal("non-empty startup")
	}
	if role != "restart" {
		if err := os.WriteFile(filepath.Join(root, local+".public"), p.key.Public(), 0o600); err != nil {
			t.Fatal("fixture identity")
		}
	}
	var paired atomic.Bool
	until := time.Now().Add(75 * time.Second)
	accept := make(chan *landirect.PeerConn, 1)
	if host {
		p.endpoint.Serve(func() landirect.PeerAccess {
			if paired.Load() {
				return p.service.RecognitionAccess()
			}
			return landirect.PeerAccess{PairUntil: until}
		}, func(c *landirect.PeerConn) {
			if !link.Attach(c) {
				return
			}
			select {
			case accept <- c:
			case <-ctx.Done():
				return
			}
			<-ctx.Done()
		})
	}
	for _, stage := range []string{"pair", "restart"} {
		if !host && stage != role {
			continue
		}
		first := stage == "pair"
		m := &discovery.MDNS{Interface: loop, Endpoint: addr, Authorized: !first}
		if first {
			m.PairUntil = until
		}
		start := time.Now()
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		var c *landirect.PeerConn
		var active string
		if host {
			go func() { done <- link.Advertise(run, m) }()
			if !first {
				for m.Instance() == "" && ctx.Err() == nil {
					select {
					case e := <-done:
						stop()
						t.Fatalf("paired advertiser failed (type=%T)", e)
					case <-time.After(10 * time.Millisecond):
					}
				}
				active = m.Instance()
				if active == "" || os.WriteFile(filepath.Join(root, "advertising"), nil, 0o600) != nil {
					stop()
					t.Fatal("missing paired announcement")
				}
			}
			select {
			case c = <-accept:
			case e := <-done:
				stop()
				if errno, ok := errors.AsType[syscall.Errno](e); ok {
					t.Fatalf("advertiser failed errno=%d", errno)
				}
				t.Fatalf("advertiser stopped early (type=%T)", e)
			case <-ctx.Done():
				stop()
				t.Fatal("no inbound connection")
			}
		} else {
			go func() { done <- link.Run(run, m) }()
			access := p.service.RecognitionAccess()
			if first {
				for len(link.Hints()) == 0 {
					select {
					case <-link.Changed():
					case e := <-done:
						stop()
						t.Fatalf("browser stopped early (type=%T)", e)
					case <-ctx.Done():
						stop()
						t.Fatal("pair discovery timeout")
					}
				}
				hints := link.Hints()
				if len(hints) != 1 || hints[0].Instance == "" {
					stop()
					t.Fatal("expected one pairing instance")
				}
				c, err = hints[0].Dial(ctx, p.endpoint, landirect.PeerAccess{PairUntil: until})
			} else {
				if len(access.Recognize) != 1 {
					stop()
					t.Fatal("missing persisted grant")
				}
				if _, ok := link.Recent(identity.DeviceID(access.Recognize[0].Public)); ok {
					stop()
					t.Fatal("persisted address")
				}
				c, err = link.Reconnect(ctx, p.endpoint, access)
			}
			if err != nil {
				stop()
				t.Fatal("mDNS dial failed")
			}
			stop()
			if !errors.Is(<-done, context.Canceled) || len(link.Hints()) != 0 || m.Instance() != "" {
				t.Fatal("browse-only operation leaked state")
			}
		}
		if first {
			key, e := os.ReadFile(filepath.Join(root, remote+".public"))
			if e != nil || !bytes.Equal(key, c.Key) {
				stop()
				t.Fatal("unexpected fixture peer")
			}
		}
		if c.FirstContact != first {
			stop()
			t.Fatal("unexpected identity mode")
		}
		p.remote = identity.DeviceID(c.Key)
		var session *devices.LANSession
		if first {
			ready := make(chan struct{})
			go func() { defer close(ready); session, err = p.service.NegotiateLAN(ctx, c, !host) }()
			p.approveLAN(ctx, t)
			<-ready
		} else {
			session, err = p.service.LANReady(c, !host)
		}
		if err != nil {
			stop()
			t.Fatal("bilateral readiness failed")
		}
		latency := time.Since(start)
		d, e := startApproved(ctx, session, p)
		if e != nil {
			stop()
			t.Fatal("start failed")
		}
		mdnsExchange(ctx, t, p, d, stage, host)
		d.stopApproved()
		if host {
			if m.Instance() == "" || !first && m.Instance() != active || len(link.Hints()) != 0 {
				stop()
				t.Fatal("advertise-only operation leaked browse state")
			}
			stop()
			if !errors.Is(<-done, context.Canceled) || m.Instance() != "" {
				t.Fatal("advertisement not withdrawn")
			}
			paired.Store(true)
		} else {
			stop()
		}
		t.Logf("role=%s stage=%s mdns_only=true first_contact=%v commits=1 receipts=1 ready_us=%d", local, stage, first, latency.Microseconds())
	}
}

func mdnsExchange(ctx context.Context, t *testing.T, p *approvalPeer, d *duplex, stage string, host bool) {
	t.Helper()
	send, recv := "client", "host"
	if host {
		send, recv = recv, send
	}
	payload := func(side string) []byte { return bytes.Repeat([]byte(fixtureID(stage+side)), 16) }
	if host {
		target := int32(1)
		if stage == "restart" {
			target++
		}
		for p.commits.Load() < target && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		if p.commits.Load() != target {
			t.Fatal("missing or duplicate client clip")
		}
	}
	src := &fixtureSource{data: payload(send)}
	result, err := src.send(ctx, d, stage+send)
	if err != nil || result.ReceiptStage != rpc.ReceiptRemoteReceived {
		t.Fatal("receipt missing")
	}
	if !host {
		select {
		case <-d.mux.CloseChan():
		case <-ctx.Done():
			t.Fatal("host did not finish")
		}
		if p.commits.Load() != 1 {
			t.Fatal("missing or duplicate host clip")
		}
	}
	row, e := p.db.GetHistory(fixtureID("receive-"+stage+recv), 0, true)
	if e != nil || len(row.Parts) != 1 || !bytes.Equal(row.Parts[0].Inline, payload(recv)) {
		t.Fatal("received bytes mismatch")
	}
}
