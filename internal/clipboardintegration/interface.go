// Package clipboardintegration implements the host observation/apply state machine.
// It contains no graphical toolkit. Production desktop clients use an IPC Engine.
package clipboardintegration

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type Board interface {
	Read() (clip.Snapshot, error)
	Write(clip.Snapshot) error
}

// readForCapture honors a board's privacy markers on observation and write-back.
// A blocked read supplies the copy ID and marker without clipboard content.
func readForCapture(b Board) (clip.Snapshot, string, error) {
	if source, ok := b.(interface {
		ReadForCapture() (clip.Snapshot, string, error)
	}); ok {
		return source.ReadForCapture()
	}
	snapshot, err := b.Read()
	return snapshot, "", err
}

func supportsOriginalImages(b Board) bool {
	images, ok := b.(interface{ SupportsOriginalImages() bool })
	return ok && images.SupportsOriginalImages()
}

func supportsOriginalImageRead(b Board) bool {
	if images, ok := b.(interface{ SupportsOriginalImageRead() bool }); ok {
		return images.SupportsOriginalImageRead()
	}
	return supportsOriginalImages(b)
}

// A stable read identity does not imply support for conditional writes.
type copyIdentity interface{ HasCopyID() bool }

// copyIDBoard binds a native write to the generation returned by the platform.
// A nonempty generation also signals possible modification on write failure.
type copyIDBoard interface {
	WriteWithCopyID(clip.Snapshot, string) (string, error)
}

func writeBoard(b Board, s clip.Snapshot, expected string) (string, error) {
	if native, ok := b.(copyIDBoard); ok {
		return native.WriteWithCopyID(s, expected)
	}
	return "", b.Write(s)
}

type Engine interface {
	ImportContent(context.Context, engineapi.ContentInput) (engineapi.ContentHandle, error)
	RetainContent(context.Context, engineapi.ContentID) (engineapi.ContentHandle, error)
	ReleaseContent(context.Context, engineapi.LeaseID) error
	ReadContent(context.Context, engineapi.LeaseID, engineapi.PartID) (io.ReadCloser, error)
	LocalFilePath(context.Context, engineapi.LeaseID, engineapi.PartID) (string, error)
	FileReference(context.Context, engineapi.LeaseID, engineapi.PartID) (string, error)
	ObserveClipboard(context.Context, engineapi.Observation) (engineapi.ObservationResult, error)
	BeginApply(context.Context, engineapi.ApplyRequest) (engineapi.ApplyTicket, error)
	BeginApplyHistory(context.Context, engineapi.ApplyHistoryRequest) (engineapi.ApplyTicket, error)
	ReportApplyResult(context.Context, engineapi.ApplyResult) error
	ListReceived(context.Context) ([]engineapi.ReceivedContent, error)
	DismissReceived(context.Context, engineapi.ReceiptID) error
	ReconcileClipboardFiles(context.Context, []string) error
	SubmitClipboard(context.Context, api.AdapterSubmit) (engineapi.OperationID, error)
	SyncRestoredHistory(context.Context, engineapi.ApplyToken, engineapi.LeaseID) (engineapi.RestoreSyncResult, error)
}
type Local struct{ *engine.Engine }

// Embedded observers have no service event hub. Coalesce receipt changes
// and reconcile once after each subscription, including on resume.
func (l Local) receiptEvents(ctx context.Context) <-chan api.Event {
	changes := make(chan api.Event, 1)
	notify := func() {
		select {
		case changes <- api.Event{Kind: "received"}:
		default:
		}
	}
	go func() {
		defer close(changes)
		for ctx.Err() == nil {
			sub, err := l.SubscribeEvents(ctx)
			if err == nil {
				notify()
				for {
					ev, err := sub.Next(ctx)
					if err != nil {
						break
					}
					if ev.Kind == engineapi.EventReceived {
						notify()
					}
				}
				_ = sub.Close()
			}
			if !waitRetry(ctx, defaultRemoteRetryBase) {
				return
			}
		}
	}()
	return changes
}

func (l Local) ReadContent(ctx context.Context, a engineapi.LeaseID, b engineapi.PartID) (io.ReadCloser, error) {
	return l.Engine.ReadContent(ctx, a, b)
}

func (l Local) SubmitClipboard(ctx context.Context, req api.AdapterSubmit) (engineapi.OperationID, error) {
	if req.Origin != engineapi.OriginExplicit {
		return "", &engine.Error{Code: engineapi.CodeInvalidArgument, Message: "explicit origin required"}
	}
	return clipboardOperation(l.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: req.RequestID, LeaseID: req.LeaseID,
		BackendIDs: req.BackendIDs, DeviceIDs: req.DeviceIDs,
	}))
}

// clipboardOperation preserves the adapter's operation-only reply and error codes.
func clipboardOperation(result engine.SubmissionResult, err error) (engineapi.OperationID, error) {
	if err != nil {
		return "", err
	}
	switch result.SyncDisposition {
	case engineapi.SyncQueued:
		return result.OperationID, nil
	case engineapi.SyncNoTargets:
		return "", &engine.Error{Code: engineapi.CodeNoTargets, Message: "no paired device is connected"}
	case engineapi.SyncDisabled, engineapi.SyncPolicyFilter, engineapi.SyncNotRequested, engineapi.SyncNoBackend:
		return "", &engine.Error{Code: engineapi.CodeSyncDisabled, Message: "sync is disabled for this content"}
	case engineapi.SyncFailed:
		if result.SyncError != nil {
			return "", result.SyncError
		}
	}
	return "", &engine.Error{Code: engineapi.CodeUnavailable, Message: "clipboard dispatch failed"}
}

func New(e Engine, b Board, poll time.Duration, emit func(api.Event)) *Clipboard {
	if poll == 0 {
		poll = defaultRemotePoll
	}
	if emit == nil {
		emit = func(api.Event) {}
	}
	return &Clipboard{e: e, board: b, poll: poll, emit: emit, now: time.Now, launch: newLaunchCopies(b), name: func(context.Context, engineapi.DeviceID) string { return "" }, channelName: func(context.Context, string) string { return "" }}
}
func (c *Clipboard) Read(ctx context.Context) (clip.Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.board.Read()
}
func randID() string { return rand.Text()[:16] }
func readPart(ctx context.Context, e Engine, l engineapi.LeaseID, p engineapi.PartDescriptor) ([]byte, error) {
	r, err := e.ReadContent(ctx, l, p.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	// Avoid holding a second encoded image while joining ReadAll's chunks.
	// Size is only a hint. Leave room for ReadFrom to check for EOF or a
	// trailing error without growing the buffer again.
	if p.MIME == clip.PNG && p.Size > 4<<10 && p.Size <= 64<<20 {
		var buf bytes.Buffer
		buf.Grow(int(p.Size) + bytes.MinRead)
		_, err = buf.ReadFrom(r)
		return buf.Bytes(), err
	}
	return io.ReadAll(r)
}

func asCode(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if captureErr, ok := errors.AsType[*imagecapture.Error](err); ok {
		return string(captureErr.Code)
	}
	if engineErr, ok := errors.AsType[*engine.Error](err); ok {
		return string(engineErr.Code)
	}
	return "unavailable"
}
