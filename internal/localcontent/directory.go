package localcontent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
)

const directoryPrefix = "directory-source:"

type directoryRef struct {
	Path     string
	Identity string
}
type DirectorySource struct {
	ref  directoryRef
	seen map[string]os.FileInfo
}

func sourceFailure(code engineapi.Code) error {
	return &engine.Error{Code: code, Message: "directory source is unavailable or unsupported"}
}
func identity(st os.FileInfo) string {
	// Unix file identity is stable across directory edits. Other platforms use
	// creation identity when supplied by os.Stat, never directory byte size.
	v := reflect.Indirect(reflect.ValueOf(st.Sys()))
	var s string
	if v.IsValid() && v.Kind() == reflect.Struct {
		for _, k := range []string{"Dev", "Ino", "CreationTime"} {
			f := v.FieldByName(k)
			if f.IsValid() && f.CanInterface() {
				s += fmt.Sprint(f.Interface()) + ":"
			}
		}
	}
	if s == "" {
		s = strconv.FormatInt(st.ModTime().UnixNano(), 10)
	}
	return s
}
func NewDirectorySource(path string, st os.FileInfo) *DirectorySource {
	return &DirectorySource{ref: directoryRef{path, identity(st)}}
}
func (d *DirectorySource) PersistentRef() string {
	b, _ := json.Marshal(d.ref)
	return directoryPrefix + base64.RawURLEncoding.EncodeToString(b)
}
func ResolveDirectory(ref string) engineapi.FileSource {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ref, directoryPrefix))
	if err != nil {
		return nil
	}
	var r directoryRef
	if json.Unmarshal(b, &r) != nil || !filepath.IsAbs(r.Path) || r.Identity == "" {
		return nil
	}
	return &DirectorySource{ref: r}
}
func DirectoryPath(ref string) (string, bool) {
	s := ResolveDirectory(ref)
	if s == nil {
		return "", false
	}
	return s.(*DirectorySource).ref.Path, true
}
func IsDirectoryRef(ref string) bool { return strings.HasPrefix(ref, directoryPrefix) }
func (d *DirectorySource) Open(ctx context.Context) (io.ReadCloser, engineapi.FileMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, engineapi.FileMeta{}, err
	}
	st, err := os.Lstat(d.ref.Path)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || identity(st) != d.ref.Identity {
		return nil, engineapi.FileMeta{}, sourceFailure(engineapi.CodeSourceChanged)
	}
	return io.NopCloser(strings.NewReader("")), engineapi.FileMeta{Version: d.ref.Identity}, nil
}
func (d *DirectorySource) entries(ctx context.Context, maxEntries int) ([]engineapi.DirectoryEntry, error) {
	rc, _, err := d.Open(ctx)
	if err != nil {
		return nil, err
	}
	_ = rc.Close()
	root, err := os.OpenRoot(d.ref.Path)
	if err != nil {
		return nil, sourceFailure(engineapi.CodePermissionDenied)
	}
	defer func() { _ = root.Close() }()
	d.seen = map[string]os.FileInfo{}
	var out []engineapi.DirectoryEntry
	var walk func(string) error
	walk = func(path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := root.Lstat(path)
		if err != nil {
			return sourceFailure(engineapi.CodePermissionDenied)
		}
		if st.Mode()&os.ModeSymlink != 0 || (!st.IsDir() && !st.Mode().IsRegular()) {
			return sourceFailure(engineapi.CodeUnsupported)
		}
		rel := filepath.ToSlash(path)
		if rel == "." {
			rel = ""
		}
		if (maxEntries > 0 && len(out) >= maxEntries) || len(strings.Split(rel, "/")) > directory.MaxDepth || len(rel) > 4096 {
			return sourceFailure(engineapi.CodeLimitExceeded)
		}
		entry := engineapi.DirectoryEntry{Path: rel, Directory: st.IsDir(), Size: st.Size()}
		if entry.Directory {
			entry.Size = 0
		} else {
			entry.Source = &treeFileSource{rootPath: d.ref.Path, rel: path, expected: st}
		}
		d.seen[path] = st
		out = append(out, entry)
		if !st.IsDir() {
			return nil
		}
		return walkChildren(root, path, walk)
	}
	err = walk(".")
	if err != nil {
		return nil, err
	}
	return out, nil
}

func walkChildren(root *os.Root, path string, walk func(string) error) error {
	f, err := root.Open(path)
	if err != nil {
		return sourceFailure(engineapi.CodePermissionDenied)
	}
	defer func() { _ = f.Close() }()
	for {
		entries, err := f.ReadDir(64)
		for _, e := range entries {
			if err := walk(filepath.Join(path, e.Name())); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return sourceFailure(engineapi.CodePermissionDenied)
		}
	}
}
func (d *DirectorySource) verify(ctx context.Context) error {
	root, err := os.OpenRoot(d.ref.Path)
	if err != nil {
		return sourceFailure(engineapi.CodeSourceChanged)
	}
	defer func() { _ = root.Close() }()
	for path, old := range d.seen {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, e := root.Lstat(path)
		if e != nil || !os.SameFile(old, st) || old.Size() != st.Size() || !old.ModTime().Equal(st.ModTime()) {
			return sourceFailure(engineapi.CodeSourceChanged)
		}
	}
	return nil
}

type treeFileSource struct {
	rootPath, rel string
	expected      os.FileInfo
}

func (s *treeFileSource) Open(ctx context.Context) (io.ReadCloser, engineapi.FileMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, engineapi.FileMeta{}, err
	}
	root, err := os.OpenRoot(s.rootPath)
	if err != nil {
		return nil, engineapi.FileMeta{}, sourceFailure(engineapi.CodeSourceChanged)
	}
	st, err := root.Lstat(s.rel)
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(s.expected, st) || st.Size() != s.expected.Size() || !st.ModTime().Equal(s.expected.ModTime()) {
		_ = root.Close()
		return nil, engineapi.FileMeta{}, sourceFailure(engineapi.CodeSourceChanged)
	}
	f, err := root.Open(s.rel)
	_ = root.Close()
	if err != nil {
		return nil, engineapi.FileMeta{}, sourceFailure(engineapi.CodePermissionDenied)
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || opened.Size() != st.Size() || !opened.ModTime().Equal(st.ModTime()) {
		_ = f.Close()
		return nil, engineapi.FileMeta{}, sourceFailure(engineapi.CodeSourceChanged)
	}
	return f, engineapi.FileMeta{Size: st.Size(), Version: identity(st) + strconv.FormatInt(st.ModTime().UnixNano(), 10)}, nil
}

func (d *DirectorySource) ReadDirectory(ctx context.Context) (engineapi.DirectoryListing, error) {
	return d.readDirectory(ctx, directory.MaxEntries)
}

func (d *DirectorySource) ReadLANDirectory(ctx context.Context) (engineapi.DirectoryListing, error) {
	return d.readDirectory(ctx, 0)
}

func (d *DirectorySource) readDirectory(ctx context.Context, maxEntries int) (engineapi.DirectoryListing, error) {
	scan := &DirectorySource{ref: d.ref}
	entries, err := scan.entries(ctx, maxEntries)
	if err != nil {
		return engineapi.DirectoryListing{}, err
	}
	return engineapi.DirectoryListing{Entries: entries, Verify: scan.verify}, nil
}

// ListFolder lists the direct children of the folder: no recursion, no links
// followed. Directories come first, then names in order.
func (d *DirectorySource) ListFolder(ctx context.Context, limit int) ([]engineapi.FolderEntry, bool, error) {
	rc, _, err := d.Open(ctx)
	if err != nil {
		return nil, false, err
	}
	_ = rc.Close()
	root, err := os.OpenRoot(d.ref.Path)
	if err != nil {
		return nil, false, sourceFailure(engineapi.CodePermissionDenied)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(".")
	if err != nil {
		return nil, false, sourceFailure(engineapi.CodePermissionDenied)
	}
	defer func() { _ = f.Close() }()
	infos, err := f.ReadDir(-1)
	if err != nil {
		return nil, false, sourceFailure(engineapi.CodePermissionDenied)
	}
	out := make([]engineapi.FolderEntry, 0, len(infos))
	for _, e := range infos {
		fe := engineapi.FolderEntry{Name: e.Name(), Directory: e.IsDir()}
		if !fe.Directory {
			if st, err := e.Info(); err == nil {
				fe.Size = st.Size()
			}
		}
		out = append(out, fe)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Directory != out[j].Directory {
			return out[i].Directory
		}
		return out[i].Name < out[j].Name
	})
	truncated := false
	if limit > 0 && len(out) > limit {
		out, truncated = out[:limit], true
	}
	return out, truncated, nil
}
