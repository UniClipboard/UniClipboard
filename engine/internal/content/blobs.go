package content

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

// BlobRef identifies one history blob directory and its byte size.
type BlobRef struct {
	Name string
	Size int64
}

// Blobs keeps a history blob on disk while content retained from
// history still reads it, even after the record was deleted. It is a leaf
// lock: nothing else is acquired while holding mu.
type Blobs struct {
	dir          string
	retiredBytes atomic.Int64
	mu           sync.Mutex
	active       map[string]*blobHold
}

func NewBlobs(dir string) *Blobs {
	return &Blobs{dir: dir, active: make(map[string]*blobHold)}
}

type blobHold struct {
	readers int
	size    int64
	retired bool
}

func (b *Blobs) Path(blob string) string { return filepath.Join(b.dir, blob) }

// RetiredBytes returns the total size of deleted/evicted history blobs still
// kept on disk by active leases or readers.
func (b *Blobs) RetiredBytes() int64 {
	if b == nil {
		return 0
	}
	return b.retiredBytes.Load()
}

// HasActive reports whether any history blob is currently pinned by a live holder.
func (b *Blobs) HasActive() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.active) > 0
}

// HeldBytes sums the sizes of blobs in refs that are currently pinned by live holders.
func (b *Blobs) HeldBytes(refs map[string]int64) int64 {
	if b == nil || len(refs) == 0 {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var total int64
	for name, size := range refs {
		if b.active[name] != nil {
			total += size
		}
	}
	return total
}

func (b *Blobs) Attach(c *Object, refs []BlobRef) {
	b.Hold(refs)
	for _, ref := range refs {
		c.blobs = append(c.blobs, ref.Name)
	}
}

func (b *Blobs) Hold(refs []BlobRef) {
	b.mu.Lock()
	for _, ref := range refs {
		hold := b.active[ref.Name]
		if hold == nil {
			hold = &blobHold{}
			b.active[ref.Name] = hold
		}
		hold.readers++
		if ref.Size > hold.size {
			hold.size = ref.Size
		}
	}
	b.mu.Unlock()
}

func (b *Blobs) Release(names []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range names {
		hold := b.active[n]
		if hold == nil {
			continue
		}
		hold.readers--
		if hold.readers == 0 {
			delete(b.active, n)
			if hold.retired {
				b.retiredBytes.Add(-hold.size)
				_ = os.RemoveAll(b.Path(n))
			}
		}
	}
}

// Drop is called after the database no longer references the blob. If a live
// lease or reader still pins it, the blob's bytes transfer into retiredBytes
// until the last holder releases it.
func (b *Blobs) Drop(name string) {
	b.mu.Lock()
	if hold := b.active[name]; hold != nil {
		if !hold.retired {
			hold.retired = true
			if hold.size == 0 {
				hold.size = blobDirSize(b.Path(name))
			}
			b.retiredBytes.Add(hold.size)
		}
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	_ = os.RemoveAll(b.Path(name))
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
		return nil, fault.New(fault.ResourceExpired, "the stored content is gone")
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, size)
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, fault.New(fault.ResourceExpired, "the stored content is damaged")
	}
	return buf, nil
}

// MissingSource stands in for a referenced file that cannot be resolved.
type MissingSource struct{}

func (MissingSource) Open(context.Context) (io.ReadCloser, FileMeta, error) {
	return nil, FileMeta{}, fs.ErrNotExist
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
