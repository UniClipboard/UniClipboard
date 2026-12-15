package content

import (
	"context"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/sourceapp"
)

func CloneDescriptor(d api.ContentDescriptor) api.ContentDescriptor {
	d.SourceApplication = d.SourceApplication.Clone()
	d.Parts = append([]api.PartDescriptor{}, d.Parts...)
	return d
}

// FileSource lets the host keep a file where it is. The engine never learns a
// path or URI: it calls Open whenever it needs the bytes. Open may be called
// from any goroutine and more than once.
type FileSource interface {
	Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error)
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

// Input is one clipboard item: alternative representations and files.
type Input struct {
	SourceApplication *SourceApplication
	ObservationKey    string // local copy-action marker; never transmitted
	Representations   []api.RepresentationInput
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
