package host

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/sourceapp"
)

func syntheticSubmitPNG(t *testing.T, w, h int, v uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	c := color.RGBA{R: v, G: v, B: v, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestSubmitDigestZeroCopyAndSensitivity(t *testing.T) {
	img := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 512<<10) // 4 MiB
	base := api.SubmitInput{
		RequestID: "req-img-1",
		Snapshot: clip.Snapshot{
			SourceApplication: &sourceapp.Application{
				Platform:    "darwin",
				Identifier:  "com.apple.Preview",
				Name:        "Preview",
				Attribution: "foreground",
				IconPNG:     []byte("icon"),
			},
			CopyID: "copy-1",
			Parts:  []clip.Part{{Format: clip.PNG, Data: img}},
		},
		DeviceIDs: []string{"dev-a", "dev-b"},
	}

	h1 := submitDigest(base)

	// Async flag must not affect the digest so sync/async retries match.
	asyncCopy := base
	asyncCopy.Async = true
	if got := submitDigest(asyncCopy); got != h1 {
		t.Fatal("Async flag changed submitDigest")
	}

	// Flipping a single byte inside the raw image must change the digest.
	imgDiff := append([]byte(nil), img...)
	imgDiff[len(imgDiff)/2] ^= 0xff
	diffImg := base
	diffImg.Snapshot.Parts = []clip.Part{{Format: clip.PNG, Data: imgDiff}}
	if got := submitDigest(diffImg); got == h1 {
		t.Fatal("single image byte change did not change submitDigest")
	}

	// Changing target devices must change the digest.
	diffTargets := base
	diffTargets.DeviceIDs = []string{"dev-a"}
	if got := submitDigest(diffTargets); got == h1 {
		t.Fatal("DeviceIDs change did not change submitDigest")
	}

	// Changing HistoryID must change the digest.
	diffHist := base
	diffHist.HistoryID = "hist-1"
	if got := submitDigest(diffHist); got == h1 {
		t.Fatal("HistoryID change did not change submitDigest")
	}

	// Changing SourceApplication must change the digest.
	diffApp := base
	appCopy := *base.Snapshot.SourceApplication
	appCopy.Identifier = "com.other.App"
	diffApp.Snapshot.SourceApplication = &appCopy
	if got := submitDigest(diffApp); got == h1 {
		t.Fatal("SourceApplication change did not change submitDigest")
	}

	// Verify submitDigest does not allocate a JSON/base64 copy of the 4 MiB image.
	var res testing.BenchmarkResult
	res = testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = submitDigest(base)
		}
	})
	if res.AllocedBytesPerOp() > 4096 {
		t.Fatalf("submitDigest allocated %d B/op for a 4 MiB image; expected <= 4096 B/op", res.AllocedBytesPerOp())
	}
}

func TestSubmitIdempotentRetryAndConflict(t *testing.T) {
	ctx := context.Background()
	h := newHost(t, false)
	n := h.n

	imgA := syntheticSubmitPNG(t, 32, 32, 0x11)
	imgB := syntheticSubmitPNG(t, 32, 32, 0x22)

	req := api.SubmitInput{
		RequestID: "req-idem-img",
		Snapshot:  clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: imgA}}},
	}
	out1, err := n.Submit(ctx, req)
	if err != nil {
		t.Fatalf("first Submit failed: %v", err)
	}

	// Retry with same RequestID and same image (even with Async=true) returns original result.
	reqRetry := req
	reqRetry.Async = true
	out2, err := n.Submit(ctx, reqRetry)
	if err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
	if out2.HistoryID != out1.HistoryID || out2.RequestID != out1.RequestID {
		t.Fatalf("retry returned different result: got %+v, want %+v", out2, out1)
	}

	// Same RequestID with different image bytes must conflict.
	reqDiffImg := req
	reqDiffImg.Snapshot = clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: imgB}}}
	if _, err := n.Submit(ctx, reqDiffImg); api.ReasonOf(err) != string(engine.CodeConflict) {
		t.Fatalf("expected conflict for different image content, got %v", err)
	}

	// Same RequestID with different target DeviceIDs must conflict.
	reqDiffTarget := req
	reqDiffTarget.DeviceIDs = []string{"0123456789abcdef0123456789abcdef"}
	if _, err := n.Submit(ctx, reqDiffTarget); api.ReasonOf(err) != string(engine.CodeConflict) {
		t.Fatalf("expected conflict for different targets, got %v", err)
	}
}
