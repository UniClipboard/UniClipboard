package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// The packet observer remains open in all three windows. This measures the
// isolated workflow including the observer, not the host application's cost.
func TestLANDiscoveryLoadEndToEnd(t *testing.T) {
	mode := os.Getenv("UNIC_MDNS_LOAD")
	if mode == "" {
		t.Skip("requires isolated multicast measurement")
	}
	if !slices.Contains([]string{"off", "pair", "idle", "churn"}, mode) {
		t.Fatal("invalid mode")
	}
	interfaces, _ := net.Interfaces()
	i := slices.IndexFunc(interfaces, func(n net.Interface) bool { return n.Flags&net.FlagLoopback != 0 })
	if i < 0 {
		t.Fatal("loopback unavailable")
	}
	loop := &interfaces[i]
	socket, err := net.ListenMulticastUDP("udp4", loop, &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353})
	if err != nil {
		t.Fatal("observer unavailable")
	}
	defer func() { _ = socket.Close() }()
	pc := ipv4.NewPacketConn(socket)
	if pc.SetControlMessage(ipv4.FlagInterface, true) != nil {
		t.Fatal("interface unavailable")
	}
	var packets, volume, queries atomic.Int64
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		var buf [1500]byte
		for {
			n, cm, _, err := pc.ReadFrom(buf[:])
			if err != nil {
				return
			}
			if cm == nil || cm.IfIndex != loop.Index {
				continue
			}
			var msg dnsmessage.Message
			if msg.Unpack(buf[:n]) != nil {
				continue
			}
			if asksForService(&msg) {
				queries.Add(1)
			} else if len(msg.Answers) != 1 || msg.Answers[0].Header.Name.String() != service {
				continue
			}
			packets.Add(1)
			volume.Add(int64(n))
		}
	}()
	runtime.GC()
	count := func() int { entries, _ := os.ReadDir("/dev/fd"); return len(entries) }
	baseline, workers := count(), runtime.NumGoroutine()
	cycles, duration := 1, 65*time.Second
	if mode == "churn" {
		cycles, duration = 100, 25*time.Millisecond
	}
	maxFD, maxWorkers := 0, 0
	addr := netip.MustParseAddrPort("192.168.23.55:42320")
	started := time.Now()
	for range cycles {
		ctx, cancel := context.WithCancel(t.Context())
		link := New(ctx, netip.PrefixFrom(addr.Addr(), 32))
		m := &MDNS{Interface: loop, Endpoint: addr, Authorized: mode == "idle" || mode == "churn"}
		if mode == "pair" {
			m.PairUntil = time.Now().Add(120 * time.Second)
		}
		done := make(chan error, 2)
		go func() { done <- link.Advertise(ctx, m) }()
		n := 1
		if mode != "idle" {
			go func() { done <- link.Run(ctx, m) }()
			n++
		}
		time.Sleep(duration / 2)
		maxFD = max(maxFD, count()-baseline)
		maxWorkers = max(maxWorkers, runtime.NumGoroutine()-workers)
		time.Sleep(duration - duration/2)
		cancel()
		for range n {
			if e := <-done; e != nil && !errors.Is(e, context.Canceled) {
				t.Fatal("operation exit")
			}
		}
		if m.Instance() != "" || len(link.Hints()) != 0 {
			t.Fatal("state leaked")
		}
	}
	time.Sleep(100 * time.Millisecond)
	fd, delta := count()-baseline, runtime.NumGoroutine()-workers
	_ = socket.Close()
	<-finished
	t.Logf("mode=%s cycles=%d elapsed_ms=%d packets=%d queries=%d bytes=%d peak_fd_delta=%d peak_workers_delta=%d final_fd_delta=%d final_workers_delta=%d", mode, cycles, time.Since(started).Milliseconds(), packets.Load(), queries.Load(), volume.Load(), maxFD, maxWorkers, fd, delta)
	if fd > 0 || delta > 0 || mode == "off" && packets.Load() != 0 || mode == "idle" && (queries.Load() != 0 || packets.Load() < 3) || mode == "pair" && queries.Load() < 7 {
		t.Fatal("unexpected traffic or resources")
	}
}
