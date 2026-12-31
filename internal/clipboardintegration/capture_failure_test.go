package clipboardintegration

import (
	"context"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

type failingCaptureEngine struct {
	Engine
	importErr error
	observed  []engineapi.Observation
}

func (*failingCaptureEngine) ReconcileClipboardFiles(context.Context, []string) error { return nil }

func (e *failingCaptureEngine) ImportContent(context.Context, engineapi.ContentInput) (engineapi.ContentHandle, error) {
	if e.importErr != nil {
		return engineapi.ContentHandle{}, e.importErr
	}
	return engineapi.ContentHandle{LeaseID: "fixture-lease"}, nil
}

func (*failingCaptureEngine) ReleaseContent(context.Context, engineapi.LeaseID) error { return nil }

func (e *failingCaptureEngine) ObserveClipboard(_ context.Context, observation engineapi.Observation) (engineapi.ObservationResult, error) {
	e.observed = append(e.observed, observation)
	return engineapi.ObservationResult{}, nil
}

type failingCaptureBoard struct {
	snapshot clip.Snapshot
	err      error
	reads    int
}

func (b *failingCaptureBoard) Read() (clip.Snapshot, error) {
	b.reads++
	return b.snapshot, b.err
}

func (*failingCaptureBoard) Write(clip.Snapshot) error { return nil }

func (b *failingCaptureBoard) ClipboardGeneration() string { return b.snapshot.CopyID }

func TestImageImportFailureAtStart(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err   error
		final bool
	}{
		"too large":     {&engine.Error{Code: engineapi.CodeLimitExceeded}, true},
		"bad container": {&imagecapture.Error{Code: imagecapture.InvalidArgument}, true},
		"no space":      {&engine.Error{Code: engineapi.CodeResourceExhausted}, false},
		"suspended":     {&engine.Error{Code: engineapi.CodeSuspended}, false},
		"timeout":       {context.DeadlineExceeded, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			board := &failingCaptureBoard{snapshot: clip.Snapshot{CopyID: "image-1", Parts: []clip.Part{{Format: clip.PNG, Data: []byte("fixture")}}}}
			eng := &failingCaptureEngine{importErr: tc.err}
			c := New(eng, board, 0, nil)
			c.tick(t.Context())
			if c.Ready() != tc.final {
				t.Fatalf("ready = %v", c.Ready())
			}
			eng.importErr = nil
			c.tick(t.Context())
			if want := map[bool]int{true: 1, false: 2}[tc.final]; board.reads != want {
				t.Fatalf("read %d times, want %d", board.reads, want)
			}
			// A final failure starts without the content. Anything else is
			// tried again and starts with it.
			if len(eng.observed) != 1 || eng.observed[0].Mode != engineapi.ObserveBaseline || (eng.observed[0].LeaseID == "") != tc.final {
				t.Fatalf("observations = %+v", eng.observed)
			}
			board.snapshot.CopyID = "image-2"
			c.tick(t.Context())
			if len(eng.observed) != 2 || eng.observed[1].Mode != engineapi.ObserveChange || eng.observed[1].LeaseID == "" {
				t.Fatalf("next copy: observations = %+v", eng.observed)
			}
		})
	}
}

func TestFailedImageReadDoesNotAdvanceChangeOrRereadVersion(t *testing.T) {
	t.Parallel()
	board := &failingCaptureBoard{snapshot: clip.Snapshot{CopyID: "bad-2"}, err: &imagecapture.Error{Code: imagecapture.Unsupported}}
	eng := &failingCaptureEngine{}
	c := New(eng, board, 0, nil)
	c.epoch, c.seq = "fixture-epoch", 1
	c.tick(context.Background())
	c.tick(context.Background())
	if board.reads != 1 || c.seq != 1 || len(eng.observed) != 0 {
		t.Fatalf("failed read changed state: reads=%d seq=%d observations=%d", board.reads, c.seq, len(eng.observed))
	}
}

func TestHandoffCaptureKeepsAutomaticPolicy(t *testing.T) {
	board := &failingCaptureBoard{snapshot: clip.Snapshot{CopyID: "1"}}
	eng := &failingCaptureEngine{}
	c := New(eng, board, 0, nil)
	c.tick(t.Context())
	for i, remote := range []bool{true, false} {
		board.snapshot = clip.Snapshot{CopyID: string(rune('2' + i)), AppleHandoff: remote, Parts: []clip.Part{{Format: clip.Text, Data: []byte{byte('a' + i)}}}}
		c.tick(t.Context())
		if len(eng.observed) != i+2 {
			t.Fatal("missing observation")
		}
		o := eng.observed[i+1]
		if o.AppleHandoff != remote || o.LocalOnly || o.Mode != engineapi.ObserveChange {
			t.Fatal("incorrect origin or policy")
		}
	}
}
