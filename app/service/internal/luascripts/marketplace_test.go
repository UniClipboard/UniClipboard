package luascripts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestFetchMarketplaceRemoteCacheAndFallback(t *testing.T) {
	dir := t.TempDir()
	luaDir := filepath.Join(dir, "lua")
	if err := os.MkdirAll(luaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var hits int
	failRemote := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if failRemote {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		cat := api.PluginMarketplace{
			Version:   1,
			UpdatedAt: "2026-11-22",
			Plugins: []api.MarketplaceEntry{
				{
					ID:            "unic.wenshushu",
					Name:          "文叔叔临时分享",
					Author:        "Unic 官方",
					Official:      true,
					Category:      "share",
					Version:       "0.2.0",
					Summary:       "测试远端清单版本",
					ZeroConfig:    true,
					Repository:    "https://github.com/UniClipboard/unic-plugin-wenshushu",
					Ref:           "fc968e8efd8e4ac204194c21c2c08e34e9c26e7e",
					BuildFallback: true,
					Capabilities:  []string{"action"},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(cat)
	}))
	defer srv.Close()

	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", srv.URL)

	ctx := context.Background()
	first := FetchMarketplace(ctx, luaDir, false)
	if first.Source != "remote" || first.Warning != "" || len(first.Plugins) != 1 || first.Plugins[0].Version != "0.2.0" {
		t.Fatalf("unexpected remote fetch: %+v", first)
	}
	if hits != 1 {
		t.Fatalf("expected 1 remote hit, got %d", hits)
	}

	// Second call within TTL uses warm cache without hitting remote server.
	second := FetchMarketplace(ctx, luaDir, false)
	if second.Source != "cache" || second.Warning != "" || hits != 1 {
		t.Fatalf("expected cached catalog without network hit: %+v hits=%d", second, hits)
	}

	// Explicit refresh hits remote server; if remote fails, falls back to cache with warning.
	failRemote = true
	third := FetchMarketplace(ctx, luaDir, true)
	if third.Source != "cache" || third.Warning == "" || hits != 2 {
		t.Fatalf("expected cache fallback with warning on refresh failure: %+v hits=%d", third, hits)
	}

	// Removing cache forces bundled fallback with warning.
	_ = os.Remove(marketplaceCachePath(luaDir))
	fourth := FetchMarketplace(ctx, luaDir, false)
	if fourth.Source != "bundled" || fourth.Warning == "" || len(fourth.Plugins) == 0 || fourth.Plugins[0].ID != "unic.wenshushu" {
		t.Fatalf("expected bundled fallback: %+v", fourth)
	}

	// Explicit offline mode ("off") returns bundled without warning or network calls.
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", "off")
	fifth := FetchMarketplace(ctx, luaDir, true)
	if fifth.Source != "bundled" || fifth.Warning != "" {
		t.Fatalf("expected clean bundled mode when registry=off: %+v", fifth)
	}
}

func TestMarketplaceValidationRejectsInvalidEntries(t *testing.T) {
	valid := BundledMarketplace()
	if err := validateMarketplace(valid); err != nil {
		t.Fatalf("bundled catalog must be valid: %v", err)
	}
	badRepo := BundledMarketplace()
	badRepo.Plugins[0].Repository = "http://evil.example/repo"
	if err := validateMarketplace(badRepo); err == nil {
		t.Fatal("expected non-github repository to be rejected")
	}
	badCat := BundledMarketplace()
	badCat.Plugins[0].Category = "unknown"
	if err := validateMarketplace(badCat); err == nil {
		t.Fatal("expected unknown category to be rejected")
	}
	badID := BundledMarketplace()
	badID.Plugins[0].ID = "builtin.tailcat"
	if err := validateMarketplace(badID); err == nil {
		t.Fatal("expected reserved builtin ID to be rejected")
	}
	// Expired cache triggers refresh.
	dir := t.TempDir()
	cachePath := filepath.Join(dir, marketplaceCacheFile)
	old := marketplaceCacheRecord{FetchedAt: time.Now().Add(-time.Hour), Catalog: valid}
	if err := writeMarketplaceCache(cachePath, old); err != nil {
		t.Fatal(err)
	}
	got, err := readMarketplaceCache(cachePath)
	if err != nil || len(got.Catalog.Plugins) != len(valid.Plugins) {
		t.Fatalf("cache roundtrip failed: %v %+v", err, got)
	}
}

func TestPortableReleaseExcludesNativePlatforms(t *testing.T) {
	cat := BundledMarketplace()
	cat.Version = 2
	cat.Plugins = cat.Plugins[:1]
	p := &cat.Plugins[0]
	p.Ref = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	p.Version = "1.0.0"
	p.Platforms = []string{"any"}
	if err := validateMarketplace(cat); err != nil {
		t.Fatal(err)
	}
	p.Platforms = append(p.Platforms, "darwin/arm64")
	if validateMarketplace(cat) == nil {
		t.Fatal("accepted a mixed portable and native release")
	}
}

func TestCachedMarketplaceStaleMissCorruptAndOffline(t *testing.T) {
	dir := t.TempDir()
	luaDir := filepath.Join(dir, "lua")
	if err := os.MkdirAll(luaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		cat := api.PluginMarketplace{
			Version:   1,
			UpdatedAt: "2026-12-22",
			Plugins: []api.MarketplaceEntry{
				{
					ID:            "unic.wenshushu",
					Name:          "文叔叔临时分享",
					Author:        "Unic 官方",
					Official:      true,
					Category:      "share",
					Version:       "0.3.0",
					Summary:       "远端最新版本",
					ZeroConfig:    true,
					Repository:    "https://github.com/UniClipboard/unic-plugin-wenshushu",
					Ref:           "fc968e8efd8e4ac204194c21c2c08e34e9c26e7e",
					BuildFallback: true,
					Capabilities:  []string{"action"},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(cat)
	}))
	defer srv.Close()
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", srv.URL)

	// 1. Cold miss: no disk cache yet, zero network hits.
	miss, ok := CachedMarketplace(luaDir, "")
	if ok || miss.Version != 0 || miss.Source != "cache" || hits != 0 {
		t.Fatalf("expected cold cache miss without network hit: ok=%v cat=%+v hits=%d", ok, miss, hits)
	}

	// 2. Write a stale (24h old) cache record on disk.
	stale := BundledMarketplace()
	stale.Plugins = stale.Plugins[:1]
	stale.Plugins[0].Version = "0.1.0"
	cachePath := marketplaceCachePath(luaDir)
	if err := writeMarketplaceCache(cachePath, marketplaceCacheRecord{
		FetchedAt: time.Now().Add(-24 * time.Hour),
		Catalog:   stale,
	}); err != nil {
		t.Fatal(err)
	}

	// CachedMarketplace must return the stale persistent cache immediately with zero network hits.
	cached, ok := CachedMarketplace(luaDir, "")
	if !ok || cached.Source != "cache" || cached.Warning != "" || len(cached.Plugins) != 1 || cached.Plugins[0].Version != "0.1.0" || hits != 0 {
		t.Fatalf("expected immediate stale cache hit without network: ok=%v cat=%+v hits=%d", ok, cached, hits)
	}

	// 3. Explicit refresh fetches latest remote and replaces disk cache.
	fresh := FetchMarketplace(context.Background(), luaDir, true)
	if fresh.Source != "remote" || len(fresh.Plugins) != 1 || fresh.Plugins[0].Version != "0.3.0" || hits != 1 {
		t.Fatalf("expected fresh remote catalog: %+v hits=%d", fresh, hits)
	}
	updated, ok := CachedMarketplace(luaDir, "")
	if !ok || updated.Source != "cache" || len(updated.Plugins) != 1 || updated.Plugins[0].Version != "0.3.0" || hits != 1 {
		t.Fatalf("expected updated disk cache after refresh: ok=%v cat=%+v hits=%d", ok, updated, hits)
	}

	// 4. Corrupt cache is treated as a miss (never crashes or returns invalid data).
	if err := os.WriteFile(cachePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if corrupt, ok := CachedMarketplace(luaDir, ""); ok || corrupt.Version != 0 {
		t.Fatalf("expected corrupt cache miss: ok=%v cat=%+v", ok, corrupt)
	}

	// 5. Offline mode returns bundled catalog immediately.
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", "off")
	offlineCat, ok := CachedMarketplace(luaDir, "")
	if !ok || offlineCat.Source != "bundled" || offlineCat.Warning != "" || len(offlineCat.Plugins) == 0 {
		t.Fatalf("expected offline bundled catalog: ok=%v cat=%+v", ok, offlineCat)
	}
}
