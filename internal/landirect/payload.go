package landirect

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api/directory"
)

const (
	ChunkSize          = 4 << 20
	SmallFileThreshold = ChunkSize
	ParallelChunks     = 4
	BufferSize         = 512 << 10

	manifestPageSize    = 1000
	maxManifestPage     = 9 << 20
	maxBatchFiles       = 256
	maxBatchBytes       = 16 << 20
	verifiedBytesHeader = "X-Unic-Verified-Bytes"
	chunkHashHeader     = "X-Chunk-Blake3"
	streamErrHeader     = "X-Unic-Error"
	sourceChanged       = "source_changed"
)

var (
	ErrDiskFull       = errors.New("insufficient receive disk space")
	ErrSourceChanged  = errors.New("LAN direct source changed")
	ErrInvalidPayload = errors.New("invalid LAN direct payload")
	ErrUnavailable    = errors.New("LAN direct payload unavailable")
	errHashMismatch   = errors.New("LAN direct checksum mismatch")
)

// Entry names a validated relative path with a top-level root component.
type Entry struct {
	ID        uint32 `json:"file_id"`
	Path      string `json:"rel_path"`
	Size      int64  `json:"size"`
	MtimeNS   int64  `json:"mtime_ns"`
	Mode      uint32 `json:"mode"`
	Directory bool   `json:"is_dir"`
}

type ReadAtCloser interface {
	io.ReaderAt
	io.Closer
}

// Source carries a stable listing and access to its regular files.
type Source struct {
	Entries []Entry
	Open    func(context.Context, uint32) (ReadAtCloser, error)
	Verify  func(context.Context, uint32) error
	// VerifiedProgress reports cumulative bytes validated by the receiver.
	VerifiedProgress func(int64)
	// Activity reports a completed chunk or file body, including retransmissions.
	Activity func()
}

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type Destination struct {
	PeerID        string
	Dir           string
	StateDir      string
	Identity      os.FileInfo // optional expected inbox identity
	BeforePublish func() error
	Revalidate    bool // A fresh control grant can reuse the same logical transfer ID.
	TotalBytes    int64
	FileCount     int // regular files only
	EntryCount    int // directories and regular files; zero when unspecified
}

type ReceivedRoot struct {
	Path      string
	Name      string
	Directory bool
}

type manifestPage struct {
	Entries    []Entry `json:"entries"`
	NextCursor int     `json:"next_cursor,omitempty"`
}

type manifestIndex struct {
	paths   map[string]Entry
	entries map[uint32]Entry
	files   int
	bytes   int64
}

func newManifestIndex() *manifestIndex {
	return &manifestIndex{paths: make(map[string]Entry), entries: make(map[uint32]Entry)}
}

func (m *manifestIndex) add(entry Entry) error {
	if entry.ID == 0 || entry.Size < 0 || len(entry.Path) > 4096 || (entry.Directory && entry.Size != 0) {
		return ErrInvalidPayload
	}
	parts := strings.Split(entry.Path, "/")
	if len(parts) > directory.MaxDepth {
		return ErrInvalidPayload
	}
	for _, p := range parts {
		if !directory.ValidName(p) {
			return ErrInvalidPayload
		}
	}
	if strings.HasPrefix(directory.Key(parts[0]), partPrefix) {
		return ErrInvalidPayload
	}
	normPath := directory.Key(entry.Path)
	if _, ok := m.paths[normPath]; ok {
		return ErrInvalidPayload
	}
	if _, ok := m.entries[entry.ID]; ok {
		return ErrInvalidPayload
	}
	if parent, _, hasParent := strings.CutLast(entry.Path, "/"); hasParent {
		known := m.paths[directory.Key(parent)]
		if !known.Directory || known.Path != parent {
			return ErrInvalidPayload
		}
	}
	m.paths[normPath] = entry
	m.entries[entry.ID] = entry
	if !entry.Directory {
		const maxBytes = int64(1<<63 - 1)
		if entry.Size > maxBytes-m.bytes {
			return ErrInvalidPayload
		}
		m.bytes += entry.Size
		m.files++
	}
	return nil
}

func indexedEntries(input []Entry) ([]Entry, *manifestIndex, error) {
	entries := slices.Clone(input)
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	index := newManifestIndex()
	for _, entry := range entries {
		if err := index.add(entry); err != nil {
			return nil, nil, err
		}
	}
	if len(entries) == 0 {
		return nil, nil, ErrInvalidPayload
	}
	return entries, index, nil
}

func validTransferID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func endpointPrefix(id string) string { return "/v1/transfers/" + id }

func chunkCount(size int64) int64 {
	if size == 0 {
		return 1 // A completed empty file still has a BLAKE3 hash.
	}
	return (size-1)/ChunkSize + 1
}

func chunkBounds(size, chunk int64) (offset, length int64) {
	offset = chunk * ChunkSize
	return offset, min(ChunkSize, size-offset)
}
