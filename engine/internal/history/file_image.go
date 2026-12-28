package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
)

// GuardFileImage binds the private, not-yet-issued image ticket to the recorded
// snapshot. Host references already verify FileMeta in content.OpenPart.
func (h *Records) GuardFileImage(ctx context.Context, item store.HistoryItem, c *content.Object) *fault.Error {
	if len(c.Parts) != 1 || c.Parts[0].Desc.Kind != api.PartFile || c.Parts[0].Source != nil {
		return nil
	}
	key, err := h.db.HistoryContentKey(ctx, item.Seq)
	if err != nil {
		return StoreError(err)
	}
	if len(key) != 0 {
		item.ContentKey = key
		c.Parts[0].Source = &imageFileSource{records: h, item: item}
		c.Parts[0].Meta.Size = item.TotalBytes
	}
	return nil
}

// Read the held payload once, using the same rooted open and identity as
// history deduplication. A same-size replacement must not reach the decoder.
type imageFileSource struct {
	records *Records
	item    store.HistoryItem
}

func (s *imageFileSource) Open(context.Context) (io.ReadCloser, api.FileMeta, error) {
	f, err := s.records.openPayload(s.item.Parts[0])
	if err != nil {
		return nil, api.FileMeta{}, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != s.item.TotalBytes {
		_ = f.Close()
		return nil, api.FileMeta{}, fault.New(api.CodeSourceChanged, "stored image file changed")
	}
	r := &imageFileReader{ReadCloser: f, remaining: info.Size(), item: &s.item, digest: sha256.New()}
	return r, api.FileMeta{Size: info.Size()}, nil
}

type imageFileReader struct {
	io.ReadCloser
	remaining int64
	item      *store.HistoryItem
	digest    hash.Hash
}

func (r *imageFileReader) Read(buf []byte) (int, error) {
	n, err := r.ReadCloser.Read(buf)
	if n > 0 {
		_, _ = r.digest.Write(buf[:n])
		r.remaining -= int64(n)
		// Withhold the final chunk until verified. HTTP readers can stop at
		// Content-Length without observing a subsequent stream error.
		if r.remaining <= 0 {
			got := snapshotKey(r.item, []string{hex.EncodeToString(r.digest.Sum(nil))})
			if r.remaining < 0 || !bytes.Equal(got, r.item.ContentKey) {
				return 0, fault.New(api.CodeSourceChanged, "stored image file changed")
			}
		}
	}
	return n, err
}
