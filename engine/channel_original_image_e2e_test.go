package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/gif"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/vpx/webp"
	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

const originalChannelID = "example.original"

func channelProcessSpec() plugin.Spec {
	s := chanHelperSpec(envID())
	if envID() == originalChannelID && os.Getenv("IMAGE_CAPS") != "" {
		s.Capabilities = append(s.Capabilities, strings.Fields(os.Getenv("IMAGE_CAPS"))...)
	}
	return s
}

// A text submission triggers an independent inbound delivery. The child records
// the actual image submitted by the host separately from the inbound fixture.
func (c *chanHelper) exchangeOriginal(target string, v plugin.SyncView, h plugin.SyncHost, b []byte) {
	dir := os.Getenv("IMAGE_DIR")
	mime := os.Getenv("IMAGE_MIME")
	if v.Parts[0].MIME != MimeText {
		if v.Parts[0].MIME != mime || len(v.Parts) != 1 || os.WriteFile(filepath.Join(dir, "out"), b, 0o600) != nil {
			h.Report(target, plugin.SyncFailed, io.ErrUnexpectedEOF)
			return
		}
	} else {
		authorizer, ok := c.rcv.(plugin.ChannelAuthorizer)
		if !ok {
			h.Report(target, plugin.SyncFailed, io.ErrUnexpectedEOF)
			return
		}
		allowed, err := authorizer.AuthorizeChannel(context.Background(), target, mime)
		if err != nil {
			h.Report(target, plugin.SyncFailed, err)
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "pull"), []byte(strconv.FormatBool(allowed)), 0o600); err != nil {
			h.Report(target, plugin.SyncFailed, err)
			return
		}
		data, err := os.ReadFile(filepath.Join(dir, "in"))
		if err != nil {
			h.Report(target, plugin.SyncFailed, err)
			return
		}
		send := func(id string) error {
			return c.rcv.Receive(context.Background(), id, plugin.Received{Transfer: "in-" + v.ID, View: v.ID, Parts: []plugin.ReceivedPart{{MIME: mime, Data: data}}})
		}
		if send("unknown-channel") == nil {
			h.Report(target, plugin.SyncFailed, io.ErrUnexpectedEOF)
			return
		}
		result := "accepted"
		if send(target) != nil {
			result = "declined"
		}
		if err := os.WriteFile(filepath.Join(dir, "result"), []byte(result), 0o600); err != nil {
			h.Report(target, plugin.SyncFailed, err)
			return
		}
	}
	h.Report(target, plugin.SyncSent, nil)
}

func TestExternalOriginalImageProcessE2E(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 641, 359))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 17)
	}
	var jpg, tif bytes.Buffer
	if err := jpeg.Encode(&jpg, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := tiff.Encode(&tif, img, nil); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{"image/jpeg": jpg.Bytes(), "image/tiff": tif.Bytes()}
	for mime, file := range map[string]string{"image/webp": "animation.webp", "image/gif": "animation.gif", "image/heif": "still.heif", "image/heic": "still.heic"} {
		data, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", file))
		if err != nil {
			t.Fatal(err)
		}
		cases[mime] = data
	}
	for mime, data := range cases {
		t.Run(mime, func(t *testing.T) {
			runChannelImage(t, mime, data, "original_send:"+mime+" original_receive:"+mime, true, true)
		})
	}
	t.Run("limit", func(t *testing.T) {
		data := make([]byte, 16<<20)
		copy(data, jpg.Bytes())
		runChannelImage(t, "image/jpeg", data, "original_send:image/jpeg original_receive:image/jpeg", true, true)
	})
	for _, tc := range []struct {
		name, caps    string
		send, receive bool
	}{
		{"legacy", "", false, false}, {"wrong-format", "original_send:image/gif original_receive:image/gif", false, false},
		{"send-only", "original_send:image/jpeg", true, false}, {"receive-only", "original_receive:image/jpeg", false, true},
		{"guard", "original_send:image/jpeg", false, false},
		{"invalid-inbound", "original_receive:image/jpeg", false, false},
		{"oversized-inbound", "original_receive:image/jpeg", false, false},
		{"images-off", "original_send:image/jpeg original_receive:image/jpeg", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) { runChannelImage(t, "image/jpeg", jpg.Bytes(), tc.caps, tc.send, tc.receive) })
	}
}

func runChannelImage(t *testing.T, mime string, data []byte, caps string, send, receive bool) {
	dir := t.TempDir()
	input := filepath.Join(dir, "in")
	inbound := data
	switch filepath.Base(t.Name()) {
	case "invalid-inbound":
		inbound = []byte("invalid")
	case "oversized-inbound":
		inbound = make([]byte, 16<<20+1)
		copy(inbound, data)
	}
	if err := os.WriteFile(input, inbound, 0o600); err != nil {
		t.Fatal(err)
	}
	n := newContentNode(t, func(o *Options) {
		i := chanInstanceID(originalChannelID)
		if filepath.Base(t.Name()) == "limit" {
			// The race-instrumented child reads all 16 MiB before acknowledging Submit.
			i.Process.Options.ProcessTimeout = 5 * time.Second
		}
		i.Process.Spec.Capabilities = append(i.Process.Spec.Capabilities, strings.Fields(caps)...)
		i.Process.Env = append(i.Process.Env, "IMAGE_DIR="+dir, "IMAGE_MIME="+mime, "IMAGE_CAPS="+caps)
		o.Plugins = []api.PluginInstance{i}
		if filepath.Base(t.Name()) == "guard" {
			guard := newPipelineProcessor("deny", nil, func(_ context.Context, c plugin.ProcessContext) error {
				if c.Item().Type == "image" {
					return c.SetSync(false)
				}
				return nil
			})
			guard.spec.ProcessorStage = plugin.ProcessorStageGuard
			withTestProcessors(guard)(o)
		}
	})
	start(t, n)
	addCh(t, n, originalChannelID)
	if strings.HasSuffix(t.Name(), "/images-off") {
		updateSettings(t, n.e, func(s *Settings) {
			p := DefaultBackendPolicy()
			p.Images = false
			s.BackendPolicies[originalChannelID] = p
		})
	}
	check := func(path string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("original bytes differ: %v", err)
		}
		size := func(name string) image.Point {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			decode := map[string]func(io.Reader) (image.Config, error){"image/jpeg": jpeg.DecodeConfig, "image/tiff": tiff.DecodeConfig, "image/gif": gif.DecodeConfig, "image/webp": webp.DecodeConfig, "image/heif": heic.DecodeConfig, "image/heic": heic.DecodeConfig}
			img, err := decode[mime](f)
			if err != nil {
				t.Fatal(err)
			}
			return image.Pt(img.Width, img.Height)
		}
		dimensions := size(path)
		if dimensions != size(input) {
			t.Fatal("dimensions differ")
		}
		t.Logf("%s %s %v bytes=%d sha256=%x", filepath.Base(path), mime, dimensions, len(got), sha256.Sum256(got))
	}
	wait := func(r SubmissionResult) {
		t.Helper()
		eventually(t, "completed channel submission", func() bool {
			op, err := n.e.GetOperation(bg, r.OperationID)
			return err == nil && op.Phase == api.PhaseCompleted
		})
	}
	h, err := n.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{{MIME: mime, Size: int64(len(data)), Reader: bytes.NewReader(data)}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.e.ReleaseContent(bg, h.LeaseID) }()
	started := time.Now()
	r, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "original", LeaseID: h.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	if (r.SyncDisposition == api.SyncQueued) != send {
		if r.SyncError != nil {
			t.Logf("sync error code: %s", r.SyncError.Code)
		}
		t.Fatalf("unexpected disposition %s after %v", r.SyncDisposition, time.Since(started))
	}
	if send {
		wait(r)
		check(filepath.Join(dir, "out"))
	}
	wait(commitText(t, n.e, "trigger", "push"))
	if !send {
		if _, err := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
			t.Fatal("unexpected image submission")
		}
	}
	pull, err := os.ReadFile(filepath.Join(dir, "pull"))
	wantPull := send || filepath.Base(t.Name()) == "guard"
	if err != nil || string(pull) != strconv.FormatBool(wantPull) {
		t.Fatalf("publication allowed=%s want=%t err=%v", pull, wantPull, err)
	}
	result, err := os.ReadFile(filepath.Join(dir, "result"))
	if err != nil || (string(result) == "accepted") != receive {
		t.Fatalf("unexpected receive %s %v", result, err)
	}
	if !receive {
		if len(received(n.e)) != 0 {
			t.Fatal("unexpected receipt")
		}
		return
	}
	receipt := waitReceived(t, n.e, 1)[0]
	lease, err := n.e.RetainContent(bg, receipt.Content.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.e.ReleaseContent(bg, lease.LeaseID) }()
	if len(lease.Content.Parts) != 1 || lease.Content.Parts[0].MIME != mime {
		t.Fatal("unexpected representation")
	}
	body, err := n.e.ReadContent(bg, lease.LeaseID, lease.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "received")
	if err := os.WriteFile(path, got, 0o600); err != nil {
		t.Fatal(err)
	}
	check(path)
}
