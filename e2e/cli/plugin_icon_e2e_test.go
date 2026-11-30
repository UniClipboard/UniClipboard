package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestPluginDisplayIcon(t *testing.T) {
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}
	const id = "example.icon"
	const repo = "https://github.com/example/icon"
	const manifest = `manifest_version = 1
id = "example.icon"
version = "1.0.0"
api_version = 1
kind = "lua"
entry = "main.lua"
capabilities = ["processor"]
icon = "images/plugin.png"
`
	icon := image.NewNRGBA(image.Rect(0, 0, 152, 152))
	icon.SetNRGBA(76, 76, color.NRGBA{G: 240, A: 160})
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, icon); err != nil {
		t.Fatal(err)
	}
	valid := imageData.Bytes()
	ref := strings.Repeat("a", 40)
	badRef := strings.Repeat("b", 40)
	archive := func(data []byte) []byte {
		return pluginArchive(t, map[string][]byte{
			"repo/spec.toml":         []byte(manifest),
			"repo/main.lua":          []byte("return { id='example.icon', version='1.0.0', api_version=1, capabilities={'processor'}, init=function() end, start=function() end, process=function() end, close=function() end }"),
			"repo/images/plugin.png": data,
		})
	}
	catalog, err := json.Marshal(map[string]any{"version": 1, "plugins": []map[string]any{
		{"id": id, "name": "Icon", "author": "Example", "category": "organize", "version": "1.0.0", "summary": "Icon fixture", "repository": repo, "icon": "tag", "icon_png": valid},
		{"id": "example.bad", "name": "Bad icon", "author": "Example", "category": "organize", "version": "1.0.0", "summary": "Fallback fixture", "repository": "https://github.com/example/bad", "icon": "tag", "icon_png": "invalid base64"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	responses := map[string][]byte{
		"/registry.json": catalog,
		"/codeload.github.com/example/icon/tar.gz/" + ref:    archive(valid),
		"/codeload.github.com/example/icon/tar.gz/" + badRef: archive(valid[:20]),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data, ok := responses[r.URL.Path]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	t.Setenv("UNIC_E2E_GITHUB", server.URL)
	t.Setenv("UNIC_PLUGIN_MIRROR_URL", "off")
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", server.URL+"/registry.json")

	work := shortTemp(t)
	n := &node{home: filepath.Join(work, "home"), sock: filepath.Join(work, "u.sock")}
	if err := initializeFixtureProfile(filepath.Join(binDir, "unic"), n.home, n.env()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n[plugins.instances.\"builtin.tailcat\"]\nenabled=false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	start := func() func() {
		t.Helper()
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, "unicd"))
		cmd.Env = n.env()
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stop := func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
		t.Cleanup(stop)
		for deadline := time.Now().Add(10 * time.Second); !n.listening(); {
			if time.Now().After(deadline) {
				t.Fatal("service did not start")
			}
			time.Sleep(25 * time.Millisecond)
		}
		return stop
	}
	stop := start()
	client := api.NewClient(n.sock)
	market, err := client.PluginMarketplace(ctx, true)
	if err != nil || len(market.Plugins) != 2 || !bytes.Equal(market.Plugins[0].IconPNG, valid) || len(market.Plugins[1].IconPNG) != 0 || market.Plugins[1].Icon != "tag" {
		t.Fatalf("market image or fallback missing: %v", err)
	}
	install := func(commit string, replace bool) api.PluginInfo {
		t.Helper()
		item, err := client.InstallPlugin(ctx, api.PluginInstallRequest{Repository: repo, Ref: commit, Replace: replace})
		if err != nil || item.ID != id || item.Configured || item.RunningVersion != "" {
			t.Fatalf("plugin was not installed in the disabled state: %v", err)
		}
		return item
	}
	checkInstalled := func(want []byte) {
		t.Helper()
		items, err := client.Plugins(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.ID == id && item.Icon == "" && bytes.Equal(item.IconPNG, want) {
				return
			}
		}
		t.Fatal("installed plugin listing has the wrong icon")
	}
	if item := install(ref, false); !bytes.Equal(item.IconPNG, market.Plugins[0].IconPNG) {
		t.Fatal("market and installed icon bytes differ")
	}
	checkInstalled(valid)
	stop()
	start()
	client = api.NewClient(n.sock)
	checkInstalled(valid)
	if item := install(badRef, true); len(item.IconPNG) != 0 {
		t.Fatal("broken PNG was returned by installation")
	}
	checkInstalled(nil)
	if item, err := client.RollbackPlugin(ctx, id); err != nil || !bytes.Equal(item.IconPNG, valid) {
		t.Fatalf("rollback did not restore the previous image: %v", err)
	}
	checkInstalled(valid)
	t.Logf("verified market, installed, restarted and rolled-back PNG SHA-256 %x", sha256.Sum256(valid))
}
