package lan

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

var (
	ErrManifestSize = errors.New("LAN Direct manifest is too large")
	ErrRandomAccess = errors.New("LAN Direct requires a random-access file source")
)

type Opener func(context.Context) (io.ReadCloser, error)

// Catalog is immutable once submitted. The manifest and openers use the
// same dense transfer IDs. A directory occupies a slot with no opener.
type Catalog struct {
	entries []landirect.Entry
	openers []Opener
	used    map[string]struct{}
	Total   int64
	Files   int
	root    string
	isDir   bool
}

// ManifestKey uses the same manifest identity as receiver checkpoints.
func (c *Catalog) ManifestKey() (string, error) {
	return landirect.ManifestKey("", c.entries)
}

func (c *Catalog) Empty() bool { return len(c.entries) == 0 }

func (c *Catalog) Root(name string) string {
	if c.used == nil {
		c.used = make(map[string]struct{})
	}
	base := wire.SafeName(name)
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = strconv.Itoa(i) + "-" + base
		}
		key := strings.ToLower(norm.NFC.String(candidate))
		if _, used := c.used[key]; used {
			continue
		}
		c.used[key] = struct{}{}
		c.root = candidate
		if len(c.used) > 1 {
			c.root = "Files"
		}
		return candidate
	}
}

func (c *Catalog) Add(ctx context.Context, name string, size int64, dir bool, open Opener) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if size < 0 || size > math.MaxInt64-c.Total || uint64(len(c.entries)) >= math.MaxUint32 {
		return ErrManifestSize
	}
	entry := landirect.Entry{ID: uint32(len(c.entries) + 1), Path: name, Size: size, Directory: dir}
	if dir {
		c.isDir = true
	} else {
		if err := open.inspect(ctx, &entry); err != nil {
			return err
		}
		c.Files++
		c.Total += size
	}
	c.entries = append(c.entries, entry)
	c.openers = append(c.openers, open)
	return nil
}

// Check every open, since a host source can return a different handle
// for inspection, verification and the actual range read.
func (open Opener) reader(ctx context.Context) (landirect.ReadAtCloser, error) {
	file, err := open(ctx)
	if err != nil {
		return nil, err
	}
	reader, ok := file.(landirect.ReadAtCloser)
	if !ok {
		_ = file.Close()
		return nil, ErrRandomAccess
	}
	return reader, nil
}

func (open Opener) inspect(ctx context.Context, entry *landirect.Entry) error {
	file, err := open.reader(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if info, ok := file.(interface{ Stat() (os.FileInfo, error) }); ok {
		if st, err := info.Stat(); err == nil {
			entry.MtimeNS = st.ModTime().UnixNano()
			entry.Mode = uint32(st.Mode().Perm())
		}
	}
	return nil
}

func (c *Catalog) Snapshot(ctx context.Context, m *directory.Manifest, files []Opener) error {
	names := make([]string, len(m.Roots))
	for i, root := range m.Roots {
		names[i] = c.Root(root.Name)
	}
	for _, e := range m.Entries {
		var open Opener
		if !e.Directory {
			open = files[e.File]
		}
		if err := c.Add(ctx, path.Join(names[e.Root], e.Path), e.Size, e.Directory, open); err != nil {
			return err
		}
	}
	return nil
}

func (c *Catalog) open(ctx context.Context, id uint32) (landirect.ReadAtCloser, error) {
	if id == 0 || id > uint32(len(c.openers)) || c.openers[id-1] == nil {
		return nil, landirect.ErrInvalidPayload
	}
	file, err := c.openers[id-1].reader(ctx)
	if err != nil {
		return nil, landirect.ErrSourceChanged
	}
	return file, nil
}
