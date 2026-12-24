package desktopui

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestExternalAPIHelpers(t *testing.T) {
	if h, p := form.SplitExternalListen("0.0.0.0:18080"); h != "0.0.0.0" || p != "18080" {
		t.Fatalf("splitExternalListen = (%q, %q), want (0.0.0.0, 18080)", h, p)
	}
	if h, p := form.SplitExternalListen("invalid"); h != "127.0.0.1" || p != form.ExternalAPIDefaultPort {
		t.Fatalf("splitExternalListen(invalid) = (%q, %q)", h, p)
	}

	if num, errMsg, warnMsg := validateExternalPort("17420"); num != 17420 || errMsg != "" || warnMsg != "" {
		t.Fatalf("validateExternalPort(17420) = (%d, %q, %q)", num, errMsg, warnMsg)
	}
	if num, errMsg, warnMsg := validateExternalPort("80"); num != 80 || errMsg != "" || warnMsg == "" {
		t.Fatalf("validateExternalPort(80) = (%d, %q, %q), want privileged warning", num, errMsg, warnMsg)
	}
	for _, bad := range []string{"", "0", "65536", "abc", "08080"} {
		if _, errMsg, _ := validateExternalPort(bad); errMsg == "" {
			t.Errorf("validateExternalPort(%q) expected error", bad)
		}
	}

	masked := maskExternalAPIToken("unic_ext_1234567890abcdef1234567890abcdef")
	if !strings.HasPrefix(masked, "unic_ext_") || !strings.HasSuffix(masked, "cdef") || strings.Contains(masked, "1234567890") {
		t.Fatalf("unexpected masked token: %q", masked)
	}
}

func TestExternalAPISettingsUI(t *testing.T) {
	var mu sync.Mutex
	token := ""
	rotateCalls := 0
	ensureCalls := 0

	sock := filepath.Join(t.TempDir(), "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/external-api/token":
			_ = json.NewEncoder(w).Encode(api.ExternalAPIToken{Token: token})
		case "POST /v1/external-api/token":
			ensureCalls++
			if token == "" {
				token = "unic_ext_initialtokenvalue1234567890abcdef1234"
			}
			_ = json.NewEncoder(w).Encode(api.ExternalAPIToken{Token: token})
		case "POST /v1/external-api/token/rotate":
			rotateCalls++
			token = "unic_ext_rotatedtokenvalue1234567890abcdef9999"
			_ = json.NewEncoder(w).Encode(api.ExternalAPIToken{Token: token})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := api.NewClient(sock)
	desk := fixtureDesktop(ctx, client)
	defer desk.Close()
	d := desk.d

	cfg := config.Default()
	cfg.ExternalAPI.Enabled = true
	cfg.ExternalAPI.Listen = "127.0.0.1:17420"
	cfg.ExternalAPI.Listening = true
	d.live.loaded = true
	fixtureSession(d.live).Settings.Observe(config.State{Config: cfg, Revision: "rev-1"})
	d.page = "settings"
	d.settings.Value = "external-api"

	var openedURL, copiedText string
	d.openURL = func(u string) error { openedURL = u; return nil }
	d.copyText = func(s string) error { copiedText = s; return nil }

	view := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	wait := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			view.Frame()
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s", desc)
	}

	// Token starts empty -> shows 生成令牌 button.
	wait("initial empty token loaded", func() bool {
		return d.extAPI.Loaded && view.HasText("生成令牌") && view.HasText("http://127.0.0.1:17420")
	})

	// Click 生成令牌 -> calls POST /v1/external-api/token and reveals generated token.
	if err := view.Click("生成令牌"); err != nil {
		t.Fatalf("click generate token: %v", err)
	}
	wait("token generated", func() bool {
		return d.extAPI.Token != "" && view.HasText("unic_ext_initialtokenvalue1234567890abcdef1234")
	})
	if ensureCalls != 1 {
		t.Fatalf("ensureCalls = %d, want 1", ensureCalls)
	}

	// Copy token copies full token.
	if err := view.Click("复制"); err != nil {
		t.Fatalf("click copy token: %v", err)
	}
	view.Frame()
	if copiedText != "unic_ext_initialtokenvalue1234567890abcdef1234" {
		t.Fatalf("copiedText = %q, want generated token", copiedText)
	}

	// Hide token -> masks it.
	if err := view.Click("隐藏"); err != nil {
		t.Fatalf("click hide token: %v", err)
	}
	view.Frame()
	if d.extAPI.tokenVisible || view.HasText("unic_ext_initialtokenvalue1234567890abcdef1234") {
		t.Fatal("expected token to be masked after clicking 隐藏")
	}

	// Open rotate confirmation dialog and confirm.
	if err := view.Click("重新生成"); err != nil {
		t.Fatalf("click rotate: %v", err)
	}
	view.Frame()
	if !d.extAPI.rotateDialogOpen || !view.HasText("重新生成访问令牌？") {
		t.Fatal("expected rotate confirmation dialog to open")
	}
	if err := view.Click("确认重新生成"); err != nil {
		t.Fatalf("click confirm rotate: %v", err)
	}
	wait("token rotated", func() bool {
		return d.extAPI.Token == "unic_ext_rotatedtokenvalue1234567890abcdef9999"
	})
	if rotateCalls != 1 {
		t.Fatalf("rotateCalls = %d, want 1", rotateCalls)
	}

	// Docs link opens zh docs URL.
	if err := view.Click("查看完整文档 ↗"); err != nil {
		t.Fatalf("click docs link: %v", err)
	}
	view.Frame()
	if openedURL != externalAPIDocsURLZH {
		t.Fatalf("openedURL = %q, want %q", openedURL, externalAPIDocsURLZH)
	}

	// Bind 0.0.0.0 shows security warning and LAN pill.
	d.live.Settings.View().Config.ExternalAPI.Listen = "0.0.0.0:18080"
	d.publishView()
	view.Frame()
	if !view.HasText("局域网可访问") || !view.HasText("http://0.0.0.0:18080") {
		t.Fatal("expected LAN pill and 0.0.0.0:18080 endpoint")
	}

	// Port conflict state shows 监听失败 pill.
	d.live.Settings.View().Config.ExternalAPI.ListenError = "cannot bind external API listener"
	d.publishView()
	view.Frame()
	if !view.HasText("监听失败") {
		t.Fatal("expected 监听失败 pill when ListenError is set")
	}
}
