package engine_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/testboard"
)

func TestTIFFClipboardPNGApplyAndRestore(t *testing.T) {
	ctx := t.Context()
	sender := startRelayTestEngine(t, "Sender", "", false, 10<<20, newToggleTransport())
	receiver := startRelayTestEngineWithPlugin(t, "Receiver", "", false, 10<<20, tailcat.NewOn(newToggleTransport()), engine.Options{
		HostCapabilities: engine.HostCapabilities{
			ReadFormats: []string{clip.PNG}, WriteFormats: []string{clip.PNG},
			TIFFToPNG: true,
			Observe:   engine.AbilityAvailable, Apply: engine.AbilityAvailable,
		},
	})
	board := clipboardintegration.NewTrackedBoard(testboard.Dir(t.TempDir()))
	adapter := clipboardintegration.New(clipboardintegration.Local{Engine: receiver}, board, 25*time.Millisecond, nil)
	adapter.Initialize(ctx)
	if !adapter.Ready() {
		t.Fatal("clipboard baseline unavailable")
	}
	done := make(chan struct{})
	go func() { defer close(done); adapter.Run(ctx) }()
	t.Cleanup(func() { <-done })
	_, peer := pairAndConnect(t, sender, receiver)
	pixels := image.NewNRGBA(image.Rect(0, 0, 7, 5))
	pixels.SetNRGBA(2, 3, color.NRGBA{R: 125, G: 91, B: 201, A: 123})
	var original bytes.Buffer
	if err := tiff.Encode(&original, pixels, nil); err != nil {
		t.Fatal(err)
	}
	lease, err := sender.ImportContent(ctx, engine.ContentInput{Representations: []engine.RepresentationInput{{
		MIME: clip.TIFF, Size: int64(original.Len()), Reader: bytes.NewReader(original.Bytes()),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sender.ReleaseContent(ctx, lease.LeaseID) }()
	if _, err = sender.CommitContent(ctx, engine.CommitRequest{RequestID: "tiff-paste", LeaseID: lease.LeaseID, DeviceIDs: []engine.DeviceID{engine.DeviceID(peer)}}); err != nil {
		t.Fatal(err)
	}
	var id engine.HistoryID
	waitUntil(t, 5*time.Second, "TIFF received", func() bool {
		page, err := receiver.ListHistory(ctx, engine.ListHistoryRequest{Limit: 2})
		if err != nil || len(page.Items) != 1 {
			return false
		}
		id = page.Items[0].ID
		return true
	})
	checkPNG := func() bool {
		s, err := adapter.Read(ctx)
		if err != nil || len(s.Parts) != 1 || s.Parts[0].Format != clip.PNG {
			return false
		}
		im, err := png.Decode(bytes.NewReader(s.Parts[0].Data))
		return err == nil && im.Bounds() == pixels.Bounds() && color.NRGBAModel.Convert(im.At(2, 3)) == pixels.NRGBAAt(2, 3)
	}
	waitUntil(t, 5*time.Second, "automatic PNG clipboard write", checkPNG)
	if err := board.Write(clip.Snapshot{}); err != nil {
		t.Fatal(err)
	}
	result, err := adapter.RestoreHistory(ctx, id, "restore-tiff")
	if err != nil || !result.LocalApplied {
		t.Fatalf("history restore applied=%v, err=%v", result.LocalApplied, err)
	}
	if page, err := receiver.ListHistory(ctx, engine.ListHistoryRequest{Limit: 2}); err != nil || len(page.Items) != 1 || page.Items[0].ID != id {
		t.Fatal("derived PNG echoed into history")
	}
	if !checkPNG() {
		t.Fatal("restored PNG differs")
	}
	saved, err := receiver.RetainHistoryContent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receiver.ReleaseContent(ctx, saved.LeaseID) }()
	if len(saved.Content.Parts) != 1 || saved.Content.Parts[0].MIME != clip.TIFF {
		t.Fatal("lost original TIFF")
	}
	r, err := receiver.ReadContent(ctx, saved.LeaseID, saved.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(data, original.Bytes()) {
		t.Fatal("TIFF bytes changed")
	}
}
