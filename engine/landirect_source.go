package engine

import (
	"context"
	"io"
	"math"
	"os"
	"path"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

type lanSourceFile func(context.Context) (io.ReadCloser, error)

type lanCatalog struct {
	entries []landirect.Entry
	openers map[uint32]lanSourceFile
	used    map[string]struct{}
	total   int64
	files   int
	root    string
	isDir   bool
}

func (c *lanCatalog) rootName(name string) string {
	base := wire.SafeName(name)
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = strconv.Itoa(i) + "-" + base
		}
		key := strings.ToLower(norm.NFC.String(candidate))
		if _, used := c.used[key]; !used {
			c.used[key] = struct{}{}
			if c.root == "" {
				c.root = candidate
			} else {
				c.root = "Files"
			}
			return candidate
		}
	}
}

func (c *lanCatalog) add(ctx context.Context, name string, size int64, dir bool, open lanSourceFile) *Error {
	if err := ctx.Err(); err != nil {
		return ctxErr(err)
	}
	if size < 0 || size > math.MaxInt64-c.total || uint64(len(c.entries)) >= math.MaxUint32 {
		return newErr(CodeLimitExceeded, "LAN Direct manifest is too large")
	}
	id := uint32(len(c.entries) + 1)
	entry := landirect.Entry{ID: id, Path: name, Size: size, Directory: dir}
	if dir {
		c.isDir = true
	} else {
		if err := inspectLANFile(ctx, open, &entry); err != nil {
			return err
		}
		c.files++
		c.total += size
		c.openers[id] = open
	}
	c.entries = append(c.entries, entry)
	return nil
}

func inspectLANFile(ctx context.Context, open lanSourceFile, entry *landirect.Entry) *Error {
	file, err := open(ctx)
	if err != nil {
		return sourceErr(ctx, err)
	}
	defer func() { _ = file.Close() }()
	if _, seekable := file.(landirect.ReadAtCloser); !seekable {
		return newErr(CodeUnsupported, "LAN Direct requires a random-access file source")
	}
	if info, ok := file.(interface{ Stat() (os.FileInfo, error) }); ok {
		if st, err := info.Stat(); err == nil {
			entry.MtimeNS = st.ModTime().UnixNano()
			entry.Mode = uint32(st.Mode().Perm())
		}
	}
	return nil
}

func (e *Engine) lanPartOpener(part *partRec) lanSourceFile {
	return func(ctx context.Context) (io.ReadCloser, error) {
		f, err := e.openPart(ctx, part)
		if err != nil {
			return nil, err
		}
		return f, nil
	}
}

func lanDirectoryFileOpener(ctx context.Context, entry DirectoryEntry) (lanSourceFile, *Error) {
	f, meta, err := entry.Source.Open(ctx)
	if err != nil {
		return nil, sourceErr(ctx, err)
	}
	_ = f.Close()
	if meta.Size != entry.Size {
		return nil, newErr(CodeSourceChanged, "LAN Direct source changed")
	}
	return func(ctx context.Context) (io.ReadCloser, error) {
		r, current, err := entry.Source.Open(ctx)
		if err != nil {
			return nil, err
		}
		if current != meta {
			_ = r.Close()
			return nil, landirect.ErrSourceChanged
		}
		return r, nil
	}, nil
}

func (c *lanCatalog) addDirectory(ctx context.Context, root string, source DirectorySource) *Error {
	var list DirectoryListing
	var err error
	if lan, ok := source.(LANDirectorySource); ok {
		list, err = lan.ReadLANDirectory(ctx)
	} else {
		list, err = source.ReadDirectory(ctx)
	}
	if err != nil {
		return sourceErr(ctx, err)
	}
	for _, entry := range list.Entries {
		name := root
		if entry.Path != "" {
			name += "/" + entry.Path
		}
		var open lanSourceFile
		if !entry.Directory {
			if entry.Source == nil {
				return newErr(CodeInvalidArgument, "LAN Direct file source is missing")
			}
			var openErr *Error
			open, openErr = lanDirectoryFileOpener(ctx, entry)
			if openErr != nil {
				return openErr
			}
		}
		if addErr := c.add(ctx, name, entry.Size, entry.Directory, open); addErr != nil {
			return addErr
		}
	}
	if list.Verify != nil {
		if err := list.Verify(ctx); err != nil {
			return sourceErr(ctx, err)
		}
	}
	return nil
}

func (e *Engine) planLANFiles(ctx context.Context, content *contentObj) (lanCatalog, *Error) {
	c := lanCatalog{openers: make(map[uint32]lanSourceFile), used: make(map[string]struct{})}
	manifest, err := directoryManifest(content)
	if err != nil {
		return lanCatalog{}, err
	}
	if manifest != nil {
		if err := c.addSnapshot(ctx, e, content, manifest); err != nil {
			return lanCatalog{}, err
		}
		return c, nil
	}
	for _, part := range content.parts {
		if part.desc.Kind != PartFile {
			continue
		}
		root := c.rootName(part.desc.Name)
		if part.desc.MIME == directory.ReferenceMIME {
			source, ok := part.src.(DirectorySource)
			if !ok {
				return lanCatalog{}, newErr(CodeUnsupported, "LAN Direct directory source is unavailable")
			}
			if err := c.addDirectory(ctx, root, source); err != nil {
				return lanCatalog{}, err
			}
		} else if err := c.add(ctx, root, part.desc.Size, false, e.lanPartOpener(part)); err != nil {
			return lanCatalog{}, err
		}
	}
	return c, nil
}

func (c *lanCatalog) addSnapshot(ctx context.Context, e *Engine, content *contentObj, manifest *directory.Manifest) *Error {
	var files []*partRec
	for _, part := range content.parts {
		if part.desc.Kind == PartFile {
			files = append(files, part)
		}
	}
	names := make([]string, len(manifest.Roots))
	for i, root := range manifest.Roots {
		names[i] = c.rootName(root.Name)
	}
	for _, entry := range manifest.Entries {
		var open lanSourceFile
		if !entry.Directory {
			open = e.lanPartOpener(files[entry.File])
		}
		if err := c.add(ctx, path.Join(names[entry.Root], entry.Path), entry.Size, entry.Directory, open); err != nil {
			return err
		}
	}
	return nil
}

func (c lanCatalog) open(ctx context.Context, id uint32) (landirect.ReadAtCloser, error) {
	open, ok := c.openers[id]
	if !ok {
		return nil, landirect.ErrInvalidPayload
	}
	f, err := open(ctx)
	if err != nil {
		return nil, landirect.ErrSourceChanged
	}
	r, ok := f.(landirect.ReadAtCloser)
	if !ok {
		_ = f.Close()
		return nil, landirect.ErrSourceChanged
	}
	return r, nil
}
