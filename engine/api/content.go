package api

import (
	"io"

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
