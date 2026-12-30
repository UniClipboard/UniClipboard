package clipboardintegration

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

type retryEngine struct {
	failingCaptureEngine
	list          []engineapi.ReceivedContent
	attempts      int
	onFirstTicket func()
	result        engineapi.ApplyResult
}

func (e *retryEngine) ListReceived(context.Context) ([]engineapi.ReceivedContent, error) {
	return e.list, nil
}
func (e *retryEngine) BeginApply(context.Context, engineapi.ApplyRequest) (engineapi.ApplyTicket, error) {
	e.attempts++
	if e.attempts == 1 {
		e.onFirstTicket()
	}
	return engineapi.ApplyTicket{Token: "ticket", LeaseID: "ticket-lease", ContentID: "fixture"}, nil
}
func (e *retryEngine) RetainContent(context.Context, engineapi.ContentID) (engineapi.ContentHandle, error) {
	return engineapi.ContentHandle{LeaseID: "read", Content: engineapi.ContentDescriptor{Parts: []engineapi.PartDescriptor{{ID: "p", MIME: clip.Text, Size: 6}}}}, nil
}
func (e *retryEngine) ReadContent(context.Context, engineapi.LeaseID, engineapi.PartID) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("remote")), nil
}
func (e *retryEngine) ReportApplyResult(_ context.Context, r engineapi.ApplyResult) error {
	e.result = r
	if r.Outcome == engineapi.ApplyOutcomeDeferred {
		e.list[0].ApplyState = engineapi.ApplyDeferred
	}
	return nil
}
func (e *retryEngine) DismissReceived(context.Context, engineapi.ReceiptID) error {
	e.list = nil
	return nil
}

type retryBoard struct {
	failingCaptureBoard
	fault                       string
	persistent, copyDuringWrite bool
	partial, observationOnly    bool
	failures, success           int
}

func (b *retryBoard) HasCopyID() bool { return !b.observationOnly }
func (b *retryBoard) fail(op string) bool {
	if b.fault != op {
		return false
	}
	if !b.persistent {
		b.fault = ""
	}
	b.failures++
	return true
}
func (b *retryBoard) Read() (clip.Snapshot, error) {
	if b.fail("read") {
		return clip.Snapshot{}, errors.New("busy")
	}
	return b.snapshot, nil
}
func (b *retryBoard) Write(s clip.Snapshot) error {
	if b.fail("write") {
		return errors.New("busy")
	}
	b.success++
	b.snapshot = s
	b.snapshot.CopyID = "3"
	return nil
}

func (b *retryBoard) RetryWrite(_ context.Context, s clip.Snapshot, expected string) (string, error) {
	if b.partial {
		return "uncertain", errors.New("partial write")
	}
	if b.copyDuringWrite {
		b.snapshot.CopyID = "local"
	}
	if b.snapshot.CopyID != expected {
		return "", errors.New("changed")
	}
	if err := b.Write(s); err != nil {
		return "", err
	}
	return b.snapshot.CopyID, nil
}

func TestAutomaticApplyRetry(t *testing.T) {
	for _, test := range []struct {
		name, fault      string
		tickets, success int
	}{
		{"read", "read", 2, 1},
		{"write", "write", 2, 1},
		{"busy", "write", 3, 0},
		{"partial write", "read", 2, 0},
		{"no generation", "read", 1, 0},
		{"observation only", "read", 1, 0},
		{"same bytes copied again", "read", 1, 0},
		{"new local copy", "write", 1, 0},
		{"copy under lock", "write", 2, 0},
		{"superseded", "read", 1, 0},
		{"expired", "write", 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			e := new(retryEngine)
			b := &retryBoard{observationOnly: test.name == "observation only"}
			b.snapshot = clip.Snapshot{CopyID: "initial", Parts: []clip.Part{{Format: clip.Text, Data: []byte("old")}}}
			if test.name == "no generation" {
				b.snapshot.CopyID = ""
			}
			c := New(e, NewTrackedBoard(b), 0, nil)
			c.Initialize(ctx)
			e.list = []engineapi.ReceivedContent{{ReceiptID: "receipt", ApplyState: engineapi.ApplyAvailable}}
			// Fault the pre-write read, never the earlier observation poll.
			e.onFirstTicket = func() { b.fault = test.fault }
			b.persistent = test.name == "busy"
			c.tryApply(ctx)
			if e.result.Outcome != engineapi.ApplyOutcomeDeferred || b.failures != 1 {
				t.Fatal("missing first failure")
			}
			c.applyReceived(ctx, false)
			if e.attempts != 1 {
				t.Fatal("receipt event retried before polling")
			}
			switch test.name {
			case "same bytes copied again":
				b.snapshot.CopyID = "local"
			case "new local copy":
				b.snapshot = clip.Snapshot{CopyID: "local", Parts: []clip.Part{{Format: clip.Text, Data: []byte("new")}}}
				c.tick(ctx)
			case "partial write":
				b.partial = true
			case "copy under lock":
				b.copyDuringWrite = true
			case "superseded":
				e.list[0].AutoApplySuperseded = true
			case "expired":
				e.list = nil
			}
			for range 20 {
				c.tryApply(ctx)
				c.tick(ctx)
			}
			if test.name == "partial write" && e.result.Outcome != engineapi.ApplyOutcomeFailed {
				t.Fatal("partial write not terminal")
			}
			if (test.name == "new local copy" || test.name == "same bytes copied again" || test.name == "copy under lock") && b.snapshot.CopyID != "local" {
				t.Fatal("lost newer generation")
			}
			if e.attempts != test.tickets || b.success != test.success || c.retry != nil {
				t.Fatalf("tickets=%d successful writes=%d retry pending=%t", e.attempts, b.success, c.retry != nil)
			}
			if test.success == 1 && (len(e.list) != 0 || e.result.Outcome != engineapi.ApplyOutcomeApplied || string(b.snapshot.Parts[0].Data) != "remote") {
				t.Fatal("missing verified remote copy")
			}
		})
	}
}
