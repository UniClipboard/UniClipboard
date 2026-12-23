//go:build darwin || windows || linux

package nativeboard

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
)

// Forward every observation to the real Engine. Only expose the disposition
// to the test, never the native marker, clipboard body or copy identity.
type observedEngine struct {
	clipboardintegration.Local
	changes chan api.ObservationResult
}

func (e observedEngine) ObserveClipboard(ctx context.Context, o api.Observation) (api.ObservationResult, error) {
	r, err := e.Local.ObserveClipboard(ctx, o)
	if o.Mode == api.ObserveChange {
		select {
		case e.changes <- r:
		case <-ctx.Done():
		}
	}
	return r, err
}

func runNativeImageEcho(t *testing.T, board, writer *Board) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	caps := clipboardintegration.DesktopWriteCapabilities()
	caps.ReadFormats = caps.WriteFormats
	caps.ReadFiles = true
	caps.Observe = api.AbilityAvailable
	e, err := engine.New(ctx, engine.Options{DataDir: t.TempDir(), Settings: engine.DefaultSettings(), Audit: &api.AuditOptions{Enabled: true}, HostCapabilities: caps})
	must(err)
	defer func() { _ = e.Close(context.Background()) }()
	must(e.Start(ctx))
	proxy := observedEngine{clipboardintegration.Local{Engine: e}, make(chan api.ObservationResult, 4)}
	host := clipboardintegration.New(proxy, board, 40*time.Millisecond, nil)
	host.Initialize(ctx)
	done := make(chan struct{})
	go func() { defer close(done); host.Run(ctx) }()
	defer func() { cancel(); <-done }()
	img := image.NewGray(image.Rect(0, 0, 48, 64))
	encode := func(level png.CompressionLevel) []byte {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: level}
		must(enc.Encode(&buf, img))
		return buf.Bytes()
	}
	body := encode(png.DefaultCompression)
	compressed := encode(png.NoCompression)
	if bytes.Equal(body, compressed) {
		t.Fatal("fixture encoding unchanged")
	}
	h, err := e.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{MIME: clip.PNG, Size: int64(len(body)), Reader: bytes.NewReader(body)}}})
	must(err)
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	seed, err := e.CommitContent(ctx, api.CommitRequest{RequestID: "seed", LeaseID: h.LeaseID, LocalOnly: true})
	must(err)
	must(host.UseHistory(ctx, seed.HistoryID))
	first, err := board.Read()
	must(err)
	defer first.ReleaseOriginalImages()
	if first.WriteMarker == "" {
		t.Fatal("apply missing native write marker")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	path := filepath.Join(dir, "independent image.png")
	must(os.WriteFile(path, body, 0o600))
	part := clip.Part{Format: clip.PNG, Data: body}
	file := clip.Snapshot{Files: []clip.File{{Name: filepath.Base(path), Path: path, Size: int64(len(body))}}}
	marked := func(s clip.Snapshot) clip.Snapshot { s.WriteMarker = first.WriteMarker; return s }
	n := 0
	publish := func(label string, s clip.Snapshot, block bool) {
		t.Helper()
		prior := board.ClipboardGeneration()
		must(writer.Write(s))
		select {
		case r := <-proxy.changes:
			t.Logf("%s: %s", label, r.Disposition)
			if block {
				n++
				if r.Disposition != api.DispEcho || r.HistoryID != "" || r.OperationID != "" {
					t.Fatalf("%s was not blocked", label)
				}
				history, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
				must(err)
				if len(history.Items) != 1 || history.Items[0].ID != seed.HistoryID {
					t.Fatal("original history changed")
				}
			} else if r.HistoryID == "" || r.Disposition == api.DispEcho {
				t.Fatal("independent copy was lost")
			}
			must(e.FlushAudit(ctx))
			traces, err := e.ListAuditTraces(ctx, api.AuditListQuery{Impact: "blocked", ReasonCode: "clipboard_echo"})
			must(err)
			if len(traces.Traces) != n {
				t.Fatalf("%s incorrect audit count %d", label, len(traces.Traces))
			}
		case <-time.After(8 * time.Second):
			t.Fatalf("%s no observed change", label)
		}
		// A second Win32 read can contend with the observer for the clipboard.
		// Verify the published generation only after the observer has released it.
		back, err := board.Read()
		must(err)
		defer back.ReleaseOriginalImages()
		if prior != "" && back.CopyID == prior || back.WriteMarker != s.WriteMarker || len(back.Files) != len(s.Files) || len(back.Parts) != len(s.Parts) {
			t.Fatalf("%s native read-back mismatch", label)
		}
	}
	plain := clip.Snapshot{Parts: []clip.Part{part}}
	publish("04-image", marked(plain), true)
	publish("04-file", marked(file), true)
	publish("04-mixed", marked(clip.Snapshot{Parts: []clip.Part{part, {Format: clip.Text, Data: []byte(path)}}}), true)
	publish("06-reencoded", marked(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: compressed}}}), false)
	publish("11-caption", marked(clip.Snapshot{Parts: []clip.Part{part, {Format: clip.Text, Data: []byte("caption")}}}), false)
	publish("08-file-1", file, false)
	publish("08-file-2", file, false)
	publish("08-image-1", plain, false)
	publish("08-image-2", plain, false)
}
