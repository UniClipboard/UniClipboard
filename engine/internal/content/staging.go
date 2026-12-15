package content

import (
	"context"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/clip"

	"github.com/uniclipboard/unic/engine/api"
)

// ReceiveDir is where incoming files are written, inside InboxDir. The engine
// owns the whole directory and empties it at startup and at Close.
const ReceiveDir = "unic-recv"

func ReceiveChildPath(dir, path string) (string, bool) {
	name, err := filepath.Rel(dir, path)
	return name, dir != "" && err == nil && name != "." && filepath.IsLocal(name)
}

// PruneReceiveStaging deletes the receive directory once no part still reads
// from it. A transient original image keeps its own path until lease release.
func (c *Object) PruneReceiveStaging(files []clip.File) {
	if c.Dir == "" {
		return
	}
	for _, p := range c.Parts {
		if p.Desc.Kind != api.PartRepresentation || !clip.IsOriginalImage(p.Desc.MIME) {
			continue
		}
		if _, ok := ReceiveChildPath(c.Dir, p.Path); ok {
			for _, f := range files {
				if _, ok := ReceiveChildPath(c.Dir, f.Path); ok {
					_ = os.Remove(f.Path)
				}
			}
			return
		}
	}
	_ = os.RemoveAll(c.Dir)
	c.Dir = ""
}
func (cs *Store) ValidateOriginal(ctx context.Context, dir string, part clip.Part) *fault.Error {
	if len(part.Data) != 0 || part.Size == 0 || !ValidOriginalImageDigest(part.SHA256) {
		return fault.New(api.CodeInvalidArgument, "invalid staged original image")
	}
	if _, ok := ReceiveChildPath(filepath.Join(cs.inbox, ReceiveDir), dir); !ok {
		return fault.New(api.CodeInvalidArgument, "invalid received image storage")
	}
	name, ok := ReceiveChildPath(dir, part.Path)
	if !ok {
		return fault.New(api.CodeInvalidArgument, "invalid received image storage")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fault.New(api.CodeUnavailable, "cannot open the received image")
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(name)
	if err != nil {
		return fault.New(api.CodeUnavailable, "cannot open the received image")
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != part.Size {
		return fault.New(api.CodeInvalidArgument, "invalid received image storage")
	}
	return ValidateOriginalImage(ctx, f, part.Format, part.Size)
}

// Incoming owns the unconsumed portion of one admitted transfer. Adoption
// moves live bytes to the object. Each cache promotion consumes its own
// reservation at the point the durable row is acquired.
type Incoming struct {
	store         *Store
	stored, cache int64
}

// BeginIncoming reserves both ledgers or neither. A custom destination
// requires no private cache reservation.
func (cs *Store) BeginIncoming(total, files int64, reclaim func(int64) bool) *Incoming {
	if files > 0 && !cs.Cache.reserve(files) {
		return nil
	}
	r := &Incoming{store: cs, cache: files}
	if !cs.ReserveWithReclaim(total, reclaim) {
		r.Release("")
		return nil
	}
	r.stored = total
	return r
}

func (r *Incoming) Release(dir string) {
	if r.stored != 0 {
		r.store.Refund(r.stored)
	}
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	if r.cache != 0 {
		cache := r.store.Cache
		cache.mu.Lock()
		cache.reserved -= r.cache
		cache.mu.Unlock()
	}
}

func (r *Incoming) Adopt(ctx context.Context, c *Object) *fault.Error {
	c.owned = c.Total + int64(len(c.Source.Encode()))
	if c.owned > r.stored {
		return fault.New(api.CodeLimitExceeded, "received content exceeds its storage reservation")
	}
	if err := verifyDirectory(ctx, c); err != nil {
		return err
	}
	if len(c.Parts) != 0 {
		r.store.Adopt(c, r.stored)
		r.stored = 0
	}
	return nil
}
