// Package drophost owns the native drag destination in the Quick Panel process.
package drophost

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"

	"github.com/uniclipboard/unic/app/desktop/internal/dropui"
	"github.com/uniclipboard/unic/internal/clip"
)

var errContent = errors.New("drop: unavailable content")

// Data on a completed native Drop is independent of its platform session.
// Read it on the worker, never in a drag-over callback. In particular a text
// path or URI offer is not permission to open a local file.
func snapshot(ctx context.Context, drop transfer.Drop) (clip.Snapshot, error) {
	if drop.Operation != transfer.Copy || ctx.Err() != nil {
		return clip.Snapshot{}, errContent
	}
	data := drop.Data
	format, ok := data.Preferred(dropui.Destination().Formats...)
	if !ok {
		return clip.Snapshot{}, errContent
	}
	if format == transfer.FileList {
		return files(ctx, data)
	}
	// A single snapshot cannot represent unrelated items as alternative formats.
	if len(data.Items()) != 1 {
		return clip.Snapshot{}, errContent
	}
	b, err := data.Read(format)
	if err != nil || len(b) == 0 || len(b) > 64<<20 {
		return clip.Snapshot{}, errContent
	}
	if format == transfer.Text && !utf8.Valid(b) {
		return clip.Snapshot{}, errContent
	}
	return clip.Snapshot{Parts: []clip.Part{{Format: string(format), Data: b}}}, nil
}

func files(ctx context.Context, data transfer.Data) (clip.Snapshot, error) {
	var out clip.Snapshot
	seen := make(map[string]bool)
	for _, item := range data.Items() {
		// Files() also understands URI lists and skips malformed entries. Require
		// an explicit file offer for every item and never send a partial selection.
		b, err := item.Read(transfer.FileList)
		if err != nil {
			return clip.Snapshot{}, errContent
		}
		paths, err := transfer.New(item).Files()
		if err != nil || len(paths) == 0 || len(paths) != 1+bytes.Count(bytes.TrimRight(b, "\r\n"), []byte("\n")) {
			return clip.Snapshot{}, errContent
		}
		for _, path := range paths {
			if ctx.Err() != nil || !filepath.IsAbs(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
				return clip.Snapshot{}, errContent
			}
			path = filepath.Clean(path)
			if seen[path] {
				continue
			}
			seen[path] = true
			st, err := os.Lstat(path)
			if err != nil || (!st.Mode().IsRegular() && !st.IsDir()) {
				return clip.Snapshot{}, errContent
			}
			f := clip.File{Name: st.Name(), Path: path, Directory: st.IsDir()}
			if !f.Directory {
				f.Size = st.Size()
			}
			out.Files = append(out.Files, f)
		}
	}
	if len(out.Files) == 0 {
		return clip.Snapshot{}, errContent
	}
	return out, nil
}
