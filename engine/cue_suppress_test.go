package engine

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCommitContentSuppressCueSkipsOnCueMatch(t *testing.T) {
	ctx := context.Background()
	var matches atomic.Int32
	e, err := New(ctx, Options{
		DataDir: t.TempDir(),
		OnCueMatch: func(CueMatch) {
			matches.Add(1)
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = e.Close(ctx) }()
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	commit := func(reqID, body string, suppress bool) SubmissionResult {
		t.Helper()
		h, err := e.ImportContent(ctx, ContentInput{
			Representations: []RepresentationInput{{
				MIME:   MimeText,
				Size:   int64(len(body)),
				Reader: strings.NewReader(body),
			}},
		})
		if err != nil {
			t.Fatalf("ImportContent: %v", err)
		}
		defer func() { _ = e.ReleaseContent(ctx, h.LeaseID) }()
		res, err := e.CommitContent(ctx, CommitRequest{
			RequestID:   RequestID(reqID),
			LeaseID:     h.LeaseID,
			LocalOnly:   true,
			SuppressCue: suppress,
		})
		if err != nil {
			t.Fatalf("CommitContent(%s): %v", reqID, err)
		}
		if res.HistoryID == "" {
			t.Fatalf("CommitContent(%s) returned empty HistoryID", reqID)
		}
		return res
	}

	commit("merge-suppressed", "https://example.com\nhttps://unic.app", true)
	if got := matches.Load(); got != 0 {
		t.Fatalf("OnCueMatch called %d times with SuppressCue=true, want 0", got)
	}

	commit("normal-explicit", "https://example.com/normal", false)
	if got := matches.Load(); got != 1 {
		t.Fatalf("OnCueMatch called %d times with SuppressCue=false, want 1", got)
	}
}
