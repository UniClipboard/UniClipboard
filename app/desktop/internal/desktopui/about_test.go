package desktopui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	feed "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

// Verify targets independently of the page constants.
const (
	sponsorChannelURL   = "https://afdian.com/a/mkdir700"
	githubRepositoryURL = "https://github.com/UniClipboard/UniClipboard"
	websiteURL          = "https://uniclipboard.app"
	privacyPolicyURL    = "https://github.com/UniClipboard/UniClipboard"
	termsOfServiceURL   = "https://github.com/UniClipboard/UniClipboard"
	aboutMaintainersURL = "https://github.com/UniClipboard/UniClipboard/blob/main/ABOUT.md"
	releaseDownloadURL  = "https://uniclipboard.app/download"
)

func TestParseAboutChannel(t *testing.T) {
	cases := []struct {
		ver, cfg, want string
	}{
		{"2.0.0", "stable", "stable"},
		{"2.0.0", "alpha", "alpha"},
		{"0.4.0-alpha.6", "stable", "alpha"},
		{"0.4.0-beta.1", "stable", "beta"},
		{"0.4.0-rc.2", "stable", "rc"},
		{"dev", "stable", "dev"},
		{"dev", "alpha", "alpha"},
	}
	for _, tc := range cases {
		if got := update.ReleaseChannel(tc.ver, tc.cfg); got != tc.want {
			t.Errorf("update.ReleaseChannel(%q, %q) = %q, want %q", tc.ver, tc.cfg, got, tc.want)
		}
	}
}

func newTestAboutLive(t *testing.T) (*Desktop, *viewState) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d := fixtureView(&viewState{page: "settings",
		theme:    "light",
		layout:   "list",
		nav:      desktopkit.NavState{Value: "all"},
		gridSize: .4,

		version: "2.0.0", buildNumber: "1",
	})
	cfg := config.Default()
	d.live = fixtureBinding(&fixtureOptions{
		ctx: ctx,

		client:  api.NewClient(filepath.Join(t.TempDir(), "unused.sock")),
		jobs:    make(chan func(context.Context) func(), 16),
		results: make(chan func(), 32),

		loaded:    true,
		connected: true,
		key:       d.liveQueryKey(),

		config: settings.New(config.State{Config: cfg}),
	})
	d.bindSettingsSessions()
	d.settings.Select("about")
	return &Desktop{d: d}, d
}

func TestAboutHeaderAndLinks(t *testing.T) {
	desktop := &Desktop{d: newFixtureDesktop(t, "settings", "light")}
	d := desktop.d
	d.settings.Select("about")
	var opened []string
	var copied string
	desktop.SetOpenExternal(func(u string) error {
		opened = append(opened, u)
		return nil
	})
	d.copyText = func(s string) error {
		copied = s
		return nil
	}

	tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{})
	if dir := os.Getenv("UNIC_ABOUT_CAPTURE_DIR"); dir != "" {
		savePNG := func(name string, tester *ui.Tester) {
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tester.Image()); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
		}
		savePNG("about-light.png", tt)
		darkDesktop := &Desktop{d: newFixtureDesktop(t, "settings", "dark")}
		darkDesktop.d.settings.Select("about")
		darkTT := ui.NewTesterWith(func() { darkDesktop.d.view() }, 1100, 900, ui.TesterOptions{Dark: true})
		savePNG("about-dark.png", darkTT)
	}
	for _, want := range []string{
		"Unic",
		"Stable",
		"跨设备剪贴板同步",
		"版本 2.0.0 (1)",
		"复制版本",
		"已是最新",
		"检查更新",
		"自动检查更新",
		"后台下载更新",
		"更新渠道",
		"GitHub",
		"源码与 Star",
		"官方网站",
		"文档与下载",
		"关于与维护者",
		"项目背景",
		"赞助支持",
		"爱发电",
		"赞助者",
		"3 位支持者",
		"Ada Lovelace",
		"金牌",
		"成为赞助者",
		"隐私政策",
		"使用条款",
		"© 2025 Unic. All rights reserved.",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected About text %q", want)
		}
	}

	// Copy diagnostic version string from hero card.
	if err := tt.Click("复制版本"); err != nil {
		t.Fatalf("click copy-version: %v", err)
	}
	expected := "Unic 2.0.0 (1) · " + runtime.GOOS + "/" + runtime.GOARCH
	if src := strings.TrimSpace(releaseinfo.Source); src != "" && src != "unknown" {
		expected += " (" + src[:min(7, len(src))] + ")"
	}
	if copied != expected {
		t.Fatalf("copied version = %q, want %q", copied, expected)
	}

	// Click sponsor, resource tile, and footer links.
	for _, tc := range []struct {
		label string
		url   string
	}{
		{"GitHub", githubRepositoryURL},
		{"官方网站", websiteURL},
		{"关于与维护者", aboutMaintainersURL},
		{"赞助支持", sponsorChannelURL},
		{"成为赞助者", sponsorChannelURL},
		{"隐私政策", privacyPolicyURL},
		{"使用条款", termsOfServiceURL},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click %q: %v", tc.label, err)
		}
		if len(opened) == 0 || opened[len(opened)-1] != tc.url {
			t.Fatalf("click %q opened %v, want %q", tc.label, opened, tc.url)
		}
	}

	// Verify 10 all-gold sponsors render with unified gold header (no redundant per-chip "金牌" badges).
	goldDesktop := &Desktop{d: newFixtureDesktop(t, "settings", "light")}
	goldDesktop.d.settings.Select("about")

	goldDesktop.d.live.Sponsors.Loaded = true
	goldDesktop.d.live.Sponsors.Items = []feed.Sponsor{
		{ID: "g1", Name: "Ada Lovelace", Note: "希望 Unic 越来越好", Tier: "gold", URL: sponsorChannelURL},
		{ID: "g2", Name: "Grace Hopper", Note: "本地优先太赞了", Tier: "gold", URL: githubRepositoryURL},
		{ID: "g3", Name: "Linus Torvalds", Note: "Keep shipping!", Tier: "gold"},
		{ID: "g4", Name: "云端用户", Note: "跨设备同步很好用", Tier: "gold"},
		{ID: "g5", Name: "Kenji Sato", Note: "毎日使っています", Tier: "gold"},
		{ID: "g6", Name: "林深见鹿", Note: "局域网秒传超快", Tier: "gold"},
		{ID: "g7", Name: "Alex Rivera", Note: "Great macOS app", Tier: "gold"},
		{ID: "g8", Name: "Momo", Note: "加油更新！", Tier: "gold"},
		{ID: "g9", Name: "陈默", Note: "期待更多插件", Tier: "gold"},
		{ID: "g10", Name: "Elena K.", Note: "Clean & fast", Tier: "gold"},
	}
	goldTT := ui.NewTesterWith(func() { goldDesktop.d.view() }, 1100, 900, ui.TesterOptions{})
	if !goldTT.HasText("金牌赞助者 · 10") {
		t.Fatal("missing unified all-gold sponsors header")
	}
	for _, txt := range goldTT.Texts() {
		if txt == "金牌" {
			t.Fatal("all-gold sponsors should not repeat standalone 金牌 badges on every chip")
		}
	}
	if dir := os.Getenv("UNIC_ABOUT_CAPTURE_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "about-10-gold-light.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, goldTT.Image()); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()

		goldDark := &Desktop{d: newFixtureDesktop(t, "settings", "dark")}
		goldDark.d.settings.Select("about")

		goldDark.d.live.Sponsors.Loaded = true
		goldDark.d.live.Sponsors.Items = goldDesktop.d.live.Sponsors.Items
		goldDarkTT := ui.NewTesterWith(func() { goldDark.d.view() }, 1100, 900, ui.TesterOptions{Dark: true})
		fd, err := os.Create(filepath.Join(dir, "about-10-gold-dark.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(fd, goldDarkTT.Image()); err != nil {
			t.Fatal(err)
		}
		_ = fd.Close()
	}
}

func TestAboutUpdatePreferencesAndAlphaConfirmation(t *testing.T) {
	desktop, d := newTestAboutLive(t)

	d.live.Sponsors.Loaded = true // hide sponsors to keep focus on update controls

	status := desktopmodel.UpdateStatus{
		Supported:          true,
		Owner:              "direct",
		AutoCheckUpdate:    true,
		AutoDownloadUpdate: false,
	}
	checkCalls := 0
	var lastAutoCheck, lastAutoDownload *bool
	fixtureUpdates(desktop.d.live).Configure(
		func() desktopmodel.UpdateStatus { return status },
		func() { checkCalls++ },
		func(ac, ad *bool) {
			if ac != nil {
				v := *ac
				lastAutoCheck = &v
				status.AutoCheckUpdate = v
			}
			if ad != nil {
				v := *ad
				lastAutoDownload = &v
				status.AutoDownloadUpdate = v
			}
		},
	)

	tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{})

	// 1. Clicking Check for updates invokes updater check.
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if checkCalls != 1 {
		t.Fatalf("checkCalls = %d, want 1", checkCalls)
	}

	// 2. Toggle background download on while auto-check is enabled.
	dlSwitch, ok := tt.AccessByRole(ui.RoleSwitch, "后台下载更新")
	if !ok {
		t.Fatal("auto-download switch missing")
	}
	tt.Press(ui.Point{X: dlSwitch.Bounds.X + dlSwitch.Bounds.W/2, Y: dlSwitch.Bounds.Y + dlSwitch.Bounds.H/2}, 0)
	tt.Release(ui.Point{X: dlSwitch.Bounds.X + dlSwitch.Bounds.W/2, Y: dlSwitch.Bounds.Y + dlSwitch.Bounds.H/2})
	if lastAutoDownload == nil || !*lastAutoDownload || !status.AutoDownloadUpdate {
		t.Fatalf("expected autoDownloadUpdate=true, got %+v", status)
	}

	// 3. Toggle auto-check off -> auto-download disables and displays disabled hint.
	chkSwitch, ok := tt.AccessByRole(ui.RoleSwitch, "自动检查更新")
	if !ok {
		t.Fatal("auto-check switch missing")
	}
	tt.Press(ui.Point{X: chkSwitch.Bounds.X + chkSwitch.Bounds.W/2, Y: chkSwitch.Bounds.Y + chkSwitch.Bounds.H/2}, 0)
	tt.Release(ui.Point{X: chkSwitch.Bounds.X + chkSwitch.Bounds.W/2, Y: chkSwitch.Bounds.Y + chkSwitch.Bounds.H/2})
	if lastAutoCheck == nil || *lastAutoCheck || status.AutoCheckUpdate {
		t.Fatalf("expected autoCheckUpdate=false, got %+v", status)
	}
	if !tt.HasText("请先开启「自动检查更新」") {
		t.Fatal("missing disabled hint when auto-check is off")
	}
	// Persisted autoDownloadUpdate remains true, while rendered switch is unchecked and disabled.
	if !status.AutoDownloadUpdate {
		t.Fatal("turning off auto-check should preserve persisted autoDownloadUpdate")
	}
	dlSwitch, ok = tt.AccessByRole(ui.RoleSwitch, "后台下载更新")
	if !ok || !dlSwitch.Disabled || dlSwitch.Checked {
		t.Fatalf("expected auto-download switch disabled and unchecked, got %+v", dlSwitch)
	}

	// 4. Switching channel to Alpha in demo mode shows warning dialog first.
	demo := &Desktop{d: newFixtureDesktop(t, "settings", "light")}
	demo.d.settings.Select("about")
	dt := ui.NewTesterWith(func() { demo.d.view() }, 1100, 900, ui.TesterOptions{})
	if err := dt.Click("内测版"); err != nil {
		t.Fatalf("select alpha: %v", err)
	}
	if !demo.d.live.Updates.ConfirmingAlpha || !dt.HasText("切换到内测版？") {
		t.Fatal("alpha warning dialog did not open")
	}
	if demo.d.currentUpdateChannel() != "stable" {
		t.Fatalf("channel changed before confirmation: %s", demo.d.currentUpdateChannel())
	}
	// Cancel keeps stable.
	if err := dt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	dt.Advance(400 * time.Millisecond)
	if demo.d.currentUpdateChannel() != "stable" {
		t.Fatalf("channel changed after cancel: %s", demo.d.currentUpdateChannel())
	}
	// Re-open and confirm switches to alpha.
	dt.Advance(500 * time.Millisecond)
	if err := dt.Click("内测版"); err != nil {
		t.Fatal(err)
	}
	if err := dt.Click("继续切换"); err != nil {
		t.Fatal(err)
	}
	dt.Advance(400 * time.Millisecond)
	if demo.d.currentUpdateChannel() != "alpha" {
		t.Fatalf("channel not switched to alpha: %s", demo.d.currentUpdateChannel())
	}
	if !dt.HasText("Alpha") {
		t.Fatal("channel badge did not update to Alpha")
	}
}

func TestAboutExternalOwnerAndDevBuild(t *testing.T) {
	// 1. Package-manager owner opens manual update dialog with copyable command.
	desktop, d := newTestAboutLive(t)

	d.live.Sponsors.Loaded = true
	var copied, opened string
	d.copyText = func(s string) error { copied = s; return nil }
	desktop.SetOpenExternal(func(u string) error { opened = u; return nil })
	fixtureUpdates(desktop.d.live).Configure(
		func() desktopmodel.UpdateStatus {
			return desktopmodel.UpdateStatus{Supported: false, Owner: "Homebrew"}
		},
		nil,
		nil,
	)

	tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{})
	if !tt.HasText("此安装由 Homebrew 管理更新，应用内自动更新已关闭。") {
		t.Fatal("missing external owner notice")
	}
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("请通过系统包管理器升级") || !tt.HasText("brew upgrade --cask uniclipboard") {
		t.Fatal("manual update dialog did not show Homebrew command")
	}
	if err := tt.Click("复制命令"); err != nil {
		t.Fatal(err)
	}
	if copied != "brew upgrade --cask uniclipboard" || !tt.HasText("已复制") {
		t.Fatalf("copy command failed: copied=%q", copied)
	}
	if err := tt.Click("打开发布页"); err != nil {
		t.Fatal(err)
	}
	if opened != releaseDownloadURL {
		t.Fatalf("opened=%q, want %q", opened, releaseDownloadURL)
	}

	// 2. Dev build shows disabled-in-dev notice on click.
	devDesktop, devD := newTestAboutLive(t)
	devD.version = "dev"
	devD.buildNumber = "0"

	devD.live.Sponsors.Loaded = true
	fixtureUpdates(devDesktop.d.live).Configure(func() desktopmodel.UpdateStatus { return desktopmodel.UpdateStatus{Supported: false, Owner: "direct"} }, nil, nil)
	devTT := ui.NewTesterWith(func() { devD.view() }, 1100, 900, ui.TesterOptions{})
	if !devTT.HasText("Dev") || !devTT.HasText("版本 dev") {
		t.Fatal("missing Dev badge or version")
	}
	if err := devTT.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if !devTT.HasText("当前开发构建未启用应用内更新。") {
		t.Fatal("missing dev-build update notice")
	}
}

func TestAboutPortableUpdateCheck(t *testing.T) {
	desktop, d := newTestAboutLive(t)

	d.live.Sponsors.Loaded = true
	status := desktopmodel.UpdateStatus{
		Owner: appupdates.PortableOwner, Supported: runtime.GOOS == "windows", AutoCheckUpdate: true,
	}
	checked := false
	fixtureUpdates(desktop.d.live).Configure(func() desktopmodel.UpdateStatus { return status }, func() { checked = true }, func(*bool, *bool) {})
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{})
	autoCheck, ok := tt.AccessByRole(ui.RoleSwitch, "自动检查更新")
	if !ok || autoCheck.Disabled == status.Supported {
		t.Fatalf("unexpected auto-check control: %+v", autoCheck)
	}
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if checked != status.Supported || tt.HasText("请下载新的便携版") == status.Supported {
		t.Fatalf("check invoked = %t, manual update opened = %t", checked, tt.HasText("请下载新的便携版"))
	}
}

func TestAboutSponsorsAsyncLifecycle(t *testing.T) {
	// 1. Verify JSON parsing and filtering rules.
	parsed, err := about.ParseSponsorsJSON([]byte(`{"items":[{"id":"s1","name":"Grace Hopper","tier":"gold","url":"https://example.com/grace","avatar":"https://example.com/avatar.png"},{"id":"","name":"  "},{"id":"s2","name":"Alan Turing","note":"Great tool","tier":"regular","url":"javascript:alert(1)"}],"count":3}`))
	if err != nil || len(parsed) != 2 || parsed[0].Name != "Grace Hopper" || parsed[1].Name != "Alan Turing" {
		t.Fatalf("about.ParseSponsorsJSON unexpected: %+v, err=%v", parsed, err)
	}

	// 2. Build a tiny valid PNG for avatar decoding test.
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 43, G: 127, B: 255, A: 255})
		}
	}
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	desktop, d := newTestAboutLive(t)
	fixtureSponsors(d.live).Fetch = func(ctx context.Context) ([]feed.Sponsor, error) {
		select {
		case <-release:
			return parsed, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fixtureSponsors(d.live).FetchAvatar = func(_ context.Context, rawURL string) ([]byte, error) {
		if rawURL == "https://example.com/avatar.png" {
			return pngBuf.Bytes(), nil
		}
		return nil, errors.New("not found")
	}
	var opened []string
	desktop.SetOpenExternal(func(u string) error { opened = append(opened, u); return nil })

	tt := ui.NewTesterWith(func() { d.view() }, 1100, 900, ui.TesterOptions{})
	// Immediately visible with heading and loading skeletons while async fetch is in flight.
	if !tt.HasText("赞助者") || !tt.HasText("感谢以下朋友的赞助支持，让 Unic 持续向前。") {
		t.Fatal("sponsors section should render loading state immediately")
	}
	if tt.HasText("Grace Hopper") {
		t.Fatal("sponsors should not appear before fetch settles")
	}

	// Match the actual synthetic blue pixels inside the named sponsor.
	decoded := func() bool {
		chip, ok := tt.AccessByRole(ui.RoleButton, "Grace Hopper")
		if !ok {
			return false
		}
		im := tt.Image()
		b := chip.Bounds
		for y := int(b.Y); y < int(b.Y+b.H); y++ {
			for x := int(b.X); x < int(b.X+b.W); x++ {
				if im.RGBAAt(x, y) == (color.RGBA{R: 43, G: 127, B: 255, A: 255}) {
					return true
				}
			}
		}
		return false
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		if d.live.Sponsors.Loaded && decoded() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !d.live.Sponsors.Loaded || len(d.live.Sponsors.Items) != 2 {
		t.Fatalf("sponsors did not load: loaded=%v count=%d", d.live.Sponsors.Loaded, len(d.live.Sponsors.Items))
	}
	if !decoded() {
		t.Fatal("sponsor avatar did not decode")
	}
	if !tt.HasText("Grace Hopper") || !tt.HasText("金牌") || !tt.HasText("Alan Turing") || !tt.HasText("Great tool") {
		t.Fatal("rendered sponsors missing expected text")
	}
	if err := tt.Click("Grace Hopper"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != "https://example.com/grace" {
		t.Fatalf("unexpected opened URLs: %v", opened)
	}
	// javascript: URL must not be clickable.
	if _, ok := tt.AccessByRole(ui.RoleButton, "Alan Turing"); ok {
		t.Fatal("sponsor with javascript: URL must not be a clickable button")
	}

	// 3. Fetch failure hides the Sponsors section completely.
	_, errD := newTestAboutLive(t)
	fixtureSponsors(errD.live).Fetch = func(context.Context) ([]feed.Sponsor, error) {
		return nil, errors.New("offline")
	}
	errTT := ui.NewTesterWith(func() { errD.view() }, 1100, 900, ui.TesterOptions{})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		errTT.Advance(20 * time.Millisecond)
		if errD.live.Sponsors.Loaded {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !errD.live.Sponsors.Loaded {
		t.Fatal("failed sponsors fetch did not settle")
	}
	if errTT.HasText("赞助者") {
		t.Fatal("sponsors section must hide after fetch failure")
	}
}
