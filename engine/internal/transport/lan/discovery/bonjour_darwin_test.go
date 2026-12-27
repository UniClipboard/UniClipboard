package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
)

// The portable peer uses the actual Go multicast adapter in both directions.
// A second copy of that adapter cannot establish native interoperability.
type portableBrowser struct{ m *MDNS }

func (b portableBrowser) Run(ctx context.Context, emit func(Event)) error {
	return b.m.run(ctx, emit)
}

func TestBonjourInteropEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires a private multicast interface")
	}
	iface, prefix, err := landirect.PairingLink()
	if err != nil {
		t.Fatal("private interface unavailable")
	}
	for _, mode := range []string{"native-publisher", "native-browser", "native-pair"} {
		t.Run(mode, func(t *testing.T) {
			ln, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(netip.AddrPortFrom(prefix.Addr(), 0)))
			if err != nil {
				t.Fatal("isolated listener unavailable")
			}
			defer func() { _ = ln.Close() }()
			addr := ln.Addr().(*net.TCPAddr).AddrPort()
			renew := mode == "native-pair" && os.Getenv("UNIC_BONJOUR_RENEW_E2E") == "1"
			budget := 15 * time.Second
			if renew {
				budget += maxLifetime
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()
			link := New(ctx, prefix)
			var trace bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&trace, &slog.HandlerOptions{Level: slog.LevelDebug}))
			ad := &MDNS{Interface: iface, Endpoint: addr, Authorized: true, logger: logger}
			pair := mode != "native-browser" && !renew
			if pair {
				ad.PairUntil = time.Now().Add(14 * time.Second)
			}
			observer := &MDNS{Interface: iface, Endpoint: netip.AddrPortFrom(prefix.Addr(), 0), Authorized: true, logger: logger}
			src := observer.browser()
			if mode == "native-publisher" {
				src = portableBrowser{observer}
			}
			browse, stopBrowse := context.WithCancel(ctx)
			publish, stopPublish := context.WithCancel(ctx)
			defer stopPublish()
			defer stopBrowse()
			adDone, browseDone := make(chan error, 1), make(chan error, 1)
			start := time.Now()
			go func() { browseDone <- link.Run(browse, src) }()
			go func() {
				if mode == "native-browser" {
					adDone <- ad.run(publish, nil)
					return
				}
				adDone <- link.Advertise(publish, ad)
			}()
			wait := func(present bool) {
				t.Helper()
				for {
					match := false
					for _, h := range link.Hints() {
						if h.Address != addr {
							continue
						}
						if present && (h.Handle != ad.Instance() || (h.Instance != "") != pair || h.Expires.After(time.Now().Add(maxLifetime))) {
							t.Fatal("wrong instance, scope or lifetime")
						}
						match = true
					}
					if match == present {
						return
					}
					select {
					case <-link.Changed():
					case <-ctx.Done():
						t.Fatalf("discovery deadline, want present=%t", present)
					case err := <-browseDone:
						t.Fatalf("browser stopped early (%T)", err)
					case err := <-adDone:
						if present {
							t.Fatalf("publisher stopped early (%T)", err)
						}
					}
				}
			}
			join := func(done <-chan error) {
				t.Helper()
				select {
				case err := <-done:
					if err != nil && !errors.Is(err, context.Canceled) {
						t.Fatal("discovery failed on cancellation")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("discovery did not release its run")
				}
			}
			wait(true)
			latency := time.Since(start)
			if renew {
				var initial Hint
				for _, h := range link.Hints() {
					if h.Address == addr {
						initial = h
					}
				}
				if initial.Handle == "" {
					t.Fatal("initial hint expired before measurement")
				}
				timer := time.NewTimer(time.Until(initial.Expires.Add(time.Second)))
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-ctx.Done():
					t.Fatal("renewal deadline")
				}
				var live bool
				for _, h := range link.Hints() {
					if h.Address == addr && h.Handle == initial.Handle && h.serial == initial.serial && h.Expires.After(initial.Expires) {
						live = true
					}
				}
				if !live {
					t.Fatal("live registration lost or replaced after its initial lifetime")
				}
			}
			stopPublish()
			join(adDone)
			wait(false)
			stopBrowse()
			join(browseDone)
			if ad.Instance() != "" || len(link.Hints()) != 0 {
				t.Fatal("retired instance or observation survived")
			}
			registered := bytes.Contains(trace.Bytes(), []byte(`"reason":"registered"`))
			browsing := bytes.Contains(trace.Bytes(), []byte(`"reason":"browsing"`))
			if registered != (mode != "native-browser") || browsing != (mode != "native-publisher") {
				t.Fatal("selected the wrong discovery adapter")
			}
			receipt, _ := json.Marshal(map[string]any{"bonjour_advertise": registered, "bonjour_browse": browsing, "pairing": pair, "resolved_ms": latency.Milliseconds(), "withdrawn": true, "remaining": 0, "renewed": renew})
			if err := os.WriteFile(t.ArtifactDir()+"/bonjour.json", receipt, 0o600); err != nil {
				t.Fatal("receipt unavailable")
			}
			t.Log(string(receipt))
		})
	}
}
