package content

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

// Blobs keeps a history blob on disk while content retained from
// history still reads it, even after the record was deleted. It is a leaf
// lock: nothing else is acquired while holding mu.
type Blobs struct {
	dir    string
	mu     sync.Mutex
	active map[string]*blobHold
}

func NewBlobs(dir string) *Blobs {
	return &Blobs{dir: dir, active: make(map[string]*blobHold)}
}

type blobHold struct {
	readers int
	retired bool
}

func (b *Blobs) Path(blob string) string { return filepath.Join(b.dir, blob) }

func (b *Blobs) Attach(c *Object, names []string) {
	b.Hold(names)
	c.blobs = append(c.blobs, names...)
}

func (b *Blobs) Hold(names []string) {
	b.mu.Lock()
	for _, n := range names {
		if b.active[n] == nil {
			b.active[n] = &blobHold{}
		}
		b.active[n].readers++
	}
	b.mu.Unlock()
}

func (b *Blobs) Release(names []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range names {
		hold := b.active[n]
		hold.readers--
		if hold.readers == 0 {
			delete(b.active, n)
			if hold.retired {
				_ = os.RemoveAll(b.Path(n))
			}
		}
	}
}

// drop is called after the database no longer references the blobs.
func (b *Blobs) Drop(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if hold := b.active[name]; hold != nil {
		hold.retired = true
	} else {
		_ = os.RemoveAll(b.Path(name))
	}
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
