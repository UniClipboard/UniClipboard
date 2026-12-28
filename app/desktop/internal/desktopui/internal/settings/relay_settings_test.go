package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	account "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/cloudauth"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestRelaySelfHostingGuide(t *testing.T) {
	for _, lang := range i18n.Languages {
		t.Run(lang.Code, func(t *testing.T) {
			source := config.Default()
			source.Sync.Enabled = false
			cfg := settings.Fields(source)
			d := fixturePage(t, config.State{Config: source}, nil)
			d.host.Language = func() string { return lang.Code }
			d.host.Translate = func(s string) string { return i18n.Translate(lang.Code, s) }
			var opened []string
			d.host.OpenExternal = func(url string) error {
				opened = append(opened, url)
				return nil
			}
			k := desktopkit.Kit{}
			width := 600 - k.ShellChrome().ActivityRailWidth - 2*desktopkit.WorkspaceInset
			view := ui.NewTester(func() {
				k.UiRoot(func() {
					d.relaySettingsGroup(k, &cfg, func() { t.Fatal("opening the guide saved settings") })
				})
			}, width, 480)
			defer view.Close()
			view.SetScale(2)
			view.Frame()
			if len(opened) != 0 {
				t.Fatal("guide opened before click")
			}
			link, ok := view.AccessByRole(ui.RoleButton, d.tr("如何自部署？ ↗"))
			// A clipped accessibility box loses the inset at the right edge.
			if !ok || link.Bounds.X+link.Bounds.W >= width {
				t.Fatalf("guide missing or clipped: %+v", link.Bounds)
			}
			view.ClickAt(link.Bounds.Center())
			want := "https://docs.uniclipboard.app/core-features/self-hosting-relay"
			if lang.Code == "zh-CN" {
				want = "https://docs.uniclipboard.app/zh/core-features/self-hosting-relay"
			}
			if len(opened) != 1 || opened[0] != want {
				t.Fatalf("opened %q, want only %q", opened, want)
			}
		})
	}
}

func TestRelaySettingsGroupRenderAndInteractions(t *testing.T) {
	source := config.Default()
	source.Sync.Relay.Enabled = true
	source.Sync.Relay.URL = "https://relay.example.com"
	source.Sync.Relay.MaxBytes = 50 << 20
	source.Sync.Relay.AccessKeySet = true
	cfg := settings.Fields(source)

	d := fixturePage(t, config.State{Config: source}, nil)

	d.devices.Accept(api.Status{Peers: []api.PeerStatus{
		{
			ID: "dev-1", Name: "iPhone",
			Bindings: []engineapi.DeviceBinding{{InstanceID: string(engineapi.BackendTailcat), State: "authorized", RelayRouteReady: true}},
		},
		{
			ID: "dev-2", Name: "iPad",
			Bindings: []engineapi.DeviceBinding{{InstanceID: string(engineapi.BackendTailcat), State: "authorized", RelayRouteReady: false}},
		},
	}}, false)
	k := desktopkit.Kit{}
	changed := false
	saved := func() {
		changed = true
		d.Publish()
	}
	tester := ui.NewTester(func() {
		k.Apply()
		ui.Column().Children(func() {
			ui.DynamicOn(d.revision.Signal().Get, func(_ uint64) {
				d.relaySettingsGroup(k, &cfg, saved)
			})
		})
	}, 900, 700)
	defer tester.Close()
	tester.Frame()

	texts := strings.Join(tester.Texts(), " | ")
	proof.AssertPresentTexts(t, texts,
		"混合中转", "如何自部署？ ↗", "1/2 台已就绪", "启用混合中转", "服务地址", "单次大小上限",
		"接入密钥", "用于自建中转服务鉴权（仅写入不回显）。", "已配置", "更换", "清除", "恢复默认",
	)
	proof.AssertAbsentTexts(t, texts, "云服务账号", "退出登录", "重新获取密钥", "一键开启")

	// Clicking 恢复默认 switches SelfHost -> Official, clears custom URL and
	// AccessKeySet, and disables relay when signed out without env fallback.
	if err := tester.Click("恢复默认"); err != nil {
		t.Fatalf("click 恢复默认: %v", err)
	}
	tester.Frame()
	if !changed || cfg.Sync.Relay.URL != "" || cfg.Sync.Relay.AccessKeySet || cfg.Sync.Relay.Enabled {
		t.Fatalf("expected official reset (url=%q set=%v enabled=%v changed=%v)", cfg.Sync.Relay.URL, cfg.Sync.Relay.AccessKeySet, cfg.Sync.Relay.Enabled, changed)
	}

	officialTexts := strings.Join(tester.Texts(), " | ")
	proof.AssertPresentTexts(t, officialTexts, "云服务账号", "官方服务需登录账号后使用。", "登录", "服务地址", "保存")
	proof.AssertAbsentTexts(t, officialTexts, "接入密钥", "填写密钥", "更换", "清除", "重新获取密钥", "一键开启")

	// Service URL input remains discoverable and saveable while signed out in official mode.
	changed = false
	d.relay.urlDraft = "ftp://bad.example"
	d.Publish()
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("click 保存: %v", err)
	}
	tester.Frame()
	if changed || d.relay.urlErr == "" || cfg.Sync.Relay.URL != "" {
		t.Fatalf("expected invalid URL rejected, got err=%q url=%q changed=%v", d.relay.urlErr, cfg.Sync.Relay.URL, changed)
	}

	d.relay.urlDraft = "https://RELAY.Home.Example:443/"
	d.Publish()
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("click 保存 valid URL: %v", err)
	}
	tester.Frame()
	if !changed || d.relay.urlErr != "" || cfg.Sync.Relay.URL != "https://relay.home.example" {
		t.Fatalf("expected normalized URL saved, got err=%q url=%q changed=%v", d.relay.urlErr, cfg.Sync.Relay.URL, changed)
	}
	proof.AssertPresentTexts(t, strings.Join(tester.Texts(), " | "), "接入密钥", "填写密钥")
}

func TestRelaySettingsOfficialStatesToggleAndStability(t *testing.T) {
	dir := t.TempDir()
	source := config.Default()
	source.DeviceName = "Desk Mac"
	source.Sync.Relay.URL = ""
	source.Sync.Relay.Enabled = false
	cfg := settings.Fields(source)

	provCalls := 0
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/device-credentials/relay" && r.Method == http.MethodPost {
			provCalls++
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                 "dc-2",
				"key_prefix":         "uc_dc_synth0002",
				"credential":         "uc_dc_synth0002secretvalue",
				"scopes":             []string{"relay"},
				"relay_url":          "https://relay-nondefault.example",
				"max_transfer_bytes": 25 << 20,
				"expires_at_ms":      time.Now().Add(24 * time.Hour).UnixMilli(),
				"rotate_after_ms":    time.Now().Add(12 * time.Hour).UnixMilli(),
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer cloudSrv.Close()

	activeSess := cloudauth.Session{
		State:        cloudauth.SessionStateActive,
		CloudURL:     cloudSrv.URL,
		AccessToken:  "jwt-test",
		RefreshToken: "refresh-test",
		User:         cloudauth.User{Email: "alice@example.com"},
		SignedInAtMs: 1764200000000,
	}
	if err := cloudauth.SaveSession(dir, activeSess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loginCalls := 0
	d := fixturePage(t, config.State{Revision: "rev-1", Path: filepath.Join(dir, "config.toml"), Config: source}, &cloud.Session{
		HTTPClient: cloudSrv.Client(),
		LoginFn: func(_ context.Context, _ cloudauth.LoginOptions) (cloudauth.Session, error) {
			loginCalls++
			return activeSess, nil
		},
	})
	d.account.Reload(d.config.Current())

	k := desktopkit.Kit{}
	changed := false
	saved := func() {
		changed = true
		d.Publish()
	}
	tester := ui.NewTester(func() {
		k.Apply()
		ui.Column().Children(func() {
			ui.DynamicOn(d.revision.Signal().Get, func(_ uint64) {
				d.relaySettingsGroup(k, &cfg, saved)
				d.cloudAccountGroup(k)
			})
		})
	}, 960, 820)
	defer tester.Close()
	tester.Frame()

	texts := strings.Join(tester.Texts(), " | ")
	proof.AssertPresentTexts(t, texts, "已登录 alice@example.com", "已登录", "退出登录")
	proof.AssertAbsentTexts(t, texts, "接入密钥", "更换", "清除", "重新获取密钥", "一键开启", "uc_dc_", "secretvalue")

	clickSwitch := func(label string) {
		t.Helper()
		n, ok := tester.AccessByRole(ui.RoleSwitch, label)
		if !ok {
			t.Fatalf("missing switch %q", label)
		}
		tester.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	}

	// Toggling ON while signed in without active credential triggers provisioning.
	clickSwitch("启用混合中转")
	tester.Frame()
	if !d.sessions.Cloud.Busy() || loginCalls != 0 {
		t.Fatalf("expected direct provisioning without login dialog, busy=%v loginCalls=%d", d.sessions.Cloud.Busy(), loginCalls)
	}
	var fn func()
	select {
	case fn = <-d.results:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for relay provisioning")
	}
	d.busy = true // skip service writes here. settings-cloud-relay exercises real IPC.
	fn()
	d.busy = false
	d.busySince = time.Time{}
	loaded, ok, err := cloudauth.LoadSession(dir)
	if provCalls != 1 || err != nil || !ok || loaded.DeviceCredential == nil || loaded.DeviceCredential.ID != "dc-2" {
		t.Fatalf("expected 1 provision call and persisted dc-2, provCalls=%d ok=%v err=%v cred=%+v", provCalls, ok, err, loaded.DeviceCredential)
	}
	// Non-default Cloud-advertised RelayURL keeps sync.relay.url empty in config.
	if loaded.DeviceCredential.RelayURL != "https://relay-nondefault.example" || d.relay.urlSynced != "" || d.relay.urlDraft != "" {
		t.Fatalf("expected empty official url drafts after non-default cloud relay_url, got (%q, %q)", d.relay.urlDraft, d.relay.urlSynced)
	}

	cfg.Sync.Relay.Enabled = true
	snapshot := *d.config.Current()
	snapshot.Config.Sync.Relay.Enabled = true
	d.config.Observe(snapshot)
	d.Publish()
	tester.Frame()
	proof.AssertAbsentTexts(t, strings.Join(tester.Texts(), " | "), "uc_dc_", "secretvalue")

	// Fast busy (<120ms) keeps controls visually enabled while ignoring concurrent clicks.
	d.busy = true
	// Keep software-rendered frames inside the fast window even under -race.
	d.busySince = time.Now().Add(5 * time.Second)
	d.Publish()
	tester.Frame()
	sw, ok := tester.AccessByRole(ui.RoleSwitch, "启用混合中转")
	if !ok || sw.Disabled {
		t.Fatalf("expected relay switch visually enabled under <120ms busy threshold, ok=%v disabled=%v", ok, sw.Disabled)
	}
	clickSwitch("启用混合中转")
	if !cfg.Sync.Relay.Enabled {
		t.Fatal("click under busy must be ignored")
	}
	d.busy = false
	d.busySince = time.Time{}

	// External update to reauth_required is detected cleanly on refresh.
	reauthSess := activeSess
	reauthSess.State = cloudauth.SessionStateReauthRequired
	if err := cloudauth.SaveSession(dir, reauthSess); err != nil {
		t.Fatalf("SaveSession reauth: %v", err)
	}
	// Ensure mtime differs even on coarse filesystem timestamps.
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(cloudauth.SessionPath(dir), future, future)
	d.account.Reload(d.config.Current())
	d.Publish()
	tester.Frame()
	reauthTexts := strings.Join(tester.Texts(), " | ")
	proof.AssertPresentTexts(t, reauthTexts, "需重新登录", "重新登录", "登录已失效，请重新登录。", "登录已失效，请重新登录以恢复官方服务。")
	proof.AssertAbsentTexts(t, reauthTexts, "接入密钥", "更换", "清除", "uc_dc_")

	// Clicking toggle ON while reauth_required without fallback launches login.
	cfg.Sync.Relay.Enabled = false
	d.Publish()
	tester.Frame()
	clickSwitch("启用混合中转")
	tester.Frame()
	if !d.sessions.Cloud.Busy() {
		t.Fatal("expected startCloudLogin when enabling official relay in reauth_required state")
	}
	select {
	case fn = <-d.results:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reauth login result")
	}
	d.busy = true
	fn()
	d.busy = false
	if loginCalls != 1 || !d.sessions.Cloud.SignedIn() || d.sessions.Cloud.ReauthRequired() {
		t.Fatalf("expected reauth recovery, loginCalls=%d signedIn=%v", loginCalls, d.sessions.Cloud.SignedIn())
	}

	// Signed-out with host-reported env fallback in official mode hides access key row,
	// notes manual fallback, and allows toggling relay directly; desktop-only env vars
	// must NOT influence hasRelayFallbackKey.
	if err := os.Remove(cloudauth.SessionPath(dir)); err != nil {
		t.Fatalf("remove cloud-session.json: %v", err)
	}
	d.account.Reload(d.config.Current())
	t.Setenv("UNIC_RELAY_ACCESS_KEY", "desktop-only-must-be-ignored")
	cfg = d.sessions.Policy.View().Config
	cfg.Sync.Relay.Enabled = false
	cfg.Sync.Relay.AccessKeySet = false
	cfg.Sync.Relay.EnvAccessKeySet = false
	changed = false
	d.Publish()
	tester.Frame()
	proof.AssertAbsentTexts(t, strings.Join(tester.Texts(), " | "), "当前使用手动配置的接入密钥，也可登录云账号。")

	cfg.Sync.Relay.EnvAccessKeySet = true
	d.Publish()
	tester.Frame()
	fallbackNodes := tester.Texts()
	fallbackTexts := strings.Join(fallbackNodes, " | ")
	proof.AssertPresentTexts(t, fallbackTexts, "当前使用手动配置的接入密钥，也可登录云账号。", "登录")
	proof.AssertNoAccessKeyRow(t, fallbackNodes)
	proof.AssertAbsentTexts(t, fallbackTexts, "desktop-only-must-be-ignored")
	clickSwitch("启用混合中转")
	tester.Frame()
	if !changed || !cfg.Sync.Relay.Enabled || d.sessions.Cloud.Busy() {
		t.Fatalf("expected direct toggle with host env fallback, changed=%v enabled=%v busy=%v", changed, cfg.Sync.Relay.Enabled, d.sessions.Cloud.Busy())
	}

	// Cloud busy <120ms keeps controls visually enabled; >=120ms disables them.
	d.sessions.Cloud.Operation = account.Login
	d.sessions.Cloud.BusySince = time.Now()

	d.Publish()
	tester.Frame()
	if d.showCloudBusy() {
		t.Fatal("expected d.showCloudBusy()=false inside 120ms window")
	}
	swFast, ok := tester.AccessByRole(ui.RoleSwitch, "启用混合中转")
	if !ok || swFast.Disabled {
		t.Fatalf("expected relay switch visually enabled under <120ms cloud busy, ok=%v disabled=%v", ok, swFast.Disabled)
	}
	d.sessions.Cloud.BusySince = time.Now().Add(-200 * time.Millisecond)
	d.Publish()
	tester.Frame()
	swSlow, ok := tester.AccessByRole(ui.RoleSwitch, "启用混合中转")
	if !ok || !swSlow.Disabled {
		t.Fatalf("expected relay switch visually disabled after >=120ms cloud busy, ok=%v disabled=%v", ok, swSlow.Disabled)
	}
	d.sessions.Cloud.Operation = account.Idle
	d.sessions.Cloud.BusySince = time.Time{}
}

func TestCloudAccountLoginPersistsSessionAndProvisionsRelay(t *testing.T) {
	dir := t.TempDir()
	source := config.Default()
	source.DeviceName = "Work Mac"

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/device-credentials/relay" && r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                 "dc-1",
				"key_prefix":         "uc_dc_test1234",
				"credential":         "uc_dc_test1234secretvalue",
				"scopes":             []string{"relay"},
				"relay_url":          "https://relay.uniclipboard.app",
				"max_transfer_bytes": 25 << 20,
				"expires_at_ms":      time.Now().Add(24 * time.Hour).UnixMilli(),
				"rotate_after_ms":    time.Now().Add(12 * time.Hour).UnixMilli(),
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer cloudSrv.Close()

	d := fixturePage(t, config.State{Revision: "rev-1", Path: filepath.Join(dir, "config.toml"), Config: source}, &cloud.Session{
		HTTPClient: cloudSrv.Client(),
		LoginFn: func(_ context.Context, opts cloudauth.LoginOptions) (cloudauth.Session, error) {
			if opts.DeviceName != "Work Mac" {
				t.Errorf("DeviceName = %q, want Work Mac", opts.DeviceName)
			}
			return cloudauth.Session{
				State:        cloudauth.SessionStateActive,
				CloudURL:     cloudSrv.URL,
				AccessToken:  "jwt-test",
				RefreshToken: "refresh-test",
				User:         cloudauth.User{Email: "alice@example.com"},
				SignedInAtMs: 1764200000000,
			}, nil
		},
	})
	d.account.Reload(d.config.Current())

	k := desktopkit.Kit{}
	tester := ui.NewTester(func() {
		k.Apply()
		ui.Column().Children(func() {
			d.cloudAccountGroup(k)
		})
	}, 900, 700)
	tester.Frame()

	if err := tester.Click("登录"); err != nil {
		t.Fatalf("click cloud login: %v", err)
	}
	tester.Frame()
	if !d.sessions.Cloud.Busy() {
		t.Fatal("expected d.live.cloud.Busy()=true while waiting for browser sign-in")
	}

	var fn func()
	select {
	case fn = <-d.results:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cloud login result")
	}
	d.busy = true // prevent mutate from calling nil client
	fn()
	if d.sessions.Cloud.Busy() || d.sessions.Cloud.Err != nil || !d.sessions.Cloud.SignedIn() || d.sessions.Cloud.Label() != "alice@example.com" {
		t.Fatalf("unexpected cloud state after login: signed in=%v", d.sessions.Cloud.SignedIn())
	}
	loaded, ok, err := cloudauth.LoadSession(dir)
	if err != nil || !ok || loaded.User.Email != "alice@example.com" || loaded.DeviceCredential == nil || loaded.DeviceCredential.ID != "dc-1" {
		t.Fatalf("expected persisted cloud session with device credential, got (%+v, %v, %v)", loaded, ok, err)
	}
}

func TestCloudRelayUsageQuotaDisplay(t *testing.T) {
	dir := t.TempDir()
	source := config.Default()
	source.Sync.Enabled = true
	source.Sync.Relay.Enabled = true
	source.Sync.Relay.MaxBytes = 50 << 20
	cfg := settings.Fields(source)

	sess := cloudauth.Session{
		State:             cloudauth.SessionStateActive,
		CloudURL:          "https://cloud.uniclipboard.app",
		AccessToken:       "jwt-test",
		AccessExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
		RefreshToken:      "refresh-test",
		User:              cloudauth.User{ClerkUserID: "u1", Email: "mark@uniclipboard.app"},
		SignedInAtMs:      time.Now().UnixMilli(),
		DeviceCredential: &cloudauth.DeviceCredential{
			ID:               "dc-1",
			KeyPrefix:        "uc_dc_1",
			Credential:       "uc_dc_secret",
			RelayURL:         "https://relay.uniclipboard.app",
			MaxTransferBytes: 25 << 20,
			ExpiresAtMs:      time.Now().Add(24 * time.Hour).UnixMilli(),
		},
	}
	if err := cloudauth.SaveSession(dir, sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	d := fixturePage(t, config.State{Config: source, Path: filepath.Join(dir, "config.toml")}, &cloud.Session{

		FetchUsage: func(_ context.Context, s cloudauth.Session) (cloudauth.RelayUsage, cloudauth.Session, error) {
			return cloudauth.RelayUsage{
				Tier:             "default",
				QuotaBytes:       5 << 30,
				UsedBytes:        4500 << 20, // ~87.9% -> warning
				RemainingBytes:   620 << 20,
				PeriodEnd:        "2027-01-01T00:00:00Z",
				MaxTransferBytes: 25 << 20,
				FetchedAtMs:      time.Now().UnixMilli(),
			}, s, nil
		},
	})
	d.sessions.Cloud.Observe(d.host.Context, d.cloudHost(), false)

	k := desktopkit.Kit{}
	tester := ui.NewTester(func() {
		k.Apply()
		ui.Column().Children(func() {
			ui.DynamicOn(d.revision.Signal().Get, func(_ uint64) { d.cloudSettingsContent(k, &cfg) })
		})
	}, 960, 800)
	tester.Frame()

	select {
	case fn := <-d.results:
		fn()
		d.Publish()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cloud usage fetch")
	}
	tester.Frame()

	texts := strings.Join(tester.Texts(), " | ")
	for _, want := range []string{"Free", "本月已用", "剩余可用", "下次重置（本地时间）", "服务端单次上限", "管理额度 ↗", "即将用完"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("expected cloud page to contain %q, got: %s", want, texts)
		}
	}

	// Switch to exhausted (100%) and verify sidebar indicator + sync summary row.
	d.sessions.Cloud.Usage.UsedBytes = 5 << 30
	d.sessions.Cloud.Usage.RemainingBytes = 0
	sections, _ := d.settingsSidebarSections()
	foundCrit := false
	for _, sec := range sections {
		for _, it := range sec.Items {
			if it.ID == "cloud" && it.Indicator != nil && *it.Indicator == desktopkit.StatusCritical {
				foundCrit = true
			}
		}
	}
	if !foundCrit {
		t.Fatal("expected sidebar cloud item to have StatusCritical indicator when quota exhausted")
	}

	syncTester := ui.NewTester(func() {
		k.Apply()
		ui.Column().Children(func() {
			d.relaySettingsGroup(k, &cfg, func() {})
		})
	}, 960, 800)
	syncTester.Frame()
	syncTexts := strings.Join(syncTester.Texts(), " | ")
	for _, want := range []string{"本月用量", "已用完", "当前套餐服务端单次上限为", "查看详情"} {
		if !strings.Contains(syncTexts, want) {
			t.Fatalf("expected sync page to contain %q, got: %s", want, syncTexts)
		}
	}
}
