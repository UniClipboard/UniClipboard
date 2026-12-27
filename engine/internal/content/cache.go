// Package content owns file operations on private content storage.
package content

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// CacheRoot confines mutations to the originally opened cache directory.
// Paths handed to a host must still resolve to that same directory.
type CacheRoot struct {
	root     *os.Root
	identity os.FileInfo
}

var errIdentity = errors.New("default cache identity changed")

func OpenCacheRoot(dir string) (*CacheRoot, error) {
	if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("default cache must not use symlinks")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	resolved, err := paths.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if resolved != dir {
		return nil, errors.New("default cache must not use symlinks")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	r := &CacheRoot{root: root, identity: info}
	if !r.Valid() {
		_ = root.Close()
		return nil, errIdentity
	}
	return r, nil
}

func (r *CacheRoot) Close() error { return r.root.Close() }

func (r *CacheRoot) Valid() bool {
	info, err := os.Lstat(r.root.Name())
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 && os.SameFile(info, r.identity)
}

func (r *CacheRoot) Available(id, name string, size int64) bool {
	if !r.Valid() {
		return false
	}
	info, err := r.root.Lstat(filepath.Join(id, name))
	return err == nil && info.Mode().IsRegular() && info.Size() == size
}

func (r *CacheRoot) Remove(id string) error {
	if !r.Valid() {
		return errIdentity
	}
	return r.root.RemoveAll(id)
}

// Save completes the file and both directory syncs before ledger publication.
func (r *CacheRoot) Save(source, id, name string, size int64, digest io.Writer) error {
	if err := r.root.Mkdir(id, 0o700); err != nil {
		return err
	}
	out, err := r.root.OpenFile(filepath.Join(id, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	in, err := os.Open(source)
	if err == nil {
		_, err = io.CopyN(out, io.TeeReader(in, digest), size)
		_ = in.Close()
	}
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	for _, path := range []string{id, "."} {
		if !r.Valid() {
			return errIdentity
		}
		if err := SyncDirectory(filepath.Join(r.root.Name(), path)); err != nil {
			return err
		}
	}
	return nil
}

func SyncDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}
