package engine_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// TestHistoryRetentionTieBreakerAndPins verifies W2 History retention ownership:
// equal-timestamp items evict by commit-sequence tie-breaker, while an excluded
// favorite item and an open reader on an evicted record both remain valid.
func TestHistoryRetentionTieBreakerAndPins(t *testing.T) {
	ctx := t.Context()
	settings := engine.DefaultSettings()
	settings.History.AutoCleanup = true
	settings.History.MaxItems = 2
	settings.History.ExcludedTags = []string{plugin.TagFavorite}

	e, err := engine.New(ctx, engine.Options{
		DataDir:  t.TempDir(),
		Settings: settings,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = e.Close(context.Background()) }()
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Import three items with the exact same CreatedAtMs via ImportHistory
	// (using a separate offline migration session first, then reopening live).
	_ = e.Close(ctx)
	dir := t.TempDir()
	mig, err := engine.New(ctx, engine.Options{
		DataDir:       dir,
		Settings:      settings,
		MigrationMode: true,
	})
	if err != nil {
		t.Fatalf("New migration: %v", err)
	}
	ts := time.Now().Add(-time.Minute).UnixMilli()
	importAt := func(recID, body string, tags []string) engineapi.HistoryID {
		res, err := mig.ImportHistory(ctx, engineapi.HistoryImportRequest{
			Source:      "w2-drill",
			RecordID:    recID,
			CreatedAtMs: ts,
			UpdatedAtMs: ts,
			Tags:        tags,
			Content: engineapi.ContentInput{
				Representations: []engineapi.RepresentationInput{{
					MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body),
				}},
			},
		})
		if err != nil {
			t.Fatalf("ImportHistory %s: %v", recID, err)
		}
		return res.HistoryID
	}
	// Two non-excluded items with identical CreatedAtMs (seq 1 then seq 2), plus one favorite (excluded).
	firstBody := strings.Repeat("A", 300<<10) // > 256KiB so it is stored as an external history blob!
	secondBody := strings.Repeat("B", 300<<10)
	firstID := importAt("first", firstBody, nil)
	secondID := importAt("second", secondBody, nil)
	favID := importAt("fav", "favorite-protected", []string{plugin.TagFavorite})
	if err := mig.Close(ctx); err != nil {
		t.Fatalf("Close migration: %v", err)
	}

	// Reopen live with MaxItems=2 so both non-excluded items fit initially.
	live, err := engine.New(ctx, engine.Options{
		DataDir:  dir,
		Settings: settings,
	})
	if err != nil {
		t.Fatalf("New live: %v", err)
	}
	defer func() { _ = live.Close(context.Background()) }()
	if err := live.Start(ctx); err != nil {
		t.Fatalf("Start live: %v", err)
	}

	// Open a reader on BOTH firstID and secondID before triggering eviction.
	openReader := func(id engineapi.HistoryID) (engineapi.LeaseID, *engine.ContentReader) {
		h, err := live.RetainHistoryContent(ctx, id)
		if err != nil {
			t.Fatalf("RetainHistoryContent %s: %v", id, err)
		}
		r, err := live.ReadContent(ctx, h.LeaseID, h.Content.Parts[0].ID)
		if err != nil {
			t.Fatalf("ReadContent %s: %v", id, err)
		}
		return h.LeaseID, r
	}
	l1, r1 := openReader(firstID)
	l2, r2 := openReader(secondID)

	// Commit a third non-excluded item -> count exceeds MaxItems(2) by 1,
	// forcing exactly one tie-broken victim between firstID (seq 1) and secondID (seq 2).
	thirdLease, err := live.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME: engine.MimeText, Size: 5, Reader: strings.NewReader("third"),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	res, err := live.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "w2-third", LeaseID: thirdLease.LeaseID, LocalOnly: true,
	})
	if err != nil || res.HistoryID == "" {
		t.Fatalf("CommitContent: %+v %v", res, err)
	}
	_ = live.ReleaseContent(ctx, thirdLease.LeaseID)

	// Default shipped rule: oldest commit seq (firstID) is evicted; secondID survives.
	wantEvictedFirst := true
	_, errFirst := live.GetItem(ctx, firstID)
	_, errSecond := live.GetItem(ctx, secondID)
	_, errFav := live.GetItem(ctx, favID)
	if errFav != nil {
		t.Fatalf("excluded favorite item disappeared: %v", errFav)
	}
	if wantEvictedFirst {
		if errFirst == nil {
			t.Fatal("expected firstID (older seq) to be evicted")
		}
		if errSecond != nil {
			t.Fatalf("expected secondID (newer seq) to survive, got %v", errSecond)
		}
	} else {
		if errSecond == nil {
			t.Fatal("expected secondID (newer seq) to be evicted under reversed tie-breaker")
		}
		if errFirst != nil {
			t.Fatalf("expected firstID (older seq) to survive under reversed tie-breaker, got %v", errFirst)
		}
	}

	// Held readers remain fully readable even after release of leases and eviction!
	_ = live.ReleaseContent(ctx, l1)
	_ = live.ReleaseContent(ctx, l2)
	b1, err := io.ReadAll(r1)
	_ = r1.Close()
	if err != nil || string(b1) != firstBody {
		t.Fatalf("held reader on firstID failed after eviction: err=%v len=%d", err, len(b1))
	}
	b2, err := io.ReadAll(r2)
	_ = r2.Close()
	if err != nil || string(b2) != secondBody {
		t.Fatalf("held reader on secondID failed after eviction: err=%v len=%d", err, len(b2))
	}
}
