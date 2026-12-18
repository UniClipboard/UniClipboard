package engine_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Drive the public SDK across host discovery, actual listeners and persistent
// device storage. No conflict, expired hint or late callback may start a dial.
func TestNearbySelectionEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires an isolated multicast link")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal("fixture operation failed")
		}
	}
	_, prefix, err := landirect.PairingLink()
	check(err)
	endpoint := func() netip.AddrPort {
		l, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(netip.AddrPortFrom(prefix.Addr(), 0)))
		check(err)
		t.Cleanup(func() {
			defer func() { _ = l.Close() }()
			check(l.SetDeadline(time.Now().Add(50 * time.Millisecond)))
			c, err := l.Accept()
			if c != nil {
				_ = c.Close()
				t.Error("unexpected contact")
			}
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Error("expected idle listener")
			}
		})
		return l.Addr().(*net.TCPAddr).AddrPort()
	}
	sinks := make(chan func(landirect.NativeService), 2)
	landirect.RegisterNativeBrowser(func(run context.Context, _ string, emit func(landirect.NativeService)) error {
		sinks <- emit
		<-run.Done()
		return run.Err()
	})
	defer landirect.RegisterNativeBrowser(nil)
	e, err := engine.New(ctx, engine.Options{DataDir: t.TempDir()})
	check(err)
	defer func() { check(e.Close(context.Background())) }()
	check(e.Start(ctx))
	call := func(action, window string) api.NearbyState {
		s, err := e.Nearby(ctx, api.NearbyRequest{Action: action, Window: window})
		check(err)
		return s
	}
	open := func() (api.NearbyState, func(landirect.NativeService)) {
		s := call("open", "")
		select {
		case emit := <-sinks:
			for range 200 {
				s = call("status", s.Window)
				if s.Label != "" {
					return s, emit
				}
				time.Sleep(20 * time.Millisecond)
			}
		case <-time.After(5 * time.Second):
		}
		t.Fatal("discovery unavailable")
		return s, nil
	}
	reject := func(window, handle string) {
		_, err := e.Nearby(ctx, api.NearbyRequest{Action: "select", Window: window, Handle: handle})
		if sdk, ok := errors.AsType[*engine.Error](err); !ok || sdk.Code != api.CodeConflict {
			t.Fatal("selection not rejected as stale")
		}
	}
	s, emit := open()
	label, err := strconv.Atoi(s.Label)
	check(err)
	a := landirect.NativeService{Instance: fmt.Sprintf("%08x%024x", label+1, 1), Pairing: true, Address: endpoint(), Lifetime: time.Minute}
	b := a
	b.Instance = fmt.Sprintf("%08x%024x", label+1, 2)
	b.Address = endpoint()
	emit(a)
	emit(b)
	pair := call("status", s.Window)
	if pair.Status != "duplicate" || len(pair.Peers) != 2 || pair.Peers[0].Label != pair.Peers[1].Label {
		t.Fatal("missing collision")
	}
	for _, p := range pair.Peers {
		reject(s.Window, p.Handle)
	}
	a.Lost = true
	emit(a)
	b.Lost = true
	emit(b)
	for _, p := range pair.Peers {
		reject(s.Window, p.Handle)
	}
	a.Lost = false
	a.Lifetime = 150 * time.Millisecond
	emit(a)
	live := call("status", s.Window)
	if live.Status != "ready" || len(live.Peers) != 1 {
		t.Fatal("missing live row")
	}
	for _, p := range pair.Peers {
		reject(s.Window, p.Handle)
	}
	time.Sleep(200 * time.Millisecond)
	reject(s.Window, live.Peers[0].Handle)
	call("close", s.Window)
	reject(s.Window, live.Peers[0].Handle)
	next, _ := open()
	emit(a)
	if next.Window == s.Window || len(call("status", next.Window).Peers) != 0 {
		t.Fatal("retired callback reused")
	}
	reject(s.Window, live.Peers[0].Handle)
	if os.Getenv("UNIC_NEARBY_WAIT_EXPIRY") == "1" {
		time.Sleep(time.Until(time.UnixMilli(next.ExpiresAtMS)) + 100*time.Millisecond)
		if call("status", next.Window).Status != "expired" {
			t.Fatal("window still valid")
		}
	}
	call("close", next.Window)
	devices, err := e.ListDevices(ctx)
	check(err)
	if len(devices) != 0 {
		t.Fatal("unexpected device")
	}
	if t.ArtifactDir() != "" {
		check(os.WriteFile(filepath.Join(t.ArtifactDir(), "selection.log"), fmt.Appendf(nil, "duplicate=blocked withdrawal=blocked reappearance=blocked expiry=blocked close=blocked rotation=blocked devices=0 waited=%t\n", os.Getenv("UNIC_NEARBY_WAIT_EXPIRY") == "1"), 0o600))
	}
}
