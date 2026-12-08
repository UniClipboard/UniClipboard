package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// Failure inventory: a remote translation is dropped by the service, a cache
// loses it after restart, invalid metadata replaces a valid cache, or the
// bundled catalog has no translations while offline, including German.
func TestPluginMarketplaceI18N(t *testing.T) {
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}
	remote := api.PluginMarketplace{Version: 1, Plugins: []api.MarketplaceEntry{{
		ID: "unic.wenshushu", Name: "文叔叔临时分享", Author: "UniClipboard 官方",
		Category: "share", Version: "0.1.1", Summary: "默认简介",
		Repository: "https://github.com/UniClipboard/unic-plugin-wenshushu",
		I18N: map[string]api.MarketplaceText{
			"en": {Name: "Wenshushu Temporary Share", Author: "UniClipboard Official", Summary: "Temporary links"},
			"ja": {Name: "文叔叔で一時共有"},
			"de": {Name: "Temporäres Teilen mit Wenshushu", Author: "UniClipboard (offiziell)"},
		},
	}}}
	var invalid atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		catalog := remote
		if invalid.Load() {
			catalog.Plugins = append([]api.MarketplaceEntry(nil), remote.Plugins...)
			catalog.Plugins[0].I18N = map[string]api.MarketplaceText{"invalid_tag!": {Name: "Bad"}}
		}
		_ = json.NewEncoder(w).Encode(catalog)
	}))
	defer server.Close()
	t.Setenv("UNIC_PLUGIN_MIRROR_URL", "off")
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", server.URL+"/registry.json")

	work := shortTemp(t)
	n := &node{home: filepath.Join(work, "home"), sock: filepath.Join(work, "u.sock")}
	if err := initializeFixtureProfile(filepath.Join(binDir, "unic"), n.home, n.env()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n[plugins.instances.\"builtin.tailcat\"]\nenabled=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	start := func() func() {
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, "unicd"))
		cmd.Env = n.env()
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); !n.listening(); {
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatal("service did not start")
			}
			time.Sleep(25 * time.Millisecond)
		}
		return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	}
	stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	client := api.NewClient(n.sock)
	market, err := client.PluginMarketplace(ctx, true)
	if err != nil || market.Source != "remote" || market.Plugins[0].I18N["en"].Name != "Wenshushu Temporary Share" || market.Plugins[0].I18N["de"].Name != "Temporäres Teilen mit Wenshushu" {
		t.Fatalf("remote catalog lost its translation: %v %+v", err, market)
	}
	stop()
	stop = nil
	stop = start()
	client = api.NewClient(n.sock)
	market, err = client.PluginMarketplace(ctx, false)
	if err != nil || market.Source != "cache" || market.Plugins[0].I18N["ja"].Name != "文叔叔で一時共有" || market.Plugins[0].I18N["de"].Author != "UniClipboard (offiziell)" {
		t.Fatalf("cached catalog lost its translation: %v %+v", err, market)
	}
	invalid.Store(true)
	market, err = client.PluginMarketplace(ctx, true)
	if err != nil || market.Source != "cache" || market.Warning == "" || market.Plugins[0].I18N["en"].Name == "" {
		t.Fatalf("invalid translation replaced cached catalog: %v %+v", err, market)
	}
	stop()
	stop = nil
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", "off")
	stop = start()
	client = api.NewClient(n.sock)
	market, err = client.PluginMarketplace(ctx, true)
	if err != nil || market.Source != "bundled" || market.Plugins[0].I18N["en"].Name == "" || market.Plugins[1].I18N["ru"].Privacy == "" || market.Plugins[0].I18N["de"].Name == "" || market.Plugins[1].I18N["de"].Privacy == "" {
		t.Fatalf("offline bundled catalog has no translations: %v %+v", err, market)
	}
	t.Log("remote, restarted cache, invalid-refresh fallback, and offline bundled catalog preserved translations")
}
