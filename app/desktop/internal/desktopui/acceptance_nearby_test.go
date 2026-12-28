package desktopui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// This scenario advertises live LAN windows. Run it explicitly on a link
// without other pairing windows. Both endpoints are private local processes.
func scenarioNearbyPairing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	root, err := os.MkdirTemp("", "unp-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	}()
	exe := filepath.Join(root, "unicd")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	buildLiveDaemon(ctx, t, exe)
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	receipt := map[string]any{"native_ui": false, "renderer": "software", "system_clipboard": false, "unicd_sha256": fmt.Sprintf("%x", sha256.Sum256(binary))}
	var checks []string
	defer func() { writeLiveServiceReceipt(t, receipt, checks) }()
	for initiator := range 2 {
		runNearbyPair(ctx, t, exe, initiator, &checks)
	}
}

type nearbyTestNode struct {
	screen *Desktop
	window *ui.Tester
	client *api.Client
	id     string
	calls  atomic.Int32
}

func startNearbyNode(ctx context.Context, t *testing.T, exe, home string) (*nearbyTestNode, func()) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	inbox := home + "-inbox"
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("device_name=%q\n[telemetry]\nenabled=false\n[desktop]\nlanguage='zh-CN'\n[sync.lan_direct]\nenabled=true\n[storage]\ninbox=%q\n", filepath.Base(home), inbox)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := startLiveDaemon(ctx, t, exe, home)
	t.Cleanup(stop)
	n := &nearbyTestNode{client: api.NewClient(filepath.Join(home, "unic.sock"))}
	n.client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/nearby" {
				n.calls.Add(1)
			}
			return next.RoundTrip(r)
		})
	})
	waitLiveService(ctx, t, "local service", func() bool {
		status, err := n.client.Status(ctx)
		n.id = status.ID
		return err == nil && n.id != ""
	})
	n.screen = fixtureDesktop(ctx, n.client)
	n.screen.SetInitialWorkspace("devices", "list", "")
	waitLiveService(ctx, t, "desktop ready", func() bool { n.screen.Prewarm(); return n.screen.HistoryReady() })
	n.window = ui.NewTesterWith(n.screen.View, 1120, 760, ui.TesterOptions{})
	return n, func() { n.screen.Close(); stop() }
}

// The dialog animates between the compact and review widths. Text alone
// becomes available before the footer is visible and accepts a click.
func captureNearbySheet(t *testing.T, w *ui.Tester, action, name string) {
	t.Helper()
	w.Advance(400 * time.Millisecond)
	captureLiveFrame(t, w, name)
	dialog, shown := w.AccessByRole(ui.RoleDialog, "")
	button, ok := w.AccessByRole(ui.RoleButton, action)
	if !shown || !ok || button.Offscreen || !dialog.Bounds.Contains(button.Bounds.Center()) {
		t.Fatalf("%s: missing visible action %s", name, action)
	}
}

func runNearbyPair(ctx context.Context, t *testing.T, exe string, initiator int, checks *[]string) {
	t.Helper()
	prefix := filepath.Join(filepath.Dir(exe), fmt.Sprintf("pair%d-", initiator))
	left, closeLeft := startNearbyNode(ctx, t, exe, prefix+"0")
	defer closeLeft()
	right, closeRight := startNearbyNode(ctx, t, exe, prefix+"1")
	defer closeRight()
	nodes := [2]*nearbyTestNode{left, right}
	step := func(label string, ready func() bool) {
		t.Helper()
		waitLiveService(ctx, t, label, func() bool {
			for _, n := range nodes {
				n.window.Advance(60 * time.Millisecond)
			}
			return ready()
		})
		*checks = append(*checks, fmt.Sprintf("initiator %d: %s", initiator, label))
	}
	click := func(i int, label string) {
		t.Helper()
		w := nodes[i].window
		w.Advance(400 * time.Millisecond)
		if err := w.Click(label); err != nil {
			captureLiveFrame(t, w, fmt.Sprintf("failure-%d-%d", initiator, i))
			t.Fatalf("cannot click %s on node %d (visible=%t, state=%s)", label, i, w.HasExactText(label), nodes[i].screen.d.live.Devices.Discovery.State.Status)
		}
	}
	click(0, "添加设备")
	click(1, "添加设备")
	click(initiator, "刷新临时标识")
	step("mutual discovery", func() bool {
		for i, n := range nodes {
			state := n.screen.d.live.Devices.Discovery.State
			if state.Status != "ready" || len(state.Peers) != 1 || state.Peers[0].Label == "" || state.Peers[0].Label != nodes[1-i].screen.d.live.Devices.Discovery.State.Label {
				return false
			}
		}
		return true
	})
	click(initiator, "连接")
	step("both review the other local identity", func() bool {
		for i, n := range nodes {
			if !n.window.HasExactText("自动同步") || !n.window.HasExactText("高级设置") || !n.window.HasExactText("两台设备上的小猫一致吗？") || n.screen.d.live.Devices.Discovery.State.PeerID != nodes[1-i].id {
				return false
			}
		}
		return true
	})
	review := func(n *nearbyTestNode) desktopmodel.DeviceReview {
		state := n.screen.d.live.Devices
		return state.Review(state.Discovery.State.PeerID)
	}
	a, b := review(nodes[0]), review(nodes[1])
	if a.Fingerprint == "" || a.Fingerprint != b.Fingerprint {
		t.Fatal("fingerprints do not match")
	}
	for i, n := range nodes {
		captureNearbySheet(t, n.window, "确认并连接", fmt.Sprintf("review-%d-%d", initiator, i))
	}
	click(0, "确认并连接")
	step("one approval waits", func() bool {
		return nodes[0].window.HasExactText("等待对方批准") && nodes[0].screen.d.live.Devices.Discovery.State.Status == "review" && nodes[1].window.HasExactText("确认并连接")
	})
	click(1, "确认并连接")
	step("bilateral connection", func() bool {
		for _, n := range nodes {
			if n.screen.d.live.Devices.Discovery.State.Status != "connected" || !n.window.HasExactText("完成") {
				return false
			}
		}
		return true
	})
	for i, n := range nodes {
		captureNearbySheet(t, n.window, "完成", fmt.Sprintf("connected-%d-%d", initiator, i))
		click(i, "完成")
	}
	step("sheets closed", func() bool { return !nodes[0].screen.d.peers.SheetOpen() && !nodes[1].screen.d.peers.SheetOpen() })
	before := [2]int32{nodes[0].calls.Load(), nodes[1].calls.Load()}
	time.Sleep(time.Second)
	for i, n := range nodes {
		status, err := n.client.Status(ctx)
		if err != nil || len(status.Peers) != 1 || status.Peers[0].ID != nodes[1-i].id || len(status.Peers[0].Bindings) != 2 || !status.Peers[0].Connected || n.calls.Load() != before[i] {
			t.Fatal("connection lost or polling continued after dismissal")
		}
	}
	*checks = append(*checks, fmt.Sprintf("initiator %d: connected after dismissal, no further polls, RPC counts %v", initiator, before))
}
