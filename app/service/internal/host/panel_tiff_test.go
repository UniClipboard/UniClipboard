package host

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func TestPanelTIFFSnapshot(t *testing.T) {
	ctx := t.Context()
	n, _, _, closeNode := openPanelTestNode(t, servicelifecycle.ModeStandalone, nil, false)
	defer closeNode()
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, image.NewGray(image.Rect(0, 0, 17, 4)), nil); err != nil {
		t.Fatal(err)
	}
	h, err := n.e.ImportContent(ctx, engine.ContentInput{Representations: []engine.RepresentationInput{{MIME: clip.TIFF, Reader: bytes.NewReader(buf.Bytes()), Size: int64(buf.Len())}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.e.ReleaseContent(ctx, h.LeaseID) }()
	snap, files, err := n.snapshotOfTicket(ctx, engine.ApplyTicket{ContentID: h.Content.ID, LeaseID: h.LeaseID, TIFFToPNG: true})
	if err != nil || files || len(snap.Parts) != 1 || snap.Parts[0].Format != clip.PNG {
		t.Fatalf("expected a PNG panel snapshot, err=%v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(snap.Parts[0].Data))
	if err != nil || cfg.Width != 17 || cfg.Height != 4 {
		t.Fatal("unexpected PNG dimensions")
	}
}
