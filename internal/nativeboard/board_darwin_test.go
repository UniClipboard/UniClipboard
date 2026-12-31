//go:build darwin

package nativeboard

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/localcontent"
)

func newTestBoard(t *testing.T) *Board {
	t.Helper()
	b, err := New()
	if err != nil {
		t.Skipf("macOS pasteboard unavailable: %v", err)
	}
	b.name = "org.uniclipboard.test." + rand.Text()
	t.Cleanup(func() {
		_ = b.use(func(board objc.ID) error {
			send(board, "releaseGlobally")
			return nil
		})
	})
	return b
}

// This fixture uses an isolated native pasteboard. It verifies encoded bytes
// and owner order without opening a GUI application or touching the general board.
func TestReadOrderedImageRepresentations(t *testing.T) {
	b := newTestBoard(t)
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var jpegBytes, pngBytes bytes.Buffer
	if err := jpeg.Encode(&jpegBytes, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBytes, img); err != nil {
		t.Fatal(err)
	}
	data := map[string][]byte{"public.jpeg": jpegBytes.Bytes(), "public.png": pngBytes.Bytes()}
	write := func(order ...string) {
		t.Helper()
		if err := b.use(func(board objc.ID) error {
			item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
			defer send(item, "release")
			for _, typ := range order {
				raw := data[typ]
				nsdata := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(raw)), uint64(len(raw)))
				runtime.KeepAlive(raw)
				if !objc.Send[bool](item, objc.RegisterName("setData:forType:"), nsdata, nsString(typ)) {
					t.Fatalf("setData:forType: failed for %s", typ)
				}
			}
			items := send(objc.ID(objc.GetClass("NSArray")), "arrayWithObject:", item)
			send(board, "clearContents")
			if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
				t.Fatal("writeObjects failed")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		order []string
		mime  string
		want  []byte
	}{
		{[]string{"public.jpeg", "public.png"}, "image/jpeg", jpegBytes.Bytes()},
		{[]string{"public.png", "public.jpeg"}, "image/png", pngBytes.Bytes()},
	} {
		write(tc.order...)
		snapshot, _, err := b.ReadForCapture()
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Parts) != 1 || snapshot.Parts[0].Format != tc.mime {
			t.Fatalf("order %v: parts %+v, want one %s", tc.order, snapshot.Parts, tc.mime)
		}
		part := snapshot.Parts[0]
		got := part.Data
		if part.Path != "" {
			got, err = os.ReadFile(part.Path)
			if err != nil {
				t.Fatal(err)
			}
		}
		snapshot.ReleaseOriginalImages()
		if !bytes.Equal(got, tc.want) {
			t.Fatalf("order %v: encoded bytes changed", tc.order)
		}
	}

	data["public.jpeg"] = []byte("not-a-jpeg")
	write("public.jpeg", "public.png")
	if snapshot, _, err := b.ReadForCapture(); err == nil {
		snapshot.ReleaseOriginalImages()
		t.Fatal("invalid selected JPEG fell through to PNG")
	}
	data["public.heic"] = []byte("invalid-heic")
	write("public.heic", "public.png")
	if snapshot, _, err := b.ReadForCapture(); err == nil {
		snapshot.ReleaseOriginalImages()
		t.Fatal("invalid selected HEIC fell through to PNG")
	}
}

type nativeOriginalImageReceipt struct {
	MIME         string `json:"mime"`
	UTI          string `json:"uti"`
	Rank         int    `json:"selected_rank"`
	SourceSHA256 string `json:"source_sha256"`
	CaptureSHA   string `json:"capture_sha256"`
	ReadbackSHA  string `json:"readback_sha256"`
	CopyIDEqual  bool   `json:"copy_id_equal"`
}

// TestOriginalImageV2NamedPasteboardE2E uses an isolated native pasteboard.
// It compares source, captured, and native write-back bytes without a GUI app.
func TestOriginalImageV2NamedPasteboardE2E(t *testing.T) {
	base := filepath.Join("..", "..", "engine", "testdata", "original-image-v2")
	pngBytes, err := os.ReadFile(filepath.Join(base, "source.png"))
	if err != nil {
		t.Fatal(err)
	}
	formats := []struct{ name, mime, uti, file string }{
		{"GIF", clip.GIF, "com.compuserve.gif", "animation.gif"},
		{"WebP", clip.WebP, "org.webmproject.webp", "animation.webp"},
		{"HEIC", clip.HEIC, "public.heic", "still.heic"},
		{"HEIF", clip.HEIF, "public.heif", "still.heif"},
	}
	var receipts []nativeOriginalImageReceipt
	for _, format := range formats {
		t.Run(format.name, func(t *testing.T) {
			b := newTestBoard(t)
			original, err := os.ReadFile(filepath.Join(base, format.file))
			if err != nil {
				t.Fatal(err)
			}
			originalDigest := sha256.Sum256(original)
			originalSHA := hex.EncodeToString(originalDigest[:])
			if err := b.use(func(board objc.ID) error {
				item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
				defer send(item, "release")
				for _, offer := range []struct {
					typ string
					raw []byte
				}{{format.uti, original}, {"public.png", pngBytes}} {
					data := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(offer.raw)), uint64(len(offer.raw)))
					runtime.KeepAlive(offer.raw)
					if !objc.Send[bool](item, objc.RegisterName("setData:forType:"), data, nsString(offer.typ)) {
						t.Fatalf("setData:forType: failed for %s", offer.typ)
					}
				}
				items := send(objc.ID(objc.GetClass("NSArray")), "arrayWithObject:", item)
				send(board, "clearContents")
				if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
					t.Fatal("writeObjects failed")
				}
				offers, _ := advertisedTypes(board, send(board, "pasteboardItems"))
				choice := imagecapture.Choose(imagecapture.Request{
					Offers: offers, Supported: []string{clip.PNG, clip.JPEG, clip.TIFF, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF}, OwnerOrdered: true,
				})
				if choice.MIME != format.mime || choice.Rank != 0 {
					t.Fatalf("native offer choice = %+v, want %s at rank 0", choice, format.mime)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			captured, _, err := b.ReadForCapture()
			if err != nil {
				t.Fatalf("capture %s: %v", format.mime, err)
			}
			defer captured.ReleaseOriginalImages()
			if len(captured.Parts) != 1 || captured.Parts[0].Format != format.mime || captured.Parts[0].Path == "" {
				gotFormat, staged := "", false
				if len(captured.Parts) > 0 {
					gotFormat, staged = captured.Parts[0].Format, captured.Parts[0].Path != ""
				}
				t.Fatalf("capture %s: part count=%d, first MIME=%s, staged=%t", format.mime, len(captured.Parts), gotFormat, staged)
			}
			part := captured.Parts[0]
			capturedBytes, err := os.ReadFile(part.Path)
			if err != nil {
				t.Fatal(err)
			}
			if part.Size != int64(len(original)) || part.SHA256 != originalSHA || !bytes.Equal(capturedBytes, original) {
				t.Fatalf("capture %s changed source bytes", format.mime)
			}
			captured.WriteMarker = rand.Text()[:clip.WriteMarkerSize]
			copyID, err := b.WriteWithCopyID(captured, captured.CopyID)
			if err != nil {
				t.Fatalf("write %s: %v", format.mime, err)
			}
			var nativeBytes []byte
			if err := b.use(func(board objc.ID) error {
				items := send(board, "pasteboardItems")
				item := send(items, "objectAtIndex:", uint64(0))
				data := send(item, "dataForType:", nsString(format.uti))
				var readErr error
				nativeBytes, readErr = nsBytesWithin(data, uint64(len(original)))
				return readErr
			}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(nativeBytes, original) {
				t.Fatalf("native %s write-back changed bytes", format.mime)
			}
			readback, _, err := b.ReadForCapture()
			if err != nil {
				t.Fatal(err)
			}
			defer readback.ReleaseOriginalImages()
			if readback.WriteMarker != captured.WriteMarker {
				t.Fatal("native image marker missing")
			}
			if readback.CopyID != copyID || len(readback.Parts) != 1 || readback.Parts[0].Format != format.mime || readback.Parts[0].SHA256 != originalSHA {
				t.Fatalf("read-back %s changed MIME, hash, or copy ID", format.mime)
			}
			readbackDigest := sha256.Sum256(nativeBytes)
			receipts = append(receipts, nativeOriginalImageReceipt{
				MIME: format.mime, UTI: format.uti, Rank: 0,
				SourceSHA256: originalSHA, CaptureSHA: part.SHA256,
				ReadbackSHA: hex.EncodeToString(readbackDigest[:]), CopyIDEqual: true,
			})
		})
	}
	t.Run("single-image-file", func(t *testing.T) {
		b := newTestBoard(t)
		path := filepath.Join(t.TempDir(), "clipboard image.png")
		if err := os.WriteFile(path, pngBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		snapshot := clip.Snapshot{
			Files:       []clip.File{{Name: filepath.Base(path), Path: path, Size: int64(len(pngBytes))}},
			WriteMarker: rand.Text()[:clip.WriteMarkerSize],
		}
		id, err := b.WriteWithCopyID(snapshot, "")
		if err != nil {
			t.Fatal(err)
		}
		back, _, err := b.ReadForCapture()
		if err != nil || back.CopyID != id || back.WriteMarker != snapshot.WriteMarker || len(back.Files) != 1 || back.Files[0].Path != path {
			t.Fatalf("marked image file did not round-trip: %v", err)
		}
	})
	if t.Failed() {
		return
	}
	raw, err := json.Marshal(receipts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("macOS original image v2 receipt %s", raw)
	if out := os.Getenv("UNIC_MACOS_ORIGINAL_IMAGE_V2_E2E_RECEIPT"); out != "" {
		if err := os.WriteFile(out, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func fileReferenceURLString(t *testing.T, path string) string {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := send(send(objc.ID(objc.GetClass("NSAutoreleasePool")), "alloc"), "init")
	defer send(pool, "drain")

	u := send(objc.ID(objc.GetClass("NSURL")), "fileURLWithPath:", nsString(path))
	ref := send(u, "fileReferenceURL")
	if ref == 0 {
		t.Fatalf("fileReferenceURL returned nil for %q", path)
	}
	s := goString(send(ref, "absoluteString"))
	if !strings.HasPrefix(s, "file:///.file/id=") {
		t.Fatalf("unexpected file reference URL %q", s)
	}
	return s
}

func TestReadFinderFileReferenceURLs(t *testing.T) {
	b := newTestBoard(t)
	dir := t.TempDir()
	path1 := filepath.Join(dir, "测试 文件 #1 %20?.txt")
	path2 := filepath.Join(dir, "second file.bin")
	if err := os.WriteFile(path1, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path2, []byte("world!"), 0o600); err != nil {
		t.Fatal(err)
	}
	want1, err := filepath.EvalSymlinks(path1)
	if err != nil {
		t.Fatal(err)
	}
	want2, err := filepath.EvalSymlinks(path2)
	if err != nil {
		t.Fatal(err)
	}

	ref1 := fileReferenceURLString(t, path1)
	ref2 := fileReferenceURLString(t, path2)

	// Simulate Finder writing multiple NSPasteboardItems with file:///.file/id=...
	// in public.file-url (as UTF-8 data, matching Finder/AppKit behavior).
	if err := b.use(func(board objc.ID) error {
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		for _, ref := range []string{ref1, ref2} {
			item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
			defer send(item, "release")
			raw := []byte(ref)
			data := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(raw)), uint64(len(raw)))
			runtime.KeepAlive(raw)
			send(item, "setData:forType:", data, nsString("public.file-url"))
			send(items, "addObject:", item)
		}
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			t.Fatal("writeObjects failed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := b.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Files) != 2 {
		t.Fatalf("got %d files (%+v), want 2", len(snap.Files), snap.Files)
	}
	if snap.Files[0].Path != want1 || snap.Files[0].Size != 5 || snap.Files[0].Name != filepath.Base(want1) {
		t.Fatalf("file[0] = %+v, want path=%q size=5", snap.Files[0], want1)
	}
	if snap.Files[1].Path != want2 || snap.Files[1].Size != 6 || snap.Files[1].Name != filepath.Base(want2) {
		t.Fatalf("file[1] = %+v, want path=%q size=6", snap.Files[1], want2)
	}
	in, err := localcontent.Input(snap)
	if err != nil {
		t.Fatalf("localcontent.Input: %v", err)
	}
	if len(in.Files) != 2 {
		t.Fatalf("localcontent.Input files = %d, want 2", len(in.Files))
	}
}

func TestReadFileImageWithFileReferenceURL(t *testing.T) {
	b := newTestBoard(t)
	path := filepath.Join(t.TempDir(), "photo.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := fileReferenceURLString(t, path)

	if err := b.use(func(board objc.ID) error {
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", nsString(ref), nsString("public.file-url"))
		rawPNG := buf.Bytes()
		data := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(rawPNG)), uint64(len(rawPNG)))
		runtime.KeepAlive(rawPNG)
		send(item, "setData:forType:", data, nsString("public.png"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "clearContents")
		send(board, "writeObjects:", items)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := b.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Files) != 1 || filepath.Base(snap.Files[0].Path) != "photo.png" {
		t.Fatalf("got files %+v, want photo.png", snap.Files)
	}
	gotPNG := b.ReadFileImage(snap.CopyID)
	if len(gotPNG) == 0 {
		t.Fatal("ReadFileImage returned empty PNG for file reference URL")
	}
}

func TestReadUnresolvableFileReference(t *testing.T) {
	b := newTestBoard(t)
	if err := b.use(func(board objc.ID) error {
		send(board, "clearContents")
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", nsString("file:///.file/id=0.0"), nsString("public.file-url"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "writeObjects:", items)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := b.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Files) != 0 {
		t.Fatalf("unresolvable file reference leaked files: %+v", snap.Files)
	}

	path := filepath.Join(t.TempDir(), "fallback.txt")
	if err := os.WriteFile(path, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.use(func(board objc.ID) error {
		send(board, "clearContents")
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", nsString("file:///.file/id=0.0"), nsString("public.file-url"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "writeObjects:", items)

		types := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(types, "addObject:", nsString("NSFilenamesPboardType"))
		send(board, "addTypes:owner:", types, objc.ID(0))
		legacy := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(legacy, "addObject:", nsString(path))
		send(board, "setPropertyList:forType:", legacy, nsString("NSFilenamesPboardType"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err = b.Read()
	if err != nil {
		t.Fatalf("Read fallback: %v", err)
	}
	if len(snap.Files) != 1 || snap.Files[0].Path != path {
		t.Fatalf("got files %+v, want fallback path %q", snap.Files, path)
	}
}

func TestReadLongPercentEncodedFileURL(t *testing.T) {
	b := newTestBoard(t)
	// Build a path whose UTF-8 byte length is < 1024 (valid macOS path)
	// while its percent-encoded file:/// URL exceeds 1024 bytes.
	base := t.TempDir()
	seg := strings.Repeat("中", 40) // 120 UTF-8 bytes, 360 percent-encoded bytes
	dir := filepath.Join(base, seg, seg, seg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "测试.txt")
	if err := os.WriteFile(path, []byte("long"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := b.use(func(board objc.ID) error {
		u := send(objc.ID(objc.GetClass("NSURL")), "fileURLWithPath:", nsString(path))
		rawURL := send(u, "absoluteString")
		if n := objc.Send[uint64](rawURL, objc.RegisterName("lengthOfBytesUsingEncoding:"), uint64(4)); n <= 1024 {
			t.Fatalf("expected percent-encoded URL > 1024 bytes, got %d", n)
		}
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", rawURL, nsString("public.file-url"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			t.Fatal("writeObjects failed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := b.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Files) != 1 || snap.Files[0].Path != path || snap.Files[0].Size != 4 {
		t.Fatalf("got files %+v, want path=%q size=4", snap.Files, path)
	}
}

func TestPasteboardSourceFrontmostAndMarker(t *testing.T) {
	b := newTestBoard(t)
	if !appServices() {
		t.Fatal("ApplicationServices failed to load")
	}

	if err := b.use(func(board objc.ID) error {
		ws := send(objc.ID(objc.GetClass("NSWorkspace")), "sharedWorkspace")
		app := frontmostApplication(ws)
		if app == 0 {
			t.Fatal("frontmostApplication returned nil")
		}
		if got := goString(send(app, "bundleIdentifier")); got == "" {
			t.Fatal("frontmostApplication returned empty bundleIdentifier")
		}

		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", nsString("plain"), nsString("public.utf8-plain-text"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			t.Fatal("writeObjects failed")
		}

		_, src := pasteboardSource(board)
		if src == nil || src.Platform != "darwin" || src.Attribution != "foreground" || src.Identifier == "" {
			t.Fatalf("foreground pasteboardSource = %+v, want valid darwin foreground source", src)
		}

		marked := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(marked, "release")
		send(marked, "setString:forType:", nsString("plain"), nsString("public.utf8-plain-text"))
		send(marked, "setString:forType:", nsString("com.example.MarkerApp"), nsString("org.nspasteboard.source"))
		markedItems := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(markedItems, "addObject:", marked)
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), markedItems) {
			t.Fatal("writeObjects with marker failed")
		}

		_, src = pasteboardSource(board)
		if src == nil || src.Platform != "darwin" || src.Attribution != "source_marker" || src.Identifier != "com.example.MarkerApp" {
			t.Fatalf("marker pasteboardSource = %+v, want source_marker com.example.MarkerApp", src)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReadInaccessibleFileURLFallsBackToImageOnly(t *testing.T) {
	b := newTestBoard(t)
	var rawPNG bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&rawPNG, img); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(t.TempDir(), "missing.jpg")

	// Inaccessible file-url + image data -> falls back to PNG image.
	if err := b.use(func(board objc.ID) error {
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", nsString("file://localhost"+missingPath), nsString("public.file-url"))
		raw := rawPNG.Bytes()
		pngData := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(raw)), uint64(len(raw)))
		runtime.KeepAlive(raw)
		send(item, "setData:forType:", pngData, nsString("public.png"))
		send(item, "setString:forType:", nsString("missing.jpg"), nsString("public.utf8-plain-text"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			t.Fatal("writeObjects failed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := b.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Files) != 0 {
		t.Fatalf("got files %+v, want none when file is inaccessible", snap.Files)
	}
	if len(snap.Parts) != 1 || snap.Parts[0].Format != "image/png" {
		t.Fatalf("got parts %+v, want single image/png fallback (and no text)", snap.Parts)
	}

	// Stat-able but unreadable (EPERM / chmod 0000) file-url + image data -> falls back to PNG image.
	unreadablePath := filepath.Join(t.TempDir(), "unreadable.jpg")
	if err := os.WriteFile(unreadablePath, []byte("secret"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := b.use(func(board objc.ID) error {
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		send(item, "setString:forType:", nsString("file://localhost"+unreadablePath), nsString("public.file-url"))
		raw := rawPNG.Bytes()
		pngData := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(raw)), uint64(len(raw)))
		runtime.KeepAlive(raw)
		send(item, "setData:forType:", pngData, nsString("public.png"))
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		send(items, "addObject:", item)
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			t.Fatal("writeObjects failed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	snap, err = b.Read()
	if err != nil {
		t.Fatalf("Read unreadable: %v", err)
	}
	if len(snap.Files) != 0 {
		t.Fatalf("got files %+v, want none when file cannot be opened", snap.Files)
	}
	if len(snap.Parts) != 1 || snap.Parts[0].Format != "image/png" {
		t.Fatalf("got parts %+v, want single image/png fallback for unreadable file", snap.Parts)
	}
}

func TestNativeImageEchoE2E(t *testing.T) {
	board := newTestBoard(t)
	writer, err := New()
	if err != nil {
		t.Fatal(err)
	}
	writer.name = board.name
	runNativeImageEcho(t, board, writer)
}

func TestHandoffDeclaredType(t *testing.T) {
	b := newTestBoard(t)
	for _, tc := range []struct{ remote, concealed bool }{{true, false}, {false, false}, {true, true}} {
		err := b.use(func(board objc.ID) error {
			send(board, "clearContents")
			set := func(typ string) {
				if !objc.Send[bool](board, objc.RegisterName("setString:forType:"), nsString("fixture"), nsString(typ)) {
					t.Fatalf("cannot declare %s", typ)
				}
			}
			set("public.utf8-plain-text")
			if tc.remote {
				set("com.apple.is-remote-clipboard")
			}
			if tc.concealed {
				set("org.nspasteboard.ConcealedType")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		s, marker, err := b.ReadForCapture()
		if err != nil || (marker == "concealed") != tc.concealed || s.Empty() != tc.concealed || s.AppleHandoff != (tc.remote && !tc.concealed) {
			t.Fatalf("capture of %+v: handoff=%t, marker=%q, err=%v", tc, s.AppleHandoff, marker, err)
		}
	}
}
