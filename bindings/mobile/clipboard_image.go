package mobile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecodec"
)

// DeriveClipboardPNG renders only the representation authorized for local
// application. The host retains its apply lease through clipboard verification.
func (m *Engine) DeriveClipboardPNG(ticketJSON, destPath string) error {
	_, err := m.deriveClipboardPNG(ticketJSON, destPath, false)
	return err
}

// PrepareFileImage renders one file and returns its PNG baseline lease and
// native fingerprint. The host releases the lease after checking the write.
func (m *Engine) PrepareFileImage(ticketJSON, destPath string) (string, error) {
	return m.deriveClipboardPNG(ticketJSON, destPath, true)
}

func (m *Engine) deriveClipboardPNG(ticketJSON, destPath string, fileImage bool) (string, error) {
	var t struct {
		Derive    bool          `json:"derive_png"`
		ContentID api.ContentID `json:"content_id"`
		LeaseID   string        `json:"lease_id"`
	}
	if json.Unmarshal([]byte(ticketJSON), &t) != nil || !t.Derive || t.LeaseID == "" {
		return "", wrapErr(errors.New("invalid clipboard image ticket"))
	}
	ctx := context.Background()
	h, err := m.e.RetainContent(ctx, t.ContentID)
	if err != nil {
		return "", wrapErr(err)
	}
	defer func() { _ = m.e.ReleaseContent(ctx, h.LeaseID) }()
	parts := h.Content.Parts
	if len(parts) != 1 || parts[0].Size <= 0 || parts[0].Size > clip.MaxOriginalImageBytes {
		return "", wrapErr(errors.New("expected one bounded original image"))
	}
	part := parts[0]
	if fileImage && part.Kind != api.PartFile || !fileImage && (part.Kind != api.PartRepresentation || !clip.IsOriginalImage(part.MIME)) {
		return "", wrapErr(errors.New("unexpected clipboard image source"))
	}
	dir, err := os.MkdirTemp(filepath.Dir(destPath), ".unic-derive-*")
	if err != nil {
		return "", wrapErr(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	source := filepath.Join(dir, "original")
	written, err := m.ExportPartToFile(t.LeaseID, string(part.ID), source)
	if err != nil {
		return "", err
	}
	if written != part.Size {
		return "", wrapErr(errors.New("incomplete clipboard image"))
	}
	path := filepath.Join(dir, "clipboard.png")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", wrapErr(err)
	}
	var encodeErr error
	digest := sha256.New()
	if fileImage {
		encodeErr = imagecodec.WriteFilePNG(ctx, source, written, io.MultiWriter(out, digest))
	} else {
		encodeErr = imagecodec.WritePNG(ctx, source, part.MIME, out)
	}
	closeErr := out.Close()
	if encodeErr != nil {
		return "", wrapErr(encodeErr)
	}
	if closeErr != nil {
		return "", wrapErr(closeErr)
	}
	if !fileImage {
		return "", wrapErr(os.Rename(path, destPath))
	}
	baseline, err := m.stageClipboardPNG(path)
	if err != nil {
		return "", err
	}
	if err = os.Rename(path, destPath); err != nil {
		_ = m.ReleaseContent(string(baseline.LeaseID))
		return "", wrapErr(err)
	}
	return marshalJSON(map[string]string{"lease_id": string(baseline.LeaseID), "fingerprint": "img:" + hex.EncodeToString(digest.Sum(nil))})
}

func clipboardCapabilities(caps api.HostCapabilities) api.HostCapabilities {
	if caps.Apply == api.AbilityAvailable && slices.Contains(caps.WriteFormats, clip.PNG) {
		caps.DerivePNGFrom = imagecodec.PNGSources()
	}
	return caps
}

func (m *Engine) stageClipboardPNG(path string) (api.ContentHandle, error) {
	f, err := os.Open(path)
	if err != nil {
		return api.ContentHandle{}, wrapErr(errors.New("cannot open clipboard PNG"))
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return api.ContentHandle{}, wrapErr(err)
	}
	h, err := m.e.ImportContent(context.Background(), api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: clip.PNG, Size: info.Size(), Reader: clip.PNGReadback{File: f}}},
	})
	if err != nil {
		return api.ContentHandle{}, wrapErr(err)
	}
	m.trackExternal(h)
	return h, nil
}
