package clipboardintegration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

var (
	ErrPlain     = errors.New("clipboard: no plain-text representation")
	ErrClipboard = errors.New("clipboard changed")
)

// TrackedBoard records successful writes by the real IPC adapter. It does not
// own content retention and never writes outside the adapter protocol.
type TrackedBoard struct {
	board       Board
	mu          sync.Mutex
	serial      uint64
	mark        string
	generation  string
	fingerprint string
}

func NewTrackedBoard(b Board) *TrackedBoard          { return &TrackedBoard{board: b} }
func (b *TrackedBoard) Read() (clip.Snapshot, error) { return b.board.Read() }
func (b *TrackedBoard) ReadForCapture() (clip.Snapshot, string, error) {
	return readForCapture(b.board)
}

func (b *TrackedBoard) SupportsOriginalImages() bool    { return supportsOriginalImages(b.board) }
func (b *TrackedBoard) SupportsOriginalImageRead() bool { return supportsOriginalImageRead(b.board) }

func (b *TrackedBoard) HasCopyID() bool {
	native, ok := b.board.(copyIdentity)
	return ok && native.HasCopyID()
}

func (b *TrackedBoard) ClipboardGeneration() string {
	if source, ok := b.board.(interface{ ClipboardGeneration() string }); ok {
		return source.ClipboardGeneration()
	}
	return ""
}

func (b *TrackedBoard) ClipboardChanges(ctx context.Context) <-chan struct{} {
	if source, ok := b.board.(interface {
		ClipboardChanges(context.Context) <-chan struct{}
	}); ok {
		return source.ClipboardChanges(ctx)
	}
	return nil
}

func (b *TrackedBoard) ReadFileImage(copyID string) []byte {
	if source, ok := b.board.(interface{ ReadFileImage(string) []byte }); ok {
		return source.ReadFileImage(copyID)
	}
	return nil
}
func (b *TrackedBoard) Write(s clip.Snapshot) error {
	_, err := b.WriteWithCopyID(s, "")
	return err
}

func (b *TrackedBoard) WriteWithCopyID(s clip.Snapshot, expected string) (string, error) {
	id, err := writeBoard(b.board, s, expected)
	return b.trackWrite(s, id, err)
}

// Windows must check the original sequence under the native clipboard lock.
func retryWrite(ctx context.Context, b Board, s clip.Snapshot, expected string) (string, error) {
	if guarded, ok := b.(interface {
		RetryWrite(context.Context, clip.Snapshot, string) (string, error)
	}); ok {
		return guarded.RetryWrite(ctx, s, expected)
	}
	return writeBoard(b, s, expected)
}

func (b *TrackedBoard) RetryWrite(ctx context.Context, s clip.Snapshot, expected string) (string, error) {
	id, err := retryWrite(ctx, b.board, s, expected)
	return b.trackWrite(s, id, err)
}

func (b *TrackedBoard) trackWrite(s clip.Snapshot, copyID string, err error) (string, error) {
	if err != nil {
		return copyID, err
	}
	b.mu.Lock()
	b.serial++
	b.generation = copyID
	if b.generation == "" {
		b.generation = b.ClipboardGeneration()
	}
	b.fingerprint = clipboardMark(s)
	b.mark = ""
	if b.fingerprint != "" {
		b.mark = fmt.Sprintf("%d:%s", b.serial, b.fingerprint)
	}
	b.mu.Unlock()
	return copyID, nil
}
func (b *TrackedBoard) Apply(ctx context.Context, client *api.Client, id string, plain bool, applyPlain func(context.Context, string, string) error) (string, error) {
	return b.applyWithOptions(ctx, client, id, plain, false, applyPlain, nil)
}

func (b *TrackedBoard) ApplyLocalOnly(ctx context.Context, client *api.Client, id string, plain bool, applyPlain func(context.Context, string, string) error, applyLocal func(context.Context, string) error) (string, error) {
	return b.applyWithOptions(ctx, client, id, plain, true, applyPlain, applyLocal)
}

func (b *TrackedBoard) applyWithOptions(ctx context.Context, client *api.Client, id string, plain, localOnly bool, applyPlain func(context.Context, string, string) error, applyLocal func(context.Context, string) error) (string, error) {
	if localOnly && plain {
		return "", &api.Error{Status: 400, Reason: "invalid_argument", Message: "local_only cannot be combined with plain"}
	}
	b.mu.Lock()
	before := b.serial
	b.mu.Unlock()
	requestBytes := [16]byte{}
	if _, err := rand.Read(requestBytes[:]); err != nil {
		return "", err
	}
	request := "quick-" + hex.EncodeToString(requestBytes[:])
	switch {
	case localOnly:
		if applyLocal == nil {
			return "", ErrClipboard
		}
		if err := applyLocal(ctx, id); err != nil {
			return "", err
		}
	case plain:
		if err := applyPlain(ctx, request, id); err != nil {
			if api.ReasonOf(err) == "plain" {
				return "", ErrPlain
			}
			return "", err
		}
	default:
		if _, err := client.RestoreHistory(ctx, id, request); err != nil {
			return "", err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.serial != before+1 || b.mark == "" {
		return "", ErrClipboard
	}
	return b.mark, nil
}
func (b *TrackedBoard) Matches(mark string) bool {
	if mark == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mark != mark {
		return false
	}
	if b.generation != "" {
		if b.ClipboardGeneration() != b.generation {
			return false
		}
		if probe, ok := b.board.(interface{ ClipboardAvailable() bool }); ok && !probe.ClipboardAvailable() {
			return false
		}
		return b.ClipboardGeneration() == b.generation
	}
	s, marker, err := b.ReadForCapture()
	defer s.ReleaseOriginalImages()
	return err == nil && marker == "" && clipboardMark(s) == b.fingerprint
}

// Paste ownership includes the native generation and local file paths.
// The observation key alone cannot identify a same-name replacement.
func clipboardMark(s clip.Snapshot) string {
	if s.Empty() {
		return ""
	}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d:%s:%s", len(s.CopyID), s.CopyID, s.ObservationHash())
	files := slices.Clone(s.Files)
	slices.SortFunc(files, func(a, b clip.File) int {
		if a.Path < b.Path {
			return -1
		}
		if a.Path > b.Path {
			return 1
		}
		return 0
	})
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "%d:%s", len(f.Path), f.Path)
	}
	return hex.EncodeToString(h.Sum(nil))
}
