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
	links := landirect.PairingLinks()
	if len(links) == 0 {
		t.Fatal("no LAN interface")
	}
	endpoint := func(prefix netip.Prefix) netip.AddrPort {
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
	type sink struct {
		name string
		emit func(landirect.NativeService)
	}
	sinks := make(chan sink, len(links))
	landirect.RegisterNativeBrowser(func(run context.Context, name string, emit func(landirect.NativeService)) error {
		select {
		case sinks <- sink{name, emit}:
		case <-run.Done():
			return run.Err()
		}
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
	scan := func(s api.NearbyState, active []landirect.PairingInterface) (api.NearbyState, map[string]func(landirect.NativeService)) {
		browsers := make(map[string]func(landirect.NativeService))
		for range active {
			select {
			case item := <-sinks:
				browsers[item.name] = item.emit
			case <-time.After(5 * time.Second):
				t.Fatal("missing parallel browser")
			}
		}
		for _, link := range active {
			if browsers[link.Name] == nil {
				t.Fatal("missing interface")
			}
		}
		for range 200 {
			s = call("status", s.Window)
			if s.Label != "" {
				return s, browsers
			}
			time.Sleep(20 * time.Millisecond)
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
	s, browsers := scan(call("open", ""), links)
	emit := browsers[links[0].Name]
	label, err := strconv.Atoi(s.Label)
	check(err)
	a := landirect.NativeService{Instance: fmt.Sprintf("%08x%024x", label+1, 1), Pairing: true, Address: endpoint(links[0].Prefix), Lifetime: time.Minute}
	b := a
	b.Instance = fmt.Sprintf("%08x%024x", label+1, 2)
	b.Address = endpoint(links[0].Prefix)
	if len(links) > 1 {
		second := browsers[links[1].Name]
		alias := a
		alias.Address = endpoint(links[1].Prefix)
		emit(a)
		second(alias)
		both := call("status", s.Window)
		if both.Status != "ready" || len(both.Peers) != 1 {
			t.Fatal("duplicate route displayed as another device")
		}
		lost := a
		lost.Lost = true
		emit(lost)
		reject(s.Window, both.Peers[0].Handle)
		other := call("status", s.Window)
		if other.Status != "ready" || len(other.Peers) != 1 || other.Peers[0].Handle == both.Peers[0].Handle {
			t.Fatal("withdrawal lost other interface or reused handle")
		}
		emit(b)
		if call("status", s.Window).Status != "duplicate" {
			t.Fatal("cross-interface label conflict missed")
		}
		reject(s.Window, other.Peers[0].Handle)
		alias.Lost = true
		second(alias)
		lost = b
		lost.Lost = true
		emit(lost)
		// Change only the fixture's host snapshot, never the machine's adapters.
		landirect.RegisterAndroidLANInterfaces(func() []landirect.AndroidLANInterface {
			return []landirect.AndroidLANInterface{{Name: links[1].Name, Index: links[1].Index, Addresses: []string{links[1].Prefix.String()}}}
		})
		defer landirect.RegisterAndroidLANInterfaces(nil)
		check(e.NotifyNetworkChanged(ctx))
		remaining, one := scan(s, links[1:2])
		alias.Lost = false
		one[links[1].Name](alias)
		active := call("status", remaining.Window)
		if len(active.Peers) != 1 || active.ExpiresAtMS != s.ExpiresAtMS {
			t.Fatal("lost remaining link or changed deadline")
		}
		reject(s.Window, both.Peers[0].Handle)
		landirect.RegisterAndroidLANInterfaces(nil)
		check(e.NotifyNetworkChanged(ctx))
		refreshed, current := scan(s, links)
		if refreshed.Window != s.Window || refreshed.ExpiresAtMS != s.ExpiresAtMS {
			t.Fatal("refresh replaced pairing window")
		}
		one[links[1].Name](alias)
		if len(call("status", s.Window).Peers) != 0 {
			t.Fatal("retired browser published a stale peer")
		}
		reject(s.Window, active.Peers[0].Handle)
		emit = current[links[0].Name]
		t.Logf("validated %d interface browsers, deduplication, withdrawal, collision and hotplug", len(links))
	}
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
	next, _ := scan(call("open", ""), links)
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
