package syncpath

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/internal/tcnet"
)

func reconnectRelay(t *testing.T) (*derpserver.Server, *tailcfg.DERPRegion) {
	t.Helper()
	if os.Getenv("UNIC_SYNC_PATH_E2E") != "1" {
		t.Skip("set UNIC_SYNC_PATH_E2E=1")
	}
	if os.Getenv("IN_TS_TEST") != "true" || os.Getenv("TS_DEBUG_NEVER_DIRECT_UDP") != "true" {
		t.Fatal("set IN_TS_TEST=true and TS_DEBUG_NEVER_DIRECT_UDP=true")
	}
	silent := func(string, ...any) {}
	derp := derpserver.New(key.NewNode(), silent)
	relay := httptest.NewTLSServer(derpserver.Handler(derp))
	t.Cleanup(relay.Close)
	t.Cleanup(func() { _ = derp.Close() })
	region := &tailcfg.DERPRegion{RegionID: 1, Nodes: []*tailcfg.DERPNode{{
		Name: "fixture", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1",
		IPv6: "none", DERPPort: relay.Listener.Addr().(*net.TCPAddr).Port, STUNPort: -1, InsecureForTests: true,
	}}}
	return derp, region
}

func reconnectListener(t *testing.T, derp *derpserver.Server, region *tailcfg.DERPRegion) (func(bool) (*exec.Cmd, string, io.WriteCloser), key.NodePublic) {
	t.Helper()
	home := t.TempDir()
	sk, ck, psk := key.NewNode(), key.NewNode(), tailcat.NewPresharedKey()
	ci := tailcat.ConnInfo{
		ServerPublic: tailcat.NodePublic{NodePublic: sk.Public()},
		PresharedKey: psk, Region: []*tailcfg.DERPRegion{region},
	}
	creds, err := json.Marshal(map[string]any{
		"version": 1, "server_key": sk, "client_key": ck, "psk": psk, "addr": ci.Addr(),
	})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(home, "tailcat.json"), creds, 0600))

	start := func(push bool) (*exec.Cmd, string, io.WriteCloser) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestTailcatReconnectListenerProcess$")
		cmd.Env = append(os.Environ(), "UNIC_TAILCAT_RECONNECT_LISTENER="+home)
		var trigger io.WriteCloser
		if push {
			cmd.Env = append(cmd.Env, "UNIC_TAILCAT_RECONNECT_PUSH=1")
			var err error
			trigger, err = cmd.StdinPipe()
			must(t, err)
		}
		must(t, cmd.Start())
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var saved struct{ Addr string }
		until(t, ctx, func() bool {
			if !derp.IsClientConnectedForTest(sk.Public()) {
				return false
			}
			body, err := os.ReadFile(filepath.Join(home, "tailcat.json"))
			return err == nil && json.Unmarshal(body, &saved) == nil && saved.Addr != "" && saved.Addr != string(ci.Addr())
		})
		return cmd, saved.Addr, trigger
	}
	return start, sk.Public()
}

// A restarted listener can keep the same address but lose registration of a
// dialer that stayed up. Only that dialer can restore its registration.
func TestTailcatReconnectAfterListenerRestart(t *testing.T) {
	derp, region := reconnectRelay(t)
	startListener, serverKey := reconnectListener(t, derp, region)
	dialer, err := tcnet.New(t.TempDir(), func(string, ...any) {})
	must(t, err)
	exchange := func(addr, want string) net.IP {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		c, err := dialer.Dial(ctx, addr)
		if err != nil {
			t.Fatalf("%s: dial failed: %T", want, err)
		}
		defer func() {
			if err := c.Close(); err != nil {
				t.Errorf("close fixture connection: %T", err)
			}
		}()
		deadline, _ := ctx.Deadline()
		must(t, c.SetDeadline(deadline))
		_, err = io.WriteString(c, want)
		must(t, err)
		got := make([]byte, len(want))
		_, err = io.ReadFull(c, got)
		must(t, err)
		if string(got) != want {
			t.Fatal("payload mismatch")
		}
		t.Logf("delivered %s", want)
		localAddr, ok := c.LocalAddr().(*net.TCPAddr)
		if !ok || localAddr.IP == nil {
			t.Fatal("missing virtual TCP source address")
		}
		return localAddr.IP
	}

	first, addr, _ := startListener(false)
	source := exchange(addr, "before restart")
	if !source.Equal(exchange(addr, "after redial to the same listener")) {
		t.Fatal("redial to the same listener changed the client node identity")
	}
	must(t, first.Process.Kill())
	_ = first.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	until(t, ctx, func() bool { return !derp.IsClientConnectedForTest(serverKey) })
	cancel()
	outage, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := dialer.Dial(outage, addr)
	if err == nil {
		_ = conn.Close()
		t.Fatal("dial succeeded while the listener was down")
	}
	if outage.Err() == nil {
		t.Fatalf("dial failed before the outage deadline: %T", err)
	}
	t.Log("dial timed out while listener was down")
	_, reopenedAddr, _ := startListener(false)
	if reopenedAddr != addr {
		t.Fatal("listener address changed on restart")
	}
	if !source.Equal(exchange(addr, "after restart")) {
		t.Fatal("listener restart changed the client node identity")
	}
}

// A request/reply can hide key reuse because writing makes that tunnel active
// at DERP. The first listener initiates a push while the second tunnel is active.
func TestTailcatSameRelayPeerIsolation(t *testing.T) {
	derp, region := reconnectRelay(t)
	startFirst, _ := reconnectListener(t, derp, region)
	startSecond, _ := reconnectListener(t, derp, region)
	_, firstAddr, trigger := startFirst(true)
	_, secondAddr, _ := startSecond(false)
	dialer, err := tcnet.New(t.TempDir(), func(string, ...any) {})
	must(t, err)
	dialAndEcho := func(addr string) net.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		conn, err := dialer.Dial(ctx, addr)
		must(t, err)
		t.Cleanup(func() {
			if err := conn.Close(); err != nil {
				t.Errorf("close fixture connection: %T", err)
			}
		})
		deadline, _ := ctx.Deadline()
		must(t, conn.SetDeadline(deadline))
		_, err = io.WriteString(conn, "echo")
		must(t, err)
		var got [4]byte
		_, err = io.ReadFull(conn, got[:])
		must(t, err)
		if string(got[:]) != "echo" {
			t.Fatal("echo content mismatch")
		}
		return conn
	}
	first := dialAndEcho(firstAddr)
	dialAndEcho(secondAddr)
	must(t, first.SetReadDeadline(time.Now().Add(2*time.Second)))
	_, err = io.WriteString(trigger, "P")
	must(t, err)
	var got [1]byte
	if _, err := io.ReadFull(first, got[:]); err != nil {
		t.Fatalf("first tunnel could not receive while second tunnel was active: %T, timeout=%t", err, os.IsTimeout(err))
	}
	if got[0] != 'P' {
		t.Fatal("push content mismatch")
	}
	t.Log("first tunnel received a peer-initiated push with the second tunnel active")
}

func TestTailcatReconnectListenerProcess(t *testing.T) {
	home := os.Getenv("UNIC_TAILCAT_RECONNECT_LISTENER")
	if home == "" {
		t.Skip("reconnect fixture subprocess")
	}
	tr, err := tcnet.New(home, func(string, ...any) {})
	must(t, err)
	must(t, tr.Start())
	ln, err := tr.Listen(context.Background())
	must(t, err)
	for {
		c, err := ln.Accept()
		must(t, err)
		if os.Getenv("UNIC_TAILCAT_RECONNECT_PUSH") == "1" {
			go func() {
				var payload [1]byte
				if _, err := io.ReadFull(os.Stdin, payload[:]); err == nil {
					_, _ = c.Write(payload[:])
				}
			}()
		}
		// Closing the dialer's stack can leave an old stream waiting for
		// EOF. Keep accepting redials until the fixture process exits.
		go func() {
			_, _ = io.Copy(c, c)
			_ = c.Close()
		}()
	}
}
