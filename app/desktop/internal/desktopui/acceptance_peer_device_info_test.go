package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Failure inventory:
//   - Local device lacks a pixel-cat avatar or computer badge, or labels its avatar as a pairing fingerprint.
//   - A pairing command can be refused before enqueue, fail at the local API,
//     or succeed without publishing the pending review.
//   - Local avatar seed reuses a pairing fingerprint or ignores DeviceID domain separation.
//   - Paired devices miss category badges, OS chips, or inspector specs, or guess from device names.
//   - Unknown or omitted device_info fails to fall back to unknown category/OS labels.
//   - Pending requests or external channels render category badges or OS labels.
//   - Fingerprints with the same original five traits render identical coats, omit the coat name, or lose the complete fingerprint.
//   - Live "peers" events fail to update a paired device's device_info in place.
//   - Independent demo/preview fixtures fail to render cleanly in light/dark themes.
func scenarioPeerDeviceInfo(t *testing.T) {
	if err := boardui.LoadFonts(); err != nil {
		t.Fatal(err)
	}

	t.Run("production-isolated-real-service", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		root, err := filepath.Abs("../../../..")
		if err != nil {
			t.Fatal(err)
		}
		private, err := os.MkdirTemp("/tmp", "unic-pdi-real-")
		if err != nil {
			t.Fatal(err)
		}
		// Run after the daemon cleanups so Windows can release the executable.
		t.Cleanup(func() {
			if err := os.RemoveAll(private); err != nil {
				t.Error(err)
			}
		})

		exe := filepath.Join(private, "unicd.exe")
		build := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "./app/service/cmd/unicd")
		build.Dir = root
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build unicd: %v\n%s", err, out)
		}

		var env []string
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "UNIC_") {
				env = append(env, v)
			}
		}

		startDaemon := func(name string) (*exec.Cmd, *api.Client, *bytes.Buffer) {
			t.Helper()
			home := filepath.Join(private, name)
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("device_name = \""+name+"\"\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n[desktop]\nlanguage=\"zh-CN\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			cmd := exec.CommandContext(ctx, exe)
			cmd.Env = append(slices.Clone(env), "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
			cmd.Stdout = &logs
			cmd.Stderr = &logs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				if t.Failed() {
					t.Logf("%s logs:\n%s", name, logs.String())
				}
			})
			client := api.NewClient(filepath.Join(home, "unic.sock"))
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := client.Status(ctx); err == nil {
					return cmd, client, &logs
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Fatalf("%s daemon did not become ready", name)
			return nil, nil, nil
		}

		_, client, _ := startDaemon("local-host")
		_, remote, _ := startDaemon("peer-host")

		var submitted, status atomic.Int32
		client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
			return historySendTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/peers" {
					return next.RoundTrip(r)
				}
				submitted.Add(1)
				res, err := next.RoundTrip(r)
				if res != nil {
					status.Store(int32(res.StatusCode))
				}
				return res, err
			})
		})
		desktop := fixtureDesktop(ctx, client)
		defer desktop.Close()
		d := desktop.d
		d.page = "devices"

		tt := ui.NewTesterWith(desktop.View, 1120, 760, ui.TesterOptions{})
		proof.Capture(t, tt)

		spin := func(label string, cond func() bool) {
			t.Helper()
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				d.live.advance(d)
				tt.Advance(20 * time.Millisecond)
				if cond() {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("timed out waiting for %s (submitted=%d HTTP=%d busy=%t service reviews=%d sheet=%t)",
				label, submitted.Load(), status.Load(), d.live.Busy, len(d.live.Devices.Reviews()), d.peers.SheetOpen())
		}

		spin("initial status", func() bool {
			return d.live.Browse.Loaded && len(d.live.Browse.Sources) == 1 && d.live.Browse.Sources[0].DeviceID != ""
		})

		if err := tt.Click("local-host"); err != nil {
			t.Fatal(err)
		}

		if _, ok := tt.AccessByRole(ui.RoleImage, "本机头像"); !ok {
			t.Fatalf("local device missing pixel-cat avatar with label 本机头像")
		}
		if tt.HasText("配对小猫") {
			t.Fatalf("local device detail must not label local avatar as 配对小猫")
		}
		f1, ok1 := fingerprint.LocalAvatarCatFeatures(d.live.Browse.Sources[0].DeviceID)
		f1Again, ok1Again := fingerprint.LocalAvatarCatFeatures(d.live.Browse.Sources[0].DeviceID)
		if !ok1 || !ok1Again || f1 != f1Again {
			t.Fatalf("localAvatarCatFeatures not deterministic for DeviceID %q", d.live.Browse.Sources[0].DeviceID)
		}
		wantOS := desktopkit.DeviceOSLabel(d.tr, devmodel.LocalInfo().OS)
		if !tt.HasText("电脑") || !tt.HasText(wantOS) {
			t.Fatalf("local device missing computer/%s labels (goos=%s); texts=%v", wantOS, runtime.GOOS, tt.Texts())
		}

		// Pair real second unicd via ticket and verify pending omits badge/OS, then paired populates real device_info.
		var ticket string
		var exportErr error
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			ticket, exportErr = remote.ExportTicket(ctx)
			if exportErr == nil {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if ticket == "" {
			t.Fatalf("remote service did not export a ticket (reason %q, error type %T)", api.ReasonOf(exportErr), exportErr)
		}
		backendSelected := d.live.Devices.Pairing.Backend != ""
		d.peers.Connect(ticket, "")
		if !d.live.Busy {
			t.Fatal("Desktop refused the pairing request before admission")
		}
		spin("pending request", func() bool {
			if !d.live.Busy && d.live.Message != "" {
				t.Fatalf("pairing failed before approval (submitted=%d HTTP=%d backend selected=%t)", submitted.Load(), status.Load(), backendSelected)
			}
			return !d.live.Busy && len(d.live.Devices.Reviews()) == 1
		})
		if submitted.Load() != 1 || status.Load() < 200 || status.Load() >= 300 {
			t.Fatalf("expected one successful pairing request (submitted=%d HTTP=%d)", submitted.Load(), status.Load())
		}
		pend := d.live.Devices.Reviews()[0]
		tt.Advance(350 * time.Millisecond)
		proof.Capture(t, tt)
		dialog, ok := tt.AccessByRole(ui.RoleDialog, "")
		if !ok || dialog.Offscreen || !tt.HasText("核对身份") {
			t.Fatal("pairing approval dialog is missing")
		}
		var dialogText []string
		for _, node := range tt.AccessAll() {
			if node.Role == ui.RoleText && !node.Offscreen && dialog.Bounds.Contains(node.Bounds.Center()) {
				dialogText = append(dialogText, node.Name)
			}
		}
		if !slices.Contains(dialogText, "自动同步") || !slices.Contains(dialogText, "两台设备上的小猫一致吗？") ||
			!slices.Contains(dialogText, "peer-host") {
			t.Fatalf("pending approval dialog missing the peer or fingerprint prompt: %v", dialogText)
		}
		for _, forbidden := range []string{"类别", "电脑", "未知设备", "系统", "未知系统", wantOS} {
			if slices.Contains(dialogText, forbidden) {
				t.Fatalf("pending approval dialog must omit %q", forbidden)
			}
		}
		if d.live.deviceByID(pend.ID) != nil {
			t.Fatal("peer was trusted before explicit approval")
		}

		if err := tt.Click("确认并连接"); err != nil {
			t.Fatal(err)
		}
		spin("local approval", func() bool { return !d.live.Busy })
		if len(d.live.Devices.Reviews()) != 0 || d.live.deviceByID(pend.ID) == nil || d.peers.SheetOpen() || !tt.HasText("安全核对（设备指纹）") {
			t.Fatal("local approval did not replace the pending request with trusted device detail")
		}
		// The closing sheet still owns accessibility during its exit. Advance
		// only the software animation clock before inspecting the roster.
		tt.Advance(350 * time.Millisecond)
		if _, modal := tt.AccessByRole(ui.RoleDialog, ""); modal || !selectedDeviceRow(tt, pend.Name) {
			t.Fatal("the roster did not select the newly approved device after the dialog closed")
		}
		proof.Capture(t, tt)

		var requests []api.PendingPeer
		deadline = time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			requests, err = remote.Pending(ctx)
			if err == nil && len(requests) == 1 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if len(requests) != 1 {
			t.Fatalf("remote pending requests = %d, want 1", len(requests))
		}
		r := requests[0]
		if _, err := remote.Approve(ctx, r.ID, api.Approval{Fingerprint: r.Fingerprint, Revision: r.Revision, Bindings: r.Bindings}); err != nil {
			t.Fatal(err)
		}

		spin("real peer device_info received", func() bool {
			dev := d.live.deviceByID(pend.ID)
			return dev != nil && dev.DeviceInfo != nil && dev.DeviceInfo.Kind == engineapi.DeviceKindComputer && dev.DeviceInfo.OS == devmodel.LocalInfo().OS
		})
		tt.Frame()
		if !tt.HasExactText("peer-host") || !tt.HasExactText("电脑") || !tt.HasExactText(wantOS) {
			t.Fatalf("real paired peer missing category/OS presentation; texts=%v", tt.Texts())
		}
	})

	t.Run("production-synthetic-service-matrix", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			t.Run(theme, func(t *testing.T) {
				dark := theme == "dark"
				var mu sync.Mutex
				peers := []api.PeerStatus{
					{
						ID:           "peer-win",
						Name:         "My Phone", // Intentionally misleading name to prove zero name-guessing.
						ReportedName: "My Phone",
						Connected:    true,
						LastSeen:     time.Now().Add(-2 * time.Minute).Unix(),
						Fingerprint:  "8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSWindows},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-win", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "connected"}},
					},
					{
						ID:           "peer-phone",
						Name:         "Workstation",
						ReportedName: "Workstation",
						Connected:    true,
						LastSeen:     time.Now().Add(-5 * time.Minute).Unix(),
						Fingerprint:  "5D08 AA13 7E42 9B6C F1D4 30E7 82A5 C619",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-phone", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "connected"}},
					},
					{
						ID:           "peer-tablet",
						Name:         "Studio Pad",
						ReportedName: "Studio Pad",
						Connected:    true,
						LastSeen:     time.Now().Add(-8 * time.Minute).Unix(),
						Fingerprint:  "7F21 B8C4 3E90 61A5 D402 9C18 4A6E 0B73",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindTablet, OS: engineapi.DeviceOSiOS},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-tab", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "connected"}},
					},
					{
						ID:           "peer-linux",
						Name:         "Build Box",
						ReportedName: "Build Box",
						Connected:    false,
						LastSeen:     time.Now().Add(-20 * time.Minute).Unix(),
						Fingerprint:  "1C77 90AE 5B24 E6F1 03D9 A78B 4C52 8E10",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-lin", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "disconnected"}},
					},
					{
						ID:           "peer-legacy",
						Name:         "Legacy Node",
						ReportedName: "Legacy Node",
						Connected:    false,
						LastSeen:     time.Now().Add(-2 * time.Hour).Unix(),
						Fingerprint:  "E310 4B6A 92CF 7D05 18A3 CC42 6F9B 20D7",
						DeviceInfo:   nil, // Omitted -> unknown fallback.
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-leg", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "disconnected"}},
					},
					{
						ID:        "ch-wetype",
						Name:      "微信输入法 · 个人组",
						Kind:      "external",
						BackendID: "unic.wxime",
						Enabled:   true,
						AutoApply: true,
						Revision:  1,
					},
				}
				// These eight synthetic fingerprints select the same ears, eyes, mouth, tail and accessory.
				coats := []struct{ id, suffix, label string }{
					{"solid-black", "003B", "纯黑"},
					{"orange-tabby", "00B3", "橘虎斑"},
					{"black-and-white", "1793", "黑白"},
					{"calico", "0CD3", "三花"},
					{"silver-tabby", "5BC8", "银虎斑"},
					{"cream", "067B", "奶油白"},
					{"tortoiseshell", "002D", "玳瑁"},
					{"colorpoint", "026C", "重点色"},
				}
				pending := make([]api.PendingPeer, 0, len(coats))
				for _, coat := range coats {
					pending = append(pending, api.PendingPeer{
						ID:          coat.id,
						Name:        "Incoming " + coat.id,
						ByCode:      true,
						Fingerprint: strings.Repeat("0000 ", 7) + coat.suffix,
						Revision:    1,
						Paths:       []engineapi.DeviceBinding{{ID: "bp1", InstanceID: "builtin.tailcat", State: "pending", Revision: 1}},
						Bindings:    []api.BindingApproval{{ID: "bp1", Revision: 1}},
					})
				}

				eventNotify := make(chan api.Event, 8)
				reply := func(v any) http.HandlerFunc {
					return func(w http.ResponseWriter, _ *http.Request) {
						_ = json.NewEncoder(w).Encode(v)
					}
				}
				mux := http.NewServeMux()
				mux.HandleFunc("GET /v1/history", reply(api.HistoryPage{}))
				mux.HandleFunc("GET /v1/history/tags", reply([]string{}))
				mux.HandleFunc("GET /v1/operations", reply([]engine.Operation{}))
				mux.HandleFunc("GET /v1/candidates", reply([]api.Candidate{}))
				mux.HandleFunc("POST /v1/history/search", reply(api.HistorySearchPage{}))
				cfg := config.Default()
				cfg.Desktop.Language = "zh-CN"
				mux.HandleFunc("GET /v1/config", reply(config.State{Revision: "rev-1", Config: cfg}))
				mux.HandleFunc("GET /v1/actions", reply(map[string]any{"actions": []api.Action{}}))
				mux.HandleFunc("GET /v1/plugins", reply([]api.PluginInfo{}))
				mux.HandleFunc("GET /v1/sync-backends", reply([]api.SyncBackendInfo{
					{ID: "builtin.tailcat", ImplementationID: "builtin.tailcat", TransportKind: "peer_sessions", State: "running", Pairing: true},
					{ID: "unic.wxime", ImplementationID: "unic.wxime", TransportKind: "external", ExternalChannels: true, State: "running"},
				}))
				mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) {
					mu.Lock()
					st := api.Status{
						ID:      "local-device-stable-id",
						Name:    "Local Desktop",
						Peers:   slices.Clone(peers),
						Pending: slices.Clone(pending),
					}
					mu.Unlock()
					_ = json.NewEncoder(w).Encode(st)
				})
				mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					flusher, _ := w.(http.Flusher)
					if flusher != nil {
						flusher.Flush()
					}
					for {
						select {
						case <-r.Context().Done():
							return
						case ev := <-eventNotify:
							b, _ := json.Marshal(ev)
							_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, b)
							if flusher != nil {
								flusher.Flush()
							}
						}
					}
				})

				sockDir, err := os.MkdirTemp("/tmp", "unic-pdi-syn-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
				sock := filepath.Join(sockDir, "unic.sock")
				ln, err := net.Listen("unix", sock)
				if err != nil {
					t.Fatal(err)
				}
				srv := &http.Server{Handler: mux}
				go func() { _ = srv.Serve(ln) }()
				t.Cleanup(func() { _ = srv.Close() })

				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				desktop := fixtureDesktop(ctx, api.NewClient(sock))
				defer desktop.Close()
				d := desktop.d
				d.page = "devices"
				d.theme = theme

				tt := ui.NewTesterWith(desktop.View, 1120, 760, ui.TesterOptions{Dark: dark})
				proof.Capture(t, tt)

				waitUI := func(label string, cond func() bool) {
					t.Helper()
					deadline := time.Now().Add(8 * time.Second)
					for time.Now().Before(deadline) {
						d.live.advance(d)
						tt.Advance(20 * time.Millisecond)
						if cond() {
							return
						}
						time.Sleep(15 * time.Millisecond)
					}
					t.Fatalf("timed out waiting for %s", label)
				}

				waitUI("initial device and operation reads", func() bool {
					return d.live.Browse.Loaded && !d.live.Browse.Loading && !fixtureDelivery(d.live).Busy() &&
						len(d.live.Browse.Sources) == 6 && len(d.live.Devices.Reviews()) == len(coats) && len(d.live.Devices.Channels()) == 1
				})

				// 1. Check all paired devices and local device cards + hero specs.
				if err := tt.Click("My Phone"); err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"Windows", "Android", "iOS", "Linux", "未知系统", "电脑", "类别", "系统"} {
					if !slices.ContainsFunc(tt.Texts(), func(label string) bool { return strings.Contains(label, want) }) {
						t.Fatalf("missing expected label %q in %s view; texts=%v", want, theme, tt.Texts())
					}
				}
				// Zero name-guessing: "My Phone" has Kind=computer, OS=windows, so inspector shows 电脑 + Windows and NOT 手机.
				if tt.HasText("手机") {
					// Note: "手机" is not shown in peer-win inspector when left cards only show OS chips, not category names!
					t.Fatalf("unexpected 手机 category text in peer-win view; texts=%v", tt.Texts())
				}
				// Verify deliveryTargetMeta uses DeviceInfo (not name) for "My Phone" (computer -> IconDesktop), "Workstation" (phone -> IconPhone), and "Studio Pad" (tablet -> IconTablet).
				if _, ic, _, _ := d.history.TargetMeta(delivery.Target{TargetKind: engineapi.TargetDevice, TargetID: "peer-win", PeerID: "peer-win"}); ic != desktopkit.IconDesktop {
					t.Fatalf("peer-win delivery icon = %q, want desktop (must not guess from 'My Phone')", ic)
				}
				if _, ic, _, _ := d.history.TargetMeta(delivery.Target{TargetKind: engineapi.TargetDevice, TargetID: "peer-phone", PeerID: "peer-phone"}); ic != desktopkit.IconPhone {
					t.Fatalf("peer-phone delivery icon = %q, want phone (must not guess from 'Workstation')", ic)
				}
				if _, ic, _, _ := d.history.TargetMeta(delivery.Target{TargetKind: engineapi.TargetDevice, TargetID: "peer-tablet", PeerID: "peer-tablet"}); ic != desktopkit.IconTablet {
					t.Fatalf("peer-tablet delivery icon = %q, want tablet", ic)
				}

				// 2. Legacy omitted device_info -> unknown fallback in inspector.
				if err := tt.Click("Legacy Node"); err != nil {
					t.Fatal(err)
				}
				if !tt.HasText("未知设备") || !tt.HasText("未知系统") {
					t.Fatalf("legacy peer missing unknown fallback specs; texts=%v", tt.Texts())
				}

				// 3. Pending fingerprints distinguish coats in the image, label and full fingerprint.
				var coatImages [][]byte
				for _, coat := range coats {
					t.Run(coat.id, func(t *testing.T) {
						d.openPendingDevice(coat.id)
						tt.Frame()
						proof.Capture(t, tt)
						if !tt.HasText("新设备请求加入") || !tt.HasText(coat.label) {
							t.Fatalf("pending detail missing request or coat label %q; texts=%v", coat.label, tt.Texts())
						}
						for _, forbidden := range []string{"类别", "未知设备"} {
							if tt.HasText(forbidden) {
								t.Fatalf("pending inspector must not render %q; texts=%v", forbidden, tt.Texts())
							}
						}
						catName := "配对小猫：折耳 · 眯眼 · 直线嘴 · 短尾 · 无配饰 · " + coat.label
						var catBounds ui.Rect
						for _, node := range tt.AccessAll() {
							if node.Role == ui.RoleImage && node.Name == catName && !node.Offscreen && node.Bounds.W > 50 {
								catBounds = node.Bounds
								break
							}
						}
						if catBounds.W == 0 {
							t.Fatalf("missing accessible pairing image %q", catName)
						}
						view := tt.Image()
						scale := float32(view.Bounds().Dx()) / 1120
						bounds := image.Rect(int(catBounds.X*scale), int(catBounds.Y*scale), int((catBounds.X+catBounds.W)*scale), int((catBounds.Y+catBounds.H)*scale))
						if bounds.Empty() || !bounds.In(view.Bounds()) {
							t.Fatalf("invalid pairing image bounds %v", bounds)
						}
						gray := image.NewGray(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
						draw.Draw(gray, gray.Bounds(), view, bounds.Min, draw.Src)
						for _, earlier := range coatImages {
							if bytes.Equal(earlier, gray.Pix) {
								t.Fatal("different coats rendered identical grayscale pixels")
							}
						}
						coatImages = append(coatImages, gray.Pix)
						if err := tt.Click("完整指纹"); err != nil {
							t.Fatal(err)
						}
						tt.Frame()
						zeroGroups, suffixGroups := 0, 0
						for _, node := range tt.AccessAll() {
							if node.Role != ui.RoleButton || node.Offscreen {
								continue
							}
							switch node.Name {
							case "0000":
								zeroGroups++
							case coat.suffix:
								suffixGroups++
							}
						}
						if zeroGroups != 7 || suffixGroups != 1 {
							t.Fatalf("expected seven clickable 0000 groups and one %s, got %d and %d", coat.suffix, zeroGroups, suffixGroups)
						}
					})
				}

				// 4. External channel retains IconChat and omits cat avatar / category / OS specs.
				if err := tt.Click("微信输入法 · 个人组"); err != nil {
					t.Fatal(err)
				}
				if !tt.HasText("外部渠道") {
					t.Fatal("external channel inspector did not open")
				}
				if localRow, ok := tt.AccessByRole(ui.RoleButton, "Local Desktop"); !ok || localRow.Offscreen {
					t.Fatal("local device sidebar row did not remain visible")
				}
				if tt.HasText("类别") || tt.HasText("未知设备") {
					t.Fatalf("external channel inspector must not render category specs; texts=%v", tt.Texts())
				}

				// 5. Live "peers" SSE event upgrades Legacy Node with tablet/ios and updates UI in place.
				if err := tt.Click("Legacy Node"); err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				peers[4].DeviceInfo = &engineapi.DeviceInfo{Kind: engineapi.DeviceKindTablet, OS: engineapi.DeviceOSiOS}
				mu.Unlock()
				eventNotify <- api.Event{Kind: "peers", Peer: "peer-legacy", Time: time.Now().UnixMilli()}
				waitUI("live peer device_info update", func() bool {
					dev := d.live.deviceByID("peer-legacy")
					return dev != nil && dev.DeviceInfo != nil && dev.DeviceInfo.Kind == engineapi.DeviceKindTablet && dev.DeviceInfo.OS == engineapi.DeviceOSiOS
				})
				tt.Frame()
				if !tt.HasText("平板") || !tt.HasText("iOS") {
					t.Fatalf("upgraded legacy peer did not render 平板 / iOS; texts=%v", tt.Texts())
				}
				if tt.HasText("未知设备") || tt.HasText("未知系统") {
					t.Fatalf("upgraded legacy peer still shows unknown labels; texts=%v", tt.Texts())
				}
			})
		}
	})

	t.Run("independent-demo-fixtures", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			for _, width := range []int{1120, 640} {
				t.Run(fmt.Sprintf("%s-%d", theme, width), func(t *testing.T) {
					desktop := &Desktop{d: newFixtureDesktop(t, "devices", theme)}
					tt := ui.NewTesterWith(desktop.View, float32(width), 760, ui.TesterOptions{Dark: theme == "dark"})
					proof.Capture(t, tt)
					for _, os := range []string{"Windows", "Linux", "Android", "未知系统"} {
						if !slices.ContainsFunc(tt.Texts(), func(label string) bool { return strings.HasPrefix(label, os+" · ") }) {
							t.Fatalf("demo roster is missing an OS label for %s: %v", os, tt.Texts())
						}
					}
					if err := tt.Click("MacBook Pro"); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if _, ok := tt.AccessByRole(ui.RoleImage, "本机头像"); !ok {
						t.Fatal("demo local device detail is missing its avatar")
					}
					proof.Capture(t, tt)
				})
			}
		}
	})
}
