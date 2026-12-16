package content

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

// PayloadRef identifies a blob directory or all inline parts of one history
// item. The two ID spaces are independent. Only Blob is a filesystem name.
type PayloadRef struct {
	Blob     string
	InlineID string
}

// Blobs keeps one charge per retained payload across leases and readers.
// History owns the charge until deletion. The last holder releases it.
type Blobs struct {
	dir          string
	retiredBytes atomic.Int64
	mu           sync.Mutex
	active       map[PayloadRef]*blobHold
}

func NewBlobs(dir string) *Blobs {
	return &Blobs{dir: dir, active: make(map[PayloadRef]*blobHold)}
}

type blobHold struct {
	readers int
	size    int64
	retired bool
}

func (b *Blobs) Path(blob string) string { return filepath.Join(b.dir, blob) }

// RetiredBytes counts deleted history payloads still held by live content.
func (b *Blobs) RetiredBytes() int64 {
	if b == nil {
		return 0
	}
	return b.retiredBytes.Load()
}

func (b *Blobs) HasActive() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.active) > 0
}

// HeldBytes excludes live payloads from the shared credit for deleting a row.
func (b *Blobs) HeldBytes(id string, refs map[string]int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	var total int64
	if h := b.active[PayloadRef{InlineID: id}]; h != nil {
		total = h.size
	}
	for name, size := range refs {
		if b.active[PayloadRef{Blob: name}] != nil {
			total += size
		}
	}
	return total
}

func (b *Blobs) Attach(c *Object, ref PayloadRef, size int64) {
	b.Hold(ref, size)
	c.payloads = append(c.payloads, ref)
}

func (b *Blobs) Hold(ref PayloadRef, size int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.active[ref]
	if h == nil {
		h = &blobHold{}
		b.active[ref] = h
	}
	h.readers++
	h.size = max(h.size, size)
}

func (b *Blobs) Release(refs ...PayloadRef) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ref := range refs {
		h := b.active[ref]
		if h == nil {
			continue
		}
		h.readers--
		if h.readers != 0 {
			continue
		}
		delete(b.active, ref)
		if h.retired {
			b.retiredBytes.Add(-h.size)
			if ref.Blob != "" {
				_ = os.RemoveAll(b.Path(ref.Blob))
			}
		}
	}
}

// Drop transfers the charge before History publishes its lower byte total.
func (b *Blobs) Drop(ref PayloadRef) {
	b.mu.Lock()
	h := b.active[ref]
	if h != nil && !h.retired {
		h.retired = true
		if h.size == 0 && ref.Blob != "" {
			h.size = blobDirSize(b.Path(ref.Blob))
		}
		b.retiredBytes.Add(h.size)
	}
	b.mu.Unlock()
	if h == nil && ref.Blob != "" {
		_ = os.RemoveAll(b.Path(ref.Blob))
	}
}

func blobDirSize(root string) int64 {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if info, statErr := entry.Info(); statErr == nil {
			total += info.Size()
		}
	}
	return total
}

func ReadBlob(path string, size int64) ([]byte, *fault.Error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fault.New(api.CodeResourceExpired, "the stored content is gone")
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, size)
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, fault.New(api.CodeResourceExpired, "the stored content is damaged")
	}
	return buf, nil
}

// MissingSource stands in for a referenced file that cannot be resolved.
type MissingSource struct{}

func (MissingSource) Open(context.Context) (io.ReadCloser, api.FileMeta, error) {
	return nil, api.FileMeta{}, fs.ErrNotExist
}

// Text reads a text representation for the processor view. An unavailable
// history blob leaves the optional field empty.
func (p *Part) Text() string {
	if p.Data != nil || p.Path == "" {
		return string(p.Data)
	}
	data, _ := ReadBlob(p.Path, p.Desc.Size)
	return string(data)
}
