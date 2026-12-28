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
	failImport bool
	observed   []engineapi.Observation
}

func (*failingCaptureEngine) ReconcileClipboardFiles(context.Context, []string) error { return nil }

func (e *failingCaptureEngine) ImportContent(context.Context, engineapi.ContentInput) (engineapi.ContentHandle, error) {
	if e.failImport {
		return engineapi.ContentHandle{}, &engine.Error{Code: engineapi.CodeLimitExceeded, Message: "image exceeds limit"}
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

func TestFailedImageImportStartsWithoutItOrRereadingVersion(t *testing.T) {
	t.Parallel()
	board := &failingCaptureBoard{snapshot: clip.Snapshot{CopyID: "bad-1", Parts: []clip.Part{{Format: clip.PNG, Data: []byte("fixture")}}}}
	eng := &failingCaptureEngine{failImport: true}
	c := New(eng, board, 0, nil)
	c.tick(context.Background())
	if c.epoch == "" || len(eng.observed) != 1 || eng.observed[0].Mode != engineapi.ObserveBaseline || eng.observed[0].LeaseID != "" {
		t.Fatalf("want one empty baseline: epoch=%q observations=%+v", c.epoch, eng.observed)
	}
	c.tick(context.Background())
	if board.reads != 1 {
		t.Fatalf("same failed version read %d times, want once", board.reads)
	}
	eng.failImport = false
	board.snapshot.CopyID = "good-2"
	c.tick(context.Background())
	if board.reads != 2 || len(eng.observed) != 2 || eng.observed[1].Mode != engineapi.ObserveChange || eng.observed[1].LeaseID == "" {
		t.Fatalf("new version was not observed as a change: reads=%d observations=%+v", board.reads, eng.observed)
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
