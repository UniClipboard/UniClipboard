package drophost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/drop"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/dropui"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/engine"
	eng "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestNativeContent(t *testing.T) {
	root := t.TempDir()
	file, dir := filepath.Join(root, "image.jpg"), filepath.Join(root, "folder")
	if err := os.WriteFile(file, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := transfer.FileData(file, dir, file)
	if err != nil {
		t.Fatal(err)
	}
	read := func(data transfer.Data) (clip.Snapshot, error) {
		return snapshot(t.Context(), transfer.Drop{Operation: transfer.Copy, Data: data})
	}
	s, err := read(data)
	if err != nil || len(s.Files) != 2 || s.Files[0].Size != 4 || s.Files[0].Directory || !s.Files[1].Directory || len(s.Parts) != 0 {
		t.Fatal("file and directory identity lost")
	}
	s, err = read(transfer.TextData(file))
	if err != nil || len(s.Files) != 0 || len(s.Parts) != 1 || s.Parts[0].Format != clip.Text || string(s.Parts[0].Data) != file {
		t.Fatal("text path was changed")
	}
	s, err = read(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte{1, 2}), transfer.Bytes(transfer.Text, []byte("alt")))))
	if err != nil || len(s.Parts) != 1 || s.Parts[0].Format != clip.PNG {
		t.Fatal("image lost")
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []transfer.Data{data, transfer.TextData(""), transfer.New(transfer.NewItem(transfer.Bytes(transfer.URIList, []byte("file:///secret"))))} {
		if got, err := read(bad); !errors.Is(err, errContent) || !got.Empty() {
			t.Fatal("partial selection or unsafe error")
		}
	}
	if _, err = snapshot(t.Context(), transfer.Drop{Operation: transfer.Move, Data: transfer.TextData("move")}); err == nil {
		t.Fatal("move accepted")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (r transport) RoundTrip(req *http.Request) (*http.Response, error) { return r(req) }

func TestDropSingleTarget(t *testing.T) {
	c := api.NewClient("")
	var request api.SubmitInput
	var posts int
	c.WrapTransport(func(http.RoundTripper) http.RoundTripper {
		return transport(func(r *http.Request) (*http.Response, error) {
			var body string
			switch r.Method + " " + r.URL.Path {
			case "GET /v1/status":
				body = `{"id":"self","peers":[{"id":"alice","name":"Alice","device_info":{"kind":"phone"},"bindings":[{"state":"authorized","sync_enabled":true}]},{"id":"ch","kind":"external"},{"id":"paused","bindings":[{"state":"authorized","sync_enabled":false}]}]}`
			case "POST /v1/submissions":
				posts++
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					return nil, err
				}
				body = fmt.Sprintf(`{"request_id":%q,"phase":"committed","operation_id":"op","sync_disposition":"queued","history_id":"h"}`, request.RequestID)
			case "GET /v1/operations/op":
				body = fmt.Sprintf(`{"id":"op","request_id":%q,"phase":"completed","targets":[{"target_kind":"device","target_id":"alice","receipt_stage":"remote_received"}]}`, request.RequestID)
			default:
				return nil, fmt.Errorf("unexpected request %s", r.Method)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		})
	})
	snap := clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("example")}}}
	for _, bad := range []string{"", "all", "local", "self", "ch", "paused", "gone"} {
		if _, err := delivery.SubmitDrop(t.Context(), c, bad, snap, ""); err == nil || posts != 0 {
			t.Fatal("invalid selection submitted")
		}
	}
	queue := make(chan func(), 5)
	v := session{ctx: t.Context(), backend: serviceRuntime{client: c}, post: func(fn func()) { queue <- fn }, update: func() {}}
	v.load()
	(<-queue)()
	if len(v.Peers) != 2 || v.Peers[0].Kind != eng.DeviceKindPhone || v.Peers[1].Kind != eng.DeviceKindUnknown {
		t.Fatal("device kind or missing metadata fallback lost")
	}
	v.Peers = []model.Device{
		{ID: "alice", Name: "Alice", Link: "P2P 直连", Kind: v.Peers[0].Kind},
		{ID: "b", Name: "MacBook", Link: "局域网直连", Kind: eng.DeviceKindComputer},
		{ID: "c", Name: "iPad", Link: "离线可中转", Kind: eng.DeviceKindTablet},
		{ID: "d", Name: "PC", Link: "P2P 中继", Kind: eng.DeviceKindComputer},
	}
	for i := range v.Peers {
		v.Peers[i].Fingerprint = strings.Repeat(string("1254"[i]), 32)
	}
	revision := ui.NewSignal(0)
	v.update = func() { revision.Set(revision.Peek() + 1) }
	newRadar := func(dark bool) *ui.Tester {
		var radar dropui.View
		return ui.NewTesterWith(func() {
			k := desktopkit.For(dark)
			k.Apply()
			ui.DynamicOn(revision.Get, func(int) { radar.Render(k, func(s string) string { return s }, v.State, v.actions(func() {})) })
		}, Width, Height, ui.TesterOptions{Dark: dark})
	}
	tt := newRadar(false)
	defer tt.Close()
	el, ok := tt.AccessByRole(ui.RoleImage, "Alice")
	if !ok || el.Description != "手机" {
		t.Fatal("missing destination or category")
	}
	if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
		designspec.SaveShot(t, dir, "radar.png", tt.Image())
		v.Busy = true
		v.Result = model.Feedback{ID: "alice", Total: 100, Sent: 68, Message: "正在发送"}
		v.update()
		tt.Frame()
		designspec.SaveShot(t, dir, "radar-progress.png", tt.Image())
		tt.SetScale(2)
		tt.Frame()
		designspec.SaveShot(t, dir, "radar-progress-2x.png", tt.Image())
		dark := newRadar(true)
		dark.SetScale(2)
		dark.Frame()
		designspec.SaveShot(t, dir, "radar-progress-dark-2x.png", dark.Image())
		v.Busy = false
		v.Result = model.Feedback{ID: "alice", Receipt: eng.ReceiptStageRemoteReceived, Message: "已送达"}
		v.update()
		dark.Frame()
		dark.Advance(350 * time.Millisecond)
		designspec.SaveShot(t, dir, "radar-done-dark-2x.png", dark.Image())
		dark.Close()
		tt.SetScale(1)
		v.Result = model.Feedback{Message: "拖到设备头像上松开发送"}
		v.update()
		tt.Frame()
	}
	data := transfer.TextData("sample")
	if tt.DropData(ui.Point{X: Width / 2, Y: Height / 2}, data, transfer.Copy) != transfer.None {
		t.Fatal("background accepts content")
	}
	if tt.DropData(el.Bounds.Center(), data, transfer.Move) != transfer.None {
		t.Fatal("move accepted")
	}
	badge := ui.Point{X: el.Bounds.X + el.Bounds.W - 7, Y: el.Bounds.Y + el.Bounds.H - 11}
	if tt.DropData(badge, data, transfer.Copy) != transfer.Copy {
		t.Fatalf("native drop missed %+v", el.Bounds)
	}
	v.receive("alice", transfer.Drop{Operation: transfer.Copy, Data: data}, "")
	select {
	case fn := <-queue:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("no receipt")
	}
	if v.Busy || v.Result.Message != "已送达" || posts != 1 || !request.Async || request.LocalOnly || len(request.DeviceIDs) != 1 || request.DeviceIDs[0] != "alice" || request.Snapshot.Empty() {
		t.Fatalf("delivery mismatch: %s, posts=%d", v.Result.Message, posts)
	}
	request = api.SubmitInput{}
	if _, err := delivery.SubmitDrop(t.Context(), c, "alice", clip.Snapshot{}, "h"); err != nil || request.HistoryID != "h" || !request.Snapshot.Empty() || len(request.DeviceIDs) != 1 || request.DeviceIDs[0] != "alice" {
		t.Fatal("retry must use history and one device")
	}
}

func TestDropReceipt(t *testing.T) {
	for stage, want := range map[eng.ReceiptStage]string{eng.ReceiptStageLocalWritten: "送达未确认", eng.ReceiptStageRemoteReceived: "已送达", eng.ReceiptStageRemoteDiscarded: "对方未接收", eng.ReceiptStageRelayStored: "中转待取"} {
		op := engine.Operation{Phase: eng.PhaseCompleted, Targets: []engine.TargetStatus{{TargetID: "other", ReceiptStage: eng.ReceiptStageRemoteReceived}, {TargetID: "chosen", ReceiptStage: stage, Progress: &eng.TransferProgress{BytesSent: 80, TotalBytes: 80}}}}
		if got := receipt("chosen", op, "h"); got.Message != want || got.Retry != "" || got.Complete() != (stage == eng.ReceiptStageRemoteReceived || stage == eng.ReceiptStageRelayStored) {
			t.Errorf("stage %s: %+v", stage, got)
		}
		op.Phase = eng.PhaseSending
		if got := receipt("chosen", op, "h"); got.Message != "等待确认" || got.Complete() {
			t.Errorf("premature completion: %+v", got)
		}
	}
}

func TestDropRelease(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var pending func()
	v := session{ctx: ctx, post: func(fn func()) { pending = fn }, update: func() { t.Fatal("revived dismissed view") }}
	v.publish(model.Feedback{ID: "old"}, true)
	cancel()
	pending()
	if v.Result.ID != "" {
		t.Fatal("stale progress applied")
	}
}

type previewRuntime struct{ sent chan string }

func (p previewRuntime) devices(context.Context) ([]model.Device, error) {
	return []model.Device{{ID: "demo", Name: "Tablet", Kind: eng.DeviceKindTablet}}, nil
}
func (p previewRuntime) send(_ context.Context, id string, snap clip.Snapshot, history string, report func(model.Feedback)) model.Feedback {
	if !snap.Empty() && history == "" {
		p.sent <- id
	}
	report(model.Feedback{ID: id, Sent: 5, Total: 10})
	return model.Feedback{ID: id, Sent: 10, Total: 10, Receipt: eng.ReceiptStageRelayStored}
}

func TestDropPreviewRuntime(t *testing.T) {
	backend := previewRuntime{sent: make(chan string, 1)}
	queue := make(chan func(), 3)
	v := session{ctx: t.Context(), backend: backend, post: func(f func()) { queue <- f }, update: func() {}}
	apply := func() {
		t.Helper()
		select {
		case f := <-queue:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("missing UI update")
		}
	}
	v.load()
	apply()
	if len(v.Peers) != 1 || v.Peers[0].Kind != eng.DeviceKindTablet {
		t.Fatal("invalid preview list")
	}
	v.actions(func() {}).Drop(v.Peers[0].ID, transfer.Drop{Operation: transfer.Copy, Data: transfer.TextData("demo")})
	apply()
	if !v.Busy || v.Result.Sent != 5 || v.Result.Complete() {
		t.Fatal("preview progress lost")
	}
	apply()
	if v.Busy || v.Result.Receipt != eng.ReceiptStageRelayStored || !v.Result.Complete() {
		t.Fatal("incorrect relay state")
	}
	select {
	case target := <-backend.sent:
		if target != "demo" {
			t.Fatal("wrong target")
		}
	default:
		t.Fatal("preview did not receive content")
	}
}

func TestDropPeerOrder(t *testing.T) {
	c := api.NewClient("")
	c.WrapTransport(func(http.RoundTripper) http.RoundTripper {
		return transport(func(*http.Request) (*http.Response, error) {
			body := `{"peers":[{"id":"offline","last_seen":99},{"id":"older","connected":true,"last_seen":1},{"id":"recent","connected":true,"last_seen":5},{"id":"tie","connected":true,"last_seen":5}]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		})
	})
	peers, err := (serviceRuntime{client: c}).devices(t.Context())
	if err != nil || len(peers) != 4 {
		t.Fatal("missing devices")
	}
	for i, want := range []string{"recent", "tie", "older", "offline"} {
		if peers[i].ID != want {
			t.Fatalf("index %d: got %s want %s", i, peers[i].ID, want)
		}
	}
}
func TestRadarTargets(t *testing.T) {
	if Width != 320 || Height != 518 {
		t.Errorf("unexpected portrait size %dx%d", Width, Height)
	}
	for n := 1; n <= dropui.PerPage; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			peers := make([]model.Device, n)
			for i := range peers {
				id := fmt.Sprint(i + 1)
				peers[i] = model.Device{ID: id, Name: "Рабочий компьютер " + id, Link: "Прямое подключение", Fingerprint: strings.Repeat(id, 32)}
			}
			state := model.State{Peers: peers, Result: model.Feedback{Message: "Перетащите файл на аватар устройства и отпустите"}}
			var radar dropui.View
			tt := ui.NewTesterWith(func() {
				k := desktopkit.For(false)
				k.Apply()
				radar.Render(k, func(s string) string { return s }, state, dropui.Actions{
					Close: func() {},
					Drop:  func(string, transfer.Drop) { t.Fatal("drop outside avatar") },
				})
			}, Width, Height, ui.TesterOptions{ReduceMotion: true})
			defer tt.Close()
			data := transfer.TextData("drag")
			if tt.DropData(ui.Point{X: Width / 2, Y: Height / 2}, data, transfer.Copy) != transfer.None {
				t.Fatal("center accepted drop")
			}
			tt.Frame()
			before := tt.Image()
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
				designspec.SaveShot(t, dir, fmt.Sprintf("radar-long-%d.png", n), before)
			}
			for _, peer := range peers {
				el, ok := tt.AccessByRole(ui.RoleImage, peer.Name)
				if !ok || el.Bounds.X < 22 || el.Bounds.X+el.Bounds.W > Width-22 || el.Bounds.Y < 50 || el.Bounds.Y+el.Bounds.H > Height-60 || !tt.DragData(el.Bounds.Center(), data, transfer.Copy) {
					t.Fatalf("missing target %s", peer.ID)
				}
				tt.Frame()
				during, ok := tt.AccessByRole(ui.RoleImage, peer.Name)
				if !ok || during.Bounds != el.Bounds || bytes.Equal(before.Pix, tt.Image().Pix) {
					t.Fatal("hover must highlight the target in place")
				}
				tt.DragDataOut()
				tt.Frame()
				if !bytes.Equal(before.Pix, tt.Image().Pix) {
					t.Fatal("hover was not cleared")
				}
			}
		})
	}
}

func TestRadarPaging(t *testing.T) {
	var radar dropui.View
	var dropped string
	page := ui.NewSignal(0)
	peers := make([]model.Device, 10)
	for i := range peers {
		name := fmt.Sprint(i + 1)
		peers[i] = model.Device{ID: name, Name: name, Link: "LAN"}
	}
	tt := ui.NewTesterWith(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.DynamicOn(page.Get, func(n int) {
			radar.Render(k, func(s string) string { return s }, model.State{Peers: peers, Page: n}, dropui.Actions{
				Page:  func(i int) { page.Set(i) },
				Drop:  func(id string, _ transfer.Drop) { dropped = id },
				Close: func() {}, Settings: func() {},
			})
		})
	}, Width, Height, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	data := transfer.TextData("sample")
	right, left := ui.Point{X: Width - 9, Y: 240}, ui.Point{X: 9, Y: 240}
	if tt.DragData(left, data, transfer.Copy) || tt.DragData(right, data, transfer.Move) {
		t.Fatal("inactive edge accepted drag")
	}
	if !tt.DragData(right, data, transfer.Copy) {
		t.Fatal("missing next page zone")
	}
	tt.Advance(400 * time.Millisecond)
	tt.DropData(right, data, transfer.Copy)
	tt.Advance(time.Second)
	if page.Peek() != 0 || dropped != "" {
		t.Fatal("edge release must not send or page")
	}
	tt.DragData(right, data, transfer.Copy)
	tt.Advance(400 * time.Millisecond)
	tt.DragDataOut()
	tt.Advance(time.Second)
	if page.Peek() != 0 {
		t.Fatal("early leave changed page")
	}
	for _, step := range []struct {
		edge ui.Point
		want int
	}{{right, 1}, {left, 0}, {right, 1}} {
		if !tt.DragData(step.edge, data, transfer.Copy) {
			t.Fatal("edge unavailable")
		}
		tt.Advance(400 * time.Millisecond)
		if page.Peek() == step.want {
			t.Fatal("premature page change")
		}
		tt.Advance(120 * time.Millisecond)
		if page.Peek() != step.want || dropped != "" {
			t.Fatal("hover should only page")
		}
	}
	if tt.DragData(right, data, transfer.Copy) {
		t.Fatal("last page wrapped")
	}
	el, ok := tt.AccessByRole(ui.RoleImage, "9")
	if !ok || tt.DropData(el.Bounds.Center(), data, transfer.Copy) != transfer.Copy || dropped != "9" {
		t.Fatal("wrong target after paging")
	}
}

func TestRadarHeaderActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			var radar dropui.View
			var settings, closes int
			actions := dropui.Actions{Close: func() { closes++ }, Settings: func() { settings++ }, Drop: func(string, transfer.Drop) { t.Fatal("header accepted drop") }}
			state := model.State{Peers: []model.Device{{ID: "one", Name: "Phone", Fingerprint: strings.Repeat("1", 32)}, {ID: "two"}, {ID: "three"}, {ID: "four"}, {ID: "five"}, {ID: "six"}, {ID: "seven"}, {ID: "eight"}, {ID: "nine"}}}
			tt := ui.NewTesterWith(func() {
				k := desktopkit.For(dark)
				k.Apply()
				radar.Render(k, func(s string) string { return s }, state, actions)
			}, Width, Height, ui.TesterOptions{Dark: dark, ReduceMotion: true})
			defer tt.Close()
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
				designspec.SaveShot(t, dir, fmt.Sprintf("radar-header-dark-%t.png", dark), tt.Image())
			}
			for i, label := range []string{"闪传设置", "关闭"} {
				el, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok || el.Bounds.X+el.Bounds.W > Width-16 || el.Bounds.W != float32(28+i) || el.Bounds.H != el.Bounds.W {
					t.Fatalf("missing or undersized %s", label)
				}
				if (el.Bounds.X < Width/2) != (runtime.GOOS == "darwin" && label == "关闭") {
					t.Fatalf("%s on wrong side: %v", label, el.Bounds)
				}
				if tt.DropData(el.Bounds.Center(), transfer.TextData("file"), transfer.Copy) != transfer.None {
					t.Fatal("header accepted drop")
				}
				tt.MoveTo(ui.Point{})
				tt.Frame()
				before := tt.Image()
				tt.MoveTo(el.Bounds.Center())
				tt.Frame()
				hover, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok || hover.Bounds != el.Bounds || bytes.Equal(before.Pix, tt.Image().Pix) {
					t.Fatalf("%s hover must highlight in place", label)
				}
				tt.MoveTo(ui.Point{})
				tt.Frame()
				if !bytes.Equal(before.Pix, tt.Image().Pix) {
					t.Fatalf("%s did not clear hover", label)
				}
				tt.ClickAt(el.Bounds.Center())
				if settings != 1 || closes != i {
					t.Fatalf("%s dispatched wrong action", label)
				}
			}
		})
	}
}

func TestRadarMaterial(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			var radar dropui.View
			tt := ui.NewTesterWith(func() {
				k := desktopkit.For(dark)
				k.Apply()
				radar.Render(k, func(s string) string { return s }, model.State{}, dropui.Actions{Close: func() {}})
			}, Width, Height, ui.TesterOptions{Dark: dark, ReduceMotion: true})
			defer tt.Close()
			check := func(label string, material bool) {
				t.Helper()
				img := tt.Image()
				a := img.RGBAAt(40, 60).A
				if a == 0 || (a < 255) != material {
					t.Fatalf("%s: unexpected surface alpha %d", label, a)
				}
				if img.RGBAAt(Width/2, 246).A != 255 {
					t.Fatalf("%s: plane became transparent", label)
				}
			}
			check("unsupported", false)
			tt.SetVibrancy(true)
			check("acrylic", true)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true, ReduceTransparency: true})
			check("reduced transparency", false)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true, HighContrast: true})
			check("high contrast", false)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			check("restored", true)
			tt.SetVibrancy(false)
			check("detached", false)
		})
	}
}

func TestRadarSweep(t *testing.T) {
	var radar dropui.View
	snapshot := ui.NewSignal("Ready")
	tt := ui.NewTester(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.DynamicOn(snapshot.Get, func(message string) {
			if message != "" {
				radar.Render(k, func(s string) string { return s }, model.State{Result: model.Feedback{Message: message}}, dropui.Actions{Close: func() {}})
			}
		})
	}, Width, Height)
	defer tt.Close()
	start := tt.Image()
	tt.Advance(2250 * time.Millisecond)
	// Rebuild from a fresh snapshot mid-turn. The sweep should not restart.
	snapshot.Set("Sending")
	tt.Frame()
	quarter := tt.Image()
	// The 53 degree leading edge first lights the north-east, then the south-east.
	// Compare pixels well inside the fan, away from the moving ripple.
	if start.RGBAAt(Width/2+50, 171).R >= quarter.RGBAAt(Width/2+50, 171).R || start.RGBAAt(Width/2+75, 296).R <= quarter.RGBAAt(Width/2+75, 296).R {
		t.Fatal("background did not sweep clockwise")
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	still := tt.Image()
	tt.Advance(time.Second)
	if tt.FrameRequested() || !bytes.Equal(still.Pix, tt.Image().Pix) {
		t.Fatal("reduced motion must settle")
	}
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
	if !tt.FrameRequested() {
		t.Fatal("sweep did not resume")
	}
	snapshot.Set("")
	tt.Frame()
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("removed radar still requests frames")
	}
}

func TestRadarPortraitLightAndReceipt(t *testing.T) {
	peers := []model.Device{
		{ID: "a", Name: "iPhone", Kind: eng.DeviceKindPhone, Fingerprint: strings.Repeat("1", 32), Link: "P2P"},
		{ID: "b", Name: "MacBook", Kind: eng.DeviceKindComputer, Fingerprint: strings.Repeat("2", 32), Link: "LAN"},
	}
	var radar dropui.View
	result := ui.NewSignal(model.Feedback{Message: "Ready"})
	tt := ui.NewTester(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.DynamicOn(result.Get, func(f model.Feedback) {
			radar.Render(k, func(s string) string { return s }, model.State{Peers: peers, Result: f}, dropui.Actions{Close: func() {}})
		})
	}, Width, Height)
	defer tt.Close()
	target, ok := tt.AccessByRole(ui.RoleImage, "MacBook")
	if !ok {
		t.Fatal("missing right-hand peer")
	}
	center := target.Bounds.Center()
	x, y := int(center.X), int(center.Y)
	start := tt.Image()
	// The beam starts at 53 degrees and reaches the right peer at ~77 degrees.
	tt.Advance(620 * time.Millisecond)
	peak := tt.Image()
	tt.Advance(800 * time.Millisecond)
	fading := tt.Image()
	tt.Advance(time.Second)
	after := tt.Image()
	if peak.RGBAAt(x, y).R <= fading.RGBAAt(x, y).R || fading.RGBAAt(x, y).R <= start.RGBAAt(x, y).R || after.RGBAAt(x, y) != start.RGBAAt(x, y) {
		t.Fatal("portrait should light up, fade and return to its original color")
	}
	if peak.RGBAAt(x+26, y+25) != start.RGBAAt(x+26, y+25) {
		t.Fatal("device badge was tinted")
	}
	result.Set(model.Feedback{ID: "b", Receipt: eng.ReceiptStageRemoteReceived})
	tt.Frame()
	if tt.Image().RGBAAt(x, y) != after.RGBAAt(x, y) {
		t.Fatal("receipt skipped the outgoing portrait")
	}
	// Sample on the tester's 16 ms clock without adding an extra frame per sample.
	advance := func(frames int) {
		for range frames {
			tt.Frame()
		}
	}
	advance(3) // 48 ms
	if tt.Image().RGBAAt(x, y) == after.RGBAAt(x, y) {
		t.Fatal("portrait did not fade")
	}
	advance(9) // 192 ms
	pop := tt.Image()
	if c := pop.RGBAAt(x+32, y); c.G <= c.R || c.G <= c.B {
		t.Fatal("green disc did not overshoot")
	}
	advance(5) // 272 ms
	stroke := tt.Image()
	if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
		designspec.SaveShot(t, dir, "pop.png", pop)
		designspec.SaveShot(t, dir, "stroke.png", stroke)
	}
	if stroke.RGBAAt(x-4, y+10).R < 245 || stroke.RGBAAt(x+14, y-9).R > 100 {
		t.Fatal("check must draw from left to right")
	}
	advance(5) // first frame after 350 ms
	if tt.Image().RGBAAt(x+14, y-9).R < 245 {
		t.Fatal("check did not finish in 350ms")
	}
	if peer, ok := tt.AccessByRole(ui.RoleImage, "MacBook"); !ok || peer.Bounds != target.Bounds {
		t.Fatal("receipt moved drop target")
	}
	result.Set(model.Feedback{Message: "Ready"})
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	still := tt.Image()
	for _, receipt := range []eng.ReceiptStage{"", eng.ReceiptStageRemoteReceived, eng.ReceiptStageRelayStored, eng.ReceiptStageRemoteDiscarded} {
		f := model.Feedback{ID: "b", Message: "status " + string(receipt), Receipt: receipt, Sent: 100, Total: 100}
		result.Set(f)
		tt.Frame()
		done := tt.Image()
		if changed := done.RGBAAt(x, y) != still.RGBAAt(x, y); changed != f.Complete() {
			t.Errorf("receipt %q: target replacement = %v", receipt, changed)
		}
		if done.RGBAAt(Width-x, y) != still.RGBAAt(Width-x, y) {
			t.Fatal("unselected portrait changed")
		}
		if f.Complete() {
			mark := done.RGBAAt(x-4, y+10)
			if mark.R < 245 || mark.G < 245 || mark.B < 245 {
				t.Fatal("missing white check")
			}
		}
		for row := 222; row < 270; row++ {
			i := done.PixOffset(Width/2-24, row)
			if !bytes.Equal(still.Pix[i:i+48*4], done.Pix[i:i+48*4]) {
				t.Fatalf("receipt %s replaced the plane", receipt)
			}
		}
		if bytes.Equal(still.Pix[still.PixOffset(0, Height-60):], done.Pix[done.PixOffset(0, Height-60):]) {
			t.Fatal("missing footer result")
		}
	}
}

// BenchmarkRadarProgress includes scene construction and software rasterization.
// It does not measure transport or OS window creation.
func BenchmarkRadarProgress(b *testing.B) { benchmarkRadarProgress(b, "1235") }
func BenchmarkRadarFullPage(b *testing.B) { benchmarkRadarProgress(b, "12345678") }

func benchmarkRadarProgress(b *testing.B, ids string) {
	var radar dropui.View
	var peers []model.Device
	for _, ch := range ids {
		id := string(ch)
		peers = append(peers, model.Device{ID: id, Name: "Device " + id, Kind: eng.DeviceKindComputer, Fingerprint: strings.Repeat(id, 32), Link: "P2P"})
	}
	sent := ui.NewSignal(0)
	tt := ui.NewTester(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.DynamicOn(sent.Get, func(n int) {
			result := model.Feedback{ID: "1", Message: "Sending", Sent: int64(n), Total: 100}
			radar.Render(k, func(s string) string { return s }, model.State{Peers: peers, Busy: true, Result: result}, dropui.Actions{Close: func() {}})
		})
	}, Width, Height)
	defer tt.Close()
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		n = (n + 1) % 100
		sent.Set(n)
		tt.Frame()
		tt.Image()
	}
}

func TestRadarRetryControls(t *testing.T) {
	var radar dropui.View
	phase := ui.NewSignal(0)
	var session session
	session.ctx = t.Context()
	for i := range 9 {
		id := fmt.Sprint(i)
		session.Peers = append(session.Peers, model.Device{ID: id, Name: id})
	}
	tt := ui.NewTesterWith(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.DynamicOn(phase.Get, func(n int) {
			session.Result = model.Feedback{ID: "0", Message: "retry"}
			if n == 0 {
				session.Result.Retry = "history"
			}
			session.Busy = n != 0
			session.Retrying = n != 0
			session.ShowBusy = n == 2
			radar.Render(k, func(v string) string { return v }, session.State, session.actions(func() {}))
		})
	}, Width, Height, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	for _, label := range []string{"重试", "›"} {
		phase.Set(0)
		tt.Frame()
		initial, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || initial.Disabled {
			t.Fatalf("missing %s", label)
		}
		for _, n := range []int{1, 2} {
			phase.Set(n)
			tt.Frame()
			el, ok := tt.AccessByRole(ui.RoleButton, label)
			if !ok || el.Bounds != initial.Bounds || el.Disabled != (n == 2) {
				t.Fatalf("unstable %s phase %d", label, n)
			}
			tt.ClickAt(el.Bounds.Center())
			if session.Page != 0 {
				t.Fatal("paged during retry")
			}
		}
	}
}

func TestRadarReceiptRoute(t *testing.T) {
	for _, lang := range []string{"zh-CN", "ru", "de", "en", "pt-BR", "ja"} {
		tr := func(s string) string { return i18n.Translate(lang, s) }
		peers := []model.Device{{ID: "a", Name: "Phone", Kind: eng.DeviceKindPhone, Link: "局域网直连", Fingerprint: strings.Repeat("1", 32)}}
		for _, c := range []struct {
			route       eng.TransportRoute
			label, shot string
		}{
			{"", "正在选择传输路径", "select"}, {eng.RouteLANDirect, "局域网直连", "lan"}, {eng.RouteRelay, "已切换到中转", "relay"}, {eng.RouteP2P, "P2P", "p2p"},
		} {
			op := engine.Operation{Phase: eng.PhaseSending, Targets: []engine.TargetStatus{{BackendID: eng.LANInstance, TargetID: "a", TransportRoute: c.route}}}
			if c.route == eng.RouteRelay {
				op.Phase = eng.PhaseCompleted
				op.Targets[0].ReceiptStage = eng.ReceiptStageRelayStored
			}
			state := model.State{Peers: peers, Busy: !op.Done(), Result: receipt("a", op, "")}
			var radar dropui.View
			tt := ui.NewTester(func() {
				k := desktopkit.For(false)
				k.Apply()
				radar.Render(k, tr, state, dropui.Actions{Close: func() {}})
			}, Width, Height)
			if !tt.HasText(tr(c.label)) || c.route != eng.RouteLANDirect && tt.HasText(tr("局域网直连")) {
				t.Errorf("%s %s: %v", lang, c.shot, tt.Texts())
			}
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
				designspec.SaveShot(t, dir, lang+"-"+c.shot+".png", tt.Image())
			}
			tt.Close()
		}
	}
}
