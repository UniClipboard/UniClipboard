package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	encodingbinary "encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/testboard"
)

// Count overlapping image-body consumption in the real service transport.
type imagePreviewBody struct {
	io.ReadCloser
	active, peak  *atomic.Int64
	start, finish sync.Once
}

func (b *imagePreviewBody) done() { b.finish.Do(func() { b.active.Add(-1) }) }
func (b *imagePreviewBody) Read(p []byte) (int, error) {
	b.start.Do(func() {
		n := b.active.Add(1)
		for old := b.peak.Load(); n > old; old = b.peak.Load() {
			if b.peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	})
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.done()
	}
	return n, err
}
func (b *imagePreviewBody) Close() error {
	b.start.Do(func() { b.active.Add(1) })
	b.done()
	return b.ReadCloser.Close()
}

func scenarioImagePreviews(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	tmp, daemon := "/tmp", "unicd"
	if runtime.GOOS == "windows" {
		tmp, daemon = os.TempDir(), "unicd.exe"
	}
	private, err := os.MkdirTemp(tmp, "unic-wake-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.RemoveAll(private); err != nil {
			t.Error(err)
		}
	}()
	exe := filepath.Join(private, daemon)
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "./app/service/cmd/unicd")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)
	receipt := map[string]any{"passed": false, "unicd_sha256": hex.EncodeToString(sum[:]), "native_ui": false, "renderer": true}
	checks := []string{}
	defer func() {
		receipt["passed"] = !t.Failed()
		receipt["checks"] = checks
		data, err := json.MarshalIndent(receipt, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"), data, 0600); err != nil {
			t.Error(err)
		}
	}()
	home := filepath.Join(private, "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	proc := exec.CommandContext(ctx, exe)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "UNIC_") {
			proc.Env = append(proc.Env, value)
		}
	}
	proc.Env = append(proc.Env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Process.Kill(); _ = proc.Wait() }()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	wait := func(label string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if ready() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	wait("service", func() bool { _, err := client.Status(ctx); return err == nil })

	picture := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	originals := map[string][]byte{}
	for n := 0; n < 8; n++ {
		picture.SetRGBA(0, 0, color.RGBA{R: uint8(n + 1), A: 255})
		var b bytes.Buffer
		if err := png.Encode(&b, picture); err != nil {
			t.Fatal(err)
		}
		data := append([]byte(nil), b.Bytes()...)
		out, err := client.Submit(ctx, api.SubmitInput{RequestID: fmt.Sprintf("image-memory-%d", n), Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}}})
		if err != nil {
			t.Fatal(err)
		}
		originals[string(out.HistoryID)] = data
	}
	var active, peak atomic.Int64
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			response, err := next.RoundTrip(r)
			if err == nil && strings.HasPrefix(response.Header.Get("Content-Type"), "image/") {
				response.Body = &imagePreviewBody{ReadCloser: response.Body, active: &active, peak: &peak}
			}
			return response, err
		})
	})
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	view := ui.NewTester(desktop.View, 1100, 720)
	wait("image metadata", func() bool {
		view.Advance(20 * time.Millisecond)
		return !desktop.d.live.Browse.Loading && len(desktop.d.live.Browse.Rows) == 8
	})
	d := desktop.d
	l := d.live
	l.Browse.Prefetch(d.live.Browse.Rows, 0, 7)
	wait("image prefetch", func() bool {
		view.Advance(20 * time.Millisecond)
		return l.Browse.Details.CacheSize() == 8 && l.Browse.Details.Pending() == 0
	})
	var pixels int64
	for _, v := range d.live.Browse.Rows {
		w, h := ui.ImageSize(v.Image)
		if v.ID != d.live.Browse.Selected && (w > 256 || h > 256) {
			t.Fatalf("neighbor retains full raster %.0fx%.0f", w, h)
		}
		if v.ID != d.live.Browse.Selected {
			pixels += int64(w * h * 4)
		}
	}
	receipt["thumbnail_rgba_bytes"] = pixels
	if pixels > 32<<20 {
		t.Fatal("thumbnail budget exceeded")
	}
	checks = append(checks, "eight real PNG entries prefetch bounded thumbnails")
	old := d.live.Browse.Selected
	selected := d.live.Browse.Rows[7].ID
	d.history.Select(selected)
	l.Browse.LoadDetail()
	d.publishView()
	view.Frame()
	wait("original selection", func() bool {
		view.Advance(20 * time.Millisecond)
		v := d.live.Browse.Current()
		if v == nil {
			return false
		}
		w, h := ui.ImageSize(v.Image)
		return w == 1024 && h == 1024 && l.Browse.Details.Pending() == 0
	})
	wait("former original downgraded", func() bool {
		view.Advance(20 * time.Millisecond)
		pic := fixturePicture(l, old)
		if pic == nil {
			return false
		}
		w, h := ui.ImageSize(pic.Bitmap)
		return w > 0 && w <= 256 && h <= 256 && l.Browse.Details.Pending() == 0
	})
	stream, err := client.HistoryContent(ctx, selected, 0)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := io.ReadAll(stream)
	_ = stream.Close()
	if err != nil || !bytes.Equal(stored, originals[selected]) {
		t.Fatal("stored original changed", err)
	}
	checks = append(checks, "selection upgrades to original dimensions; previous selection returns to thumbnail; original bytes unchanged")
	quick := fixtureLiveQuick(ctx, client, "system")
	defer quick.binding.Events.Close()
	panel := ui.NewTester(quick.Draw, 380, 366)
	wait("quick panel images", func() bool {
		panel.Advance(20 * time.Millisecond)
		return !quick.binding.Browse.Loading && len(quick.binding.Browse.Rows) == 8
	})
	for i, row := range quick.binding.Browse.Rows {
		if row.ID == selected {
			quick.openPreview(i)
			break
		}
	}
	panel.Frame()
	wait("quick original", func() bool {
		panel.Advance(20 * time.Millisecond)
		v := quick.binding.Browse.Current()
		if v == nil {
			return false
		}
		w, h := ui.ImageSize(v.Image)
		return v.ID == selected && w == 1024 && h == 1024
	})
	checks = append(checks, "quick-panel selected image retains original resolution")
	// A portrait EXIF JPEG file must keep its orientation through thumbnail and full reads.
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 600, 300)), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte{'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	var segment bytes.Buffer
	segment.Write([]byte{0xff, 0xe1})
	_ = encodingbinary.Write(&segment, encodingbinary.BigEndian, uint16(len(exif)+2))
	segment.Write(exif)
	oriented := append(append(append([]byte{}, jpegData.Bytes()[:2]...), segment.Bytes()...), jpegData.Bytes()[2:]...)
	path := filepath.Join(private, "oriented.jpg")
	if err := os.WriteFile(path, oriented, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := client.Submit(ctx, api.SubmitInput{RequestID: "image-memory-exif", Snapshot: clip.Snapshot{Files: []clip.File{{Name: "oriented.jpg", Path: path, Size: int64(len(oriented))}}}})
	if err != nil {
		t.Fatal(err)
	}
	id := string(out.HistoryID)
	wait("EXIF file metadata", func() bool {
		view.Advance(20 * time.Millisecond)
		_, ok := l.Browse.Items[id]
		return ok && !l.Browse.Loading
	})
	l.Browse.Prefetch(d.live.Browse.Rows, 0, 8)
	wait("EXIF thumbnail", func() bool {
		view.Advance(20 * time.Millisecond)
		_, ok := l.Browse.Details.Cached(id)
		return ok && fixturePicture(l, id) != nil && fixturePicture(l, id).Bitmap != nil && l.Browse.Details.Pending() == 0
	})
	w, h := ui.ImageSize(fixturePicture(l, id).Bitmap)
	if w >= h || h > 256 {
		t.Fatalf("thumbnail lost EXIF orientation: %.0fx%.0f", w, h)
	}
	d.history.Select(id)
	l.Browse.LoadDetail()
	d.publishView()
	view.Frame()
	wait("EXIF original", func() bool {
		view.Advance(20 * time.Millisecond)
		v := d.live.Browse.Current()
		if v == nil {
			return false
		}
		w, h := ui.ImageSize(v.Image)
		return w == 300 && h == 600 && l.Browse.Details.Pending() == 0
	})
	checks = append(checks, "JPEG EXIF orientation and original dimensions preserved")
	preview := d.live.Browse.Current().Picture
	if preview == nil {
		t.Fatal("selected image has no decoded preview")
	}
	view.Advance(20 * time.Millisecond)
	view.Frame()
	if d.live.Browse.Current().Picture != preview || preview.Released {
		t.Fatal("software repaint did not preserve the selected preview and its CPU pixels")
	}
	checks = append(checks, "software repaint preserves the selected preview and its CPU pixels")
	receipt["cached_details"] = l.Browse.Details.CacheSize()
	receipt["peak_image_body_readers"] = peak.Load()
	if peak.Load() != 1 {
		t.Fatalf("image reads overlap: peak=%d", peak.Load())
	}
	checks = append(checks, "image bodies consumed serially across both live windows")
	quick.binding.Events.Close()
	desktop.Close()
	wait("original preview readers closed", func() bool { return active.Load() == 0 })
	items := make([]api.HistoryItem, 0, 8)
	for _, it := range l.Browse.Items {
		if it.Kind == "image" {
			items = append(items, it)
		}
	}
	// A selected original still needs its exact encoded reconstruction bytes.
	// Failures: geometric input-buffer copies, trusting an unbounded size hint,
	// truncation/extra bytes, changed originals, or measuring concurrent views.
	entropy := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	seed := uint32(0x58231)
	for i := 0; i < len(entropy.Pix); i += 4 {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		entropy.Pix[i], entropy.Pix[i+1], entropy.Pix[i+2], entropy.Pix[i+3] = byte(seed), byte(seed>>8), byte(seed>>16), 255
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, entropy); err != nil {
		t.Fatal(err)
	}
	created, err := client.Submit(ctx, api.SubmitInput{RequestID: "original-input-allocation", Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: encoded.Bytes()}}}})
	if err != nil {
		t.Fatal(err)
	}
	item, err := client.GetHistory(ctx, string(created.HistoryID))
	if err != nil {
		t.Fatal(err)
	}
	var originalReadSize, originalReadCalls atomic.Int64
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			response, err := next.RoundTrip(r)
			if err == nil && strings.HasPrefix(response.Header.Get("Content-Type"), "image/") {
				response.Body = &previewResponse{ReadCloser: response.Body, ctx: ctx, closed: func() {}, maxRead: &originalReadSize, readCalls: &originalReadCalls}
			}
			return response, err
		})
	})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	original := loadSearchEntry(ctx, client, item, 0)
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	budget := uint64(2*len(entropy.Pix) + 2*encoded.Len() + (1 << 20))
	receipt["original_input_allocation"] = map[string]any{"encoded_bytes": encoded.Len(), "raster_bytes": len(entropy.Pix), "allocated_bytes": allocated, "budget_bytes": budget, "forced_gc": false, "largest_read_bytes": originalReadSize.Load(), "read_calls": originalReadCalls.Load()}
	if original.Picture == nil || original.Picture.Width != 1024 || original.Picture.Height != 1024 {
		t.Fatal("selected high-entropy original failed")
	}
	if allocated > budget {
		t.Fatalf("selected original allocates excess input copies: %d > %d", allocated, budget)
	}
	if originalReadSize.Load() > 64<<10 {
		t.Fatalf("selected original issues oversized reads: %d > 65536", originalReadSize.Load())
	}
	checks = append(checks, "real-service high-entropy selected original stays within the input-copy allocation budget without forced GC")
	for _, hint := range []int64{-1, 0, 1, int64(encoded.Len() + 4096), (32 << 20) + 1, 1 << 62} {
		altered := api.NewClient(filepath.Join(home, "unic.sock"))
		altered.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
			return browsingTransport(func(r *http.Request) (*http.Response, error) {
				response, err := next.RoundTrip(r)
				if err == nil && strings.HasPrefix(response.Header.Get("Content-Type"), "image/") {
					response.ContentLength = hint
				}
				return response, err
			})
		})
		v := loadSearchEntry(ctx, altered, item, 0)
		if v.Picture == nil || v.Picture.Width != 1024 || v.Picture.Height != 1024 {
			t.Fatalf("inaccurate original length hint %d changed preview", hint)
		}
	}
	checks = append(checks, "real-service originals accept unknown, low, high and over-limit length hints as hints without changing decoding or resource bounds")

	imageResourceAcceptance(t, ctx, filepath.Join(home, "unic.sock"), items, receipt, func(start bool) {
		t.Helper()
		if !start {
			_ = proc.Process.Kill()
			_ = proc.Wait()
			return
		}
		replacement := exec.CommandContext(ctx, exe)
		replacement.Env = proc.Env
		proc = replacement
		if err := proc.Start(); err != nil {
			t.Fatal(err)
		}
		wait("restarted image service", func() bool { _, err := client.Status(ctx); return err == nil })
	})
	imageFormatPreviewAcceptance(ctx, t, client, root, private, wait)
	if !t.Failed() {
		checks = append(checks, "GUI and Quick Panel preview all seven image representations and single-image files, including BMP; animated previews show the first frame; export preserves original bytes")
		checks = append(checks, "Windows history controls in the software renderer copy PNG pixels or the original file through the real service and a directory clipboard. Enter retains file semantics. A competing copy wins during image preparation.")
	}
}

func imageFormatPreviewAcceptance(ctx context.Context, t *testing.T, client *api.Client, root, output string, wait func(string, func() bool)) {
	t.Helper()
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	view := ui.NewTester(desktop.View, 1100, 720)
	quick := fixtureLiveQuick(ctx, client, "system")
	defer quick.binding.Events.Close()
	panel := ui.NewTester(quick.Draw, 380, 366)

	var pngID string
	var original []byte
	for _, fixture := range imageFormatPreviewFixtures(t, root) {
		path := filepath.Join(output, fixture.name)
		if err := os.WriteFile(path, fixture.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if !fixture.fileOnly {
			snapshot := clip.Snapshot{Parts: []clip.Part{{Format: fixture.mime, Data: fixture.data}}}
			checkImageFormatPreview(ctx, t, client, desktop, quick, view, panel, wait, path, fixture, snapshot)
		}
		snapshot := clip.Snapshot{Files: []clip.File{{Name: fixture.name, Path: path, Size: int64(len(fixture.data))}}}
		id := checkImageFormatPreview(ctx, t, client, desktop, quick, view, panel, wait, path, fixture, snapshot)
		if fixture.mime == clip.PNG {
			pngID, original = id, fixture.data
		}
	}
	// Copying changes recent-use order. Finish both preview consumers before
	// exercising the write side, then select the same file by its stable ID.
	d := desktop.d
	d.history.FileImageCopy = true
	desktop.SetPreferredLanguages([]string{"zh-CN"})
	d.history.Select(pngID)
	d.live.Browse.LoadDetail()
	d.publishView()
	wait("single image file action", func() bool {
		view.Advance(20 * time.Millisecond)
		return view.HasText(d.tr("复制图片")) && d.live.Browse.Selected == pngID
	})
	checkFileImageCopy(ctx, t, client, d, view, original, wait)
}

type imageFormatFixture struct {
	name, mime string
	data       []byte
	firstRed   bool
	fileOnly   bool
	size       image.Point
}

func imageFormatPreviewFixtures(t *testing.T, root string) []imageFormatFixture {
	t.Helper()
	dir := filepath.Join(root, "engine", "testdata", "original-image-v2")
	var fixtures []imageFormatFixture
	for _, fixture := range []struct {
		name, mime string
		firstRed   bool
	}{
		{"source.png", clip.PNG, false},
		{"animation.gif", clip.GIF, true},
		{"animation.webp", clip.WebP, true},
		{"still.heic", clip.HEIC, false},
		{"still.heif", clip.HEIF, false},
	} {
		data, err := os.ReadFile(filepath.Join(dir, fixture.name))
		if err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, imageFormatFixture{name: fixture.name, mime: fixture.mime, data: data, firstRed: fixture.firstRed})
	}
	source, err := png.Decode(bytes.NewReader(fixtures[0].data))
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name, mime string
		encode     func(io.Writer, image.Image) error
	}{
		{"still.jpg", clip.JPEG, func(w io.Writer, img image.Image) error { return jpeg.Encode(w, img, nil) }},
		{"still.tiff", clip.TIFF, func(w io.Writer, img image.Image) error { return tiff.Encode(w, img, nil) }},
		{"still.bmp", "image/bmp", bmp.Encode},
	} {
		var encoded bytes.Buffer
		if err := fixture.encode(&encoded, source); err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, imageFormatFixture{name: fixture.name, mime: fixture.mime, data: encoded.Bytes(), fileOnly: fixture.mime == "image/bmp"})
	}
	// The same synthetic gradient, encoded as a still lossy WebP.
	still, err := base64.StdEncoding.DecodeString("UklGRp4AAABXRUJQVlA4IJIAAAAwBgCdASpAAEAAPm00l0ikIqIhIgmYgA2JZAE6ArzN5/IPxu4acwC//QDp+1KOZWVPach092wtfongAP7xWZpw6//0J3nye3//EY/EY+4pvnvKojdAwTZYvEo/+gJaGj8ZSA79NGRrSRc/PGbnlE04a9o8+uYPyDCV3HzloG7n+Ow52b6e/ubSnudgAKe9fAAAAA==")
	if err != nil {
		t.Fatal(err)
	}
	large, err := base64.StdEncoding.DecodeString("UklGRigAAABXRUJQVlA4TBwAAAAvr8QPAAdQjMIXqv8BAkmb9c+//RH9T+7//Rcw")
	if err != nil {
		t.Fatal(err)
	}
	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	first := image.NewPaletted(image.Rect(22, 22, 42, 42), palette)
	second := image.NewPaletted(image.Rect(0, 0, 64, 64), palette)
	for i := range second.Pix {
		second.Pix[i] = 1
	}
	var offset bytes.Buffer
	if err := gif.EncodeAll(&offset, &gif.GIF{
		Image: []*image.Paletted{first, second}, Delay: []int{20, 20},
		Config: image.Config{Width: 64, Height: 64, ColorModel: palette},
	}); err != nil {
		t.Fatal(err)
	}
	return append(fixtures,
		imageFormatFixture{name: "still.webp", mime: clip.WebP, data: still},
		imageFormatFixture{name: "large.webp", mime: clip.WebP, data: large, fileOnly: true, size: image.Pt(1200, 64)},
		imageFormatFixture{name: "offset.gif", mime: clip.GIF, data: offset.Bytes(), firstRed: true},
	)
}

func checkImageFormatPreview(ctx context.Context, t *testing.T, client *api.Client, desktop *Desktop, quick panelFixture, view, panel *ui.Tester, wait func(string, func() bool), path string, fixture imageFormatFixture, snap clip.Snapshot) string {
	t.Helper()
	kind := "image"
	if len(snap.Files) != 0 {
		kind = "files"
	}
	name := kind + "-" + fixture.name
	out, err := client.Submit(ctx, api.SubmitInput{
		RequestID: "preview-" + name,
		LocalOnly: true,
		Snapshot:  snap,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := string(out.HistoryID)
	wait(name+" GUI metadata", func() bool {
		view.Advance(20 * time.Millisecond)
		item, ok := desktop.d.live.Browse.Items[id]
		return ok && item.Kind == kind
	})
	desktop.d.history.Select(id)
	desktop.d.live.Browse.LoadDetail()
	desktop.d.publishView()
	// Use the same selection and wake as keyboard navigation. Assigning
	// previewID directly leaves a quiescent panel on its previous row.
	wait(name+" Quick Panel metadata", func() bool {
		panel.Advance(20 * time.Millisecond)
		for i, row := range quick.binding.Browse.Rows {
			if row.ID == id {
				quick.SelectRow(i)
				return true
			}
		}
		return false
	})
	for _, surface := range []struct {
		name   string
		state  *opening.Binding
		tester *ui.Tester
	}{
		{"GUI", desktop.d.live.Binding, view},
		{"Quick Panel", quick.binding, panel},
	} {
		wait(name+" "+surface.name+" preview", func() bool {
			surface.tester.Advance(20 * time.Millisecond)
			v := surface.state.Browse.Current()
			_, loaded := surface.state.Browse.Details.Cached(id)
			return v != nil && v.ID == id && loaded && surface.state.Browse.Details.(*historyapp.Details).Reads[id] == nil && (v.Picture == nil || v.Picture.Edge == 0)
		})
		v := surface.state.Browse.Current()
		if v.Picture == nil {
			t.Errorf("%s %s has no bitmap: %s%s", name, surface.name, v.ContentError, v.PreviewError)
			continue
		}
		size := fixture.size
		if size == (image.Point{}) {
			size = image.Pt(64, 64)
		}
		if w, h := ui.ImageSize(v.Image); w != float32(size.X) || h != float32(size.Y) || v.Picture.Reduced {
			t.Errorf("%s %s returned %gx%g (reduced=%t), want %v", name, surface.name, w, h, v.Picture.Reduced, size)
		}
		if fixture.firstRed {
			bitmap := ui.NewTester(func() { ui.Image(func() ui.ImageSource { return v.Image }).Style(s.Width(s.Fill), s.Height(s.Fill)) }, 64, 64)
			pixel := bitmap.Image().RGBAAt(32, 32)
			if pixel.R < 240 || pixel.B > 15 {
				t.Errorf("%s %s did not display the red first frame: %v", name, surface.name, pixel)
			}
		}
	}
	exportPath := filepath.Join(filepath.Dir(path), "export-"+name)
	if err := historyapp.WriteExportedHistoryPart(ctx, client, id, 0, exportPath); err != nil {
		t.Fatal(err)
	}
	exported, err := os.ReadFile(exportPath)
	if err != nil || !bytes.Equal(exported, fixture.data) {
		t.Fatalf("%s original export changed: %v", name, err)
	}
	return id
}

func checkFileImageCopy(ctx context.Context, t *testing.T, client *api.Client, d *viewState, view *ui.Tester, original []byte, wait func(string, func() bool)) {
	t.Helper()
	board := testboard.Dir(t.TempDir())
	adapter := api.NewClient(client.Path)
	var compete atomic.Bool
	// Change the board after BeginApplyHistory and before decoding completes.
	// Only the adapter's leased content read can trigger the competing copy.
	adapter.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/adapter/content" && compete.Swap(false) {
				if err := board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("newer")}}}); err != nil {
					return nil, err
				}
			}
			return next.RoundTrip(r)
		})
	})
	ready, done := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(ctx)
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		_ = clipboardintegration.RunRemoteReady(ctx, adapter, board, ready, nil, nil, false)
	}()
	select {
	case <-ready:
	case <-done:
		t.Fatal("directory clipboard adapter exited")
	case <-time.After(10 * time.Second):
		t.Fatal("directory clipboard adapter did not become ready")
	}
	click := func(label string) {
		t.Helper()
		view.Advance(350 * time.Millisecond)
		if err := view.Click(d.tr(label)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(image bool) {
		t.Helper()
		wait("verified copy", func() bool {
			view.Advance(20 * time.Millisecond)
			if d.live.Message != "" {
				t.Fatalf("copy failed: %s", d.live.Message)
			}
			if _, open := view.AccessByRole(ui.RoleDialog, ""); d.live.Busy || open {
				return false
			}
			s, err := board.Read()
			if err != nil {
				t.Fatal(err)
			}
			if image {
				return len(s.Files) == 0 && len(s.Parts) == 1 && s.Parts[0].Format == clip.PNG &&
					bytes.Equal(s.Parts[0].Data, original) && view.HasText(d.tr("已复制图片"))
			}
			if len(s.Files) != 1 || len(s.Parts) != 0 {
				return false
			}
			data, err := os.ReadFile(s.Files[0].Path)
			return err == nil && bytes.Equal(data, original)
		})
	}
	preview := func() {
		click("快速查看")
		view.Advance(400 * time.Millisecond)
		if _, ok := view.AccessByRole(ui.RoleDialog, ""); !ok {
			t.Fatal("Quick Look dialog did not open")
		}
	}
	view.Advance(400 * time.Millisecond)
	captureLiveFrame(t, view, "file-image-detail")
	before, ok := view.Find(d.tr("复制图片"))
	if !ok {
		t.Fatal("missing Copy image")
	}
	click("复制图片")
	check(true)
	view.Advance(200 * time.Millisecond)
	captureLiveFrame(t, view, "file-image-copied")
	if after, ok := view.Find(d.tr("复制图片")); !ok || before != after {
		t.Fatalf("copy feedback moved the primary button: %v -> %v", before, after)
	}
	click("更多动作")
	click("复制文件")
	check(false)
	view.Advance(200 * time.Millisecond)
	captureLiveFrame(t, view, "file-copied")
	preview()
	captureLiveFrame(t, view, "file-image-quick-look")
	click("复制图片")
	check(true)
	preview()
	view.Key(0, ui.KeyEnter)
	check(false)
	click("复制图片")
	check(true)
	preview()
	click("复制文件")
	check(false)
	view.Advance(2 * time.Second)
	view.Resize(600, 480)
	for _, lang := range []string{"de", "ru"} {
		d.editSettings(settings.Editor{}.Language(lang))
		wait("language "+lang, func() bool {
			view.Advance(20 * time.Millisecond)
			return !d.live.Busy && d.live.Browse.CurrentLanguage() == lang
		})
		d.history.OpenDetails()
		d.publishView()
		view.Advance(500 * time.Millisecond)
		captureLiveFrame(t, view, "file-image-detail-"+lang)
		for _, label := range []string{"复制图片", "更多动作"} {
			role := ui.RoleButton
			if label == "更多动作" {
				role = ui.RoleMenuButton
			}
			button, ok := view.AccessByRole(role, d.tr(label))
			if !ok || button.Offscreen || button.Bounds.X < 0 || button.Bounds.X+button.Bounds.W > 600 {
				t.Fatalf("unreachable %s in %s at minimum size", label, lang)
			}
		}
	}
	compete.Store(true)
	if err := client.CopyHistoryImage(ctx, d.live.Browse.Selected); err == nil || compete.Load() {
		t.Fatal("copy must encounter and reject the intervening clipboard change")
	}
	current, err := board.Read()
	if err != nil || len(current.Parts) != 1 || current.Parts[0].Format != clip.Text || string(current.Parts[0].Data) != "newer" {
		t.Fatal("copy replaced the newer clipboard")
	}
}
