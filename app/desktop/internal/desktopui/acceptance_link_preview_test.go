package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func scenarioHistoryLinkPreview(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	private, err := os.MkdirTemp("", "unic-link-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(private); err != nil {
			t.Error(err)
		}
	})
	checks := []string{}
	t.Cleanup(func() {
		receipt, err := json.MarshalIndent(map[string]any{
			"passed": !t.Failed(), "native_ui": false, "checks": checks,
		}, "", "  ")
		if err == nil {
			err = os.WriteFile(os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"), receipt, 0600)
		}
		if err != nil {
			t.Error(err)
		}
	})

	home := filepath.Join(private, "home")
	seedLinkPreviewFixture(t, ctx, home)
	const settings = `[telemetry]
enabled=false
[sync]
enabled=false
[plugins]
order=["e2e.preview"]
[plugins.instances."builtin.preview"]
enabled=false
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	unicd := filepath.Join(private, "unicd")
	if runtime.GOOS == "windows" {
		unicd += ".exe"
	}
	buildLinkPreviewProgram(t, ctx, unicd, "./app/service/cmd/unicd")
	proc := exec.CommandContext(ctx, unicd)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "UNIC_") {
			proc.Env = append(proc.Env, value)
		}
	}
	proc.Env = append(proc.Env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
	proc.Stdout, proc.Stderr = os.Stdout, os.Stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proc.Process.Kill(); _ = proc.Wait() })

	const title = "Clipboard engineering notes"
	const summary = "The page summary is visible in the link card."
	var cover bytes.Buffer
	coverImage := image.NewRGBA(image.Rect(0, 0, 640, 320))
	draw.Draw(coverImage, coverImage.Bounds(), image.NewUniform(color.RGBA{R: 30, G: 54, B: 92, A: 255}), image.Point{}, draw.Src)
	draw.Draw(coverImage, image.Rect(68, 76, 360, 244), image.NewUniform(color.RGBA{R: 48, G: 172, B: 163, A: 255}), image.Point{}, draw.Src)
	draw.Draw(coverImage, image.Rect(387, 76, 572, 244), image.NewUniform(color.RGBA{R: 114, G: 159, B: 231, A: 255}), image.Point{}, draw.Src)
	if err := png.Encode(&cover, coverImage); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/guide":
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<html><head><meta property="og:title" content="%s"><meta property="og:description" content="%s"><meta property="og:image" content="/cover.png"></head></html>`, title, summary)
		case "/cover.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(cover.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(page.Close)
	t.Cleanup(page.CloseClientConnections)

	wait := func(label string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if ready() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	wait("start production service", func() bool { _, err := client.Status(ctx); return err == nil })
	submit := func(key, text string) string {
		t.Helper()
		result, err := client.Submit(ctx, api.SubmitInput{RequestID: key, Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: clip.Text, Data: []byte(text)}},
		}})
		if err != nil || result.HistoryID == "" {
			t.Fatalf("submit %s: %v", key, err)
		}
		return string(result.HistoryID)
	}
	rawURL := page.URL + "/guide"
	id := submit("link-preview-url", rawURL)
	contentPath := "/v1/history/" + id + "/content"
	var contentReads atomic.Int32
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == contentPath {
				contentReads.Add(1)
			}
			return next.RoundTrip(r)
		})
	})
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	view := ui.NewTester(desktop.View, 1100, 720)
	proof.Capture(t, view)
	advance := func() *browse.Entry {
		view.Advance(20 * time.Millisecond)
		return d.live.Browse.Current()
	}
	wait("load selected URL", func() bool {
		v := advance()
		return v != nil && v.ID == id && v.Text == rawURL && !d.live.Browse.DetailBusy
	})
	fallback := d.live.Browse.Current().Kind == desktopkit.KindText && d.live.Browse.Current().LinkPreview == nil && view.HasText(rawURL)
	before := contentReads.Load()
	close(release)

	wait("persist annotation and cover", func() bool {
		annotations, err := client.HistoryAnnotations(ctx, id)
		return err == nil && len(annotations) == 1 && len(annotations[0].Assets) == 1
	})
	checks = append(checks, "production service stored the Smart Preview annotation and cover")
	wait("render generated title, summary and cover in the selected link card", func() bool {
		v := advance()
		return v != nil && v.ID == id && v.Kind == desktopkit.KindText &&
			v.LinkPreview != nil && v.LinkPreview.Thumbnail != nil && view.HasText(summary)
	})
	if !fallback || !view.HasText(title) || contentReads.Load() != before {
		t.Fatalf("fallback=%t, title=%t, original content reads before=%d after=%d",
			fallback, view.HasText(title), before, contentReads.Load())
	}
	checks = append(checks, "selected text item gained a link card without rereading original content")
	t.Run("list-with-preview", func(t *testing.T) { proof.Capture(t, view) })
	d.live.Browse.Layout, d.detailOpen, d.inspector = "grid", false, false
	wait("grid link card", func() bool {
		v := advance()
		return v != nil && v.ID == id && view.HasText(title) && view.HasText(summary)
	})
	t.Run("grid-with-preview", func(t *testing.T) { proof.Capture(t, view) })
	d.detailOpen, d.inspector = true, true
	wait("grid detail drawer", func() bool {
		advance()
		return view.HasText(rawURL)
	})
	checks = append(checks, "grid card and detail drawer show the enriched link")

	d.live.Browse.Layout = "list"
	mixed := "Read the guide at " + rawURL
	mixedID := submit("link-preview-mixed", mixed)
	wait("mixed entry reaches the history", func() bool { advance(); return d.live.Browse.Items[mixedID].ID == mixedID })
	d.selectEntry(mixedID)
	wait("mixed entry retains text preview", func() bool {
		v := advance()
		return v != nil && v.ID == mixedID && v.Text == mixed && v.Kind == desktopkit.KindText &&
			v.LinkPreview == nil && view.HasText(mixed)
	})
	checks = append(checks, "ordinary text containing a URL stays text")
}

func buildLinkPreviewProgram(t *testing.T, ctx context.Context, target, pkg string) {
	t.Helper()
	build := exec.CommandContext(ctx, "go", "build", "-o", target, pkg)
	build.Dir = "../../../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, output)
	}
}

func seedLinkPreviewFixture(t *testing.T, ctx context.Context, home string) {
	t.Helper()
	const id = "e2e.preview"
	commit := strings.Repeat("d", 40)
	installed := filepath.Join(home, "plugins", "installed")
	dir := filepath.Join(installed, id, commit)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "bin", "plugin")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	buildLinkPreviewProgram(t, ctx, binary, "./app/desktop/internal/desktopui/testdata/linkpreview")
	f, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	const spec = `manifest_version=1
id="e2e.preview"
version="1.0.0"
api_version=1
kind="go"
module="example.com/preview"
package="."
capabilities=["enricher"]
[enricher]
accepts=["text"]
required_tags=["builtin:link"]
triggers=["on_commit","on_demand","manual"]
annotations=["link_preview.v1"]
timeout_ms=15000
`
	if err := os.WriteFile(filepath.Join(dir, "spec.toml"), []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := json.Marshal(map[string]any{id: map[string]any{
		"repository": "https://github.com/example/preview", "commit": commit, "version": "1.0.0",
		"api_version": 1, "source": "acceptance-fixture", "manifest_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(spec))),
		"sha256": fmt.Sprintf("%x", hash.Sum(nil)), "goos": runtime.GOOS, "goarch": runtime.GOARCH,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installed, "installed.lock"), lock, 0600); err != nil {
		t.Fatal(err)
	}
}
