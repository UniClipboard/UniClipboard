package clipboardintegration

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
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

// startBoard holds one copied text, or the error that reading it returns.
type startBoard struct {
	numbered bool // false on X11, where copies have no identity
	number   int
	text     string
	marker   string
	err      error
	reads    int
	onRead   func() // runs once, before the next read
	onWrite  func() // runs once, before the next write
	busy     int    // writes to refuse
}

func (b *startBoard) copy(text string, err error) {
	b.number++
	b.text, b.err, b.marker = text, err, ""
}

func (b *startBoard) ClipboardGeneration() string {
	if !b.numbered {
		return ""
	}
	return strconv.Itoa(b.number)
}

func (b *startBoard) ReadForCapture() (clip.Snapshot, string, error) {
	b.reads++
	if f := b.onRead; f != nil {
		b.onRead = nil
		f()
	}
	if b.err != nil {
		return clip.Snapshot{}, "", b.err
	}
	s := clip.Snapshot{CopyID: b.ClipboardGeneration()}
	if b.marker == "" {
		s.Parts = []clip.Part{{Format: clip.Text, Data: []byte(b.text)}}
	}
	return s, b.marker, nil
}

func (b *startBoard) Read() (clip.Snapshot, error) {
	s, _, err := b.ReadForCapture()
	return s, err
}

func (b *startBoard) Write(s clip.Snapshot) error { return b.write(s, "") }

// write replaces whatever is there, unless it expects a certain copy.
func (b *startBoard) write(s clip.Snapshot, expected string) error {
	if f := b.onWrite; f != nil {
		b.onWrite = nil
		f()
	}
	if b.busy > 0 {
		b.busy--
		return errTemporaryRead
	}
	if expected != "" && expected != b.ClipboardGeneration() {
		return errors.New("clipboard changed")
	}
	b.copy(string(s.Parts[0].Data), nil)
	return nil
}

// Windows names copies. Only RetryWrite refuses to replace another copy.
type startBoardWindows struct{ *startBoard }

func (startBoardWindows) HasCopyID() bool { return true }

func (b startBoardWindows) RetryWrite(_ context.Context, s clip.Snapshot, expected string) (string, error) {
	return "", b.write(s, expected)
}

// On macOS every write can expect a certain copy.
type startBoardMac struct{ *startBoard }

func (startBoardMac) HasCopyID() bool { return true }

func (b startBoardMac) WriteWithCopyID(s clip.Snapshot, expected string) (string, error) {
	return "", b.write(s, expected)
}

var startBoards = []struct {
	name                  string
	numbered, namesCopies bool
	board                 func(*startBoard) Board
}{
	{"windows", true, true, func(b *startBoard) Board { return startBoardWindows{b} }},
	{"macos", true, true, func(b *startBoard) Board { return startBoardMac{b} }},
	// Reconnecting to Wayland changes the number without a new copy.
	{"wayland", true, false, func(b *startBoard) Board { return b }},
	{"x11", false, false, func(b *startBoard) Board { return b }},
}

// startEngine can deliver the saved history item as content from another device.
type startEngine struct {
	Local
	saved   engineapi.HistoryID
	receipt engineapi.ReceiptID
	suspend int // observations and applications to refuse
	blocks  int
	epoch   string // of the last baseline
	// checkpoint is the epoch in which a reconnecting device was asked for its
	// text. The Engine never applies that text in another one.
	checkpoint string
	// onImport runs once, instead of the next import.
	onImport func() error
}

func (e *startEngine) ImportContent(ctx context.Context, in engineapi.ContentInput) (engineapi.ContentHandle, error) {
	if f := e.onImport; f != nil {
		e.onImport = nil
		return engineapi.ContentHandle{}, f()
	}
	return e.Local.ImportContent(ctx, in)
}

func (e *startEngine) refuse() error {
	if e.suspend == 0 {
		return nil
	}
	e.suspend--
	return &engine.Error{Code: engineapi.CodeSuspended}
}

func (e *startEngine) ListReceived(context.Context) ([]engineapi.ReceivedContent, error) {
	if e.receipt == "" {
		return nil, nil
	}
	return []engineapi.ReceivedContent{{ReceiptID: e.receipt, ApplyState: engineapi.ApplyAvailable}}, nil
}

func (*startEngine) DismissReceived(context.Context, engineapi.ReceiptID) error { return nil }

func (e *startEngine) ObserveClipboard(ctx context.Context, o engineapi.Observation) (engineapi.ObservationResult, error) {
	if err := e.refuse(); err != nil {
		return engineapi.ObservationResult{}, err
	}
	e.epoch = o.Epoch
	return e.Local.ObserveClipboard(ctx, o)
}

func (e *startEngine) BeginApply(ctx context.Context, r engineapi.ApplyRequest) (engineapi.ApplyTicket, error) {
	if err := e.refuse(); err != nil {
		return engineapi.ApplyTicket{}, err
	}
	if e.checkpoint != "" && e.checkpoint != e.epoch {
		return engineapi.ApplyTicket{}, &engine.Error{Code: engineapi.CodeConflict}
	}
	return e.BeginApplyHistory(ctx, engineapi.ApplyHistoryRequest{HistoryID: e.saved, ExpectedEpoch: r.ExpectedEpoch, ExpectedSequence: r.ExpectedSequence})
}

func (e *startEngine) RecordCaptureBlock(context.Context, engineapi.CaptureBlockReport) (string, error) {
	e.blocks++
	return "", nil
}

type startFixture struct {
	*Clipboard
	engine *startEngine
	clock  time.Time
	start  *launchCopies
}

// newStartFixture returns an Engine whose history holds "saved".
func newStartFixture(t *testing.T) *startFixture {
	t.Helper()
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
	f := &startFixture{engine: &startEngine{Engine: e}, clock: time.Now()}
	b := &startBoard{numbered: true}
	b.copy("start", nil)
	f.connect(t, startBoardWindows{b}, true)
	b.copy("saved", nil)
	f.tick(t.Context())
	f.wantHistory(t)
	page, err := e.ListHistory(t.Context(), engineapi.ListHistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	f.engine.saved = page.Items[0].ID
	return f
}

// connect replaces the adapter. launch is false when it only reconnects.
func (f *startFixture) connect(t *testing.T, board Board, launch bool) {
	t.Helper()
	if launch {
		f.start = newLaunchCopies(board)
	}
	f.Clipboard = New(f.engine, board, 0, nil)
	f.now = func() time.Time { return f.clock }
	f.launch = f.start
	f.name = func(context.Context, engineapi.DeviceID) string { return "peer" }
	f.engine.receipt = ""
	f.Initialize(t.Context())
}

// wait lets time pass, then polls.
func (f *startFixture) wait(t *testing.T, d time.Duration) {
	t.Helper()
	f.clock = f.clock.Add(d)
	f.retryInitialize(t.Context())
}

func (f *startFixture) receive(t *testing.T, receipt engineapi.ReceiptID) {
	t.Helper()
	f.engine.receipt = receipt
	f.tryApply(t.Context())
}

// wantHistory compares everything saved after "saved", newest first.
func (f *startFixture) wantHistory(t *testing.T, want ...string) {
	t.Helper()
	page, err := f.engine.ListHistory(t.Context(), engineapi.ListHistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range page.Items {
		h, err := f.engine.RetainHistoryContent(t.Context(), item.ID)
		if err != nil {
			t.Fatal(err)
		}
		data, err := readPart(t.Context(), f.engine, h.LeaseID, h.Content.Parts[0])
		_ = f.engine.ReleaseContent(t.Context(), h.LeaseID)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(data))
	}
	if want = append(want, "saved"); !slices.Equal(got, want) {
		t.Fatalf("history = %q, want %q", got, want)
	}
}

func TestStartWithUnreadableItem(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards {
		for kind, readErr := range map[string]error{"final": errFinalRead, "temporary": errTemporaryRead} {
			t.Run(platform.name+"/"+kind, func(t *testing.T) {
				t.Parallel()
				f, b := newStartFixture(t), &startBoard{numbered: platform.numbered}
				b.copy("", readErr)
				f.connect(t, platform.board(b), true)
				atOnce := kind == "final" && platform.numbered
				if f.Ready() != atOnce {
					t.Fatalf("ready after the first read = %v", f.Ready())
				}
				f.wait(t, startReadLimit-time.Millisecond)
				if f.Ready() != atOnce {
					t.Fatalf("ready before the limit = %v", f.Ready())
				}
				f.wait(t, time.Millisecond)
				if want := atOnce || kind == "temporary" && platform.namesCopies; f.Ready() != want {
					t.Fatalf("ready after the limit = %v", f.Ready())
				}
				if !f.Ready() {
					// The first content that can be read is the starting point.
					b.copy("first", nil)
					f.tick(t.Context())
					if !f.Ready() {
						t.Fatal("readable content did not start the clipboard")
					}
				}
				f.wantHistory(t)
				b.copy("next", nil)
				f.tick(t.Context())
				f.wantHistory(t, "next")
			})
		}
	}
}

func TestFinalUnreadableItemIsReadOnce(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("", errFinalRead)
	f.connect(t, startBoardWindows{b}, true)
	f.wait(t, time.Minute)
	if b.reads != 1 {
		t.Fatalf("read %d times", b.reads)
	}
}

// The source app can answer after the item was skipped.
func TestSkippedItemReadLaterIsNotNew(t *testing.T) {
	t.Parallel()
	for name, marker := range map[string]string{"text": "", "private": "ExcludeClipboardContentFromMonitorProcessing"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, b := newStartFixture(t), &startBoard{numbered: true}
			b.copy("", errTemporaryRead)
			f.connect(t, startBoardWindows{b}, true)
			f.wait(t, startReadLimit)
			if !f.Ready() || f.seen != "" {
				t.Fatal("the item was not skipped")
			}
			b.text, b.err, b.marker = "old", nil, marker
			f.tick(t.Context())
			if f.engine.blocks != 0 || (marker == "") != (f.seen != "") || (marker != "") != (f.blockedCopyID != "") {
				t.Fatalf("starting point not completed: seen=%v blocked=%q reported=%d", f.seen != "", f.blockedCopyID, f.engine.blocks)
			}
			f.wantHistory(t)
			reads := b.reads
			f.tick(t.Context())
			if b.reads != reads {
				t.Fatal("a completed starting point was read again")
			}
			b.marker = ""
			b.copy("next", nil)
			f.tick(t.Context())
			f.wantHistory(t, "next")
		})
	}
}

// Reading the old item late is not a newer copy. It does not use up the one
// attempt that received content gets, or make text from a reconnecting device
// look outdated.
func TestSkippedItemReadLaterKeepsReceivedContent(t *testing.T) {
	t.Parallel()
	for _, marker := range []string{"", "ExcludeClipboardContentFromMonitorProcessing"} {
		for name, tc := range map[string]struct{ busy, polls int }{
			"with the first attempt": {},
			"before a retry":         {busy: 1},
			"between two retries":    {busy: 1, polls: 1},
		} {
			t.Run(name+marker, func(t *testing.T) {
				t.Parallel()
				f, b := newStartFixture(t), &startBoard{numbered: true, busy: tc.busy}
				b.copy("", errTemporaryRead)
				f.connect(t, startBoardWindows{b}, true)
				f.wait(t, startReadLimit)
				f.engine.checkpoint = f.engine.epoch
				if tc.busy > 0 {
					f.receive(t, "one")
				}
				b.text, b.err, b.marker = "old", nil, marker
				for range tc.polls {
					f.tick(t.Context())
				}
				f.receive(t, "one")
				if b.text != "saved" {
					t.Fatal("the received item was dropped")
				}
				f.tick(t.Context())
				f.wantHistory(t)
			})
		}
	}
}

// A new copy gets its own time, and later reads.
func TestStartLimitIsPerCopy(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("", errTemporaryRead)
	f.connect(t, startBoardWindows{b}, true)
	f.wait(t, startReadLimit-time.Millisecond)
	b.copy("newer", errTemporaryRead)
	f.wait(t, time.Millisecond)
	if f.Ready() {
		t.Fatal("the newer copy was skipped on its first failure")
	}
	b.err = nil
	f.tick(t.Context())
	if !f.Ready() || f.seen == "" {
		t.Fatal("the newer copy did not become the starting point")
	}
	// It cannot be told apart from an app that answered late.
	f.wantHistory(t)
}

func TestStartLimitIncludesSlowRead(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("", errTemporaryRead)
	b.onRead = func() { f.clock = f.clock.Add(startReadLimit) }
	f.connect(t, startBoardWindows{b}, true)
	if !f.Ready() || b.reads != 1 {
		t.Fatalf("ready=%v after %d reads, want one", f.Ready(), b.reads)
	}
}

func TestStartLimitIncludesSlowImport(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("start", nil)
	f.engine.onImport = func() error {
		f.clock = f.clock.Add(startReadLimit)
		return &engine.Error{Code: engineapi.CodeResourceExhausted}
	}
	f.connect(t, startBoardWindows{b}, true)
	if !f.Ready() || b.reads != 1 {
		t.Fatalf("ready=%v after %d reads, want one", f.Ready(), b.reads)
	}
}

// A copy that replaces what Unic just wrote is first read after that write. Its
// two seconds must not count from an earlier look at the clipboard.
func TestStartLimitStartsWithReadAfterWrite(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("start", nil)
	f.connect(t, startBoardWindows{b}, true)
	f.engine.suspend = 1
	b.copy("during suspend", nil)
	f.tick(t.Context())
	if f.Ready() {
		t.Fatal("the suspend did not end the baseline")
	}

	f.clock = f.clock.Add(startReadLimit)
	b.onRead = func() { b.copy("newer", nil) }
	f.engine.onImport = func() error { return &engine.Error{Code: engineapi.CodeResourceExhausted} }
	err := f.Send(t.Context(), clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("sent")}}})
	if err == nil || b.text != "newer" {
		t.Fatalf("text %q, err %v: the newer copy did not replace the sent one", b.text, err)
	}
	if f.Ready() {
		t.Fatal("the newer copy was skipped after its first read")
	}
	f.tick(t.Context())
	if !f.Ready() || f.unread.skipped || f.seen == "" {
		t.Fatal("the newer copy did not become the baseline")
	}
}

func TestUnavailableImageAtStartIsTemporary(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards[:3] {
		t.Run(platform.name, func(t *testing.T) {
			t.Parallel()
			f, b := newStartFixture(t), &startBoard{numbered: true}
			b.copy("", &imagecapture.Error{Code: imagecapture.Unavailable})
			f.connect(t, platform.board(b), true)
			if f.Ready() {
				t.Fatal("skipped without another read")
			}
			b.text, b.err = "start", nil
			f.tick(t.Context())
			if !f.Ready() || f.seen == "" {
				t.Fatal("did not read the item again")
			}
			f.wantHistory(t)
		})
	}
}

// Numbers can be missing for a moment, for example while the session is locked.
func TestStartWithoutNumberKeepsWaiting(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{}
	b.copy("", errFinalRead)
	f.connect(t, startBoardWindows{b}, true)
	f.wait(t, time.Minute)
	if f.Ready() {
		t.Fatal("skipped an item without knowing which one")
	}
	b.numbered = true
	b.copy("start", nil)
	f.tick(t.Context())
	b.copy("next", nil)
	f.tick(t.Context())
	f.wantHistory(t, "next")
}

func TestSuspendedEngineIsNotAnUnreadableItem(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("start", nil)
	f.engine.suspend = 3
	f.connect(t, startBoardWindows{b}, true)
	f.wait(t, startReadLimit)
	if f.Ready() || f.unread != (unreadItem{}) {
		t.Fatalf("a readable item was counted as unreadable: %+v", f.unread)
	}
}

// A copy made while the Engine is suspended is the next starting point.
func TestSkippedItemDoesNotOutliveSuspend(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("", errFinalRead)
	f.connect(t, startBoardWindows{b}, true)
	f.engine.suspend = 1
	b.copy("while suspended", nil)
	f.tick(t.Context())
	if f.Ready() {
		t.Fatal("the Engine was not suspended")
	}
	f.tick(t.Context())
	f.wantHistory(t)
	b.copy("next", nil)
	f.tick(t.Context())
	f.wantHistory(t, "next")
}

func TestReceivedContentReplacesSkippedItem(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards[:3] {
		for kind, readErr := range map[string]error{"final": errFinalRead, "temporary": errTemporaryRead} {
			if kind == "temporary" && !platform.namesCopies {
				continue // Never skipped.
			}
			t.Run(platform.name+"/"+kind, func(t *testing.T) {
				t.Parallel()
				for _, restore := range []bool{false, true} {
					f, b := newStartFixture(t), &startBoard{numbered: true}
					b.copy("", readErr)
					f.connect(t, platform.board(b), true)
					f.wait(t, startReadLimit)
					if restore {
						if err := f.UseHistory(t.Context(), f.engine.saved); err != nil {
							t.Fatal(err)
						}
					} else {
						f.receive(t, "one")
					}
					if b.text != "saved" || b.err != nil {
						t.Fatalf("restore=%v: the skipped item was not replaced", restore)
					}
					f.tick(t.Context())
					f.wantHistory(t)
					b.copy("next", nil)
					f.tick(t.Context())
					f.wantHistory(t, "next")
				}
			})
		}
	}
}

func TestReceivedContentNeverReplacesNewerCopy(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards[:3] {
		t.Run(platform.name, func(t *testing.T) {
			t.Parallel()
			// The user copies while Unic checks the clipboard before a write.
			for _, newer := range []error{nil, errTemporaryRead, errFinalRead} {
				f, b := newStartFixture(t), &startBoard{numbered: true}
				b.copy("", errFinalRead)
				f.connect(t, platform.board(b), true)
				b.onRead = func() { b.copy("newer", newer) }
				f.receive(t, "one")
				if b.text != "newer" {
					t.Fatalf("replaced the newer copy (%v)", newer)
				}
				b.err = nil
				f.failedCopyID = ""
				f.tick(t.Context())
				f.wantHistory(t, "newer")
			}

			// The same item, but copied while Unic was running.
			for _, interruption := range []string{"none", "suspend", "reconnect"} {
				f, b := newStartFixture(t), &startBoard{numbered: true}
				b.copy("start", nil)
				f.connect(t, platform.board(b), true)
				b.copy("", errFinalRead)
				f.tick(t.Context())
				switch interruption {
				case "suspend":
					f.engine.suspend = 1
				case "reconnect":
					f.connect(t, platform.board(b), false)
				}
				f.receive(t, "one")
				f.receive(t, "two")
				if b.err == nil {
					t.Fatalf("replaced a copy made while running (%s)", interruption)
				}
			}
		})
	}
}

// The first two seconds can already contain a new copy.
func TestCopyBeforeFirstBaselineIsNotTheStartupItem(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards[:3] {
		t.Run(platform.name, func(t *testing.T) {
			t.Parallel()
			f, b := newStartFixture(t), &startBoard{numbered: true}
			b.copy("", errTemporaryRead)
			f.connect(t, platform.board(b), true)
			b.copy("newer", errFinalRead)
			f.wait(t, time.Millisecond)
			if !f.Ready() {
				t.Fatal("the newer copy held up the start")
			}
			f.receive(t, "one")
			if b.text != "newer" {
				t.Fatal("replaced a copy made after the start")
			}
		})
	}
}

// A copy that was skipped after the start is saved nowhere, even once it can be
// read. Only the user can replace it.
func TestSkippedNewerCopyIsKeptOnceReadable(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards[:2] {
		for _, marker := range []string{"", "ExcludeClipboardContentFromMonitorProcessing"} {
			for _, reconnect := range []string{"", "before it can be read", "after it was read"} {
				t.Run(platform.name+marker+reconnect, func(t *testing.T) {
					t.Parallel()
					f, b := newStartFixture(t), &startBoard{numbered: true}
					b.copy("", errTemporaryRead)
					f.connect(t, platform.board(b), true)
					b.copy("", errTemporaryRead)
					f.wait(t, time.Millisecond)
					f.wait(t, startReadLimit)
					if !f.Ready() {
						t.Fatal("the newer copy was not skipped")
					}
					if reconnect == "before it can be read" {
						f.connect(t, platform.board(b), false)
					}
					b.text, b.err, b.marker = "newer", nil, marker
					f.tick(t.Context())
					if reconnect == "after it was read" {
						f.connect(t, platform.board(b), false)
					}
					f.receive(t, "one")
					if b.text != "newer" {
						t.Fatal("replaced a copy that is saved nowhere")
					}
					if err := f.UseHistory(t.Context(), f.engine.saved); err != nil || b.text != "saved" {
						t.Fatalf("the user could not replace it: %v", err)
					}
					b.copy("next", nil)
					f.tick(t.Context())
					f.wantHistory(t, "next")
					f.receive(t, "two")
					if b.text != "saved" {
						t.Fatal("a saved copy was kept")
					}
				})
			}
		}
	}
}

// The user can also copy after the last check, right before the write.
func TestWriteOverSkippedItemExpectsThatItem(t *testing.T) {
	t.Parallel()
	for _, platform := range startBoards[:2] {
		t.Run(platform.name, func(t *testing.T) {
			t.Parallel()
			f, b := newStartFixture(t), &startBoard{numbered: true}
			b.copy("", errFinalRead)
			f.connect(t, platform.board(b), true)
			b.onWrite = func() { b.copy("newer", nil) }
			f.receive(t, "one")
			if b.text != "newer" {
				t.Fatal("replaced a copy made during the write")
			}
			f.tick(t.Context())
			f.wantHistory(t, "newer")
		})
	}
}

// The clipboard is busy for a moment while the user restores an older item.
func TestRestoreNeverReplacesUnseenCopy(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{numbered: true}
	b.copy("start", nil)
	f.connect(t, startBoardWindows{b}, true)
	b.copy("newer", errTemporaryRead)
	if err := f.UseHistory(t.Context(), f.engine.saved); err == nil {
		t.Fatal("restored over a copy that was not saved")
	}
	b.err = nil
	f.tick(t.Context())
	f.wantHistory(t, "newer")
}

func TestCopyAfterRestoreIsSavedWithoutNumbers(t *testing.T) {
	t.Parallel()
	f, b := newStartFixture(t), &startBoard{}
	b.copy("", errTemporaryRead)
	f.connect(t, b, true)
	if err := f.UseHistory(t.Context(), f.engine.saved); err == nil {
		t.Fatal("restored without a starting point")
	}
	b.copy("start", nil)
	if err := f.UseHistory(t.Context(), f.engine.saved); err != nil {
		t.Fatal(err)
	}
	b.copy("next", nil)
	f.tick(t.Context())
	f.wantHistory(t, "next")
}

func TestSkippedItemIsLogged(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	diag, stop := startCaptureLog(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer stop()
	b := &startBoard{numbered: true}
	b.copy("", errFinalRead)
	c := New(&failingCaptureEngine{}, startBoardWindows{b}, 0, nil)
	c.diag = diag
	c.tick(t.Context())
	c.tick(t.Context())
	if got := out.String(); strings.Count(got, "phase=baseline result=skipped") != 1 {
		t.Fatalf("log = %s", got)
	}
}
