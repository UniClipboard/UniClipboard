package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// Cache is the only authority for deleting retained received file bytes.
// It never opens or enumerates a custom receive directory for cleanup.
type Cache struct {
	bytes        atomic.Int64
	mu           sync.Mutex
	root         *CacheRoot
	dir          string
	st           *store.Store
	files        map[string]*cacheFile
	reserved     int64
	deferStartup bool
}

// All runtime claims live with their ledger entry. Before the first host
// observation the clipboard may still refer to any file in the cache.
type cacheFile struct {
	store.CachedFile
	holders   int
	clipboard bool
}

func (c *Cache) held(f *cacheFile) bool {
	return c.deferStartup || f.clipboard || f.holders > 0
}

func (cs *Store) OpenCache(directory string, st *store.Store, deferCleanup bool) error {
	dir, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	root, err := OpenCacheRoot(dir)
	if err != nil {
		return err
	}
	rows, err := st.CachedFiles()
	if err != nil {
		_ = root.Close()
		return err
	}
	c := &Cache{root: root, dir: dir, st: st, files: make(map[string]*cacheFile, len(rows))}
	for _, f := range rows {
		if len(f.ID) != 32 || strings.Trim(f.ID, "0123456789abcdef") != "" || f.Name != wire.SafeName(f.Name) {
			_ = root.Close()
			return errors.New("invalid cache identity")
		}
		c.track(f)
	}
	c.deferStartup = deferCleanup
	cs.Cache = c
	return nil
}

func (c *Cache) track(f store.CachedFile) *cacheFile {
	entry := &cacheFile{CachedFile: f}
	c.files[f.ID] = entry
	c.bytes.Add(f.Size)
	return entry
}

// Both failed promotion and retirement leave the ledger charged until the
// payload and its durable row have been removed in that order.
func (c *Cache) removeLocked(f *cacheFile) bool {
	if c.root.Remove(f.ID) != nil || c.st.ForgetCachedFile(f.ID) != nil {
		return false
	}
	delete(c.files, f.ID)
	c.bytes.Add(-f.Size)
	return true
}

func (c *Cache) path(f *cacheFile) string { return filepath.Join(c.dir, f.ID, f.Name) }

func (c *Cache) byPathLocked(path string) *cacheFile {
	f := c.files[filepath.Base(filepath.Dir(path))]
	if f == nil || c.path(f) != path {
		return nil
	}
	return f
}

func (c *Cache) availableLocked(f *cacheFile) bool {
	return f != nil && f.Available && c.root.Available(f.ID, f.Name, f.Size)
}

// OpenSnapshot opens the current file inside the managed root. The handle
// stays valid even if a concurrent history deletion releases the cache entry.
func (c *Cache) OpenSnapshot(id string) (*os.File, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.files[id]
	if !c.availableLocked(f) {
		return nil, os.ErrNotExist
	}
	return c.root.root.Open(filepath.Join(id, f.Name))
}

func (c *Cache) Hold(id string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.files[id]
	if !c.availableLocked(f) {
		return "", false
	}
	f.holders++
	return c.path(f), true
}

func (c *Cache) pinPath(path string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.byPathLocked(path)
	if f == nil || !f.Available || !c.root.Valid() {
		return "", false
	}
	f.holders++
	return f.ID, true
}

func (c *Cache) Release(parts []*Part) {
	if !slices.ContainsFunc(parts, func(p *Part) bool { return p.Cache != "" }) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range parts {
		if f := c.files[p.Cache]; f != nil && f.holders > 0 {
			f.holders--
		}
	}
	c.reapLocked()
}

func (c *Cache) Available(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.availableLocked(c.files[id])
}

// reserve tracks pending receive bytes until the receive promotes or cancels.
func (c *Cache) reserve(n int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.root.Valid() {
		return false
	}
	c.reapLocked()
	c.reserved += n
	return true
}

func (c *Cache) Reap() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reapLocked()
}

// A release also retries failed removals. Retire checks persistent references
// in the same statement that marks the payload unavailable.
func (c *Cache) reapLocked() {
	// Startup holds protect existing files while the host establishes pins.
	// Receives can still reserve new bytes against the full storage budget.
	if c.deferStartup || !c.root.Valid() {
		return
	}
	count := 0
	for id, f := range c.files {
		if c.held(f) {
			continue
		}
		if retired, err := c.st.RetireUnreferencedCachedFile(id); err != nil || !retired {
			continue
		}
		f.Available = false
		if c.removeLocked(f) {
			count++
			if count == 256 {
				return
			}
		}
	}
}

// promote takes a verified received file into the default cache and pins it.
func (r *Incoming) promote(p *Part, header *ImageHeader) error {
	c := r.store.Cache
	size := p.Desc.Size
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.root.Valid() {
		return errors.New("default cache identity changed")
	}
	id := ids.Hex(16)
	row := store.CachedFile{ID: id, Name: wire.SafeName(p.Desc.Name), Size: size, CompletedMs: time.Now().UnixMilli()}
	// Journal ownership before creating a path. A failed write still consumes
	// this reservation and returns its ID to the receive transaction.
	if err := c.st.PutCachedFile(row); err != nil {
		return err
	}
	f := c.track(row)
	c.reserved -= size
	r.cache -= size
	digest := sha256.New()
	var sink io.Writer = digest
	if header != nil {
		sink = io.MultiWriter(digest, header)
	}
	err := c.root.Save(p.Path, id, f.Name, size, sink)
	if err == nil {
		f.CompletedMs = time.Now().UnixMilli()
		err = c.st.PublishCachedFile(id, f.CompletedMs)
	}
	if err != nil {
		c.removeLocked(f)
		return err
	}
	f.Available = true
	f.holders++
	p.Cache, p.Path = id, c.path(f)
	p.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return nil
}

// FinalizeFiles retains Engine-owned bytes or adopts a host-owned source.
// Host callbacks run without Engine state, history, or content locks.
func (r *Incoming) FinalizeFiles(ctx context.Context, c *Object, storeFile func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error), storeDirectory func(context.Context, api.ReceivedDirectory) (api.StoredDirectory, error)) *fault.Error {
	before := c.owned
	defer func() { r.store.Refund(before - c.owned) }()
	m, err := Manifest(c)
	if err != nil {
		return err
	}
	if m != nil && storeFile != nil {
		return storeReceivedDirectory(ctx, c, m, storeDirectory)
	}
	for _, p := range c.Parts {
		if p.Desc.Kind != api.PartFile {
			continue
		}
		size := p.Desc.Size
		var header *ImageHeader
		if len(c.Parts) == 1 && (p.Desc.MIME == DefaultFileMIME || IsImageRepresentation(p.Desc.MIME)) {
			header = new(ImageHeader)
		}
		if storeFile == nil {
			if err := r.promote(p, header); err != nil {
				return fault.New(api.CodeUnavailable, "cannot retain received file")
			}
		} else {
			source, meta, err := storeReceivedFile(ctx, p, storeFile, header)
			if err != nil {
				return err
			}
			p.Source, p.Meta, p.Path, p.Desc.Referenced = source, meta, "", true
		}
		if header != nil {
			p.FileWidth, p.FileHeight = header.Dimensions(size)
		}
		c.owned -= size
	}
	return nil
}

// SaveImageCopy streams a separate user-owned copy. The representation
// remains independent of the file so moving it cannot break paste or history.
func SaveImageCopy(ctx context.Context, c *Object, storeFile func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error)) *fault.Error {
	if len(c.Parts) != 1 {
		return nil
	}
	photo := *c.Parts[0]
	if photo.Desc.Kind != api.PartRepresentation || !IsImageRepresentation(photo.Desc.MIME) {
		return nil
	}
	photo.Desc.Name = "Photo-" + wire.NewID() + "." + strings.TrimPrefix(photo.Desc.MIME, "image/")
	_, _, err := storeReceivedFile(ctx, &photo, storeFile, nil)
	return err
}

func storeReceivedFile(ctx context.Context, p *Part, storeFile func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error), header *ImageHeader) (source api.PersistentFileSource, meta api.FileMeta, failure *fault.Error) {
	// Host code can fail; no host error text, reference, path, or panic escapes.
	defer func() {
		if recover() != nil {
			source = nil
			failure = fault.New(api.CodeUnavailable, "host file storage failed")
		}
	}()
	reader, err := OpenPart(ctx, p)
	if err != nil {
		return nil, meta, err
	}
	defer func() { _ = reader.Close() }()
	limited := &io.LimitedReader{R: reader, N: p.Desc.Size}
	if header != nil {
		limited.R = io.TeeReader(limited.R, header)
	}
	stored, hostErr := storeFile(ctx, api.ReceivedFile{Name: p.Desc.Name, MIME: p.Desc.MIME, Size: p.Desc.Size, Reader: limited})
	if hostErr == nil && limited.N != 0 {
		return nil, meta, fault.New(api.CodeInvalidArgument, "host file storage did not consume the received file")
	}
	if hostErr != nil || stored == nil {
		return nil, meta, fault.New(api.CodeUnavailable, "host file storage failed")
	}
	ref := stored.PersistentRef()
	if ref == "" || len(ref) > 65536 || strings.HasPrefix(ref, "cache:") {
		return nil, meta, fault.New(api.CodeInvalidArgument, "host file storage returned an invalid reference")
	}
	opened, meta, hostErr := stored.Open(ctx)
	if hostErr != nil || opened == nil {
		return nil, meta, fault.New(api.CodeUnavailable, "host file storage returned unreadable content")
	}
	_ = opened.Close()
	if meta.Size != p.Desc.Size {
		return nil, meta, fault.New(api.CodeInvalidArgument, "host file storage returned the wrong size")
	}
	if ctx.Err() != nil {
		return nil, meta, fault.Context(ctx.Err())
	}
	return stored, meta, nil
}

func (c *Cache) State() api.FileCacheState {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := api.FileCacheState{Scope: "default_directory_only", StoredBytes: c.bytes.Load(), ReservedBytes: c.reserved, Files: []api.CacheFileState{}}
	for _, f := range c.files {
		out.Files = append(out.Files, api.CacheFileState{ID: f.ID, Size: f.Size, CompletedMs: f.CompletedMs, Available: f.Available, Held: c.held(f)})
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].ID < out.Files[j].ID })
	return out
}

func (c *Cache) Reconcile(paths []string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	for _, f := range c.files {
		f.clipboard = false
	}
	for _, path := range paths {
		if f := c.byPathLocked(path); f != nil {
			f.clipboard = true
		}
	}
	startup := c.deferStartup
	c.deferStartup = false
	c.mu.Unlock()
	return startup
}

func (c *Cache) Bytes() int64 {
	if c == nil {
		return 0
	}
	return c.bytes.Load()
}

// ReclaimableSize reports only unpinned bytes. History owns tag protection
// and the count of persistent references to this payload.
func (c *Cache) ReclaimableSize(id string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.files[id]
	if f == nil || c.held(f) || !c.root.Valid() {
		return 0
	}
	return f.Size
}
