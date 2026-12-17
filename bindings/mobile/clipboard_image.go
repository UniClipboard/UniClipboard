package mobile

import (
	"context"
	"encoding/json"
	"errors"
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
	var t struct {
		Derive    bool          `json:"derive_png"`
		ContentID api.ContentID `json:"content_id"`
		LeaseID   string        `json:"lease_id"`
	}
	if json.Unmarshal([]byte(ticketJSON), &t) != nil || !t.Derive || t.LeaseID == "" {
		return wrapErr(errors.New("invalid clipboard image ticket"))
	}
	ctx := context.Background()
	h, err := m.e.RetainContent(ctx, t.ContentID)
	if err != nil {
		return wrapErr(err)
	}
	defer func() { _ = m.e.ReleaseContent(ctx, h.LeaseID) }()
	parts := h.Content.Parts
	if len(parts) != 1 || parts[0].Kind != api.PartRepresentation || !clip.IsOriginalImage(parts[0].MIME) || parts[0].Size <= 0 || parts[0].Size > clip.MaxOriginalImageBytes {
		return wrapErr(errors.New("expected one bounded original image"))
	}
	dir, err := os.MkdirTemp(filepath.Dir(destPath), ".unic-derive-*")
	if err != nil {
		return wrapErr(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	source := filepath.Join(dir, "original")
	if _, err = m.ExportPartToFile(t.LeaseID, string(parts[0].ID), source); err != nil {
		return err
	}
	path := filepath.Join(dir, "clipboard.png")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return wrapErr(err)
	}
	encodeErr := imagecodec.WritePNG(ctx, source, parts[0].MIME, out)
	closeErr := out.Close()
	if encodeErr != nil {
		return wrapErr(encodeErr)
	}
	if closeErr != nil {
		return wrapErr(closeErr)
	}
	return wrapErr(os.Rename(path, destPath))
}

func clipboardCapabilities(caps api.HostCapabilities) api.HostCapabilities {
	if caps.Apply == api.AbilityAvailable && slices.Contains(caps.WriteFormats, clip.PNG) {
		caps.DerivePNGFrom = imagecodec.PNGSources()
	}
	return caps
}
