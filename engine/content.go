package engine

import (
	"context"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine/internal/content"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/sourceapp"
)

// ContentReader streams the bytes of one part. Close it.
type ContentReader content.Reader

// ContentID identifies stored content. LeaseID names a holder's claim.
// PartID identifies a part within that content. All three are opaque.
type (
	ContentID string
	LeaseID   string
	PartID    string
)

// PartKind tells an in-memory representation from a file.
type PartKind string

const (
	PartRepresentation = PartKind(content.PartRepresentation)
	PartFile           = PartKind(content.PartFile)
)

// PartDescriptor describes one part. It carries no bytes and no path.
type PartDescriptor struct {
	ID   PartID   `json:"id"`
	Kind PartKind `json:"kind"`
	MIME string   `json:"mime"`
	Name string   `json:"name,omitempty"` // files: display name only
	Size int64    `json:"size"`
	// Referenced is true for a file the host keeps: the engine opens it again
	// when it needs the bytes and fails with source_changed if it changed.
	Referenced bool `json:"referenced,omitempty"`
}

// ContentDescriptor describes stored content.
type ContentDescriptor struct {
	SourceApplication *SourceApplication `json:"source_application,omitempty"`
	ID                ContentID          `json:"id"`
	Parts             []PartDescriptor   `json:"parts"`
	TotalSize         int64              `json:"total_size"`
}

// ContentHandle is what an import returns: the content and the caller's lease
// on it. Release the lease when done.
type ContentHandle struct {
	Content ContentDescriptor `json:"content"`
	LeaseID LeaseID           `json:"lease_id"`
}

// FileMeta is what a FileSource reports about its file.
type FileMeta struct {
	Size int64
	// Version is an opaque change marker (a modification time, an etag). If it
	// differs from the value seen at import, the file is treated as changed.
	Version string
}

// FileSource lets the host keep a file where it is. The engine never learns a
// path or URI: it calls Open whenever it needs the bytes. Open may be called
// from any goroutine and more than once.
type FileSource interface {
	Open(ctx context.Context) (io.ReadCloser, FileMeta, error)
}

// PersistentFileSource is implemented by a FileSource whose file can be found
// again after a restart. History then stores only the opaque reference (the
// desktop uses the absolute path) with the size and Version seen at commit,
// and never copies the file. The engine gives the reference back to
// Options.ResolveFileRef; it is a secret like a path and never leaves the
// database, a DTO, an event or a log.
type PersistentFileSource interface {
	FileSource
	PersistentRef() string
}

// ReceivedFile supplies a host with one complete received file, not a path.
// Reader is valid only until Options.StoreReceivedFile returns. The host must
// consume exactly Size bytes before returning a readable PersistentFileSource.
type ReceivedFile struct {
	Name   string
	MIME   string
	Size   int64
	Reader io.Reader
}

// RepresentationInput supplies one encoded form of the content.
type RepresentationInput struct {
	MIME   string
	Size   int64 // exact number of bytes Reader yields; must be > 0
	Reader io.Reader
}

// FileInput is a file. Give exactly one of Reader (the bytes are copied into
// storage the engine owns) or Source (the file stays where it is).
type FileInput struct {
	Name   string // display name; never used as a path
	MIME   string // default application/octet-stream
	Size   int64  // exact size; may be 0
	Reader io.Reader
	Source FileSource
}

// SourceApplication is portable application provenance supplied by the host.
type SourceApplication = sourceapp.Application

// ContentInput is one clipboard item: alternative representations and files.
type ContentInput struct {
	SourceApplication *SourceApplication
	ObservationKey    string // local copy-action marker; never transmitted
	Representations   []RepresentationInput
	Files             []FileInput
	// FileImagePNG is a clipboard-supplied image alternative for a single
	// file. It is retained for eligible external-channel sync and excluded from history.
	FileImagePNG []byte
}

// DirectorySource supplies a selected directory without exposing host paths.
// ReadDirectory returns an operation-local listing and verification callback.
// Open returns identity metadata and an empty stream.
type DirectorySource interface {
	PersistentFileSource
	ReadDirectory(context.Context) (DirectoryListing, error)
}

// LANDirectorySource exposes the same verified listing without the clipboard
// wire's entry-count cap. The host still rejects unsafe paths and file types.
type LANDirectorySource interface {
	DirectorySource
	ReadLANDirectory(context.Context) (DirectoryListing, error)
}

// LANDirectDestination belongs to the host. Adopt receives only completed
// roots published under Directory and returns host-owned persistent references.
type LANDirectDestination struct {
	Directory string
	Identity  os.FileInfo // expected destination identity, when the host can verify it
	Adopt     func(path string, directory bool) (PersistentFileSource, error)
}

type DirectoryEntry struct {
	Path      string
	Directory bool
	Size      int64
	Source    FileSource
}

// ReceivedDirectory is a verified complete tree offered to a custom host store.
// OpenFile readers are valid only during StoreReceivedDirectory.
type ReceivedDirectory struct {
	Manifest DirectoryManifest
	OpenFile func(int) (io.ReadCloser, error)
}

type DirectoryManifest = directory.Manifest

type DirectoryRoot = directory.Root

type DirectoryManifestEntry = directory.Entry

// StoredDirectory contains private root references interpreted only by the host.
type StoredDirectory struct {
	Files []PersistentFileSource
	Roots []string
}

// DirectoryListing belongs to one preparation and is safe from other sends.
type DirectoryListing struct {
	Entries []DirectoryEntry
	Verify  func(context.Context) error
}

const (
	MimeDirectory = content.MimeDirectory
)

// FolderEntry is one direct child of a listed folder.
type FolderEntry struct {
	Name      string
	Directory bool
	Size      int64
}

// FolderLister is implemented by a host directory source that can list one
// level of the live folder. It never recurses.
type FolderLister interface {
	ListFolder(ctx context.Context, limit int) (entries []FolderEntry, truncated bool, err error)
}

// FileCacheState contains no paths or filenames. Custom received files are outside this ledger.
type FileCacheState struct {
	Scope         string           `json:"scope"`
	StoredBytes   int64            `json:"stored_bytes"`
	ReservedBytes int64            `json:"reserved_bytes"`
	Files         []CacheFileState `json:"files"`
}

type CacheFileState struct {
	ID          string `json:"id"`
	Size        int64  `json:"size"`
	CompletedMs int64  `json:"completed_ms"`
	Available   bool   `json:"available"`
	Held        bool   `json:"held"`
}

// ImportContent stores content so it can be sent. Original encoded image
// representations are stored in private files. Other representations are copied into memory.
// Files are copied (Reader) or kept where they are (Source). It returns a lease
// the caller must release. On any error nothing is left behind.
func (e *Engine) ImportContent(ctx context.Context, in ContentInput) (ContentHandle, error) {
	result, err := e.instance().ImportContent(ctx, inContentInput(in))
	return outContentHandle(result), publicError(err)
}

// RetainContent gives the caller a new lease on content that still exists, for
// example one held by the received list.
func (e *Engine) RetainContent(ctx context.Context, id ContentID) (ContentHandle, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ContentHandle{}, publicError(gerr)
	}
	defer release()
	result, err := e.cs.Retain(content.ID(id))
	return outContentHandle(result), publicError(err)
}

// ReleaseContent gives up one lease. It is idempotent per lease. Content is
// deleted when nothing references it any more; transfers and open readers keep
// it alive until they finish.
func (e *Engine) ReleaseContent(ctx context.Context, lease LeaseID) error {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitLeaseRelease)
	if gerr != nil {
		return publicError(gerr)
	}
	defer release()
	return publicError(e.cs.Release(content.LeaseID(lease)))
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
func (e *Engine) ReadContent(ctx context.Context, lease LeaseID, part PartID) (*ContentReader, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	result, err := e.cs.Read(ctx, content.LeaseID(lease), content.PartID(part))
	return (*ContentReader)(result), publicError(err)
}

// LocalFilePath returns the absolute path of a part the engine stores itself
// (a received file), so a host can hand it to the system without copying. The
// path is valid while the lease is held; it is host-local data and never
// appears in a DTO, event or log. Referenced files and in-memory parts return
// unsupported: the host already has the former, and reads the latter.
func (e *Engine) LocalFilePath(ctx context.Context, lease LeaseID, part PartID) (string, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", publicError(gerr)
	}
	defer release()
	result, err := e.cs.LocalFilePath(content.LeaseID(lease), content.PartID(part))
	return result, publicError(err)
}

// FileReference returns the opaque host reference after checking the source.
// Only the host may interpret this explicit, lease-protected value as a URI or path.
func (e *Engine) FileReference(ctx context.Context, lease LeaseID, part PartID) (string, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", publicError(gerr)
	}
	defer release()
	result, err := e.cs.FileReference(ctx, content.LeaseID(lease), content.PartID(part))
	return result, publicError(err)
}

// DirectoryReferences returns only opaque host roots through an explicit lease call.
func (e *Engine) DirectoryReferences(ctx context.Context, l LeaseID) ([]string, error) {
	result, err := e.cs.DirectoryReferences(ctx, content.LeaseID(l))
	return result, publicError(err)
}

// ListHistoryFolder lists the direct children of a directory-reference record
// as they are now. The read is bounded by limit and never follows links.
func (e *Engine) ListHistoryFolder(ctx context.Context, id HistoryID, limit int) ([]FolderEntry, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, false, publicError(gerr)
	}
	defer release()
	result, extra, err := e.hist.ListFolder(ctx, string(id), limit)
	return convertList(result, func(v content.FolderEntry) FolderEntry { return FolderEntry(v) }), extra, publicError(err)
}

// DirectoryPaths materializes a leased immutable tree for a platform clipboard.
// Hard links reuse retained payload bytes; cross-filesystem copies are charged.
func (e *Engine) DirectoryPaths(ctx context.Context, lease LeaseID) ([]string, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	result, err := e.cs.Paths(ctx, content.LeaseID(lease), e.node.DataDir(), e.node.EvictHistory)
	return result, publicError(err)
}

func (e *Engine) GetFileCacheState(ctx context.Context) (FileCacheState, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return FileCacheState{}, publicError(gerr)
	}
	defer release()
	return outFileCacheState(e.cs.Cache.State()), nil
}

// ReconcileClipboardFiles pins only default-cache paths currently on the clipboard.
// A host must call this after each successful clipboard read, before reporting its observation.
func (e *Engine) ReconcileClipboardFiles(ctx context.Context, paths []string) error {
	return publicError(e.instance().ReconcileClipboardFiles(ctx, paths))
}

func inContentInput(v ContentInput) content.Input {
	return content.Input{
		SourceApplication: v.SourceApplication,
		ObservationKey:    v.ObservationKey,
		Representations:   convertList(v.Representations, func(v RepresentationInput) content.RepresentationInput { return content.RepresentationInput(v) }),
		Files:             convertList(v.Files, inFileInput),
		FileImagePNG:      v.FileImagePNG,
	}
}

func inDirectoryEntry(v DirectoryEntry) content.DirectoryEntry {
	return content.DirectoryEntry{Path: v.Path, Directory: v.Directory, Size: v.Size, Source: hostSource(v.Source)}
}

func inDirectoryListing(v DirectoryListing) content.DirectoryListing {
	return content.DirectoryListing{Entries: convertList(v.Entries, inDirectoryEntry), Verify: v.Verify}
}

func inFileInput(v FileInput) content.FileInput {
	return content.FileInput{
		Name:   v.Name,
		MIME:   v.MIME,
		Size:   v.Size,
		Reader: v.Reader,
		Source: hostSource(v.Source),
	}
}

func inStoredDirectory(v StoredDirectory) content.StoredDirectory {
	return content.StoredDirectory{Files: convertList(v.Files, hostPersistent), Roots: v.Roots}
}

func outContentDescriptor(v content.Descriptor) ContentDescriptor {
	return ContentDescriptor{SourceApplication: v.SourceApplication, ID: ContentID(v.ID), Parts: convertList(v.Parts, outPartDescriptor), TotalSize: v.TotalSize}
}

func outContentHandle(v content.Handle) ContentHandle {
	return ContentHandle{Content: outContentDescriptor(v.Content), LeaseID: LeaseID(v.LeaseID)}
}

func outFileCacheState(v content.CacheState) FileCacheState {
	return FileCacheState{Scope: v.Scope, StoredBytes: v.StoredBytes, ReservedBytes: v.ReservedBytes, Files: convertList(v.Files, func(v content.CacheFileState) CacheFileState { return CacheFileState(v) })}
}

func outPartDescriptor(v content.PartDescriptor) PartDescriptor {
	return PartDescriptor{
		ID:         PartID(v.ID),
		Kind:       PartKind(v.Kind),
		MIME:       v.MIME,
		Name:       v.Name,
		Size:       v.Size,
		Referenced: v.Referenced,
	}
}

// Hosts can supply any combination of file capabilities. Preserve the
// interfaces they actually implement, including optional folder listing.
type fileSource struct{ FileSource }

func (s fileSource) Open(ctx context.Context) (io.ReadCloser, content.FileMeta, error) {
	r, m, err := s.FileSource.Open(ctx)
	return r, content.FileMeta(m), internalError(err)
}

type persistent struct {
	fileSource
	ref func() string
}

func (p persistent) PersistentRef() string { return p.ref() }

type folder struct{ FolderLister }

func (s folder) ListFolder(ctx context.Context, limit int) ([]content.FolderEntry, bool, error) {
	entries, truncated, err := s.FolderLister.ListFolder(ctx, limit)
	return convertList(entries, func(v FolderEntry) content.FolderEntry { return content.FolderEntry(v) }), truncated, internalError(err)
}

type directorySource struct {
	persistent
	read func(context.Context) (DirectoryListing, error)
}

func (d directorySource) ReadDirectory(ctx context.Context) (content.DirectoryListing, error) {
	entries, err := d.read(ctx)
	return inDirectoryListing(entries), internalError(err)
}

type lanDirectory struct {
	directorySource
	local func(context.Context) (DirectoryListing, error)
}

func (d lanDirectory) ReadLANDirectory(ctx context.Context) (content.DirectoryListing, error) {
	entries, err := d.local(ctx)
	return inDirectoryListing(entries), internalError(err)
}

func hostSource(src FileSource) content.FileSource {
	if src == nil {
		return nil
	}
	if p, ok := src.(PersistentFileSource); ok {
		return hostPersistent(p)
	}
	f := fileSource{src}
	if list, ok := src.(FolderLister); ok {
		return struct {
			fileSource
			folder
		}{f, folder{list}}
	}
	return f
}

func hostPersistent(src PersistentFileSource) content.PersistentFileSource {
	if src == nil {
		return nil
	}
	p := persistent{fileSource{src}, src.PersistentRef}
	f, canList := src.(FolderLister)
	switch d := src.(type) {
	case LANDirectorySource:
		lan := lanDirectory{directorySource{p, d.ReadDirectory}, d.ReadLANDirectory}
		if canList {
			return struct {
				lanDirectory
				folder
			}{lan, folder{f}}
		}
		return lan
	case DirectorySource:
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

func destination(d LANDirectDestination) content.LANDirectDestination {
	dest := content.LANDirectDestination{Directory: d.Directory, Identity: d.Identity}
	if adopt := d.Adopt; adopt != nil {
		dest.Adopt = func(path string, dir bool) (content.PersistentFileSource, error) {
			src, err := adopt(path, dir)
			return hostPersistent(src), internalError(err)
		}
	}
	return dest
}
