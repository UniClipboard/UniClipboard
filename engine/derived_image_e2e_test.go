package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// Only the OS clipboard is replaced. Reject direct writes the Windows board cannot handle.
type pngClipboard struct {
	mu     sync.Mutex
	snap   clip.Snapshot
	writes int
}

func (b *pngClipboard) Read() (clip.Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snap, nil
}
func (b *pngClipboard) Write(s clip.Snapshot) error {
	if len(s.Parts) != 1 || s.Parts[0].Format != clip.PNG {
		return &engine.Error{Code: api.CodeUnsupported}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.snap = s
	b.writes++
	return nil
}

func TestDerivedImageClipboardE2E(t *testing.T) {
	ctx := t.Context()
	relay := relayserver.New(relayserver.Config{})
	server := httptest.NewServer(http.HandlerFunc(relay.ServeHTTP))
	t.Cleanup(relay.Close)
	t.Cleanup(server.Close)
	sender := startRelayTestEngine(t, "image sender", server.URL, true, 2<<20, newToggleTransport())
	receiver := startRelayTestEngine(t, "image receiver", server.URL, true, 2<<20, newToggleTransport())
	senderID, receiverID := pairAndConnect(t, sender, receiver)
	caps := api.HostCapabilities{
		Apply: api.AbilityAvailable, Observe: api.AbilityAvailable,
		ReadFormats: []string{clip.PNG}, WriteFormats: []string{clip.PNG},
		DerivePNGFrom: []string{clip.JPEG, clip.TIFF, clip.GIF, clip.WebP, clip.HEIC, clip.HEIF},
	}
	if err := receiver.UpdateHostCapabilities(ctx, caps); err != nil {
		t.Fatal(err)
	}
	b := new(pngClipboard)
	host := clipboardintegration.New(clipboardintegration.Local{Engine: receiver}, b, 10*time.Millisecond, nil)
	host.Initialize(ctx)
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); host.Run(run) }()
	defer func() { cancel(); <-done }()
	fixture := func(name string) []byte {
		body, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", name))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	original := fixture("source.png")
	img, err := png.Decode(bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	var jpg, tif bytes.Buffer
	// A phone-sized image must never pass through the 1024px preview scaler.
	screen := image.NewRGBA(image.Rect(0, 0, 1179, 2556))
	draw.NearestNeighbor.Scale(screen, screen.Bounds(), img, img.Bounds(), draw.Src, nil)
	if err = jpeg.Encode(&jpg, screen, nil); err != nil {
		t.Fatal(err)
	}
	if err = tiff.Encode(&tif, img, nil); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		mime string
		body []byte
	}{
		{clip.JPEG, jpg.Bytes()},
		{clip.TIFF, tif.Bytes()},
		{clip.GIF, fixture("animation.gif")},
		{clip.WebP, fixture("animation.webp")},
		{clip.HEIC, fixture("still.heic")},
		{clip.HEIF, fixture("still.heif")},
		{clip.PNG, original},
	} {
		if !t.Run(tc.mime, func(t *testing.T) {
			lease, err := sender.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{MIME: tc.mime, Size: int64(len(tc.body)), Reader: bytes.NewReader(tc.body)}}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sender.ReleaseContent(ctx, lease.LeaseID) }()
			commit, err := sender.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID("derived-" + filepath.Base(tc.mime)), LeaseID: lease.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(receiverID)}})
			if err != nil {
				t.Fatal(err)
			}
			checkOriginalV2Operation(t, sender, commit.OperationID, api.RouteP2P, api.ReceiptStageRemoteReceived)
			id := findOriginalV2Received(t, receiver, api.DeviceID(senderID), "")
			waitUntil(t, 12*time.Second, "automatic clipboard write and verified receipt dismissal", func() bool {
				rs, e := receiver.ListReceived(ctx)
				b.mu.Lock()
				defer b.mu.Unlock()
				return e == nil && len(rs) == 0 && b.writes == 2*i+1
			})
			first, _ := b.Read()
			data := first.Parts[0].Data
			decoded, err := png.Decode(bytes.NewReader(data))
			want := img.Bounds()
			if tc.mime == clip.JPEG {
				want = screen.Bounds()
			}
			if err != nil || decoded.Bounds() != want {
				t.Fatal("invalid or resized clipboard PNG", err)
			}
			if tc.mime == clip.JPEG || tc.mime == clip.TIFF {
				reference, _, err := image.Decode(bytes.NewReader(tc.body))
				if err != nil {
					t.Fatal(err)
				}
				for y := 0; y < want.Dy(); y += 17 {
					for x := 0; x < want.Dx(); x += 17 {
						if color.NRGBAModel.Convert(decoded.At(x, y)) != color.NRGBAModel.Convert(reference.At(x, y)) {
							t.Fatalf("pixel mismatch at %d,%d", x, y)
						}
					}
				}
			}
			if tc.mime == clip.PNG && !bytes.Equal(data, original) {
				t.Fatal("native PNG changed")
			}
			if _, err := host.RestoreHistory(ctx, id, "restore-"+filepath.Base(tc.mime)); err != nil {
				t.Fatal(err)
			}
			back, _ := b.Read()
			b.mu.Lock()
			count := b.writes
			b.mu.Unlock()
			if count != 2*i+2 || !bytes.Equal(data, back.Parts[0].Data) {
				t.Fatal("restore changed pixels")
			}
			sum := sha256.Sum256(tc.body)
			checkOriginalV2History(t, receiver, id, tc.mime, hex.EncodeToString(sum[:]), len(tc.body))
			ops, err := receiver.ListOperations(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, op := range ops {
				if op.Kind == api.OperationSend {
					t.Fatal("clipboard echo")
				}
			}
			t.Logf("source=%s sha256=%x clipboard=png pixels=%v bytes=%d", tc.mime, sum, decoded.Bounds().Size(), len(data))
		}) {
			return
		}
	}

	t.Run("invalid raster preserves clipboard", func(t *testing.T) {
		// A valid TIFF header can pass container admission without a decodable page.
		body := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 0, 0}
		lease, err := receiver.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{MIME: clip.TIFF, Size: int64(len(body)), Reader: bytes.NewReader(body)}}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = receiver.ReleaseContent(ctx, lease.LeaseID) }()
		commit, err := receiver.CommitContent(ctx, api.CommitRequest{RequestID: "invalid-raster", LeaseID: lease.LeaseID, LocalOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		before, _ := b.Read()
		if err := host.UseHistory(ctx, commit.HistoryID); err == nil {
			t.Fatal("undecodable TIFF was applied")
		}
		after, _ := b.Read()
		if before.Hash() != after.Hash() {
			t.Fatal("failed conversion changed clipboard")
		}
		sum := sha256.Sum256(body)
		checkOriginalV2History(t, receiver, commit.HistoryID, clip.TIFF, hex.EncodeToString(sum[:]), len(body))
	})
}
