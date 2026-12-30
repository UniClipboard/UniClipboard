// Package privateinbox tracks completed roots in an application-private LAN
// inbox. Desktop destinations and user-selected sources never opt in.
package privateinbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/uniclipboard/unic/internal/store"
)

type key struct{}

// With scopes cleanup to the profile owner during synchronous Engine creation.
// The binding can request another collection, but never reads the database.
func With(ctx context.Context, dir, prefix string, collect *func() error) context.Context {
	return context.WithValue(ctx, key{}, &config{dir, prefix, collect})
}

type config struct {
	dir, prefix string
	collect     *func() error
}

type entry struct {
	identity os.FileInfo
	holds    int
}

// Inbox serializes live pins with the reference check and physical removal.
// A scan during a receive could mistake an unpublished root for an orphan.
type Inbox struct {
	mu          sync.Mutex
	dir, prefix string
	db          *store.Store
	root        os.FileInfo
	files       map[string]*entry
	retry       bool
	receiving   int
	rescan      bool
}

var errUnavailable = errors.New("private inbox cleanup unavailable")

// Open runs under the exclusive profile lock before any LAN publication.
func Open(ctx context.Context, db *store.Store) *Inbox {
	cfg, _ := ctx.Value(key{}).(*config)
	if cfg == nil {
		return nil
	}
	b := &Inbox{dir: cfg.dir, prefix: cfg.prefix, db: db, files: make(map[string]*entry)}
	*cfg.collect = b.scan
	_ = b.scan()
	return b
}

// BeginReceive excludes inventory from the first possible publication until
// the new roots have owners. Failed transfers can leave unadopted roots.
func (b *Inbox) BeginReceive() {
	if b != nil {
		b.mu.Lock()
		b.receiving++
		b.mu.Unlock()
	}
}

func (b *Inbox) EndReceive(failed bool) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.receiving--
	b.rescan = b.rescan || failed
	scan := b.rescan && b.receiving == 0
	b.mu.Unlock()
	if scan {
		_ = b.scan()
	}
}

func (b *Inbox) scan() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.db == nil {
		return errUnavailable
	}
	b.rescan = true
	if b.receiving != 0 {
		return b.reapLocked()
	}
	if _, err := os.Lstat(b.dir); errors.Is(err, os.ErrNotExist) {
		b.rescan = false
		return nil
	}
	if !b.validRoot() {
		return errUnavailable
	}
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		return errUnavailable
	}
	for _, e := range entries {
		b.track(e.Name())
	}
	b.rescan = false
	return b.reapLocked()
}

func (b *Inbox) validRoot() bool {
	info, err := os.Lstat(b.dir)
	if err != nil || !info.IsDir() {
		return false
	}
	if b.root == nil {
		b.root = info
	}
	return os.SameFile(info, b.root)
}

func (b *Inbox) track(name string) *entry {
	// The LAN protocol reserves this namespace for resumable partial trees.
	if !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name || strings.HasPrefix(strings.ToLower(name), ".unic-lan-") {
		return nil
	}
	ref := b.prefix + name
	if f := b.files[ref]; f != nil {
		return f
	}
	info, err := os.Lstat(filepath.Join(b.dir, name))
	if err != nil || (!info.Mode().IsRegular() && !info.IsDir()) {
		return nil
	}
	// Windows loads the file ID lazily on the first SameFile call. Capture
	// it now, before a replacement can occupy the same name.
	if !os.SameFile(info, info) {
		return nil
	}
	f := &entry{identity: info}
	b.files[ref] = f
	return f
}

// Hold pins an import before publication or a history part under the writer lock.
func (b *Inbox) Hold(ref string) bool {
	if b == nil {
		return false
	}
	name, ok := strings.CutPrefix(ref, b.prefix)
	if !ok {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.files[ref]
	if f == nil && b.validRoot() {
		f = b.track(name)
	}
	if f == nil {
		return false
	}
	f.holds++
	return true
}

func (b *Inbox) Release(ref string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.files[ref]
	f.holds--
	if f.holds != 0 || b.db == nil {
		return
	}
	used, err := b.db.FileReferenced(ref)
	if err != nil || (!used && !b.remove(ref, f)) {
		b.retry = true
	}
}

func (b *Inbox) remove(ref string, f *entry) bool {
	name := strings.TrimPrefix(ref, b.prefix)
	if !b.validRoot() {
		return false
	}
	root, err := os.OpenRoot(b.dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	if current, err := root.Stat("."); err != nil || !os.SameFile(current, b.root) {
		return false
	}
	info, err := root.Lstat(name)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || !os.SameFile(info, f.identity) || root.RemoveAll(name) != nil) {
		return false
	}
	delete(b.files, ref)
	return true
}

// Reap follows a successful deletion, expiry or eviction. A database failure
// is never permission to unlink. Failures stay eligible for another pass.
func (b *Inbox) Reap() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reapLocked()
}

func (b *Inbox) reapLocked() error {
	if b.db == nil {
		return errUnavailable
	}
	if len(b.files) == 0 {
		return nil
	}
	refs, err := b.db.ReferencedFiles(b.prefix)
	b.retry = err != nil
	if err != nil {
		return errUnavailable
	}
	for ref, f := range b.files {
		if f.holds == 0 && !refs[ref] && !b.remove(ref, f) {
			b.retry = true
		}
	}
	if b.retry {
		return errUnavailable
	}
	return nil
}

func (b *Inbox) Retry() {
	if b == nil {
		return
	}
	b.mu.Lock()
	retry, scan := b.retry, b.rescan && b.receiving == 0
	b.mu.Unlock()
	if scan {
		_ = b.scan()
	} else if retry {
		_ = b.Reap()
	}
}

func (b *Inbox) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.db = nil
	b.mu.Unlock()
}
