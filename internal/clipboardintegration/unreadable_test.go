package clipboardintegration

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

var (
	errFinalRead     = &imagecapture.Error{Code: imagecapture.Unsupported}
	errTemporaryRead = errors.New("clipboard busy")
)

// unreadableBoard holds one text or read error. Without copy IDs it behaves
// like X11, where two copies cannot be told apart.
type unreadableBoard struct {
	copyIDs    bool
	generation int
	text       string
	err        error
	reads      int
}

func (b *unreadableBoard) copy(text string, err error) {
	b.generation++
	b.text, b.err = text, err
}

func (b *unreadableBoard) ClipboardGeneration() string {
	if !b.copyIDs {
		return ""
	}
	return strconv.Itoa(b.generation)
}

func (b *unreadableBoard) HasCopyID() bool { return b.copyIDs }

func (b *unreadableBoard) Read() (clip.Snapshot, error) {
	b.reads++
	if b.err != nil {
		return clip.Snapshot{}, b.err
	}
	return clip.Snapshot{CopyID: b.ClipboardGeneration(), Parts: []clip.Part{{Format: clip.Text, Data: []byte(b.text)}}}, nil
}

func (b *unreadableBoard) Write(s clip.Snapshot) error {
	_, err := b.WriteWithCopyID(s, "")
	return err
}

func (b *unreadableBoard) WriteWithCopyID(s clip.Snapshot, expected string) (string, error) {
	if expected != "" && expected != b.ClipboardGeneration() {
		return "", errors.New("clipboard changed")
	}
	b.copy(string(s.Parts[0].Data), nil)
	return b.ClipboardGeneration(), nil
}

type unreadableFixture struct {
	*Clipboard
	board  *unreadableBoard
	engine *engine.Engine
}

func newUnreadableFixture(t *testing.T, board *unreadableBoard) unreadableFixture {
	t.Helper()
	limit := startReadLimit
	startReadLimit = 20 * time.Millisecond
	t.Cleanup(func() { startReadLimit = limit })
	caps := DesktopWriteCapabilities()
	caps.ReadFormats, caps.Observe = caps.WriteFormats, engineapi.AbilityAvailable
	e, err := engine.New(t.Context(), engine.Options{DataDir: t.TempDir(), Settings: engine.DefaultSettings(), HostCapabilities: caps})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return unreadableFixture{New(Local{Engine: e}, board, 0, nil), board, e}
}

func (f unreadableFixture) start(t *testing.T) {
	t.Helper()
	f.Initialize(t.Context())
	if !f.Ready() {
		time.Sleep(2 * startReadLimit)
		f.retryInitialize(t.Context())
	}
	if !f.Ready() {
		t.Fatal("an unreadable item kept the clipboard from starting")
	}
}

func (f unreadableFixture) history(t *testing.T) (texts []string, ids []engineapi.HistoryID) {
	t.Helper()
	page, err := f.engine.ListHistory(t.Context(), engineapi.ListHistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		h, err := f.engine.RetainHistoryContent(t.Context(), item.ID)
		if err != nil {
			t.Fatal(err)
		}
		data, err := readPart(t.Context(), f.e, h.LeaseID, h.Content.Parts[0].ID)
		f.release(h.LeaseID)
		if err != nil {
			t.Fatal(err)
		}
		texts, ids = append(texts, string(data)), append(ids, item.ID)
	}
	return texts, ids
}

func (f unreadableFixture) wantHistory(t *testing.T, want ...string) []engineapi.HistoryID {
	t.Helper()
	got, ids := f.history(t)
	if !slices.Equal(got, want) {
		t.Fatalf("history = %q, want %q", got, want)
	}
	return ids
}

func TestStartsWithUnreadableItem(t *testing.T) {
	for name, readErr := range map[string]error{"final": errFinalRead, "temporary": errTemporaryRead} {
		t.Run(name, func(t *testing.T) {
			board := &unreadableBoard{copyIDs: true}
			board.copy("", readErr)
			f := newUnreadableFixture(t, board)
			f.start(t)
			reads := board.reads
			// The same item stays skipped, even if it becomes readable.
			board.text, board.err = "old", nil
			f.tick(t.Context())
			if board.reads != reads {
				t.Fatal("the skipped item was read again")
			}
			f.wantHistory(t)
			// The next copy is new content, not another starting point.
			board.copy("next", nil)
			f.tick(t.Context())
			f.wantHistory(t, "next")
		})
	}
}

func TestTemporaryReadFailureKeepsTryingBeforeLimit(t *testing.T) {
	board := &unreadableBoard{copyIDs: true}
	board.copy("start", errTemporaryRead)
	f := newUnreadableFixture(t, board)
	startReadLimit = time.Minute
	f.Initialize(t.Context())
	f.tick(t.Context())
	if f.Ready() || board.reads != 2 {
		t.Fatalf("ready = %v after %d reads, want another try", f.Ready(), board.reads)
	}
	board.err = nil
	f.tick(t.Context())
	if !f.Ready() || f.seen == "" {
		t.Fatal("the readable item did not become the starting point")
	}
	f.wantHistory(t)
}

// Without copy IDs a late read of the old item looks like a new copy. It must
// not be saved or sent, so the first readable item is the starting point.
func TestStartWithoutCopyIDsNeverSavesOldItem(t *testing.T) {
	board := &unreadableBoard{}
	board.copy("", errTemporaryRead)
	f := newUnreadableFixture(t, board)
	f.start(t)
	board.text, board.err = "old", nil
	f.tick(t.Context())
	f.wantHistory(t)
	board.copy("next", nil)
	f.tick(t.Context())
	f.wantHistory(t, "next")
}

func TestHistoryReplacesUnreadableItem(t *testing.T) {
	for name, readErr := range map[string]error{"final": errFinalRead, "temporary": errTemporaryRead} {
		t.Run(name, func(t *testing.T) {
			board := &unreadableBoard{copyIDs: true}
			board.copy("start", nil)
			f := newUnreadableFixture(t, board)
			f.start(t)
			board.copy("saved", nil)
			f.tick(t.Context())
			ids := f.wantHistory(t, "saved")
			board.copy("", readErr)
			if err := f.UseHistory(t.Context(), ids[0]); err != nil {
				t.Fatal(err)
			}
			if board.text != "saved" || board.err != nil {
				t.Fatalf("clipboard = %q, %v", board.text, board.err)
			}
			f.tick(t.Context())
			f.wantHistory(t, "saved")
		})
	}
}

// Received content may replace the item from startup. It must not replace an
// unreadable item that the user copied later.
func TestReceivedContentAndUnreadableItem(t *testing.T) {
	apply := func(t *testing.T, f unreadableFixture, id engineapi.HistoryID) bool {
		t.Helper()
		f.tick(t.Context())
		tk, err := f.engine.BeginApplyHistory(t.Context(), engineapi.ApplyHistoryRequest{HistoryID: id, ExpectedEpoch: f.epoch, ExpectedSequence: f.seq})
		if err != nil {
			t.Fatal(err)
		}
		_, ok := f.writeTicket(t.Context(), tk, "received")
		return ok
	}
	for name, readErr := range map[string]error{"final": errFinalRead, "temporary": errTemporaryRead} {
		t.Run(name, func(t *testing.T) {
			board := &unreadableBoard{copyIDs: true}
			board.copy("start", nil)
			f := newUnreadableFixture(t, board)
			f.start(t)
			board.copy("saved", nil)
			f.tick(t.Context())
			id := f.wantHistory(t, "saved")[0]

			board.copy("", readErr)
			if apply(t, f, id) || board.err == nil {
				t.Fatal("received content replaced the user's newer copy")
			}
			f.epoch = "" // Start again with the same item on the clipboard.
			time.Sleep(2 * startReadLimit)
			f.tick(t.Context())
			time.Sleep(2 * startReadLimit)
			if !apply(t, f, id) || board.text != "saved" {
				t.Fatal("received content did not replace the item from startup")
			}
		})
	}
}
