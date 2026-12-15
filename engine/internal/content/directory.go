// Package content owns private payloads and their temporary filesystem views.
package content

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/uniclipboard/unic/engine/api/directory"
)

var (
	ErrView     = errors.New("cannot materialize directory")
	ErrStorage  = errors.New("directory storage unavailable")
	ErrHostPath = errors.New("host tree paths require materialization")
	ErrPayload  = errors.New("directory payload unavailable")
	ErrLink     = errors.New("cannot materialize directory payload")
)

type directoryView struct {
	storage *os.Root
	root    *os.Root
	target  string
}

// Materialize builds an exclusive view of a validated manifest. Only the
// fallback copy needs a storage reservation from the owning content store.
func Materialize(ctx context.Context, dir, storage string, m *directory.Manifest, files []string, copyFile func(*os.File, directory.Entry) error) (published []string, err error) {
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrView
	}
	defer func() { _ = parent.Close() }()
	if err := parent.Mkdir("view", 0o700); err != nil {
		return nil, ErrView
	}
	defer func() {
		if published == nil {
			_ = parent.RemoveAll("view")
		}
	}()
	view, err := parent.OpenRoot("view")
	if err != nil {
		return nil, ErrView
	}
	defer func() { _ = view.Close() }()
	owned, err := os.OpenRoot(storage)
	if err != nil {
		return nil, ErrStorage
	}
	defer func() { _ = owned.Close() }()

	destination := directoryView{storage: owned, root: view, target: storagePath(owned, view.Name())}
	paths := make([]string, len(m.Roots))
	for i, r := range m.Roots {
		container := "r" + strconv.Itoa(i)
		if err := view.Mkdir(container, 0o700); err != nil {
			return nil, ErrView
		}
		paths[i] = filepath.Join(container, r.Name)
	}
	for _, entry := range m.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := filepath.Join(paths[entry.Root], filepath.FromSlash(entry.Path))
		if entry.Directory {
			if err := view.Mkdir(name, 0o700); err != nil {
				return nil, ErrView
			}
			continue
		}
		if err := destination.install(files[entry.File], name, entry, copyFile); err != nil {
			return nil, err
		}
	}
	for i, name := range paths {
		paths[i] = filepath.Join(view.Name(), name)
	}
	return paths, nil
}

// The empty result means the path cannot be used for a root-relative link.
func storagePath(root *os.Root, path string) string {
	name, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(name) {
		return ""
	}
	return name
}

// Only private paths under one opened storage root may share an inode.
// A copy is permitted only when linking is inapplicable or unsupported.
func (v directoryView) install(source, name string, entry directory.Entry, copyFile func(*os.File, directory.Entry) error) (failure error) {
	if source == "" {
		return ErrHostPath
	}
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Size {
		return ErrPayload
	}
	if from := storagePath(v.storage, source); from != "" && v.target != "" {
		err = v.storage.Link(from, filepath.Join(v.target, name))
		if err == nil {
			return nil
		}
		errno, _ := errors.AsType[syscall.Errno](err)
		switch errno {
		case syscall.EXDEV, syscall.EOPNOTSUPP, syscall.EPERM, syscall.ENOSYS:
			// A private, charged copy can replace these unsupported links.
		default:
			return ErrLink
		}
	}
	out, err := v.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return ErrLink
	}
	defer func() {
		if err := out.Close(); err != nil && failure == nil {
			failure = ErrLink
		}
	}()
	return copyFile(out, entry)
}
