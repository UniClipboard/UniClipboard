package tcnet

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"tailscale.com/derp/derpserver"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

func TestValidateDERPMapURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "empty", value: "", wantErr: false},
		{name: "https_public", value: "https://derp.example.com/map.json", wantErr: false},
		{name: "http_loopback", value: "http://127.0.0.1:8080/derpmap.json", wantErr: false},
		{name: "http_localhost", value: "http://localhost:8080/derpmap.json", wantErr: false},
		{name: "http_rfc1918", value: "http://10.211.55.2:18080/derpmap.json", wantErr: false},
		{name: "http_public_rejected", value: "http://example.com/derpmap.json", wantErr: true},
		{name: "http_public_ip_rejected", value: "http://8.8.8.8:8080/derpmap.json", wantErr: true},
		{name: "invalid_scheme", value: "file:///tmp/derpmap.json", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ValidateDERPMapURL(tc.value)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.value, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.value, err)
			}
			if got != tc.value {
				t.Fatalf("got %q, want %q", got, tc.value)
			}
		})
	}
}

func TestLocalDERPMapRoundTrip(t *testing.T) {
	derp := derpserver.New(key.NewNode(), func(string, ...any) {})
	derpHTTP := httptest.NewUnstartedServer(derpserver.Handler(derp))
	derpHTTP.Config.ErrorLog = log.New(io.Discard, "", 0)
	derpHTTP.StartTLS()
	t.Cleanup(derpHTTP.Close)
	t.Cleanup(func() { _ = derp.Close() })

	derpPort := derpHTTP.Listener.Addr().(*net.TCPAddr).Port
	dm := &tailcfg.DERPMap{
		Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{
			1: {
				RegionID:   1,
				RegionCode: "local",
				RegionName: "Local Test DERP",
				Nodes: []*tailcfg.DERPNode{{
					Name:             "1a",
					RegionID:         1,
					HostName:         "127.0.0.1",
					IPv4:             "127.0.0.1",
					IPv6:             "none",
					DERPPort:         derpPort,
					STUNPort:         -1,
					InsecureForTests: true,
				}},
			},
		},
	}
	payload, err := json.Marshal(dm)
	if err != nil {
		t.Fatal(err)
	}
	mapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(mapSrv.Close)

	opts := Options{DERPMapURL: mapSrv.URL}

	srvTr, err := NewWithOptions(localDERPServerDir(t), func(string, ...any) {}, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srvTr.Close() })
	if err := srvTr.Start(); err != nil {
		t.Fatalf("srvTr.Start: %v", err)
	}
	if srvTr.Addr() == "" {
		t.Fatal("srvTr.Addr is empty")
	}

	cliTr, err := NewWithOptions(t.TempDir(), func(string, ...any) {}, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cliTr.Close() })
	if err := cliTr.Start(); err != nil {
		t.Fatalf("cliTr.Start: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ln, err := srvTr.Listen(ctx)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	const msg = "hello-local-derp"
	accepted := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			accepted <- "accept-err:" + err.Error()
			return
		}
		defer func() { _ = conn.Close() }()
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(conn, buf); err != nil {
			accepted <- "read-err:" + err.Error()
			return
		}
		_, _ = io.WriteString(conn, "ok")
		accepted <- string(buf)
	}()

	conn, err := cliTr.Dial(ctx, srvTr.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, msg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	ack := make([]byte, 2)
	if _, err := io.ReadFull(conn, ack); err != nil {
		t.Fatalf("Read ack: %v", err)
	}
	if string(ack) != "ok" {
		t.Fatalf("ack = %q, want ok", string(ack))
	}

	select {
	case got := <-accepted:
		if got != msg {
			t.Fatalf("got %q, want %q", got, msg)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for accepted payload over local DERP")
	}
}

func localDERPServerDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for {
		creds, err := newCredentials()
		if err != nil {
			t.Fatal(err)
		}
		serverKey, err := parseNodeKey(creds.ServerKey)
		if err != nil {
			t.Fatal(err)
		}
		// Tailcat fills the final 80 address bits from the public key.
		// Tailscale rejects TCP listeners whose address falls in its 4via6 range.
		ip := tsaddr.TailscaleULARange().Addr().As16()
		copy(ip[6:], serverKey.Public().AppendTo(nil))
		if tsaddr.TailscaleViaRange().Contains(netip.AddrFrom16(ip)) {
			continue
		}
		if err := saveCredentials(dir, creds); err != nil {
			t.Fatal(err)
		}
		return dir
	}
}

func TestNewWithOptionsRejectsInvalidDERPMapURL(t *testing.T) {
	t.Parallel()
	_, err := NewWithOptions(t.TempDir(), func(string, ...any) {}, Options{DERPMapURL: "http://example.com/derpmap.json"})
	if err == nil || !strings.Contains(err.Error(), "derp_map_url") {
		t.Fatalf("expected derp_map_url error, got %v", err)
	}
}
