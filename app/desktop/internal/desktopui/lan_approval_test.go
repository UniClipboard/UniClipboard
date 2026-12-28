package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestLanApprovalPrimaryHierarchyAndScopeSelection(t *testing.T) {
	var mu sync.Mutex
	var submitted []api.Approval

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := api.NewClient("/nonexistent-in-memory.sock")
	client.WrapTransport(func(_ http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/pending/iphone-new/approve" {
				var body api.Approval
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode approval: %v", err)
				}
				mu.Lock()
				submitted = append(submitted, body)
				mu.Unlock()
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{}`)),
				Header:     make(http.Header),
			}, nil
		})
	})

	d := newFixtureDesktop(t, "devices", "light")
	d.live.Browse.Language = "zh-CN"
	d.attachFixture(fixtureBinding(&fixtureOptions{
		ctx: ctx,

		client:  client,
		jobs:    make(chan func(context.Context) func(), 4),
		results: make(chan func(), 8),
	}))
	d.bindDevices()
	status := api.Status{Pending: []api.PendingPeer{
		{
			ID:           "iphone-new",
			Name:         "iPhone 16 Pro",
			Fingerprint:  "8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
			Revision:     3,
			LANRequestID: "req_dual_1",
			Paths: []engineapi.DeviceBinding{
				{ID: "b-lan", InstanceID: engineapi.LANInstance, State: engineapi.BindingPending, Revision: 1},
				{ID: "b-tc", InstanceID: string(engineapi.BackendTailcat), State: engineapi.BindingPending, Revision: 2},
			},
		}}}
	fixtureSession(d.live).Devices.Accept(status, false)
	d.peers.Observe("")
	go fixtureSession(d.live).Work()
	d.peers.Select("pending:iphone-new")

	drain := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case fn := <-fixtureSession(d.live).Results:
				fn()
			default:
			}
			if !d.live.Busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for live approval job")
	}

	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	tt.Frame()
	if !tt.HasText("确认并连接") || !tt.HasText("自动同步") || !tt.HasText("高级设置") || !tt.HasText("像素猫") {
		t.Fatalf("missing primary hierarchy controls: %v", tt.Texts())
	}

	// Changing scope in the menu must NOT submit anything.
	if err := tt.Click("高级设置"); err != nil {
		t.Fatalf("open scope menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("仅局域网直连"); err != nil {
		t.Fatalf("choose LAN only: %v", err)
	}
	tt.Frame()
	mu.Lock()
	afterMenu := len(submitted)
	mu.Unlock()
	if afterMenu != 0 {
		t.Fatalf("selecting menu option submitted %d requests, want 0", afterMenu)
	}
	if !tt.HasText("仅允许局域网直连") {
		t.Fatalf("primary CTA did not update to LAN-only after scope selection: %v", tt.Texts())
	}

	// Clicking primary CTA submits ONLY the selected LAN binding.
	if err := tt.Click("仅允许局域网直连"); err != nil {
		t.Fatalf("click primary CTA: %v", err)
	}
	drain()
	mu.Lock()
	defer mu.Unlock()
	if len(submitted) != 1 {
		t.Fatalf("submitted count = %d, want 1", len(submitted))
	}
	got := submitted[0]
	if got.LANAction != "allow" || got.LANRequestID != "req_dual_1" || len(got.Bindings) != 1 || got.Bindings[0].ID != "b-lan" {
		t.Fatalf("unexpected LAN approval payload: %+v", got)
	}
}

func TestLanApprovalTrustedInlineAndWaitingCancel(t *testing.T) {
	var mu sync.Mutex
	var lastAction string

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := api.NewClient("/nonexistent-in-memory.sock")
	client.WrapTransport(func(_ http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/pending/linux/approve" {
				var body api.Approval
				if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
					mu.Lock()
					lastAction = body.LANAction
					mu.Unlock()
				}
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{}`)),
				Header:     make(http.Header),
			}, nil
		})
	})

	d := newFixtureDesktop(t, "devices", "light")
	d.live.Browse.Language = "zh-CN"
	d.attachFixture(fixtureBinding(&fixtureOptions{
		ctx: ctx,

		client:  client,
		jobs:    make(chan func(context.Context) func(), 4),
		results: make(chan func(), 8),
	}))
	d.bindDevices()
	status := api.Status{Peers: fixtures.Desktop("light").Status.Peers, Pending: []api.PendingPeer{
		{
			ID:           "linux",
			Name:         "Linux Desktop",
			Trusted:      true,
			Revision:     4,
			LANRequestID: "req_lan_only",
			Paths: []engineapi.DeviceBinding{
				{ID: "b-lan", InstanceID: engineapi.LANInstance, State: engineapi.BindingPending, Revision: 1},
				{ID: "b-tc", InstanceID: string(engineapi.BackendTailcat), State: engineapi.BindingAuthorized, Revision: 2},
			},
		}}}
	fixtureSession(d.live).Devices.Accept(status, false)
	d.peers.Observe("")
	go fixtureSession(d.live).Work()
	d.peers.Select("linux")

	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	if !tt.HasText("允许局域网直连") || !tt.HasText("已信任设备") {
		t.Fatalf("trusted inline approval missing expected controls: %v", tt.Texts())
	}
	if !tt.HasText("Linux Desktop · 已允许跨网络同步。现有权限保持不变。") {
		t.Fatalf("trusted inline approval missing preserved cross-network note: %v", tt.Texts())
	}
	if tt.HasText("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。") {
		t.Fatal("trusted LAN addition must not render new-identity fingerprint verification guidance")
	}

	// Waiting state shows cancel without destructive device removal.
	p := &status.Pending[0]
	p.LANRequestAutomatic = true
	fixtureSession(d.live).Devices.Accept(status, false)
	d.peers.Observe("")
	d.publishView()
	tt.Frame()
	if !tt.HasText("Linux Desktop · 跨网络同步不变。拒绝后不会再自动邀请。") {
		t.Fatal("automatic review lacks refusal notice")
	}
	p.LANRequestRestore = true
	fixtureSession(d.live).Devices.Accept(status, false)
	d.peers.Observe("")
	d.publishView()
	tt.Frame()
	if !tt.HasText("Linux Desktop · 对端不可达，正在等待重连") || !tt.HasText("拒绝") {
		t.Fatal("waiting card missing after interruption")
	}
	p.LANRequestExpiresMS = time.Now().Add(time.Minute).UnixMilli()
	fixtureSession(d.live).Devices.Accept(status, false)
	d.peers.Observe("")
	d.publishView()
	tt.Frame()
	if !tt.HasText("Linux Desktop · 允许后将更新局域网授权，跨网络同步保持不变。") {
		t.Fatal("missing restore guidance")
	}
	p.LANRequestSent = true
	fixtureSession(d.live).Devices.Accept(status, false)
	d.peers.Observe("")
	d.publishView()
	tt.Frame()

	if !tt.HasText("等待对方批准") || !tt.HasText("取消") {
		t.Fatalf("waiting state missing waiting badge or cancel button: %v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-fixtureSession(d.live).Results:
			fn()
		default:
		}
		if !d.live.Busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotAction := lastAction
	mu.Unlock()
	if gotAction != "cancel" {
		t.Fatalf("cancel submitted lan_action=%q, want cancel", gotAction)
	}
}
