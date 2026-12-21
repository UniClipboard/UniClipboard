package luascripts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func buildTestTarGz(t *testing.T, files map[string][]byte, withPAX bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if withPAX {
		if err := tw.WriteHeader(&tar.Header{
			Typeflag:   tar.TypeXGlobalHeader,
			Name:       "pax_global_header",
			PAXRecords: map[string]string{"comment": "synthetic archive"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type routeTransport struct {
	target *url.URL
}

func (r routeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	host := clone.URL.Host
	clone.URL.Scheme = r.target.Scheme
	clone.URL.Host = r.target.Host
	clone.URL.Path = "/" + host + clone.URL.Path
	clone.URL.RawPath = ""
	clone.Host = r.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestFetchMarketplaceWithMirrorAndEnvPrecedence(t *testing.T) {
	dir := t.TempDir()
	luaDir := filepath.Join(dir, "lua")
	if err := os.MkdirAll(luaDir, 0700); err != nil {
		t.Fatal(err)
	}

	makeCatalog := func(ver string) api.PluginMarketplace {
		return api.PluginMarketplace{
			Version:   1,
			UpdatedAt: "2026-11-26",
			Plugins: []api.MarketplaceEntry{
				{
					ID:           "unic.demo",
					Name:         "Demo",
					Author:       "Unic",
					Category:     "text",
					Version:      ver,
					Summary:      "Demo plugin",
					Repository:   "https://github.com/UniClipboard/unic-plugin-demo",
					Ref:          strings.Repeat("a", 40),
					Capabilities: []string{"processor"},
				},
			},
		}
	}

	for _, key := range []string{"UNIC_PLUGIN_REGISTRY_URL", "UNIC_PLUGIN_MIRROR_URL"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	var publicV2 atomic.Bool
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if isLoopbackHost(req.URL.Hostname()) {
			return transport.RoundTrip(req)
		}
		if req.URL.String() != defaultV2URL {
			return nil, errors.New("unexpected public registry request")
		}
		if !publicV2.Load() {
			return nil, errors.New("v2 unavailable")
		}
		cat := makeCatalog("2.0.0")
		cat.Version = 2
		cat.Plugins[0].Platforms = []string{"any"}
		data, err := json.Marshal(cat)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data))}, err
	})
	var mirrorHits atomic.Int32
	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/registry.json" {
			http.NotFound(w, r)
			return
		}
		mirrorHits.Add(1)
		_ = json.NewEncoder(w).Encode(makeCatalog("1.0.0-mirror"))
	}))
	defer mirrorSrv.Close()

	envMirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/registry.json" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(makeCatalog("1.0.0-env-mirror"))
	}))
	defer envMirrorSrv.Close()

	explicitRegSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(makeCatalog("1.0.0-explicit-reg"))
	}))
	defer explicitRegSrv.Close()

	ctx := context.Background()

	// 1. Configured mirror URL with subpath prefix serves /prefix/registry.json.
	got := FetchMarketplaceWithMirror(ctx, luaDir, true, mirrorSrv.URL+"/prefix/")
	if got.Source != "remote" || len(got.Plugins) != 1 || got.Plugins[0].Version != "1.0.0-mirror" {
		t.Fatalf("unexpected mirror catalog: %+v", got)
	}
	if mirrorHits.Load() != 1 {
		t.Fatalf("expected 1 mirror hit, got %d", mirrorHits.Load())
	}

	publicV2.Store(true)
	got = FetchMarketplaceWithMirror(ctx, luaDir, true, mirrorSrv.URL+"/prefix/")
	if got.Version != 2 || got.Source != "remote" || mirrorHits.Load() != 1 {
		t.Fatal("v2 must precede the v1 mirror")
	}
	publicV2.Store(false)

	// 2. UNIC_PLUGIN_MIRROR_URL overrides configured mirrorURL.
	t.Setenv("UNIC_PLUGIN_MIRROR_URL", envMirrorSrv.URL)
	got = FetchMarketplaceWithMirror(ctx, luaDir, true, mirrorSrv.URL+"/prefix")
	if got.Source != "remote" || got.Plugins[0].Version != "1.0.0-env-mirror" {
		t.Fatalf("expected env mirror to win: %+v", got)
	}

	// 3. UNIC_PLUGIN_REGISTRY_URL overrides UNIC_PLUGIN_MIRROR_URL and configured mirror.
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", explicitRegSrv.URL)
	got = FetchMarketplaceWithMirror(ctx, luaDir, true, mirrorSrv.URL+"/prefix")
	if got.Source != "remote" || got.Plugins[0].Version != "1.0.0-explicit-reg" {
		t.Fatalf("expected explicit registry URL to win: %+v", got)
	}

	// 4. UNIC_PLUGIN_REGISTRY_URL=off stays completely offline even with mirror configured.
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", "off")
	got = FetchMarketplaceWithMirror(ctx, luaDir, true, mirrorSrv.URL+"/prefix")
	if got.Source != "bundled" || got.Warning != "" {
		t.Fatalf("expected offline bundled catalog: %+v", got)
	}
}

func TestInstallFromMirrorSkipsCommitAPIAndPreservesCanonicalLock(t *testing.T) {
	dir := t.TempDir()
	luaDir := filepath.Join(dir, "lua")
	commit := strings.Repeat("a", 40)
	manifest := `manifest_version = 1
id = "example.mirrorlua"
version = "1.0.0"
api_version = 1
kind = "lua"
entry = "main.lua"
capabilities = ["processor"]
`
	sourceTar := buildTestTarGz(t, map[string][]byte{
		"demo-root/spec.toml": []byte(manifest),
		"demo-root/main.lua":  []byte("return { id='example.mirrorlua', version='1.0.0', api_version=1, capabilities={'processor'}, init=function() end, start=function() end, process=function() end, close=function() end }"),
	}, true)

	var apiHits, codeloadHits atomic.Int32
	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api.github.com/repos/example/demo/commits/" + commit:
			apiHits.Add(1)
			_, _ = fmt.Fprintf(w, `{"sha":%q}`, commit)
		case "/codeload.github.com/example/demo/tar.gz/" + commit:
			codeloadHits.Add(1)
			_, _ = w.Write(sourceTar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirrorSrv.Close()

	id, err := Install(context.Background(), luaDir, InstallOptions{
		Repository: "https://github.com/Example/Demo.git",
		Ref:        commit,
		MirrorURL:  mirrorSrv.URL,
	})
	if err != nil {
		t.Fatalf("Install from mirror: %v", err)
	}
	if id != "example.mirrorlua" {
		t.Fatalf("id = %q, want example.mirrorlua", id)
	}
	if apiHits.Load() != 0 {
		t.Fatalf("expected 40-char commit ref to skip api.github.com, got %d hits", apiHits.Load())
	}
	if codeloadHits.Load() != 1 {
		t.Fatalf("expected 1 mirror codeload hit, got %d", codeloadHits.Load())
	}

	lock, err := readLock(installedDir(luaDir))
	if err != nil {
		t.Fatal(err)
	}
	pin, ok := lock[id]
	if !ok {
		t.Fatalf("missing lock entry for %s", id)
	}
	if pin.Repository != "https://github.com/example/demo" || pin.Commit != commit {
		t.Fatalf("lock must keep canonical GitHub identity, got %+v", pin)
	}
}

func TestInstallMirrorFallbackAndDigestIntegrityBoundary(t *testing.T) {
	dir := t.TempDir()
	luaDir := filepath.Join(dir, "lua")
	tagCommit := strings.Repeat("b", 40)
	corruptCommit := strings.Repeat("c", 40)

	luaManifest := `manifest_version = 1
id = "example.fallback"
version = "1.0.0"
api_version = 1
kind = "lua"
entry = "main.lua"
capabilities = ["processor"]
`
	luaSourceTar := buildTestTarGz(t, map[string][]byte{
		"repo-root/spec.toml": []byte(luaManifest),
		"repo-root/main.lua":  []byte("return { id='example.fallback', version='1.0.0', api_version=1, capabilities={'processor'}, init=function() end, start=function() end, process=function() end, close=function() end }"),
	}, true)

	goodAsset := buildTestTarGz(t, map[string][]byte{"demo": []byte("expected-bytes")}, false)
	goodAssetSum := sha256.Sum256(goodAsset)
	goManifest := fmt.Sprintf(`manifest_version = 1
id = "example.corrupt"
version = "1.0.0"
api_version = 1
kind = "go"
module = "example.com/corrupt"
package = "."
capabilities = ["processor"]
[[artifacts]]
goos = "%s"
goarch = "%s"
release = "v1.0.0"
asset = "demo.tar.gz"
executable = "demo"
sha256 = "%s"
`, runtime.GOOS, runtime.GOARCH, hex.EncodeToString(goodAssetSum[:]))
	goSourceTar := buildTestTarGz(t, map[string][]byte{
		"repo-root/spec.toml": []byte(goManifest),
	}, true)

	// Direct "GitHub" server intercepted via githubHTTP.Transport.
	var directAPIHits, directCodeloadHits, directAssetHits atomic.Int32
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api.github.com/repos/example/unlisted/commits/v1.0.0":
			directAPIHits.Add(1)
			_, _ = fmt.Fprintf(w, `{"sha":%q}`, tagCommit)
		case "/codeload.github.com/example/unlisted/tar.gz/" + tagCommit:
			directCodeloadHits.Add(1)
			_, _ = w.Write(luaSourceTar)
		case "/github.com/example/corrupt/releases/download/v1.0.0/demo.tar.gz":
			directAssetHits.Add(1)
			_, _ = w.Write(goodAsset)
		default:
			http.NotFound(w, r)
		}
	}))
	defer directSrv.Close()

	prevTransport := githubHTTP.Transport
	directURL, err := url.Parse(directSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	githubHTTP.Transport = routeTransport{target: directURL}
	t.Cleanup(func() { githubHTTP.Transport = prevTransport })

	// Cross-origin redirect trap server (must never be reached from mirror).
	var evilHits atomic.Int32
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		_, _ = w.Write(luaSourceTar)
	}))
	defer evilSrv.Close()

	// Mirror returns 404 for unlisted repo's commit API, cross-origin redirect
	// for unlisted codeload, and corrupted bytes for corrupt repo's Go asset.
	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api.github.com/repos/example/unlisted/commits/v1.0.0":
			http.NotFound(w, r)
		case "/codeload.github.com/example/unlisted/tar.gz/" + tagCommit:
			http.Redirect(w, r, evilSrv.URL+"/hijacked", http.StatusFound)
		case "/codeload.github.com/example/corrupt/tar.gz/" + corruptCommit:
			_, _ = w.Write(goSourceTar)
		case "/github.com/example/corrupt/releases/download/v1.0.0/demo.tar.gz":
			_, _ = w.Write([]byte("tampered-archive-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirrorSrv.Close()

	// 1. Mirror 404 (API) and rejected cross-origin redirect (codeload) fall back cleanly to direct GitHub.
	id, err := Install(context.Background(), luaDir, InstallOptions{
		Repository: "https://github.com/example/unlisted",
		Ref:        "v1.0.0",
		MirrorURL:  mirrorSrv.URL,
	})
	if err != nil {
		t.Fatalf("expected direct GitHub fallback to succeed: %v", err)
	}
	if id != "example.fallback" {
		t.Fatalf("id = %q, want example.fallback", id)
	}
	if evilHits.Load() != 0 {
		t.Fatalf("mirror followed cross-origin redirect (%d hits)", evilHits.Load())
	}
	if directAPIHits.Load() != 1 || directCodeloadHits.Load() != 1 {
		t.Fatalf("expected direct fallback hits (api=%d codeload=%d)", directAPIHits.Load(), directCodeloadHits.Load())
	}

	// 2. Tampered asset bytes from mirror MUST fail SHA-256 verification and MUST NOT fall back to direct GitHub or --build.
	_, err = Install(context.Background(), luaDir, InstallOptions{
		Repository: "https://github.com/example/corrupt",
		Ref:        corruptCommit,
		MirrorURL:  mirrorSrv.URL,
		Build:      true,
	})
	if err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("expected digest mismatch error, got %v", err)
	}
	if directAssetHits.Load() != 0 {
		t.Fatalf("digest mismatch must not trigger direct fallback (got %d hits)", directAssetHits.Load())
	}
}

func TestInstallMirrorInterruptedBodies(t *testing.T) {
	t.Setenv("UNIC_PLUGIN_MIRROR_URL", "")
	// Restore the configured-mirror path, regardless of the invoking shell.
	if err := os.Unsetenv("UNIC_PLUGIN_MIRROR_URL"); err != nil {
		t.Fatal(err)
	}
	const id = "example.resetstage"
	const repo = "https://github.com/example/demo"
	const apiPath = "/api.github.com/repos/example/demo/commits/main"
	commit := strings.Repeat("d", 40)
	sourcePath := "/codeload.github.com/example/demo/tar.gz/" + commit
	manifest := `manifest_version = 1
id = "example.resetstage"
version = "1.0.0"
api_version = 1
kind = "lua"
entry = "main.lua"
capabilities = ["processor"]
`
	goodArchive := buildTestTarGz(t, map[string][]byte{
		"repo/spec.toml": []byte(manifest),
		"repo/main.lua":  []byte("return { id='example.resetstage', version='1.0.0', api_version=1, capabilities={'processor'}, init=function() end, start=function() end, process=function() end, close=function() end }"),
	}, false)

	for _, tc := range []struct {
		name         string
		interruptRef bool
		interruptTar bool
	}{
		{"commit response", true, false},
		{"source archive", false, true},
		{"both", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var directRef, directTar, mirrorRef, mirrorTar atomic.Int32
			direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case apiPath:
					directRef.Add(1)
					_, _ = fmt.Fprintf(w, `{"sha":%q}`, commit)
				case sourcePath:
					directTar.Add(1)
					_, _ = w.Write(goodArchive)
				default:
					http.NotFound(w, r)
				}
			}))
			defer direct.Close()
			u, err := url.Parse(direct.URL)
			if err != nil {
				t.Fatal(err)
			}
			prev := githubHTTP.Transport
			githubHTTP.Transport = routeTransport{target: u}
			t.Cleanup(func() { githubHTTP.Transport = prev })

			mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case apiPath:
					mirrorRef.Add(1)
					data := []byte(fmt.Sprintf(`{"sha":%q}`, commit))
					w.Header().Set("Content-Length", strconv.Itoa(len(data)))
					if tc.interruptRef {
						data = data[:len(data)/2]
					}
					_, _ = w.Write(data)
				case sourcePath:
					mirrorTar.Add(1)
					data := goodArchive
					w.Header().Set("Content-Length", strconv.Itoa(len(data)))
					if tc.interruptTar {
						// The tar entries can be written, but the gzip trailer
						// does not all arrive. Origin must extract from scratch.
						data = data[:len(data)-4]
					}
					_, _ = w.Write(data)
				default:
					http.NotFound(w, r)
				}
			}))
			defer mirror.Close()

			root := filepath.Join(t.TempDir(), "plugins")
			idGot, err := Install(context.Background(), root, InstallOptions{
				Repository: repo, Ref: "main", MirrorURL: mirror.URL,
			})
			if err != nil || idGot != id {
				t.Fatalf("Install = %q, %v; want %q", idGot, err, id)
			}
			if (directRef.Load() == 1) != tc.interruptRef || (directTar.Load() == 1) != tc.interruptTar ||
				mirrorRef.Load() != 1 || mirrorTar.Load() != 1 {
				t.Fatalf("ref mirror/direct=%d/%d; tar mirror/direct=%d/%d", mirrorRef.Load(), directRef.Load(), mirrorTar.Load(), directTar.Load())
			}
			leftovers, err := filepath.Glob(filepath.Join(installedDir(root), ".stage-*"))
			if err != nil || len(leftovers) != 0 {
				t.Fatalf("staging leftovers: %v, %v", leftovers, err)
			}
		})
	}
}

func TestMirrorTimeoutLeavesOriginBudget(t *testing.T) {
	for _, tc := range []struct {
		name           string
		headersWritten bool
		cancelCaller   bool
	}{
		{"before headers", false, false},
		{"after headers", true, false},
		{"caller canceled", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.headersWritten {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"sha":`))
					w.(http.Flusher).Flush()
				}
				if tc.cancelCaller {
					cancel()
				}
				<-r.Context().Done()
			}))
			defer mirror.Close()

			commit := strings.Repeat("e", 40)
			var directHits atomic.Int32
			direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				directHits.Add(1)
				_, _ = fmt.Fprintf(w, `{"sha":%q}`, commit)
			}))
			defer direct.Close()
			u, err := url.Parse(direct.URL)
			if err != nil {
				t.Fatal(err)
			}
			prev := githubHTTP.Transport
			githubHTTP.Transport = routeTransport{target: u}
			t.Cleanup(func() { githubHTTP.Transport = prev })
			repo, err := openGitHub("https://github.com/example/demo")
			if err != nil {
				t.Fatal(err)
			}
			repo.mirror, err = parseMirrorURL(mirror.URL)
			if err != nil {
				t.Fatal(err)
			}
			repo.mirrorDeadline = time.Now().Add(300 * time.Millisecond)
			if tc.cancelCaller {
				repo.mirrorDeadline = time.Now().Add(5 * time.Second)
			}
			got, err := repo.commit(ctx, "main")
			if tc.cancelCaller {
				if !errors.Is(err, context.Canceled) || directHits.Load() != 0 {
					t.Fatalf("canceled lookup = %q, %v, with %d direct requests", got, err, directHits.Load())
				}
				return
			}
			if got != commit || err != nil || directHits.Load() != 1 {
				t.Fatalf("lookup = %q, %v, with %d direct requests", got, err, directHits.Load())
			}
			// The same expired mirror window is also used for later requests.
			if got, err := repo.commit(ctx, "other"); got != commit || err != nil || directHits.Load() != 2 {
				t.Fatalf("later lookup = %q, %v, with %d direct requests", got, err, directHits.Load())
			}
		})
	}
}

func TestMirrorInstallDeadline(t *testing.T) {
	now := time.Now()
	ctx, cancel := context.WithDeadline(context.Background(), now.Add(20*time.Second))
	defer cancel()
	if got := mirrorInstallDeadline(ctx, now).Sub(now); got != 10*time.Second {
		t.Fatalf("tight mirror budget = %v", got)
	}
	if got := mirrorInstallDeadline(context.Background(), now).Sub(now); got != mirrorInstallBudget {
		t.Fatalf("default mirror budget = %v", got)
	}
}
