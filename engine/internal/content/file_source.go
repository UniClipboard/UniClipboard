package content

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

// A probe and a streaming read hold the same kind of temporary source.
// Keep even a partially opened handle until the owning operation closes it.
type DirectoryFile struct{ Reader io.ReadCloser }

func (f *DirectoryFile) Open(ctx context.Context, src FileSource, expected *FileMeta) (FileMeta, error) {
	r, meta, err := src.Open(ctx)
	f.Reader = r
	if err == nil && (r == nil || expected != nil && meta != *expected) {
		err = fault.New(fault.SourceChanged, "source changed during preparation")
	}
	return meta, err
}

func (f *DirectoryFile) Close() {
	if f.Reader != nil {
		_ = f.Reader.Close()
		f.Reader = nil
	}
}

func DirectoryFileMeta(ctx context.Context, src FileSource, expected *FileMeta) (FileMeta, error) {
	var file DirectoryFile
	defer file.Close()
	return file.Open(ctx, src, expected)
}
