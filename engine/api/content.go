package api

import (
	"context"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/sourceapp"
)

// PartKind tells an in-memory representation from a file.
type PartKind string

const (
	PartRepresentation PartKind = "representation"
	PartFile           PartKind = "file"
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
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	ID                ContentID              `json:"id"`
	Parts             []PartDescriptor       `json:"parts"`
	TotalSize         int64                  `json:"total_size"`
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

// FolderEntry is one direct child of a listed folder.
type FolderEntry struct {
	Name      string
	Directory bool
	Size      int64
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

// ReceivedContent is content that arrived from a paired device. It is listed
// for a limited time and count; it is not a history and does not survive a
// restart. Read it through RetainContent and ReadContent.
type ReceivedContent struct {
	ReceiptID ReceiptID         `json:"receipt_id"`
	Content   ContentDescriptor `json:"content"`
	PeerID    DeviceID          `json:"peer_id,omitempty"` // empty for external channels
	// ChannelID is set instead of PeerID when the content came from an
	// external channel; AutoApply then says the host should write it to the
	// clipboard right away (the channel's setting when it arrived).
	ChannelID    string       `json:"channel_id,omitempty"`
	AutoApply    bool         `json:"auto_apply,omitempty"`
	ReceivedAtMs int64        `json:"received_at_ms"`
	ExpiresAtMs  int64        `json:"expires_at_ms"`
	ApplyState   ApplyState   `json:"apply_state"`
	DeliveryMode DeliveryMode `json:"delivery_mode"`
	SendSeq      uint64       `json:"send_seq,omitempty"` // zero for unsequenced peers
	SendIntent   string       `json:"send_intent,omitempty"`
	// AutoApplySuperseded blocks automatic writes while keeping manual use available.
	AutoApplySuperseded bool `json:"auto_apply_superseded,omitempty"`
	// HistoryID links the persisted record; empty when persist was off. The
	// record may be gone already, so GetItem can return not_found.
	HistoryID HistoryID `json:"history_id,omitempty"`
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

// FileInput is a file. Give exactly one of Reader (the bytes are copied into
// storage the engine owns) or Source (the file stays where it is).
type FileInput struct {
	Name   string // display name; never used as a path
	MIME   string // default application/octet-stream
	Size   int64  // exact size; may be 0
	Reader io.Reader
	Source FileSource
}

// ContentInput is one clipboard item: alternative representations and files.
type ContentInput struct {
	SourceApplication *sourceapp.Application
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

type DirectoryEntry struct {
	Path      string
	Directory bool
	Size      int64
	Source    FileSource
}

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

// FolderLister is implemented by a host directory source that can list one
// level of the live folder. It never recurses.
type FolderLister interface {
	ListFolder(ctx context.Context, limit int) (entries []FolderEntry, truncated bool, err error)
}

// LANDirectDestination belongs to the host. Adopt receives only completed
// roots published under Directory and returns host-owned persistent references.
type LANDirectDestination struct {
	Directory string
	Identity  os.FileInfo // expected destination identity, when the host can verify it
	Adopt     func(path string, directory bool) (PersistentFileSource, error)
}

// ReceivedDirectory is a verified complete tree offered to a custom host store.
// OpenFile readers are valid only during StoreReceivedDirectory.
type ReceivedDirectory struct {
	Manifest directory.Manifest
	OpenFile func(int) (io.ReadCloser, error)
}
