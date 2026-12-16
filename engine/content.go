package engine

import (
	"context"
	"io"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// ContentReader streams the bytes of one part. Close it.
type ContentReader content.Reader

// MimeDirectory identifies a structured directory manifest.
const MimeDirectory = directory.MIME

// ImportContent stores content so it can be sent. Original encoded image
// representations are stored in private files. Other representations are copied into memory.
// Files are copied (Reader) or kept where they are (Source). It returns a lease
// the caller must release. On any error nothing is left behind.
func (e *Engine) ImportContent(ctx context.Context, in api.ContentInput) (api.ContentHandle, error) {
	result, err := e.sub.ImportContent(ctx, adaptContentSources(in))
	return result, publicError(err)
}

// RetainContent gives the caller a new lease on content that still exists, for
// example one held by the received list.
func (e *Engine) RetainContent(ctx context.Context, id api.ContentID) (api.ContentHandle, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (api.ContentHandle, error) {
		result, err := e.cs.Retain(id)
		return result, err
	})
}

// ReleaseContent gives up one lease. It is idempotent per lease. Content is
// deleted when nothing references it any more; transfers and open readers keep
// it alive until they finish.
func (e *Engine) ReleaseContent(ctx context.Context, lease api.LeaseID) error {
	return e.admitErr(ctx, lifecycle.AdmitLeaseRelease, func() error {
		return e.cs.Release(lease)
	})
}

func (r *ContentReader) Read(p []byte) (int, error) {
	result, err := (*content.Reader)(r).Read(p)
	return result, publicError(err)
}

// Close releases the reader's hold on the content. It is idempotent.
func (r *ContentReader) Close() error {
	return publicError((*content.Reader)(r).Close())
}

// ReadContent opens one part of leased content for reading. The reader holds
// its own reference, so releasing the lease does not cut a read short. For a
// referenced file the host's file is opened again and checked against what it
// was at import (source_changed if it differs).
func (e *Engine) ReadContent(ctx context.Context, lease api.LeaseID, part api.PartID) (*ContentReader, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (*ContentReader, error) {
		result, err := e.cs.Read(ctx, lease, part)
		return (*ContentReader)(result), err
	})
}

// LocalFilePath returns the absolute path of a part the engine stores itself
// (a received file), so a host can hand it to the system without copying. The
// path is valid while the lease is held; it is host-local data and never
// appears in a DTO, event or log. Referenced files and in-memory parts return
// unsupported: the host already has the former, and reads the latter.
func (e *Engine) LocalFilePath(ctx context.Context, lease api.LeaseID, part api.PartID) (string, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (string, error) {
		path, err := e.cs.LocalFilePath(lease, part)
		if err != nil {
			return "", err
		}
		return path, nil
	})
}

// FileReference returns the opaque host reference after checking the source.
// Only the host may interpret this explicit, lease-protected value as a URI or path.
func (e *Engine) FileReference(ctx context.Context, lease api.LeaseID, part api.PartID) (string, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (string, error) {
		ref, err := e.cs.FileReference(ctx, lease, part)
		if err != nil {
			return "", err
		}
		return ref, nil
	})
}

// DirectoryReferences returns only opaque host roots through an explicit lease call.
func (e *Engine) DirectoryReferences(ctx context.Context, l api.LeaseID) ([]string, error) {
	result, err := e.cs.DirectoryReferences(ctx, l)
	return result, publicError(err)
}

// ListHistoryFolder lists the direct children of a directory-reference record
// as they are now. The read is bounded by limit and never follows links.
func (e *Engine) ListHistoryFolder(ctx context.Context, id api.HistoryID, limit int) ([]api.FolderEntry, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, false, publicError(gerr)
	}
	defer release()
	result, extra, err := e.hist.ListFolder(ctx, string(id), limit)
	return result, extra, publicError(err)
}

// DirectoryPaths materializes a leased immutable tree for a platform clipboard.
// Hard links reuse retained payload bytes; cross-filesystem copies are charged.
func (e *Engine) DirectoryPaths(ctx context.Context, lease api.LeaseID) ([]string, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]string, error) {
		return e.cs.Paths(ctx, lease, e.dataDir, e.maint.Evict)
	})
}

func (e *Engine) GetFileCacheState(ctx context.Context) (api.FileCacheState, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.FileCacheState, error) {
		return e.cs.Cache.State(), nil
	})
}

// ReconcileClipboardFiles pins only default-cache paths currently on the clipboard.
// A host must call this after each successful clipboard read, before reporting its observation.
func (e *Engine) ReconcileClipboardFiles(ctx context.Context, paths []string) error {
	return publicError(e.maint.ReconcileClipboardFiles(ctx, paths))
}

// Keep the validated file list stable across host reader callbacks.
func adaptContentSources(in api.ContentInput) api.ContentInput {
	in.Files = slices.Clone(in.Files)
	for i := range in.Files {
		in.Files[i].Source = hostSource(in.Files[i].Source)
	}
	return in
}

func adaptDirectorySources(list api.DirectoryListing) api.DirectoryListing {
	list.Entries = slices.Clone(list.Entries)
	for i := range list.Entries {
		list.Entries[i].Source = hostSource(list.Entries[i].Source)
	}
	return list
}

// Hosts can supply any combination of file capabilities. Preserve the
// interfaces they actually implement, including optional folder listing.
type fileSource struct{ api.FileSource }

func (s fileSource) Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error) {
	r, m, err := s.FileSource.Open(ctx)
	return r, m, internalError(err)
}

type persistent struct {
	fileSource
	ref func() string
}

func (p persistent) PersistentRef() string { return p.ref() }

type folder struct{ api.FolderLister }

func (s folder) ListFolder(ctx context.Context, limit int) ([]api.FolderEntry, bool, error) {
	entries, truncated, err := s.FolderLister.ListFolder(ctx, limit)
	return entries, truncated, internalError(err)
}

type directorySource struct {
	persistent
	read func(context.Context) (api.DirectoryListing, error)
}

func (d directorySource) ReadDirectory(ctx context.Context) (api.DirectoryListing, error) {
	entries, err := d.read(ctx)
	return adaptDirectorySources(entries), internalError(err)
}

type lanDirectory struct {
	directorySource
	local func(context.Context) (api.DirectoryListing, error)
}

func (d lanDirectory) ReadLANDirectory(ctx context.Context) (api.DirectoryListing, error) {
	entries, err := d.local(ctx)
	return adaptDirectorySources(entries), internalError(err)
}

func hostSource(src api.FileSource) api.FileSource {
	if src == nil {
		return nil
	}
	if p, ok := src.(api.PersistentFileSource); ok {
		return hostPersistent(p)
	}
	f := fileSource{src}
	if list, ok := src.(api.FolderLister); ok {
		return struct {
			fileSource
			folder
		}{f, folder{list}}
	}
	return f
}

func hostPersistent(src api.PersistentFileSource) api.PersistentFileSource {
	if src == nil {
		return nil
	}
	p := persistent{fileSource{src}, src.PersistentRef}
	f, canList := src.(api.FolderLister)
	switch d := src.(type) {
	case api.LANDirectorySource:
		lan := lanDirectory{directorySource{p, d.ReadDirectory}, d.ReadLANDirectory}
		if canList {
			return struct {
				lanDirectory
				folder
			}{lan, folder{f}}
		}
		return lan
	case api.DirectorySource:
		dir := directorySource{p, d.ReadDirectory}
		if canList {
			return struct {
				directorySource
				folder
			}{dir, folder{f}}
		}
		return dir
	default:
		if canList {
			return struct {
				persistent
				folder
			}{p, folder{f}}
		}
		return p
	}
}
