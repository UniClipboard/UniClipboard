package plugins

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	pluginapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func newDisplayPage(language string) *Page {
	cfg := config.Default()
	cfg.Desktop.Language = language
	session := new(pluginapp.Session).Bind()
	market := new(marketplace.Session).Bind()
	host := Host{
		Translate: func(source string) string { return i18n.Translate(language, source) },
		Language:  func() string { return language },
		ShowBusy:  func() bool { return false }, Busy: func() bool { return false },
		Toasts: &desktopkit.ToastStore{}, CollapseSidebar: func() {},
	}
	d := New(&session, &market, settings.New(config.State{Config: cfg}), host)
	d.host.Publish = d.Publish
	return d
}

func TestPluginDisplayUsesLocalizedManifestText(t *testing.T) {
	item := api.PluginInfo{
		ID: "unic.wxime", ImplementationID: "unic.wxime", Version: "0.1.0",
		Name: "微信输入法", Summary: "默认简介",
		I18N: map[string]api.PluginText{"en": {Name: "WeChat IME"}, "ja": {Summary: "概要"}},
	}
	cases := []struct{ language, name, summary string }{
		{"", "微信输入法", "默认简介"},
		{"zh-CN", "微信输入法", "默认简介"},
		{"en", "WeChat IME", "默认简介"},
		{"ja", "微信输入法", "概要"},
		{"ru", "微信输入法", "默认简介"},
	}
	for _, c := range cases {
		d := newDisplayPage(c.language)
		if name, summary := d.pluginDisplay(item); name != c.name || summary != c.summary {
			t.Errorf("%q: got %q / %q", c.language, name, summary)
		}
	}
}

func TestPluginDisplayFallsBackWithoutRepeatingTheID(t *testing.T) {
	d := newDisplayPage("zh-CN")
	item := api.PluginInfo{ID: "unic.wxime", ImplementationID: "unic.wxime", Version: "0.1.0"}
	name, summary := d.pluginDisplay(item)
	if name != "unic.wxime" || summary != "" {
		t.Fatalf("name=%q summary=%q", name, summary)
	}
	if got := pluginSubtitle(item, summary); got != "v0.1.0" {
		t.Fatalf("subtitle=%q", got)
	}
	item.ID = "unic.wxime.work"
	if got := pluginSubtitle(item, ""); got != "unic.wxime · v0.1.0" {
		t.Fatalf("instance subtitle=%q", got)
	}
}

// The private portion of the window cleanup scenario keeps the original
// assertion about the form and the pairing code. This surface has no shell.
func TestPluginsReleaseTransientState(t *testing.T) {
	page := newDisplayPage("zh-CN")
	page.Open("builtin.tailcat")
	k := desktopkit.For(false)
	tt := ui.NewTester(func() {
		k.ScaledUiRoot(1, func() {
			ws := page.Workspace(k, frame.Layout{Scale: 1})
			k.SplitView(ws.Props, ws.Body).Key("workspace-shell")
		})
	}, 1120, 800)
	defer tt.Close()
	if !tt.HasText("同步策略") {
		t.Fatal("missing Tailcat policy")
	}
	if err := tt.Click("执行顺序"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if page.state.view != "order" {
		t.Fatal("order navigation was not applied")
	}
	page.state.form = &model.Form{}
	dialog := &managementDialog{input: "1234"}
	page.state.management = dialog
	page.Leave()
	if page.state.form != nil || dialog.input != "" || page.state.management != nil {
		t.Fatal("plugins retained a form or pairing code after leaving")
	}
}
